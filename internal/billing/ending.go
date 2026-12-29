// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/billing/paper"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sales/period"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

var (
	errPaidOnce   = connect.NewError(connect.CodeFailedPrecondition, "this was paid once and does not go on, so there is nothing to end")
	errEndsWith   = connect.NewError(connect.CodeFailedPrecondition, "this ends with the hosting of its project: let that go on")
	errDoesNotEnd = connect.NewError(connect.CodeFailedPrecondition, "this does not end: nobody said so, or it was taken back")
)

// mostTakenBack is how often a customer can take back that something ends or changes.
const mostTakenBack = 10

var errTooOften = connect.NewError(connect.CodeResourceExhausted, "you took this back very often already: ask your host to do it")

// Who says that something ends.
const (
	howCustomer = "customer"
	howStaff    = "staff"
)

// longestFirst is how long consumers can be bound at first (§ 309 no. 9 BGB).
const longestFirst = period.TwoYears

// mostWhy is how many characters somebody can write about why something ends.
const mostWhy = 1000

// having is all that a customer has, for whoever ends a part of it.
type having struct {
	org   db.Organization
	deal  sales.Deal
	set   settings
	today time.Time
	zone  *time.Location
	now   time.Time
	all   []db.LivingSubscriptionsRow
	words sales.InWords
	// billID is what the next bill is to be called in the database, if that was made up before.
	billID *uuid.UUID
	// usual are the products' names as the host calls them.
	usual map[uuid.UUID]string
}

// known is a product as the customer knows it.
func (h having) known(p db.Product) db.Product {
	p.Name, p.Description = h.words.Name(p.ID, p.Name), h.words.Description(p.ID, p.Description)
	return p
}

func (s *Service) having(ctx context.Context, q *db.Queries, org db.Organization) (having, error) {
	h := having{org: org, now: s.now()}
	var err error
	if h.deal, h.set, h.today, err = readDeal(ctx, q, org.ID, h.now); err != nil {
		return h, err
	}
	h.zone = period.Zone(h.set.zone, h.deal.Seller.Country)
	if h.all, err = q.LivingSubscriptions(ctx, db.LivingSubscriptionsParams{SellerID: &h.deal.Seller.ID, CustomerID: &org.ID}); err != nil {
		return h, err
	}
	// What they get to read has the names that they know.
	h.words, err = sales.WordsIn(ctx, q, languageOf(h.deal, h.set))
	h.usual = map[uuid.UUID]string{}
	for i, r := range h.all {
		h.usual[r.Subscription.ProductID] = r.ProductName
		h.all[i].ProductName = h.words.Name(r.Subscription.ProductID, r.ProductName)
	}
	return h, err
}

func (h having) one(id uuid.UUID) (db.LivingSubscriptionsRow, error) {
	i := slices.IndexFunc(h.all, func(r db.LivingSubscriptionsRow) bool { return r.Subscription.ID == id })
	if i < 0 {
		return db.LivingSubscriptionsRow{}, errNoSubscription
	}
	return h.all[i], nil
}

// with are the extras that end with hosting: those of its project.
func (h having) with(r db.LivingSubscriptionsRow) []db.LivingSubscriptionsRow {
	var out []db.LivingSubscriptionsRow
	for _, e := range h.all {
		if hostingOf(e) == r.Subscription.ID {
			out = append(out, e)
		}
	}
	return out
}

// last is the last day of something if its customer ends it today, and why it is that one.
func (h having) last(r db.LivingSubscriptionsRow) (time.Time, billingv1.EndingRule, error) {
	p, sub := period.Period(r.ProductPrice.Period), r.Subscription
	if p.Months() == 0 {
		return time.Time{}, 0, errPaidOnce
	}
	// The period in which today is.
	since := sub.StartedAt
	if sub.ContractSince != nil {
		since = *sub.ContractSince // it came in the place of something else
	}
	began := period.DayIn(h.zone, since)
	next, anchor := p.Next(began, began.Day()), began.Day()
	if sub.BilledTo != nil {
		next, anchor = sub.BilledTo.AddDate(0, 0, 1), int(sub.Anchor.Int16)
	}
	for !next.After(h.today) {
		next = p.Next(next, anchor)
	}
	for before := p.Before(next, anchor); before.After(h.today); before = p.Before(next, anchor) {
		next = before
	}
	end := next.AddDate(0, 0, -1)
	if !h.set.leaveEarly || h.deal.Buyer != nil && h.deal.Buyer.Firm {
		return end, billingv1.EndingRule_ENDING_RULE_PERIOD, nil
	}
	first := p
	if first.Months() > longestFirst.Months() {
		first = longestFirst
	}
	early := period.Month.Next(h.today, h.today.Day())
	if f := first.Next(began, began.Day()).AddDate(0, 0, -1); f.After(early) {
		early = f
	}
	if early.Before(end) {
		return early, billingv1.EndingRule_ENDING_RULE_NOTICE, nil
	}
	return end, billingv1.EndingRule_ENDING_RULE_PERIOD, nil
}

