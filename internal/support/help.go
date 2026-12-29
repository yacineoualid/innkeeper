// SPDX-License-Identifier: AGPL-3.0-only

package support

import (
	"context"
	"slices"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	supportv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/support/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

var (
	errNotOffered = connect.NewError(connect.CodeFailedPrecondition, "nobody answers here: write to your host")
	errNotYours   = connect.NewError(connect.CodeNotFound, "there is no such thing, or it is not yours")
	errOften      = connect.NewError(connect.CodeResourceExhausted, "that is a lot at once: wait some minutes, or put it into one text")
)

// person is whoever calls as themselves. Staff who look at a customer's panel read tickets at their
// desk, and not there: they would see what an owner has written about something else.
func person(ctx context.Context) (*auth.Principal, bool, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, false, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	return p, p.Look != nil, nil
}

// placesOf returns as whom somebody can ask, and about what.
func placesOf(ctx context.Context, q *db.Queries, user uuid.UUID) ([]*supportv1.HelpPlace, error) {
	customers, err := q.CustomersOf(ctx, user)
	if err != nil {
		return nil, err
	}
	projects, err := q.ProjectsToAskAbout(ctx, user)
	if err != nil {
		return nil, err
	}
	var out []*supportv1.HelpPlace
	for _, c := range customers {
		p := &supportv1.HelpPlace{CustomerId: c.ID.String(), Name: c.Name}
		for _, a := range projects {
			if !a.Guest && a.CustomerID != nil && *a.CustomerID == c.ID {
				p.Projects = append(p.Projects, &supportv1.HelpThing{Id: a.ID.String(), Name: a.Name})
			}
		}
		if c.Role == auth.CustomerOwner {
			domains, err := q.DomainsToAskAbout(ctx, c.ID)
			if err != nil {
				return nil, err
			}
			for _, d := range domains {
				p.Domains = append(p.Domains, &supportv1.HelpThing{Id: d.ID.String(), Name: d.Name})
			}
			bills, err := q.BillsToAskAbout(ctx, c.ID)
			if err != nil {
				return nil, err
			}
			for _, b := range bills {
				p.Bills = append(p.Bills, &supportv1.HelpThing{Id: b.ID.String(), Name: b.Number})
			}
		}
		out = append(out, p)
	}
	for _, a := range projects {
		if a.Guest {
			out = append(out, &supportv1.HelpPlace{Name: a.Name, Projects: []*supportv1.HelpThing{{Id: a.ID.String(), Name: a.Name}}})
		}
	}
	return out, nil
}

// ReadHelp implements the HelpService.
func (s *Service) ReadHelp(ctx context.Context, _ *supportv1.ReadHelpRequest) (*supportv1.ReadHelpResponse, error) {
	p, looks, err := person(ctx)
	if err != nil || looks {
		return &supportv1.ReadHelpResponse{}, err
	}
	q, out := s.store.Queries(), &supportv1.ReadHelpResponse{}
	set, err := settingsOf(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "read what one can ask about", err)
	}
	if out.Places, err = placesOf(ctx, q, p.UserID); err != nil {
		return nil, s.fail(ctx, "read what one can ask about", err)
	}
	n, err := q.CountMyTickets(ctx, p.UserID)
	if err != nil {
		return nil, s.fail(ctx, "count somebody's tickets", err)
	}
	h, err := s.host(ctx, q, nil)
	if err != nil {
		return nil, s.fail(ctx, "see who hosts here", err)
	}
	if out.Address, err = q.AnswersGoTo(ctx, db.AnswersGoToParams{BrandID: brands.Here(ctx).ID, Topic: "other"}); err != nil && !store.IsNotFound(err) {
		return nil, s.fail(ctx, "see where one can write to", err)
	}
	out.Offered, out.Host = set.Offered && len(out.Places) > 0, h.Name
	out.Answered, out.Tickets = uint32(n.Answered), uint32(n.Tickets) //nolint:gosec // far below that
	return out, nil
}

