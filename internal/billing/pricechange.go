// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"context"
	"slices"
	"strconv"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/billing/paper"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sales/period"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/tax"
)

const (
	// riseNotice is how many days before a higher price people hear of it at least.
	riseNotice = 30
	// remindAgain is how long nobody reminds a consumer of shorter things.
	remindAgain = 182 * 24 * time.Hour
	mostRemind  = 90

	offerAsked    = "asked"
	offerAgreed   = "agreed"
	offerDeclined = "declined"
	offerTold     = "told"
)

var (
	errNoPrice    = connect.NewError(connect.CodeFailedPrecondition, "choose two prices of one product, in one currency and for one kind of period: the one that they have, and one that is offered now")
	errNoOffer    = connect.NewError(connect.CodeFailedPrecondition, "nobody asks about another price for this, or no longer")
	errOwnersOnly = connect.NewError(connect.CodePermissionDenied, "only the customer can agree to it. If they did so elsewhere, agree on a price on their page")
	errNoChange   = connect.NewError(connect.CodeNotFound, "this change of a price was stopped already, or was never there")
)

// mustAsk says whether a customer has to agree to a higher price: silence is no agreement for
// consumers in Germany (BGH, XI ZR 26/20) and Austria.
func (h having) mustAsk() bool {
	return slices.Contains([]string{"DE", "AT"}, h.deal.Seller.Country) && (h.deal.Buyer == nil || !h.deal.Buyer.Firm)
}

// begins is the first day of the first period of something that begins on a day or later and
// was not billed yet.
func begins(r db.LivingSubscriptionsRow, on time.Time) time.Time {
	p, next := period.Period(r.ProductPrice.Period), r.Subscription.BilledTo.AddDate(0, 0, 1)
	for next.Before(on) {
		next = p.Next(next, int(r.Subscription.Anchor.Int16))
	}
	return next
}

// costs is what somebody pays for a period at a price, in words.
func (h having) costs(language string, p db.ProductPrice, byHand bool) (gross int64, text string, err error) {
	d := h.deal.Tax(byHand)
	t, err := d.Price(amount(p.Amount, p.Currency), p.TaxIncluded)
	if err != nil {
		return 0, "", err
	}
	text = paper.Every(language, units(t.Gross.Units(), p.Currency), p.Period)
	if d.Kind == tax.Asked {
		text += paper.PlusTax(language)
	}
	return t.Gross.Units(), text, nil
}

