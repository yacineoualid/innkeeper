// SPDX-License-Identifier: AGPL-3.0-only

package sales

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/resellers"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sales/period"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/tax"
)

// What a customer brings along who comes from another billing program (ADR-0071).

// Brought is something that a customer had there, and that goes on here.
type Brought struct {
	Customer, Product uuid.UUID
	// Called is what it is called on their bills and pages, if that is not just the product's name.
	Called string
	// Price is what they pay for each period, with the tax in it or not. The product need not be offered at that price, nor
	// in that currency or for that period.
	Price       money.Amount
	Period      period.Period
	TaxIncluded bool
	// Project is the one that belongs to it; nil for none.
	Project *uuid.UUID
	// Since is when it began there; none if nobody knows. Next is the first day that is not billed yet, or the day for which
	// something is billed once.
	Since, Next time.Time
	// Until is its last day; nil for no end. Left says that the customer wants it so, and not the host.
	Until *time.Time
	Left  bool
	// From is where it comes from, for the audit log.
	From string
}

// Bring gives a customer the contract that they had elsewhere: at their own price, and paid up to a day. Nothing is billed for the time
// before, and nobody hears of it. The caller holds the products and then the customer, in this order, and has given them
// their project.
func (s *Service) Bring(ctx context.Context, tx pgx.Tx, q *db.Queries, by form.Caller, b Brought, now time.Time) (uuid.UUID, error) {
	row, err := lockSold(ctx, q, b.Product)
	if err != nil {
		return uuid.Nil, err
	}
	org, err := q.LockCustomer(ctx, b.Customer)
	if store.IsNotFound(err) {
		return uuid.Nil, errNoCustomer
	}
	if err != nil {
		return uuid.Nil, err
	}
	if err := buysThere(ctx, q, org, row); err != nil {
		return uuid.Nil, err
	}
	if b.Next.IsZero() || b.Price.Units() < 0 {
		return uuid.Nil, invalid("nobody knows from when on this is billed")
	}
	once := b.Period.Months() == 0
	terms := db.PriceLikeParams{ProductID: row.ID, Currency: b.Price.Currency(), Period: string(b.Period), TaxIncluded: b.TaxIncluded}
	price, err := q.PriceLike(ctx, terms)
	if store.IsNotFound(err) {
		// One that was never offered to anybody else.
		price, err = q.InsertPriceWithFee(ctx, db.InsertPriceWithFeeParams{ProductID: row.ID, Currency: terms.Currency, Period: terms.Period, Amount: b.Price.Units(), TaxIncluded: b.TaxIncluded, Now: now})
	}
	if err != nil {
		return uuid.Nil, err
	}
	if err := oneCurrency(ctx, q, org, price); err != nil {
		return uuid.Nil, err
	}
	since, before := b.Since, b.Next.AddDate(0, 0, -1)
	if since.IsZero() || since.After(now) {
		since = now
	}
	p := db.BringSubscriptionParams{
		CustomerID: org.ID, ProductID: row.ID, PriceID: price.ID, StartedAt: since, By: &by.User, BilledTo: &before, Fresh: once,
		// Whoever has it was reminded there that it renews, or will be here before the next time.
		RemindedFor: &b.Next, RemindedAt: &now, Called: shorter(b.Called, mostCalled),
	}
	p.Anchor.Int16, p.Anchor.Valid = int16(b.Next.Day()), true //nolint:gosec // a day of the month
	if b.Until != nil {
		how := "staff"
		if b.Left {
			how = "customer"
		}
		p.EndsOn, p.EndingAt, p.EndingBy, p.EndingHow = b.Until, &now, &by.User, &how
	}
	all := map[string]string{"customer": org.Name, "product": cmp.Or(p.Called, row.Name), "price": b.Price.String(), "period": string(b.Period), "next": b.Next.Format(time.DateOnly), "from": b.From}
	if b.Price.Units() != price.Amount {
		p.AgreedAmount, p.AgreedBy, p.AgreedAt = pgtype.Int8{Int64: b.Price.Units(), Valid: true}, &by.User, &now
	}
	var a db.HostingAccount
	if b.Project != nil {
		if row.Kind != "hosting" {
			return uuid.Nil, invalid("%s is not about a project", row.Name)
		}
		a, err = q.LockHostingAccount(ctx, *b.Project)
		if store.IsNotFound(err) || err == nil && (a.RemovedAt != nil || a.CustomerID == nil || *a.CustomerID != org.ID) {
			return uuid.Nil, errNotTheirs
		}
		if err != nil {
			return uuid.Nil, err
		}
		if err := s.toPlan(ctx, tx, q, by, a, *row.PlanID, now); err != nil {
			return uuid.Nil, err
		}
		all["project"] = a.Name
	}
	made, err := q.BringSubscription(ctx, p)
	if err != nil {
		return uuid.Nil, err
	}
	switch {
	case b.Project != nil:
		err = q.SetSubscriptionOfProject(ctx, db.SetSubscriptionOfProjectParams{ID: a.ID, SubscriptionID: &made.ID, Now: now})
	case row.Kind == KindReselling:
		if err = s.MayResell(ctx, q, row, org); err == nil {
			err = s.cfg.Resellers.Sell(ctx, tx, q, resellers.Sold{Customer: org, Plan: *row.ResellerPlanID, Subscription: made.ID, By: &by.User, IP: &by.IP}, now)
		}
	}
	if err != nil {
		return made.ID, err
	}
	return made.ID, s.record(ctx, q, by, audit.ActionSubscriptionStarted, "customer", org.ID, now, all)
}

