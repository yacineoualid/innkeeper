// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/period"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// monthsShown is for how many months there are numbers, backwards and forwards.
const monthsShown = 12

// lateness has from how many days on a bill is as late as others.
var lateness = []int{0, 1, 31, 61, 91}

var leavingWays = map[string]billingv1.LeavingWay{
	sales.EndCancelled: billingv1.LeavingWay_LEAVING_WAY_CANCELLED,
	sales.EndWithdrawn: billingv1.LeavingWay_LEAVING_WAY_WITHDRAWN,
	sales.EndUnpaid:    billingv1.LeavingWay_LEAVING_WAY_UNPAID,
	sales.EndHost:      billingv1.LeavingWay_LEAVING_WAY_HOST,
	sales.EndStolen:    billingv1.LeavingWay_LEAVING_WAY_STOLEN,
	sales.EndGone:      billingv1.LeavingWay_LEAVING_WAY_GONE,
}

// tally is what is counted in one currency.
type tally struct {
	now            map[uuid.UUID]int64
	ending, unpaid int64
	products       map[uuid.UUID]*sold
	// past is what each customer paid at the end of a month.
	past   map[time.Time]map[uuid.UUID]int64
	bills  map[time.Time]db.BilledByMonthRow
	money  map[time.Time]db.MoneyByMonthRow
	owed   map[int]*owing
	toCome map[time.Time]int64
	lost   map[billingv1.LeavingWay]*lost
}

type sold struct {
	times, ending uint32
	six           int64
}

type owing struct {
	bills     uint32
	units     int64
	customers map[uuid.UUID]bool
}

type lost struct {
	customers uint32
	six       int64
}

type tallies map[string]*tally

func (t tallies) in(currency string) *tally {
	if t[currency] == nil {
		t[currency] = &tally{
			now: map[uuid.UUID]int64{}, products: map[uuid.UUID]*sold{}, past: map[time.Time]map[uuid.UUID]int64{}, bills: map[time.Time]db.BilledByMonthRow{},
			money: map[time.Time]db.MoneyByMonthRow{}, owed: map[int]*owing{}, toCome: map[time.Time]int64{}, lost: map[billingv1.LeavingWay]*lost{},
		}
	}
	return t[currency]
}

// ReadNumbers implements the NumbersService.
func (s *Service) ReadNumbers(ctx context.Context, _ *billingv1.ReadNumbersRequest) (*billingv1.ReadNumbersResponse, error) {
	q, now := s.store.Queries(), s.now()
	seller, set, err := asked(ctx, q, now)
	if err != nil {
		return nil, s.fail(ctx, "read the numbers", err)
	}
	today := dayOf(set, seller, now)
	out, err := s.numbers(ctx, q, seller, set, today, now)
	if err != nil {
		return nil, s.fail(ctx, "work out the numbers", err)
	}
	return out, nil
}

