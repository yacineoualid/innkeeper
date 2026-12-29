// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/billing/paper"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/hosting"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sales/period"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

var (
	roles = map[string]salesv1.TermsRole{
		"terms": salesv1.TermsRole_TERMS_ROLE_TERMS, "privacy": salesv1.TermsRole_TERMS_ROLE_PRIVACY, "withdrawal": salesv1.TermsRole_TERMS_ROLE_WITHDRAWAL, "provider": salesv1.TermsRole_TERMS_ROLE_PROVIDER,
		"accessibility": salesv1.TermsRole_TERMS_ROLE_ACCESSIBILITY, "data": salesv1.TermsRole_TERMS_ROLE_DATA, "other": salesv1.TermsRole_TERMS_ROLE_OTHER,
	}
	goods = map[string]salesv1.ProductKind{"hosting": salesv1.ProductKind_PRODUCT_KIND_HOSTING, "other": salesv1.ProductKind_PRODUCT_KIND_OTHER, sales.KindReselling: salesv1.ProductKind_PRODUCT_KIND_RESELLING}
)

// errShut says that the shop is there for nobody.
var errShut = errors.New("the shop is closed")

// place is the shop as somebody finds it.
type place struct {
	seller db.Seller
	set    db.ShopSetting
	// staff says that somebody looks at it who may change it: of the staff, or a reseller whose shop it is.
	staff bool
	// numbers are what the reseller has and may have whose shop it is; nil for one of the host's.
	numbers *plans.Numbers
}

// hasRoom reports whether a project with some limits can be made for whoever orders it: nobody pays for what
// cannot be made (ADR-0069, decision 15).
func (p place) hasRoom(l plans.Limits, newcomer bool) bool {
	return p.numbers == nil || p.numbers.RoomToSell(l, newcomer) == nil
}

func (p place) host() string { return cmp.Or(p.seller.TradeName, p.seller.LegalName) }

// at reads the shop. The error is errShut if it is there for nobody, and not for the caller.
func (s *Service) at(ctx context.Context, q *db.Queries) (place, error) {
	if err := form.Open(ctx, q); errors.Is(err, form.ErrClosed) {
		return place{}, errShut
	} else if err != nil {
		return place{}, err
	}
	var out place
	var err error
	here := brands.Here(ctx)
	if out.seller, err = sellers.Here(ctx, q); store.IsNotFound(err) {
		return out, errShut
	} else if err != nil {
		return out, err
	}
	// By the name under which whoever looks knows them.
	if out.seller, err = brands.Seller(ctx, q, out.seller, here.ID); err != nil {
		return out, err
	}
	if here.OfReseller && !here.Sells {
		return out, errShut // it is their name, and nobody sells under it
	}
	if of := out.seller.ResellerID; of != nil {
		if err := sellers.New(ctx, q, out.seller); connect.CodeOf(err) == connect.CodeFailedPrecondition {
			return out, errShut
		} else if err != nil {
			return out, err
		}
		n, err := plans.NumbersOf(ctx, q, *of, false)
		if err != nil {
			return out, err
		}
		out.numbers = &n
	}
	if out.set, err = q.GetShopSettings(ctx, out.seller.ID); err != nil && !store.IsNotFound(err) {
		return out, err
	}
	if !here.IsFirst() && !here.OfReseller && !here.ShopOpen {
		out.set.Open = false // nobody has opened it there
	}
	if out.staff, err = keeps(ctx, q, out.seller); err != nil {
		return out, err
	}
	if !out.set.Open && !out.staff {
		return out, errShut
	}
	return out, nil
}

// keeps reports whether whoever looks may change the shop of a firm, and so sees it before it opens.
func keeps(ctx context.Context, q *db.Queries, seller db.Seller) (bool, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok || p.Look != nil {
		return false, nil
	}
	if seller.ResellerID == nil {
		return p.Can(auth.PermSalesManage), nil
	}
	role, err := q.RoleInFirm(ctx, db.RoleInFirmParams{ResellerID: *seller.ResellerID, UserID: p.UserID})
	if store.IsNotFound(err) {
		return false, nil
	}
	return auth.ResellerCan(role, auth.PermSalesManage), err
}

