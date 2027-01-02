// SPDX-License-Identifier: AGPL-3.0-only

package needs

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	needv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/need/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/tried"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// What waits for the people of customers, and for guests of a project: about their projects, their bills,
// their domains, and what they asked.

const (
	// mailFull and mailWell are how much of a mailbox is used when it takes no more, and when it soon will.
	mailFull, mailWell = 0.99, 0.9
	// backWithin is how long before a site broke a good backup was made, to which somebody can go back.
	backWithin = 36 * time.Hour
	// domainsEnd is how long before a domain ends that is told.
	domainsEnd = 14 * 24 * time.Hour
)

// theirs is what somebody has here who is not on the staff.
type theirs struct {
	user uuid.UUID
	// firms are the customers whose bills are theirs to pay. agrees are those that agree to terms.
	firms, agrees []uuid.UUID
	// names are those of the customers, to tell several apart.
	names map[uuid.UUID]string
	// projects are those in which they may change something, by ID.
	projects map[uuid.UUID]string
	ids      []uuid.UUID
	// asks says that they read what they asked.
	asks bool
}

// theirsOf reads what somebody has. A member of the staff who looks as a customer sees what is about the
// projects, and not their bills or questions, as everywhere (ADR-0044).
func (s *Service) theirsOf(ctx context.Context, q *db.Queries, p *auth.Principal) (*theirs, error) {
	out := &theirs{user: p.UserID, names: map[uuid.UUID]string{}, projects: map[uuid.UUID]string{}, asks: p.Look == nil}
	which := db.ProjectsToSettleParams{Person: p.UserID}
	if p.Look != nil {
		if which.CustomerID = &p.Look.Customer; p.Look.Project != uuid.Nil {
			which.ProjectID = &p.Look.Project
		}
	} else {
		in, err := q.CustomersOf(ctx, p.UserID)
		if err != nil {
			return nil, err
		}
		for _, c := range in {
			if !c.Buys {
				continue
			}
			out.names[c.ID] = c.Name
			if auth.CustomerCan(c.Role, auth.PermBillingManage) {
				out.firms = append(out.firms, c.ID)
			}
			if auth.CustomerCan(c.Role, auth.PermTermsAgree) {
				out.agrees = append(out.agrees, c.ID)
			}
		}
	}
	rows, err := q.ProjectsToSettle(ctx, which)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if p.Look == nil && !auth.CustomerCan(r.CustomerRole, auth.PermHostingManage) && !auth.GuestCan(r.GuestRole, auth.PermHostingManage) {
			continue
		}
		out.projects[r.ID], out.ids = r.Name, append(out.ids, r.ID)
	}
	return out, nil
}

// of names a project after what it has, if somebody has more than one. Whoever has one hears of none.
func (t *theirs) of(project uuid.UUID) string {
	if len(t.projects) < 2 {
		return ""
	}
	return " of " + t.projects[project]
}

// who names a customer, for whoever is with more than one.
func (t *theirs) who(customer uuid.UUID) string {
	if len(t.names) < 2 {
		return ""
	}
	return t.names[customer]
}

// customers returns what waits for somebody who is not on the staff.
func (s *Service) customers(ctx context.Context, q *db.Queries, t *theirs) ([]need, error) {
	var out []need
	looks := []func(context.Context, *db.Queries, *theirs) ([]need, error){}
	if len(t.ids) > 0 {
		looks = append(looks, s.theirAlerts, s.theirSpace, s.theirDomainsHere, s.theirMail, s.theirSecurity, s.theirHoles, s.theirUpdates, s.theirArrivals)
	}
	if len(t.firms) > 0 {
		looks = append(looks, s.theirBills, s.theirCards, s.theirDomains)
	}
	if len(t.agrees) > 0 {
		looks = append(looks, s.theirTerms)
	}
	if t.asks {
		looks = append(looks, s.theirAnswers)
	}
	for _, look := range looks {
		list, err := look(ctx, q, t)
		if err != nil {
			return nil, err
		}
		out = append(out, list...)
	}
	return out, nil
}

