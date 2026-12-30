// SPDX-License-Identifier: AGPL-3.0-only

package sales

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"google.golang.org/protobuf/types/known/timestamppb"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/resellers"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sales/period"
	"github.com/yacineoualid/innkeeper/internal/sales/voucher"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/tax"
)

var (
	errNoCustomer     = connect.NewError(connect.CodeNotFound, "no customer has this ID")
	errNoSubscription = connect.NewError(connect.CodeNotFound, "no customer has this, or it ended")
	errNotTheirs      = connect.NewError(connect.CodeFailedPrecondition, "this project is not one of the customer's, or it was removed")
)

var offerStates = map[salesv1.OfferState]string{
	salesv1.OfferState_OFFER_STATE_ASKED: "asked", salesv1.OfferState_OFFER_STATE_AGREED: "agreed", salesv1.OfferState_OFFER_STATE_TOLD: "told",
}

// applyTo has a project get what its limits come to now. One that is removed gets it if
// it comes back. The caller holds its lock.
func (s *Service) applyTo(ctx context.Context, tx pgx.Tx, q *db.Queries, a db.HostingAccount, now time.Time) error {
	if a.RemovedAt != nil {
		return nil
	}
	if err := plans.Apply(ctx, q, a.ID, now); err != nil {
		return err
	}
	return s.cfg.ProjectChanged(ctx, tx, a.ID)
}

// subscriptions are what a customer has and had from some firms, or one of it.
func (s *Service) subscriptions(ctx context.Context, q *db.Queries, customer, id uuid.UUID, prices bool, from auth.Firms) ([]*salesv1.Subscription, error) {
	rows, err := q.ListSubscriptions(ctx, db.ListSubscriptionsParams{CustomerID: customer, ID: id})
	if err != nil {
		return nil, err
	}
	rows = slices.DeleteFunc(rows, func(r db.ListSubscriptionsRow) bool { return !from.Shows(r.Product.SellerID) })
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.Product.ID
	}
	extras, err := q.ListProductExtras(ctx, ids)
	if err != nil {
		return nil, err
	}
	more := map[uuid.UUID]plans.Extras{}
	for _, e := range extras {
		if more[e.ProductID] == nil {
			more[e.ProductID] = plans.Extras{}
		}
		more[e.ProductID][plans.Kind(e.Kind)] = uint64(e.More) //nolint:gosec // more than zero, says the database
	}
	withTax := func(db.ListSubscriptionsRow, *salesv1.Subscription) error { return nil }
	if prices {
		if withTax, err = s.taxer(ctx, q, customer); err != nil {
			return nil, err
		}
	}
	seller, err := sellers.IDOf(ctx, q, customer)
	if err != nil {
		return nil, err
	}
	automatic, err := q.BillsAutomatically(ctx, seller)
	if err != nil {
		return nil, err
	}
	language, err := LanguageOf(ctx, q, customer)
	if err != nil {
		return nil, err
	}
	in, err := WordsIn(ctx, q, language)
	if err != nil {
		return nil, err
	}
	out := make([]*salesv1.Subscription, len(rows))
	for i, r := range rows {
		name := in.Name(r.Product.ID, r.Product.Name)
		if r.DomainName != "" {
			name = DomainName(r.DomainName)
		}
		if r.Subscription.Called != "" {
			name = r.Subscription.Called
		}
		m := &salesv1.Subscription{
			Id: r.Subscription.ID.String(), ProductName: name, ProductDescription: in.Description(r.Product.ID, r.Product.Description), Kind: valueOf(kinds, r.Product.Kind),
			PlanName: r.PlanName, ResellerPlanName: r.ResellerPlanName, Extras: more[r.Product.ID].Messages(), StartedAt: timestamppb.New(r.Subscription.StartedAt),
		}
		if prices {
			m.Price = PriceMessage(r.ProductPrice)
			if r.Subscription.AgreedAmount.Valid {
				m.Agreed, m.AgreedAt = message(r.Subscription.AgreedAmount.Int64, r.ProductPrice.Currency), timestamppb.New(*r.Subscription.AgreedAt)
				if r.AgreedByName != nil {
					m.AgreedBy = *r.AgreedByName
				}
			}
			if err := withTax(r, m); err != nil {
				return nil, err
			}
			if r.Voucher != "" && r.Subscription.EndedAt == nil {
				if m.Discount, err = discount(r, withTax); err != nil {
					return nil, err
				}
			}
			if period.Period(r.ProductPrice.Period).Months() > 0 && r.Subscription.BilledTo != nil && !r.Subscription.Fresh {
				m.BilledTo, m.Renews = timestamppb.New(*r.Subscription.BilledTo), automatic && r.Subscription.EndedAt == nil
			}
		}
		if o := r.OfferState; prices && o != nil && r.Subscription.EndedAt == nil && r.Subscription.BilledTo != nil {
			m.Offer = &salesv1.PriceOffer{State: valueOf(offerStates, *o), Amount: message(r.OfferAmount.Int64, r.ProductPrice.Currency), TaxIncluded: r.OfferTaxIncluded.Bool}
			from, p := r.Subscription.BilledTo.AddDate(0, 0, 1), period.Period(r.ProductPrice.Period)
			for from.Before(*r.OfferOn) {
				from = p.Next(from, int(r.Subscription.Anchor.Int16))
			}
			m.Offer.From = timestamppb.New(from)
			then, with := r, &salesv1.Subscription{}
			then.ProductPrice.Amount, then.ProductPrice.TaxIncluded, then.Subscription.AgreedAmount.Valid = r.OfferAmount.Int64, r.OfferTaxIncluded.Bool, false
			if err := withTax(then, with); err != nil {
				return nil, err
			}
			m.Offer.Pays = with.GetPays()
		}
		if r.ProjectID != nil {
			m.ProjectId, m.ProjectName, m.ProjectRemoved = r.ProjectID.String(), *r.ProjectName, r.ProjectRemovedAt != nil
		}
		if r.Subscription.EndedAt != nil {
			m.EndedAt = timestamppb.New(*r.Subscription.EndedAt)
		} else if r.Subscription.EndsOn != nil {
			m.EndsOn = timestamppb.New(*r.Subscription.EndsOn)
			m.Renews = m.Renews && r.Subscription.BilledTo.Before(*r.Subscription.EndsOn)
			if r.Subscription.EndsWith != nil {
				m.EndsWith = r.Subscription.EndsWith.String()
			}
			m.Becomes = r.Becomes
		}
		out[i] = m
	}
	return out, nil
}

