// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/billing/paper"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sales/period"
	"github.com/yacineoualid/innkeeper/internal/sales/voucher"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// renewEvery is how often Innkeeper looks for what is due.
	renewEvery = time.Hour
	// calm is how long it waits after a start. An update that does not go well puts an
	// earlier copy of the database back before that. Bills sent in between would be sent
	// again.
	calm = 5 * time.Minute
	// showDays is how far the staff see ahead.
	showDays  = 30
	showBills = 100
	mostLead  = 60
	// A domain is billed domainAhead days before the day by which its registrar has to know that it
	// goes on, and is to be paid domainPaid days before it (ADR-0053, decision 24): a transfer needs
	// some days, and so does whoever forgot it. domainNear is how far that day and the one on which
	// a period begins can be from each other at most; with more, it is that of another year.
	domainAhead, domainPaid, domainNear = 30, 10, 60
	// domainRemind is how many days before such a bill at least its customer is reminded.
	domainRemind = 7
	// kindDomain is the kind of the products that are endings of domains.
	kindDomain = "domain"
	// leastDue is how many days somebody has at least to pay a bill that comes late.
	leastDue   = 7
	mostBehind = 40 // periods of one subscription on one bill
)

var (
	errNoSubscription = connect.NewError(connect.CodeNotFound, "no customer has this, or it ended")
	errNoPeriod       = connect.NewError(connect.CodeFailedPrecondition, "this is paid once: it has no period that ends")
	errNotAutomatic   = connect.NewError(connect.CodeFailedPrecondition, "bills do not come by themselves yet: turn it on first")
	errBroken         = "something went wrong in Innkeeper; the control plane's log says what"
)

// item is a period of something that a customer has, or the fee with which it begins.
type item struct {
	sub  db.LivingSubscriptionsRow
	line Line
	// begins is the first day of what it is for, and billOn that on which it is billed.
	begins, billOn time.Time
	// payBy is by when it has to be paid, if that is not as with other bills.
	payBy *time.Time
}

// after is until when something is billed once the items of it are.
type after struct {
	id       uuid.UUID
	billedTo time.Time
	anchor   int
	// risen says that it has another price from now on.
	risen bool
	// left is for how many periods more a voucher holds; nil if that does not change.
	left *int32
	// again is a renewal after which the law of the United Kingdom lets consumers withdraw once
	// more. Nil for none.
	again *again
}

// again is the first day of such a renewal. AfterLess says that it is the first one at the full
// price, and not one of a year or more.
type again struct {
	since     time.Time
	afterLess bool
}

// describe is what a bill says of something that a customer has.
func describe(r db.LivingSubscriptionsRow) string {
	if r.ProjectName != "" {
		return r.ProductName + " (" + r.ProjectName + ")"
	}
	return r.ProductName
}

// domainOf is the name of the domain that somebody has by a contract for one.
func domainOf(r db.LivingSubscriptionsRow) string {
	return strings.TrimPrefix(r.ProductName, sales.DomainName(""))
}

func priceOf(r db.LivingSubscriptionsRow) money.Amount {
	if r.Subscription.AgreedAmount.Valid {
		return amount(r.Subscription.AgreedAmount.Int64, r.ProductPrice.Currency)
	}
	return amount(r.ProductPrice.Amount, r.ProductPrice.Currency)
}

// lessOf is what somebody pays less for the next period.
func lessOf(r db.LivingSubscriptionsRow) (voucher.Less, error) {
	return sales.LessOf(r.VoucherKind, r.VoucherPercent, r.VoucherAmount, r.ProductPrice.Currency, r.Subscription.VoucherLeft)
}

// paysOn is what somebody pays for the next period, which begins on a day: the price, less
// what a voucher takes off.
func paysOn(r db.LivingSubscriptionsRow, first time.Time) (db.ProductPrice, error) {
	p := priceOn(r, first)
	l, err := lessOf(r)
	if err != nil {
		return p, err
	}
	a, err := l.Off(amount(p.Amount, p.Currency))
	p.Amount = a.Units()
	return p, err
}

