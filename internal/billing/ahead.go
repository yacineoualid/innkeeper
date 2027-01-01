// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/billing/unpaid"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// aheadMonths is how far customers see ahead: whoever pays once a year sees the next bill as well.
	aheadMonths = 13
	aheadBills  = 6
)

// ReadAhead implements the AheadService.
func (s *Service) ReadAhead(ctx context.Context, req *billingv1.ReadAheadRequest) (*billingv1.ReadAheadResponse, error) {
	customer, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoCustomer
	}
	q, now, out := s.store.Queries(), s.now(), &billingv1.ReadAheadResponse{}
	err = func() error {
		if err := form.Open(ctx, q); err != nil {
			return err
		}
		seller, set, err := sellerOf(ctx, q, customer, now)
		if err != nil {
			return err
		}
		today := dayOf(set, seller, now)
		if out.Bills, err = s.billsAhead(ctx, q, customer, seller, set, today, now); err != nil {
			return err
		}
		out.Late, err = s.behind(ctx, q, customer, seller, set, today, now)
		return err
	}()
	if err != nil {
		return nil, s.fail(ctx, "look ahead for a customer", err)
	}
	return out, nil
}

// billsAhead are the next bills of a customer. None if somebody writes them by hand: then nobody knows when.
func (s *Service) billsAhead(ctx context.Context, q *db.Queries, customer uuid.UUID, seller db.Seller, set settings, today, now time.Time) ([]*billingv1.BillAhead, error) {
	if !set.automatic {
		return nil, nil
	}
	subs, err := q.LivingSubscriptions(ctx, db.LivingSubscriptionsParams{SellerID: &seller.ID, CustomerID: &customer})
	if err != nil || len(subs) == 0 {
		return nil, err
	}
	language, err := sales.LanguageOf(ctx, q, customer)
	if err != nil {
		return nil, err
	}
	in, err := sales.WordsIn(ctx, q, language)
	if err != nil {
		return nil, err
	}
	for i, r := range subs {
		subs[i].ProductName = in.Name(r.Subscription.ProductID, r.ProductName)
	}
	deal, _, _, err := readDeal(ctx, q, customer, now)
	if err != nil {
		return nil, err
	}
	set.language = languageOf(deal, set)
	bills, err := nextBills(subs, today, today.AddDate(0, aheadMonths, 0), set)
	if err != nil {
		return nil, err
	}
	// Whether they keep a way with which it is paid by itself.
	_, way, err := wayOf(ctx, q, seller.ID, customer)
	if err != nil && !errors.Is(err, errNoWay) {
		return nil, err
	}
	keeps := err == nil
	var out []*billingv1.BillAhead
	for _, b := range bills[:min(len(bills), aheadBills)] {
		t, err := b.sum(deal)
		if err != nil {
			return nil, err
		}
		due := paidFor(b.items).due(b.on, int(set.dueDays))
		out = append(out, &billingv1.BillAhead{
			BillOn: timestamppb.New(b.on), DueOn: timestamppb.New(due), Lines: b.lines(), Gross: units(t.Gross.Units(), t.Gross.Currency()), PlusTax: t.PlusTax,
			Taken: keeps && !due.Before(way.AgreedOn),
		})
	}
	return out, nil
}

// behind says what comes of the bills of a customer that are late. Why the staff leave somebody out, or what
// keeps Innkeeper from suspending anything today, is the staff's.
func (s *Service) behind(ctx context.Context, q *db.Queries, customer uuid.UUID, seller db.Seller, set settings, today, now time.Time) ([]*billingv1.BillBehind, error) {
	all, err := s.lateBills(ctx, q, seller, set, &customer, now)
	if err != nil || len(all) == 0 {
		return nil, err
	}
	ids := make([]uuid.UUID, len(all))
	for i, l := range all {
		ids[i] = l.ID
	}
	rows, err := q.TriesOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	tried := map[uuid.UUID]db.TriesOfRow{}
	for _, t := range rows {
		tried[t.InvoiceID] = t
	}
	// Nothing happens by itself where letters are off, or cannot be sent.
	goes := set.lateFrom != nil
	if goes {
		if goes, err = s.cfg.Emails(ctx, q); err != nil {
			return nil, err
		}
	}
	out := make([]*billingv1.BillBehind, len(all))
	for i, l := range all {
		out[i] = l.toldCustomer(set, tried, today, goes)
	}
	return out, nil
}

// toldCustomer is a late bill for whoever owes it.
func (l late) toldCustomer(set settings, tried map[uuid.UUID]db.TriesOfRow, today time.Time, goes bool) *billingv1.BillBehind {
	m := l.message(set, tried, today)
	out := &billingv1.BillBehind{
		InvoiceId: m.GetInvoiceId(), Number: m.GetNumber(), Owed: m.GetOwed(), DueOn: m.GetDueOn(), Projects: m.GetProjects(),
		Refused: m.GetTries() > 0, TryOn: m.GetTryOn(), StoppedOn: m.GetSuspendedOn(), EndedOn: m.GetEndedOn(),
	}
	switch l.wait {
	case billingv1.LateWait_LATE_WAIT_MOVING:
		out.Waits = billingv1.Behind_BEHIND_MOVING
	case billingv1.LateWait_LATE_WAIT_DISPUTED:
		out.Waits = billingv1.Behind_BEHIND_DISPUTED
	case billingv1.LateWait_LATE_WAIT_MORE_TIME:
		out.Waits, out.MoreUntil = billingv1.Behind_BEHIND_MORE_TIME, m.GetMoreUntil()
	}
	if !goes || l.quiet() || l.EndedOn != nil {
		return out
	}
	stops, ok := l.standsStill(today)
	if ok {
		out.StopsOn = timestamppb.New(stops)
	}
	if l.SuspendedOn != nil {
		stops, ok = *l.SuspendedOn, true
	}
	if ends, will := l.endsOn(stops, today); ok && will {
		out.EndsOn = timestamppb.New(ends)
	}
	return out
}

// standsStill is the day on which what a bill is for is suspended: the one that the letters said, or the one that the
// next letter will say if nobody pays until then. False for never.
func (l late) standsStill(today time.Time) (time.Time, bool) {
	if l.SuspendedOn != nil {
		return time.Time{}, false
	}
	if day, ok := l.stops(today); ok {
		return day, true
	}
	if l.step != unpaid.First && l.step != unpaid.Second && l.step != unpaid.Last {
		return time.Time{}, false
	}
	letter := l.on
	if letter.Before(today) {
		letter = today
	}
	return l.rules.Says(l.bill, letter)
}

// endsOn is the day on which it ends, once it was suspended on a day. False for never.
func (l late) endsOn(suspended, today time.Time) (time.Time, bool) {
	if l.rules.End == 0 {
		return time.Time{}, false
	}
	step, on, ok := l.rules.Ending(suspended, l.EndSaidOn, nil)
	if !ok {
		return time.Time{}, false
	}
	if step == unpaid.EndsLetter {
		if on.Before(today) {
			on = today
		}
		on = l.rules.EndsOn(suspended, on)
	}
	return on, true
}
