// SPDX-License-Identifier: AGPL-3.0-only

// Package notices writes to people when something needs them: to those who run
// the installation (ADR-0028, decision 10), and to customers about their own
// projects (ADR-0034, decision 20). An email is a job, added in the same
// transaction as what it is about, and is tried again for some hours if the
// relay does not take it.
package notices

import (
	"cmp"
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// eventEmail is an email to one person. Its subject is the user's ID; its data
// has the email's subject and text, which the Jobs page shows to
// administrators, and whom they are written to as, about what.
const eventEmail = "notice.email"

// staffRoles are the roles on the staff that are written to.
var staffRoles = []string{auth.RoleOwner, auth.RoleSysadmin, auth.RoleBilling, auth.RoleSupport}

// Publisher adds events to a transaction; *jobs.Runner is one.
type Publisher interface {
	Publish(ctx context.Context, tx pgx.Tx, e jobs.Event) error
}

// Config configures the service.
type Config struct {
	// Keyring opens the relay's password.
	Keyring *secrets.Keyring
	Events  Publisher
	// PublicURL is the panel's address, for links and the test email.
	PublicURL string
	// Brands are the names under which the host is known (ADR-0067).
	Brands *brands.Book
	// Host is who hosts a customer, whose name their emails come from, or with uuid.Nil whoever is
	// at the address of a brand. Nil for nobody whom people know.
	Host func(ctx context.Context, q *db.Queries, customer uuid.UUID) (suspend.Host, error)
	// Now is the clock.
	Now func() time.Time
	// Roots are the certificate authorities that a relay's may be from; nil
	// means the system's.
	Roots *x509.CertPool
}

// Service sends emails.
type Service struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger
}

// New returns the service. Subscribe its Subscribers to the job runner.
func New(st *store.Store, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Brands == nil {
		cfg.Brands = brands.NewBook(st, cfg.PublicURL, log)
	}
	return &Service{store: st, cfg: cfg, log: log}
}

// Kind is what a notice is about, as the database has it. People choose which
// they want.
type Kind string

// The kinds of notices. Those about servers, updates, reports and billing are for the staff only.
const (
	Sites   Kind = "sites"
	Space   Kind = "space"
	Limits  Kind = "limits"
	Backups Kind = "backups"
	Servers Kind = "servers"
	Updates Kind = "updates"
	Mail    Kind = "mail"
	// Reports are those of what is wrong with something that is hosted here (ADR-0052): for
	// those who can suspend a project.
	Reports Kind = "reports"
	// Billing is about sales and taxes: for owners, and those who do the billing.
	Billing Kind = "billing"
	// Those about tickets (ADR-0054): new ones by their topic, and what is new in those that
	// somebody looks after.
	TicketsTrouble Kind = "tickets_trouble"
	TicketsBilling Kind = "tickets_billing"
	TicketsOther   Kind = "tickets_other"
	TicketsMine    Kind = "tickets_mine"
)

// aboutTickets are who of the staff hears of tickets.
var aboutTickets = map[Kind][]string{
	TicketsTrouble: {auth.RoleOwner, auth.RoleSysadmin, auth.RoleSupport},
	TicketsBilling: {auth.RoleOwner, auth.RoleBilling, auth.RoleSupport},
	TicketsOther:   {auth.RoleOwner, auth.RoleSysadmin, auth.RoleBilling, auth.RoleSupport},
	TicketsMine:    {auth.RoleOwner, auth.RoleSysadmin, auth.RoleBilling, auth.RoleSupport},
}

// Person is somebody who can be written to.
type Person struct {
	ID    uuid.UUID
	Email string
	// Role is theirs on the staff, or in the customer.
	Role string
	// Customer is nil for the staff.
	Customer     *uuid.UUID
	CustomerName string
	// Reseller says that the customer is one, whose people hear of the tickets of their customers. Sells
	// says that they sell here, or did so: then their owners hear of these sales, as the host's do of its own.
	Reseller, Sells bool
	// Chosen is what they said they want, or do not want.
	Chosen map[Kind]bool
}

// Wants reports whether they want to hear about something. Whoever did not
// choose does, but for a customer's members: its owners do. Of tickets, all hear who answer them.
func (p Person) Wants(k Kind) bool {
	if !p.hears(k) {
		return false
	}
	if wanted, ok := p.Chosen[k]; ok {
		return wanted
	}
	return p.Customer == nil || p.Role == auth.CustomerOwner || aboutTickets[k] != nil
}