// priceOn is the price of something for a period that begins on a day: what was agreed, or
// the list's, or another one that they know of by then.
func priceOn(r db.LivingSubscriptionsRow, first time.Time) db.ProductPrice {
	p := r.ProductPrice
	switch {
	case r.Subscription.AgreedAmount.Valid:
		p.Amount = r.Subscription.AgreedAmount.Int64
	case r.RiseOn != nil && !first.Before(*r.RiseOn):
		p.Amount, p.TaxIncluded = r.RiseAmount.Int64, r.RiseTaxIncluded.Bool
	}
	return p
}

// renewBy is the day by which the registrar of a domain has to know whether it goes on for a period
// that begins on a day, or nil for what is no domain.
func renewBy(r db.LivingSubscriptionsRow, first time.Time) *time.Time {
	if r.DomainEnds == nil {
		return nil
	}
	by := day(*r.DomainEnds)
	for by.AddDate(0, 0, domainNear).Before(first) {
		by = by.AddDate(1, 0, 0) // that year is billed already
	}
	if by.After(first) {
		by = first // it was registered some days after it was ordered
	}
	return &by
}

// earlierBy is how many days sooner than other things something is billed.
func earlierBy(r db.LivingSubscriptionsRow, first time.Time, lead int) int {
	by := renewBy(r, first)
	if by == nil {
		return 0
	}
	return max(int(period.Days(*by, first))+domainAhead-lead, 0)
}

// comes works out what of all that one customer has begins on a day or before it, so many
// days ahead of which it is billed.
func comes(subs []db.LivingSubscriptionsRow, today, before time.Time, lead int, language string) ([]item, []after, error) {
	type start struct {
		on     time.Time
		anchor int
	}
	// When each hosting renews, for the extras that go with it. Hosting comes first.
	renews := map[uuid.UUID]start{}
	var items []item
	var ends []after
	for _, r := range subs {
		sub, p := r.Subscription, period.Period(r.ProductPrice.Period)
		if sub.BilledTo == nil || r.Unpaid {
			continue // the next bill waits until the last one is paid
		}
		line := func(text string, a money.Amount) Line {
			return Line{Description: text, Quantity: 1, Price: a, TaxIncluded: r.ProductPrice.TaxIncluded, ByHand: r.ByHand, Subscription: &sub.ID}
		}
		first, anchor, began := sub.BilledTo.AddDate(0, 0, 1), int(sub.Anchor.Int16), len(items)
		add := func(l Line) {
			i := item{sub: r, line: l, begins: first, billOn: first.AddDate(0, 0, -lead-earlierBy(r, first, lead))}
			if i.billOn.Before(today) || sub.Fresh && p.Months() > 0 {
				i.billOn = today
			}
			if starts := day(sub.StartedAt); i.billOn.Before(starts) {
				i.billOn = starts // what somebody will have in the place of something is billed once they have it
			}
			if by := renewBy(r, first); by != nil && !sub.Fresh {
				until := by.AddDate(0, 0, -domainPaid)
				i.payBy = &until
			}
			items = append(items, i)
		}
		less, err := lessOf(r)
		if err != nil {
			return nil, nil, err
		}
		// off is a price and what the bill says of it, with the voucher as long as it holds.
		off := func(price money.Amount) (money.Amount, string, error) {
			a, err := less.Off(price)
			if err != nil || a == price {
				return price, describe(r), err
			}
			return a, paper.Less(language, describe(r), less, r.Voucher), nil
		}
		left := func() *int32 {
			if !sub.VoucherLeft.Valid || less.Periods == int(sub.VoucherLeft.Int32) {
				return nil
			}
			n := int32(less.Periods) //nolint:gosec // less than the database had
			return &n
		}
		if p.Months() == 0 {
			// What is billed once is billed at once, unless somebody has brought it along for a day to come.
			if sub.Fresh && !first.After(before) {
				price, text, err := off(priceOf(r))
				if err != nil {
					return nil, nil, err
				}
				add(line(text, price))
				less = less.Next()
				ends = append(ends, after{id: sub.ID, billedTo: *sub.BilledTo, anchor: anchor, left: left()})
			}
			continue
		}
		fresh, risen := sub.Fresh, false
		var renewed *again
		if fresh && r.ProductPrice.Setup > 0 && sub.FollowsID == nil && (less.Kind != voucher.NoFee || less.Periods == 0) {
			fee := paper.Fee
			if r.Kind == kindDomain {
				fee = paper.Back
			}
			add(line(fee(language, describe(r)), amount(r.ProductPrice.Setup, r.ProductPrice.Currency)))
		}
		for n := 0; (fresh || !first.AddDate(0, 0, -earlierBy(r, first, lead)).After(before)) && n < mostBehind; n++ {
			if sub.EndsOn != nil && first.After(*sub.EndsOn) {
				break
			}
			at, end := priceOn(r, first), p.Next(first, anchor)
			price, text, err := off(amount(at.Amount, at.Currency))
			if err != nil {
				return nil, nil, err
			}
			switch {
			case fresh:
			case p.Months() >= period.Year.Months():
				renewed = &again{since: first}
			case renewed == nil && sub.VoucherLeft.Valid && less.Periods == 0 && less.Kind != voucher.NoFee:
				renewed = &again{since: first, afterLess: true}
			}
			less = less.Next()
			risen = risen || r.RiseOn != nil && !first.Before(*r.RiseOn)
			full := period.Days(first, end)
			if h, ok := renews[hostingOf(r)]; ok && fresh {
				// The first period of an extra ends when its project's hosting renews.
				anchor = h.anchor
				end, full = p.First(first, h.on, anchor)
			} else if fresh && r.Kind == kindDomain && sub.CotermTo != nil && sub.CotermTo.After(first) {
				// It costs a year at the registry, however many days are left of it.
				end, full = *sub.CotermTo, period.Days(first, *sub.CotermTo)
			} else if fresh && sub.CotermTo != nil && sub.CotermTo.After(first) {
				end, full = p.First(first, *sub.CotermTo, anchor)
			}
			if sub.EndsOn != nil && end.After(sub.EndsOn.AddDate(0, 0, 1)) {
				end = sub.EndsOn.AddDate(0, 0, 1)
			}
			if days := period.Days(first, end); days < full {
				parts, err := price.Share(days, full-days)
				if err != nil {
					return nil, nil, err
				}
				price = parts[0]
			}
			l := line(text, price)
			l.TaxIncluded = at.TaxIncluded
			from, to := first, end.AddDate(0, 0, -1)
			l.From, l.To = &from, &to
			add(l)
			first, fresh = end, false
		}
		if len(items) > began {
			ends = append(ends, after{id: sub.ID, billedTo: first.AddDate(0, 0, -1), anchor: anchor, risen: risen, left: left(), again: renewed})
		}
		if r.Kind == "hosting" {
			renews[sub.ID] = start{first, anchor}
		}
	}
	return items, ends, nil
}