// back is what of one bill comes back.
type back struct {
	invoice db.Invoice
	total   Total
	from    []int
	// of is all of that bill which is for the same things, and has not come back before.
	of int64
}

// beyond works out what comes back of all that was billed for the time after a day: of
// periods that are over by then nothing, of those that begin later all, and of the one in
// which the day is a part by days. Whole says to leave that one out.
func beyond(ctx context.Context, q *db.Queries, customer uuid.UUID, subs []uuid.UUID, last time.Time, whole bool) ([]back, error) {
	return comingBack(ctx, q, customer, subs, backHow{last: last, whole: whole})
}

// backHow is how much of some bills comes back: what is for the time after the last day, or if whole says
// so for the periods after the one of that day. With fees, also all that was paid once on these bills.
// never are those that nobody had for a single day: all of them comes back.
type backHow struct {
	last        time.Time
	whole, fees bool
	never       []uuid.UUID
}

// comingBack is beyond, with all that backHow can say.
func comingBack(ctx context.Context, q *db.Queries, customer uuid.UUID, subs []uuid.UUID, how backHow) ([]back, error) {
	bills, err := q.BillsBeyond(ctx, db.BillsBeyondParams{CustomerID: customer, SubscriptionIds: subs, Day: how.last})
	if err != nil {
		return nil, err
	}
	var out []back
	for _, b := range bills {
		i, err := q.LockInvoice(ctx, db.LockInvoiceParams{ID: b.ID, CustomerID: customer})
		if err != nil {
			return nil, err
		}
		rest, err := readLeft(ctx, q, i)
		if err != nil {
			return nil, err
		}
		want, err := rest.beyond(subs, how)
		if err != nil {
			return nil, err
		}
		if len(want) == 0 {
			continue
		}
		t, from, err := rest.credit(want)
		if err != nil {
			return nil, err
		}
		one := back{invoice: i, total: t, from: from}
		theirs, err := rest.beyond(subs, backHow{fees: true, never: subs})
		if err != nil {
			return nil, err
		}
		for _, n := range theirs {
			one.of += n
		}
		out = append(out, one)
	}
	return out, nil
}

// beyond is how much of each line comes back, with its tax.
func (l left) beyond(subs []uuid.UUID, how backHow) (map[int]int64, error) {
	want := map[int]int64{}
	for at, t := range l.taxes {
		var sum int64
		latest := 0
		all := true
		for i, line := range l.lines {
			if line.Tax != at+1 {
				continue
			}
			fee := how.fees && line.To == nil && line.Subscription != nil && slices.Contains(subs, *line.Subscription) && !line.Net.IsZero()
			if !fee && (line.Subscription == nil || !slices.Contains(subs, *line.Subscription) || line.To == nil || !line.To.After(how.last) || line.Net.IsZero()) {
				all = all && line.Net.IsZero()
				continue
			}
			net := line.Net
			if !fee && !line.From.After(how.last) && !slices.Contains(how.never, *line.Subscription) {
				if how.whole {
					all = false
					continue
				}
				after := period.Days(how.last.AddDate(0, 0, 1), line.To.AddDate(0, 0, 1))
				parts, err := l.whole[i].Share(after, period.Days(*line.From, line.To.AddDate(0, 0, 1))-after)
				if err != nil {
					return nil, err
				}
				// Some of it may have come back before.
				if net = parts[0]; net.Units() > line.Net.Units() {
					net = line.Net
				}
				all = all && net == line.Net
			}
			more, err := t.on(net)
			if err != nil {
				return nil, err
			}
			if n := net.Units() + more.Units(); n > 0 {
				want[i+1], latest = n, i+1
				sum += n
			}
		}
		// The tax was worked out of the lines together: a cent may be too much or too little.
		if rest := t.Net.Units() + t.Tax.Units(); latest > 0 && (all || sum > rest) {
			if want[latest] += rest - sum; want[latest] <= 0 {
				delete(want, latest)
			}
		}
	}
	return want, nil
}