// discount is what somebody pays less with a voucher, or nil once it is over.
func discount(r db.ListSubscriptionsRow, withTax func(db.ListSubscriptionsRow, *salesv1.Subscription) error) (*salesv1.Discount, error) {
	l, err := LessOf(r.VoucherKind, r.VoucherPercent, r.VoucherAmount, r.ProductPrice.Currency, r.Subscription.VoucherLeft)
	if err != nil || l.Periods == 0 {
		return nil, err
	}
	out := &salesv1.Discount{Code: r.Voucher, Kind: valueOf(voucherKinds, r.VoucherKind), Percent: uint32(r.VoucherPercent), PeriodsLeft: uint32(max(l.Periods, 0))} //nolint:gosec // the database has no others
	if l.Kind == voucher.Amount {
		out.Amount = message(r.VoucherAmount, r.ProductPrice.Currency)
	}
	full, err := money.New(r.ProductPrice.Amount, r.ProductPrice.Currency)
	if err != nil {
		return nil, err
	}
	less, err := l.Off(full)
	if err != nil {
		return nil, err
	}
	then, with := r, &salesv1.Subscription{}
	then.ProductPrice.Amount = less.Units()
	err = withTax(then, with)
	out.Pays = with.GetPays()
	return out, err
}

// taxer returns what writes to a subscription how it is taxed for a customer, and what they
// pay with that. It writes nothing as long as nobody said who sells.
func (s *Service) taxer(ctx context.Context, q *db.Queries, customer uuid.UUID) (func(db.ListSubscriptionsRow, *salesv1.Subscription) error, error) {
	t, err := taxesFor(ctx, q, customer)
	if errors.Is(err, errNoSeller) {
		return func(db.ListSubscriptionsRow, *salesv1.Subscription) error { return nil }, nil
	}
	if err != nil {
		return nil, err
	}
	row, err := buyer(ctx, q, customer)
	if err != nil {
		return nil, err
	}
	var known *db.Buyer
	if row != nil {
		known = &row.Buyer
	}
	now := s.cfg.Now()
	seller, buys := t.on(now, customer), buyerOf(known)
	return func(r db.ListSubscriptionsRow, m *salesv1.Subscription) error {
		units := r.ProductPrice.Amount
		if r.Subscription.AgreedAmount.Valid {
			units = r.Subscription.AgreedAmount.Int64
		}
		price, err := money.New(units, r.ProductPrice.Currency)
		if err != nil {
			return err
		}
		d := tax.Decide(seller, buys, r.Product.ByHand, now)
		pays, err := d.Price(price, r.ProductPrice.TaxIncluded)
		if err != nil {
			return err
		}
		m.Tax, m.Pays = taxMessage(d), taxedMessage(pays)
		return nil
	}, nil
}