// hostingOf is the hosting of the project for which something is an extra.
func hostingOf(r db.LivingSubscriptionsRow) uuid.UUID {
	if r.Kind != "extra" || r.HostingID == nil {
		return uuid.Nil
	}
	return *r.HostingID
}

// renew bills one customer for all that is due, in one bill. It returns its number, or
// nothing if nothing was due.
func (s *Service) renew(ctx context.Context, customer uuid.UUID) (id uuid.UUID, number string, err error) {
	currency, err := s.store.Queries().CurrencyOfCustomer(ctx, customer)
	if store.IsNotFound(err) {
		return id, "", nil
	}
	if err == nil {
		err = s.freshRates(ctx, customer, currency)
	}
	if err != nil {
		return id, "", err
	}
	err = s.asking(ctx, func(ctx context.Context, tx pgx.Tx, q *db.Queries) error {
		id, number = uuid.Nil, ""
		org, err := lock(ctx, q, customer)
		if err != nil {
			return err
		}
		h, err := s.having(ctx, q, org)
		if err != nil {
			return err
		}
		if !h.set.automatic {
			return errNotAutomatic
		}
		id, number, err = s.bill(ctx, tx, q, h, nil, h.today.AddDate(0, 0, h.set.lead), nil)
		return err
	})
	return id, number, err
}

