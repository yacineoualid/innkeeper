// SPDX-License-Identifier: AGPL-3.0-only

package sales

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	maxProductName = 80
	maxDescription = 2000
	// maxPrices is how many a product can have at once, in all currencies.
	maxPrices = 100
	// maxUnits is the largest price, in the currency's smallest unit. Nobody means more.
	maxUnits = 1_000_000_000_000
)

// What the database calls the values of the contract.
var (
	kinds = map[salesv1.ProductKind]string{
		salesv1.ProductKind_PRODUCT_KIND_HOSTING: "hosting", salesv1.ProductKind_PRODUCT_KIND_EXTRA: "extra", salesv1.ProductKind_PRODUCT_KIND_OTHER: "other",
		salesv1.ProductKind_PRODUCT_KIND_DOMAIN: kindDomain, salesv1.ProductKind_PRODUCT_KIND_RESELLING: KindReselling,
	}
	shelves = map[salesv1.Shelf]string{
		salesv1.Shelf_SHELF_PREPARING: "preparing", salesv1.Shelf_SHELF_ON_SALE: "on_sale", salesv1.Shelf_SHELF_ON_REQUEST: "on_request", salesv1.Shelf_SHELF_RETIRED: "retired",
	}
	periods = map[salesv1.Period]string{
		salesv1.Period_PERIOD_ONCE: "once", salesv1.Period_PERIOD_MONTH: "month", salesv1.Period_PERIOD_QUARTER: "quarter", salesv1.Period_PERIOD_HALF_YEAR: "half_year",
		salesv1.Period_PERIOD_YEAR: "year", salesv1.Period_PERIOD_TWO_YEARS: "two_years", salesv1.Period_PERIOD_THREE_YEARS: "three_years",
	}
)

// valueOf finds what the database calls something.
func valueOf[T comparable](names map[T]string, name string) T {
	for v, n := range names {
		if n == name {
			return v
		}
	}
	var none T
	return none
}

var (
	errNoProduct = connect.NewError(connect.CodeNotFound, "no product has this ID")
	errNameTaken = connect.NewError(connect.CodeAlreadyExists, "another product has this name")
	errNoPrice   = connect.NewError(connect.CodeFailedPrecondition, "a product on sale needs a price")
)

// details are what can change of a product.
type details struct {
	name, description, shelf string
	plan                     *uuid.UUID
	// resellerPlan is what a reseller may have by it.
	resellerPlan *uuid.UUID
	extras       plans.Extras
	words        []words
	// byHand says that people do it, and not a program.
	byHand bool
}

func parseDetails(kind string, in *salesv1.ProductDetails) (details, error) {
	var (
		out details
		err error
	)
	if out.name, err = line("the product's name", in.GetName(), 1, maxProductName); err != nil {
		return out, err
	}
	if out.description, err = paragraphs("the description", in.GetDescription(), maxDescription); err != nil {
		return out, err
	}
	if out.words, err = parseProductWords(in.GetWords()); err != nil {
		return out, err
	}
	if out.shelf = shelves[in.GetShelf()]; out.shelf == "" {
		return out, invalid("say who can get the product")
	}
	if kind == "hosting" {
		id, err := uuid.Parse(in.GetPlanId())
		if err != nil {
			return out, invalid("choose the plan of the project that comes with it")
		}
		out.plan = &id
	} else if in.GetPlanId() != "" {
		return out, invalid("only hosting has a plan")
	}
	if kind == KindReselling {
		id, err := uuid.Parse(in.GetResellerPlanId())
		if err != nil {
			return out, invalid("choose the plan for resellers that comes with it")
		}
		out.resellerPlan = &id
	} else if in.GetResellerPlanId() != "" {
		return out, invalid("only what makes somebody a reseller has a plan for resellers")
	}
	if out.byHand = in.GetByHand(); out.byHand && kind != "other" {
		return out, invalid("a program does this: only something else is done by people")
	}
	if kind != "extra" {
		if len(in.GetExtras()) > 0 {
			return out, invalid("only an extra gives more of something")
		}
		return out, nil
	}
	if out.extras, err = plans.ParseExtras(in.GetExtras()); err != nil {
		return out, invalid("%s", err)
	}
	if len(out.extras) == 0 {
		return out, invalid("say of what there is more, and how much")
	}
	return out, nil
}

