// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"cmp"
	"context"
	"slices"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/period"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// spread is for how many months income is written down: six years, into which every period that
// one can sell goes without a rest. It is divided only where it is shown.
const spread = 72

// earning is what somebody pays again and again for one thing.
type earning struct {
	sub      db.LivingSubscriptionsRow
	currency string
	// six is what they pay in six years, without tax.
	six int64
}

func (e earning) ends() bool {
	return e.sub.Subscription.EndsOn != nil && e.sub.Subscription.BecomesPriceID == nil
}

// earnings is what customers pay again and again, as it is on a day: the price of the next
// period, less what a voucher takes off that, and without the tax that would be in it. What
// costs nothing is not in it, nor what was to end before that day.
func (d *deals) earnings(ctx context.Context, subs []db.LivingSubscriptionsRow, today time.Time) ([]earning, error) {
	var out []earning
	for _, r := range subs {
		months := period.Period(r.ProductPrice.Period).Months()
		if months == 0 || r.Subscription.EndsOn != nil && r.Subscription.EndsOn.Before(today) {
			continue
		}
		next := today
		if to := r.Subscription.BilledTo; to != nil && !to.Before(today) {
			next = to.AddDate(0, 0, 1)
		}
		price, err := paysOn(r, next)
		if err != nil {
			return nil, err
		}
		whole, err := amount(price.Amount, price.Currency).Times(int64(spread / months))
		if err != nil {
			return nil, err
		}
		deal, err := d.with(ctx, r.Subscription.CustomerID)
		if err != nil {
			return nil, err
		}
		t, err := deal.Tax(r.ByHand).Price(whole, price.TaxIncluded)
		if err != nil {
			return nil, err
		}
		if n := t.Net.Units(); n > 0 {
			out = append(out, earning{sub: r, currency: price.Currency, six: n})
		}
	}
	return out, nil
}

// deals are those with several customers, each read once.
type deals struct {
	q   *db.Queries
	on  time.Time
	all map[uuid.UUID]sales.Deal
}

func (d *deals) with(ctx context.Context, customer uuid.UUID) (sales.Deal, error) {
	if known, ok := d.all[customer]; ok {
		return known, nil
	}
	deal, err := sales.ReadDeal(ctx, d.q, customer, d.on)
	if err == nil {
		d.all[customer] = deal
	}
	return deal, err
}

func dealsOn(q *db.Queries, on time.Time) *deals {
	return &deals{q: q, on: on, all: map[uuid.UUID]sales.Deal{}}
}

func firstOfMonth(d time.Time) time.Time {
	return time.Date(d.Year(), d.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// markIncome writes down once a day what comes in again. What it finds in the first hours of a
// day is how it was at the end of the day before, so it belongs to the month of that one: the
// last night of a month is what stays of it.
func (s *Service) markIncome(ctx context.Context) error {
	q, now := s.store.Queries(), s.now()
	seller, set, err := s.sellerNow(ctx, q, now)
	if code := connect.CodeOf(err); code == connect.CodeFailedPrecondition || code == connect.CodeNotFound {
		return nil // nothing is sold here
	}
	if err != nil {
		return err
	}
	today := dayOf(set, seller, now)
	if done, err := q.IncomeTakenOn(ctx, today); err != nil || done {
		return err
	}
	return s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		subs, err := q.LivingSubscriptions(ctx, nil)
		if err != nil {
			return err
		}
		all, err := dealsOn(q, today).earnings(ctx, subs, today)
		if err != nil {
			return err
		}
		month := firstOfMonth(today.AddDate(0, 0, -1))
		if err := q.StartIncomeMonth(ctx, db.StartIncomeMonthParams{Month: month, Today: today, Now: now}); err != nil {
			return err
		}
		if err := q.ClearIncomeMonth(ctx, month); err != nil {
			return err
		}
		in := db.MarkIncomeParams{Month: month}
		for _, e := range all {
			sub := e.sub.Subscription
			in.Subscriptions, in.Customers, in.Products = append(in.Subscriptions, sub.ID), append(in.Customers, sub.CustomerID), append(in.Products, sub.ProductID)
			in.Currencies, in.Amounts = append(in.Currencies, e.currency), append(in.Amounts, e.six)
			in.Unpaid, in.Ends = append(in.Unpaid, e.sub.Unpaid), append(in.Ends, e.ends())
		}
		return q.MarkIncome(ctx, in)
	})
}

// moved is how what comes in again changed from one time to another, in six years' worth.
type moved struct {
	fresh, back, more, less, left             int64
	freshCount, backCount, leftCount, hadThem uint32
	gone                                      []uuid.UUID
}

// compare says what each customer's share of the change is. seen are those who paid something
// at some time before.
func compare(before, now map[uuid.UUID]int64, seen map[uuid.UUID]bool) moved {
	m := moved{hadThem: uint32(len(before))} //nolint:gosec // customers of one host
	for c, n := range now {
		was, had := before[c]
		switch {
		case had && n > was:
			m.more += n - was
		case had:
			m.less += n - was
		case seen[c]:
			m.back += n
			m.backCount++
		default:
			m.fresh += n
			m.freshCount++
		}
	}
	for c, was := range before {
		if _, still := now[c]; !still {
			m.left -= was
			m.leftCount++
			m.gone = append(m.gone, c)
		}
	}
	return m
}

// monthly is a month's part of six years' worth, to the nearest unit.
func monthly(six int64) int64 {
	if six < 0 {
		return -monthly(-six)
	}
	return (six + spread/2) / spread
}

// parts are the months' parts of several amounts, which are total together: whoever adds up
// what they read gets what they read. All are rounded down, and what is left over goes to those
// that lost most by it. Total is what monthly says before and after them, so it is never less
// than what is rounded down.
func parts(total int64, six []int64) []int64 {
	type rest struct{ at, of int64 }
	out, rests := make([]int64, len(six)), make([]rest, 0, len(six))
	left := total
	for i, n := range six {
		down := n / spread
		if n%spread < 0 {
			down--
		}
		out[i] = down
		left -= down
		if n%spread != 0 {
			rests = append(rests, rest{int64(i), n - down*spread})
		}
	}
	slices.SortStableFunc(rests, func(a, b rest) int { return cmp.Compare(b.of, a.of) })
	for i := 0; left > 0 && i < len(rests); i, left = i+1, left-1 {
		out[rests[i].at]++
	}
	return out
}