// hears reports whether something is their business: whoever does the billing hears of
// that and of tickets, whoever answers customers of tickets alone, and whoever runs the servers
// not of the billing.
func (p Person) hears(k Kind) bool {
	who, ticket := aboutTickets[k]
	switch {
	case ticket:
		if p.Customer != nil {
			return p.Reseller && auth.ResellerCan(p.Role, auth.PermSupportAnswer)
		}
		return slices.Contains(who, p.Role)
	case p.Customer != nil && k == Billing:
		return p.Sells && auth.ResellerCan(p.Role, auth.PermSalesManage)
	case p.Customer == nil && p.Role == auth.RoleSupport:
		return false
	case p.Customer != nil:
		return k != Reports
	case p.Role == auth.RoleBilling:
		return k == Billing
	}
	return k != Billing || p.Role == auth.RoleOwner
}

// People returns those who can hear about something: of the staff, or of a
// customer about its projects. If there is no relay, that is nobody.
func (s *Service) People(ctx context.Context, q *db.Queries, customer *uuid.UUID) ([]Person, error) {
	if ok, err := s.Emails(ctx, q); err != nil || !ok {
		return nil, err
	}
	return s.people(ctx, q, customer, uuid.Nil)
}

func (s *Service) people(ctx context.Context, q *db.Queries, customer *uuid.UUID, only uuid.UUID) ([]Person, error) {
	rows, err := q.NoticePeople(ctx, db.NoticePeopleParams{CustomerID: customer, StaffRoles: staffRoles, UserID: only})
	if err != nil {
		return nil, err
	}
	out := make([]Person, len(rows))
	for i, r := range rows {
		p := Person{ID: r.ID, Email: r.Email, Role: r.Role, Customer: customer, CustomerName: r.OrganizationName, Reseller: r.Reseller, Sells: r.Sells, Chosen: map[Kind]bool{}}
		for _, k := range r.Wanted {
			p.Chosen[Kind(k)] = true
		}
		for _, k := range r.Unwanted {
			p.Chosen[Kind(k)] = false
		}
		out[i] = p
	}
	return out, nil
}

// Notice is something to tell people.
type Notice struct {
	Subject, Text string
	// Kinds are what it is about; none for one that people get whatever they chose.
	Kinds []Kind
	// Language is the one of its text; empty for English.
	Language string
}

// Write has a notice sent to somebody once tx commits.
func (s *Service) Write(ctx context.Context, tx pgx.Tx, to Person, n Notice) error {
	kinds := make([]string, len(n.Kinds))
	for i, k := range n.Kinds {
		kinds[i] = string(k)
	}
	foot := s.footer(to, n)
	data := map[string]string{"subject": n.Subject, "text": n.Text + "\n" + foot, "foot": foot, "language": cmp.Or(n.Language, "en"), "kinds": strings.Join(kinds, ",")}
	if to.Customer != nil {
		data["customer"] = to.Customer.String()
	}
	return s.cfg.Events.Publish(ctx, tx, jobs.Event{Type: eventEmail, Subject: to.ID.String(), Data: data})
}

// footer says why somebody gets an email, and where to change that.
func (s *Service) footer(to Person, n Notice) string {
	if len(n.Kinds) == 0 {
		if n.Language == "de" {
			return "Sie bekommen diese E-Mail, gleich welche E-Mails Sie gewählt haben, weil Ihnen das Kundenkonto „" + to.CustomerName + "“ bei " + s.cfg.PublicURL + " gehört.\n"
		}
		return "You get this email, whichever emails you chose, as an owner of " + to.CustomerName + " at " + s.cfg.PublicURL + ".\n"
	}
	if to.Customer == nil {
		return "You get this email as one of those who run Innkeeper at " + s.cfg.PublicURL +
			". Which emails you get, you choose there under Your account: " + s.cfg.PublicURL + "/console/account\n"
	}
	if slices.ContainsFunc(n.Kinds, func(k Kind) bool { return aboutTickets[k] != nil || k == Billing }) {
		return "You get this email as one of those who look after the customers of " + to.CustomerName + " at " + s.cfg.PublicURL +
			". Which emails you get, you choose there under Your account: " + s.cfg.PublicURL + "/console/account\n"
	}
	return "You get this email about the projects of " + to.CustomerName + " at " + s.cfg.PublicURL +
		". Which emails you get, you choose there under Your account: " + s.cfg.PublicURL + "/panel/account\n"
}