func (s *Service) numbers(ctx context.Context, q *db.Queries, seller db.Seller, set settings, today, now time.Time) (*billingv1.ReadNumbersResponse, error) {
	month := firstOfMonth(today)
	since := month.AddDate(0, 1-monthsShown, 0)
	all, out := tallies{}, &billingv1.ReadNumbersResponse{}
	subs, err := q.LivingSubscriptions(ctx, db.LivingSubscriptionsParams{SellerID: &seller.ID})
	if err != nil {
		return nil, err
	}
	with := dealsOn(q, today)
	have, err := with.earnings(ctx, subs, today)
	if err != nil {
		return nil, err
	}
	for _, e := range have {
		t, sub := all.in(e.currency), e.sub.Subscription
		t.now[sub.CustomerID] += e.six
		if t.products[sub.ProductID] == nil {
			t.products[sub.ProductID] = &sold{}
		}
		p := t.products[sub.ProductID]
		p.times++
		p.six += e.six
		if e.ends() {
			t.ending += e.six
			p.ending++
		}
		if e.sub.Unpaid {
			t.unpaid += e.six
		}
	}
	for _, r := range subs {
		if r.Subscription.BilledTo == nil && period.Period(r.ProductPrice.Period).Months() > 0 {
			out.Undated++
		}
	}
	if err := toCome(ctx, q, all, subs, with, today, month.AddDate(0, monthsShown, -1), set); err != nil {
		return nil, err
	}
	if err := papersAndMoney(ctx, q, seller.ID, all, since, today); err != nil {
		return nil, err
	}
	taken, err := q.IncomeMonths(ctx, db.IncomeMonthsParams{SellerID: seller.ID, Before: month, Most: monthsShown})
	if err != nil {
		return nil, err
	}
	slices.Reverse(taken) // the oldest first
	if first, err := q.IncomeKnownSince(ctx, seller.ID); err == nil {
		out.KnownSince = timestamppb.New(first)
	} else if !store.IsNotFound(err) {
		return nil, err
	}
	ends, seen, err := earlier(ctx, q, seller.ID, all, taken, month)
	if err != nil {
		return nil, err
	}
	names, err := productNames(ctx, q, all)
	if err != nil {
		return nil, err
	}
	taken = append(taken, db.IncomeMonth{Month: month, TakenAt: now})
	codes := slices.SortedFunc(maps.Keys(all), func(a, b string) int {
		return cmp.Or(-compareBool(a == seller.Currency, b == seller.Currency), cmp.Compare(a, b))
	})
	for _, c := range codes {
		out.Currencies = append(out.Currencies, all[c].message(c, taken, since, ends, seen, names))
	}
	words, err := q.WordsOfLeaving(ctx, db.WordsOfLeavingParams{SellerID: seller.ID, Since: now.AddDate(-1, 0, 0)})
	if err != nil {
		return nil, err
	}
	for _, w := range words {
		m := &billingv1.LeavingWords{At: timestamppb.New(w.At), CustomerName: w.CustomerName, Product: w.ProductName, Words: w.Words}
		if w.CustomerID != uuid.Nil {
			m.CustomerId = w.CustomerID.String()
		}
		out.Words = append(out.Words, m)
	}
	return out, nil
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

// earlier reads what was written down of some months: what customers paid in each, how their
// contracts ended since, and who paid something before all of them.
func earlier(ctx context.Context, q *db.Queries, seller uuid.UUID, all tallies, taken []db.IncomeMonth, before time.Time) ([]db.IncomeEnd, map[uuid.UUID]bool, error) {
	seen := map[uuid.UUID]bool{}
	if len(taken) == 0 {
		return nil, seen, nil
	}
	rows, err := q.IncomeOfMonths(ctx, db.IncomeOfMonthsParams{SellerID: seller, Since: taken[0].Month, Before: before})
	if err != nil {
		return nil, nil, err
	}
	for _, r := range rows {
		t := all.in(r.Currency)
		if t.past[r.Month] == nil {
			t.past[r.Month] = map[uuid.UUID]int64{}
		}
		t.past[r.Month][r.CustomerID] = r.Amount
	}
	known, err := q.CustomersBefore(ctx, db.CustomersBeforeParams{SellerID: seller, Before: taken[0].Month})
	if err != nil {
		return nil, nil, err
	}
	for _, c := range known {
		seen[c] = true
	}
	ends, err := q.IncomeEnds(ctx, db.IncomeEndsParams{SellerID: seller, Since: taken[0].TakenAt})
	return ends, seen, err
}

// papersAndMoney reads what was billed and what came in since a month, and what is owed.
func papersAndMoney(ctx context.Context, q *db.Queries, seller uuid.UUID, all tallies, since, today time.Time) error {
	bills, err := q.BilledByMonth(ctx, db.BilledByMonthParams{SellerID: seller, Since: since})
	if err != nil {
		return err
	}
	for _, b := range bills {
		all.in(b.Currency).bills[b.Month] = b
	}
	money, err := q.MoneyByMonth(ctx, db.MoneyByMonthParams{SellerID: seller, Since: since})
	if err != nil {
		return err
	}
	for _, m := range money {
		all.in(m.Currency).money[m.Month] = m
	}
	owed, err := q.OwedBills(ctx, seller)
	if err != nil {
		return err
	}
	for _, o := range owed {
		late, from := int(period.Days(o.DueOn, today)), 0
		for _, n := range lateness {
			if late >= n {
				from = n
			}
		}
		t := all.in(o.Currency)
		if t.owed[from] == nil {
			t.owed[from] = &owing{customers: map[uuid.UUID]bool{}}
		}
		t.owed[from].bills++
		t.owed[from].units += o.Owed
		if o.CustomerID != nil {
			t.owed[from].customers[*o.CustomerID] = true
		}
	}
	return nil
}

// toCome works out what will be billed up to a day if everybody stays, with what writes the
// bills. What somebody will have in the place of something counts from then on.
func toCome(ctx context.Context, q *db.Queries, all tallies, subs []db.LivingSubscriptionsRow, with *deals, today, last time.Time, set settings) error {
	var ids []uuid.UUID
	for _, r := range subs {
		if p := r.Subscription.BecomesPriceID; p != nil {
			ids = append(ids, *p)
		}
	}
	if len(ids) > 0 {
		prices, err := q.PricesByID(ctx, ids)
		if err != nil {
			return err
		}
		subs = then(subs, prices)
	}
	bills, err := nextBills(subs, today, last, set)
	if err != nil {
		return err
	}
	for _, b := range bills {
		deal, err := with.with(ctx, b.customer)
		if err != nil {
			return err
		}
		t, err := b.sum(deal)
		if err != nil {
			return err
		}
		all.in(t.Net.Currency()).toCome[firstOfMonth(b.on)] += t.Net.Units()
	}
	return nil
}

// then puts what customers will have in the place of something behind what they have now.
func then(subs []db.LivingSubscriptionsRow, prices []db.ProductPrice) []db.LivingSubscriptionsRow {
	out := make([]db.LivingSubscriptionsRow, 0, len(subs)+len(prices))
	for _, r := range subs {
		out = append(out, r)
		sub := r.Subscription
		if sub.BecomesPriceID == nil || sub.EndsOn == nil {
			continue
		}
		i := slices.IndexFunc(prices, func(p db.ProductPrice) bool { return p.ID == *sub.BecomesPriceID })
		if i < 0 {
			continue
		}
		// It begins anew, at the price of the list, and without what the old one had.
		n := r
		n.ProductPrice = prices[i]
		n.Subscription.ID, n.Subscription.StartedAt = uuid.New(), sub.EndsOn.AddDate(0, 0, 1)
		n.Subscription.BilledTo, n.Subscription.EndsOn, n.Subscription.BecomesPriceID = sub.EndsOn, nil, nil
		n.Subscription.Fresh, n.Subscription.AgreedAmount.Valid, n.Subscription.VoucherLeft.Valid = false, false, false
		n.Subscription.Anchor.Int16, n.Subscription.Anchor.Valid = int16(sub.EndsOn.AddDate(0, 0, 1).Day()), true //nolint:gosec // a day of a month
		n.RiseOn, n.Voucher, n.VoucherKind = nil, "", ""
		out = append(out, n)
	}
	return out
}

func productNames(ctx context.Context, q *db.Queries, all tallies) (map[uuid.UUID]string, error) {
	var ids []uuid.UUID
	for _, t := range all {
		ids = slices.AppendSeq(ids, maps.Keys(t.products))
	}
	rows, err := q.WhatProductsAre(ctx, ids)
	out := map[uuid.UUID]string{}
	for _, r := range rows {
		out[r.ID] = r.Name
	}
	return out, err
}

// message is what the contract says of a currency. taken are the months of which something is
// known, the oldest first and this one last.
func (t *tally) message(currency string, taken []db.IncomeMonth, since time.Time, ends []db.IncomeEnd, seen map[uuid.UUID]bool, names map[uuid.UUID]string) *billingv1.CurrencyNumbers {
	sum := func(of map[uuid.UUID]int64) (n int64) {
		for _, v := range of {
			n += v
		}
		return n
	}
	month := taken[len(taken)-1].Month
	t.past[month] = t.now
	total := monthly(sum(t.now))
	out := &billingv1.CurrencyNumbers{
		Currency: currency, Monthly: units(total, currency), Customers: uint32(len(t.now)), //nolint:gosec // customers of one host
		Ending: units(monthly(t.ending), currency), Unpaid: units(monthly(t.unpaid), currency),
	}
	months := map[time.Time]*billingv1.IncomeMonth{}
	for i := range monthsShown {
		on := since.AddDate(0, i, 0)
		b, m := t.bills[on], t.money[on]
		months[on] = &billingv1.IncomeMonth{
			Month: timestamppb.New(on), Billed: units(b.Billed, currency), Credited: units(b.Credited, currency),
			Received: units(m.Received, currency), Returned: units(m.Returned, currency), Fees: units(m.Fees, currency),
		}
		out.Months = append(out.Months, months[on])
		out.ToCome = append(out.ToCome, &billingv1.IncomeToCome{Month: timestamppb.New(month.AddDate(0, i, 0)), Net: units(t.toCome[month.AddDate(0, i, 0)], currency)})
	}
	seen = maps.Clone(seen)
	for i, at := range taken {
		here := t.past[at.Month]
		m := months[at.Month]
		if m != nil {
			m.Monthly, m.Customers = units(monthly(sum(here)), currency), uint32(len(here)) //nolint:gosec // customers of one host
		}
		if m != nil && i > 0 {
			before := t.past[taken[i-1].Month]
			c := compare(before, here, seen)
			p := parts(monthly(sum(here))-monthly(sum(before)), []int64{c.fresh, c.back, c.more, c.less, c.left})
			m.Change = &billingv1.IncomeChange{
				FromNew: units(p[0], currency), FromBack: units(p[1], currency), FromMore: units(p[2], currency), FromLess: units(p[3], currency), FromLeft: units(p[4], currency),
				CustomersNew: c.freshCount, CustomersBack: c.backCount, CustomersLeft: c.leftCount, CustomersBefore: c.hadThem,
			}
			for _, who := range c.gone {
				way := howTheyLeft(ends, who, at.TakenAt)
				if t.lost[way] == nil {
					t.lost[way] = &lost{}
				}
				t.lost[way].customers++
				t.lost[way].six += before[who]
			}
		}
		for c := range here {
			seen[c] = true
		}
	}
	for _, way := range slices.Sorted(maps.Keys(t.lost)) {
		out.Lost = append(out.Lost, &billingv1.IncomeLost{Way: way, Customers: t.lost[way].customers, Monthly: units(monthly(t.lost[way].six), currency)})
	}
	slices.SortStableFunc(out.Lost, func(a, b *billingv1.IncomeLost) int { return cmp.Compare(b.GetCustomers(), a.GetCustomers()) })
	products := slices.SortedFunc(maps.Keys(t.products), func(a, b uuid.UUID) int {
		return cmp.Or(cmp.Compare(t.products[b].six, t.products[a].six), strings.Compare(names[a], names[b]), strings.Compare(a.String(), b.String()))
	})
	six := make([]int64, len(products))
	for i, p := range products {
		six[i] = t.products[p].six
	}
	for i, n := range parts(total, six) {
		p := products[i]
		out.Products = append(out.Products, &billingv1.ProductIncome{ProductId: p.String(), Name: names[p], Times: t.products[p].times, Monthly: units(n, currency), Ending: t.products[p].ending})
	}
	for _, from := range lateness {
		if o := t.owed[from]; o != nil {
			out.Owed = append(out.Owed, &billingv1.OwedByAge{LateFrom: uint32(from), Bills: o.bills, Customers: uint32(len(o.customers)), Owed: units(o.units, currency)}) //nolint:gosec // small
		}
	}
	return out
}

// howTheyLeft is how the last thing of a customer's ended that ended by a time.
func howTheyLeft(ends []db.IncomeEnd, customer uuid.UUID, by time.Time) billingv1.LeavingWay {
	way := billingv1.LeavingWay_LEAVING_WAY_UNSPECIFIED
	for _, e := range ends { // the oldest first
		if e.CustomerID == customer && !e.EndedAt.After(by) {
			way = leavingWays[e.How]
		}
	}
	return way
}