// ListSubscriptions implements the SubscriptionService.
func (s *Service) ListSubscriptions(ctx context.Context, req *salesv1.ListSubscriptionsRequest) (*salesv1.ListSubscriptionsResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoCustomer
	}
	q := s.store.Queries()
	if err := open(ctx, q); err != nil {
		return nil, s.fail(ctx, "list what a customer has", err)
	}
	if _, err := q.GetCustomer(ctx, id); store.IsNotFound(err) {
		return nil, errNoCustomer
	} else if err != nil {
		return nil, s.fail(ctx, "read a customer", err)
	}
	prices, err := s.cfg.Access.May(ctx, p, auth.InCustomer(id), auth.PermBillingRead)
	if err != nil {
		return nil, s.fail(ctx, "see who may read prices", err)
	}
	// What a reseller sold them is not for the staff, nor for the reseller what the host did before.
	from, err := s.cfg.Access.FirmsOf(ctx, p, id, auth.PermHostingRead)
	if err != nil {
		return nil, s.fail(ctx, "see whose sales somebody may read", err)
	}
	out, err := s.subscriptions(ctx, q, id, uuid.Nil, prices, from)
	if err != nil {
		return nil, s.fail(ctx, "list what a customer has", err)
	}
	return &salesv1.ListSubscriptionsResponse{Subscriptions: out}, nil
}

// one is a subscription as the contract has it, after a change.
func (s *Service) one(ctx context.Context, customer, id uuid.UUID) (*salesv1.Subscription, error) {
	out, err := s.subscriptions(ctx, s.store.Queries(), customer, id, true, auth.Firms{All: true})
	if err != nil {
		return nil, s.fail(ctx, "read what a customer has", err)
	}
	if len(out) != 1 {
		return nil, errNoSubscription
	}
	return out[0], nil
}

// agreement checks an amount that was agreed with a customer.
func agreement(m *salesv1.Money, currency string) (pgtype.Int8, error) {
	if m == nil {
		return pgtype.Int8{}, nil
	}
	a, err := amountOf(m)
	switch {
	case err != nil:
		return pgtype.Int8{}, err
	case a.Currency() != currency:
		return pgtype.Int8{}, invalid("the price is in %s: agree on an amount in it", currency)
	case a.Units() < 0:
		return pgtype.Int8{}, invalid("a price cannot be less than nothing")
	case a.Units() > maxUnits:
		return pgtype.Int8{}, invalid("a price is too high: leave digits out")
	}
	return pgtype.Int8{Int64: a.Units(), Valid: true}, nil
}

// text is an agreed amount for the audit log.
func text(agreed pgtype.Int8, currency string) string {
	if !agreed.Valid {
		return "none"
	}
	a, _ := money.New(agreed.Int64, currency)
	return a.String()
}

// optional reads an ID that may be left out.
func optional(id string, wrong error) (*uuid.UUID, error) {
	if id == "" {
		return nil, nil //nolint:nilnil // there is none, which is no error
	}
	u, err := uuid.Parse(id)
	if err != nil {
		return nil, wrong
	}
	return &u, nil
}

