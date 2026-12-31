// SPDX-License-Identifier: AGPL-3.0-only

package find

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	findv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/find/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// looking is one search.
type looking struct {
	s     *Service
	q     *db.Queries
	w     whose
	words []string
	now   time.Time
}

// kind is a kind of thing that can be found.
type kind struct {
	// called are other words for it.
	called []string
	// sees says who can find it at all. What of it, the query is told.
	sees func(w whose) bool
	// first says that it is shown for a customer before somebody has typed anything.
	first bool
	find  func(ctx context.Context, l looking, f filter) ([]*findv1.Found, error)
}

// with is for what the staff and a reseller's people see with a permission, and nobody else.
func with(permission string) func(whose) bool {
	return func(w whose) bool { return w.sees(permission) }
}

// inProjects is for what is in projects, which everybody sees who is let into them.
func inProjects(w whose) bool {
	if w.own() {
		return len(w.projects) > 0
	}
	return w.can(auth.PermHostingRead)
}

// kinds are all that can be found, in the order in which they stand where they fit as well as each other.
var kinds = []kind{
	{called: []string{"customer", "client"}, sees: func(w whose) bool { return w.sees(auth.PermCustomersRead) && w.customer == nil }, find: customers},
	{called: []string{"person", "people", "user"}, sees: with(auth.PermPeopleRead), find: people},
	{called: []string{"site", "website", "page"}, sees: inProjects, first: true, find: sites},
	{called: []string{"project", "account", "hosting"}, sees: inProjects, find: projects},
	{called: []string{"domain", "dns"}, sees: func(w whose) bool { return inProjects(w) || len(w.payers) > 0 }, first: true, find: domains},
	{called: []string{"mail", "mailbox", "email", "e-mail", "address"}, sees: inProjects, find: mail},
	{called: []string{"database", "db", "mysql", "sql"}, sees: inProjects, find: databases},
	{called: []string{"app", "container", "worker", "job"}, sees: inProjects, find: apps},
	{called: []string{"ticket", "question"}, sees: func(w whose) bool { return w.reader != nil || w.sees(auth.PermSupportRead) }, first: true, find: tickets},
	{called: []string{"bill", "invoice"}, sees: func(w whose) bool { return len(w.payers) > 0 || len(w.sellers) > 0 }, find: bills},
	{called: []string{"server", "node"}, sees: func(w whose) bool { return w.everywhere && w.sees(auth.PermNodesRead) && w.customer == nil }, find: servers},
}

func bring[R any](rows []R, err error, as func(R) *findv1.Found) ([]*findv1.Found, error) {
	if err != nil {
		return nil, err
	}
	out := make([]*findv1.Found, len(rows))
	for i, r := range rows {
		out[i] = as(r)
	}
	return out, nil
}

// at says where something is, and whose it is. Whoever finds what is their own reads whose it is only of customers that they
// are with: a guest of a project does not learn who has it.
func (l looking) at(f *findv1.Found, project *uuid.UUID, name string, customer *uuid.UUID, called string) *findv1.Found {
	if project != nil {
		f.ProjectId, f.Project = project.String(), name
	}
	if customer == nil {
		f.Customer = called // somebody who wrote, and is no customer
		return f
	}
	if l.w.own() {
		if called = l.w.names[*customer]; called == "" {
			return f
		}
	}
	f.CustomerId, f.Customer = customer.String(), called
	return f
}

func customers(ctx context.Context, l looking, f filter) ([]*findv1.Found, error) {
	rows, err := l.q.FindCustomers(ctx, db.FindCustomersParams{Everywhere: l.w.everywhere, ResellerID: l.w.reseller, Whole: f.whole, Starts: f.starts, Parts: f.parts, Needed: f.needed, Most: most + 1})
	return bring(rows, err, func(r db.FindCustomersRow) *findv1.Found {
		return &findv1.Found{Kind: findv1.FoundKind_FOUND_KIND_CUSTOMER, Id: r.ID.String(), Name: r.Name, Fit: uint32(r.Fit), CustomerId: r.ID.String(), Customer: r.Name, Count: uint32(r.Sites), Plan: r.Plan} //nolint:gosec // small
	})
}