// giveBack writes the credit notes for what comes back, with why in the language of each bill,
// and returns how much that is.
func (s *Service) giveBack(ctx context.Context, tx pgx.Tx, q *db.Queries, org db.Organization, all []back, why func(language string) string, by *uuid.UUID) (int64, error) {
	var sum int64
	for _, b := range all {
		reason := why(b.invoice.Language)
		n, hash, err := s.creditNote(ctx, tx, q, org.ID, b.invoice, b.total, b.from, reason, by)
		if err != nil {
			return 0, err
		}
		sum += b.total.Gross.Units()
		if _, err := audit.Append(ctx, q, *n.IssuedAt, audit.Event{Action: audit.ActionInvoiceCredited, ActorUserID: by, TargetType: "invoice", TargetID: b.invoice.ID.String(), Details: map[string]string{
			"customer": org.Name, "number": *b.invoice.Number, "credit_note": *n.Number, "gross": b.total.Gross.String(), "reason": reason, "sha256": hash,
		}}); err != nil {
			return 0, err
		}
	}
	return sum, nil
}

func idsOf(rows []db.LivingSubscriptionsRow) []uuid.UUID {
	out := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		out[i] = r.Subscription.ID
	}
	return out
}

// letter is what the customer is written of something that ends on a day.
func (s *Service) letter(h having, r db.LivingSubscriptionsRow, last time.Time) paper.Ending {
	e := paper.Ending{
		Language: languageOf(h.deal, h.set), What: describe(r), Last: last, SaidAt: h.now.In(h.zone), Link: s.cfg.PublicURL + "/panel/products", Host: cmp.Or(h.deal.Seller.TradeName, h.deal.Seller.LegalName),
	}
	if r.Kind == "hosting" && !r.Subscription.KeepProject {
		e.Project = r.ProjectName
	}
	e.Reseller = r.Kind == sales.KindReselling
	if r.Kind == kindDomain && r.DomainEnds != nil && r.DomainEnds.After(h.now) {
		e.Domain, e.Registered, e.Move = domainOf(r), *r.DomainEnds, s.cfg.PublicURL+"/panel/domains"
	}
	return e
}

// eventLetter is a letter to a customer without an owner. Its subject is the customer's ID, and its
// data the subject and the text.
const eventLetter = "billing.letter"