// StartSubscription implements the SubscriptionService.
func (s *Service) StartSubscription(ctx context.Context, req *salesv1.StartSubscriptionRequest) (*salesv1.StartSubscriptionResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	customer, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoCustomer
	}
	product, err := uuid.Parse(req.GetProductId())
	if err != nil {
		return nil, errNoProduct
	}
	project, err := optional(req.GetProjectId(), errNotTheirs)
	if err != nil {
		return nil, err
	}
	now := s.cfg.Now()
	var id uuid.UUID
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		p, err := lockProduct(ctx, q, product)
		if err != nil {
			return err
		}
		if p.Shelf != "on_sale" && p.Shelf != "on_request" {
			return connect.NewError(connect.CodeFailedPrecondition, "nobody can get "+p.Name+" now: say so at the product first")
		}
		price, err := offeredPrice(ctx, q, product, req.GetPriceId())
		if err != nil {
			return err
		}
		agreed, err := agreement(req.GetAgreed(), price.Currency)
		if err != nil {
			return err
		}
		seller, err := q.GetSellerByID(ctx, p.SellerID)
		if err != nil {
			return err
		}
		if err := sellers.New(ctx, q, seller); err != nil {
			return err
		}
		// The plan first and then the customer, as when a project is made.
		if _, err := checkPlan(ctx, q, seller, p.PlanID); err != nil {
			return err
		}
		of, err := plans.Reseller(ctx, q, &customer)
		if err != nil {
			return err
		}
		// A reseller sells no project for which they have no room.
		return plans.WithRoom(ctx, q, of, func() error {
			org, err := q.LockCustomer(ctx, customer)
			if store.IsNotFound(err) {
				return errNoCustomer
			}
			if err != nil {
				return err
			}
			if err := buysThere(ctx, q, org, p); err != nil {
				return err
			}
			if err := oneCurrency(ctx, q, org, price); err != nil {
				return err
			}
			if err := s.MayResell(ctx, q, p, org); err != nil {
				return err
			}
			all := map[string]string{"customer": org.Name, "product": p.Name, "price": offerOf(price).text(), "period": price.Period}
			row := db.InsertSubscriptionParams{CustomerID: customer, ProductID: product, PriceID: price.ID, AgreedAmount: agreed, Now: now, By: &by.User}
			if agreed.Valid {
				row.AgreedBy, row.AgreedAt = &by.User, &now
				all["agreed"] = text(agreed, price.Currency)
			}
			var v db.Voucher
			if req.GetVoucher() != "" {
				if agreed.Valid {
					return invalid("agree on another amount, or enter a voucher")
				}
				known, err := q.HadSomething(ctx, customer)
				if err != nil {
					return err
				}
				if v, err = CheckVoucher(ctx, q, req.GetVoucher(), price, known, now); err != nil {
					return err
				}
				all["voucher"] = v.Code
			}
			var a db.HostingAccount
			if project != nil {
				a, err = q.LockHostingAccount(ctx, *project)
				if store.IsNotFound(err) || err == nil && (a.RemovedAt != nil || a.CustomerID == nil || *a.CustomerID != customer) {
					return errNotTheirs
				}
				if err != nil {
					return err
				}
				all["project"] = a.Name
			}
			switch {
			case p.Kind == "extra" && project == nil:
				return invalid("choose the project that gets more")
			case p.Kind == "extra":
				row.AccountID = project
			case (p.Kind == "other" || p.Kind == KindReselling) && project != nil:
				return invalid("%s is not about a project", p.Name)
			case project != nil:
				if err := s.toPlan(ctx, tx, q, by, a, *p.PlanID, now); err != nil {
					return err
				}
			}
			made, err := q.InsertSubscription(ctx, row)
			if err != nil {
				return err
			}
			id = made.ID
			if req.GetVoucher() != "" {
				if err := useVoucher(ctx, q, v, id); err != nil {
					return err
				}
			}
			if !req.GetWithoutBill() {
				if err := billFromToday(ctx, q, id, p, now); err != nil {
					return err
				}
			}
			switch {
			case p.Kind == KindReselling:
				err = s.cfg.Resellers.Sell(ctx, tx, q, resellers.Sold{Customer: org, Plan: *p.ResellerPlanID, Subscription: id, By: &by.User, IP: &by.IP}, now)
			case p.Kind == "extra":
				err = s.applyTo(ctx, tx, q, a, now)
			case project != nil:
				// One that was suspended when its product ended goes on with this one.
				if a.EndedWith != nil && a.SuspendedAt != nil {
					goesOn, err := s.cfg.Suspend(ctx, tx, q, a.ID, suspend.Ended, "", &by.User, now)
					if err != nil {
						return err
					}
					if goesOn {
						all["goes_on"] = a.Name
					}
				}
				err = q.SetSubscriptionOfProject(ctx, db.SetSubscriptionOfProjectParams{ID: a.ID, SubscriptionID: &id, Now: now})
			}
			if err != nil {
				return err
			}
			return s.record(ctx, q, by, audit.ActionSubscriptionStarted, "customer", customer, now, all)
		})
	})
	if err != nil {
		return nil, s.fail(ctx, "give a customer a product", err)
	}
	s.cfg.Renew()
	out, err := s.one(ctx, customer, id)
	if err != nil {
		return nil, err
	}
	return &salesv1.StartSubscriptionResponse{Subscription: out}, nil
}