// shut is the answer if the shop cannot be opened, for whoever stands before it.
func (s *Service) shut(ctx context.Context, language string, err error) error {
	if errors.Is(err, errShut) {
		return isClosed.in(language)
	}
	return s.fail(ctx, "open the shop", err)
}

// reads is the language in which somebody reads the shop: what they chose, or the seller's.
func reads(ctx context.Context, q *db.Queries, seller uuid.UUID, language string) (string, error) {
	if paper.Known(language) {
		return language, nil
	}
	return sales.UsualLanguage(ctx, q, seller)
}

// ReadShopfront implements the ShopService.
func (s *Service) ReadShopfront(ctx context.Context, req *shopv1.ReadShopfrontRequest) (*shopv1.ReadShopfrontResponse, error) {
	q := s.store.Queries()
	at, err := s.at(ctx, q)
	if errors.Is(err, errShut) {
		none, withdraw := brands.Here(ctx).OfReseller && !brands.Here(ctx).Sells, false
		if !none {
			if withdraw, err = s.cfg.Billing.Withdraws(ctx, q); err != nil {
				return nil, s.fail(ctx, "see whether people withdraw here", err)
			}
		}
		pages, err := q.AreThereHelpPages(ctx, brands.Here(ctx).ID)
		if err != nil {
			return nil, s.fail(ctx, "see whether there are help pages", err)
		}
		news, err := q.IsThereNews(ctx, db.IsThereNewsParams{BrandID: brands.Here(ctx).ID, Now: s.cfg.Now()})
		if err != nil {
			return nil, s.fail(ctx, "see whether there is news", err)
		}
		status, err := s.statusURL(ctx, q)
		if err != nil {
			return nil, s.fail(ctx, "see where the status page is", err)
		}
		return &shopv1.ReadShopfrontResponse{Host: at.host(), Language: req.GetLanguage(), None: none, Withdraw: withdraw, HelpPages: pages, News: news, StatusUrl: status}, nil
	}
	if err != nil {
		return nil, s.fail(ctx, "open the shop", err)
	}
	out, err := s.front(ctx, q, at, req.GetLanguage(), nil)
	if err != nil {
		return nil, s.fail(ctx, "read what is on sale", err)
	}
	return out, nil
}

func (s *Service) statusURL(ctx context.Context, q *db.Queries) (string, error) {
	if s.cfg.StatusURL == nil {
		return "", nil
	}
	return s.cfg.StatusURL(ctx, q)
}

