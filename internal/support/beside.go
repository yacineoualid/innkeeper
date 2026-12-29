// SPDX-License-Identifier: AGPL-3.0-only

package support

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	supportv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/support/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// mostBeside is how many projects and domains stand beside a ticket, and mostOthers how many of the
	// customer's other tickets.
	mostBeside = 20
	mostOthers = 10
	// mostJobs is of how many scheduled jobs the server is asked, and askJobs how long it may take for each.
	mostJobs = 10
	askJobs  = 3 * time.Second
	// lastDay is what counts as just now.
	lastDay = 24 * time.Hour
	// mostTogether is how many tickets get the same answer in one go.
	mostTogether  = 100
	maxAnswerName = 100
)

func optionalTime(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

// ReadBeside implements the BesideService.
func (s *Service) ReadBeside(ctx context.Context, req *supportv1.ReadBesideRequest) (*supportv1.ReadBesideResponse, error) {
	p, _, err := staffMember(ctx)
	if err != nil {
		return nil, err
	}
	id, err := ticketID(req.GetTicketId())
	if err != nil {
		return nil, err
	}
	out := &supportv1.ReadBesideResponse{}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if id, err = q.WhereTicketIs(ctx, id); store.IsNotFound(err) {
			return errNoTicket
		} else if err != nil {
			return err
		}
		rows, err := q.ListTickets(ctx, db.ListTicketsParams{ID: &id, Most: 1})
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return errNoTicket
		}
		if err := s.othersOf(ctx, q, rows[0], out); err != nil {
			return err
		}
		if err := s.projectsBeside(ctx, q, rows[0].Ticket, out); err != nil || rows[0].Ticket.CustomerID == nil {
			return err
		}
		return s.customerBeside(ctx, q, *rows[0].Ticket.CustomerID, p, out)
	})
	if err != nil {
		return nil, s.fail(ctx, "read what is known about whoever asks", err)
	}
	return out, nil
}

// othersOf adds the other tickets of a customer, or from the address of whoever wrote.
func (s *Service) othersOf(ctx context.Context, q *db.Queries, r db.ListTicketsRow, out *supportv1.ReadBesideResponse) error {
	p := db.ListTicketsParams{CustomerID: r.Ticket.CustomerID, ResellerID: r.Ticket.ResellerID, Newest: true, Most: mostOthers + 1}
	if p.CustomerID == nil {
		if r.Writer == "" {
			return nil
		}
		p.Writer = r.Writer
	}
	rows, err := q.ListTickets(ctx, p)
	for _, o := range rows {
		if o.Ticket.ID != r.Ticket.ID && len(out.Others) < mostOthers {
			out.Others = append(out.Others, ticketMessage(o))
		}
	}
	return err
}

// sentence makes one of what an alert says.
func sentence(s string) string {
	first, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(first)) + s[n:] + "."
}

func (s *Service) projectsBeside(ctx context.Context, q *db.Queries, t db.Ticket, out *supportv1.ReadBesideResponse) error {
	if t.CustomerID == nil && t.ProjectID == nil {
		return nil
	}
	now := s.cfg.Now()
	projects, err := q.BesideProjects(ctx, db.BesideProjectsParams{CustomerID: t.CustomerID, ProjectID: t.ProjectID, Most: mostBeside})
	if err != nil {
		return err
	}
	troubles, err := q.BesideTroubles(ctx, db.BesideTroublesParams{CustomerID: t.CustomerID, ProjectID: t.ProjectID, Since: now.Add(-lastDay)})
	if err != nil {
		return err
	}
	for _, x := range troubles {
		text := sentence(x.Words)
		if x.Kind == "backup" {
			if text = "The backup failed."; x.Words == "incomplete" {
				text = "The backup is not complete."
			}
		}
		m := &supportv1.BesideTrouble{Project: x.Project, Text: text, BeganAt: timestamppb.New(x.BeganAt), EndedAt: optionalTime(x.EndedAt)}
		if x.ProjectID != uuid.Nil {
			m.ProjectId = x.ProjectID.String()
		} else if plans.Held(ctx) {
			m.Text = "The server that these projects are on has trouble. Your host has heard of it." // more is not theirs to know
		}
		out.Troubles = append(out.Troubles, m)
	}
	for _, a := range projects {
		m := &supportv1.BesideProject{Id: a.ID.String(), Name: a.Name, Plan: a.Plan, SuspendedFor: a.SuspendedFor}
		if a.Suspended {
			m.SuspendedAt = timestamppb.New(a.SuspendedAt)
		}
		out.Projects = append(out.Projects, m)
		out.MoreProjects = uint32(a.Total) - uint32(len(projects)) //nolint:gosec // counted
	}
	return nil
}