// oneCurrency refuses a price in another currency than that in which a customer pays already.
func oneCurrency(ctx context.Context, q *db.Queries, org db.Organization, price db.ProductPrice) error {
	pays, err := q.CurrencyOfCustomer(ctx, org.ID)
	if store.IsNotFound(err) || err == nil && pays == price.Currency {
		return nil
	}
	if err != nil {
		return err
	}
	return connect.NewError(connect.CodeFailedPrecondition, org.Name+" pays in "+pays+" for what they have, and nobody can owe in two currencies: choose a price in it")
}

// Given is a domain that a customer had before Innkeeper knew of it.
type Given struct {
	Customer, Product uuid.UUID
	Name              string
	// Price is the ID of one for a year that is offered now, and Agreed another amount for them, or nil.
	Price  string
	Agreed *salesv1.Money
	// Until is the first day that is not paid.
	Until time.Time
}

// StartGiven gives a customer the contract for a domain that is there. Nothing is billed before its year is
// over. The caller has not locked the customer.
func (s *Service) StartGiven(ctx context.Context, q *db.Queries, by form.Caller, g Given, now time.Time) (uuid.UUID, error) {
	p, err := lockSold(ctx, q, g.Product)
	if err == nil && p.Kind != kindDomain {
		err = errNoProduct
	}
	if err != nil {
		return uuid.Nil, err
	}
	price, err := offeredPrice(ctx, q, g.Product, g.Price)
	if err != nil {
		return uuid.Nil, err
	}
	if period.Period(price.Period) != period.Year {
		return uuid.Nil, invalid("choose what a year costs")
	}
	agreed, err := agreement(g.Agreed, price.Currency)
	if err != nil {
		return uuid.Nil, err
	}
	org, err := q.LockCustomer(ctx, g.Customer)
	if store.IsNotFound(err) {
		return uuid.Nil, errNoCustomer
	}
	if err != nil {
		return uuid.Nil, err
	}
	if err := buysThere(ctx, q, org, p); err != nil {
		return uuid.Nil, err
	}
	if err := oneCurrency(ctx, q, org, price); err != nil {
		return uuid.Nil, err
	}
	all := map[string]string{"customer": org.Name, "product": p.Name, "price": offerOf(price).text(), "period": price.Period, "domain": g.Name}
	row := db.InsertSubscriptionParams{CustomerID: org.ID, ProductID: p.ID, PriceID: price.ID, AgreedAmount: agreed, Now: now, By: &by.User}
	if agreed.Valid {
		row.AgreedBy, row.AgreedAt = &by.User, &now
		all["agreed"] = text(agreed, price.Currency)
	}
	made, err := q.InsertSubscription(ctx, row)
	if err != nil {
		return uuid.Nil, err
	}
	if err := q.SetBilledTo(ctx, db.SetBilledToParams{ID: made.ID, BilledTo: g.Until.AddDate(0, 0, -1), Anchor: int16(g.Until.Day())}); err != nil { //nolint:gosec // a day of the month
		return uuid.Nil, err
	}
	return made.ID, s.record(ctx, q, by, audit.ActionSubscriptionStarted, "customer", org.ID, now, all)
}

// billFromToday has something billed from today on, if bills come by themselves here
// (ADR-0048).
func billFromToday(ctx context.Context, q *db.Queries, id uuid.UUID, p db.Product, now time.Time) error {
	seller, err := sellers.ByID(ctx, q, p.SellerID)
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	set, err := q.GetBillingSettings(ctx, seller.ID)
	if store.IsNotFound(err) || err == nil && !set.Automatic {
		return nil
	}
	if err != nil {
		return err
	}
	today := period.DayIn(period.Zone(set.TimeZone, seller.Country), now)
	return q.SetBilledTo(ctx, db.SetBilledToParams{ID: id, BilledTo: today.AddDate(0, 0, -1), Anchor: int16(today.Day()), Fresh: true}) //nolint:gosec // a day of the month
}