func myTicket(t db.Ticket, customer, askedBy string, user uuid.UUID) *supportv1.MyTicket {
	out := &supportv1.MyTicket{
		Id: t.ID.String(), Number: t.Number, Subject: t.Subject, Topic: keyOf(topics, t.Topic), State: keyOf(states, t.State), Customer: customer, About: t.About,
		AskedBy: askedBy, Mine: t.AskedBy != nil && *t.AskedBy == user, CreatedAt: timestamppb.New(t.CreatedAt), ChangedAt: timestamppb.New(t.ChangedAt), Rated: t.Helped.Valid,
	}
	if t.ProjectID != nil {
		out.ProjectId = t.ProjectID.String()
	}
	return out
}

// ListMyTickets implements the HelpService.
func (s *Service) ListMyTickets(ctx context.Context, _ *supportv1.ListMyTicketsRequest) (*supportv1.ListMyTicketsResponse, error) {
	p, looks, err := person(ctx)
	if err != nil || looks {
		return &supportv1.ListMyTicketsResponse{}, err
	}
	rows, err := s.store.Queries().MyTickets(ctx, p.UserID)
	if err != nil {
		return nil, s.fail(ctx, "list somebody's tickets", err)
	}
	out := &supportv1.ListMyTicketsResponse{}
	for _, r := range rows {
		out.Tickets = append(out.Tickets, myTicket(r.Ticket, r.CustomerName, r.AskedByName, p.UserID))
	}
	return out, nil
}

// ReadMyTicket implements the HelpService.
func (s *Service) ReadMyTicket(ctx context.Context, req *supportv1.ReadMyTicketRequest) (*supportv1.ReadMyTicketResponse, error) {
	p, looks, err := person(ctx)
	if err != nil {
		return nil, err
	}
	id, err := ticketID(req.GetId())
	if err != nil || looks {
		return nil, errNoTicket
	}
	q := s.store.Queries()
	// Of one that was joined into another one, that one.
	if id, err = q.WhereTicketIs(ctx, id); store.IsNotFound(err) {
		return nil, errNoTicket
	} else if err != nil {
		return nil, s.fail(ctx, "find a ticket", err)
	}
	r, err := q.MyTicket(ctx, db.MyTicketParams{ID: id, UserID: p.UserID})
	if store.IsNotFound(err) {
		return nil, errNoTicket
	}
	if err != nil {
		return nil, s.fail(ctx, "read a ticket", err)
	}
	messages, err := q.TicketMessages(ctx, id)
	if err != nil {
		return nil, s.fail(ctx, "read a ticket", err)
	}
	files, err := filesIn(ctx, q, id)
	if err != nil {
		return nil, s.fail(ctx, "list the files of a ticket", err)
	}
	out := &supportv1.ReadMyTicketResponse{Ticket: myTicket(r.Ticket, r.CustomerName, r.AskedByName, p.UserID)}
	for _, m := range messages {
		if m.Kind == kindNote || m.Hidden {
			continue
		}
		out.Messages = append(out.Messages, &supportv1.MyMessage{
			Id: m.ID.String(), FromHost: m.Kind == kindStaff, Name: m.Name, Text: m.Body, At: timestamppb.New(m.At),
			Files: files[m.ID], LeftOut: m.LeftOut, HadSecret: m.HadSecret, SecretThere: m.SecretSealed != nil,
		})
	}
	if r.Ticket.PassedFrom != nil {
		from, err := q.PassedFrom(ctx, id)
		if err != nil && !store.IsNotFound(err) {
			return nil, s.fail(ctx, "read about which ticket a reseller asks", err)
		}
		if err == nil {
			out.PassedFrom = &supportv1.TicketName{Id: from.ID.String(), Number: from.Number}
		}
	}
	if r.Ticket.Follows != nil {
		before, err := q.MyTicket(ctx, db.MyTicketParams{ID: *r.Ticket.Follows, UserID: p.UserID})
		if err != nil && !store.IsNotFound(err) {
			return nil, s.fail(ctx, "read the ticket before", err)
		}
		if err == nil {
			out.Follows = &supportv1.TicketName{Id: before.Ticket.ID.String(), Number: before.Ticket.Number}
		}
	}
	return out, nil
}

