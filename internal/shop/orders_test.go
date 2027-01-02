// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	brandv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/brand/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/access"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/billing"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/customers"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/identity"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/pay"
	"github.com/yacineoualid/innkeeper/internal/pay/stripe/stripetest"
	"github.com/yacineoualid/innkeeper/internal/resellers"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/tax/ecb"
	"github.com/yacineoualid/innkeeper/internal/tax/vies"
)

// Numbers with which somebody pays, as Stripe has them for tests.
const (
	goodCard   = "4242424242424242"
	emptyCard  = "4000000000009995"
	stolenCard = "4000000000009987"
	goodDebit  = "DE89370400440532013000"
	badDebit   = "DE62370400440532013001"
)

// openShop is a shop that is open, with something to sell, and all that an order goes through.
type openShop struct {
	// at is the brand at whose address strangers are; the first one unless a test says it.
	at brands.Brand
	*harness
	billing *billing.Service
	stripe  *stripetest.Server
	// second is the account of a second firm, if there is one.
	second *stripetest.Server

	mu   sync.Mutex
	jobs []jobs.Event
	sent []mailer.Email
	// sees looks at each email, if a test says so.
	sees func(brand uuid.UUID, m mailer.Email)
	// told is what the staff heard: the subjects, and the whole of the last one.
	told     []string
	lastTold string
	// texts are all of them, with their subjects.
	texts []string
	// theirs is what resellers heard of their sales.
	theirs    []toldTo
	resellers *resellers.Service

	small, yearly string // prices
	// logged is what went wrong, for whoever has to find out why.
	logged bytes.Buffer
	// valid is what the made-up tax office says of a VAT number.
	valid bool
}

// toldTo is what somebody was told.
type toldTo struct {
	to   uuid.UUID
	text string
}

func newShop(t *testing.T) *openShop {
	t.Helper()
	h := newServices(t)
	h.sellsHosting()
	return h
}

// newServices has all that a shop is made of, and nobody who sells yet.
func newServices(t *testing.T) *openShop {
	t.Helper()
	h := &openShop{harness: newHarness(t)}
	clock := func() time.Time { return h.now }
	log := slog.New(slog.NewTextHandler(&h.logged, &slog.HandlerOptions{Level: slog.LevelError}))
	h.stripe, h.second = stripetest.New(clock), stripetest.NewSecond(clock)
	service := httptest.NewServer(stripetest.Both(h.stripe, h.second))
	t.Cleanup(service.Close)
	office := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, `{"valid": %v, "name": "Bakkerij BV", "address": "Broodstraat 1", "requestIdentifier": "WAPI1", "requestDate": %q}`, h.valid, h.now.Format(time.RFC3339))
	}))
	t.Cleanup(office.Close)
	bank := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, `<?xml version="1.0"?><gesmes:Envelope xmlns:gesmes="http://www.gesmes.org/xml/2002-08-01" xmlns="http://www.ecb.int/vocabulary/2002-08-01/eurofxref"><Cube><Cube time="%s"><Cube currency="USD" rate="1.25"/></Cube></Cube></gesmes:Envelope>`, h.now.Format(time.DateOnly))
	}))
	t.Cleanup(bank.Close)
	keyring, err := secrets.NewKeyring(make([]byte, 32))
	h.ok("make a keyring", err)
	publish := func(_ context.Context, _ pgx.Tx, e jobs.Event) error {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.jobs = append(h.jobs, e)
		return nil
	}
	emails := func(context.Context, *db.Queries) (bool, error) { return true, nil }
	send := func(_ context.Context, brand uuid.UUID, m mailer.Email) error {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.sent = append(h.sent, m)
		if h.sees != nil {
			h.sees(brand, m)
		}
		return nil
	}
	stop := func(ctx context.Context, _ pgx.Tx, q *db.Queries, id uuid.UUID, kind suspend.Kind, reason string, by *uuid.UUID, now time.Time) (bool, error) {
		_, err := suspend.Set(ctx, q, id, kind, reason, by, nil, now)
		return true, err
	}
	resell := resellers.New(h.st, resellers.Config{
		Now: clock, Suspend: stop, PublicURL: "https://panel.example.com",
		TakeOver: func(ctx context.Context, tx pgx.Tx, q *db.Queries, org db.Organization, projects []uuid.UUID, brand uuid.UUID, by form.Caller) error {
			return h.billing.TakeOver(ctx, tx, q, org, projects, brand, by)
		},
		Brand: func(ctx context.Context, _ pgx.Tx, q *db.Queries, org db.Organization, to uuid.UUID) (*brandv1.NewPasskeys, error) {
			if err := sellers.Goes(ctx, q, org, to, h.now); err != nil {
				return nil, err
			}
			return nil, q.SetBrandOfCustomer(ctx, db.SetBrandOfCustomerParams{ID: org.ID, BrandID: to})
		},
		Apply: func(context.Context, pgx.Tx, *db.Queries, []uuid.UUID, time.Time) error { return nil },
		Tell: func(_ context.Context, _ pgx.Tx, _ *db.Queries, subject, text string) error {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.told, h.lastTold, h.texts = append(h.told, subject), text, append(h.texts, subject+"\n\n"+text)
			return nil
		},
	}, log)
	h.resellers = resell
	h.sales = sales.New(h.st, sales.Config{Resellers: resell, Now: clock, Access: access.New(h.st, nil), PublicURL: "https://panel.example.com", Publish: publish, Suspend: stop, Renew: func() {}, ProjectChanged: func(context.Context, pgx.Tx, uuid.UUID) error { return nil }, VIES: &vies.Client{URL: office.URL}}, log)
	h.billing = billing.New(h.st, billing.Config{
		Resellers: resell,
		Now:       clock, Keyring: keyring, StripeURL: service.URL, Rates: &ecb.Client{URL: bank.URL}, PublicURL: "https://panel.example.com", Sales: h.sales, Suspend: stop, Publish: publish, Emails: emails, Send: send,
		HasPlace: func(context.Context, *db.Queries) (bool, error) { return true, nil },
		Tell: func(_ context.Context, _ pgx.Tx, _ *db.Queries, subject, text string) (bool, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.told, h.lastTold, h.texts = append(h.told, subject), text, append(h.texts, subject+"\n\n"+text)
			return true, nil
		},
		TellReseller: func(_ context.Context, _ pgx.Tx, _ *db.Queries, reseller uuid.UUID, subject, text string) (bool, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.theirs = append(h.theirs, toldTo{reseller, subject + "\n\n" + text})
			return true, nil
		},
		// Whoever ordered has no account yet.
		TellCustomer: func(context.Context, pgx.Tx, *db.Queries, uuid.UUID, string, string) (bool, error) { return false, nil },
		Ordered:      func(ctx context.Context, p pay.Payment) (bool, error) { return h.s.Ordered(ctx, p) },
		OrderWarned:  func(ctx context.Context, p pay.Payment) (bool, error) { return h.s.Warned(ctx, p) },
		RefundFailed: func(ctx context.Context, ref uuid.UUID, problem string) error {
			return h.s.RefundFailed(ctx, ref, problem)
		},
	}, log)
	people := customers.New(h.st, customers.Config{Now: clock, Events: publisher(publish), Access: access.New(h.st, nil), InvitationURL: identity.InvitationURL(brands.NewBook(h.st, "https://panel.example.com", log)), Emails: emails, ProjectChanged: func(context.Context, pgx.Tx, uuid.UUID) error { return nil }}, log)
	h.relay, h.place = true, true
	h.s = New(h.st, Config{
		Now: clock, PublicURL: "https://panel.example.com", Emails: h.s.cfg.Emails, HasPlace: h.s.cfg.HasPlace, Sales: h.sales, Billing: h.billing, Brands: brands.NewBook(h.st, "https://panel.example.com", log), Customers: people, Publish: publish, Send: send,
		StatusURL: func(context.Context, *db.Queries) (string, error) { return "https://status.example.com/", nil },
	}, log)
	h.s.orders = auth.NewLimiter(1000, time.Second, clock)
	h.one(`INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, facts, last_seen_at) VALUES (gen_random_uuid(), 'n', '{web}', $1, 's', $1, '{}', $1) RETURNING id`, h.now)
	return h
}

