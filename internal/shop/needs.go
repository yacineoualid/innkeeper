// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/billing/paper"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sales/withdrawal"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// What a shop needs before it opens (ADR-0051, decision 1). What nobody can do without has to
// be there. The rest is advice.

// texts are the kinds of the host's texts, as the database has them, in the order in which
// they are asked for.
var texts = []struct {
	role string
	kind shopv1.NeedKind
}{
	{"terms", shopv1.NeedKind_NEED_KIND_TERMS},
	{"privacy", shopv1.NeedKind_NEED_KIND_PRIVACY},
	{"withdrawal", shopv1.NeedKind_NEED_KIND_WITHDRAWAL},
	{"provider", shopv1.NeedKind_NEED_KIND_PROVIDER},
	{"data", shopv1.NeedKind_NEED_KIND_DATA},
	{"accessibility", shopv1.NeedKind_NEED_KIND_ACCESSIBILITY},
}

// needs works all of them out.
func (s *Service) needs(ctx context.Context, q *db.Queries) ([]*shopv1.Need, error) {
	n := needing{Service: s, q: q, now: s.cfg.Now()}
	var err error
	if n.of, err = sellers.AskedID(ctx, q); err != nil {
		return nil, err
	}
	for _, one := range []func(context.Context) error{n.seller, n.products, n.money, n.running, n.texts, n.advice} {
		if err := one(ctx); err != nil {
			return nil, err
		}
	}
	return n.all, nil
}

type needing struct {
	*Service
	q   *db.Queries
	now time.Time
	all []*shopv1.Need

	// of is whose shop it is, and who says who that is, if anybody said so yet.
	of  uuid.UUID
	who *db.Seller
	// alone are products and texts that are there in one language only.
	alone []string
}

// must adds something that nobody can do without. It is there if nothing of it is missing.
func (n *needing) must(kind shopv1.NeedKind, missing string) {
	n.all = append(n.all, &shopv1.Need{Kind: kind, Met: missing == "", Missing: missing})
}

func (n *needing) advise(kind shopv1.NeedKind, missing string) {
	n.must(kind, missing)
	n.all[len(n.all)-1].Advice = true
}

func (n *needing) seller(ctx context.Context) error {
	who, err := sellers.ByID(ctx, n.q, n.of)
	if store.IsNotFound(err) {
		n.must(shopv1.NeedKind_NEED_KIND_SELLER, "Nobody sells yet.")
		n.must(shopv1.NeedKind_NEED_KIND_TAXES, "Say first who sells.")
		return nil
	}
	if err != nil {
		return err
	}
	n.who = &who
	var missing []string
	if who.Email == "" {
		missing = append(missing, "email address")
	}
	// The law has people who buy at a distance know both.
	if who.Phone == "" && withdrawal.Applies(who.Country) {
		missing = append(missing, "telephone number")
	}
	words := ""
	if len(missing) > 0 {
		words = "Customers must know your " + strings.Join(missing, " and ") + "."
	}
	n.must(shopv1.NeedKind_NEED_KIND_SELLER, words)
	words = ""
	if _, err := n.q.GetSellerTaxes(ctx, who.ID); store.IsNotFound(err) {
		words = "Nobody said yet how you stand with the tax office."
	} else if err != nil {
		return err
	}
	n.must(shopv1.NeedKind_NEED_KIND_TAXES, words)
	return nil
}

func (n *needing) products(ctx context.Context) error {
	rows, err := n.q.ListProducts(ctx, db.ListProductsParams{SellerID: n.of, ID: uuid.Nil})
	if err != nil {
		return err
	}
	var ids []uuid.UUID
	for _, r := range rows {
		if r.Product.Shelf == "on_sale" {
			ids = append(ids, r.Product.ID)
		}
	}
	prices, err := n.q.ListOfferedPrices(ctx, ids)
	if err != nil {
		return err
	}
	others, err := n.q.ListProductWords(ctx, ids)
	if err != nil {
		return err
	}
	words := "No hosting is on sale."
	for _, r := range rows {
		p := r.Product
		if p.Shelf != "on_sale" {
			continue
		}
		// An ending is the same in all languages.
		if p.Kind != kindDomain && len(paper.Languages()) > 1+countOf(others, func(w db.ProductWord) bool { return w.ProductID == p.ID }) {
			n.alone = append(n.alone, p.Name)
		}
		if p.Kind != "hosting" || words == "" {
			continue
		}
		words = "Hosting is on sale, but nothing of it has a price in your currency."
		if n.who == nil || slices.ContainsFunc(prices, func(o db.ProductPrice) bool { return o.ProductID == p.ID && o.Currency == n.who.Currency }) {
			words = ""
		}
	}
	if words == "" {
		if words, err = n.room(ctx, rows); err != nil {
			return err
		}
	}
	n.must(shopv1.NeedKind_NEED_KIND_PRODUCT, words)
	return nil
}