// offeredPrice finds one of the product's prices that somebody can take now.
func offeredPrice(ctx context.Context, q *db.Queries, product uuid.UUID, id string) (db.ProductPrice, error) {
	gone := connect.NewError(connect.CodeFailedPrecondition, "this price is not offered, or no longer: choose another one")
	u, err := uuid.Parse(id)
	if err != nil {
		return db.ProductPrice{}, gone
	}
	p, err := q.GetPrice(ctx, u)
	if store.IsNotFound(err) || err == nil && (p.ProductID != product || p.EndedAt != nil) {
		return p, gone
	}
	return p, err
}

// toPlan gives a project that is there the plan of the product to which it is to belong.
// What it may have besides that plan stays if it has the plan already.
func (s *Service) toPlan(ctx context.Context, tx pgx.Tx, q *db.Queries, by caller, a db.HostingAccount, plan uuid.UUID, now time.Time) error {
	if a.SubscriptionID != nil {
		return connect.NewError(connect.CodeFailedPrecondition, a.Name+" belongs to another product already: end that first, and keep the project")
	}
	if a.PlanID != nil && *a.PlanID == plan {
		return nil
	}
	return s.plans.Set(ctx, tx, q, by.User, by.IP, a.ID, &plan, nil, now)
}

// lockSubscription returns what a customer has, for whoever changes it. The customer is
// locked first, as when a project is made in its place.
func lockSubscription(ctx context.Context, q *db.Queries, id string) (db.Subscription, db.Organization, error) {
	var org db.Organization
	u, err := uuid.Parse(id)
	if err != nil {
		return db.Subscription{}, org, errNoSubscription
	}
	if err := keepOpen(ctx, q); err != nil {
		return db.Subscription{}, org, err
	}
	sub, err := q.GetSubscription(ctx, u)
	if err == nil {
		org, err = q.LockCustomer(ctx, sub.CustomerID)
	}
	if err == nil {
		sub, err = q.LockSubscription(ctx, u)
	}
	if store.IsNotFound(err) || err == nil && sub.EndedAt != nil {
		return sub, org, errNoSubscription
	}
	return sub, org, err
}

// AgreePrice implements the SubscriptionService.
func (s *Service) AgreePrice(ctx context.Context, req *salesv1.AgreePriceRequest) (*salesv1.AgreePriceResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	now := s.cfg.Now()
	var sub db.Subscription
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		var org db.Organization
		if sub, org, err = lockSubscription(ctx, q, req.GetSubscriptionId()); err != nil {
			return err
		}
		price, err := q.GetPrice(ctx, sub.PriceID)
		if err != nil {
			return err
		}
		agreed, err := agreement(req.GetAgreed(), price.Currency)
		if err != nil || agreed == sub.AgreedAmount {
			return err
		}
		to := db.AgreePriceParams{ID: sub.ID, AgreedAmount: agreed}
		if agreed.Valid {
			to.AgreedBy, to.AgreedAt = &by.User, &now
		}
		if err := q.AgreePrice(ctx, to); err != nil {
			return err
		}
		// Another price that somebody asked about or told them of is no matter any more.
		if err := q.DropPriceOffer(ctx, sub.ID); err != nil {
			return err
		}
		names, err := s.products(ctx, q, uuid.Nil, sub.ProductID)
		if err != nil {
			return err
		}
		return s.record(ctx, q, by, audit.ActionPriceAgreed, "customer", sub.CustomerID, now, map[string]string{
			"customer": org.Name, "product": names[0].GetName(), "agreed": text(agreed, price.Currency), "old_agreed": text(sub.AgreedAmount, price.Currency),
		})
	})
	if err != nil {
		return nil, s.fail(ctx, "agree on a price", err)
	}
	out, err := s.one(ctx, sub.CustomerID, sub.ID)
	if err != nil {
		return nil, err
	}
	return &salesv1.AgreePriceResponse{Subscription: out}, nil
}