// StartPriceChange implements the PriceChangeService.
func (s *Service) StartPriceChange(ctx context.Context, req *billingv1.StartPriceChangeRequest) (*billingv1.StartPriceChangeResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	from, to, err := ids(req.GetFromPriceId(), req.GetToPriceId(), errNoPrice)
	if err != nil {
		return nil, errNoPrice
	}
	if req.GetStartsOn() == nil {
		return nil, form.Invalid("choose the day from which it costs that")
	}
	on := day(req.GetStartsOn().AsTime())
	out := &billingv1.StartPriceChangeResponse{}
	err = s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		out.Asked, out.Told, out.LeftOut = 0, 0, 0
		old, err := q.GetPriceOfProduct(ctx, from)
		if store.IsNotFound(err) {
			return errNoPrice
		}
		if err != nil {
			return err
		}
		seller, set, err := sellerWith(ctx, q, old.Product.SellerID, s.now())
		if err != nil {
			return err
		}
		then, err := q.GetPriceOfProduct(ctx, to)
		if store.IsNotFound(err) {
			return errNoPrice
		}
		if err != nil {
			return err
		}
		a, b := old.ProductPrice, then.ProductPrice
		if a.ID == b.ID || a.ProductID != b.ProductID || a.Currency != b.Currency || a.Period != b.Period || b.EndedAt != nil || period.Period(a.Period).Months() == 0 {
			return errNoPrice
		}
		today := dayOf(set, seller, s.now())
		if on.Before(today) || on.After(today.AddDate(2, 0, 0)) {
			return form.Invalid("choose a day from today on, within the next two years")
		}
		var change db.PriceChange
		if !req.GetPreview() {
			if change, err = q.InsertPriceChange(ctx, db.InsertPriceChangeParams{FromPriceID: from, ToPriceID: to, StartsOn: on, Now: s.now(), By: &by.User}); err != nil {
				return err
			}
		}
		rows, err := q.SubscriptionsAtPrice(ctx, from)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return connect.NewError(connect.CodeFailedPrecondition, "nobody has it at that price")
		}
		for len(rows) > 0 {
			n := slices.IndexFunc(rows, func(r db.SubscriptionsAtPriceRow) bool { return r.CustomerID != rows[0].CustomerID })
			if n < 0 {
				n = len(rows)
			}
			org, err := lock(ctx, q, rows[0].CustomerID)
			if err != nil {
				return err
			}
			h, err := s.having(ctx, q, org)
			if err != nil {
				return err
			}
			for _, row := range rows[:n] {
				r, err := h.one(row.ID)
				if err != nil {
					continue // it ended meanwhile
				}
				if r.Subscription.AgreedAmount.Valid || r.Subscription.BilledTo == nil {
					out.LeftOut++
					continue
				}
				higher, letter, err := s.priceLetter(h, r, a, b, begins(r, on))
				if err != nil {
					return err
				}
				if higher && on.Before(today.AddDate(0, 0, riseNotice)) {
					return form.Invalid("a higher price needs %d days: choose %s or later", riseNotice, today.AddDate(0, 0, riseNotice).Format(time.DateOnly))
				}
				state := offerTold
				if higher && (req.GetAsk() || h.mustAsk()) {
					state, letter.Ask = offerAsked, true
				}
				if state == offerAsked {
					out.Asked++
				} else {
					out.Told++
				}
				if req.GetPreview() {
					continue
				}
				if err := q.DropPriceOffer(ctx, r.Subscription.ID); err != nil {
					return err
				}
				if err := q.InsertPriceOffer(ctx, db.InsertPriceOfferParams{ChangeID: change.ID, SubscriptionID: r.Subscription.ID, State: state}); err != nil {
					return err
				}
				subject, text := letter.Letter()
				if _, err := s.write(ctx, tx, q, h.org.ID, subject, text); err != nil {
					return err
				}
			}
			rows = rows[n:]
		}
		if req.GetPreview() {
			return nil
		}
		return by.Record(ctx, q, audit.ActionPriceChangeStarted, "product", a.ProductID, s.now(), map[string]string{
			"product": old.Product.Name, "old_price": amount(a.Amount, a.Currency).String(), "price": amount(b.Amount, b.Currency).String(), "period": b.Period, "starts_on": on.Format(time.DateOnly),
			"asked": strconv.Itoa(int(out.GetAsked())), "told": strconv.Itoa(int(out.GetTold())), "left_out": strconv.Itoa(int(out.GetLeftOut())),
		})
	})
	if err != nil {
		return nil, s.fail(ctx, "change a price for those who have it", err)
	}
	return out, nil
}

// priceLetter is what a customer is written about another price, which is higher or not.
func (s *Service) priceLetter(h having, r db.LivingSubscriptionsRow, from, to db.ProductPrice, on time.Time) (higher bool, out paper.PriceLetter, err error) {
	language := languageOf(h.deal, h.set)
	out = paper.PriceLetter{Language: language, What: describe(r), From: on, Link: s.cfg.PublicURL + "/panel/products", Host: hostName(h.deal.Seller)}
	was, old, err := h.costs(language, from, r.ByHand)
	if err != nil {
		return false, out, err
	}
	is, text, err := h.costs(language, to, r.ByHand)
	out.Old, out.New, out.Lower = old, text, is <= was
	return is > was, out, err
}