// failedRuns are the ends of a job's run that nobody wished for, for people.
var failedRuns = map[agentv1.ProcessRun_State]string{
	agentv1.ProcessRun_STATE_FAILED:        "failed",
	agentv1.ProcessRun_STATE_TIMED_OUT:     "was ended at its time limit",
	agentv1.ProcessRun_STATE_OUT_OF_MEMORY: "ran out of memory",
}

// ReadBesideJobs implements the BesideService.
func (s *Service) ReadBesideJobs(ctx context.Context, req *supportv1.ReadBesideJobsRequest) (*supportv1.ReadBesideJobsResponse, error) {
	id, err := ticketID(req.GetTicketId())
	if err != nil {
		return nil, err
	}
	q := s.store.Queries()
	t, err := q.GetTicket(ctx, id)
	if store.IsNotFound(err) {
		return nil, errNoTicket
	}
	if err != nil {
		return nil, s.fail(ctx, "read a ticket", err)
	}
	jobs, err := q.BesideJobs(ctx, db.BesideJobsParams{CustomerID: t.CustomerID, ProjectID: t.ProjectID, Most: mostJobs})
	if err != nil {
		return nil, s.fail(ctx, "list the jobs of whoever asks", err)
	}
	out, silent := &supportv1.ReadBesideJobsResponse{}, map[uuid.UUID]bool{}
	since := s.cfg.Now().Add(-lastDay)
	for _, j := range jobs {
		var runs *agentv1.ListProcessRunsResponse
		if !silent[j.NodeID] {
			from := since
			if j.CreatedAt.After(from) {
				from = j.CreatedAt // one before it could have had its name
			}
			resp, err := s.cfg.Ask(ctx, j.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ListProcessRuns{
				ListProcessRuns: &agentv1.ListProcessRunsRequest{Account: j.Project, Name: j.Name, Since: timestamppb.New(from)},
			}}, askJobs)
			if runs = resp.GetListProcessRuns(); err != nil {
				silent[j.NodeID] = true
			}
			if resp.GetError().GetCode() == agentv1.AgentError_CODE_NOT_FOUND {
				continue // it is so new that the server has not heard of it
			}
		}
		if runs == nil {
			if !slices.Contains(out.GetUnknown(), j.Project) {
				out.Unknown = append(out.Unknown, j.Project)
			}
			continue
		}
		if m := troubleOf(runs.GetRuns()); m != nil {
			m.ProjectId, m.Project, m.Text = j.ProjectID.String(), j.Project, fmt.Sprintf("The job “%s” %s.", j.Name, m.GetText())
			out.Troubles = append(out.Troubles, m)
		}
	}
	return out, nil
}

// troubleOf says how a job failed the last time, and how often. It is nil if it did not.
func troubleOf(runs []*agentv1.ProcessRun) *supportv1.BesideTrouble {
	var last *agentv1.ProcessRun
	n := 0
	for _, r := range runs { // the newest first
		if failedRuns[r.GetState()] != "" {
			last, n = cmp.Or(last, r), n+1
		}
	}
	if last == nil {
		return nil
	}
	text := failedRuns[last.GetState()]
	if n > 1 {
		text += fmt.Sprintf(". %d of its last %d runs went wrong", n, len(runs))
	}
	return &supportv1.BesideTrouble{Text: text, BeganAt: last.GetStartedAt(), EndedAt: cmp.Or(last.GetEndedAt(), last.GetStartedAt())}
}