func (h *openShop) sellsHosting() {
	h.t.Helper()
	h.sells("DE", nil)
	_, err := h.sales.SaveTaxes(h.ctx, &salesv1.SaveTaxesRequest{Settings: &salesv1.TaxSettings{Status: salesv1.TaxStatus_TAX_STATUS_REGISTERED}})
	h.ok("say how taxes are", err)
	_, err = h.billing.SetAutomaticBilling(h.ctx, &billingv1.SetAutomaticBillingRequest{Automatic: true, LeadDays: 7})
	h.ok("have bills come by themselves", err)
	h.text("Terms of service", salesv1.TermsRole_TERMS_ROLE_TERMS, &salesv1.TermsWords{Language: "de", Name: "AGB", Body: "Seien Sie nett."})
	h.text("Privacy notice", salesv1.TermsRole_TERMS_ROLE_PRIVACY)
	h.text("Withdrawal", salesv1.TermsRole_TERMS_ROLE_WITHDRAWAL, &salesv1.TermsWords{Language: "de", Name: "Widerrufsbelehrung", Body: "# Widerruf\n\n- 14 Tage"})
	h.text("Provider", salesv1.TermsRole_TERMS_ROLE_PROVIDER)
	plan := h.one(`INSERT INTO plans (name, created_at, updated_at) VALUES ('Small', now(), now()) RETURNING id`)
	h.exec(`INSERT INTO plan_limits (plan_id, kind, most) VALUES ($1, 'disk_space', 10737418240)`, plan)
	made, err := h.sales.CreateProduct(h.ctx, &salesv1.CreateProductRequest{
		Kind: salesv1.ProductKind_PRODUCT_KIND_HOSTING,
		Details: &salesv1.ProductDetails{
			Name: "Small hosting", Description: "For one site.\nWith WordPress.", Shelf: salesv1.Shelf_SHELF_ON_SALE, PlanId: plan.String(),
			Words: []*salesv1.ProductWords{{Language: "de", Name: "Kleines Hosting", Description: "Für eine Website."}},
		},
		Prices: []*salesv1.NewPrice{
			{Period: salesv1.Period_PERIOD_MONTH, Amount: euros(650), Setup: euros(900), TaxIncluded: true},
			{Period: salesv1.Period_PERIOD_YEAR, Amount: euros(6500), TaxIncluded: true},
		},
	})
	h.ok("make a product", err)
	for _, p := range made.GetProduct().GetPrices() {
		if p.GetPeriod() == salesv1.Period_PERIOD_MONTH {
			h.small = p.GetId()
		} else {
			h.yearly = p.GetId()
		}
	}
	h.connect(stripetest.RealPublic, stripetest.RealKey)
	h.set(true, false)
}

type publisher func(ctx context.Context, tx pgx.Tx, e jobs.Event) error

func (p publisher) Publish(ctx context.Context, tx pgx.Tx, e jobs.Event) error { return p(ctx, tx, e) }

func euros(n int64) *salesv1.Money { return &salesv1.Money{Units: n, Currency: "EUR"} }

func (h *openShop) connect(public, secret string) {
	h.t.Helper()
	_, err := h.billing.ConnectGateway(h.ctx, &billingv1.ConnectGatewayRequest{Service: "stripe", PublicKey: public, SecretKey: secret})
	h.ok("connect Stripe", err)
}

func (h *openShop) set(open, wait bool) {
	h.t.Helper()
	_, err := h.s.SetShop(h.ctx, &shopv1.SetShopRequest{Settings: &shopv1.ShopSettings{Open: open, WaitForDebits: wait}})
	h.ok("set the shop", err)
}

// stranger is somebody who is not signed in.
func (h *openShop) stranger() context.Context { return brands.With(h.t.Context(), h.at) }

func anna() *salesv1.Buyer {
	return &salesv1.Buyer{Name: "Anna Müller", Email: "anna@example.com", Address: &salesv1.PostalAddress{Lines: []string{"Backstraße 2"}, Postcode: "80331", City: "München", Country: "DE"}}
}

func (h *openShop) ask(price, voucher, language string, buyer *salesv1.Buyer) (*shopv1.QuoteRequest, *shopv1.QuoteResponse) {
	h.t.Helper()
	r := &shopv1.QuoteRequest{PriceId: price, Voucher: voucher, Language: language, Buyer: buyer}
	q, err := h.s.Quote(h.stranger(), r)
	h.ok("ask what it costs", err)
	return r, q
}

// order is what the page sends for what it was told.
func order(r *shopv1.QuoteRequest, q *shopv1.QuoteResponse) *shopv1.PlaceOrderRequest {
	return &shopv1.PlaceOrderRequest{What: r, Gross: q.GetGross(), Facts: q.GetFacts(), Consents: q.GetConsents(), KeepText: q.GetKeepText()}
}

func (h *openShop) places(price, voucher, language string, buyer *salesv1.Buyer) *shopv1.PlaceOrderResponse {
	h.t.Helper()
	res, err := h.s.PlaceOrder(h.stranger(), order(h.ask(price, voucher, language, buyer)))
	h.ok("order", err)
	return res
}

func (h *openShop) row(token string) db.Order {
	h.t.Helper()
	o, err := h.st.Queries().OrderOfToken(h.t.Context(), token)
	h.ok("read the order", err)
	return o
}

func (h *openShop) finish(token string) *shopv1.PlacedOrder {
	h.t.Helper()
	res, err := h.s.FinishOrder(h.stranger(), &shopv1.FinishOrderRequest{Token: token})
	h.ok("finish the order", err)
	return res.GetOrder()
}

func (h *openShop) pays(token, number string) {
	h.t.Helper()
	h.ok("pay", h.stripe.Pay(*h.row(token).PaymentID, number, true))
}

func (h *openShop) state(token, want string) {
	h.t.Helper()
	if got := h.row(token).State; got != want {
		h.t.Fatalf("the order is %s, want %s", got, want)
	}
}