// front is what is on sale. The prices are those for a buyer, or for a consumer at home.
func (s *Service) front(ctx context.Context, q *db.Queries, at place, wanted string, buyer *db.Buyer) (*shopv1.ReadShopfrontResponse, error) {
	language, err := reads(ctx, q, at.seller.ID, wanted)
	if err != nil {
		return nil, err
	}
	out := &shopv1.ReadShopfrontResponse{Host: at.host(), Open: at.set.Open || at.staff, StaffOnly: !at.set.Open, Country: at.seller.Country, Language: language}
	now := s.cfg.Now()
	if out.Texts, _, err = s.texts(ctx, q, at.seller.ID, language); err != nil {
		return nil, err
	}
	if out.Withdraw, err = s.cfg.Billing.Withdraws(ctx, q); err != nil {
		return nil, err
	}
	if out.Domains, err = s.sellsDomains(ctx, q, at); err != nil {
		return nil, err
	}
	if out.Domains && s.cfg.Ideas != nil {
		if out.NameIdeas, err = s.cfg.Ideas.FindsNames(ctx, q); err != nil {
			return nil, err
		}
	}
	if out.HelpPages, err = q.AreThereHelpPages(ctx, brands.Here(ctx).ID); err != nil {
		return nil, err
	}
	if out.News, err = q.IsThereNews(ctx, db.IsThereNewsParams{BrandID: brands.Here(ctx).ID, Now: s.cfg.Now()}); err != nil {
		return nil, err
	}
	if out.StatusUrl, err = s.statusURL(ctx, q); err != nil {
		return nil, err
	}
	out.HelpEmail, err = q.AnswersGoTo(ctx, db.AnswersGoToParams{BrandID: brands.Here(ctx).ID, Topic: "other"})
	if store.IsNotFound(err) {
		out.HelpEmail, err = at.seller.Email, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := q.ListProducts(ctx, db.ListProductsParams{SellerID: at.seller.ID, ID: uuid.Nil})
	if err != nil {
		return nil, err
	}
	rows = slices.DeleteFunc(rows, func(r db.ListProductsRow) bool {
		return r.Product.Shelf != "on_sale" || goods[r.Product.Kind] == salesv1.ProductKind_PRODUCT_KIND_UNSPECIFIED
	})
	var products, plan []uuid.UUID
	for _, r := range rows {
		products = append(products, r.Product.ID)
		if r.Product.PlanID != nil {
			plan = append(plan, *r.Product.PlanID)
		}
	}
	prices, err := q.ListOfferedPrices(ctx, products)
	if err != nil {
		return nil, err
	}
	limits, err := plans.LimitsOfPlans(ctx, q, plan...)
	if err != nil {
		return nil, err
	}
	in, err := sales.WordsIn(ctx, q, language)
	if err != nil {
		return nil, err
	}
	if buyer == nil {
		buyer = &db.Buyer{Country: at.seller.Country, Region: at.seller.Region, Postcode: at.seller.Postcode}
	}
	deal, err := sales.DealWith(ctx, q, buyer.CustomerID, buyer, now)
	if err != nil {
		return nil, err
	}
	brings, err := hosting.CustomersBring(ctx, q)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		p := r.Product
		if p.PlanID != nil && !at.hasRoom(limits[*p.PlanID], buyer.CustomerID == uuid.Nil) {
			continue
		}
		g := &shopv1.Goods{ProductId: p.ID.String(), Kind: goods[p.Kind], Name: in.Name(p.ID, p.Name), Description: in.Description(p.ID, p.Description)}
		if p.PlanID != nil {
			g.Limits = limits[*p.PlanID].Messages()
			g.Site, g.WordPress = hosting.PlanAllows(limits[*p.PlanID])
			g.Bring = g.GetSite() && brings
		}
		if p.ResellerPlanID != nil {
			if g.Reselling, err = reselling(ctx, q, *p.ResellerPlanID); err != nil {
				return nil, err
			}
		}
		for _, one := range prices {
			if one.ProductID != p.ID || one.Currency != at.seller.Currency {
				continue
			}
			o, err := offerOf(deal, p, one)
			if err != nil {
				return nil, err
			}
			g.Offers = append(g.Offers, o)
		}
		if len(g.Offers) > 0 {
			out.Goods = append(out.Goods, g)
		}
	}
	slices.SortStableFunc(out.Goods, func(a, b *shopv1.Goods) int {
		if a.GetKind() != b.GetKind() {
			return cmp.Compare(a.GetKind(), b.GetKind())
		}
		return cmp.Compare(byTheMonth(a.GetOffers()[0]), byTheMonth(b.GetOffers()[0]))
	})
	return out, nil
}

// reselling is what somebody may have as a reseller with a plan.
func reselling(ctx context.Context, q *db.Queries, plan uuid.UUID) (*shopv1.Reselling, error) {
	rows, err := q.ListResellerPlans(ctx, plan)
	if err != nil || len(rows) != 1 {
		return nil, fmt.Errorf("read a plan for resellers: %d of them, %w", len(rows), err)
	}
	p := rows[0].ResellerPlan
	out := &shopv1.Reselling{OwnBrand: p.OwnBrand, Sells: p.Sells}
	if n := uint32(p.MostCustomers.Int32); p.MostCustomers.Valid { //nolint:gosec // more than zero, says the database
		out.Customers = &n
	}
	if n := uint32(p.MostProjects.Int32); p.MostProjects.Valid { //nolint:gosec // more than zero, says the database
		out.Projects = &n
	}
	if n := uint64(p.DiskBytes.Int64); p.DiskBytes.Valid { //nolint:gosec // more than zero, says the database
		out.DiskBytes = &n
	}
	largest, err := plans.LimitsOfPlans(ctx, q, p.LargestID)
	out.Largest = largest[p.LargestID].Messages()
	return out, err
}