func people(ctx context.Context, l looking, f filter) ([]*findv1.Found, error) {
	rows, err := l.q.FindPeople(ctx, db.FindPeopleParams{Everywhere: l.w.everywhere, ResellerID: l.w.reseller, CustomerID: l.w.customer, Whole: f.whole, Starts: f.starts, Parts: f.parts, Needed: f.needed, Most: most + 1})
	return bring(rows, err, func(r db.FindPeopleRow) *findv1.Found {
		return &findv1.Found{Kind: findv1.FoundKind_FOUND_KIND_PERSON, Id: r.ID.String(), Name: r.Name, Fit: uint32(r.Fit), CustomerId: r.CustomerID.String(), Customer: r.Customer, Detail: r.Email} //nolint:gosec // small
	})
}

func projects(ctx context.Context, l looking, f filter) ([]*findv1.Found, error) {
	rows, err := l.q.FindProjects(ctx, db.FindProjectsParams{ByCustomer: !l.w.own(), Everywhere: l.w.everywhere, ResellerID: l.w.reseller, Projects: l.w.projects, CustomerID: l.w.customer, Whole: f.whole, Starts: f.starts, Parts: f.parts, Needed: f.needed, Most: most + 1})
	return bring(rows, err, func(r db.FindProjectsRow) *findv1.Found {
		out := &findv1.Found{Kind: findv1.FoundKind_FOUND_KIND_PROJECT, Id: r.ID.String(), Name: r.Name, Fit: uint32(r.Fit), Plan: r.Plan} //nolint:gosec // small
		if r.Suspended {
			out.State = findv1.FoundState_FOUND_STATE_SUSPENDED
		}
		return l.at(out, &r.ID, r.Name, r.CustomerID, r.Customer)
	})
}

func sites(ctx context.Context, l looking, f filter) ([]*findv1.Found, error) {
	rows, err := l.q.FindSites(ctx, db.FindSitesParams{ByCustomer: !l.w.own(), ByProject: l.w.byProject(), Everywhere: l.w.everywhere, ResellerID: l.w.reseller, Projects: l.w.projects, CustomerID: l.w.customer, Whole: f.whole, Starts: f.starts, Parts: f.parts, Needed: f.needed, Most: most + 1})
	return bring(rows, err, func(r db.FindSitesRow) *findv1.Found {
		out := &findv1.Found{Kind: findv1.FoundKind_FOUND_KIND_SITE, Id: r.ID.String(), Name: r.Name, Fit: uint32(r.Fit), Detail: r.Domain} //nolint:gosec // small
		switch {
		case r.Suspended:
			out.State = findv1.FoundState_FOUND_STATE_SUSPENDED
		case r.Locked:
			out.State = findv1.FoundState_FOUND_STATE_LOCKED
		case r.Asked && r.Problem != "":
			out.State = findv1.FoundState_FOUND_STATE_DOWN
		case r.Asked:
			out.State = findv1.FoundState_FOUND_STATE_UP
		}
		return l.at(out, &r.ProjectID, r.Project, r.CustomerID, r.Customer)
	})
}

var leads = map[string]findv1.FoundState{
	"used": findv1.FoundState_FOUND_STATE_LEADS_HERE, "partly": findv1.FoundState_FOUND_STATE_LEADS_ELSEWHERE,
	"not_yet": findv1.FoundState_FOUND_STATE_LEADS_ELSEWHERE, "no_longer": findv1.FoundState_FOUND_STATE_LEADS_ELSEWHERE,
}

func domains(ctx context.Context, l looking, f filter) ([]*findv1.Found, error) {
	rows, err := l.q.FindDomains(ctx, db.FindDomainsParams{ByCustomer: !l.w.own(), ByProject: l.w.byProject(), Everywhere: l.w.everywhere, ResellerID: l.w.reseller, Projects: l.w.projects, CustomerID: l.w.customer, Contracts: l.w.everywhere && l.w.sees(auth.PermSalesRead), Payers: l.w.payers, Whole: f.whole, Starts: f.starts, Parts: f.parts, Needed: f.needed, Most: most + 1})
	return bring(together(rows), err, func(r db.FindDomainsRow) *findv1.Found {
		out := &findv1.Found{Kind: findv1.FoundKind_FOUND_KIND_DOMAIN, Id: r.ZoneID, Name: r.Name, Fit: uint32(r.Fit), State: leads[r.Leads], DomainId: r.DomainID} //nolint:gosec // small
		return l.at(out, r.ProjectID, r.Project, r.CustomerID, r.Customer)
	})
}

