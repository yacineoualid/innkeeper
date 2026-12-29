// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/pay"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// howHost is a contract that Innkeeper takes back itself, as what was ordered could not be had.
const howHost = "host"

// Unmade is what became of a contract that could not be kept.
type Unmade struct {
	// ID is under which SendUnmade sends the money.
	ID uuid.UUID
	// Money says that some of it was paid, and goes back.
	Money bool
}

// TakeBack ends something that a customer ordered and that cannot be had, such as a domain that
// somebody else registered first (ADR-0053, decision 18). All that was billed for it comes back, as
// if there had been no contract. reason is what the credit note says, in the language of the bill.
// Once the transaction is done, SendUnmade sends the money. It returns nothing if the contract has
// ended already.
func (s *Service) TakeBack(ctx context.Context, tx pgx.Tx, q *db.Queries, customer, subscription uuid.UUID, reason func(language string) string) (*Unmade, error) {
	org, err := lock(ctx, q, customer)
	if err != nil {
		return nil, err
	}
	h, err := s.having(ctx, q, org)
	if err != nil {
		return nil, err
	}
	r, err := h.one(subscription)
	if errors.Is(err, errNoSubscription) {
		return nil, nil //nolint:nilnil // it ended in another way
	}
	if err != nil {
		return nil, err
	}
	// Of the first day, too: they had nothing.
	before := r.Subscription.StartedAt.In(h.zone).AddDate(0, 0, -2)
	all, err := comingBack(ctx, q, org.ID, []uuid.UUID{subscription}, backHow{last: day(before), fees: true})
	if err != nil {
		return nil, err
	}
	sum, err := sumsOf(ctx, q, all)
	if err != nil {
		return nil, err
	}
	if _, err := s.giveBack(ctx, tx, q, org, all, reason, nil); err != nil {
		return nil, err
	}
	language := languageOf(h.deal, h.set)
	details, err := s.cfg.Sales.End(ctx, tx, q, r.Subscription, org, sales.End{Now: h.now, How: sales.EndGone, Reason: reason(language)})
	if err != nil {
		return nil, err
	}
	if _, err := audit.Append(ctx, q, h.now, audit.Event{Action: audit.ActionSubscriptionEnded, TargetType: "customer", TargetID: org.ID.String(), Details: details}); err != nil {
		return nil, err
	}
	in := db.InsertWithdrawalParams{SellerID: h.deal.Seller.ID, BrandID: h.org.BrandID, Now: h.now, How: howHost, Contract: describe(r), Language: language}
	if b := h.deal.Buyer; b != nil {
		in.Name, in.Email = b.Name, b.Email
	}
	w, err := q.InsertWithdrawal(ctx, in)
	if err != nil {
		return nil, err
	}
	if err := q.SetWithdrawal(ctx, db.SetWithdrawalParams{ID: w.ID, State: withdrawalDone, CustomerID: &org.ID, SubscriptionID: &subscription, What: describe(r)}); err != nil {
		return nil, err
	}
	return &Unmade{ID: w.ID, Money: sum.money > 0}, q.WithdrawalDone(ctx, db.WithdrawalDoneParams{ID: w.ID, Currency: r.ProductPrice.Currency, Back: sum.money})
}

// SendUnmade sends the money of a contract back that TakeBack took back. If there is no answer now,
// it is tried again with all others.
func (s *Service) SendUnmade(ctx context.Context, id uuid.UUID) error {
	if err := s.sendMoney(ctx, id); err != nil && !errors.Is(err, pay.ErrLater) {
		return err
	}
	return nil
}

// EndDomain ends the contract of a domain that is not with the host any more: it has moved to another
// registrar, or it ran out (ADR-0053, decisions 25 and 29). in is a day of the last year for which it
// was registered. Nothing of that one comes back, and what was billed for a later one does, all of it.
// reason is what a credit note says, in the language of the bill.
func (s *Service) EndDomain(ctx context.Context, tx pgx.Tx, q *db.Queries, customer, subscription uuid.UUID, in time.Time, reason func(language string) string) error {
	org, err := lock(ctx, q, customer)
	if err != nil {
		return err
	}
	h, err := s.having(ctx, q, org)
	if err != nil {
		return err
	}
	r, err := h.one(subscription)
	if errors.Is(err, errNoSubscription) {
		return nil // it ended in another way
	}
	if err != nil {
		return err
	}
	all, err := beyond(ctx, q, org.ID, []uuid.UUID{subscription}, day(in), true)
	if err != nil {
		return err
	}
	if _, err := s.giveBack(ctx, tx, q, org, all, reason, nil); err != nil {
		return err
	}
	details, err := s.cfg.Sales.End(ctx, tx, q, r.Subscription, org, sales.End{Now: h.now, How: sales.EndGone, Reason: reason(languageOf(h.deal, h.set))})
	if err != nil {
		return err
	}
	if _, err := audit.Append(ctx, q, h.now, audit.Event{Action: audit.ActionSubscriptionEnded, TargetType: "customer", TargetID: org.ID.String(), Details: details}); err != nil {
		return err
	}
	return s.tellMoneyBack(ctx, tx, q, h)
}

// ToCustomer writes to a customer's owners, or to the address for their bills as long as there is no
// owner.
func (s *Service) ToCustomer(ctx context.Context, tx pgx.Tx, q *db.Queries, customer uuid.UUID, subject, text string) (bool, error) {
	return s.write(ctx, tx, q, customer, subject, text)
}

// LanguageOf is the language in which a customer's bills are.
func (s *Service) LanguageOf(ctx context.Context, q *db.Queries, customer uuid.UUID) (string, error) {
	return sales.LanguageOf(ctx, q, customer)
}
