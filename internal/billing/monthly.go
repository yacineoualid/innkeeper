// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"cmp"
	"context"
	"slices"

	"github.com/google/uuid"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Monthly is what each customer of some firms pays again and again, brought to a month, each currency for itself
// (ADR-0083). To work that out anew for all of them takes a look at the deal with each: a list cannot wait for that. So it
// takes what the last night wrote down, leaves out what has ended since, and works out only what came after it. A price
// that has changed since is in it the next morning.
func (s *Service) Monthly(ctx context.Context, q *db.Queries, firms []uuid.UUID) (map[uuid.UUID][]*salesv1.Money, error) {
	six := map[uuid.UUID]map[string]int64{}
	add := func(customer uuid.UUID, currency string, n int64) {
		if six[customer] == nil {
			six[customer] = map[string]int64{}
		}
		six[customer][currency] += n
	}
	for _, firm := range firms {
		seller, set, err := sellerWith(ctx, q, firm, s.now())
		if err != nil {
			return nil, err
		}
		subs, err := q.LivingSubscriptions(ctx, db.LivingSubscriptionsParams{SellerID: &firm})
		if err != nil {
			return nil, err
		}
		marks, err := q.PaidEachMonth(ctx, firm)
		if err != nil {
			return nil, err
		}
		taken, err := q.IncomeLastTaken(ctx, firm)
		if err != nil && !store.IsNotFound(err) {
			return nil, err
		}
		living := map[uuid.UUID]bool{}
		for _, r := range subs {
			living[r.Subscription.ID] = true
		}
		for _, m := range marks {
			if living[m.SubscriptionID] {
				add(m.CustomerID, m.Currency, m.Amount)
			}
		}
		// What was there in that night and is in no mark is paid once, or costs nothing.
		came := slices.DeleteFunc(subs, func(r db.LivingSubscriptionsRow) bool { return !r.Subscription.StartedAt.After(taken) })
		today := dayOf(set, seller, s.now())
		now, err := dealsOn(q, today).earnings(ctx, came, today)
		if err != nil {
			return nil, err
		}
		for _, e := range now {
			add(e.sub.Subscription.CustomerID, e.currency, e.six)
		}
	}
	out := map[uuid.UUID][]*salesv1.Money{}
	for customer, pays := range six {
		for currency, n := range pays {
			out[customer] = append(out[customer], form.Message(monthly(n), currency))
		}
		slices.SortFunc(out[customer], func(a, b *salesv1.Money) int { return cmp.Compare(a.GetCurrency(), b.GetCurrency()) })
	}
	return out, nil
}