// offer is a price that is to be offered.
type offer struct {
	currency, period string
	amount, setup    int64
	taxIncluded      bool
}

func parsePrices(in []*salesv1.NewPrice) ([]offer, error) {
	if len(in) > maxPrices {
		return nil, invalid("a product can have up to %d prices", maxPrices)
	}
	var out []offer
	for _, p := range in {
		o := offer{period: periods[p.GetPeriod()], taxIncluded: p.GetTaxIncluded()}
		if o.period == "" {
			return nil, invalid("say how often each price is paid")
		}
		amount, err := amountOf(p.GetAmount())
		if err != nil {
			return nil, err
		}
		o.amount, o.currency = amount.Units(), amount.Currency()
		if p.GetSetup() != nil {
			fee, err := amountOf(p.GetSetup())
			if err != nil {
				return nil, err
			}
			if fee.Currency() != o.currency {
				return nil, invalid("the fee at the beginning is in %s, and the price in %s", fee.Currency(), o.currency)
			}
			o.setup = fee.Units()
		}
		switch {
		case o.amount < 0 || o.setup < 0:
			return nil, invalid("a price cannot be less than nothing")
		case o.amount > maxUnits || o.setup > maxUnits:
			return nil, invalid("a price is too high: leave digits out")
		case o.period == "once" && o.setup > 0:
			return nil, invalid("what is paid once has no fee at the beginning: put it into the price")
		case slices.ContainsFunc(out, func(q offer) bool { return q.currency == o.currency && q.period == o.period }):
			return nil, invalid("there are two prices in %s for the same period", o.currency)
		}
		out = append(out, o)
	}
	return out, nil
}

// text is a price for the audit log.
func (o offer) text() string {
	amount, _ := money.New(o.amount, o.currency)
	fee, _ := money.New(o.setup, o.currency)
	out := amount.String()
	if !fee.IsZero() {
		out += ", " + fee.String() + " at the beginning"
	}
	if o.taxIncluded {
		return out + ", with tax"
	}
	return out + ", without tax"
}

func offerOf(p db.ProductPrice) offer {
	return offer{currency: p.Currency, period: p.Period, amount: p.Amount, setup: p.Setup, taxIncluded: p.TaxIncluded}
}

// PriceMessage is a price as the contract has it.
func PriceMessage(p db.ProductPrice) *salesv1.Price {
	out := &salesv1.Price{
		Id: p.ID.String(), Period: valueOf(periods, p.Period), Amount: message(p.Amount, p.Currency), TaxIncluded: p.TaxIncluded, CreatedAt: timestamppb.New(p.CreatedAt),
	}
	if p.Setup > 0 {
		out.Setup = message(p.Setup, p.Currency)
	}
	if p.EndedAt != nil {
		out.EndedAt = timestamppb.New(*p.EndedAt)
	}
	return out
}

// haves are how many have something: products now and ever, and each price now.
type haves struct{ living, ever, prices map[uuid.UUID]uint32 }

func counted(ctx context.Context, q *db.Queries, products ...uuid.UUID) (haves, error) {
	out := haves{map[uuid.UUID]uint32{}, map[uuid.UUID]uint32{}, map[uuid.UUID]uint32{}}
	rows, err := q.CountSubscriptions(ctx, products)
	for _, r := range rows {
		out.prices[r.PriceID] = uint32(r.Living)    //nolint:gosec // a count
		out.living[r.ProductID] += uint32(r.Living) //nolint:gosec // a count
		out.ever[r.ProductID] += uint32(r.Ever)     //nolint:gosec // a count
	}
	return out, err
}