// customerBeside adds what is known of the customer. Sums are only for those who may see bills, and that there
// are any only for those who sell to them.
func (s *Service) customerBeside(ctx context.Context, q *db.Queries, id uuid.UUID, p *auth.Principal, out *supportv1.ReadBesideResponse) error {
	c, err := q.GetCustomer(ctx, id)
	if err != nil {
		return err
	}
	out.CustomerSince = timestamppb.New(c.CreatedAt)
	domains, err := q.BesideDomains(ctx, db.BesideDomainsParams{CustomerID: id, Most: mostBeside})
	if err != nil {
		return err
	}
	for _, d := range domains {
		out.Domains = append(out.Domains, &supportv1.BesideDomain{Id: d.ID.String(), Name: d.Name, ExpiresAt: optionalTime(d.EndsAt)})
		out.MoreDomains = uint32(d.Total) - uint32(len(domains)) //nolint:gosec // counted
	}
	from, err := q.SellerOfCustomer(ctx, id)
	if err != nil {
		return err
	}
	// Those of whoever sells to them, and nobody else's: the host sees nothing of what a reseller sells.
	sums := p.Can(auth.PermBillingRead)
	if plans.Held(ctx) != (from.ResellerID != nil) {
		return nil
	}
	if from.ResellerID != nil {
		role, err := q.RoleInFirm(ctx, db.RoleInFirmParams{ResellerID: *from.ResellerID, UserID: p.UserID})
		if err != nil && !store.IsNotFound(err) {
			return err
		}
		sums = auth.ResellerCan(role, auth.PermBillingRead)
	}
	today, err := sales.Today(ctx, q, from.ID, s.cfg.Now())
	if err != nil {
		return err
	}
	late, err := q.LateBills(ctx, db.LateBillsParams{SellerID: from.ID, Today: today, CustomerID: &id})
	if err != nil {
		return err
	}
	for _, b := range late {
		m := &supportv1.BesideBill{Id: b.ID.String(), Number: b.Number, DueOn: timestamppb.New(b.DueOn)}
		if sums {
			m.Owed = form.Message(b.Owed, b.Currency)
		}
		out.LateBills = append(out.LateBills, m)
	}
	return nil
}

var errNotJoined = connect.NewError(connect.CodeFailedPrecondition, "only two tickets of the same customer can become one, or two that the same address wrote. Say first whose they are")

var errGuest = connect.NewError(connect.CodeFailedPrecondition, "somebody asked in one of these tickets who only works in one project, and would read what is not for them. Answer each on its own")

// JoinTickets implements the BesideService.
func (s *Service) JoinTickets(ctx context.Context, req *supportv1.JoinTicketsRequest) (*supportv1.JoinTicketsResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if req.GetFromId() == req.GetIntoId() {
			return form.Invalid("choose two tickets")
		}
		// In the same order for everybody, so that no two wait for each other.
		ids := []string{req.GetFromId(), req.GetIntoId()}
		slices.Sort(ids)
		both := map[string]db.Ticket{}
		for _, id := range ids {
			t, err := locked(ctx, q, id)
			if err != nil {
				return err
			}
			both[id] = t
		}
		from, into := both[req.GetFromId()], both[req.GetIntoId()]
		if from.ID == into.ID {
			return form.Invalid("these two are one already")
		}
		if ok, err := sameWriter(ctx, q, from, into); err != nil {
			return err
		} else if !ok {
			return errNotJoined
		}
		if from.AskedBy == nil || into.AskedBy == nil || *from.AskedBy != *into.AskedBy {
			if guest, err := q.GuestAsked(ctx, []uuid.UUID{from.ID, into.ID}); err != nil {
				return err
			} else if guest {
				return errGuest
			}
		}
		return s.join(ctx, q, by, from, into)
	})
	if err != nil {
		return nil, s.fail(ctx, "join two tickets", err)
	}
	return &supportv1.JoinTicketsResponse{}, nil
}

// sameWriter reports whether two tickets belong to the same people.
func sameWriter(ctx context.Context, q *db.Queries, a, b db.Ticket) (bool, error) {
	if a.CustomerID != nil || b.CustomerID != nil {
		return a.CustomerID != nil && b.CustomerID != nil && *a.CustomerID == *b.CustomerID, nil
	}
	first, err := q.TicketWriters(ctx, a.ID)
	if err != nil {
		return false, err
	}
	second, err := q.TicketWriters(ctx, b.ID)
	return len(first) > 0 && len(second) > 0 && first[0].Email == second[0].Email, err
}

