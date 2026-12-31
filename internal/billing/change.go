// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/billing/paper"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sales/period"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/tax"
)

var (
	errNoChoice    = connect.NewError(connect.CodeFailedPrecondition, "this cannot be chosen here, or no longer: load the page again")
	errOrderWaits  = connect.NewError(connect.CodeFailedPrecondition, "this order waits for its transfer: it can be changed once the money is here")
	errPayFirst    = connect.NewError(connect.CodeFailedPrecondition, "a bill of yours is late, and what it is for is suspended. Pay it first")
	errOnePrice    = connect.NewError(connect.CodeFailedPrecondition, "a domain costs the same each year, so there is nothing to change")
	errSame        = connect.NewError(connect.CodeFailedPrecondition, "they have it at this price already")
	errEndsAlready = connect.NewError(connect.CodeFailedPrecondition, "this ends, or changes, on a day that was said already: let it go on first")
)

// target is a price to which somebody changes.
type target struct {
	price   db.ProductPrice
	product db.Product
	plan    string
}

// sooner reports whether something begins at once in the place of what somebody has: what
// costs at least as much, by the month. Another period of the same product waits for the next
// one, as this one was paid for.
func sooner(r db.LivingSubscriptionsRow, to target) bool {
	if to.product.ID == r.Subscription.ProductID {
		return false
	}
	now, then := int64(period.Period(r.ProductPrice.Period).Months()), int64(period.Period(to.price.Period).Months())
	return to.price.Amount*now >= priceOf(r).Units()*then
}

// follower is what comes in the place of something from a day on: its first period ends when
// that of what was before would have, if it has the same kind of period.
func follower(r db.LivingSubscriptionsRow, to target, from time.Time) sales.Follow {
	f := sales.Follow{Price: to.price}
	if r.Subscription.BilledTo == nil {
		return f // nobody said until when it is paid: somebody bills it by hand
	}
	before := from.AddDate(0, 0, -1)
	f.BilledTo, f.Anchor = &before, from.Day()
	if renews := r.Subscription.BilledTo.AddDate(0, 0, 1); to.price.Period == r.ProductPrice.Period && renews.After(from) {
		f.CotermTo, f.Anchor = &renews, int(r.Subscription.Anchor.Int16)
	}
	return f
}

// billedAhead is until when the follower of something is billed at once: all periods that begin
// while the old one was billed already, and at least its first one.
func billedAhead(r db.LivingSubscriptionsRow, f sales.Follow, from time.Time) time.Time {
	if f.CotermTo != nil && r.Subscription.BilledTo.After(from) {
		return *r.Subscription.BilledTo
	}
	return from
}

// choice works out what follows if something becomes something else.
func (s *Service) choice(ctx context.Context, q *db.Queries, h having, r db.LivingSubscriptionsRow, to target, atOnce bool) (*billingv1.Choice, error) {
	pays, err := h.deal.Tax(to.product.ByHand).Price(amount(to.price.Amount, to.price.Currency), to.price.TaxIncluded)
	if err != nil {
		return nil, err
	}
	out := &billingv1.Choice{Price: sales.PriceMessage(to.price), ProductName: to.product.Name, ProductDescription: to.product.Description, Pays: units(pays.Gross.Units(), pays.Gross.Currency()), AtOnce: atOnce, PlusTax: h.deal.Tax(to.product.ByHand).Kind == tax.Asked}
	from := h.today
	if !atOnce {
		last, _, err := h.last(r)
		if err != nil {
			return nil, err
		}
		from = last.AddDate(0, 0, 1)
	}
	out.From = timestamppb.New(from)
	if r.ProjectID != nil && r.Kind == "hosting" && to.product.PlanID != nil {
		if out.TooMuch, err = plans.TooMuch(ctx, q, *r.ProjectID, *to.product.PlanID); err != nil {
			return nil, err
		}
		if out.Limits, err = plans.WithPlan(ctx, q, *r.ProjectID, *to.product.PlanID); err != nil {
			return nil, err
		}
	}
	if to.product.ResellerPlanID != nil {
		if out.TooMuch, err = plans.TooMuchOfReseller(ctx, q, h.org.ID, *to.product.ResellerPlanID); err != nil {
			return nil, err
		}
	}
	if !atOnce || r.Subscription.BilledTo == nil {
		return out, nil
	}
	f := follower(r, to, from)
	then := r
	then.ProductName, then.ByHand, then.ProductPrice = to.product.Name, to.product.ByHand, to.price
	then.VoucherKind = "" // it was for what they ordered
	then.Subscription = db.Subscription{ID: r.Subscription.ID, BilledTo: f.BilledTo, Anchor: r.Subscription.Anchor, Fresh: true, CotermTo: f.CotermTo, FollowsID: &r.Subscription.ID}
	then.Subscription.Anchor.Int16 = int16(f.Anchor) //nolint:gosec // a day of the month
	items, _, err := comes([]db.LivingSubscriptionsRow{then}, h.today, billedAhead(r, f, from), 0, h.set.language)
	if err != nil {
		return nil, err
	}
	var lines []Line
	for _, i := range items {
		lines = append(lines, i.line)
	}
	if len(lines) > 0 {
		t, err := Sum(to.price.Currency, lines, taxes{decide: h.deal.Tax})
		if err != nil {
			return nil, err
		}
		out.Bill = units(t.Gross.Units(), to.price.Currency)
	}
	back, err := beyond(ctx, q, h.org.ID, []uuid.UUID{r.Subscription.ID}, from.AddDate(0, 0, -1), false)
	if err != nil {
		return nil, err
	}
	if sum, currency := (ending{back: back}).comesBack(); sum > 0 {
		out.ComesBack = units(sum, currency)
	}
	return out, nil
}