// ListPriceChanges implements the PriceChangeService.
func (s *Service) ListPriceChanges(ctx context.Context, _ *billingv1.ListPriceChangesRequest) (*billingv1.ListPriceChangesResponse, error) {
	q := s.store.Queries()
	seller, err := sellers.AskedID(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "read who sells", err)
	}
	rows, err := q.ListPriceChanges(ctx, seller)
	if err != nil {
		return nil, s.fail(ctx, "list changes of prices", err)
	}
	out, at, all := &billingv1.ListPriceChangesResponse{}, map[uuid.UUID]*billingv1.PriceChange{}, make([]uuid.UUID, len(rows))
	n := func(i int32) uint32 { return uint32(max(i, 0)) } //nolint:gosec // a count
	for i, r := range rows {
		m := &billingv1.PriceChange{
			Id: r.PriceChange.ID.String(), ProductName: r.ProductName, From: sales.PriceMessage(r.ProductPrice), To: sales.PriceMessage(r.ProductPrice_2), StartsOn: timestamppb.New(r.PriceChange.StartsOn), CreatedAt: timestamppb.New(r.PriceChange.CreatedAt),
			Stopped: r.PriceChange.StoppedAt != nil, Asked: n(r.Asked), Agreed: n(r.Agreed), Declined: n(r.Declined), Told: n(r.Told), Applied: n(r.Applied),
		}
		out.Changes, at[r.PriceChange.ID], all[i] = append(out.Changes, m), m, r.PriceChange.ID
	}
	without, err := q.WhoDidNotAgree(ctx, all)
	if err != nil {
		return nil, s.fail(ctx, "list who did not agree", err)
	}
	for _, w := range without {
		m := at[w.ChangeID]
		m.Without = append(m.Without, &billingv1.NoAgreement{SubscriptionId: w.SubscriptionID.String(), CustomerId: w.CustomerID.String(), CustomerName: w.CustomerName, Declined: w.State == offerDeclined})
	}
	return out, nil
}

// StopPriceChange implements the PriceChangeService.
func (s *Service) StopPriceChange(ctx context.Context, req *billingv1.StopPriceChangeRequest) (*billingv1.StopPriceChangeResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoChange
	}
	now := s.now()
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		n, err := q.StopPriceChange(ctx, db.StopPriceChangeParams{ID: id, Now: now})
		if err != nil {
			return err
		}
		if n == 0 {
			return errNoChange
		}
		left, err := q.DropPriceOffers(ctx, id)
		if err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionPriceChangeStopped, "price_change", id, now, map[string]string{"stay": strconv.FormatInt(left, 10)})
	})
	if err != nil {
		return nil, s.fail(ctx, "stop a change of a price", err)
	}
	return &billingv1.StopPriceChangeResponse{}, nil
}

// AnswerPriceChange implements the PriceChangeService.
func (s *Service) AnswerPriceChange(ctx context.Context, req *billingv1.AnswerPriceChangeRequest) (*billingv1.AnswerPriceChangeResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	if staff(ctx) {
		return nil, errOwnersOnly
	}
	err = s.change(ctx, req.GetCustomerId(), req.GetSubscriptionId(), func(ctx context.Context, _ pgx.Tx, q *db.Queries, h having, r db.LivingSubscriptionsRow) error {
		o, err := q.OpenPriceOffer(ctx, r.Subscription.ID)
		if store.IsNotFound(err) || err == nil && o.PriceOffer.State == offerTold {
			return errNoOffer
		}
		if err != nil {
			return err
		}
		state := offerDeclined
		if req.GetAgree() {
			state = offerAgreed
		}
		if err := q.AnswerPriceOffer(ctx, db.AnswerPriceOfferParams{ChangeID: o.PriceOffer.ChangeID, SubscriptionID: r.Subscription.ID, State: state, Now: h.now, By: &by.User}); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionPriceChangeAnswered, "customer", h.org.ID, h.now, map[string]string{"customer": h.org.Name, "product": describe(r), "change": o.PriceOffer.ChangeID.String(), "answer": state})
	})
	if err != nil {
		return nil, s.fail(ctx, "answer to another price", err)
	}
	return &billingv1.AnswerPriceChangeResponse{}, nil
}