// End says how something ends.
type End struct {
	// KeepProject lets the project in the place of hosting go on without a product. If not,
	// it is suspended, and Reason is what its people read.
	KeepProject bool
	Reason      string
	// How it came to that, for the numbers of the business.
	How string
	// By is nil for Innkeeper itself.
	By  *uuid.UUID
	Now time.Time
}

// How something can end (ADR-0058).
const (
	// EndCancelled is by the customer, and EndWithdrawn makes the contract undone.
	EndCancelled = "cancelled"
	EndWithdrawn = "withdrawn"
	// EndUnpaid is for a bill that nobody paid.
	EndUnpaid = "unpaid"
	// EndHost is by the staff, and EndStolen for a card that was not the customer's.
	EndHost   = "host"
	EndStolen = "stolen"
	// EndGone is for a domain that is not here any more, or that never came.
	EndGone = "gone"
)

// End takes something from a customer, in a transaction that has both locks. What an extra
// gave is gone, but nothing that is there is taken away. It returns what the audit log is to
// say of it.
func (s *Service) End(ctx context.Context, tx pgx.Tx, q *db.Queries, sub db.Subscription, org db.Organization, e End) (map[string]string, error) {
	names, err := s.products(ctx, q, uuid.Nil, sub.ProductID)
	if err != nil {
		return nil, err
	}
	all := map[string]string{"customer": org.Name, "product": names[0].GetName()}
	a, err := q.ProjectOfSubscription(ctx, sub.ID)
	if err != nil && !store.IsNotFound(err) {
		return nil, err
	}
	if err == nil {
		if a, err = q.LockHostingAccount(ctx, a.ID); err != nil {
			return nil, err
		}
		with, kept := &sub.ID, "suspended_project"
		if e.KeepProject {
			with, kept = nil, "kept_project"
		} else if _, err := s.cfg.Suspend(ctx, tx, q, a.ID, suspend.Ended, e.Reason, e.By, e.Now); err != nil {
			return nil, err
		}
		all[kept] = a.Name
		if err := q.SetEndedWith(ctx, db.SetEndedWithParams{ID: a.ID, EndedWith: with, Now: e.Now}); err != nil {
			return nil, err
		}
	}
	if err := q.EndSubscription(ctx, db.EndSubscriptionParams{ID: sub.ID, Now: e.Now, By: e.By}); err != nil {
		return nil, err
	}
	if err := q.IncomeEnded(ctx, db.IncomeEndedParams{SubscriptionID: sub.ID, Now: e.Now, How: e.How}); err != nil {
		return nil, err
	}
	if names[0].GetKind() == salesv1.ProductKind_PRODUCT_KIND_RESELLING && s.cfg.Resellers != nil {
		if n, err := s.cfg.Resellers.Unsell(ctx, tx, q, resellers.Sold{Customer: org, Subscription: sub.ID, By: e.By}, e.Now); err != nil {
			return nil, err
		} else if n > 0 {
			all["still_has_customers"] = strconv.FormatInt(n, 10)
		}
	}
	if sub.AccountID != nil {
		a, err := q.LockHostingAccount(ctx, *sub.AccountID)
		if err != nil {
			return nil, err
		}
		all["project"] = a.Name
		if err := s.applyTo(ctx, tx, q, a, e.Now); err != nil {
			return nil, err
		}
	}
	return all, nil
}

// Follow says how something comes in the place of something else.
type Follow struct {
	Price db.ProductPrice
	// BilledTo and Anchor are of its first period, which ends before CotermTo if there is one.
	// Nil for what is not billed by itself.
	BilledTo *time.Time
	Anchor   int
	CotermTo *time.Time
	// By is nil for Innkeeper itself.
	By  *caller
	Now time.Time
}