// write writes to a customer's owners. Whoever ordered in the shop may have none yet: then it goes
// to the address for their bills. It reports whether anybody gets it.
func (s *Service) write(ctx context.Context, tx pgx.Tx, q *db.Queries, customer uuid.UUID, subject, text string) (bool, error) {
	if s.cfg.TellCustomer == nil {
		return false, nil
	}
	if told, err := s.cfg.TellCustomer(ctx, tx, q, customer, subject, text); err != nil || told {
		return told, err
	}
	if ok, err := s.cfg.Emails(ctx, q); err != nil || !ok {
		return false, err
	}
	b, err := q.GetBuyer(ctx, customer)
	if store.IsNotFound(err) || err == nil && b.Buyer.Email == "" {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, s.cfg.Publish(ctx, tx, jobs.Event{Type: eventLetter, Subject: customer.String(), Data: map[string]string{"subject": subject, "text": text, "to": b.Buyer.Email}})
}

// toBuyer sends a letter to the address for a customer's bills, for a job: the one that they have now, or if
// that was forgotten since, as they buy from somebody else, the one that they had.
func (s *Service) toBuyer(ctx context.Context, customer uuid.UUID, to, subject, text string) error {
	q := s.store.Queries()
	b, err := q.GetBuyer(ctx, customer)
	if err != nil && !store.IsNotFound(err) {
		return err
	}
	if to = cmp.Or(b.Buyer.Email, to); to == "" {
		return nil
	}
	seller, err := sellers.Of(ctx, q, customer)
	if err != nil {
		return err
	}
	brand, err := brands.Of(ctx, q, customer)
	if err == nil {
		seller, err = brands.Seller(ctx, q, seller, brand)
	}
	if err != nil {
		return err
	}
	return s.cfg.Send(ctx, brand, mailer.Email{To: to, From: hostName(seller), ReplyTo: seller.Email, Subject: subject, Text: text})
}

// ending is what follows if something ends on a day.
type ending struct {
	last   time.Time
	rule   billingv1.EndingRule
	extras []db.LivingSubscriptionsRow
	back   []back
}

// ends works out what follows if a customer ends something today, or if it ends on a day.
// Extras for the project end with it, unless something comes in its place.
func (h having) ends(ctx context.Context, q *db.Queries, r db.LivingSubscriptionsRow, on *time.Time, extras bool) (e ending, err error) {
	if on != nil {
		e.last = *on
	} else if e.last, e.rule, err = h.last(r); err != nil {
		return e, err
	}
	if r.Kind == "hosting" && extras {
		e.extras = h.with(r)
	}
	e.back, err = beyond(ctx, q, h.org.ID, append(idsOf(e.extras), r.Subscription.ID), e.last, false)
	return e, err
}

func (e ending) comesBack() (sum int64, currency string) {
	for _, b := range e.back {
		sum, currency = sum+b.total.Gross.Units(), b.invoice.Currency
	}
	return sum, currency
}

// ReadEnding implements the EndingService.
func (s *Service) ReadEnding(ctx context.Context, req *billingv1.ReadEndingRequest) (*billingv1.ReadEndingResponse, error) {
	customer, id, err := ids(req.GetCustomerId(), req.GetSubscriptionId(), errNoSubscription)
	if err != nil {
		return nil, err
	}
	out := &billingv1.ReadEndingResponse{}
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, customer)
		if err != nil {
			return err
		}
		h, err := s.having(ctx, q, org)
		if err != nil {
			return err
		}
		r, err := h.one(id)
		if err != nil {
			return err
		}
		e, err := h.ends(ctx, q, r, nil, true)
		if err != nil {
			return err
		}
		out.EndsOn, out.Rule = timestamppb.New(e.last), e.rule
		if r.Kind == "hosting" {
			out.ProjectName = r.ProjectName
		}
		if r.Kind == sales.KindReselling {
			n, err := q.CustomersOfReseller(ctx, h.org.ID)
			if err != nil {
				return err
			}
			out.Reseller, out.ResellerCustomers = true, uint32(n) //nolint:gosec // a count
		}
		if r.Kind == kindDomain && r.DomainEnds != nil {
			out.DomainName, out.DomainUntil = domainOf(r), timestamppb.New(*r.DomainEnds)
		}
		for _, x := range e.extras {
			out.Extras = append(out.Extras, x.ProductName)
		}
		if sum, currency := e.comesBack(); sum > 0 {
			out.ComesBack = units(sum, currency)
		}
		return nil
	})
	if err != nil {
		return nil, s.fail(ctx, "work out when something ends", err)
	}
	return out, nil
}

// end is what somebody said: on which day something ends, and how.
type end struct {
	on                     *time.Time // nil for the day of the rules
	how                    string
	by                     *form.Caller // nil for nobody who is signed in
	name                   string       // of whoever said it; empty for the host
	keepProject, keepMoney bool
	// silent says that whoever ends it writes to the customer themselves.
	silent bool
	// becomes is what comes in its place. Nil for nothing.
	becomes *target
	// unpaid is the number of the bill that nobody paid, for which it ends. Innkeeper does that
	// itself, and said so before.
	unpaid string
}

// endReason is why something comes back that was billed for the time after the end.
func endReason(e paper.Ending) func(language string) string {
	return func(language string) string {
		e.Language = language
		return e.CreditReason()
	}
}

func (x end) reason(e paper.Ending, r db.LivingSubscriptionsRow, last time.Time) func(language string) string {
	if x.becomes == nil {
		return endReason(e)
	}
	return func(language string) string {
		return paper.Change{Language: language, Was: describe(r), Is: x.becomes.product.Name, From: last.AddDate(0, 0, 1)}.CreditReason()
	}
}