// bill writes one bill for all of a customer's that begins on a day or before it, or only for
// some of it, and moves on until when that is billed. By is nil for Innkeeper itself. It
// returns the bill's number, or nothing if there is nothing to bill.
func (s *Service) bill(ctx context.Context, tx pgx.Tx, q *db.Queries, h having, only func(db.LivingSubscriptionsRow) bool, before time.Time, by *uuid.UUID) (id uuid.UUID, number string, err error) {
	language := languageOf(h.deal, h.set)
	subs := h.all
	if only != nil {
		subs = slices.DeleteFunc(slices.Clone(subs), func(r db.LivingSubscriptionsRow) bool { return !only(r) })
	}
	items, ends, err := comes(subs, h.today, before, h.set.lead, language)
	if err != nil || len(ends) == 0 {
		return id, "", err
	}
	// What costs nothing is on no bill.
	var lines []Line
	for _, i := range items {
		if !i.line.Price.IsZero() {
			lines = append(lines, i.line)
		}
	}
	when := paidFor(items)
	for _, e := range ends {
		if err := q.SetBilledTo(ctx, db.SetBilledToParams{ID: e.id, BilledTo: e.billedTo, Anchor: int16(e.anchor)}); err != nil { //nolint:gosec // a day of the month
			return id, "", err
		}
		if e.left != nil {
			if err := q.SetVoucherLeft(ctx, db.SetVoucherLeftParams{ID: e.id, VoucherLeft: *e.left}); err != nil {
				return id, "", err
			}
		}
		if e.again != nil && h.withdrawsAgain(e.id) {
			if err := q.InsertRenewalNotice(ctx, db.InsertRenewalNoticeParams{SubscriptionID: e.id, Since: e.again.since, AfterLess: e.again.afterLess}); err != nil {
				return id, "", err
			}
		}
		if e.risen {
			if err := q.ApplyPriceOffer(ctx, e.id); err != nil {
				return id, "", err
			}
		}
	}
	if len(lines) == 0 {
		return id, "", nil
	}
	if h.deal.Buyer == nil {
		return id, "", errNoBuyer
	}
	t, err := Sum(lines[0].Price.Currency(), lines, taxesOf(ctx, h.deal))
	if err != nil {
		return id, "", err
	}
	made, err := q.InsertInvoice(ctx, db.InsertInvoiceParams{
		ID: h.billID, SellerID: h.deal.Seller.ID, CustomerID: &h.org.ID, Kind: kindInvoice, Currency: t.Gross.Currency(), Net: t.Net.Units(), Tax: t.Tax.Units(), Gross: t.Gross.Units(), Language: language, Now: h.now, By: by,
	})
	if err != nil {
		return id, "", err
	}
	if err := put(ctx, q, made.ID, t, nil); err != nil {
		return id, "", err
	}
	i, hash, err := s.issueDraft(ctx, tx, q, h.org.ID, made.ID, when, by)
	if err != nil {
		return id, "", err
	}
	details := map[string]string{"customer": h.org.Name, "number": *i.Number, "gross": amount(i.Gross, i.Currency).String(), "sha256": hash}
	if by == nil {
		details["by"] = "itself"
	}
	_, err = audit.Append(ctx, q, h.now, audit.Event{Action: audit.ActionInvoiceIssued, ActorUserID: by, TargetType: "invoice", TargetID: i.ID.String(), Details: details})
	return i.ID, *i.Number, err
}

// paidFor says when a bill for these is to be paid.
func paidFor(items []item) paidBy {
	when := paidBy{notBefore: &items[0].begins}
	for _, i := range items {
		if i.begins.Before(*when.notBefore) {
			when.notBefore = &i.begins
		}
		if i.payBy != nil && (when.by == nil || i.payBy.Before(*when.by)) {
			when.by = i.payBy
		}
	}
	return when
}

// Run does once an hour what Round does, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	for wait := calm; ; wait = renewEvery {
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-time.After(wait):
		}
		if err := s.Round(ctx); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "bill customers and look after their bills", "error", err)
		}
	}
}

// Round bills customers for what is due and takes the money, writes about what is late, removes
// projects whose product has ended, and writes down what comes in: for each seller, by its own
// settings. What fails does not keep the rest from it.
func (s *Service) Round(ctx context.Context) error {
	var failed []error
	for _, step := range []struct {
		what string
		do   func(context.Context, db.Seller, settings) error
	}{
		{"bill what is due", s.renewAll},
		{"take what is due", s.takeDue},
		{"write about what is late", s.remindLate},
		{"remove projects whose product has ended", s.removeEnded},
		{"write down what comes in each month", s.markIncome},
	} {
		if err := s.each(ctx, step.do); err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", step.what, err))
		}
	}
	return errors.Join(failed...)
}