// SaveReminders implements the PriceChangeService.
func (s *Service) SaveReminders(ctx context.Context, req *billingv1.SaveRemindersRequest) (*billingv1.SaveRemindersResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	if req.GetDays() > mostRemind {
		return nil, form.Invalid("reminders can come %d days before at most", mostRemind)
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
		if err := q.SaveReminders(ctx, db.SaveRemindersParams{SellerID: seller.ID, DueDays: usualDueDays, RemindDays: int32(req.GetDays()), RemindShort: req.GetShort(), Now: now}); err != nil { //nolint:gosec // up to 90
			return err
		}
		return by.Record(ctx, q, audit.ActionReminders, "seller", seller.ID, now, map[string]string{"days": strconv.Itoa(int(req.GetDays())), "short": strconv.FormatBool(req.GetShort())})
	})
	if err != nil {
		return nil, s.fail(ctx, "save the reminders", err)
	}
	return &billingv1.SaveRemindersResponse{}, nil
}

// remindsOf is how many days before a period begins its customer is reminded of that: as many as the
// host has chosen, and before the bill comes. The law of some places wants no more than 45.
func (h having) remindsOf(r db.LivingSubscriptionsRow, first time.Time) int {
	if earlier := earlierBy(r, first, h.set.lead); earlier > 0 {
		return max(h.set.remindDays, h.set.lead+earlier+domainRemind)
	}
	return h.set.remindDays
}

// remind writes to a customer about what renews soon after a long time, and to consumers
// twice a year about the rest.
func (s *Service) remind(ctx context.Context, customer uuid.UUID) error {
	return s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, customer)
		if err != nil {
			return err
		}
		h, err := s.having(ctx, q, org)
		if err != nil {
			return err
		}
		language := languageOf(h.deal, h.set)
		about := paper.Reminder{Language: language, Link: s.cfg.PublicURL + "/panel/products", Host: hostName(h.deal.Seller)}
		firm := h.deal.Buyer != nil && h.deal.Buyer.Firm
		var short []db.LivingSubscriptionsRow
		late := false
		for _, r := range h.all {
			sub, p := r.Subscription, period.Period(r.ProductPrice.Period)
			if sub.BilledTo == nil || sub.Fresh || sub.EndsOn != nil || p.Months() == 0 {
				continue
			}
			next := sub.BilledTo.AddDate(0, 0, 1)
			if p.Months() < 6 {
				last := sub.StartedAt
				if sub.ContractSince != nil {
					last = *sub.ContractSince
				}
				if sub.RemindedAt != nil {
					last = *sub.RemindedAt
				}
				short, late = append(short, r), late || h.now.Sub(last) > remindAgain
				continue
			}
			if h.set.remindDays == 0 || next.After(h.today.AddDate(0, 0, h.remindsOf(r, next))) || sub.RemindedFor != nil && !sub.RemindedFor.Before(next) {
				continue
			}
			one := about
			one.What, one.From, one.To = describe(r), next, p.Next(next, int(sub.Anchor.Int16)).AddDate(0, 0, -1)
			pays, err := paysOn(r, next)
			if err != nil {
				return err
			}
			if _, one.Costs, err = h.costs(language, pays, r.ByHand); err != nil {
				return err
			}
			subject, text := one.Renews()
			if _, err := s.write(ctx, tx, q, org.ID, subject, text); err != nil {
				return err
			}
			if err := q.Reminded(ctx, db.RemindedParams{ID: sub.ID, RemindedFor: &next, Now: h.now}); err != nil {
				return err
			}
		}
		if !late || firm || !h.set.remindShort {
			return nil
		}
		for _, r := range short {
			pays, err := paysOn(r, h.today)
			if err != nil {
				return err
			}
			_, costs, err := h.costs(language, pays, r.ByHand)
			if err != nil {
				return err
			}
			about.All = append(about.All, describe(r)+": "+costs)
			if err := q.Reminded(ctx, db.RemindedParams{ID: r.Subscription.ID, RemindedFor: r.Subscription.RemindedFor, Now: h.now}); err != nil {
				return err
			}
		}
		subject, text := about.Have()
		_, err = s.write(ctx, tx, q, org.ID, subject, text)
		return err
	})
}