// plan has something end on a day, with its extras, and confirms it to the customer. Whole
// periods after that day come back at once.
func (s *Service) plan(ctx context.Context, tx pgx.Tx, q *db.Queries, h having, r db.LivingSubscriptionsRow, x end) (last time.Time, told bool, err error) {
	if r.Subscription.EndsWith != nil {
		return last, false, errEndsWith
	}
	e, err := h.ends(ctx, q, r, x.on, x.becomes == nil)
	if err != nil {
		return last, false, err
	}
	var by *uuid.UUID
	if x.by != nil {
		by = &x.by.User
	}
	r.Subscription.KeepProject = x.keepProject
	letter := s.letter(h, r, e.last)
	letter.SaidBy = x.name
	planned := append([]db.LivingSubscriptionsRow{r}, e.extras...)
	for i, p := range planned {
		row := db.PlanEndingParams{ID: p.Subscription.ID, EndsOn: e.last, Now: h.now, By: by, How: x.how, KeepProject: x.keepProject && i == 0, KeepMoney: x.keepMoney}
		if x.becomes != nil {
			row.BecomesPriceID = &x.becomes.price.ID
		}
		if i > 0 {
			row.EndsWith = &r.Subscription.ID
			letter.Extras = append(letter.Extras, p.ProductName)
		}
		if err := q.PlanEnding(ctx, row); err != nil {
			return last, false, err
		}
	}
	if !x.keepMoney {
		if sum, currency := e.comesBack(); sum > 0 {
			letter.Back = units(sum, currency)
		}
		now, err := beyond(ctx, q, h.org.ID, idsOf(planned), e.last, true)
		if err != nil {
			return last, false, err
		}
		if _, err := s.giveBack(ctx, tx, q, h.org, now, x.reason(letter, r, e.last), by); err != nil {
			return last, false, err
		}
		if err := h.unbill(ctx, q, planned, e.last); err != nil {
			return last, false, err
		}
	}
	details := map[string]string{"customer": h.org.Name, "subscription": r.Subscription.ID.String(), "product": describe(r), "ends_on": e.last.Format(time.DateOnly), "how": x.how}
	event := audit.Event{Action: audit.ActionEndingPlanned, ActorUserID: by, TargetType: "customer", TargetID: h.org.ID.String(), Details: details}
	if x.becomes != nil {
		event.Action, details["becomes"] = audit.ActionChangePlanned, x.becomes.product.Name
	}
	if x.by != nil {
		event.ActorIP = &x.by.IP
	}
	if _, err := audit.Append(ctx, q, h.now, event); err != nil {
		return last, false, err
	}
	subject, text := letter.Confirm()
	if x.becomes != nil {
		subject, text = paper.Change{Language: letter.Language, Was: letter.What, Is: x.becomes.product.Name, From: e.last.AddDate(0, 0, 1), Host: letter.Host, Link: letter.Link}.Confirm()
	}
	told, err = s.write(ctx, tx, q, h.org.ID, subject, text)
	return e.last, told, err
}

// unbill takes the day until which things are billed back to the end of the period in which
// they end: the periods after it came back whole.
func (h having) unbill(ctx context.Context, q *db.Queries, planned []db.LivingSubscriptionsRow, last time.Time) error {
	for _, r := range planned {
		sub, p := r.Subscription, period.Period(r.ProductPrice.Period)
		if sub.BilledTo == nil || p.Months() == 0 {
			continue
		}
		next, anchor := sub.BilledTo.AddDate(0, 0, 1), int(sub.Anchor.Int16)
		for before := p.Before(next, anchor); before.After(last); before = p.Before(next, anchor) {
			next = before
		}
		if to := next.AddDate(0, 0, -1); to.Before(*sub.BilledTo) {
			if err := q.SetBilledTo(ctx, db.SetBilledToParams{ID: sub.ID, BilledTo: to, Anchor: sub.Anchor.Int16}); err != nil {
				return err
			}
		}
	}
	return nil
}

// change has something of a customer's changed in a transaction that has all locks.
func (s *Service) change(ctx context.Context, customerID, id string, do func(ctx context.Context, tx pgx.Tx, q *db.Queries, h having, r db.LivingSubscriptionsRow) error) error {
	customer, sub, err := ids(customerID, id, errNoSubscription)
	if err != nil {
		return err
	}
	return s.asking(ctx, func(ctx context.Context, tx pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, customer)
		if err != nil {
			return err
		}
		h, err := s.having(ctx, q, org)
		if err != nil {
			return err
		}
		r, err := h.one(sub)
		if err != nil {
			return err
		}
		return do(ctx, tx, q, h, r)
	})
}