// byTheMonth is what an offer costs for a month, to put the cheap ones first.
func byTheMonth(o *shopv1.Offer) int64 {
	if m := o.GetByTheMonth(); m != nil {
		return m.GetUnits()
	}
	return o.GetEach().GetUnits()
}

func offerOf(deal sales.Deal, p db.Product, price db.ProductPrice) (*shopv1.Offer, error) {
	gross := func(units int64) (*salesv1.Money, error) {
		a, err := money.New(units, price.Currency)
		if err != nil {
			return nil, err
		}
		t, err := deal.Tax(p.ByHand).Price(a, price.TaxIncluded)
		return form.Message(t.Gross.Units(), price.Currency), err
	}
	out := &shopv1.Offer{PriceId: price.ID.String(), Period: sales.PeriodOf(price.Period)}
	var err error
	if out.Each, err = gross(price.Amount); err != nil {
		return nil, err
	}
	out.ByTheMonth = perMonth(out.GetEach(), period.Period(price.Period).Months())
	if price.Setup > 0 {
		out.Fee, err = gross(price.Setup)
	}
	return out, err
}

// perMonth is a price for several months as that for one, to the nearest unit. Nil for one
// month, and for what is paid once.
func perMonth(m *salesv1.Money, months int) *salesv1.Money {
	if months < 2 {
		return nil
	}
	n := int64(months)
	return form.Message((m.GetUnits()+n/2)/n, m.GetCurrency())
}

// texts are a seller's texts that hold, for the foot of the pages, and what is known of each.
func (s *Service) texts(ctx context.Context, q *db.Queries, seller uuid.UUID, language string) ([]*shopv1.ShopText, []sales.Text, error) {
	all, err := sales.Texts(ctx, q, seller, language, s.cfg.Now())
	var out []*shopv1.ShopText
	for _, t := range all {
		out = append(out, &shopv1.ShopText{Role: roles[t.Role], Name: t.Name, VersionId: t.Version.String()})
	}
	return out, all, err
}

// ReadShopText implements the ShopService.
func (s *Service) ReadShopText(ctx context.Context, req *shopv1.ReadShopTextRequest) (*shopv1.ReadShopTextResponse, error) {
	q := s.store.Queries()
	at, err := s.at(ctx, q)
	if err != nil {
		return nil, s.shut(ctx, req.GetLanguage(), err)
	}
	id, err := uuid.Parse(req.GetVersionId())
	if err != nil {
		return nil, noText.in(req.GetLanguage())
	}
	// Those that hold, and no others: an earlier one is for whoever agreed to it.
	_, all, err := s.texts(ctx, q, at.seller.ID, req.GetLanguage())
	if err != nil {
		return nil, s.fail(ctx, "read the texts", err)
	}
	i := slices.IndexFunc(all, func(t sales.Text) bool { return t.Version == id })
	if i < 0 {
		return nil, noText.in(req.GetLanguage())
	}
	language, err := reads(ctx, q, at.seller.ID, req.GetLanguage())
	if err != nil {
		return nil, s.fail(ctx, "read the usual language", err)
	}
	name, body, in, err := sales.TextIn(ctx, q, id, language)
	if err != nil {
		return nil, s.fail(ctx, "read a text", err)
	}
	row, err := q.GetTermVersion(ctx, id)
	if err != nil {
		return nil, s.fail(ctx, "read a text", err)
	}
	return &shopv1.ReadShopTextResponse{Name: name, Body: body, Language: in, HoldsFrom: timestamppb.New(row.TermVersion.HoldsFrom), Number: uint32(row.TermVersion.Number)}, nil //nolint:gosec // counts from 1
}

// oneLine is a text of several lines as one, for the words above the button.
func oneLine(text string, most int) string {
	r := []rune(strings.Join(strings.Fields(text), " "))
	if len(r) <= most {
		return string(r)
	}
	return strings.TrimSpace(string(r[:most-1])) + "…"
}