// Wake has what is due billed now, and not within the hour.
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// renewAll ends what was to end before today, and bills all customers of a seller for whom something
// is due. One with whom that fails does not keep the others from it.
func (s *Service) renewAll(ctx context.Context, seller db.Seller, set settings) error {
	q, now := s.store.Queries(), s.now()
	today := dayOf(set, seller, now)
	customers, err := q.CustomersToEnd(ctx, db.CustomersToEndParams{SellerID: seller.ID, Today: today})
	if err != nil {
		return err
	}
	if set.automatic {
		bill, err := q.CustomersToBill(ctx, db.CustomersToBillParams{SellerID: seller.ID, Before: today.AddDate(0, 0, set.lead), DomainsBefore: today.AddDate(0, 0, domainAhead)})
		if err != nil {
			return err
		}
		customers = append(customers, bill...)
	}
	remind, err := q.CustomersToRemind(ctx, db.CustomersToRemindParams{SellerID: seller.ID, Soon: today.AddDate(0, 0, set.remindDays), DomainsSoon: today.AddDate(0, 0, domainAhead+domainRemind), Short: set.remindShort, LongAgo: now.Add(-remindAgain)})
	if err != nil {
		return err
	}
	if set.automatic {
		customers = append(customers, remind...)
	}
	done := map[uuid.UUID]bool{}
	for _, c := range customers {
		if done[c] {
			continue
		}
		done[c] = true
		if err := s.renewOrSay(ctx, seller.ID, c, set.automatic); err != nil {
			return err
		}
	}
	return s.tellProblems(ctx, seller.ID)
}

// renewOrSay ends what is due to end, and is renew where bills come by themselves. It writes
// down why something could not be done. Its error is one about the database.
func (s *Service) renewOrSay(ctx context.Context, seller, customer uuid.UUID, automatic bool) error {
	q := s.store.Queries()
	err := s.endDue(ctx, customer)
	if err == nil && automatic {
		// Whoever is to hear that something renews hears it before the bill.
		if err = s.remind(ctx, customer); err == nil {
			_, _, err = s.renew(ctx, customer)
		}
	}
	if err == nil {
		return q.DeleteBillingProblem(ctx, customer)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	problem := errBroken
	var known *connect.Error
	if errors.As(err, &known) && known.Code() != connect.CodeInternal {
		problem = known.Message()
	} else {
		s.log.ErrorContext(ctx, "bill a customer, or end what they have", "customer", customer, "error", err)
	}
	return q.SetBillingProblem(ctx, db.SetBillingProblemParams{SellerID: seller, CustomerID: customer, Problem: problem, Now: s.now()})
}

// tellProblems writes to the staff about customers of a seller who could not be billed, once for
// each reason.
func (s *Service) tellProblems(ctx context.Context, seller uuid.UUID) error {
	return s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		all, err := q.ListBillingProblems(ctx, seller)
		if err != nil {
			return err
		}
		all = slices.DeleteFunc(all, func(p db.ListBillingProblemsRow) bool { return p.BillingProblem.ToldAt != nil })
		if len(all) == 0 {
			return nil
		}
		var b strings.Builder
		b.WriteString("Innkeeper wanted to bill these customers, and could not:\n\n")
		for i, p := range all {
			if i == 20 {
				b.WriteString("- and " + strconv.Itoa(len(all)-i) + " more\n")
				break
			}
			b.WriteString("- " + p.CustomerName + ": " + p.BillingProblem.Problem + "\n")
		}
		b.WriteString("\nIt tries again each hour. Nothing else happens to them by it.\n\n" + s.cfg.PublicURL + "/console/sales/renewals\n")
		subject := "Innkeeper: a customer could not be billed"
		if len(all) > 1 {
			subject = "Innkeeper: " + strconv.Itoa(len(all)) + " customers could not be billed"
		}
		if err := s.tell(ctx, tx, q, seller, subject, b.String()); err != nil {
			return err
		}
		return q.ToldBillingProblems(ctx, db.ToldBillingProblemsParams{SellerID: seller, Now: s.now()})
	})
}