// theirAlerts are what is wrong now with their projects.
func (s *Service) theirAlerts(ctx context.Context, q *db.Queries, t *theirs) ([]need, error) {
	rows, err := q.AlertsThatNeed(ctx, db.AlertsThatNeedParams{Projects: t.ids})
	if err != nil {
		return nil, err
	}
	var out, down []need
	var broken []uuid.UUID
	for _, a := range rows {
		if a.AccountID == nil {
			continue
		}
		at := *a.AccountID
		n := need{id: strings.Join([]string{"alert", a.Kind, a.Subject, at.String()}, ":"), kind: needv1.OpenNeedKind_OPEN_NEED_KIND_PROJECT, urgency: today, why: sentence(a.Summary), action: look, link: project(at, ""), since: a.BeganAt}
		switch a.Kind {
		case "site":
			_, why, _ := strings.Cut(a.Summary, ": ")
			n.id, n.kind, n.urgency = "site:"+a.Subject, needv1.OpenNeedKind_OPEN_NEED_KIND_SITE, now
			n.title, n.why, n.link = a.Subject+" does not work", sentence(why), site(at, a.Site)
			if strings.HasPrefix(why, "it answered ") {
				broken = append(broken, at)
			}
			down = append(down, n)
			continue
		case "project":
			n.id, n.kind, n.urgency, n.title = spaceID(at), needv1.OpenNeedKind_OPEN_NEED_KIND_SPACE, soon, "Your space"+t.of(at)+" is nearly full"
			if n.why = "Without room, sites and mail stop to work."; a.Grave {
				n.urgency, n.title, n.why = now, "Your space"+t.of(at)+" is full", "Nothing more can be saved, and mail does not arrive."
			}
		case "certificate":
			n.kind, n.title, n.link = needv1.OpenNeedKind_OPEN_NEED_KIND_DOMAIN, "The certificate of "+a.Subject+" could not be renewed", site(at, a.Site)
		case "limit":
			n.title = "Your project" + t.of(at) + " reaches its limits"
			if len(t.projects) > 1 {
				n.title = "The project " + t.projects[at] + " reaches its limits"
			}
		case "dnssec":
			n.kind, n.urgency, n.title, n.link = needv1.OpenNeedKind_OPEN_NEED_KIND_DOMAIN, now, "Large parts of the internet do not find "+a.Subject, project(at, "/domains")
		case "mail":
			n.kind, n.title, n.link = needv1.OpenNeedKind_OPEN_NEED_KIND_EMAIL, a.Subject+" cannot send mail for now", project(at, "/email")
		default:
			continue // files are among what is about security, and the rest is the host's
		}
		out = append(out, n)
	}
	if len(broken) > 0 {
		if down, err = goBack(ctx, q, down, broken); err != nil {
			return nil, err
		}
	}
	return append(together(down, func(all []need) need {
		return need{id: "sites", kind: needv1.OpenNeedKind_OPEN_NEED_KIND_SITE, urgency: now, title: number(len(all)) + " of your websites do not work", action: lookAll, link: "/panel"}
	}), out...), nil
}

// goBack offers the last backup for sites that answer with an error, if it is from shortly before that. The site's
// page says first what would be lost.
func goBack(ctx context.Context, q *db.Queries, down []need, projects []uuid.UUID) ([]need, error) {
	rows, err := q.LastGoodBackups(ctx, projects)
	if err != nil {
		return nil, err
	}
	for i, n := range down {
		for _, b := range rows {
			if strings.HasPrefix(n.link, project(*b.AccountID, "/")) && b.EndedAt.Before(n.since) && n.since.Sub(b.EndedAt) < backWithin && strings.HasPrefix(n.why, "It answered ") {
				down[i].action = "Go back to the last backup"
			}
		}
	}
	return down, nil
}

func spaceID(project uuid.UUID) string { return "space:" + project.String() }