// PlanEnding implements the EndingService.
func (s *Service) PlanEnding(ctx context.Context, req *billingv1.PlanEndingRequest) (*billingv1.PlanEndingResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	out := &billingv1.PlanEndingResponse{}
	err = s.change(ctx, req.GetCustomerId(), req.GetSubscriptionId(), func(ctx context.Context, tx pgx.Tx, q *db.Queries, h having, r db.LivingSubscriptionsRow) error {
		if r.Subscription.EndsOn != nil {
			return connect.NewError(connect.CodeFailedPrecondition, "this ends on "+r.Subscription.EndsOn.Format(time.DateOnly)+" already")
		}
		x := end{how: howCustomer, by: &by}
		if staff(ctx) {
			x.how = howStaff
		} else {
			u, err := q.GetUser(ctx, by.User)
			if err != nil {
				return err
			}
			x.name = u.Name
		}
		last, told, err := s.plan(ctx, tx, q, h, r, x)
		out.EndsOn, out.Confirmed = timestamppb.New(last), told
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "end what a customer has", err)
	}
	return out, nil
}

// TakeBackEnding implements the EndingService.
func (s *Service) TakeBackEnding(ctx context.Context, req *billingv1.TakeBackEndingRequest) (*billingv1.TakeBackEndingResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	err = s.change(ctx, req.GetCustomerId(), req.GetSubscriptionId(), func(ctx context.Context, tx pgx.Tx, q *db.Queries, h having, r db.LivingSubscriptionsRow) error {
		switch {
		case r.Subscription.EndsOn == nil:
			return errDoesNotEnd
		case r.Subscription.EndsWith != nil:
			return errEndsWith
		case r.Subscription.TakenBack >= mostTakenBack && !staff(ctx):
			return errTooOften
		}
		if err := q.TakeBackEnding(ctx, r.Subscription.ID); err != nil {
			return err
		}
		if err := by.Record(ctx, q, audit.ActionEndingTakenBack, "customer", h.org.ID, h.now, map[string]string{
			"customer": h.org.Name, "subscription": r.Subscription.ID.String(), "product": describe(r), "ends_on": r.Subscription.EndsOn.Format(time.DateOnly),
		}); err != nil {
			return err
		}
		subject, text := s.letter(h, r, *r.Subscription.EndsOn).GoesOn()
		_, err := s.write(ctx, tx, q, h.org.ID, subject, text)
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "let something go on", err)
	}
	s.Wake() // its next period may have been billed already, and came back
	return &billingv1.TakeBackEndingResponse{}, nil
}

// SayWhyItEnds implements the EndingService.
func (s *Service) SayWhyItEnds(ctx context.Context, req *billingv1.SayWhyItEndsRequest) (*billingv1.SayWhyItEndsResponse, error) {
	words := strings.TrimSpace(req.GetWords())
	if utf8.RuneCountInString(words) > mostWhy {
		return nil, form.Invalid("write up to 1,000 characters")
	}
	customer, sub, err := ids(req.GetCustomerId(), req.GetSubscriptionId(), errNoSubscription)
	if err != nil {
		return nil, err
	}
	if err := form.Open(ctx, s.store.Queries()); err != nil {
		return nil, s.fail(ctx, "write down why something ends", err)
	}
	n, err := s.store.Queries().SayWhyItEnds(ctx, db.SayWhyItEndsParams{ID: sub, CustomerID: customer, Why: words})
	if err != nil {
		return nil, s.fail(ctx, "write down why something ends", err)
	}
	if n == 0 {
		return nil, errDoesNotEnd
	}
	return &billingv1.SayWhyItEndsResponse{}, nil
}