// room says why a reseller has no room for anything of what is on sale; empty if there is some.
func (n *needing) room(ctx context.Context, rows []db.ListProductsRow) (string, error) {
	if n.who == nil || n.who.ResellerID == nil {
		return "", nil
	}
	has, err := plans.NumbersOf(ctx, n.q, *n.who.ResellerID, false)
	if store.IsNotFound(err) {
		return "", nil // whether they may sell at all, others see to
	}
	if err != nil {
		return "", err
	}
	why := ""
	for _, r := range rows {
		if r.Product.Shelf != "on_sale" || r.Product.PlanID == nil {
			continue
		}
		l, err := plans.LimitsOfPlans(ctx, n.q, *r.Product.PlanID)
		if err != nil {
			return "", err
		}
		full := has.RoomToSell(l[*r.Product.PlanID], true)
		if full == nil {
			return "", nil
		}
		var known *connect.Error
		if !errors.As(full, &known) {
			return "", full
		}
		why = "You have no room for what is on sale: " + known.Message() + "."
	}
	return why, nil
}

func countOf[T any](all []T, is func(T) bool) (n int) {
	for _, one := range all {
		if is(one) {
			n++
		}
	}
	return n
}

func (n *needing) money(ctx context.Context) error {
	words := "There is no bank account on your bills, and no payment service."
	if n.who != nil {
		row, err := n.q.GetPaymentService(ctx, n.who.ID)
		switch {
		case err != nil && !store.IsNotFound(err):
			return err
		case n.who.BankNumber != "", err == nil && row.PaymentService.Real && row.PaymentService.Problem == "":
			words = ""
		case err == nil && row.PaymentService.Real:
			words = "Your payment service does not answer as it should."
		case err == nil:
			words = "Only an account for trying out is connected: no money moves with it."
		}
	}
	n.must(shopv1.NeedKind_NEED_KIND_PAYMENT, words)
	// An order says that it renews by itself.
	automatic, err := n.q.BillsAutomatically(ctx, n.of)
	if err != nil {
		return err
	}
	held, err := n.q.HeldAfterRestore(ctx, n.of)
	if err != nil {
		return err
	}
	words = ""
	switch {
	case held:
		words = "Innkeeper was put back from a backup. Look at the numbers of your bills first."
	case !automatic:
		words = "You write each bill yourself, also for what renews."
	}
	n.must(shopv1.NeedKind_NEED_KIND_RENEWALS, words)
	return nil
}

func (n *needing) running(ctx context.Context) error {
	emails, err := n.cfg.Emails(ctx, n.q)
	if err != nil {
		return err
	}
	words := ""
	if !emails {
		words = "Innkeeper cannot send emails yet."
	}
	n.must(shopv1.NeedKind_NEED_KIND_EMAIL, words)
	at, words, err := n.shopAt(ctx, n.q, n.of)
	if err != nil {
		return err
	}
	if words == "" {
		words = addressMissing(at)
	}
	n.must(shopv1.NeedKind_NEED_KIND_ADDRESS, words)
	servers, err := n.q.WebServers(ctx)
	if err != nil {
		return err
	}
	words = "There is no server for sites."
	for _, sv := range servers {
		if sv.LastSeenAt != nil && n.now.Sub(*sv.LastSeenAt) < nodes.OnlineWindow {
			words = ""
			break
		}
		words = "No server for sites answers now."
	}
	n.must(shopv1.NeedKind_NEED_KIND_SERVER, words)
	return nil
}