// together makes one of a customer's domain in a project and of the contract of the same domain, if that says nothing of a project.
func together(rows []db.FindDomainsRow) []db.FindDomainsRow {
	var out []db.FindDomainsRow
	for _, r := range rows {
		i := slices.IndexFunc(out, func(o db.FindDomainsRow) bool {
			return o.Name == r.Name && (o.ProjectID == nil) != (r.ProjectID == nil) && o.CustomerID != nil && r.CustomerID != nil && *o.CustomerID == *r.CustomerID
		})
		if i < 0 {
			out = append(out, r)
			continue
		}
		contract := cmp.Or(out[i].DomainID, r.DomainID)
		if out[i].ProjectID == nil {
			out[i] = r
		}
		out[i].DomainID = contract
	}
	return out
}

func mail(ctx context.Context, l looking, f filter) ([]*findv1.Found, error) {
	rows, err := l.q.FindMail(ctx, db.FindMailParams{ByCustomer: !l.w.own(), ByProject: l.w.byProject(), Everywhere: l.w.everywhere, ResellerID: l.w.reseller, Projects: l.w.projects, CustomerID: l.w.customer, Whole: f.whole, Starts: f.starts, Parts: f.parts, Needed: f.needed, Most: most + 1})
	return bring(rows, err, func(r db.FindMailRow) *findv1.Found {
		out := &findv1.Found{Kind: findv1.FoundKind_FOUND_KIND_MAIL_ADDRESS, Id: r.ID.String(), Name: r.Address, Fit: uint32(r.Fit)} //nolint:gosec // small
		if r.SizeBytes > 0 {
			out.Kind, out.SizeBytes, out.UsedBytes = findv1.FoundKind_FOUND_KIND_MAILBOX, uint64(r.SizeBytes), usedOf(r.Report)[r.ID.String()]
		}
		return l.at(out, &r.ProjectID, r.Project, r.CustomerID, r.Customer)
	})
}

// usedOf is how much is in the mailboxes of a domain, as its server counted it last.
func usedOf(report []byte) map[string]uint64 {
	read, out := &agentv1.MailDomainReport{}, map[string]uint64{}
	if proto.Unmarshal(report, read) != nil {
		return out
	}
	for _, m := range read.GetMailboxes() {
		out[m.GetId()] = m.GetBytes()
	}
	return out
}

func databases(ctx context.Context, l looking, f filter) ([]*findv1.Found, error) {
	return running(ctx, l, f, true)
}

func apps(ctx context.Context, l looking, f filter) ([]*findv1.Found, error) {
	return running(ctx, l, f, false)
}

func running(ctx context.Context, l looking, f filter, databases bool) ([]*findv1.Found, error) {
	rows, err := l.q.FindDatabasesAndApps(ctx, db.FindDatabasesAndAppsParams{ByCustomer: !l.w.own(), ByProject: l.w.byProject(), Databases: databases, Everywhere: l.w.everywhere, ResellerID: l.w.reseller, Projects: l.w.projects, CustomerID: l.w.customer, Whole: f.whole, Starts: f.starts, Parts: f.parts, Needed: f.needed, Most: most + 1})
	return bring(rows, err, func(r db.FindDatabasesAndAppsRow) *findv1.Found {
		out := &findv1.Found{Kind: findv1.FoundKind_FOUND_KIND_APP, Id: r.ID.String(), Name: r.Name, Fit: uint32(r.Fit)} //nolint:gosec // small
		if databases {
			out.Kind, out.Detail = findv1.FoundKind_FOUND_KIND_DATABASE, r.Engine
		}
		return l.at(out, &r.ProjectID, r.Project, r.CustomerID, r.Customer)
	})
}

var ticketStates = map[string]findv1.FoundState{
	"open": findv1.FoundState_FOUND_STATE_WAITS, "answered": findv1.FoundState_FOUND_STATE_ANSWERED, "closed": findv1.FoundState_FOUND_STATE_CLOSED,
}

func tickets(ctx context.Context, l looking, f filter) ([]*findv1.Found, error) {
	rows, err := l.q.FindTickets(ctx, db.FindTicketsParams{ByCustomer: !l.w.own(), Everywhere: l.w.everywhere, ResellerID: l.w.reseller, Reader: l.w.reader, CustomerID: l.w.customer, Waiting: len(l.words) == 0, Whole: f.whole, Starts: f.starts, Parts: f.parts, Needed: f.needed, Most: most + 1})
	return bring(rows, err, func(r db.FindTicketsRow) *findv1.Found {
		out := &findv1.Found{Kind: findv1.FoundKind_FOUND_KIND_TICKET, Id: r.ID.String(), Name: r.Subject, Fit: uint32(r.Fit), Detail: r.Number, State: ticketStates[r.State], At: timestamppb.New(r.ChangedAt)} //nolint:gosec // small
		if r.State == "open" {
			out.At = timestamppb.New(r.Since)
		}
		if l.w.own() && r.CustomerID == nil {
			r.Customer = ""
		}
		return l.at(out, nil, "", r.CustomerID, r.Customer)
	})
}