// products are all of a seller, or one by its ID, whosever it is.
func (s *Service) products(ctx context.Context, q *db.Queries, seller, id uuid.UUID) ([]*salesv1.Product, error) {
	rows, err := q.ListProducts(ctx, db.ListProductsParams{SellerID: seller, ID: id})
	if err != nil {
		return nil, err
	}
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
	prices, err := q.ListOfferedPrices(ctx, ids)
	if err != nil {
		return nil, err
	}
	others, err := q.ListProductWords(ctx, ids)
	if err != nil {
		return nil, err
	}
	in := map[uuid.UUID][]db.ProductWord{}
	for _, w := range others {
		in[w.ProductID] = append(in[w.ProductID], w)
	}
	have, err := counted(ctx, q, ids...)
	if err != nil {
		return nil, err
	}
	offered := map[uuid.UUID][]*salesv1.Price{}
	for _, p := range prices {
		m := PriceMessage(p)
		m.Subscriptions = have.prices[p.ID]
		offered[p.ProductID] = append(offered[p.ProductID], m)
	}
	out := make([]*salesv1.Product, len(rows))
	for i, r := range rows {
		p := r.Product
		out[i] = &salesv1.Product{
			Id: p.ID.String(), Kind: valueOf(kinds, p.Kind), Name: p.Name, Description: p.Description, Shelf: valueOf(shelves, p.Shelf), PlanName: r.PlanName, ResellerPlanName: r.ResellerPlanName,
			Extras: more[p.ID].Messages(), Prices: offered[p.ID], CreatedAt: timestamppb.New(p.CreatedAt), UpdatedAt: timestamppb.New(p.UpdatedAt),
			Subscriptions: have.living[p.ID], ByHand: p.ByHand, Language: p.Language, Words: productWords(in[p.ID]),
		}
		if p.PlanID != nil {
			out[i].PlanId = p.PlanID.String()
		}
		if p.ResellerPlanID != nil {
			out[i].ResellerPlanId = p.ResellerPlanID.String()
		}
	}
	return out, nil
}

// product is one as the contract has it, after a change.
func (s *Service) product(ctx context.Context, id uuid.UUID) (*salesv1.Product, error) {
	out, err := s.products(ctx, s.store.Queries(), uuid.Nil, id)
	if err != nil {
		return nil, s.fail(ctx, "read a product", err)
	}
	if len(out) != 1 {
		return nil, errNoProduct
	}
	return out[0], nil
}

// ListProducts implements the ProductService.
func (s *Service) ListProducts(ctx context.Context, _ *salesv1.ListProductsRequest) (*salesv1.ListProductsResponse, error) {
	q := s.store.Queries()
	err := open(ctx, q)
	out := &salesv1.ListProductsResponse{}
	var seller uuid.UUID
	if err == nil {
		seller, err = sellers.AskedID(ctx, q)
	}
	if err == nil {
		out.Products, err = s.products(ctx, q, seller, uuid.Nil)
	}
	if err == nil {
		out.Language, err = UsualLanguage(ctx, q, seller)
	}
	if err != nil {
		return nil, s.fail(ctx, "list the products", err)
	}
	return out, nil
}

// checkPlan sees that a product's plan is there, and one of whoever sells it, and keeps it so.
func checkPlan(ctx context.Context, q *db.Queries, seller db.Seller, plan *uuid.UUID) (string, error) {
	if plan == nil {
		return "", nil
	}
	p, _, err := plans.OfSide(ctx, q, seller.ResellerID, *plan)
	return p.Name, err
}

