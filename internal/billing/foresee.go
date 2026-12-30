// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/sales/period"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/tax"
)

// Contract is something that somebody would have here, such as what they have in another billing
// program (ADR-0070).
type Contract struct {
	// Period is how often it is billed; period.Once for a single time.
	Period      period.Period
	Price       money.Amount
	TaxIncluded bool
	ByHand      bool
	// From is the first day that is not billed yet, and Until the last day of the contract; nil for
	// one without an end.
	From  time.Time
	Until *time.Time
}

// Foreseen is a bill that Innkeeper would write.
type Foreseen struct {
	On    time.Time
	Total Total
	// Of has for each line of the bill which of the contracts it is for, and Days when that begins.
	Of   []int
	Days []time.Time
}

// Foresee works out the bills for one customer with these contracts, for all that begins from today on until
// a day, both counted: with the code that writes our bills, and without writing any.
func Foresee(contracts []Contract, decide func(byHand bool) tax.Decision, today, until time.Time, lead int) ([]Foreseen, error) {
	subs := make([]db.LivingSubscriptionsRow, len(contracts))
	at := map[uuid.UUID]int{}
	for i, c := range contracts {
		id, before := uuid.New(), c.From.AddDate(0, 0, -1)
		at[id] = i
		subs[i] = db.LivingSubscriptionsRow{
			Subscription: db.Subscription{ID: id, BilledTo: &before, Anchor: pgtype.Int2{Int16: int16(c.From.Day()), Valid: true}, StartedAt: today, Fresh: c.Period.Months() == 0, EndsOn: c.Until}, //nolint:gosec // a day of the month
			Kind:         "other", ByHand: c.ByHand,
			ProductPrice: db.ProductPrice{Period: string(c.Period), Amount: c.Price.Units(), Currency: c.Price.Currency(), TaxIncluded: c.TaxIncluded},
		}
	}
	return foresee(subs, at, decide, today, until, lead)
}

// YearOf is what will be billed for some contracts of a customer from a day on until another one, by what is in the database:
// for those that somebody has just brought along (ADR-0071). Without taxes that only the payment service knows.
func YearOf(ctx context.Context, q *db.Queries, customer uuid.UUID, of []uuid.UUID, today, until, now time.Time) (map[string]money.Amount, error) {
	deal, set, _, err := readDeal(ctx, q, customer, now)
	if err != nil {
		return nil, err
	}
	all, err := q.LivingSubscriptions(ctx, db.LivingSubscriptionsParams{CustomerID: &customer, SellerID: &deal.Seller.ID})
	if err != nil {
		return nil, err
	}
	at := map[uuid.UUID]int{}
	var subs []db.LivingSubscriptionsRow
	for _, r := range all {
		if !slices.Contains(of, r.Subscription.ID) {
			continue
		}
		// As if everybody paid on time, and a registrar were asked on the last day.
		r.Unpaid, r.Kind, r.DomainEnds = false, "other", nil
		at[r.Subscription.ID] = len(subs)
		subs = append(subs, r)
	}
	bills, err := foresee(subs, at, deal.Tax, today, until, set.lead)
	if err != nil {
		return nil, err
	}
	out := map[string]money.Amount{}
	for _, b := range bills {
		currency := b.Total.Gross.Currency()
		sum, ok := out[currency]
		if !ok {
			sum = amount(0, currency)
		}
		if out[currency], err = sum.Add(b.Total.Gross); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func foresee(subs []db.LivingSubscriptionsRow, at map[uuid.UUID]int, decide func(byHand bool) tax.Decision, today, until time.Time, lead int) ([]Foreseen, error) {
	items, _, err := comes(subs, today, until, lead, "")
	if err != nil {
		return nil, err
	}
	byDay := map[time.Time][]item{}
	for _, i := range items {
		if !i.begins.After(until) && !i.line.Price.IsZero() {
			byDay[i.billOn] = append(byDay[i.billOn], i)
		}
	}
	out := make([]Foreseen, 0, len(byDay))
	for on, all := range byDay {
		x := Foreseen{On: on}
		lines := make([]Line, len(all))
		for n, i := range all {
			lines[n] = i.line
			x.Of, x.Days = append(x.Of, at[i.sub.Subscription.ID]), append(x.Days, i.begins)
		}
		if x.Total, err = Sum(lines[0].Price.Currency(), lines, taxes{decide: decide}); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	slices.SortFunc(out, func(a, b Foreseen) int { return a.On.Compare(b.On) })
	return out, nil
}