// Send has a notice of one kind sent to all who want it: of the staff, or of a
// customer. It reports false if that is nobody, or if there is no relay.
func (s *Service) Send(ctx context.Context, tx pgx.Tx, q *db.Queries, customer *uuid.UUID, k Kind, subject, text string) (bool, error) {
	people, err := s.People(ctx, q, customer)
	if err != nil {
		return false, err
	}
	sent := false
	for _, p := range people {
		if !p.Wants(k) {
			continue
		}
		if err := s.Write(ctx, tx, p, Notice{Subject: subject, Text: text, Kinds: []Kind{k}}); err != nil {
			return false, err
		}
		sent = true
	}
	return sent, nil
}

// SendToStaff is Send to one person of the staff, if they want to hear of it.
func (s *Service) SendToStaff(ctx context.Context, tx pgx.Tx, q *db.Queries, user uuid.UUID, k Kind, subject, text string) (bool, error) {
	if ok, err := s.Emails(ctx, q); err != nil || !ok {
		return false, err
	}
	people, err := s.people(ctx, q, nil, user)
	if err != nil || len(people) == 0 || !people[0].Wants(k) {
		return false, err
	}
	return true, s.Write(ctx, tx, people[0], Notice{Subject: subject, Text: text, Kinds: []Kind{k}})
}

// SendToReseller is Send to those of a reseller's people whose business it is, such as those who answer
// tickets, or with user to one of them.
func (s *Service) SendToReseller(ctx context.Context, tx pgx.Tx, q *db.Queries, reseller, user uuid.UUID, k Kind, subject, text string) (bool, error) {
	if ok, err := s.Emails(ctx, q); err != nil || !ok {
		return false, err
	}
	people, err := s.people(ctx, q, &reseller, user)
	if err != nil {
		return false, err
	}
	sent := false
	for _, p := range people {
		if !p.Wants(k) {
			continue
		}
		if err := s.Write(ctx, tx, p, Notice{Subject: subject, Text: text, Kinds: []Kind{k}}); err != nil {
			return false, err
		}
		sent = true
	}
	return sent, nil
}

// Tell has an email sent to a customer's owners that they get whatever they chose. It
// reports false if there are none, or if there is no relay.
func (s *Service) Tell(ctx context.Context, tx pgx.Tx, q *db.Queries, customer uuid.UUID, subject, text string) (bool, error) {
	return s.TellOwners(ctx, tx, q, &customer, subject, text)
}

// TellInTheirs is Tell for a text in the language that the customer reads.
func (s *Service) TellInTheirs(ctx context.Context, tx pgx.Tx, q *db.Queries, customer uuid.UUID, subject, text string) (bool, error) {
	h, err := s.host(ctx, q, customer)
	if err != nil {
		return false, err
	}
	return s.tellOwners(ctx, tx, q, &customer, Notice{Subject: subject, Text: text, Language: h.Language})
}

// TellOwners is Tell to the owners of a customer, or with nil to those of the installation.
func (s *Service) TellOwners(ctx context.Context, tx pgx.Tx, q *db.Queries, customer *uuid.UUID, subject, text string) (bool, error) {
	return s.tellOwners(ctx, tx, q, customer, Notice{Subject: subject, Text: text})
}

func (s *Service) tellOwners(ctx context.Context, tx pgx.Tx, q *db.Queries, customer *uuid.UUID, n Notice) (bool, error) {
	people, err := s.People(ctx, q, customer)
	if err != nil {
		return false, err
	}
	owner := auth.CustomerOwner
	if customer == nil {
		owner = auth.RoleOwner
	}
	sent := false
	for _, p := range people {
		if p.Role != owner {
			continue
		}
		if err := s.Write(ctx, tx, p, n); err != nil {
			return false, err
		}
		sent = true
	}
	return sent, nil
}

// Subscribers returns the job that sends the emails.
func (s *Service) Subscribers() []jobs.Subscriber {
	return []jobs.Subscriber{{Name: "notices", Types: []string{eventEmail}, Handle: s.deliver}}
}