// EndSubscription implements the EndingService.
func (s *Service) EndSubscription(ctx context.Context, req *billingv1.EndSubscriptionRequest) (*billingv1.EndSubscriptionResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	err = s.change(ctx, req.GetCustomerId(), req.GetSubscriptionId(), func(ctx context.Context, tx pgx.Tx, q *db.Queries, h having, r db.LivingSubscriptionsRow) error {
		x := end{how: howStaff, by: &by, keepProject: req.GetKeepProject(), keepMoney: req.GetKeepMoney()}
		if req.GetEndsOn() != nil {
			on := day(req.GetEndsOn().AsTime())
			if on.Before(h.today) || on.After(h.today.AddDate(5, 0, 0)) {
				return form.Invalid("choose a day from today on, within the next five years")
			}
			x.on = &on
			_, _, err := s.plan(ctx, tx, q, h, r, x)
			return err
		}
		x.on = &h.today
		return s.endNow(ctx, tx, q, h, []db.LivingSubscriptionsRow{r}, &x)
	})
	if err != nil {
		return nil, s.fail(ctx, "end what a customer has", err)
	}
	return &billingv1.EndSubscriptionResponse{}, nil
}

// endNow takes things from a customer whose last day is today or was before, with the extras
// for the projects of hosting. It gives back what was billed for the time after, and writes
// to the customer. x says who ends it now, or for which bill; nil for what was planned.
func (s *Service) endNow(ctx context.Context, tx pgx.Tx, q *db.Queries, h having, rows []db.LivingSubscriptionsRow, x *end) error {
	done := map[uuid.UUID]bool{}
	for _, r := range rows {
		if done[r.Subscription.ID] {
			continue
		}
		var by *uuid.UUID
		if x != nil {
			if x.by != nil {
				by = &x.by.User
			}
			r.Subscription.EndsOn, r.Subscription.KeepProject, r.Subscription.KeepMoney = x.on, x.keepProject, x.keepMoney
		}
		last := *r.Subscription.EndsOn
		how := sales.End{Now: h.now, KeepProject: r.Subscription.KeepProject, By: by, How: sales.EndHost}
		switch {
		case x != nil && x.unpaid != "":
			how.How = sales.EndUnpaid
		case x == nil && *r.Subscription.EndingHow != howStaff:
			how.How = sales.EndCancelled
		}
		letter := s.letter(h, r, last)
		how.Reason, letter.AtOnce = letter.Reason(), by != nil
		if x != nil {
			letter.Unpaid = x.unpaid
		}
		if r.ProjectID != nil && !how.KeepProject {
			var err error
			if letter.Take, err = s.takeAlong(ctx, q, *r.ProjectID); err != nil {
				return err
			}
			if h.set.removeFrom != nil && letter.Take != "" {
				day := h.today.AddDate(0, 0, h.set.removeAfter)
				letter.Until = &day
			}
		}
		// The extras first: what they gave goes with the plan.
		all := []db.LivingSubscriptionsRow{r}
		if r.Kind == "hosting" {
			all = append(h.with(r), r)
		}
		if !r.Subscription.KeepMoney {
			back, err := beyond(ctx, q, h.org.ID, idsOf(all), last, false)
			if err != nil {
				return err
			}
			sum, err := s.giveBack(ctx, tx, q, h.org, back, endReason(letter), by)
			if err != nil {
				return err
			}
			if sum > 0 {
				letter.Back = units(sum, r.ProductPrice.Currency)
			}
		}
		for _, one := range all {
			done[one.Subscription.ID] = true
			details, err := s.cfg.Sales.End(ctx, tx, q, one.Subscription, h.org, how)
			if err != nil {
				return err
			}
			event := audit.Event{Action: audit.ActionSubscriptionEnded, ActorUserID: by, TargetType: "customer", TargetID: h.org.ID.String(), Details: details}
			if by != nil {
				event.ActorIP = &x.by.IP
			}
			if _, err := audit.Append(ctx, q, h.now, event); err != nil {
				return err
			}
		}
		if x != nil && x.silent {
			continue
		}
		subject, text := letter.Ended()
		if _, err := s.write(ctx, tx, q, h.org.ID, subject, text); err != nil {
			return err
		}
	}
	return s.tellMoneyBack(ctx, tx, q, h)
}