func bills(ctx context.Context, l looking, f filter) ([]*findv1.Found, error) {
	digit := slices.ContainsFunc(l.words, func(w string) bool { return strings.ContainsAny(w, "0123456789") })
	rows, err := l.q.FindBills(ctx, db.FindBillsParams{ByCustomer: !l.w.own(), Numbers: digit || l.w.own() || l.w.customer != nil, Sellers: l.w.sellers, Payers: l.w.payers, CustomerID: l.w.customer, Whole: f.whole, Starts: f.starts, Parts: f.parts, Needed: f.needed, Most: most + 1})
	return bring(rows, err, func(r db.FindBillsRow) *findv1.Found {
		out := &findv1.Found{Kind: findv1.FoundKind_FOUND_KIND_BILL, Id: r.ID.String(), Name: r.Number, Fit: uint32(r.Fit), Amount: form.Message(r.Gross, r.Currency), State: findv1.FoundState_FOUND_STATE_NOT_PAID} //nolint:gosec // small
		if r.IssuedAt != nil {
			out.At = timestamppb.New(*r.IssuedAt)
		}
		switch {
		case r.Kind == "credit_note":
			out.State = findv1.FoundState_FOUND_STATE_CREDIT_NOTE
		case r.Owed <= 0:
			out.State = findv1.FoundState_FOUND_STATE_PAID
		case r.DueAt != nil && r.DueAt.Before(l.now):
			out.State = findv1.FoundState_FOUND_STATE_OVERDUE
		}
		return l.at(out, nil, "", &r.CustomerID, r.Customer)
	})
}

func servers(ctx context.Context, l looking, f filter) ([]*findv1.Found, error) {
	rows, err := l.q.FindServers(ctx, db.FindServersParams{Whole: f.whole, Starts: f.starts, Parts: f.parts, Needed: f.needed, Most: most + 1})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	filling, err := l.s.cfg.FillingUp(ctx)
	return bring(rows, err, func(r db.FindServersRow) *findv1.Found {
		out := &findv1.Found{Kind: findv1.FoundKind_FOUND_KIND_SERVER, Id: r.ID.String(), Name: r.Name, Fit: uint32(r.Fit), State: findv1.FoundState_FOUND_STATE_DOWN} //nolint:gosec // small
		if r.LastSeenAt != nil && l.now.Sub(*r.LastSeenAt) < l.s.cfg.Online {
			out.State = findv1.FoundState_FOUND_STATE_UP
		}
		for _, d := range filling {
			if d.NodeID == r.ID && d.Project == uuid.Nil && (out.FullAt == nil || d.FullAt.Before(out.FullAt.AsTime())) {
				out.FullAt = timestamppb.New(d.FullAt)
			}
		}
		return out
	})
}

// inside is what a customer has, in short.
func (s *Service) inside(ctx context.Context, q *db.Queries, w whose) (*findv1.Inside, error) {
	if w.own() {
		return nil, nil //nolint:nilnil // their own pages say so
	}
	r, err := q.InsideCustomer(ctx, db.InsideCustomerParams{CustomerID: *w.customer, ResellerID: w.reseller})
	if err != nil {
		return nil, err
	}
	out := &findv1.Inside{}
	if w.can(auth.PermHostingRead) {
		out.Sites, out.Mailboxes = uint32(r.Sites), uint32(r.Mailboxes) //nolint:gosec // never below zero
		reports, err := q.InsideMail(ctx, *w.customer)
		if err != nil {
			return nil, err
		}
		for _, report := range reports {
			for _, bytes := range usedOf(report) {
				out.MailBytes += bytes
			}
		}
		list, err := q.InsideProjects(ctx, *w.customer)
		if err != nil {
			return nil, err
		}
		for _, p := range list {
			out.Projects = append(out.Projects, &findv1.InsideProject{Id: p.ID.String(), Name: p.Name, Plan: p.Plan})
		}
	}
	if w.can(auth.PermBillingRead) {
		out.Bills, out.Unpaid = uint32(r.Bills), uint32(r.Unpaid) //nolint:gosec // never below zero
	}
	if w.can(auth.PermSupportRead) && r.Waiting > 0 {
		out.Waiting, out.WaitingSince = uint32(r.Waiting), timestamppb.New(r.Since) //nolint:gosec // never below zero
	}
	return out, nil
}