// mostCalled is how long the name of a customer's own contract can be.
const mostCalled = 200

func shorter(s string, most int) string {
	if letters := []rune(s); len(letters) > most {
		return strings.TrimSpace(string(letters[:most-1])) + "…"
	}
	return s
}

// Unbring takes a contract away again that Bring has made, as if it had not been: nothing may have been billed for it since. The project
// stays with the customer, with the plan and the limits that it had before. The caller holds the customer.
func (s *Service) Unbring(ctx context.Context, tx pgx.Tx, q *db.Queries, by form.Caller, org db.Organization, id uuid.UUID, had plans.Had, now time.Time) error {
	a, err := q.ProjectOfSubscription(ctx, id)
	switch {
	case err == nil:
		if _, err := q.LockHostingAccount(ctx, a.ID); err != nil {
			return err
		}
		if err := q.SetSubscriptionOfProject(ctx, db.SetSubscriptionOfProjectParams{ID: a.ID, Now: now}); err != nil {
			return err
		}
		if err := s.plans.GiveBack(ctx, tx, q, by.User, by.IP, a.ID, had, now); err != nil {
			return err
		}
	case !store.IsNotFound(err):
		return err
	}
	if _, err := s.cfg.Resellers.Unsell(ctx, tx, q, resellers.Sold{Customer: org, Subscription: id, By: &by.User, IP: &by.IP}, now); err != nil {
		return err
	}
	n, err := q.DeleteSubscription(ctx, id)
	if err == nil && n == 0 {
		return errNoSubscription
	}
	if err != nil {
		return err
	}
	return s.record(ctx, q, by, audit.ActionSubscriptionUnbrought, "customer", org.ID, now, map[string]string{"customer": org.Name})
}

// MakeFor makes a product for what customers had elsewhere and that has no counterpart here: nobody finds it in the shop. Its name gets a
// number if there is one with that name. Reselling is a plan for resellers, and plan one for projects; without either, it is something
// else.
func (s *Service) MakeFor(ctx context.Context, q *db.Queries, by form.Caller, seller db.Seller, name string, plan, reselling *uuid.UUID, now time.Time) (db.Product, error) {
	d := details{shelf: "on_request", plan: plan, resellerPlan: reselling}
	kind := "other"
	switch {
	case plan != nil:
		kind = "hosting"
	case reselling != nil:
		kind = KindReselling
	}
	name = cmp.Or(shorter(strings.Join(strings.Fields(name), " "), maxProductName-6), "Product")
	for n := 1; ; n++ {
		if d.name = name; n > 1 {
			d.name = fmt.Sprintf("%s (%d)", name, n)
		}
		taken, err := q.ProductNameTaken(ctx, db.ProductNameTakenParams{SellerID: seller.ID, Name: d.name})
		if err != nil {
			return db.Product{}, err
		}
		if !taken {
			break
		}
		if n == mostSameName {
			return db.Product{}, errNameTaken
		}
	}
	of, err := d.checkPlans(ctx, q, seller)
	if err != nil {
		return db.Product{}, err
	}
	usual, err := UsualLanguage(ctx, q, seller.ID)
	if err != nil {
		return db.Product{}, err
	}
	p, err := q.InsertProduct(ctx, db.InsertProductParams{SellerID: seller.ID, Kind: kind, Name: d.name, Language: usual, Shelf: d.shelf, PlanID: plan, ResellerPlanID: reselling, Now: now})
	if err != nil {
		return p, err
	}
	all := d.log(of)
	all["kind"] = kind
	return p, s.record(ctx, q, by, audit.ActionProductCreated, "product", p.ID, now, all)
}

// mostSameName is how many products can have the same name, but for a number.
const mostSameName = 1000

// BroughtBuyer is who gets the bills, as another billing program has them.
type BroughtBuyer struct {
	Firm                            bool
	Name                            string
	Lines                           []string
	Postcode, City, Region, Country string
	Email, Language, TaxNumber      string
	// Exempt says that no tax was taken there, as the number was good.
	Exempt bool
	Copies []string
}

// BuyerOf makes billing details of them. A number that cannot be one is left out. One is good if they were exempt for it;
// nobody asks the tax office about the others, as that would change what they pay.
func BuyerOf(b BroughtBuyer) (db.Buyer, error) {
	in := &salesv1.Buyer{
		Firm: b.Firm, Name: b.Name, Address: &salesv1.PostalAddress{Lines: b.Lines, Postcode: b.Postcode, City: b.City, Region: b.Region, Country: b.Country},
		Email: b.Email, Language: b.Language, TaxNumber: b.TaxNumber, Copies: b.Copies,
	}
	out, err := parseBuyer(in)
	if err != nil && b.TaxNumber != "" {
		in.TaxNumber = ""
		out, err = parseBuyer(in)
	}
	if err != nil {
		return db.Buyer{}, err
	}
	state := numberNone
	if out.TaxNumber != "" {
		if state = numberUnasked; b.Exempt {
			state = numberAccepted
		}
	}
	return db.Buyer{
		Firm: out.Firm, Name: out.Name, AddressLines: out.AddressLines, Postcode: out.Postcode, City: out.City, Region: out.Region, Country: out.Country, Email: out.Email, Language: out.Language,
		TaxNumber: out.TaxNumber, NumberState: state, Copies: out.Copies,
	}, nil
}

// TaxBuyer is a customer for the tax office, from their billing details.
func TaxBuyer(b db.Buyer) tax.Buyer { return buyerOf(&b) }