// asks is a new ticket, as somebody sent it.
type asks struct {
	row  db.InsertTicketParams
	body string
	// files were added before, and secret comes along.
	files  []string
	secret string
	// customer is the name of whose it is, for the staff.
	customer string
}

// readAsk sees as whom somebody asks, and that what they name is theirs.
func readAsk(places []*supportv1.HelpPlace, req *supportv1.AskForHelpRequest) (asks, error) {
	var out asks
	var err error
	if out.row.Topic, err = topicOf(req.GetTopic()); err != nil {
		return out, err
	}
	if out.row.Subject, err = form.Line("a subject", req.GetSubject(), 1, maxSubject); err != nil {
		return out, err
	}
	if out.body, err = readText(req.GetText()); err != nil {
		return out, err
	}
	if out.secret, err = readSecret(req.GetSecret()); err != nil {
		return out, err
	}
	out.files = req.GetFileIds()
	named := 0
	for _, id := range []string{req.GetProjectId(), req.GetDomainId(), req.GetBillId()} {
		if id != "" {
			named++
		}
	}
	if named > 1 {
		return out, form.Invalid("choose one thing that it is about")
	}
	i := slices.IndexFunc(places, func(p *supportv1.HelpPlace) bool {
		if req.GetCustomerId() != "" || p.GetCustomerId() != "" {
			return p.GetCustomerId() == req.GetCustomerId()
		}
		return p.GetProjects()[0].GetId() == req.GetProjectId() // a guest
	})
	if i < 0 {
		return out, errNotYours
	}
	at := places[i]
	if at.GetCustomerId() != "" {
		id := uuid.MustParse(at.GetCustomerId())
		out.row.CustomerID = &id
	}
	for _, c := range []struct {
		id   string
		from []*supportv1.HelpThing
		to   **uuid.UUID
	}{{req.GetProjectId(), at.GetProjects(), &out.row.ProjectID}, {req.GetDomainId(), at.GetDomains(), &out.row.DomainID}, {req.GetBillId(), at.GetBills(), &out.row.InvoiceID}} {
		if c.id == "" {
			continue
		}
		j := slices.IndexFunc(c.from, func(t *supportv1.HelpThing) bool { return t.GetId() == c.id })
		if j < 0 {
			return out, errNotYours
		}
		id := uuid.MustParse(c.id)
		*c.to, out.row.About = &id, c.from[j].GetName()
	}
	return out, nil
}

func readText(text string) (string, error) {
	text, err := form.Paragraphs("your text", text, maxText)
	if err == nil && text == "" {
		err = form.Invalid("write something")
	}
	return text, err
}

// begin inserts a ticket with its first message.
func begin(ctx context.Context, q *db.Queries, a asks, kind string, by uuid.UUID, name string) (db.Ticket, uuid.UUID, error) {
	a.row.Number, a.row.Thread = newTicket()
	t, err := q.InsertTicket(ctx, a.row)
	if err != nil {
		return t, uuid.Nil, err
	}
	id, err := q.InsertTicketMessage(ctx, db.InsertTicketMessageParams{TicketID: t.ID, Kind: kind, UserID: &by, Name: name, Body: a.body, Now: a.row.Now})
	return t, id, err
}

// along puts what comes with a message into it.
func (s *Service) along(ctx context.Context, q *db.Queries, message, user uuid.UUID, files []string, secret string) error {
	if _, err := send(ctx, q, message, user, files); err != nil {
		return err
	}
	return s.keepSecret(ctx, q, message, secret)
}