// billedByHand takes a bill that somebody wrote for a time as said for what the customer has:
// it is not billed for that time once more.
func billedByHand(ctx context.Context, q *db.Queries, invoice uuid.UUID) error {
	rows, err := q.BilledByHand(ctx, invoice)
	if err != nil {
		return err
	}
	for _, r := range rows {
		sub, err := q.LockSubscription(ctx, r.ID)
		if err != nil {
			return err
		}
		if sub.BilledTo != nil && !sub.BilledTo.Before(r.PeriodTo) {
			continue
		}
		anchor := int16(r.PeriodTo.AddDate(0, 0, 1).Day()) //nolint:gosec // a day of the month
		if sub.Anchor.Valid && !sub.Fresh {
			anchor = sub.Anchor.Int16
		}
		if err := q.SetBilledTo(ctx, db.SetBilledToParams{ID: r.ID, BilledTo: r.PeriodTo, Anchor: anchor}); err != nil {
			return err
		}
	}
	return nil
}

// SetAutomaticBilling implements the RenewalService.
func (s *Service) SetAutomaticBilling(ctx context.Context, req *billingv1.SetAutomaticBillingRequest) (*billingv1.SetAutomaticBillingResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	if req.GetLeadDays() > mostLead {
		return nil, form.Invalid("bills can come %d days before at most", mostLead)
	}
	if req.GetAutomatic() {
		// Then money is taken by itself, too. After a backup, some of it was paid already.
		if r, err := askedGateway(ctx, s.store.Queries()); err == nil && r.PaymentService.MissedSince != nil {
			if err := s.ask(ctx, r.PaymentService, false); err != nil {
				s.log.WarnContext(ctx, "ask the payment service what was paid since the backup", "error", err)
			}
			if r, err = askedGateway(ctx, s.store.Queries()); err == nil && r.PaymentService.MissedSince != nil {
				return nil, errMissed
			}
		}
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
		if err := q.SaveAutomaticBilling(ctx, db.SaveAutomaticBillingParams{SellerID: seller.ID, DueDays: usualDueDays, Automatic: req.GetAutomatic(), LeadDays: int32(req.GetLeadDays()), Now: now}); err != nil { //nolint:gosec // up to 60
			return err
		}
		return by.Record(ctx, q, audit.ActionAutomaticBilling, "seller", seller.ID, now, map[string]string{"automatic": strconv.FormatBool(req.GetAutomatic()), "lead_days": strconv.Itoa(int(req.GetLeadDays()))})
	})
	if err != nil {
		return nil, s.fail(ctx, "set whether bills come by themselves", err)
	}
	s.Wake()
	return &billingv1.SetAutomaticBillingResponse{}, nil
}

// SetBilledTo implements the RenewalService.
func (s *Service) SetBilledTo(ctx context.Context, req *billingv1.SetBilledToRequest) (*billingv1.SetBilledToResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetSubscriptionId())
	if err != nil {
		return nil, errNoSubscription
	}
	now := s.now()
	to := day(req.GetBilledTo().AsTime())
	if req.GetBilledTo() == nil || to.Before(now.AddDate(-1, 0, 0)) || to.After(now.AddDate(5, 0, 0)) {
		return nil, form.Invalid("enter the last day that is paid: not more than a year ago, and not more than five years ahead")
	}
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		sub, err := q.GetSubscription(ctx, id)
		if store.IsNotFound(err) {
			return errNoSubscription
		}
		if err != nil {
			return err
		}
		org, err := lock(ctx, q, sub.CustomerID)
		if err != nil {
			return err
		}
		if sub, err = q.LockSubscription(ctx, id); err != nil {
			return err
		}
		if sub.EndedAt != nil {
			return errNoSubscription
		}
		price, err := q.GetPrice(ctx, sub.PriceID)
		if err != nil {
			return err
		}
		if period.Period(price.Period).Months() == 0 {
			return errNoPeriod
		}
		if b, err := q.BilledBeyond(ctx, db.BilledBeyondParams{SubscriptionID: id, Day: to}); err == nil {
			return connect.NewError(connect.CodeFailedPrecondition, b.Number+" is for a time until "+b.PeriodTo.Format(time.DateOnly)+": take it back first, or enter a later day")
		} else if !store.IsNotFound(err) {
			return err
		}
		was := ""
		if sub.BilledTo != nil {
			was = sub.BilledTo.Format(time.DateOnly)
		}
		if err := q.SetBilledTo(ctx, db.SetBilledToParams{ID: id, BilledTo: to, Anchor: int16(to.AddDate(0, 0, 1).Day())}); err != nil { //nolint:gosec // a day of the month
			return err
		}
		return by.Record(ctx, q, audit.ActionBilledToSet, "customer", org.ID, now, map[string]string{"customer": org.Name, "subscription": id.String(), "billed_to": to.Format(time.DateOnly), "was": was})
	})
	if err != nil {
		return nil, s.fail(ctx, "say until when something is paid", err)
	}
	s.Wake()
	return &billingv1.SetBilledToResponse{}, nil
}