// theirSpace are projects that are full within two weeks.
func (s *Service) theirSpace(ctx context.Context, _ *db.Queries, t *theirs) ([]need, error) {
	all, err := s.cfg.FillingUp(ctx)
	if err != nil {
		return nil, err
	}
	var out []need
	for _, f := range all {
		if _, ok := t.projects[f.Project]; ok {
			out = append(out, need{
				id: spaceID(f.Project), kind: needv1.OpenNeedKind_OPEN_NEED_KIND_SPACE, urgency: soon, title: "Your space" + t.of(f.Project) + " runs out", why: filling(f), action: look, link: project(f.Project, ""), until: f.FullAt,
			})
		}
	}
	return out, nil
}

// theirDomainsHere are domains of sites that nobody finds here: they have not shown whose they are, or lead
// elsewhere.
func (s *Service) theirDomainsHere(ctx context.Context, q *db.Queries, t *theirs) ([]need, error) {
	claims, err := q.ClaimsThatNeed(ctx, t.ids)
	if err != nil {
		return nil, err
	}
	var out []need
	waits := map[string]bool{}
	for _, c := range claims {
		waits[c.Name] = true
		out = append(out, need{
			id: "claim:" + c.Name, kind: needv1.OpenNeedKind_OPEN_NEED_KIND_DOMAIN, urgency: today, title: "Show that " + c.Name + " is yours", why: "Nothing is shown under it before that.",
			action: "How that goes", link: site(c.AccountID, c.Site), since: c.EnteredAt,
		})
	}
	elsewhere, err := s.cfg.Elsewhere(ctx, t.ids)
	if err != nil {
		return nil, err
	}
	for _, e := range elsewhere {
		if waits[e.Name] || waits[strings.TrimPrefix(e.Name, "www.")] {
			continue
		}
		n := need{
			id: "leads:" + e.Name, kind: needv1.OpenNeedKind_OPEN_NEED_KIND_DOMAIN, urgency: today, title: e.Name + " does not lead here yet", why: "It leads nowhere: it has no address.",
			action: "How that goes", link: site(e.Project, e.Site), since: e.Since,
		}
		if len(e.To) > 0 {
			n.why = "Whoever opens it gets to " + strings.Join(e.To[:min(len(e.To), 2)], " and ") + "."
		}
		out = append(out, n)
	}
	return out, nil
}

// theirMail are mailboxes that are full, or soon will be.
func (s *Service) theirMail(ctx context.Context, q *db.Queries, t *theirs) ([]need, error) {
	rows, err := q.MailDomainsThatNeed(ctx, t.ids)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	used, at, ids := map[string]uint64{}, map[uuid.UUID]uuid.UUID{}, make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i], at[r.ID] = r.ID, r.AccountID
		report := &agentv1.MailDomainReport{}
		if proto.Unmarshal(r.Report, report) != nil {
			continue
		}
		for _, u := range report.GetMailboxes() {
			used[u.GetId()] = u.GetBytes()
		}
	}
	boxes, err := q.MailboxesOfDomains(ctx, ids)
	if err != nil {
		return nil, err
	}
	var full, nearly []need
	for _, b := range boxes {
		share := float64(used[b.ID.String()]) / float64(b.SizeBytes)
		n := need{id: "mailbox:" + b.ID.String(), kind: needv1.OpenNeedKind_OPEN_NEED_KIND_EMAIL, action: look, link: project(at[b.DomainID], "/email")}
		switch name := b.Name + "@" + b.Domain; {
		case share >= mailFull:
			n.urgency, n.title, n.why = now, "The mailbox "+name+" is full", "Mail to it goes back to whoever wrote it."
			full = append(full, n)
		case share >= mailWell:
			n.urgency, n.title, n.why = soon, "The mailbox "+name+" is nearly full", fmt.Sprintf("%.0f%% of its room is used.", 100*share)
			nearly = append(nearly, n)
		}
	}
	link := project(t.ids[0], "/email")
	if len(t.projects) > 1 {
		link = "/panel"
	}
	full = together(full, func(all []need) need {
		return need{id: "mailboxes-full", kind: needv1.OpenNeedKind_OPEN_NEED_KIND_EMAIL, urgency: now, title: number(len(all)) + " mailboxes are full", action: lookAll, link: link}
	})
	return append(full, together(nearly, func(all []need) need {
		return need{id: "mailboxes", kind: needv1.OpenNeedKind_OPEN_NEED_KIND_EMAIL, urgency: soon, title: number(len(all)) + " mailboxes are nearly full", action: lookAll, link: link}
	})...), nil
}