// shopAt is the address of the panel at which the shop of a firm is, or what keeps it from being anywhere: that
// is up to its brands (ADR-0069). With several, it is the first one.
func (s *Service) shopAt(ctx context.Context, q *db.Queries, seller uuid.UUID) (address, missing string, err error) {
	if s.cfg.Brands == nil {
		return s.cfg.PublicURL, "", nil
	}
	all, err := s.cfg.Brands.All(ctx, q)
	if err != nil {
		return "", "", err
	}
	missing = "This firm sells at no brand."
	for _, b := range all {
		if b.Seller != seller || !b.Sells {
			continue
		}
		if b.IsFirst() || b.ShopOpen || b.OfReseller {
			return b.URL, "", nil
		}
		missing = "The shop is closed at the address of " + b.Name + ": open it there, under Brands."
	}
	return "", missing, nil
}

// addressMissing says what is wrong with the panel's address for people who have never been
// here: only a name can have a certificate that their browser knows.
func addressMissing(public string) string {
	u, err := url.Parse(public)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return "The panel has no address with https yet."
	}
	if _, err := netip.ParseAddr(u.Hostname()); err == nil || !strings.Contains(u.Hostname(), ".") {
		return "The panel has no name of its own yet: browsers would warn people of " + u.Host + "."
	}
	return ""
}

func (n *needing) texts(ctx context.Context) error {
	all, err := n.q.ListTerms(ctx, n.of)
	if err != nil {
		return err
	}
	versions, err := n.q.ListTermVersions(ctx, n.of)
	if err != nil {
		return err
	}
	for _, t := range texts {
		words := "You have no text for this yet."
		if i := slices.IndexFunc(all, func(o db.Term) bool { return o.Role == t.role && o.RetiredAt == nil }); i >= 0 {
			words = ""
			// The newest first: what holds is the first one that does.
			holds := slices.IndexFunc(versions, func(v db.ListTermVersionsRow) bool {
				return v.TermsID == all[i].ID && !v.HoldsFrom.After(n.now)
			})
			if holds < 0 {
				words = "“" + all[i].Name + "” does not hold yet."
			} else if len(paper.Languages()) > 1+len(versions[holds].Languages) {
				n.alone = append(n.alone, all[i].Name)
			}
		}
		must := t.role == "terms" || t.role == "privacy"
		if t.role == "withdrawal" || t.role == "provider" {
			must = n.who == nil || withdrawal.Applies(n.who.Country)
		}
		if must {
			n.must(t.kind, words)
		} else {
			n.advise(t.kind, words)
		}
	}
	return nil
}

func (n *needing) advice(ctx context.Context) error {
	words := ""
	if len(n.alone) > 0 {
		const most = 3
		names, more := n.alone, ""
		if len(names) > most {
			names, more = names[:most], fmt.Sprintf(", and %d more", len(n.alone)-most)
		}
		words = "In one language only: " + strings.Join(names, ", ") + more + "."
	}
	n.advise(shopv1.NeedKind_NEED_KIND_LANGUAGES, words)
	below, err := n.q.GetNewSites(ctx, n.of)
	if err != nil && !store.IsNotFound(err) {
		return err
	}
	switch {
	case err != nil:
		words = "Until they have a domain, new sites are at sslip.io, which somebody else runs."
	case !below.LeadsHere:
		words = "*." + below.Domain + " does not lead here yet."
	default:
		words = ""
	}
	n.advise(shopv1.NeedKind_NEED_KIND_SITE_ADDRESSES, words)
	if n.who != nil && n.who.ResellerID != nil {
		return nil // the backups are the host's
	}
	place, err := n.cfg.HasPlace(ctx, n.q)
	if err != nil {
		return err
	}
	words = ""
	if !place {
		words = "Nothing is backed up: there is no place for it."
	}
	n.advise(shopv1.NeedKind_NEED_KIND_BACKUPS, words)
	return nil
}

// ready reports whether all is there that nobody can do without.
func ready(all []*shopv1.Need) bool {
	return !slices.ContainsFunc(all, func(n *shopv1.Need) bool { return !n.GetMet() && !n.GetAdvice() })
}