// BillNow implements the RenewalService.
func (s *Service) BillNow(ctx context.Context, req *billingv1.BillNowRequest) (*billingv1.BillNowResponse, error) {
	customer, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoCustomer
	}
	id, number, err := s.renew(ctx, customer)
	if err != nil {
		return nil, s.fail(ctx, "bill a customer", err)
	}
	if err := s.store.Queries().DeleteBillingProblem(ctx, customer); err != nil {
		return nil, s.fail(ctx, "bill a customer", err)
	}
	if number == "" {
		return &billingv1.BillNowResponse{}, nil
	}
	return &billingv1.BillNowResponse{InvoiceId: id.String(), InvoiceNumber: number}, nil
}

// ReadRenewals implements the RenewalService.
func (s *Service) ReadRenewals(ctx context.Context, req *billingv1.ReadRenewalsRequest) (*billingv1.ReadRenewalsResponse, error) {
	var only *uuid.UUID
	if req.GetCustomerId() != "" {
		id, err := uuid.Parse(req.GetCustomerId())
		if err != nil {
			return nil, errNoCustomer
		}
		only = &id
	}
	q, now := s.store.Queries(), s.now()
	who := asked
	if only != nil {
		who = func(ctx context.Context, q *db.Queries, now time.Time) (db.Seller, settings, error) {
			return sellerOf(ctx, q, *only, now)
		}
	}
	seller, set, err := who(ctx, q, now)
	if err != nil {
		return nil, s.fail(ctx, "read what will be billed", err)
	}
	out := &billingv1.ReadRenewalsResponse{Automatic: set.automatic, LeadDays: uint32(set.lead)} //nolint:gosec // up to 60
	out.RemindDays, out.RemindShort = uint32(set.remindDays), set.remindShort                    //nolint:gosec // up to 90
	if set.restored != nil {
		out.RestoredFrom = timestamppb.New(*set.restored)
	}
	subs, err := q.LivingSubscriptions(ctx, db.LivingSubscriptionsParams{SellerID: &seller.ID, CustomerID: only})
	if err != nil {
		return nil, s.fail(ctx, "read what customers have", err)
	}
	if only != nil {
		// As they know it. The staff's list of all has the host's names.
		language, err := sales.LanguageOf(ctx, q, *only)
		if err != nil {
			return nil, s.fail(ctx, "read what language they read", err)
		}
		in, err := sales.WordsIn(ctx, q, language)
		if err != nil {
			return nil, s.fail(ctx, "read what products are called", err)
		}
		for i, r := range subs {
			subs[i].ProductName = in.Name(r.Subscription.ProductID, r.ProductName)
		}
	}
	today := dayOf(set, seller, now)
	for _, r := range subs {
		p := period.Period(r.ProductPrice.Period)
		if r.Subscription.BilledTo != nil || p.Months() == 0 {
			continue
		}
		began := period.DayIn(period.Zone(set.zone, seller.Country), r.Subscription.StartedAt)
		end := p.Next(began, began.Day())
		for !end.After(today) {
			end = p.Next(end, began.Day())
		}
		out.Undated = append(out.Undated, &billingv1.Undated{
			SubscriptionId: r.Subscription.ID.String(), CustomerId: r.Subscription.CustomerID.String(), CustomerName: r.CustomerName, Description: describe(r),
			StartedAt: timestamppb.New(r.Subscription.StartedAt), Guess: timestamppb.New(end.AddDate(0, 0, -1)),
		})
	}
	if err := s.coming(ctx, q, subs, set, today, now, out); err != nil {
		return nil, s.fail(ctx, "work out what will be billed", err)
	}
	problems, err := q.ListBillingProblems(ctx, seller.ID)
	if err != nil {
		return nil, s.fail(ctx, "read who could not be billed", err)
	}
	for _, p := range problems {
		if only != nil && p.BillingProblem.CustomerID != *only {
			continue
		}
		out.Problems = append(out.Problems, &billingv1.BillingProblem{CustomerId: p.BillingProblem.CustomerID.String(), CustomerName: p.CustomerName, Problem: p.BillingProblem.Problem, Since: timestamppb.New(p.BillingProblem.Since)})
	}
	return out, nil
}