// asked keeps a ticket that somebody asked for themselves, and tells the staff.
func (s *Service) asked(ctx context.Context, tx pgx.Tx, q *db.Queries, a asks, p *auth.Principal) (db.Ticket, error) {
	now := s.cfg.Now()
	n, err := q.CountAsked(ctx, db.CountAskedParams{UserID: p.UserID, Since: now.Add(-24 * time.Hour)})
	if err != nil {
		return db.Ticket{}, err
	}
	if n >= askedADay {
		return db.Ticket{}, connect.NewError(connect.CodeResourceExhausted, "you have asked very often today: add to one of your tickets, or try again tomorrow")
	}
	if a.row.CustomerID == nil && a.row.ProjectID != nil {
		// A guest asks: whose the project is, the owners and the staff know.
		project, err := q.GetHostingAccount(ctx, *a.row.ProjectID)
		if err != nil {
			return db.Ticket{}, err
		}
		a.row.CustomerID = project.CustomerID
	}
	if a.row.CustomerID != nil {
		c, err := q.GetCustomer(ctx, *a.row.CustomerID)
		if err != nil {
			return db.Ticket{}, err
		}
		a.customer = c.Name
	}
	h, err := s.host(ctx, q, a.row.CustomerID)
	if err != nil {
		return db.Ticket{}, err
	}
	a.row.AskedBy, a.row.State, a.row.Now, a.row.Language = &p.UserID, stateOpen, now, h.Language
	t, message, err := begin(ctx, q, a, kindCustomer, p.UserID, p.Name)
	if err != nil {
		return t, err
	}
	if err := s.along(ctx, q, message, p.UserID, a.files, a.secret); err != nil {
		return t, err
	}
	if err := q.AddTicketPerson(ctx, db.AddTicketPersonParams{TicketID: t.ID, UserID: p.UserID}); err != nil {
		return t, err
	}
	return t, s.tellStaff(ctx, tx, q, news{ticket: t, isNew: true, customer: a.customer, name: p.Name, body: a.body})
}

// AskForHelp implements the HelpService.
func (s *Service) AskForHelp(ctx context.Context, req *supportv1.AskForHelpRequest) (*supportv1.AskForHelpResponse, error) {
	p, _, err := person(ctx)
	if err != nil {
		return nil, err
	}
	out := &supportv1.AskForHelpResponse{}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		set, err := settingsOf(ctx, q)
		if err != nil {
			return err
		}
		if !set.Offered {
			return errNotOffered
		}
		places, err := placesOf(ctx, q, p.UserID)
		if err != nil {
			return err
		}
		a, err := readAsk(places, req)
		if err != nil {
			return err
		}
		if ok, _ := s.writes.AllowPerson(p.UserID); !ok {
			return errOften
		}
		t, err := s.asked(ctx, tx, q, a, p)
		out.Id, out.Number = t.ID.String(), t.Number
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "take a question", err)
	}
	return out, nil
}

// mine locks a ticket that somebody may read.
func mine(ctx context.Context, q *db.Queries, id string, user uuid.UUID) (db.MyTicketRow, error) {
	at, err := ticketID(id)
	if err != nil {
		return db.MyTicketRow{}, err
	}
	t, err := q.LockTicket(ctx, at)
	if t, err = whereItIs(ctx, q, t, err); store.IsNotFound(err) {
		return db.MyTicketRow{}, errNoTicket
	} else if err != nil {
		return db.MyTicketRow{}, err
	}
	r, err := q.MyTicket(ctx, db.MyTicketParams{ID: t.ID, UserID: user})
	if store.IsNotFound(err) {
		err = errNoTicket
	}
	return r, err
}