// ReadShop implements the OrderService.
func (s *Service) ReadShop(ctx context.Context, _ *shopv1.ReadShopRequest) (*shopv1.ReadShopResponse, error) {
	q := s.store.Queries()
	if err := form.Open(ctx, q); err != nil {
		return nil, s.fail(ctx, "read the shop", err)
	}
	all, err := s.needs(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "work out what the shop needs", err)
	}
	seller, err := sellers.AskedID(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "read who sells", err)
	}
	set, err := settings(ctx, q, seller)
	if err != nil {
		return nil, s.fail(ctx, "read the settings of the shop", err)
	}
	host, err := hosts(ctx, q, seller)
	if err != nil {
		return nil, s.fail(ctx, "read whose shop it is", err)
	}
	if host && s.cfg.Hosting != nil && slices.ContainsFunc(all, func(n *shopv1.Need) bool {
		return n.GetKind() == shopv1.NeedKind_NEED_KIND_PRODUCT && n.GetMet()
	}) {
		words, err := s.cfg.Hosting.PrepareForSites(ctx)
		if err != nil {
			s.log.WarnContext(ctx, "could not ask a server whether it is ready for new sites", "error", err)
			words = "The server did not say whether it is ready."
		}
		all = append(all, &shopv1.Need{Kind: shopv1.NeedKind_NEED_KIND_PREPARED, Advice: true, Met: words == "", Missing: words})
	}
	looked, err := q.CountLookedAt(ctx, db.CountLookedAtParams{SellerID: seller, Since: s.now().Add(-countLooked)})
	if err != nil {
		return nil, s.fail(ctx, "count the orders that waited", err)
	}
	at, _, err := s.shopAt(ctx, q, seller)
	if err != nil {
		return nil, s.fail(ctx, "find out where the shop is", err)
	}
	if at != "" {
		at += "/store"
	}
	return &shopv1.ReadShopResponse{
		Needs: all, Ready: ready(all), Settings: set, Url: at, LookedAt: uint32(looked.LookedAt), LookedAtAccepted: uint32(looked.Accepted), //nolint:gosec // counted
	}, nil
}

// hosts reports whether a firm is one of the host's, who looks after the servers.
func hosts(ctx context.Context, q *db.Queries, seller uuid.UUID) (bool, error) {
	f, err := q.GetSellerByID(ctx, seller)
	return err == nil && f.ResellerID == nil, err
}

// countLooked is how far back the page counts the orders that waited for the staff.
const countLooked = 90 * 24 * time.Hour

// looks are which first orders wait for the staff.
var looks = map[string]shopv1.ShopLooks{looksAtSigns: shopv1.ShopLooks_SHOP_LOOKS_SIGNS, looksAtAll: shopv1.ShopLooks_SHOP_LOOKS_ALL, looksAtNone: shopv1.ShopLooks_SHOP_LOOKS_NONE}

func looksOf(m shopv1.ShopLooks) string {
	for name, l := range looks {
		if l == m {
			return name
		}
	}
	return looksAtSigns
}

func settings(ctx context.Context, q *db.Queries, seller uuid.UUID) (*shopv1.ShopSettings, error) {
	set, err := q.GetShopSettings(ctx, seller)
	if err != nil && !store.IsNotFound(err) {
		return nil, err
	}
	return &shopv1.ShopSettings{Open: set.Open, WaitForDebits: set.WaitForDebits, Looks: looks[cmp.Or(set.Looks, looksAtSigns)]}, nil
}

// SetShop implements the OrderService.
func (s *Service) SetShop(ctx context.Context, req *shopv1.SetShopRequest) (*shopv1.SetShopResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	now, want := s.now(), req.GetSettings()
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		seller, err := sellers.Asked(ctx, q)
		if store.IsNotFound(err) {
			return connect.NewError(connect.CodeFailedPrecondition, "say first who sells")
		}
		if err != nil {
			return err
		}
		was, err := settings(ctx, q, seller.ID)
		if err != nil {
			return err
		}
		if want.GetOpen() && !was.GetOpen() {
			if err := sellers.New(ctx, q, seller); err != nil {
				return err
			}
			all, err := s.needs(ctx, q)
			if err != nil {
				return err
			}
			if !ready(all) {
				return connect.NewError(connect.CodeFailedPrecondition, "something is missing that a shop cannot do without: see to it first")
			}
		}
		if err := q.SaveShopSettings(ctx, db.SaveShopSettingsParams{SellerID: seller.ID, Open: want.GetOpen(), WaitForDebits: want.GetWaitForDebits(), Looks: looksOf(want.GetLooks()), Now: now}); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionShopSet, "seller", seller.ID, now, map[string]string{
			"open": strconv.FormatBool(want.GetOpen()), "was_open": strconv.FormatBool(was.GetOpen()), "wait_for_debits": strconv.FormatBool(want.GetWaitForDebits()), "looks": looksOf(want.GetLooks()),
		})
	})
	if err != nil {
		return nil, s.fail(ctx, "set the shop", err)
	}
	return &shopv1.SetShopResponse{Settings: &shopv1.ShopSettings{Open: want.GetOpen(), WaitForDebits: want.GetWaitForDebits(), Looks: looks[looksOf(want.GetLooks())]}}, nil
}