func (s *Service) join(ctx context.Context, q *db.Queries, by form.Caller, from, into db.Ticket) error {
	now := s.cfg.Now()
	// Whoever waits, waits on.
	state, since := into.State, into.Since
	rank := map[string]int{stateOpen: 0, stateAnswered: 1, stateClosed: 2}
	switch {
	case rank[from.State] < rank[into.State]:
		state, since = from.State, from.Since
	case from.State == into.State && from.Since.Before(into.Since):
		since = from.Since
	}
	// What is secret goes with its message, before the ticket is closed that it was in.
	if err := errors.Join(
		q.MoveTicketMessages(ctx, db.MoveTicketMessagesParams{FromID: from.ID, IntoID: into.ID}),
		q.MoveTicketEmails(ctx, db.MoveTicketEmailsParams{FromID: from.ID, IntoID: into.ID}),
		q.MoveTicketPeople(ctx, db.MoveTicketPeopleParams{FromID: from.ID, IntoID: into.ID}),
		q.MoveTicketWriters(ctx, db.MoveTicketWritersParams{FromID: from.ID, IntoID: into.ID}),
		q.DeleteTicketDrafts(ctx, from.ID),
		q.LeadTicketsTo(ctx, db.LeadTicketsToParams{FromID: from.ID, IntoID: into.ID}),
		q.CloseJoinedTicket(ctx, db.CloseJoinedTicketParams{ID: from.ID, IntoID: into.ID, Now: now}),
		q.SetJoinedTicket(ctx, db.SetJoinedTicketParams{ID: into.ID, State: state, Since: since, Now: now, TakenBy: from.TakenBy, OnTop: from.OnTop, FirstAnswerAt: from.FirstAnswerAt}),
		// With the number, so that it is still found.
		q.InsertTicketRemark(ctx, db.InsertTicketRemarkParams{TicketID: into.ID, Body: fmt.Sprintf("The ticket %s, “%s”, is in this one now.", from.Number, from.Subject), Now: now}),
	); err != nil {
		return err
	}
	return by.Record(ctx, q, audit.ActionTicketsJoined, "ticket", into.ID, now, map[string]string{"number": into.Number, "from": from.Number})
}

// AnswerTogether implements the BesideService.
func (s *Service) AnswerTogether(ctx context.Context, req *supportv1.AnswerTogetherRequest) (*supportv1.AnswerTogetherResponse, error) {
	p, by, err := staffMember(ctx)
	if err != nil {
		return nil, err
	}
	text, err := readText(req.GetText())
	if err != nil {
		return nil, err
	}
	if n := len(req.GetTickets()); n == 0 || n > mostTogether {
		return nil, form.Invalid("choose up to a hundred tickets")
	}
	// Nobody is to read "Dear {name}": it is seen before the first answer leaves.
	q := s.store.Queries()
	for _, r := range req.GetTickets() {
		_, missing, err := s.fill(ctx, q, r.GetTicketId(), text)
		if err != nil && connect.CodeOf(err) != connect.CodeNotFound { // below, those that are deleted are left out
			return nil, s.fail(ctx, "fill in an answer", err)
		}
		if missing != "" {
			return nil, form.Invalid("%s", missing)
		}
	}
	out := &supportv1.AnswerTogetherResponse{}
	for _, r := range req.GetTickets() {
		number, meanwhile := "", ""
		err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
			t, err := locked(ctx, q, r.GetTicketId())
			if err != nil {
				return err
			}
			body, _, err := s.fill(ctx, q, r.GetTicketId(), text)
			if err != nil {
				return err
			}
			number = t.Number
			meanwhile, err = s.answer(ctx, tx, q, p, by, t, body, r.GetSeenId(), req.GetClose(), nil)
			return err
		})
		switch {
		case connect.CodeOf(err) == connect.CodeNotFound: // somebody has deleted it
		case err != nil:
			// Those before have it already: whoever answers sees which.
			return nil, s.fail(ctx, "answer several tickets", err)
		case meanwhile != "":
			out.LeftOut = append(out.LeftOut, number)
		default:
			out.Answered++
		}
	}
	return out, nil
}

// fill puts in the words of a saved answer. missing says what is not known, for people.
func (s *Service) fill(ctx context.Context, q *db.Queries, id, text string) (filled, missing string, err error) {
	if !strings.Contains(text, "{") {
		return text, "", nil
	}
	at, err := ticketID(id)
	if err != nil {
		return "", "", err
	}
	rows, err := q.ListTickets(ctx, db.ListTicketsParams{ID: &at, Most: 1})
	if err != nil {
		return "", "", err
	}
	if len(rows) == 0 {
		return "", "", errNoTicket
	}
	r := rows[0]
	project := ""
	if r.Ticket.ProjectID != nil {
		project = r.Ticket.About
	}
	var known []string
	for _, w := range [][2]string{{"{name}", cmp.Or(r.AskedByName, r.WriterName)}, {"{customer}", r.CustomerName}, {"{number}", r.Ticket.Number}, {"{project}", project}} {
		switch {
		case w[1] != "":
			known = append(known, w[0], w[1])
		case strings.Contains(text, w[0]):
			// It stays, so that whoever answers sees it.
			missing = cmp.Or(missing, fmt.Sprintf("nobody knows what to put in for %s in %s", w[0], r.Ticket.Number))
		}
	}
	return strings.NewReplacer(known...).Replace(text), missing, nil
}