// theirSecurity is what the advice says that presses: a hole that somebody can use today.
func (s *Service) theirSecurity(ctx context.Context, _ *db.Queries, t *theirs) ([]need, error) {
	list, err := s.cfg.AdviceIn(ctx, t.ids)
	if err != nil {
		return nil, err
	}
	var out []need
	for _, a := range list {
		n := need{id: "advice:" + a.GetId(), kind: needv1.OpenNeedKind_OPEN_NEED_KIND_SECURITY, urgency: today, title: a.GetTitle(), why: a.GetWhy(), action: look, link: a.GetLink()}
		if len(t.projects) > 1 && !strings.Contains(n.title, a.GetProjectName()) {
			n.title += " in " + a.GetProjectName()
		}
		out = append(out, n)
	}
	return out, nil
}

// theirHoles are known holes in their WordPress sites: those that anybody can use, and others that an update closes (ADR-0089).
func (s *Service) theirHoles(ctx context.Context, q *db.Queries, t *theirs) ([]need, error) {
	rows, err := q.HolesThatNeed(ctx, db.HolesThatNeedParams{Projects: t.ids})
	if err != nil {
		return nil, err
	}
	out := holeNeeds(rows)
	if len(t.projects) > 1 {
		for i := range out {
			out[i].title += " in " + rows[slices.IndexFunc(rows, func(r db.HolesThatNeedRow) bool { return "holes:"+r.SiteID.String() == out[i].id })].Project
		}
	}
	return out, nil
}

// theirUpdates are updates of WordPress that made something worse when they were tried, and stayed out (ADR-0088).
func (s *Service) theirUpdates(ctx context.Context, q *db.Queries, t *theirs) ([]need, error) {
	rows, err := q.TriesThatNeed(ctx, t.ids)
	if err != nil {
		return nil, err
	}
	var out []need
	for _, r := range rows {
		held := tried.Held(tried.Of(r.Tried))
		if len(held) == 0 {
			continue
		}
		n := need{
			id: "update:" + r.ID.String(), kind: needv1.OpenNeedKind_OPEN_NEED_KIND_UPDATE, urgency: soon, title: held[0].GetTitle() + " " + held[0].GetTo() + " does not go well with " + r.Site,
			why: "Tried on a copy: " + tried.Worse(held[0]) + ". The site keeps the version that it has.", action: "See what was worse", link: site(r.AccountID, r.Site), since: *r.EndedAt,
		}
		if len(held) > 1 {
			n.title = number(len(held)) + " updates do not go well with " + r.Site
		}
		out = append(out, n)
	}
	return out, nil
}

// theirArrivals are sites that they brought, and that wait for them.
func (s *Service) theirArrivals(ctx context.Context, q *db.Queries, t *theirs) ([]need, error) {
	rows, err := q.BroughtThatNeed(ctx, t.ids)
	if err != nil {
		return nil, err
	}
	var out []need
	for _, r := range rows {
		n := need{id: "brought:" + r.ID.String(), kind: needv1.OpenNeedKind_OPEN_NEED_KIND_MOVE, urgency: today, title: "What you brought waits for your word", why: "Say what is to come of it.", action: "Go on", link: project(r.AccountID, "/bring"), since: r.Since}
		switch r.State {
		case "unusable":
			n.title, n.why, n.action = "Your backup cannot be taken", sentence(r.Problem), look
		case "failed":
			n.title, n.why, n.action = "Bringing your site here broke off", sentence(r.Problem), look
		case "moved":
			n.title, n.why = "Your site is here, and not open yet", "Look at it, and open it to visitors."
		}
		out = append(out, n)
	}
	return out, nil
}