// deliver sends an email to a person whom it is still about, and who still
// wants it.
func (s *Service) deliver(ctx context.Context, e jobs.Event) error {
	id, err := uuid.Parse(e.Subject)
	if err != nil {
		return jobs.GiveUp(err)
	}
	var customer *uuid.UUID
	if c := e.Data["customer"]; c != "" {
		at, err := uuid.Parse(c)
		if err != nil {
			return jobs.GiveUp(err)
		}
		customer = &at
	}
	q := s.store.Queries()
	to, err := s.people(ctx, q, customer, id)
	if err != nil || len(to) == 0 {
		return err // they are gone, or have another role
	}
	// One from before an update of Innkeeper may have no kinds.
	kinds := strings.Split(e.Data["kinds"], ",")
	if e.Data["kinds"] != "" && !slices.ContainsFunc(kinds, func(k string) bool { return to[0].Wants(Kind(k)) }) {
		return nil
	}
	r, ok, err := setup.Relay(ctx, q, s.cfg.Keyring)
	if err != nil || !ok {
		return err // it was taken out of the settings
	}
	m := mailer.Email{To: to[0].Email, Subject: e.Data["subject"], Text: e.Data["text"], Foot: e.Data["foot"], Language: e.Data["language"], At: e.At}
	at := brands.Brand{ID: brands.First}
	if customer != nil {
		if at, err = s.cfg.Brands.OfCustomer(ctx, q, *customer); err != nil {
			return err
		}
		if err := s.fromHost(ctx, q, *customer, &m); err != nil {
			return err
		}
		s.dress(at, &m)
	}
	err = s.send(ctx, q, r, at, m)
	var why *mailer.Error
	if errors.As(err, &why) && why.Final {
		return jobs.GiveUp(err)
	}
	return err
}

func (s *Service) host(ctx context.Context, q *db.Queries, customer uuid.UUID) (suspend.Host, error) {
	if s.cfg.Host == nil {
		return suspend.Host{}, nil
	}
	return s.cfg.Host(ctx, q, customer)
}

// fromHost has an email come from who hosts here, and answers go there. A customer knows them, and
// not Innkeeper: an email about money from a name that nobody knows looks like fraud.
func (s *Service) fromHost(ctx context.Context, q *db.Queries, customer uuid.UUID, m *mailer.Email) error {
	h, err := s.host(ctx, q, customer)
	if err != nil {
		return err
	}
	m.From, m.ReplyTo = h.Name, h.Email
	return nil
}

// dress has an email be one of a brand: it comes from its name, and all links lead to its address
// (ADR-0067, decision 18). Whoever writes an email need not think of that, and nobody can forget it.
func (s *Service) dress(at brands.Brand, m *mailer.Email) {
	if at.IsFirst() {
		return
	}
	m.From = at.Name
	m.ReplyTo = cmp.Or(m.ReplyTo, at.Email)
	if s.cfg.PublicURL != "" {
		first := strings.TrimRight(s.cfg.PublicURL, "/")
		for _, t := range []*string{&m.Subject, &m.Text, &m.Foot, &m.Button.URL} {
			*t = strings.ReplaceAll(*t, first, at.URL)
		}
	}
}