// AnswerMyTicket implements the HelpService.
func (s *Service) AnswerMyTicket(ctx context.Context, req *supportv1.AnswerMyTicketRequest) (*supportv1.AnswerMyTicketResponse, error) {
	p, _, err := person(ctx)
	if err != nil {
		return nil, err
	}
	body, err := readText(req.GetText())
	if err != nil {
		return nil, err
	}
	secret, err := readSecret(req.GetSecret())
	if err != nil {
		return nil, err
	}
	out, now := &supportv1.AnswerMyTicketResponse{}, s.cfg.Now()
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		r, err := mine(ctx, q, req.GetId(), p.UserID)
		if err != nil {
			return err
		}
		if ok, _ := s.writes.AllowPerson(p.UserID); !ok {
			return errOften
		}
		t := r.Ticket
		if t.State == stateClosed && t.Since.Before(now.Add(-goesOnFor)) {
			a := asks{body: body, files: req.GetFileIds(), secret: secret, row: db.InsertTicketParams{
				CustomerID: t.CustomerID, Topic: t.Topic, Subject: t.Subject, ProjectID: t.ProjectID, DomainID: t.DomainID, InvoiceID: t.InvoiceID, About: t.About, Follows: &t.ID,
			}}
			t, err = s.asked(ctx, tx, q, a, p)
			out.Id = t.ID.String()
			return err
		}
		if err := arrives(ctx, q, &t); err != nil {
			return err
		}
		out.Id = t.ID.String()
		message, err := q.InsertTicketMessage(ctx, db.InsertTicketMessageParams{TicketID: t.ID, Kind: kindCustomer, UserID: &p.UserID, Name: p.Name, Body: body, Now: now})
		if err != nil {
			return err
		}
		if err := s.along(ctx, q, message, p.UserID, req.GetFileIds(), secret); err != nil {
			return err
		}
		if err := q.AddTicketPerson(ctx, db.AddTicketPersonParams{TicketID: t.ID, UserID: p.UserID}); err != nil {
			return err
		}
		if err := q.SetTicketState(ctx, db.SetTicketStateParams{ID: t.ID, State: stateOpen, Now: now}); err != nil {
			return err
		}
		customer := ""
		if t.CustomerID != nil {
			c, err := q.GetCustomer(ctx, *t.CustomerID)
			if err != nil {
				return err
			}
			customer = c.Name
		}
		return s.tellStaff(ctx, tx, q, news{ticket: t, customer: customer, name: p.Name, body: body})
	})
	if err != nil {
		return nil, s.fail(ctx, "take an answer to a ticket", err)
	}
	return out, nil
}

// CloseMyTicket implements the HelpService.
func (s *Service) CloseMyTicket(ctx context.Context, req *supportv1.CloseMyTicketRequest) (*supportv1.CloseMyTicketResponse, error) {
	p, _, err := person(ctx)
	if err != nil {
		return nil, err
	}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		r, err := mine(ctx, q, req.GetId(), p.UserID)
		if err != nil {
			return err
		}
		return q.SetTicketState(ctx, db.SetTicketStateParams{ID: r.Ticket.ID, State: stateClosed, Now: s.cfg.Now()})
	})
	if err != nil {
		return nil, s.fail(ctx, "close a ticket", err)
	}
	return &supportv1.CloseMyTicketResponse{}, nil
}

// RateMyTicket implements the HelpService.
func (s *Service) RateMyTicket(ctx context.Context, req *supportv1.RateMyTicketRequest) (*supportv1.RateMyTicketResponse, error) {
	p, _, err := person(ctx)
	if err != nil {
		return nil, err
	}
	why, err := form.Paragraphs("your text", req.GetWhy(), maxWhy)
	if err != nil {
		return nil, err
	}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		r, err := mine(ctx, q, req.GetId(), p.UserID)
		if err != nil {
			return err
		}
		if r.Ticket.State != stateClosed {
			return connect.NewError(connect.CodeFailedPrecondition, "this ticket is not closed yet")
		}
		return q.RateTicket(ctx, db.RateTicketParams{ID: r.Ticket.ID, Helped: req.GetHelped(), Why: why})
	})
	if err != nil {
		return nil, s.fail(ctx, "keep whether a ticket has helped", err)
	}
	return &supportv1.RateMyTicketResponse{}, nil
}