// Replace puts something in the place of what a customer has, in a transaction that has both
// locks. A project of hosting gets the plan. It returns the new one, and what the audit log is
// to say.
func (s *Service) Replace(ctx context.Context, tx pgx.Tx, q *db.Queries, sub db.Subscription, org db.Organization, f Follow) (db.Subscription, map[string]string, error) {
	p, err := lockProduct(ctx, q, f.Price.ProductID)
	if err != nil {
		return sub, nil, err
	}
	was, err := s.products(ctx, q, uuid.Nil, sub.ProductID)
	if err != nil {
		return sub, nil, err
	}
	all := map[string]string{"customer": org.Name, "product": p.Name, "old_product": was[0].GetName(), "price": offerOf(f.Price).text(), "period": f.Price.Period}
	by := caller{}
	var user *uuid.UUID
	if f.By != nil {
		by, user = *f.By, &f.By.User
	}
	row := db.InsertFollowerParams{ProductID: p.ID, PriceID: f.Price.ID, Now: f.Now, By: user, FollowsID: sub.ID, CotermTo: f.CotermTo}
	if f.BilledTo != nil {
		row.BilledTo, row.Anchor, row.Fresh = f.BilledTo, pgtype.Int2{Int16: int16(f.Anchor), Valid: true}, true //nolint:gosec // a day of the month
	}
	if err := q.EndSubscription(ctx, db.EndSubscriptionParams{ID: sub.ID, Now: f.Now, By: user}); err != nil {
		return sub, nil, err
	}
	// The plan first, which only a project without a product can get. The new one comes after that: until it has its
	// project, it counts as one that is still to be made, for which a reseller needs room.
	a, err := q.ProjectOfSubscription(ctx, sub.ID)
	if err != nil && !store.IsNotFound(err) {
		return sub, nil, err
	}
	there := err == nil
	if there {
		all["project"] = a.Name
		if err := q.SetSubscriptionOfProject(ctx, db.SetSubscriptionOfProjectParams{ID: a.ID, Now: f.Now}); err != nil {
			return sub, nil, err
		}
		if a.PlanID == nil || *a.PlanID != *p.PlanID {
			if err := s.plans.Set(ctx, tx, q, by.User, by.IP, a.ID, p.PlanID, nil, f.Now); err != nil {
				return sub, nil, err
			}
		}
	}
	made, err := q.InsertFollower(ctx, row)
	if err != nil {
		return sub, nil, err
	}
	if there {
		if err := q.SetSubscriptionOfProject(ctx, db.SetSubscriptionOfProjectParams{ID: a.ID, SubscriptionID: &made.ID, Now: f.Now}); err != nil {
			return sub, nil, err
		}
	}
	if p.Kind == KindReselling && s.cfg.Resellers != nil {
		w := resellers.Sold{Customer: org, Plan: *p.ResellerPlanID, Subscription: made.ID, By: user}
		if f.By != nil {
			w.IP = &f.By.IP
		}
		if err := s.cfg.Resellers.Sell(ctx, tx, q, w, f.Now); err != nil {
			return sub, nil, err
		}
	}
	if made.AccountID != nil {
		a, err := q.LockHostingAccount(ctx, *made.AccountID)
		if err != nil {
			return sub, nil, err
		}
		if err := s.applyTo(ctx, tx, q, a, f.Now); err != nil {
			return sub, nil, err
		}
	}
	return made, all, nil
}

// MayResell says no to a product by which somebody would be a reseller twice, or for a second host.
func (s *Service) MayResell(ctx context.Context, q *db.Queries, p db.Product, org db.Organization) error {
	if p.Kind != KindReselling {
		return nil
	}
	if s.cfg.Resellers == nil {
		return connect.NewError(connect.CodeUnimplemented, "nobody can be a reseller here")
	}
	return s.cfg.Resellers.MaySell(ctx, q, org)
}

// buysThere says no to a product of another firm than the one from which a customer buys (ADR-0069).
func buysThere(ctx context.Context, q *db.Queries, org db.Organization, p db.Product) error {
	from, err := SellsTo(ctx, q, org)
	if err != nil || from.ID == p.SellerID {
		return err
	}
	return connect.NewError(connect.CodeFailedPrecondition, org.Name+" buys from another firm here, and not from the one that sells "+p.Name)
}

// SellsTo returns the firm that sells to a customer. The host sells nothing to the customer of a reseller: they
// buy from that one, here or elsewhere, and have no plans, bills and domains of the host's (ADR-0068).
func SellsTo(ctx context.Context, q *db.Queries, org db.Organization) (db.Seller, error) {
	from, err := q.SellerOfCustomer(ctx, org.ID)
	if err != nil || org.ResellerID == nil || from.ResellerID != nil && *from.ResellerID == *org.ResellerID {
		return from, err
	}
	return from, connect.NewError(connect.CodeFailedPrecondition, "a reseller looks after "+org.Name+", and sells to them: sell to the reseller, or take the customer over first")
}