// checkPlans is checkPlan for whichever plan comes with a product.
func (d details) checkPlans(ctx context.Context, q *db.Queries, seller db.Seller) (string, error) {
	if d.resellerPlan == nil {
		return checkPlan(ctx, q, seller, d.plan)
	}
	if seller.ResellerID != nil {
		return "", connect.NewError(connect.CodeFailedPrecondition, "only the host makes somebody a reseller")
	}
	p, err := q.KeepResellerPlan(ctx, *d.resellerPlan)
	if store.IsNotFound(err) {
		return "", connect.NewError(connect.CodeFailedPrecondition, "this plan for resellers is not there any more: choose another one")
	}
	return p.Name, err
}

func saveExtras(ctx context.Context, q *db.Queries, product uuid.UUID, extras plans.Extras) error {
	if err := q.DeleteProductExtras(ctx, product); err != nil {
		return err
	}
	for _, k := range slices.Sorted(maps.Keys(extras)) {
		if err := q.InsertProductExtra(ctx, db.InsertProductExtraParams{ProductID: product, Kind: string(k), More: int64(extras[k])}); err != nil { //nolint:gosec // bounded by what a plan can have
			return err
		}
	}
	return nil
}

func (d details) log(plan string) map[string]string {
	out := map[string]string{"name": d.name, "shelf": d.shelf}
	if plan != "" {
		out["plan"] = plan
	}
	if d.byHand {
		out["by_hand"] = "yes"
	}
	for _, w := range d.words {
		out["name_"+w.language] = w.name
	}
	for k, n := range d.extras {
		out["more_"+string(k)] = strconv.FormatUint(n, 10)
	}
	return out
}

// setPrices has a product cost what it says from now on, and returns what changed for
// the audit log.
func setPrices(ctx context.Context, q *db.Queries, product uuid.UUID, want []offer, now time.Time) (map[string]string, error) {
	offered, err := q.ListOfferedPrices(ctx, []uuid.UUID{product})
	if err != nil {
		return nil, err
	}
	changes := map[string]string{}
	for _, p := range offered {
		if slices.Contains(want, offerOf(p)) {
			continue
		}
		changes["old_"+p.Currency+"_"+p.Period] = offerOf(p).text()
		if err := q.EndPrice(ctx, db.EndPriceParams{ID: p.ID, Now: now}); err != nil {
			return nil, err
		}
	}
	for _, o := range want {
		if slices.ContainsFunc(offered, func(p db.ProductPrice) bool { return offerOf(p) == o }) {
			continue
		}
		changes[o.currency+"_"+o.period] = o.text()
		if err := q.InsertPrice(ctx, db.InsertPriceParams{
			ProductID: product, Currency: o.currency, Period: o.period, Amount: o.amount, Setup: o.setup, TaxIncluded: o.taxIncluded, Now: now,
		}); err != nil {
			return nil, err
		}
	}
	return changes, nil
}

// CreateProduct implements the ProductService.
func (s *Service) CreateProduct(ctx context.Context, req *salesv1.CreateProductRequest) (*salesv1.CreateProductResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	kind := kinds[req.GetKind()]
	if kind == "" {
		return nil, invalid("say what kind of product it is")
	}
	if kind == kindDomain {
		return nil, errEnding
	}
	d, err := parseDetails(kind, req.GetDetails())
	if err != nil {
		return nil, err
	}
	prices, err := parsePrices(req.GetPrices())
	if err != nil {
		return nil, err
	}
	if d.shelf == "on_sale" && len(prices) == 0 {
		return nil, errNoPrice
	}
	now := s.cfg.Now()
	var id uuid.UUID
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if err := keepOpen(ctx, q); err != nil {
			return err
		}
		seller, err := sellers.AskedID(ctx, q)
		if err != nil {
			return err
		}
		of, err := q.GetSellerByID(ctx, seller)
		if err != nil {
			return err
		}
		plan, err := d.checkPlans(ctx, q, of)
		if err != nil {
			return err
		}
		usual, err := UsualLanguage(ctx, q, seller)
		if err != nil {
			return err
		}
		p, err := q.InsertProduct(ctx, db.InsertProductParams{SellerID: seller, Kind: kind, Name: d.name, Description: d.description, Language: usual, Shelf: d.shelf, PlanID: d.plan, ResellerPlanID: d.resellerPlan, ByHand: d.byHand, Now: now})
		if store.IsUniqueViolation(err) {
			return errNameTaken
		}
		if err != nil {
			return err
		}
		id = p.ID
		if err := saveExtras(ctx, q, id, d.extras); err != nil {
			return err
		}
		if err := saveProductWords(ctx, q, id, usual, d.words); err != nil {
			return err
		}
		all := d.log(plan)
		all["kind"] = kind
		costs, err := setPrices(ctx, q, id, prices, now)
		if err != nil {
			return err
		}
		maps.Copy(all, costs)
		return s.record(ctx, q, by, audit.ActionProductCreated, "product", id, now, all)
	})
	if err != nil {
		return nil, s.fail(ctx, "create a product", err)
	}
	p, err := s.product(ctx, id)
	if err != nil {
		return nil, err
	}
	return &salesv1.CreateProductResponse{Product: p}, nil
}