// targets are what something can become: other hosting for hosting, another plan for a reseller, and for
// the rest another period of the same.
func targets(ctx context.Context, q *db.Queries, h having, r db.LivingSubscriptionsRow, staff bool) ([]target, error) {
	ask := db.PricesToChangeToParams{SellerID: h.deal.Seller.ID, Currency: r.ProductPrice.Currency, Kind: r.Kind, Shelves: []string{"on_sale"}}
	if staff {
		ask.Shelves = append(ask.Shelves, "on_request")
	}
	if r.Kind != "hosting" && r.Kind != sales.KindReselling {
		ask.ProductID = &r.Subscription.ProductID
	}
	rows, err := q.PricesToChangeTo(ctx, ask)
	if err != nil {
		return nil, err
	}
	var out []target
	for _, p := range rows {
		if p.ProductPrice.ID != r.Subscription.PriceID {
			out = append(out, target{price: p.ProductPrice, product: h.known(p.Product), plan: p.PlanName})
		}
	}
	return out, nil
}

// canChange says why something cannot become something else now.
func canChange(r db.LivingSubscriptionsRow) error {
	switch {
	case r.Kind == kindDomain:
		// A change begins another contract, and the domain is renewed by the one that it has.
		return errOnePrice
	case period.Period(r.ProductPrice.Period).Months() == 0:
		return errPaidOnce
	case r.Subscription.EndsOn != nil:
		return errEndsAlready
	case r.Subscription.Fresh:
		return connect.NewError(connect.CodeFailedPrecondition, "its first bill is on its way: wait a moment")
	}
	return nil
}

// ListChoices implements the ChangeService.
func (s *Service) ListChoices(ctx context.Context, req *billingv1.ListChoicesRequest) (*billingv1.ListChoicesResponse, error) {
	out := &billingv1.ListChoicesResponse{}
	err := s.change(ctx, req.GetCustomerId(), req.GetSubscriptionId(), func(ctx context.Context, _ pgx.Tx, q *db.Queries, h having, r db.LivingSubscriptionsRow) error {
		out.Choices = nil
		if err := canChange(r); err != nil {
			return err
		}
		all, err := targets(ctx, q, h, r, staff(ctx))
		if err != nil {
			return err
		}
		for _, to := range all {
			c, err := s.choice(ctx, q, h, r, to, sooner(r, to))
			if err != nil {
				return err
			}
			out.Choices = append(out.Choices, c)
		}
		return nil
	})
	if err != nil {
		return nil, s.fail(ctx, "list what something can become", err)
	}
	return out, nil
}