// theirBills are those that are late, or for which the money could not be taken.
func (s *Service) theirBills(ctx context.Context, q *db.Queries, t *theirs) ([]need, error) {
	day := s.cfg.Now().UTC().Truncate(24 * time.Hour)
	rows, err := q.BillsThatNeed(ctx, db.BillsThatNeedParams{Customers: t.firms, Today: day})
	if err != nil {
		return nil, err
	}
	var out []need
	for _, b := range rows {
		n := need{
			id: "owed:" + b.ID.String(), kind: needv1.OpenNeedKind_OPEN_NEED_KIND_BILL, urgency: today, title: "The bill " + b.Number + " is late", why: about(t.who(b.CustomerID), amount(b.Owed, b.Currency)+", due on "+b.DueOn.Format("2 January")+"."),
			action: "Pay it", link: "/panel/bills/" + b.CustomerID.String() + "/" + b.ID.String(), since: b.DueOn,
		}
		if !b.DueOn.Before(day) {
			n.title, n.since = "The money for the bill "+b.Number+" could not be taken", b.TriedAt
		}
		switch {
		case b.Result == "asked":
			n.title, n.action = "Your bank asks you to confirm the bill "+b.Number, "Confirm it"
		case b.Refusal != "":
			n.why += " " + sentence(b.Refusal)
		}
		if b.Suspended {
			n.urgency, n.why = now, n.why+" What it is for is switched off until it is paid."
		}
		out = append(out, n)
	}
	return together(out, func(all []need) need {
		n := need{id: "owed", kind: needv1.OpenNeedKind_OPEN_NEED_KIND_BILL, title: number(len(all)) + " bills wait for you", action: lookAll, link: "/panel/bills"}
		return n
	}), nil
}

// theirCards are those that run out before the next bill.
func (s *Service) theirCards(ctx context.Context, q *db.Queries, t *theirs) ([]need, error) {
	var out []need
	for _, c := range t.firms {
		rows, err := q.CardsThatNeed(ctx, db.CardsThatNeedParams{Today: s.cfg.Now().UTC().Truncate(24 * time.Hour), CustomerID: &c})
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			out = append(out, need{
				id: "card:" + r.ID.String(), kind: needv1.OpenNeedKind_OPEN_NEED_KIND_CARD, urgency: soon, title: "Your card ending in " + r.Last4 + " runs out", why: about(t.who(c), "The next bill comes after that."),
				action: "Give another one", link: "/panel/bills", until: r.NextOn,
			})
		}
	}
	return out, nil
}

// theirDomains are domains that they have through the host, and that need something of them.
func (s *Service) theirDomains(ctx context.Context, _ *db.Queries, t *theirs) ([]need, error) {
	var out []need
	for _, c := range t.firms {
		all, err := s.cfg.OwnDomains(ctx, &domainv1.ListOwnDomainsRequest{CustomerId: c.String()})
		if err != nil {
			return nil, err
		}
		for _, d := range all.GetDomains() {
			if n, ok := s.theirDomain(d); ok {
				n.id, n.kind, n.link = "domain:"+d.GetId(), needv1.OpenNeedKind_OPEN_NEED_KIND_DOMAIN, "/panel/domains/"+c.String()+"/"+d.GetId()
				if n.action == "" {
					n.action = look
				}
				out = append(out, n)
			}
		}
	}
	return out, nil
}

var moveNeeds = map[domainv1.MoveNeeds]string{
	domainv1.MoveNeeds_MOVE_NEEDS_CODE:   "Its registry does not take the code. It needs a new one.",
	domainv1.MoveNeeds_MOVE_NEEDS_UNLOCK: "It is locked where it is now.",
	domainv1.MoveNeeds_MOVE_NEEDS_AGAIN:  "It was not let go. You can try it again.",
}