// mostOrders is how many the staff see at once.
const mostOrders = 200

// ListOrders implements the OrderService.
func (s *Service) ListOrders(ctx context.Context, _ *shopv1.ListOrdersRequest) (*shopv1.ListOrdersResponse, error) {
	q := s.store.Queries()
	if err := form.Open(ctx, q); err != nil {
		return nil, s.fail(ctx, "list the orders", err)
	}
	seller, err := sellers.AskedID(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "read who sells", err)
	}
	rows, err := q.ListOrders(ctx, db.ListOrdersParams{SellerID: seller, Most: mostOrders})
	if err != nil {
		return nil, s.fail(ctx, "list the orders", err)
	}
	out := &shopv1.ListOrdersResponse{}
	for _, r := range rows {
		o := &shopv1.Order{
			Id: r.ID.String(), Number: r.Number, State: states[r.State], ProductName: r.ProductName, Name: cmp.Or(r.CustomerName, r.BuyerName), Gross: form.Message(r.Gross, r.Currency),
			Voucher: r.Voucher, Transfer: r.Transfer, Again: r.Again, Trial: !r.Real, Refusal: r.Refusal, Problem: r.Problem, CreatedAt: timestamppb.New(r.CreatedAt), Registers: r.Registers,
		}
		if r.CustomerName != "" {
			o.CustomerId = r.CustomerID.String()
		}
		if r.State == orderAccepted && r.Begins != "" && r.SiteReadyAt == nil {
			o.SiteWaits, o.SiteProblem = true, r.SiteProblem
		}
		if r.InvoiceNumber != "" {
			o.InvoiceId, o.InvoiceNumber = r.InvoiceID.String(), r.InvoiceNumber
		}
		if r.AcceptedAt != nil {
			o.AcceptedAt = timestamppb.New(*r.AcceptedAt)
		}
		if err := reviewed(o, r); err != nil {
			return nil, s.fail(ctx, "list the orders", err)
		}
		out.Orders = append(out.Orders, o)
	}
	return out, nil
}

var moneyBacks = map[string]shopv1.OrderMoney{backDue: shopv1.OrderMoney_ORDER_MONEY_DUE, backDone: shopv1.OrderMoney_ORDER_MONEY_DONE, backFailed: shopv1.OrderMoney_ORDER_MONEY_FAILED}

// reviewed fills in what the staff need to decide about an order, and what became of its money.
func reviewed(m *shopv1.Order, r db.ListOrdersRow) error {
	m.Signs, m.MoneyBack, m.MoneyProblem = r.Signs, moneyBacks[r.MoneyBack], r.MoneyProblem
	if r.ReviewSince != nil {
		m.ReviewSince = timestamppb.New(*r.ReviewSince)
	}
	if r.State != orderReview {
		return nil
	}
	o := db.Order{Buyer: r.Buyer, Ip: r.Ip, CardID: r.CardID}
	buyer, err := buyerOf(o)
	if err != nil {
		return err
	}
	m.Email, m.Address, m.Domain, m.ReviewUntil = buyer.GetEmail(), addressLine(buyer.GetAddress()), r.Domain, timestamppb.New(r.ReviewSince.Add(refuseAfter))
	by := knownBy(o)
	for _, kind := range []shopv1.UnwelcomeKind{shopv1.UnwelcomeKind_UNWELCOME_KIND_EMAIL, shopv1.UnwelcomeKind_UNWELCOME_KIND_CARD, shopv1.UnwelcomeKind_UNWELCOME_KIND_NETWORK, shopv1.UnwelcomeKind_UNWELCOME_KIND_DOMAIN} {
		if by[kind] != "" {
			m.KnownBy = append(m.KnownBy, kind)
		}
	}
	return nil
}