// tellMoneyBack writes to the staff if a customer has nothing any more, and money with the
// host.
func (s *Service) tellMoneyBack(ctx context.Context, tx pgx.Tx, q *db.Queries, h having) error {
	if _, err := q.CurrencyOfCustomer(ctx, h.org.ID); !store.IsNotFound(err) {
		return err // they still have something
	}
	all, err := q.CreditOfCustomer(ctx, db.CreditOfCustomerParams{SellerID: h.deal.Seller.ID, CustomerID: h.org.ID})
	if err != nil {
		return err
	}
	for _, c := range all {
		if c.Credit <= 0 {
			continue
		}
		a := amount(c.Credit, c.Currency).String()
		if err := s.tell(ctx, tx, q, h.deal.Seller.ID, "Innkeeper: send "+a+" back to "+h.org.Name,
			"All that "+h.org.Name+" had has ended, and "+a+" of theirs are with you. Send them back, and write that down on the customer's page:\n\n"+
				s.cfg.PublicURL+"/console/customers/"+h.org.ID.String()+"\n"); err != nil {
			return err
		}
	}
	return nil
}

// endDue ends what was to end before today, of one customer, or puts in its place what was
// said to come.
func (s *Service) endDue(ctx context.Context, customer uuid.UUID) error {
	return s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, customer)
		if err != nil {
			return err
		}
		h, err := s.having(ctx, q, org)
		if err != nil {
			return err
		}
		var due []db.LivingSubscriptionsRow
		for _, r := range h.all { // hosting first
			if r.Subscription.EndsOn != nil && r.Subscription.EndsOn.Before(h.today) {
				due = append(due, r)
			}
		}
		var ended []db.LivingSubscriptionsRow
		for _, r := range due {
			if r.Subscription.BecomesPriceID == nil {
				ended = append(ended, r)
				continue
			}
			if err := s.changeDue(ctx, tx, q, h, r); err != nil {
				return err
			}
		}
		if len(ended) == 0 {
			return nil
		}
		return s.endNow(ctx, tx, q, h, ended, nil)
	})
}

// ListEndings implements the EndingService.
func (s *Service) ListEndings(ctx context.Context, _ *billingv1.ListEndingsRequest) (*billingv1.ListEndingsResponse, error) {
	q := s.store.Queries()
	seller, set, err := asked(ctx, q, s.now())
	if err != nil {
		return nil, s.fail(ctx, "list what ends", err)
	}
	rows, err := q.ListEndings(ctx, seller.ID)
	if err != nil {
		return nil, s.fail(ctx, "list what ends", err)
	}
	out := &billingv1.ListEndingsResponse{LeaveEarly: set.leaveEarly, AllBack: set.allBack}
	for _, r := range rows {
		m := &billingv1.Ending{
			SubscriptionId: r.Subscription.ID.String(), CustomerId: r.Subscription.CustomerID.String(), CustomerName: r.CustomerName, Description: r.ProductName,
			EndsOn: timestamppb.New(*r.Subscription.EndsOn), SaidAt: timestamppb.New(*r.Subscription.EndingAt), SaidBy: r.ByName, Becomes: r.Becomes, ByCustomer: *r.Subscription.EndingHow != howStaff,
		}
		if r.ProjectName != "" {
			m.Description += " (" + r.ProjectName + ")"
		}
		out.Endings = append(out.Endings, m)
	}
	money, err := q.MoneyToSendBack(ctx, seller.ID)
	if err != nil {
		return nil, s.fail(ctx, "list what the host owes", err)
	}
	for _, m := range money {
		out.MoneyBack = append(out.MoneyBack, &billingv1.MoneyBack{CustomerId: m.ID.String(), CustomerName: m.Name, Amount: units(m.Credit, m.Currency)})
	}
	return out, nil
}

// SaveEndingRules implements the EndingService.
func (s *Service) SaveEndingRules(ctx context.Context, req *billingv1.SaveEndingRulesRequest) (*billingv1.SaveEndingRulesResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now()
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		seller, err := sellers.Asked(ctx, q)
		if store.IsNotFound(err) {
			return errNoSeller
		}
		if err != nil {
			return err
		}
		if err := q.SaveLeaveEarly(ctx, db.SaveLeaveEarlyParams{SellerID: seller.ID, DueDays: usualDueDays, LeaveEarly: req.GetLeaveEarly(), AllBack: req.GetAllBack(), Now: now}); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionEndingRules, "seller", seller.ID, now, map[string]string{"leave_early": strconv.FormatBool(req.GetLeaveEarly()), "all_back": strconv.FormatBool(req.GetAllBack())})
	})
	if err != nil {
		return nil, s.fail(ctx, "save when consumers can leave", err)
	}
	return &billingv1.SaveEndingRulesResponse{}, nil
}