// coming works out the bills of the next days.
func (s *Service) coming(ctx context.Context, q *db.Queries, subs []db.LivingSubscriptionsRow, set settings, today, now time.Time, out *billingv1.ReadRenewalsResponse) error {
	bills, err := nextBills(subs, today, today.AddDate(0, 0, showDays), set)
	if err != nil {
		return err
	}
	if len(bills) > showBills {
		bills, out.More = bills[:showBills], true
	}
	for _, b := range bills {
		deal, _, _, err := readDeal(ctx, q, b.customer, now)
		if err != nil {
			return err
		}
		m := &billingv1.ComingBill{CustomerId: b.customer.String(), CustomerName: b.items[0].sub.CustomerName, BillOn: timestamppb.New(b.on), Due: !b.on.After(today), Lines: b.lines()}
		t, err := b.sum(deal)
		if err != nil {
			return err
		}
		m.Gross, m.PlusTax = units(t.Gross.Units(), t.Gross.Currency()), t.PlusTax
		out.Coming = append(out.Coming, m)
	}
	return nil
}

// nextBill is what one customer will be billed for on a day.
type nextBill struct {
	customer uuid.UUID
	on       time.Time
	items    []item
}

// lines are what it is for.
func (b *nextBill) lines() []*billingv1.RenewalLine {
	out := make([]*billingv1.RenewalLine, len(b.items))
	for n, i := range b.items {
		out[n] = &billingv1.RenewalLine{SubscriptionId: i.sub.Subscription.ID.String(), Description: i.line.Description}
		if i.line.From != nil {
			out[n].From, out[n].To = timestamppb.New(*i.line.From), timestamppb.New(*i.line.To)
		}
	}
	return out
}

// sum works the bill out. Nobody is asked for taxes that somebody else says.
func (b *nextBill) sum(deal sales.Deal) (Total, error) {
	lines := make([]Line, len(b.items))
	for n, i := range b.items {
		lines[n] = i.line
	}
	return Sum(lines[0].Price.Currency(), lines, taxes{decide: deal.Tax})
}

// nextBills works out the bills from today to a day, the next one first. What each customer
// has stands together, as in the database's answer.
func nextBills(subs []db.LivingSubscriptionsRow, today, last time.Time, set settings) ([]*nextBill, error) {
	var bills []*nextBill
	for len(subs) > 0 {
		n := slices.IndexFunc(subs, func(r db.LivingSubscriptionsRow) bool {
			return r.Subscription.CustomerID != subs[0].Subscription.CustomerID
		})
		if n < 0 {
			n = len(subs)
		}
		items, _, err := comes(subs[:n], today, last.AddDate(0, 0, set.lead), set.lead, set.language)
		if err != nil {
			return nil, err
		}
		byDay := map[time.Time]*nextBill{}
		for _, i := range items {
			if i.billOn.After(last) || i.line.Price.IsZero() {
				continue
			}
			b := byDay[i.billOn]
			if b == nil {
				b = &nextBill{customer: subs[0].Subscription.CustomerID, on: i.billOn}
				byDay[i.billOn], bills = b, append(bills, b)
			}
			b.items = append(b.items, i)
		}
		subs = subs[n:]
	}
	slices.SortStableFunc(bills, func(a, b *nextBill) int { return a.on.Compare(b.on) })
	return bills, nil
}