// ListSavedAnswers implements the BesideService.
func (s *Service) ListSavedAnswers(ctx context.Context, req *supportv1.ListSavedAnswersRequest) (*supportv1.ListSavedAnswersResponse, error) {
	if _, _, err := staffMember(ctx); err != nil {
		return nil, err
	}
	q, language := s.store.Queries(), "en"
	of, err := parseID(req.GetResellerId())
	if err != nil {
		return nil, err
	}
	if req.GetTicketId() != "" {
		at, err := ticketID(req.GetTicketId())
		if err != nil {
			return nil, err
		}
		rows, err := q.ListTickets(ctx, db.ListTicketsParams{ID: &at, Most: 1})
		if err == nil && len(rows) == 0 {
			err = errNoTicket
		}
		if err != nil {
			return nil, s.fail(ctx, "read a ticket", err)
		}
		language = rows[0].Ticket.Language
		if plans.Held(ctx) {
			of = rows[0].Ticket.ResellerID
		}
	}
	rows, err := q.ListSavedAnswers(ctx, db.ListSavedAnswersParams{Language: language, ResellerID: of})
	if err != nil {
		return nil, s.fail(ctx, "list the saved answers", err)
	}
	out := &supportv1.ListSavedAnswersResponse{}
	for _, r := range rows {
		a := &supportv1.SavedAnswer{Id: r.ID.String(), Name: r.Name, Language: r.Language, Text: r.Body}
		if req.GetTicketId() != "" {
			if a.Text, _, err = s.fill(ctx, q, req.GetTicketId(), r.Body); err != nil {
				return nil, s.fail(ctx, "fill in a saved answer", err)
			}
		}
		out.Answers = append(out.Answers, a)
	}
	return out, nil
}

var errNoAnswer = connect.NewError(connect.CodeNotFound, "this answer is not saved any more")

// SaveSavedAnswer implements the BesideService.
func (s *Service) SaveSavedAnswer(ctx context.Context, req *supportv1.SaveSavedAnswerRequest) (*supportv1.SaveSavedAnswerResponse, error) {
	a := req.GetAnswer()
	name, err := form.Line("a name", a.GetName(), 1, maxAnswerName)
	if err != nil {
		return nil, err
	}
	if _, ok := languages[a.GetLanguage()]; !ok {
		return nil, form.Invalid("choose a language")
	}
	body, err := readText(a.GetText())
	if err != nil {
		return nil, err
	}
	of, err := parseID(req.GetResellerId())
	if err != nil {
		return nil, err
	}
	out, q, now := &supportv1.SaveSavedAnswerResponse{Id: a.GetId()}, s.store.Queries(), s.cfg.Now()
	if a.GetId() == "" {
		id, ierr := q.AddSavedAnswer(ctx, db.AddSavedAnswerParams{Name: name, Language: a.GetLanguage(), Body: body, ResellerID: of, Now: now})
		out.Id, err = id.String(), ierr
	} else {
		id, perr := uuid.Parse(a.GetId())
		if perr != nil {
			return nil, errNoAnswer
		}
		n, cerr := q.ChangeSavedAnswer(ctx, db.ChangeSavedAnswerParams{ID: id, ResellerID: of, Name: name, Language: a.GetLanguage(), Body: body, Now: now})
		if err = cerr; err == nil && n == 0 {
			err = errNoAnswer
		}
	}
	if store.IsUniqueViolation(err) {
		return nil, connect.NewError(connect.CodeAlreadyExists, "there is an answer with this name in this language already")
	}
	if err != nil {
		return nil, s.fail(ctx, "save an answer", err)
	}
	return out, nil
}

// DeleteSavedAnswer implements the BesideService.
func (s *Service) DeleteSavedAnswer(ctx context.Context, req *supportv1.DeleteSavedAnswerRequest) (*supportv1.DeleteSavedAnswerResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoAnswer
	}
	of, err := parseID(req.GetResellerId())
	if err != nil {
		return nil, err
	}
	n, err := s.store.Queries().DeleteSavedAnswer(ctx, db.DeleteSavedAnswerParams{ID: id, ResellerID: of})
	if err == nil && n == 0 {
		err = errNoAnswer
	}
	if err != nil {
		return nil, s.fail(ctx, "delete a saved answer", err)
	}
	return &supportv1.DeleteSavedAnswerResponse{}, nil
}