func (s *Service) theirDomain(d *domainv1.OwnDomain) (need, bool) {
	name, at := d.GetName(), s.cfg.Now()
	switch {
	case d.GetProof() == domainv1.HolderProof_HOLDER_PROOF_LATE:
		return need{urgency: now, title: name + " does not work: its email address is not confirmed", why: "The registrar wrote to " + d.GetHolderEmail() + "."}, true
	case d.GetProof() == domainv1.HolderProof_HOLDER_PROOF_OPEN:
		n := need{urgency: today, title: "Confirm the email address of " + name, why: "The registrar wrote to " + d.GetHolderEmail() + ". Without that, the domain stops working."}
		if d.GetProofBy() != nil {
			n.until = d.GetProofBy().AsTime()
		}
		return n, true
	case moveNeeds[d.GetMove().GetNeeds()] != "":
		return need{urgency: today, title: "The move of " + name + " needs you", why: moveNeeds[d.GetMove().GetNeeds()]}, true
	case d.GetState() == domainv1.OwnDomainState_OWN_DOMAIN_STATE_OUT && !d.GetComesBack():
		n := need{urgency: now, title: name + " has run out", why: "It does not work any more. You can still have it back.", since: d.GetEndsAt().AsTime()}
		if d.GetBackUntil() != nil {
			n.until = d.GetBackUntil().AsTime()
			if !n.until.After(at) {
				return need{}, false
			}
		}
		return n, true
	case d.GetState() != domainv1.OwnDomainState_OWN_DOMAIN_STATE_THERE || d.GetEndsAt() == nil || d.GetEndsAt().AsTime().Sub(at) > domainsEnd || d.GetGoesBackAt() != nil:
		return need{}, false
	case d.GetRenewal() == domainv1.DomainRenewal_DOMAIN_RENEWAL_UNPAID:
		return need{urgency: today, title: name + " is not renewed yet", why: "The bill for the next year is not paid.", until: d.GetEndsAt().AsTime()}, true
	case d.GetRenewal() == domainv1.DomainRenewal_DOMAIN_RENEWAL_ENDS:
		return need{urgency: soon, title: name + " ends, and nobody renews it", why: "After that, somebody else can have it.", until: d.GetEndsAt().AsTime()}, true
	}
	return need{}, false
}

// theirTerms are texts to which they are asked to agree.
func (s *Service) theirTerms(ctx context.Context, _ *db.Queries, t *theirs) ([]need, error) {
	var out []need
	for _, c := range t.agrees {
		names, err := s.cfg.Terms(ctx, c)
		if err != nil {
			return nil, err
		}
		if len(names) > 0 {
			out = append(out, need{
				id: "terms:" + c.String(), kind: needv1.OpenNeedKind_OPEN_NEED_KIND_TERMS, urgency: today, title: "Please read, and agree to: " + strings.Join(names, ", "), why: about(t.who(c), "Your host asks you for that."),
				action: "Read", link: "/panel/products", count: len(names), size: int64(len(names)),
			})
		}
	}
	return out, nil
}

// theirAnswers are questions of theirs that have an answer.
func (s *Service) theirAnswers(ctx context.Context, q *db.Queries, t *theirs) ([]need, error) {
	rows, err := q.AnswersThatNeed(ctx, t.user)
	if err != nil {
		return nil, err
	}
	var out []need
	for _, r := range rows {
		out = append(out, need{
			id: "answer:" + r.ID.String(), kind: needv1.OpenNeedKind_OPEN_NEED_KIND_TICKET, urgency: today, title: "You have an answer", why: "“" + r.Subject + "”", action: "Read it", link: "/panel/help/" + r.ID.String(), since: r.Since,
		})
	}
	return together(out, func(all []need) need {
		return need{id: "answers", kind: needv1.OpenNeedKind_OPEN_NEED_KIND_TICKET, title: "You have " + number(len(all)) + " answers", action: "Read them", link: "/panel/help"}
	}), nil
}