// ChangeSubscription implements the ChangeService.
func (s *Service) ChangeSubscription(ctx context.Context, req *billingv1.ChangeSubscriptionRequest) (*billingv1.ChangeSubscriptionResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	if customer, err := uuid.Parse(req.GetCustomerId()); err == nil {
		if currency, err := s.store.Queries().CurrencyOfCustomer(ctx, customer); err == nil {
			if err := s.freshRates(ctx, customer, currency); err != nil {
				return nil, s.fail(ctx, "read the rates of exchange", err)
			}
		}
	}
	ours := staff(ctx)
	if req.GetAtOnce() && !ours {
		return nil, form.Invalid("only the staff can have it begin at once")
	}
	out := &billingv1.ChangeSubscriptionResponse{}
	err = s.change(ctx, req.GetCustomerId(), req.GetSubscriptionId(), func(ctx context.Context, tx pgx.Tx, q *db.Queries, h having, r db.LivingSubscriptionsRow) error {
		out.InvoiceId, out.InvoiceNumber = "", ""
		if err := canChange(r); err != nil {
			return err
		}
		if owes, err := q.CustomerOwes(ctx, h.org.ID); err != nil {
			return err
		} else if owes && !ours {
			return errPayFirst
		}
		if warned, err := q.CustomerWarned(ctx, h.org.ID); err != nil {
			return err
		} else if warned {
			return errWarned
		}
		// If no transfer comes, the order ends what it became, and not what that became.
		if waits, err := q.WaitsForTransfer(ctx, h.org.ID); err != nil {
			return err
		} else if waits {
			return errOrderWaits
		}
		if req.GetPriceId() == r.Subscription.PriceID.String() {
			return errSame
		}
		all, err := targets(ctx, q, h, r, ours)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(all, func(t target) bool { return t.price.ID.String() == req.GetPriceId() })
		if i < 0 {
			return errNoChoice
		}
		to := all[i]
		atOnce := req.GetAtOnce() || sooner(r, to)
		c, err := s.choice(ctx, q, h, r, to, atOnce)
		if err != nil {
			return err
		}
		if of := h.deal.Seller.ResellerID; of != nil && r.Kind == "hosting" && to.product.PlanID != nil {
			was, err := q.GetPriceOfProduct(ctx, r.Subscription.PriceID)
			if err != nil {
				return err
			}
			if err := plans.Grows(ctx, q, *of, *was.Product.PlanID, *to.product.PlanID); err != nil {
				return err
			}
		}
		if len(c.GetTooMuch()) > 0 && !req.GetAtOnce() {
			who := "the project " + r.ProjectName + " has"
			if r.Kind == sales.KindReselling {
				who = "your customers have"
			}
			return connect.NewError(connect.CodeFailedPrecondition, who+" more than "+to.product.Name+" allows: "+strings.Join(c.GetTooMuch(), "; ")+". Make room first")
		}
		out.From = c.GetFrom()
		if !atOnce {
			x := end{how: howCustomer, by: &by, becomes: &to}
			if ours {
				x.how = howStaff
			}
			_, _, err := s.plan(ctx, tx, q, h, r, x)
			return err
		}
		id, number, err := s.replace(ctx, tx, q, h, r, to, h.today, &by)
		if number != "" {
			out.InvoiceId, out.InvoiceNumber = id.String(), number
		}
		if err != nil || number == "" || ours {
			return err
		}
		// They ordered it, so it is paid at once if they keep a way to pay.
		if _, err := s.takeWith(ctx, q, h.org.ID, id, true, h.now); err != nil {
			var known *connect.Error
			if !errors.As(err, &known) {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, s.fail(ctx, "change what a customer has", err)
	}
	s.Wake()
	return out, nil
}

// replace puts something in the place of what a customer has from a day on: what is left of
// the old one comes back, and the new one is billed, if it is billed by itself at all.
func (s *Service) replace(ctx context.Context, tx pgx.Tx, q *db.Queries, h having, r db.LivingSubscriptionsRow, to target, from time.Time, by *form.Caller) (id uuid.UUID, number string, err error) {
	var user *uuid.UUID
	if by != nil {
		user = &by.User
	}
	before := from.AddDate(0, 0, -1)
	letter := paper.Change{
		Language: languageOf(h.deal, h.set), Was: describe(r), Is: to.product.Name, From: from, Host: hostName(h.deal.Seller), Link: s.cfg.PublicURL + "/panel/products",
	}
	rest, err := beyond(ctx, q, h.org.ID, []uuid.UUID{r.Subscription.ID}, before, false)
	if err != nil {
		return id, "", err
	}
	reason := func(language string) string {
		l := letter
		l.Language = language
		return l.CreditReason()
	}
	if letter.Back, err = s.giveBack(ctx, tx, q, h.org, rest, reason, user); err != nil {
		return id, "", err
	}
	f := follower(r, to, from)
	f.By, f.Now = by, h.now
	made, details, err := s.cfg.Sales.Replace(ctx, tx, q, r.Subscription, h.org, f)
	if err != nil {
		return id, "", err
	}
	event := audit.Event{Action: audit.ActionChanged, ActorUserID: user, TargetType: "customer", TargetID: h.org.ID.String(), Details: details}
	if by != nil {
		event.ActorIP = &by.IP
	}
	if _, err := audit.Append(ctx, q, h.now, event); err != nil {
		return id, "", err
	}
	if by != nil && made.BilledTo != nil {
		// Whoever changes it now gets the bill now. What was planned is billed with the rest.
		then, err := s.having(ctx, q, h.org)
		if err != nil {
			return id, "", err
		}
		if id, number, err = s.bill(ctx, tx, q, then, func(one db.LivingSubscriptionsRow) bool { return one.Subscription.ID == made.ID }, billedAhead(r, f, from), user); err != nil {
			return id, "", err
		}
	}
	letter.Bill = number
	subject, text := letter.Letter()
	_, err = s.write(ctx, tx, q, h.org.ID, subject, text)
	return id, number, err
}

// changeDue puts in the place of something what was said to come after its last day.
func (s *Service) changeDue(ctx context.Context, tx pgx.Tx, q *db.Queries, h having, r db.LivingSubscriptionsRow) error {
	p, err := q.GetPriceOfProduct(ctx, *r.Subscription.BecomesPriceID)
	if store.IsNotFound(err) {
		return errNoChoice
	}
	if err != nil {
		return err
	}
	_, _, err = s.replace(ctx, tx, q, h, r, target{price: p.ProductPrice, product: h.known(p.Product)}, r.Subscription.EndsOn.AddDate(0, 0, 1), nil)
	return err
}