// lockProduct returns a product that nobody else changes until the transaction ends.
func lockProduct(ctx context.Context, q *db.Queries, id uuid.UUID) (db.Product, error) {
	p, err := lockSold(ctx, q, id)
	if err == nil && p.Kind == kindDomain {
		return p, errEnding
	}
	return p, err
}

// lockSold is lockProduct for whatever is sold, domains too.
func lockSold(ctx context.Context, q *db.Queries, id uuid.UUID) (db.Product, error) {
	if err := keepOpen(ctx, q); err != nil {
		return db.Product{}, err
	}
	p, err := q.LockProduct(ctx, id)
	if store.IsNotFound(err) {
		return p, errNoProduct
	}
	return p, err
}

// UpdateProduct implements the ProductService.
func (s *Service) UpdateProduct(ctx context.Context, req *salesv1.UpdateProductRequest) (*salesv1.UpdateProductResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoProduct
	}
	now := s.cfg.Now()
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		was, err := lockProduct(ctx, q, id)
		if err != nil {
			return err
		}
		d, err := parseDetails(was.Kind, req.GetDetails())
		if err != nil {
			return err
		}
		of, err := q.GetSellerByID(ctx, was.SellerID)
		if err != nil {
			return err
		}
		plan, err := d.checkPlans(ctx, q, of)
		if err != nil {
			return err
		}
		if was.PlanID != nil && d.plan != nil && *was.PlanID != *d.plan || was.ResellerPlanID != nil && d.resellerPlan != nil && *was.ResellerPlanID != *d.resellerPlan {
			if have, err := counted(ctx, q, id); err != nil {
				return err
			} else if have.living[id] > 0 {
				return connect.NewError(connect.CodeFailedPrecondition, "customers have this product, and with it the plan: make another product, and retire this one")
			}
		}
		if d.shelf == "on_sale" {
			if offered, err := q.ListOfferedPrices(ctx, []uuid.UUID{id}); err != nil {
				return err
			} else if len(offered) == 0 {
				return errNoPrice
			}
		}
		err = q.UpdateProduct(ctx, db.UpdateProductParams{ID: id, Name: d.name, Description: d.description, Shelf: d.shelf, PlanID: d.plan, ResellerPlanID: d.resellerPlan, ByHand: d.byHand, Now: now})
		if store.IsUniqueViolation(err) {
			return errNameTaken
		}
		if err != nil {
			return err
		}
		if err := saveExtras(ctx, q, id, d.extras); err != nil {
			return err
		}
		if err := saveProductWords(ctx, q, id, was.Language, d.words); err != nil {
			return err
		}
		if was.Kind == "extra" {
			projects, err := q.LockProjectsWithProduct(ctx, id)
			if err != nil {
				return err
			}
			for _, a := range projects {
				if err := s.applyTo(ctx, tx, q, a, now); err != nil {
					return err
				}
			}
		}
		all := d.log(plan)
		all["old_name"], all["old_shelf"] = was.Name, was.Shelf
		return s.record(ctx, q, by, audit.ActionProductUpdated, "product", id, now, all)
	})
	if err != nil {
		return nil, s.fail(ctx, "change a product", err)
	}
	p, err := s.product(ctx, id)
	if err != nil {
		return nil, err
	}
	return &salesv1.UpdateProductResponse{Product: p}, nil
}