// send sends an email from the address of a brand, or by the relay of the installation if it has none,
// and writes down what came of it.
func (s *Service) send(ctx context.Context, q *db.Queries, main mailer.Relay, at brands.Brand, m mailer.Email) error {
	r, own, err := brands.Relay(ctx, q, s.cfg.Keyring, main, at.ID)
	if err != nil {
		return err
	}
	r.Roots = s.cfg.Roots
	if !m.Person {
		// What somebody has written by hand looks like that.
		m.Look = at.InEmails(cmp.Or(m.From, "Innkeeper"))
		if m.Button.URL == "" {
			m.Button = m.Asks(strings.TrimRight(cmp.Or(at.URL, s.cfg.PublicURL), "/"))
		}
	}
	err = r.Send(ctx, m)
	now := s.cfg.Now()
	if err == nil {
		s.log.InfoContext(ctx, "an email was sent", "to", m.To, "subject", m.Subject, "relay", r.Host)
		// It is on its way whatever happens here: trying again would send it
		// twice.
		if own {
			err = q.SentForBrand(context.WithoutCancel(ctx), db.SentForBrandParams{BrandID: at.ID, Now: now})
		} else {
			err = q.SetEmailSent(context.WithoutCancel(ctx), db.SetEmailSentParams{Address: m.To, Now: now})
		}
		if err != nil {
			s.log.ErrorContext(ctx, "write down that an email was sent", "error", err)
		}
		return nil
	}
	var why *mailer.Error
	if !errors.As(err, &why) {
		return err
	}
	s.log.WarnContext(ctx, "an email could not be sent", "to", m.To, "subject", m.Subject, "relay", r.Host, "problem", why.Reason)
	if own && why.Address != "" {
		return err // nothing is wrong with the relay
	}
	if own {
		return errors.Join(err, q.FailedForBrand(ctx, db.FailedForBrandParams{BrandID: at.ID, Problem: why.Reason, Now: now}))
	}
	return errors.Join(err, q.SetEmailFailed(ctx, db.SetEmailFailedParams{Problem: why.Reason, RefusedAddress: why.Address, Now: now}))
}

// Emails reports whether there is a relay to send emails through.
func (s *Service) Emails(ctx context.Context, q *db.Queries) (bool, error) {
	_, ok, err := setup.Relay(ctx, q, s.cfg.Keyring)
	return ok, err
}

// Deliver sends an email to an address, now, for a job: its error ends the job if trying again cannot
// help. If there is no relay any longer, it fails. It comes from the brand that whoever gets it belongs
// to, and may say itself where answers go.
func (s *Service) Deliver(ctx context.Context, brand uuid.UUID, m mailer.Email) error {
	q := s.store.Queries()
	r, ok, err := setup.Relay(ctx, q, s.cfg.Keyring)
	if err != nil {
		return err
	}
	if !ok {
		return jobs.GiveUp(&mailer.Error{Reason: "there is no email relay in the settings any longer", Final: true})
	}
	at, err := s.cfg.Brands.Get(ctx, q, brand)
	if err != nil {
		return err
	}
	if m.From == "" {
		if err := s.fromHost(brands.With(ctx, at), q, uuid.Nil, &m); err != nil {
			return err
		}
	}
	s.dress(at, &m)
	m.At = s.cfg.Now()
	err = s.send(ctx, q, r, at, m)
	var why *mailer.Error
	if errors.As(err, &why) && why.Final {
		return jobs.GiveUp(err)
	}
	return err
}

// SendTest sends a test email to an address, now. Its error is for people.
func (s *Service) SendTest(ctx context.Context, address string) error {
	return s.sendTest(ctx, brands.Brand{ID: brands.First}, mailer.Email{
		To: address, Subject: "Innkeeper: a test email", Language: "en",
		Text: fmt.Sprintf("This email shows that Innkeeper at %s can write to you.\n\nIt writes to owners and system administrators when something is wrong, such as a failed backup, a full disk or a site that is down.\n", s.cfg.PublicURL),
	})
}

// SendTestOf is SendTest for a brand, as one that its customers get.
func (s *Service) SendTestOf(ctx context.Context, at brands.Brand, address string) error {
	m := mailer.Email{
		To: address, Subject: at.Name + ": a test email",
		Text: fmt.Sprintf("This is how emails from %s arrive. Links in them lead to %s.\n\nAn answer to this email goes where the answers of customers go.\n", at.Name, at.URL),
	}
	if err := s.fromHost(brands.With(ctx, at), s.store.Queries(), uuid.Nil, &m); err != nil {
		return err
	}
	s.dress(at, &m)
	return s.sendTest(ctx, at, m)
}

func (s *Service) sendTest(ctx context.Context, at brands.Brand, m mailer.Email) error {
	q := s.store.Queries()
	r, ok, err := setup.Relay(ctx, q, s.cfg.Keyring)
	if err != nil {
		return err
	}
	if !ok {
		return connect.NewError(connect.CodeFailedPrecondition, "there is no email relay in the settings yet: add one, and save it")
	}
	m.At = s.cfg.Now()
	err = s.send(ctx, q, r, at, m)
	var why *mailer.Error
	if errors.As(err, &why) {
		return connect.NewError(connect.CodeFailedPrecondition, why.Reason)
	}
	return err
}