func (h *openShop) count(sql string, args ...any) (n int64) {
	h.t.Helper()
	if err := h.st.Pool().QueryRow(h.t.Context(), sql, args...).Scan(&n); err != nil {
		h.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// owed is what the bill of an order still costs.
func (h *openShop) owed(token string) int64 {
	h.t.Helper()
	return h.count(`SELECT coalesce(sum(amount), 0)::bigint FROM ledger_entries WHERE invoice_id = $1`, h.row(token).InvoiceID)
}

// post sends the emails that are due, as the jobs do, and returns those about orders.
func (h *openShop) post() []mailer.Email {
	h.t.Helper()
	h.mu.Lock()
	due := h.jobs
	h.jobs, h.sent = nil, nil
	h.mu.Unlock()
	for _, e := range due {
		if strings.HasPrefix(e.Type, "shop.") {
			h.ok("write about "+e.Type, h.s.letter(h.t.Context(), e))
		}
	}
	return h.sent
}

func (h *openShop) news() {
	h.t.Helper()
	_, err := h.billing.AskGateway(h.ctx, &billingv1.AskGatewayRequest{})
	h.ok("ask Stripe what is new", err)
}

func (h *openShop) code(what string, err error, want connect.Code, words string) {
	h.t.Helper()
	if connect.CodeOf(err) != want || !strings.Contains(err.Error(), words) {
		h.t.Errorf("%s: %v, want %v with %q", what, err, want, words)
	}
}

func TestShopfront(t *testing.T) {
	h := newShop(t)
	h.hosting("Big hosting", "EUR")
	big := h.one(`SELECT id FROM products WHERE name = 'Big hosting'`)
	_, err := h.sales.SetPrices(h.ctx, &salesv1.SetPricesRequest{ProductId: big.String(), Prices: []*salesv1.NewPrice{{Period: salesv1.Period_PERIOD_MONTH, Amount: euros(1900)}}})
	h.ok("have it cost something without tax", err)
	h.hosting("In dollars", "USD")
	read := func(ctx context.Context, language string) *shopv1.ReadShopfrontResponse {
		t.Helper()
		f, err := h.s.ReadShopfront(ctx, &shopv1.ReadShopfrontRequest{Language: language})
		h.ok("read the shop", err)
		return f
	}
	f := read(h.stranger(), "de")
	if !f.GetOpen() || f.GetStaffOnly() || f.GetHost() != "Ada Hosting" || f.GetCountry() != "DE" || f.GetLanguage() != "de" || len(f.GetGoods()) != 2 {
		t.Fatalf("the shop is %v", f)
	}
	g := f.GetGoods()[0]
	if g.GetName() != "Kleines Hosting" || g.GetDescription() != "Für eine Website." || len(g.GetLimits()) == 0 || len(g.GetOffers()) != 2 {
		t.Errorf("the first is %v", g)
	}
	month, year := g.GetOffers()[0], g.GetOffers()[1]
	if month.GetPeriod() != salesv1.Period_PERIOD_MONTH {
		month, year = year, month
	}
	if month.GetEach().GetUnits() != 650 || month.GetFee().GetUnits() != 900 || month.GetByTheMonth() != nil || year.GetEach().GetUnits() != 6500 || year.GetByTheMonth().GetUnits() != 542 || year.GetFee() != nil {
		t.Errorf("it costs %v, and %v", month, year)
	}
	if !month.GetTaxed() || !f.GetFoot().GetShop() || f.GetFoot().GetHost() != "Ada Hosting" || !f.GetFoot().GetCancel() {
		t.Errorf("it does not say that tax is in it, or the foot is wrong: %v, %v", month, f.GetFoot())
	}
	if big := f.GetGoods()[1]; big.GetName() != "Big hosting" || big.GetOffers()[0].GetEach().GetUnits() != 2261 {
		t.Errorf("one whose price is without tax is %v", big)
	}
	var names []string
	for _, x := range f.GetFoot().GetTexts() {
		names = append(names, x.GetName())
	}
	if got := strings.Join(names, ", "); got != "Privacy notice, Provider, AGB, Widerrufsbelehrung" {
		t.Errorf("the texts are %s", got)
	}
	text, err := h.s.ReadShopText(h.stranger(), &shopv1.ReadShopTextRequest{VersionId: f.GetFoot().GetTexts()[2].GetVersionId(), Language: "de"})
	h.ok("read the terms", err)
	if text.GetBody() != "Seien Sie nett." || text.GetLanguage() != "de" || text.GetNumber() != 1 {
		t.Errorf("the terms say %v", text)
	}
	_, err = h.s.ReadShopText(h.stranger(), &shopv1.ReadShopTextRequest{VersionId: uuid.NewString(), Language: "de"})
	h.code("a text that is not there", err, connect.CodeNotFound, "diesen Text gibt es nicht")

	// Help pages and news are there whether the shop is open or not.
	if f := read(h.stranger(), "de").GetFoot(); f.GetHelpPages() || f.GetNews() {
		t.Errorf("there are none yet, and it says %v and %v", f.GetHelpPages(), f.GetNews())
	}
	h.exec(`INSERT INTO help_pages (slug, language, subject, title, body, customers_only, published_at, changed_at) VALUES ('a', 'en', 'sites', 't', 'b', false, now(), now())`)
	h.exec(`INSERT INTO news (readers, shown_from, created_at, changed_at) VALUES ('everybody', $1, now(), now())`, h.now)
	if f := read(h.stranger(), "de").GetFoot(); !f.GetHelpPages() || !f.GetNews() {
		t.Errorf("there are some, and it says %v and %v", f.GetHelpPages(), f.GetNews())
	}

	// Closed: nobody but the staff who may sell sees anything.
	h.set(false, false)
	if f := read(h.stranger(), ""); f.GetOpen() || len(f.GetGoods()) > 0 || f.GetNightlyCopies() || f.GetHost() != "Ada Hosting" {
		t.Errorf("a closed shop shows %v", f)
	}
	// The host's texts hold as before, and are for everybody: the page to sign in leads to them, too.
	foot := read(h.stranger(), "de").GetFoot()
	if !foot.GetHelpPages() || !foot.GetNews() || foot.GetShop() || foot.GetDomains() || len(foot.GetTexts()) != 4 {
		t.Errorf("a closed shop has at its foot %v", foot)
	}
	_, err = h.s.ReadShopText(h.stranger(), &shopv1.ReadShopTextRequest{VersionId: foot.GetTexts()[0].GetVersionId(), Language: "de"})
	h.ok("read a text while the shop is closed", err)
	alone, err := h.s.ReadFoot(h.stranger(), &shopv1.ReadFootRequest{Language: "de"})
	h.ok("read the foot alone", err)
	if !proto.Equal(alone.GetFoot(), foot) {
		t.Errorf("alone, it is %v, and not %v", alone.GetFoot(), foot)
	}
	support := auth.WithPrincipal(t.Context(), &auth.Principal{UserID: uuid.New(), Role: auth.RoleSupport})
	if f := read(support, ""); f.GetOpen() {
		t.Errorf("support sees %v", f)
	}
	if f := read(h.ctx, ""); !f.GetOpen() || !f.GetStaffOnly() || len(f.GetGoods()) != 2 {
		t.Errorf("the staff see %v", f)
	}
	_, err = h.s.Quote(h.stranger(), &shopv1.QuoteRequest{PriceId: h.small, Language: "de"})
	h.code("ask in a closed shop", err, connect.CodeFailedPrecondition, "dieser Shop ist geschlossen")
	_, err = h.s.PlaceOrder(h.stranger(), &shopv1.PlaceOrderRequest{What: &shopv1.QuoteRequest{PriceId: h.small}})
	h.code("order in a closed shop", err, connect.CodeFailedPrecondition, "this shop is closed")
}

func TestShopOpensOnlyWithAll(t *testing.T) {
	h := newShop(t)
	h.set(false, false)
	h.relay = false
	_, err := h.s.SetShop(h.ctx, &shopv1.SetShopRequest{Settings: &shopv1.ShopSettings{Open: true}})
	h.code("open it without emails", err, connect.CodeFailedPrecondition, "something is missing")
	h.relay = true
	h.set(true, false)
	// What breaks later does not close it, and does not keep it from being set.
	h.relay = false
	h.set(true, true)
	res, err := h.s.ReadShop(h.ctx, &shopv1.ReadShopRequest{})
	h.ok("read the shop", err)
	if !res.GetSettings().GetOpen() || !res.GetSettings().GetWaitForDebits() || res.GetReady() || res.GetUrl() != "https://panel.example.com/store" {
		t.Errorf("the shop is %v", res)
	}
}

// TestQuote has the words above the button: they are what the law looks at.
func TestQuote(t *testing.T) {
	h := newShop(t)
	_, err := h.sales.CreateVoucher(h.ctx, &salesv1.CreateVoucherRequest{Voucher: &salesv1.Voucher{Code: "half", Kind: salesv1.VoucherKind_VOUCHER_KIND_PERCENT, Percent: 5000, Periods: 3}})
	h.ok("make a voucher", err)
	_, err = h.sales.CreateVoucher(h.ctx, &salesv1.CreateVoucherRequest{Voucher: &salesv1.Voucher{Code: "friend", Kind: salesv1.VoucherKind_VOUCHER_KIND_PERCENT, Percent: 2000}})
	h.ok("make another one", err)
	swiss := &salesv1.Buyer{Address: &salesv1.PostalAddress{Country: "CH"}}
	firm := &salesv1.Buyer{Firm: true, Address: &salesv1.PostalAddress{Country: "DE"}}
	terms, termsDE := "I agree to: Terms of service.", "Ich stimme zu: AGB."
	for name, tc := range map[string]struct {
		price, voucher, language string
		buyer                    *salesv1.Buyer
		gross                    int64
		facts, consents          []string
	}{
		"a month": {h.small, "", "en", nil, 1550, []string{
			"Small hosting: For one site. With WordPress.", "Price: €6.50 a month, with 19% VAT.", "Once at the beginning: €9.00.", "To pay now: €15.50, for 4 January 2027 to 3 February 2027.",
			"It renews by itself each month, until you end it.", "You can end it whenever you like, to the end of the month that is paid for.",
		}, []string{terms, wordsIn("en").begin}},
		"a year, in German": {h.yearly, "", "de", anna(), 6500, []string{
			"Kleines Hosting: Für eine Website.", "Preis: 65,00 € im Jahr, inklusive 19 % Umsatzsteuer.", "Das sind 5,42 € im Monat.", "Jetzt zu bezahlen: 65,00 €, für die Zeit vom 4. Januar 2027 bis zum 3. Januar 2028.",
			"Der Vertrag verlängert sich von selbst jedes Jahr, bis Sie ihn kündigen.", "Die Mindestlaufzeit beträgt ein Jahr. Danach können Sie jederzeit mit einer Frist von einem Monat kündigen.",
		}, []string{termsDE, wordsIn("de").begin}},
		"with a voucher for some months": {h.small, "half", "en", nil, 1225, []string{
			"Small hosting: For one site. With WordPress.", "Price: €3.25 a month for the first 3 months, with the voucher HALF, and then €6.50 a month, with 19% VAT.", "Once at the beginning: €9.00.",
			"To pay now: €12.25, for 4 January 2027 to 3 February 2027.", "It renews by itself each month, until you end it.", "You can end it whenever you like, to the end of the month that is paid for.",
		}, []string{terms, wordsIn("en").begin}},
		"with a voucher for good, for a firm": {h.yearly, "friend", "en", firm, 5200, []string{
			"Small hosting: For one site. With WordPress.", "Price: €52.00 a year as long as you have it, with the voucher FRIEND. Without it: €65.00 a year, with 19% VAT.", "That is €4.33 a month.",
			"To pay now: €52.00, for 4 January 2027 to 3 January 2028.", "It renews by itself each year, until you end it.", "You can end it whenever you like, to the end of the time that is paid for.",
		}, []string{terms}},
		"in Switzerland": {h.yearly, "", "en", swiss, 5462, []string{
			"Small hosting: For one site. With WordPress.", "Price: €54.62 a year, without tax: Not subject to VAT here: the place of supply is where the customer is.", "That is €4.55 a month.",
			"To pay now: €54.62, for 4 January 2027 to 3 January 2028.", "It renews by itself each year, until you end it.", "You take it for a year at least. After that, you can end it whenever you like, with a month's notice.",
		}, []string{terms}},
	} {
		_, q := h.ask(tc.price, tc.voucher, tc.language, tc.buyer)
		if q.GetGross().GetUnits() != tc.gross {
			t.Errorf("%s: it costs %v, want %d", name, q.GetGross(), tc.gross)
		}
		if !slices.Equal(q.GetFacts(), tc.facts) {
			t.Errorf("%s: it says\n%s\nwant\n%s", name, strings.Join(q.GetFacts(), "\n"), strings.Join(tc.facts, "\n"))
		}
		var ticks []string
		for _, c := range q.GetConsents() {
			ticks = append(ticks, c.GetText())
		}
		if !slices.Equal(ticks, tc.consents) {
			t.Errorf("%s: they tick %q, want %q", name, ticks, tc.consents)
		}
		withdrawal := slices.ContainsFunc(q.GetTexts(), func(x *shopv1.ShopText) bool { return x.GetRole() == salesv1.TermsRole_TERMS_ROLE_WITHDRAWAL })
		if withdrawal == tc.buyer.GetFirm() {
			t.Errorf("%s: the texts are %v", name, q.GetTexts())
		}
		if want := map[string]string{"en": "Order with obligation to pay", "de": "Zahlungspflichtig bestellen"}[tc.language]; q.GetButton() != want || !q.GetTransfer() || q.GetCheckout().GetAmount() != tc.gross || q.GetTrial() {
			t.Errorf("%s: %v", name, q)
		}
	}
	_, q := h.ask(h.small, "nothing-like-it", "de", nil)
	if q.GetVoucherProblem() != "diesen Gutschein gibt es nicht" || q.GetGross().GetUnits() != 1550 || q.GetVoucher() != "" {
		t.Errorf("with a voucher that nobody made: %v", q)
	}
	for _, price := range []string{"", uuid.NewString()} {
		_, err := h.s.Quote(h.stranger(), &shopv1.QuoteRequest{PriceId: price})
		h.code("something that is not sold", err, connect.CodeFailedPrecondition, "not on sale any more")
	}
	h.exec(`UPDATE products SET shelf = 'on_request'`)
	_, err = h.s.Quote(h.stranger(), &shopv1.QuoteRequest{PriceId: h.small})
	h.code("something on request", err, connect.CodeFailedPrecondition, "not on sale any more")
}

// TestOrder goes from the click to the customer: nothing is in the books before the payment,
// and all of it is after.
func TestOrder(t *testing.T) {
	h := newShop(t)
	res := h.places(h.small, "", "de", anna())
	if res.GetForBrowser() == "" || res.GetToken() == "" {
		t.Fatalf("ordered: %v", res)
	}
	o := h.row(res.GetToken())
	if n := h.count(`SELECT count(*) FROM organizations WHERE kind = 'customer'`) + h.count(`SELECT count(*) FROM invoices`) + h.count(`SELECT count(*) FROM payment_attempts`) + h.count(`SELECT count(*) FROM subscriptions`); n != 0 || o.State != orderOpen {
		t.Errorf("before the payment, there are %d things of an order that is %s", n, o.State)
	}
	if p := h.finish(res.GetToken()); p.GetState() != shopv1.OrderState_ORDER_STATE_OPEN || p.GetProductName() != "Kleines Hosting" || p.GetGross().GetUnits() != 1550 || p.GetHost() != "Ada Hosting" {
		t.Errorf("before the payment it is %v", p)
	}
	h.now = h.now.Add(2 * time.Minute)
	h.pays(res.GetToken(), goodCard)
	for range 2 {
		if p := h.finish(res.GetToken()); p.GetState() != shopv1.OrderState_ORDER_STATE_ACCEPTED {
			t.Fatalf("after the payment it is %v", p)
		}
	}
	for what, sql := range map[string]string{
		"customers":     `SELECT count(*) FROM organizations WHERE kind = 'customer' AND name = 'Anna Müller' AND id = $1`,
		"buyers":        `SELECT count(*) FROM buyers WHERE customer_id = $1 AND name = 'Anna Müller' AND email = 'anna@example.com' AND city = 'München' AND language = 'de'`,
		"agreements":    `SELECT count(*) FROM agreements WHERE customer_id = $1 AND user_email = 'anna@example.com' AND agreed_at = '2027-01-04 10:00Z'`,
		"subscriptions": `SELECT count(*) FROM subscriptions WHERE customer_id = $1 AND billed_to = '2027-02-03' AND NOT fresh`,
		"bills":         `SELECT count(*) FROM invoices WHERE customer_id = $1 AND number IS NOT NULL AND gross = 1550 AND language = 'de'`,
		"payments":      `SELECT count(*) FROM payment_attempts WHERE customer_id = $1 AND state = 'paid' AND movement_id IS NOT NULL`,
		"ways to pay":   `SELECT count(*) FROM ways_to_pay WHERE customer_id = $1 AND removed_at IS NULL AND agreed_text <> ''`,
		"invitations":   `SELECT count(*) FROM invitations WHERE organization_id = $1 AND email = 'anna@example.com' AND role = 'owner'`,
	} {
		if n := h.count(sql, o.CustomerID); n != 1 {
			t.Errorf("there are %d %s", n, what)
		}
	}
	if n := h.owed(res.GetToken()); n != 0 {
		t.Errorf("%d are still owed", n)
	}
	if n := h.count(`SELECT count(*) FROM audit_events WHERE action IN ('shop.order_accepted', 'customers.created', 'sales.subscription_started', 'billing.invoice_issued')`); n != 4 {
		t.Errorf("the audit log has %d events", n)
	}

	sent := h.post()
	if len(sent) != 1 || sent[0].To != "anna@example.com" || sent[0].From != "Ada Hosting" || sent[0].ReplyTo != "hello@example.com" || sent[0].Subject != "Ihre Bestellung "+o.Number+" bei Ada Hosting" {
		t.Fatalf("sent %v", sent)
	}
	for _, words := range append(slices.Clone(o.Facts), wordsIn("de").begin, "Ich stimme zu: AGB.", o.KeepText, "https://panel.example.com/store/done/"+res.GetToken(), "Bis zum 18. Januar 2027 können Sie die Bestellung widerrufen", "https://panel.example.com/withdraw?language=de&order="+o.Number) {
		if !strings.Contains(sent[0].Text, words) {
			t.Errorf("the email does not say %q:\n%s", words, sent[0].Text)
		}
	}
	var files []string
	for _, f := range sent[0].Files {
		files = append(files, f.Name)
		if f.Type != "application/pdf" || !strings.HasPrefix(string(f.Data), "%PDF") {
			t.Errorf("%s is %s", f.Name, f.Type)
		}
	}
	if got := strings.Join(files, " "); got != "AGB.pdf Privacy-notice.pdf Widerrufsbelehrung.pdf" {
		t.Errorf("attached are %s", got)
	}
	h.jobs = []jobs.Event{{Type: eventAccepted, Subject: o.ID.String()}}
	if again := h.post(); len(again) != 0 {
		t.Errorf("it is confirmed twice: %v", again)
	}
	list, err := h.s.ListOrders(h.ctx, &shopv1.ListOrdersRequest{})
	h.ok("list the orders", err)
	if l := list.GetOrders(); len(l) != 1 || l[0].GetName() != "Anna Müller" || l[0].GetInvoiceNumber() == "" || l[0].GetCustomerId() != o.CustomerID.String() || l[0].GetTransfer() || l[0].GetTrial() {
		t.Errorf("the staff see %v", l)
	}
	// It goes on like all others: the next bill comes by itself.
	h.now = h.now.AddDate(0, 1, 0)
	if _, err := h.billing.BillNow(h.ctx, &billingv1.BillNowRequest{CustomerId: o.CustomerID.String()}); err != nil {
		t.Errorf("bill the next month: %v", err)
	}
	if n := h.count(`SELECT gross FROM invoices WHERE customer_id = $1 ORDER BY issued_at DESC LIMIT 1`, o.CustomerID); n != 650 {
		t.Errorf("the next bill is over %d", n)
	}
}

// TestManyAtOnce: the page, the run that asks what is new and an impatient person come at the
// same moment. There is one customer and one bill.
func TestManyAtOnce(t *testing.T) {
	h := newShop(t)
	token := h.places(h.small, "", "en", anna()).GetToken()
	h.pays(token, goodCard)
	var all sync.WaitGroup
	for i := range 12 {
		all.Go(func() {
			if i%4 == 0 {
				if _, err := h.billing.AskGateway(h.ctx, &billingv1.AskGatewayRequest{}); err != nil {
					t.Errorf("ask what is new: %v", err)
				}
				return
			}
			if res, err := h.s.FinishOrder(h.stranger(), &shopv1.FinishOrderRequest{Token: token}); err != nil || res.GetOrder().GetState() != shopv1.OrderState_ORDER_STATE_ACCEPTED {
				t.Errorf("finish it: %v, %v", res, err)
			}
		})
	}
	all.Wait()
	h.state(token, orderAccepted)
	if c, i, m := h.count(`SELECT count(*) FROM organizations WHERE kind = 'customer'`), h.count(`SELECT count(*) FROM invoices`), h.count(`SELECT count(*) FROM ledger_movements WHERE kind = 'received'`); c != 1 || i != 1 || m != 1 || h.owed(token) != 0 {
		t.Errorf("there are %d customers, %d bills and %d payments, and %d are owed", c, i, m, h.owed(token))
	}
}

// TestNobodyComesBack: they pay, and close the page. The order is accepted all the same.
func TestNobodyComesBack(t *testing.T) {
	h := newShop(t)
	token := h.places(h.small, "", "en", anna()).GetToken()
	h.news()
	h.state(token, orderOpen)
	h.pays(token, goodCard)
	h.now = h.now.Add(time.Minute)
	h.news()
	h.state(token, orderAccepted)
	if h.owed(token) != 0 {
		t.Errorf("%d are owed", h.owed(token))
	}
}

// TestLineCutAfterwards: the order became a customer, and then the computer was turned off. The
// books find the payment themselves.
func TestLineCutAfterwards(t *testing.T) {
	h := newShop(t)
	token := h.places(h.small, "", "en", anna()).GetToken()
	h.pays(token, goodCard)
	o := h.row(token)
	payment, err := h.billing.LookAtOrder(t.Context(), *o.ServiceID, *o.PaymentID)
	h.ok("look at the payment", err)
	h.ok("accept it, and no more", h.billing.Asking(t.Context(), func(ctx context.Context, tx pgx.Tx, q *db.Queries) error { return h.s.become(ctx, tx, q, o, &payment) }))
	if h.owed(token) != 1550 {
		t.Fatalf("%d are owed", h.owed(token))
	}
	h.now = h.now.Add(time.Minute)
	h.news()
	if h.owed(token) != 0 || h.count(`SELECT count(*) FROM ways_to_pay`) != 1 {
		t.Errorf("%d are still owed", h.owed(token))
	}
}

func TestDeclined(t *testing.T) {
	h := newShop(t)
	token := h.places(h.small, "", "en", anna()).GetToken()
	if err := h.stripe.Pay(*h.row(token).PaymentID, emptyCard, true); err == nil {
		t.Fatal("an empty card was taken")
	}
	if p := h.finish(token); p.GetState() != shopv1.OrderState_ORDER_STATE_OPEN || p.GetRefusal() == "" {
		t.Errorf("after an empty card: %v", p)
	}
	h.pays(token, goodCard)
	if p := h.finish(token); p.GetState() != shopv1.OrderState_ORDER_STATE_ACCEPTED || p.GetRefusal() != "" {
		t.Errorf("after a good one: %v", p)
	}
}

// TestDebit: one that is on its way counts as paid, unless the host waits.
func TestDebit(t *testing.T) {
	h := newShop(t)
	token := h.places(h.small, "", "en", anna()).GetToken()
	h.pays(token, goodDebit)
	h.finish(token)
	h.state(token, orderAccepted)
	if h.owed(token) != 1550 || h.count(`SELECT count(*) FROM payment_attempts WHERE state = 'moving'`) != 1 {
		t.Errorf("%d are owed", h.owed(token))
	}
	h.stripe.Arrive(*h.row(token).PaymentID)
	h.now = h.now.Add(time.Minute)
	h.news()
	if h.owed(token) != 0 {
		t.Errorf("once the money is there, %d are owed", h.owed(token))
	}

	h.set(true, true)
	b := anna()
	b.Name, b.Email = "Bert", "bert@example.com"
	waits := h.places(h.small, "", "en", b).GetToken()
	h.pays(waits, goodDebit)
	if p := h.finish(waits); p.GetState() != shopv1.OrderState_ORDER_STATE_MOVING {
		t.Errorf("the host waits, and it is %v", p)
	}
	h.now = h.now.Add(5 * 24 * time.Hour)
	h.ok("look after the orders", h.s.Tend(t.Context()))
	h.state(waits, orderMoving)
	h.stripe.Arrive(*h.row(waits).PaymentID)
	h.now = h.now.Add(7 * time.Hour)
	h.ok("look after the orders", h.s.Tend(t.Context()))
	h.state(waits, orderAccepted)
	if h.owed(waits) != 0 {
		t.Errorf("%d are owed", h.owed(waits))
	}

	b.Name, b.Email = "Carl", "carl@example.com"
	bad := h.places(h.small, "", "en", b).GetToken()
	h.pays(bad, badDebit)
	h.finish(bad)
	h.state(bad, orderMoving)
	h.stripe.Arrive(*h.row(bad).PaymentID)
	h.post()
	if p := h.finish(bad); p.GetState() != shopv1.OrderState_ORDER_STATE_DROPPED {
		t.Errorf("a debit that came back leaves %v", p)
	}
	if sent := h.post(); len(sent) != 1 || sent[0].To != "carl@example.com" || !strings.Contains(sent[0].Text, "nothing was ordered") {
		t.Errorf("sent %v", sent)
	}
	if n := h.count(`SELECT count(*) FROM organizations WHERE name = 'Carl'`); n != 0 || string(h.row(bad).Buyer) != "{}" {
		t.Errorf("there are %d customers of them, and the order has %s", n, h.row(bad).Buyer)
	}
}

// TestWhatThePageShows: something else than what it shows is not ordered.
func TestWhatThePageShows(t *testing.T) {
	h := newShop(t)
	r, q := h.ask(h.small, "", "de", anna())
	for name, tc := range map[string]struct {
		change func(*shopv1.PlaceOrderRequest)
		code   connect.Code
		words  string
	}{
		"another sum": {func(p *shopv1.PlaceOrderRequest) { p.Gross = euros(1) }, connect.CodeAborted, "hat sich etwas geändert"},
		"no sum":      {func(p *shopv1.PlaceOrderRequest) { p.Gross = nil }, connect.CodeAborted, "hat sich etwas geändert"},
		"other facts": {func(p *shopv1.PlaceOrderRequest) { p.Facts = p.GetFacts()[1:] }, connect.CodeAborted, "hat sich etwas geändert"},
		"no tick":     {func(p *shopv1.PlaceOrderRequest) { p.Consents = p.GetConsents()[:1] }, connect.CodeInvalidArgument, "alle Häkchen"},
		"other words": {func(p *shopv1.PlaceOrderRequest) {
			p.Consents = []*shopv1.Consent{{Kind: 1, Text: "Ich nicht."}, p.GetConsents()[1]}
		}, connect.CodeAborted, "hat sich etwas geändert"},
		"another agreement":          {func(p *shopv1.PlaceOrderRequest) { p.KeepText = "" }, connect.CodeAborted, "hat sich etwas geändert"},
		"no email":                   {func(p *shopv1.PlaceOrderRequest) { p.What.Buyer.Email = "" }, connect.CodeInvalidArgument, "E-Mail-Adresse"},
		"no street":                  {func(p *shopv1.PlaceOrderRequest) { p.What.Buyer.Address.Lines = nil }, connect.CodeInvalidArgument, "street"},
		"no name":                    {func(p *shopv1.PlaceOrderRequest) { p.What.Buyer.Name = " " }, connect.CodeInvalidArgument, "your name"},
		"a voucher that nobody made": {func(p *shopv1.PlaceOrderRequest) { p.What.Voucher = "GIFT" }, connect.CodeAborted, "hat sich etwas geändert"},
	} {
		p := order(&shopv1.QuoteRequest{PriceId: r.GetPriceId(), Language: "de", Buyer: anna()}, q)
		tc.change(p)
		_, err := h.s.PlaceOrder(h.stranger(), p)
		h.code(name, err, tc.code, tc.words)
	}
	// The host raises the price while somebody looks at the page.
	h.exec(`UPDATE product_prices SET ended_at = now() WHERE id = $1`, h.small)
	_, err := h.s.PlaceOrder(h.stranger(), order(r, q))
	h.code("a price that is not offered any more", err, connect.CodeFailedPrecondition, "nicht mehr verkauft")
	if n := h.count(`SELECT count(*) FROM orders`); n != 0 {
		t.Errorf("there are %d orders", n)
	}
}

// TestChangeOfMind: the page orders again after somebody changed something, or clicks twice.
func TestChangeOfMind(t *testing.T) {
	h := newShop(t)
	first := h.places(h.small, "", "en", anna())
	again := func(price string, buyer *salesv1.Buyer, token string) *shopv1.PlaceOrderResponse {
		t.Helper()
		r, q := h.ask(price, "", "en", buyer)
		p := order(r, q)
		p.Token = token
		res, err := h.s.PlaceOrder(h.stranger(), p)
		h.ok("order again", err)
		return res
	}
	if same := again(h.small, anna(), first.GetToken()); same.GetToken() != first.GetToken() || same.GetForBrowser() != first.GetForBrowser() || len(h.stripe.Payments()) != 1 {
		t.Errorf("the same once more is %v, with %d payments", same, len(h.stripe.Payments()))
	}
	other := again(h.yearly, anna(), first.GetToken())
	if other.GetToken() == first.GetToken() {
		t.Fatal("another price is the same order")
	}
	h.state(first.GetToken(), orderDropped)
	if err := h.stripe.Pay(*h.row(first.GetToken()).PaymentID, goodCard, true); err == nil {
		t.Error("the first one can still be paid")
	}
	// In another window, the yearly one was paid meanwhile.
	h.pays(other.GetToken(), goodCard)
	b := anna()
	b.Name = "Anna Meier"
	if paid := again(h.small, b, other.GetToken()); paid.GetToken() != other.GetToken() || paid.GetForBrowser() != "" {
		t.Errorf("after it was paid: %v", paid)
	}
	h.state(other.GetToken(), orderAccepted)
	if n := h.count(`SELECT count(*) FROM organizations WHERE kind = 'customer'`); n != 1 {
		t.Errorf("there are %d customers", n)
	}
}

// TestVoucherInTheShop: it is kept for whoever is about to pay, and what was promised holds.
func TestVoucherInTheShop(t *testing.T) {
	h := newShop(t)
	make := func(v *salesv1.Voucher) string {
		t.Helper()
		res, err := h.sales.CreateVoucher(h.ctx, &salesv1.CreateVoucherRequest{Voucher: v})
		h.ok("make a voucher", err)
		return res.GetVoucher().GetId()
	}
	id := make(&salesv1.Voucher{Code: "two", Kind: salesv1.VoucherKind_VOUCHER_KIND_PERCENT, Percent: 5000, Periods: 1, MostUses: 2})
	who := func(n int) *salesv1.Buyer {
		b := anna()
		b.Email = fmt.Sprintf("anna%d@example.com", n)
		return b
	}
	var orders []*shopv1.PlaceOrderRequest
	for i := range 8 {
		orders = append(orders, order(h.ask(h.small, "two", "en", who(i))))
	}
	var all sync.WaitGroup
	tokens := places(8)
	for _, o := range orders {
		all.Go(func() {
			if res, err := h.s.PlaceOrder(h.stranger(), o); err == nil {
				tokens <- res.GetToken()
			}
		})
	}
	all.Wait()
	close(tokens)
	var got []string
	for token := range tokens {
		got = append(got, token)
	}
	if len(got) != 2 {
		t.Fatalf("%d of 8 got a voucher for two", len(got))
	}
	if _, q := h.ask(h.small, "two", "en", nil); q.GetVoucherProblem() != "this voucher was used as often as it can be" {
		t.Errorf("the ninth hears %q", q.GetVoucherProblem())
	}
	// Nobody paid within the hour: others can have it. Who pays then has it all the same.
	h.now = h.now.Add(61 * time.Minute)
	_, err := h.sales.StopVoucher(h.ctx, &salesv1.StopVoucherRequest{Id: id})
	h.ok("stop the voucher", err)
	h.pays(got[0], goodCard)
	h.finish(got[0])
	h.state(got[0], orderAccepted)
	if n := h.count(`SELECT gross FROM invoices`); n != 1225 {
		t.Errorf("the bill is over %d", n)
	}
	if n := h.count(`SELECT uses FROM vouchers WHERE code = 'TWO'`); n != 1 {
		t.Errorf("it was used %d times", n)
	}

	make(&salesv1.Voucher{Code: "welcome", Kind: salesv1.VoucherKind_VOUCHER_KIND_NO_FEE, NewOnly: true})
	b, err := buyerOf(h.row(got[0]))
	h.ok("read who ordered", err)
	if _, q := h.ask(h.small, "welcome", "en", b); q.GetVoucherProblem() != "this voucher is for new customers" {
		t.Errorf("a customer hears %q", q.GetVoucherProblem())
	}
	if _, q := h.ask(h.small, "welcome", "en", who(99)); q.GetVoucherProblem() != "" || q.GetGross().GetUnits() != 650 {
		t.Errorf("a new one pays %v, and hears %q", q.GetGross(), q.GetVoucherProblem())
	}

	// Whoever tries code after code hears nothing any more, also of one that is there.
	for i := range 10 {
		h.ask(h.small, fmt.Sprintf("GUESS-%d", i), "en", nil)
	}
	if _, q := h.ask(h.small, "welcome", "en", nil); q.GetVoucherProblem() != wordsIn("en").manyCodes || q.GetVoucher() != "" {
		t.Errorf("after ten tries: %v", q)
	}
}

func places(n int) chan string { return make(chan string, n) }

// TestTransfer: whoever pays by transfer is a customer at once, and the order lapses if no
// money comes.
func TestTransfer(t *testing.T) {
	h := newShop(t)
	place := func(name string) string {
		t.Helper()
		b := anna()
		b.Name, b.Email = name, strings.ToLower(name)+"@example.com"
		r, q := h.ask(h.yearly, "", "en", b)
		p := order(r, q)
		p.Transfer, p.KeepText = true, ""
		res, err := h.s.PlaceOrder(h.stranger(), p)
		h.ok("order", err)
		if res.GetForBrowser() != "" {
			t.Errorf("there is something to pay in the browser: %v", res)
		}
		return res.GetToken()
	}
	paid := place("Paul")
	p := h.finish(paid)
	if p.GetState() != shopv1.OrderState_ORDER_STATE_WAITING || p.GetBank().GetNumber() == "" || p.GetReference() == "" || p.GetInvoiceNumber() == "" || p.GetCode() == nil || p.GetPayBy().AsTime() != h.now.Add(14*24*time.Hour) {
		t.Errorf("they see %v", p)
	}
	if h.owed(paid) != 6500 || len(h.stripe.Payments()) != 0 {
		t.Errorf("%d are owed", h.owed(paid))
	}
	if sent := h.post(); len(sent) != 1 || !strings.Contains(sent[0].Text, "Please send it by 18 January 2027") {
		t.Errorf("sent %v", sent)
	}
	taken, never := place("Tina"), place("Nora")
	h.post()
	h.ok("look after the orders", h.s.Tend(t.Context()))
	h.state(paid, orderWaiting)
	o := h.row(paid)
	invoice := o.InvoiceID.String()
	// What they ordered cannot become something else before it is paid: the order would end what
	// it was, and what it became would go on.
	change := &billingv1.ChangeSubscriptionRequest{CustomerId: o.CustomerID.String(), SubscriptionId: o.SubscriptionID.String(), PriceId: h.small}
	if _, err := h.billing.ChangeSubscription(h.ctx, change); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "waits for its transfer") {
		t.Errorf("changed before the transfer: %v", err)
	}
	_, err := h.billing.RecordPayment(h.ctx, &billingv1.RecordPaymentRequest{CustomerId: o.CustomerID.String(), Amount: euros(6500), Method: billingv1.PaymentMethod_PAYMENT_METHOD_TRANSFER, InvoiceId: invoice, Key: uuid.NewString()})
	h.ok("book the transfer", err)
	_, err = h.billing.CreditInvoice(h.ctx, &billingv1.CreditInvoiceRequest{CustomerId: h.row(taken).CustomerID.String(), InvoiceId: h.row(taken).InvoiceID.String(), Reason: "They asked for it."})
	h.ok("take a bill back", err)
	h.now = h.now.Add(13 * 24 * time.Hour)
	h.ok("look after the orders", h.s.Tend(t.Context()))
	h.state(paid, orderAccepted)
	h.state(taken, orderLapsed)
	h.state(never, orderWaiting)
	if sent := h.post(); len(sent) != 1 || sent[0].To != "paul@example.com" || !strings.Contains(sent[0].Text, "your transfer is here") {
		t.Errorf("sent %v", sent)
	}
	h.now = h.now.Add(25 * time.Hour)
	for range 2 {
		h.ok("look after the orders", h.s.Tend(t.Context()))
	}
	h.state(never, orderLapsed)
	if n := h.count(`SELECT count(*) FROM income_ends WHERE how = 'unpaid'`); n == 0 || n != h.count(`SELECT count(*) FROM subscriptions WHERE ended_at IS NOT NULL`) {
		t.Errorf("%d contracts are said to have ended as nobody paid", n)
	}
	if h.owed(never) != 0 || h.count(`SELECT count(*) FROM invoices WHERE corrects_id = $1 AND gross = 6500`, h.row(never).InvoiceID) != 1 {
		t.Errorf("%d are still owed", h.owed(never))
	}
	if n := h.count(`SELECT count(*) FROM subscriptions WHERE ended_at IS NULL`); n != 1 {
		t.Errorf("%d go on", n)
	}
	if sent := h.post(); len(sent) != 1 || sent[0].To != "nora@example.com" || !strings.Contains(sent[0].Text, "You owe nothing") {
		t.Errorf("sent %v", sent)
	}

	// Without a bank account, there is no such way.
	h.sells("DE", func(s *salesv1.Seller) { s.Bank = nil })
	r, q := h.ask(h.small, "", "en", anna())
	req := order(r, q)
	req.Transfer = true
	_, err = h.s.PlaceOrder(h.stranger(), req)
	h.code("a transfer to nowhere", err, connect.CodeFailedPrecondition, "this way to pay is not there now")
}

// TestForgotten: what nobody paid is ended after a day, and gone after a week, at Stripe, too.
func TestForgotten(t *testing.T) {
	h := newShop(t)
	token := h.places(h.small, "", "en", anna()).GetToken()
	if h.stripe.Customers() != 1 {
		t.Fatalf("Stripe knows %d customers", h.stripe.Customers())
	}
	h.now = h.now.Add(23 * time.Hour)
	h.ok("look after the orders", h.s.Tend(t.Context()))
	h.state(token, orderOpen)
	h.now = h.now.Add(2 * time.Hour)
	h.ok("look after the orders", h.s.Tend(t.Context()))
	h.state(token, orderDropped)
	if err := h.stripe.Pay(*h.row(token).PaymentID, goodCard, true); err == nil {
		t.Error("it can still be paid")
	}
	if string(h.row(token).Buyer) != "{}" {
		t.Errorf("it still has %s", h.row(token).Buyer)
	}
	if p := h.finish(token); p.GetState() != shopv1.OrderState_ORDER_STATE_DROPPED {
		t.Errorf("they see %v", p)
	}
	h.now = h.now.Add(8 * 24 * time.Hour)
	h.ok("look after the orders", h.s.Tend(t.Context()))
	if n := h.count(`SELECT count(*) FROM orders`); n != 0 || h.stripe.Customers() != 0 {
		t.Errorf("there are %d orders, and Stripe knows %d customers", n, h.stripe.Customers())
	}
	_, err := h.s.ReadOrder(h.stranger(), &shopv1.ReadOrderRequest{Token: token})
	h.code("read it", err, connect.CodeNotFound, "there is no order")
}

// TestPaidAtTheLastMoment: somebody pays while the order is about to be ended.
func TestPaidAtTheLastMoment(t *testing.T) {
	h := newShop(t)
	token := h.places(h.small, "", "en", anna()).GetToken()
	h.now = h.now.Add(25 * time.Hour)
	h.pays(token, goodCard)
	h.ok("look after the orders", h.s.Tend(t.Context()))
	h.state(token, orderAccepted)
	if h.owed(token) != 0 {
		t.Errorf("%d are owed", h.owed(token))
	}
	// What it costs now begins today, and not on the day of the order.
	if n := h.count(`SELECT count(*) FROM invoice_lines WHERE period_from = '2027-01-05'`); n != 1 {
		t.Errorf("%d lines begin today", n)
	}
}

func TestOddPayment(t *testing.T) {
	h := newShop(t)
	token := h.places(h.small, "", "en", anna()).GetToken()
	h.pays(token, goodCard)
	h.stripe.Change(*h.row(token).PaymentID, 100, 100, "eur", nil)
	if p := h.finish(token); p.GetState() != shopv1.OrderState_ORDER_STATE_ODD {
		t.Errorf("they see %v", p)
	}
	if len(h.told) != 1 || !strings.Contains(h.told[0], "does not fit the order") || h.count(`SELECT count(*) FROM organizations WHERE kind = 'customer'`) != 0 {
		t.Errorf("the staff hear %q", h.told)
	}
	list, err := h.s.ListOrders(h.ctx, &shopv1.ListOrdersRequest{})
	h.ok("list the orders", err)
	if l := list.GetOrders()[0]; l.GetProblem() == "" || l.GetName() != "Anna Müller" {
		t.Errorf("the staff see %v", l)
	}
}

func TestSameName(t *testing.T) {
	h := newShop(t)
	h.looks(shopv1.ShopLooks_SHOP_LOOKS_NONE) // three with the same card are strange
	for i, want := range []string{"Anna Müller", "Anna Müller, München", "Anna Müller, München (2)"} {
		b := anna()
		b.Email = fmt.Sprintf("a%d@example.com", i)
		token := h.places(h.small, "", "en", b).GetToken()
		h.pays(token, goodCard)
		h.finish(token)
		var name string
		h.ok("read the name", h.st.Pool().QueryRow(t.Context(), `SELECT name FROM organizations WHERE id = $1`, h.row(token).CustomerID).Scan(&name))
		if name != want {
			t.Errorf("number %d is %q, want %q", i+1, name, want)
		}
	}
}

// TestFirmAbroad: a VAT number that the tax office knows decides about the price at once.
func TestFirmAbroad(t *testing.T) {
	h := newShop(t)
	firm := &salesv1.Buyer{Firm: true, Name: "Bakkerij BV", Email: "bv@example.com", TaxNumber: "NL123456789B01", Address: &salesv1.PostalAddress{Lines: []string{"Broodstraat 1"}, Postcode: "1011", City: "Amsterdam", Country: "NL"}}
	if _, q := h.ask(h.yearly, "", "en", firm); q.GetNumberState() != salesv1.NumberState_NUMBER_STATE_BAD || q.GetGross().GetUnits() != 6500 {
		t.Errorf("with a number that nobody knows: %v, %v", q.GetNumberState(), q.GetGross())
	}
	h.valid = true
	h.now = h.now.Add(2 * time.Hour) // the last answer is forgotten
	r, q := h.ask(h.yearly, "", "en", firm)
	if q.GetNumberState() != salesv1.NumberState_NUMBER_STATE_GOOD || q.GetGross().GetUnits() != 5462 || !strings.Contains(q.GetFacts()[1], "Reverse charge") {
		t.Errorf("with a good one: %v, %v, %q", q.GetNumberState(), q.GetGross(), q.GetFacts())
	}
	res, err := h.s.PlaceOrder(h.stranger(), order(r, q))
	h.ok("order", err)
	h.now = h.now.Add(time.Minute)
	p := order(r, q)
	p.Token = res.GetToken()
	if same, err := h.s.PlaceOrder(h.stranger(), p); err != nil || same.GetToken() != res.GetToken() {
		t.Errorf("the same once more: %v, %v", same, err)
	}
	h.pays(res.GetToken(), goodCard)
	h.finish(res.GetToken())
	if n := h.count(`SELECT count(*) FROM buyers WHERE number_state = 'good' AND number_proof = 'WAPI1' AND tax_number = 'NL123456789B01'`); n != 1 || h.owed(res.GetToken()) != 0 {
		t.Errorf("%d buyers with the proof, and %d owed", n, h.owed(res.GetToken()))
	}
}

// TestInTheUSA: Stripe says the tax once the address is there, and the consent to the renewal
// is one of its own.
func TestInTheUSA(t *testing.T) {
	h := newShop(t)
	_, err := h.billing.SetUsTaxes(h.ctx, &billingv1.SetUsTaxesRequest{On: true})
	h.ok("have Stripe say the taxes", err)
	carol := &salesv1.Buyer{Name: "Carol", Email: "carol@example.com", Address: &salesv1.PostalAddress{Country: "US"}}
	r, q := h.ask(h.yearly, "", "en", carol)
	if !q.GetPlusTax() || h.stripe.Calculations() != 0 || !strings.Contains(q.GetFacts()[1], "plus sales tax") {
		t.Errorf("without an address: %v", q)
	}
	_, err = h.s.PlaceOrder(h.stranger(), order(r, q))
	h.code("order without an address", err, connect.CodeInvalidArgument, "")
	carol.Address = &salesv1.PostalAddress{Lines: []string{"100 Main St"}, City: "Austin", Region: "TX", Postcode: "78701", Country: "US"}
	r, q = h.ask(h.yearly, "", "en", carol)
	if q.GetPlusTax() || q.GetTax().GetUnits() == 0 || q.GetGross().GetUnits() != q.GetNet().GetUnits()+q.GetTax().GetUnits() {
		t.Errorf("with one: %v", q)
	}
	if c := q.GetConsents(); len(c) != 2 || c[1].GetKind() != shopv1.ConsentKind_CONSENT_KIND_RENEWAL || !strings.Contains(c[1].GetText(), "a year plus sales tax, until I end it") {
		t.Errorf("they tick %v", c)
	}
	res, err := h.s.PlaceOrder(h.stranger(), order(r, q))
	h.ok("order", err)
	h.pays(res.GetToken(), goodCard)
	h.finish(res.GetToken())
	h.state(res.GetToken(), orderAccepted)
	if h.owed(res.GetToken()) != 0 {
		t.Errorf("%d are owed", h.owed(res.GetToken()))
	}
}

// TestTryItOut: with a key for trying out, the staff can order, and nobody else.
func TestTryItOut(t *testing.T) {
	h := newShop(t)
	_, err := h.billing.DisconnectGateway(h.ctx, &billingv1.DisconnectGatewayRequest{})
	h.ok("disconnect Stripe", err)
	h.connect(stripetest.TrialPublic, stripetest.TrialKey)
	if _, q := h.ask(h.small, "", "en", anna()); q.GetCheckout() != nil || q.GetKeepText() != "" || !q.GetTransfer() {
		t.Errorf("a stranger can pay without money: %v", q)
	}
	h.set(false, false)
	r := &shopv1.QuoteRequest{PriceId: h.small, Buyer: anna(), Language: "en"}
	q, err := h.s.Quote(h.ctx, r)
	h.ok("ask", err)
	if !q.GetTrial() || q.GetCheckout() == nil {
		t.Errorf("the staff get %v", q)
	}
	res, err := h.s.PlaceOrder(h.ctx, order(r, q))
	h.ok("order", err)
	h.pays(res.GetToken(), goodCard)
	if p := h.finish(res.GetToken()); p.GetState() != shopv1.OrderState_ORDER_STATE_ACCEPTED || !p.GetTrial() {
		t.Errorf("it is %v", p)
	}
	if h.owed(res.GetToken()) != 1550 {
		t.Errorf("money that is none is in the books: %d are owed", h.owed(res.GetToken()))
	}
}

func TestFreeAtFirst(t *testing.T) {
	h := newShop(t)
	_, err := h.sales.CreateVoucher(h.ctx, &salesv1.CreateVoucherRequest{Voucher: &salesv1.Voucher{Code: "free", Kind: salesv1.VoucherKind_VOUCHER_KIND_PERCENT, Percent: 10000, Periods: 1}})
	h.ok("make a voucher", err)
	_, err = h.s.Quote(h.stranger(), &shopv1.QuoteRequest{PriceId: h.yearly, Voucher: "free", Language: "de"})
	h.code("a first year for nothing", err, connect.CodeFailedPrecondition, "nichts kostet")
	// With a fee, there is something to pay.
	if _, q := h.ask(h.small, "free", "en", nil); q.GetGross().GetUnits() != 900 || !strings.Contains(strings.Join(q.GetFacts(), "\n"), "To pay now: €9.00, for 4 January 2027 to 3 February 2027.") {
		t.Errorf("with a fee: %v", q.GetFacts())
	}
}

// TestWhatOrdersHold: a product, a voucher or a text of an order that somebody is about to pay
// is not removed under it.
func TestWhatOrdersHold(t *testing.T) {
	h := newShop(t)
	v, err := h.sales.CreateVoucher(h.ctx, &salesv1.CreateVoucherRequest{Voucher: &salesv1.Voucher{Code: "half", Kind: salesv1.VoucherKind_VOUCHER_KIND_PERCENT, Percent: 5000, Periods: 1}})
	h.ok("make a voucher", err)
	token := h.places(h.small, "half", "en", anna()).GetToken()
	o := h.row(token)
	_, err = h.sales.RemoveProduct(h.ctx, &salesv1.RemoveProductRequest{Id: o.ProductID.String()})
	h.code("remove the product", err, connect.CodeFailedPrecondition, "somebody ordered this product")
	_, err = h.sales.StopVoucher(h.ctx, &salesv1.StopVoucherRequest{Id: v.GetVoucher().GetId()})
	h.ok("stop the voucher", err)
	list, err := h.sales.ListTerms(h.ctx, &salesv1.ListTermsRequest{})
	h.ok("list the texts", err)
	for _, x := range list.GetTerms() {
		_, err := h.sales.RetireTerms(h.ctx, &salesv1.RetireTermsRequest{TermsId: x.GetId()})
		h.ok("retire "+x.GetName(), err)
	}
	h.exec(`UPDATE products SET shelf = 'retired'`)
	h.pays(token, goodCard)
	h.finish(token)
	h.state(token, orderAccepted)
	if n := h.count(`SELECT count(*) FROM agreements`); n != 1 {
		t.Errorf("%d agreements", n)
	}
	if sent := h.post(); len(sent) != 1 || len(sent[0].Files) != 3 {
		t.Errorf("sent %v", sent)
	}
}

func TestManyOrders(t *testing.T) {
	h := newShop(t)
	h.s.orders = auth.NewLimiter(3, time.Hour, func() time.Time { return h.now })
	r, q := h.ask(h.small, "", "en", anna())
	for i := range 4 {
		_, err := h.s.PlaceOrder(h.stranger(), order(r, q))
		if i < 3 {
			h.ok("order", err)
			continue
		}
		h.code("the fourth", err, connect.CodeResourceExhausted, "many orders")
	}
}

func TestNumbers(t *testing.T) {
	seen := map[string]bool{}
	for range 1000 {
		n := newNumber()
		if len(n) != 9 || n[4] != '-' || strings.ContainsAny(n, "01ILOU") || seen[n] {
			t.Fatalf("%q", n)
		}
		seen[n] = true
	}
}

// What the page gets has nothing of who ordered: its address may be seen by others.
func TestPlacedOrderIsNobodys(t *testing.T) {
	h := newShop(t)
	token := h.places(h.small, "", "en", anna()).GetToken()
	res, err := h.s.ReadOrder(h.stranger(), &shopv1.ReadOrderRequest{Token: token})
	h.ok("read the order", err)
	all, err := json.Marshal(res)
	h.ok("write it out", err)
	for _, secret := range []string{"Anna", "anna@", "Backstra", "80331"} {
		if strings.Contains(string(all), secret) {
			t.Errorf("it has %q: %s", secret, all)
		}
	}
	for _, bad := range []string{"", "x", strings.Repeat("0", 32), "' OR 1=1"} {
		_, err := h.s.ReadOrder(h.stranger(), &shopv1.ReadOrderRequest{Token: bad})
		h.code("an address that is none", err, connect.CodeNotFound, "there is no order")
	}
}

// TestPaidOnce: something that people do by hand is ordered, too. Nothing renews, and no way to
// pay is kept.
func TestPaidOnce(t *testing.T) {
	h := newShop(t)
	made, err := h.sales.CreateProduct(h.ctx, &salesv1.CreateProductRequest{
		Kind:    salesv1.ProductKind_PRODUCT_KIND_OTHER,
		Details: &salesv1.ProductDetails{Name: "Moving a site", ByHand: true, Shelf: salesv1.Shelf_SHELF_ON_SALE},
		Prices:  []*salesv1.NewPrice{{Period: salesv1.Period_PERIOD_ONCE, Amount: euros(4900), TaxIncluded: true}},
	})
	h.ok("make a product", err)
	r, q := h.ask(made.GetProduct().GetPrices()[0].GetId(), "", "en", anna())
	if want := []string{"Moving a site", "Price: €49.00, paid once, with 19% VAT.", "To pay now: €49.00."}; !slices.Equal(q.GetFacts(), want) || q.GetKeepText() != "" {
		t.Errorf("it says %q, and %q", q.GetFacts(), q.GetKeepText())
	}
	res, err := h.s.PlaceOrder(h.stranger(), order(r, q))
	h.ok("order", err)
	h.pays(res.GetToken(), goodCard)
	h.finish(res.GetToken())
	h.state(res.GetToken(), orderAccepted)
	if h.owed(res.GetToken()) != 0 || h.count(`SELECT count(*) FROM ways_to_pay`) != 0 || h.stripe.Customers() != 0 {
		t.Errorf("%d are owed, and Stripe knows %d customers", h.owed(res.GetToken()), h.stripe.Customers())
	}
}

// TestBillWhileItIsBooked: a bill goes out as soon as an order is accepted, and that can be a moment
// before its payment is in the books. Nobody is asked for the money a second time.
func TestBillWhileItIsBooked(t *testing.T) {
	h := newShop(t)
	token := h.places(h.small, "", "en", anna()).GetToken()
	h.exec(`CREATE FUNCTION not_yet() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE 'not yet'; END $$`)
	h.exec(`CREATE TRIGGER not_yet BEFORE UPDATE ON payment_attempts FOR EACH ROW EXECUTE FUNCTION not_yet()`)
	h.pays(token, goodCard)
	_, _ = h.s.FinishOrder(h.stranger(), &shopv1.FinishOrderRequest{Token: token}) // it is accepted, and not booked
	h.state(token, orderAccepted)
	bill := func() *billingv1.InvoiceDetails {
		t.Helper()
		o := h.row(token)
		res, err := h.billing.ReadInvoice(h.ctx, &billingv1.ReadInvoiceRequest{CustomerId: o.CustomerID.String(), InvoiceId: o.InvoiceID.String()})
		h.ok("read the bill", err)
		return res.GetDetails()
	}
	if d := bill(); h.owed(token) != 1550 || d.GetInvoice().GetMovingSince() == nil || d.GetPayUrl() != "" || d.GetTakenOn() != nil {
		t.Errorf("while it is booked, the bill has %v", d)
	}
	h.exec(`DROP TRIGGER not_yet ON payment_attempts`)
	h.now = h.now.Add(25 * time.Hour)
	_, err := h.billing.AskGateway(h.ctx, &billingv1.AskGatewayRequest{})
	h.ok("look at the payments", err)
	if d := bill(); h.owed(token) != 0 || d.GetInvoice().GetMovingSince() != nil {
		t.Errorf("afterwards, the bill has %v", d)
	}
}