// SetPrices implements the ProductService.
func (s *Service) SetPrices(ctx context.Context, req *salesv1.SetPricesRequest) (*salesv1.SetPricesResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetProductId())
	if err != nil {
		return nil, errNoProduct
	}
	prices, err := parsePrices(req.GetPrices())
	if err != nil {
		return nil, err
	}
	now := s.cfg.Now()
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		p, err := lockProduct(ctx, q, id)
		if err != nil {
			return err
		}
		if p.Shelf == "on_sale" && len(prices) == 0 {
			return errNoPrice
		}
		changes, err := setPrices(ctx, q, id, prices, now)
		if err != nil || len(changes) == 0 {
			return err
		}
		changes["name"] = p.Name
		return s.record(ctx, q, by, audit.ActionPricesChanged, "product", id, now, changes)
	})
	if err != nil {
		return nil, s.fail(ctx, "change a product's prices", err)
	}
	p, err := s.product(ctx, id)
	if err != nil {
		return nil, err
	}
	return &salesv1.SetPricesResponse{Product: p}, nil
}

// ListPrices implements the ProductService.
func (s *Service) ListPrices(ctx context.Context, req *salesv1.ListPricesRequest) (*salesv1.ListPricesResponse, error) {
	id, err := uuid.Parse(req.GetProductId())
	if err != nil {
		return nil, errNoProduct
	}
	q := s.store.Queries()
	if err := open(ctx, q); err != nil {
		return nil, s.fail(ctx, "list a product's prices", err)
	}
	if _, err := s.product(ctx, id); err != nil {
		return nil, err
	}
	rows, err := q.ListAllPrices(ctx, id)
	if err != nil {
		return nil, s.fail(ctx, "list a product's prices", err)
	}
	have, err := counted(ctx, q, id)
	if err != nil {
		return nil, s.fail(ctx, "count who has a product", err)
	}
	out := &salesv1.ListPricesResponse{}
	for _, p := range rows {
		m := PriceMessage(p)
		m.Subscriptions = have.prices[p.ID]
		out.Prices = append(out.Prices, m)
	}
	return out, nil
}

// RemoveProduct implements the ProductService.
func (s *Service) RemoveProduct(ctx context.Context, req *salesv1.RemoveProductRequest) (*salesv1.RemoveProductResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoProduct
	}
	now := s.cfg.Now()
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		p, err := lockProduct(ctx, q, id)
		if err != nil {
			return err
		}
		if have, err := counted(ctx, q, id); err != nil {
			return err
		} else if have.ever[id] > 0 {
			return connect.NewError(connect.CodeFailedPrecondition, "customers have this product, or had it: retire it, and nobody gets it any more")
		}
		if ordered, err := q.OrderedWith(ctx, db.OrderedWithParams{ProductID: &id}); err != nil {
			return err
		} else if ordered {
			return connect.NewError(connect.CodeFailedPrecondition, "somebody ordered this product within the last days: retire it, and nobody gets it any more")
		}
		if err := q.DeleteProduct(ctx, id); err != nil {
			return err
		}
		return s.record(ctx, q, by, audit.ActionProductRemoved, "product", id, now, map[string]string{"name": p.Name, "kind": p.Kind})
	})
	if err != nil {
		return nil, s.fail(ctx, "remove a product", err)
	}
	return &salesv1.RemoveProductResponse{}, nil
}
