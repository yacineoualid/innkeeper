// SPDX-License-Identifier: AGPL-3.0-only

package sales

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	planv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/plan/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/access"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/resellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

type harness struct {
	t    *testing.T
	st   *store.Store
	s    *Service
	now  time.Time
	ctx  context.Context
	plan uuid.UUID
	// changed are the projects whose servers were told.
	changed []uuid.UUID
	// told are the emails to customers' owners, as "customer: subject: text".
	told []string
	// resellers are those who are one by a product.
	resellers *resellers.Service
	// stopped are projects that were suspended, or go on, with the reason.
	stopped []string
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{t: t, st: storetest.New(t), now: time.Date(2027, 1, 4, 10, 0, 0, 0, time.UTC)}
	stop := func(ctx context.Context, _ pgx.Tx, q *db.Queries, id uuid.UUID, kind suspend.Kind, reason string, _ *uuid.UUID, _ time.Time) (bool, error) {
		a, err := q.GetHostingAccount(ctx, id)
		h.stopped = append(h.stopped, a.Name+": "+string(kind)+": "+reason)
		return true, err
	}
	h.resellers = resellers.New(h.st, resellers.Config{
		Now: func() time.Time { return h.now }, Suspend: stop, PublicURL: "https://panel.example.com",
		Apply: func(_ context.Context, _ pgx.Tx, _ *db.Queries, projects []uuid.UUID, _ time.Time) error {
			h.changed = append(h.changed, projects...)
			return nil
		},
		Tell: func(_ context.Context, _ pgx.Tx, _ *db.Queries, subject, text string) error {
			h.told = append(h.told, "staff: "+subject+": "+text)
			return nil
		},
	}, slog.New(slog.DiscardHandler))
	h.s = New(h.st, Config{
		Now: func() time.Time { return h.now }, Access: access.New(h.st, nil), Resellers: h.resellers,
		ProjectChanged: func(_ context.Context, _ pgx.Tx, project uuid.UUID) error {
			h.changed = append(h.changed, project)
			return nil
		},
		Suspend:   stop,
		PublicURL: "https://panel.example.com",
		Tell: func(_ context.Context, _ pgx.Tx, _ *db.Queries, customer uuid.UUID, subject, text string) (bool, error) {
			h.told = append(h.told, customer.String()+": "+subject+": "+text)
			return true, nil
		},
	}, slog.New(slog.DiscardHandler))
	h.exec(`UPDATE installation SET profile = 'commercial_shared', setup_finished_at = now(), answers = $1`,
		`{"purpose":"PURPOSE_COMMERCIAL","business":{"legal_name":"Ada Hosting GmbH","address":"Musterstraße 1\n10115 Berlin\n","country":"DE","tax_id":"DE123456789","currency":"EUR"}}`)
	id := h.one(`INSERT INTO users (email, name, webauthn_handle) VALUES ('ada@example.com', 'Ada', 'a') RETURNING id`)
	h.ctx = auth.WithPrincipal(t.Context(), &auth.Principal{UserID: id, SessionID: uuid.New(), Name: "Ada", Role: auth.RoleBilling})
	h.plan = h.one(`INSERT INTO plans (name, created_at, updated_at) VALUES ('Small', now(), now()) RETURNING id`)
	return h
}

func (h *harness) exec(sql string, args ...any) {
	h.t.Helper()
	if _, err := h.st.Pool().Exec(h.t.Context(), sql, args...); err != nil {
		h.t.Fatalf("%s: %v", sql, err)
	}
}

func (h *harness) one(sql string, args ...any) uuid.UUID {
	h.t.Helper()
	var id uuid.UUID
	if err := h.st.Pool().QueryRow(h.t.Context(), sql, args...).Scan(&id); err != nil {
		h.t.Fatalf("%s: %v", sql, err)
	}
	return id
}

func (h *harness) ok(what string, err error) {
	h.t.Helper()
	if err != nil {
		h.t.Fatalf("%s: %v", what, err)
	}
}

func (h *harness) code(what string, err error, want connect.Code, words string) {
	h.t.Helper()
	if err == nil || connect.CodeOf(err) != want || !strings.Contains(err.Error(), words) {
		h.t.Errorf("%s: %v, want %v with %q", what, err, want, words)
	}
}

// audited is what the audit log has of the last event with an action.
func (h *harness) audited(action string) map[string]string {
	h.t.Helper()
	var b []byte
	err := h.st.Pool().QueryRow(h.t.Context(), `SELECT details FROM audit_events WHERE action = $1 ORDER BY id DESC LIMIT 1`, action).Scan(&b)
	h.ok("read the audit log: "+action, err)
	out := map[string]string{}
	h.ok("read the audit log", json.Unmarshal(b, &out))
	return out
}

func (h *harness) events() int {
	h.t.Helper()
	rows, err := h.st.Pool().Query(h.t.Context(), `SELECT id FROM audit_events`)
	h.ok("read the audit log", err)
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	h.ok("read the audit log", err)
	return len(ids)
}

func seller() *salesv1.Seller {
	return &salesv1.Seller{
		LegalName: " Ada  Hosting GmbH ", Address: &salesv1.PostalAddress{Lines: []string{"Musterstraße 1", " "}, Postcode: "10115", City: "Berlin", Country: "de"},
		Email: "bills@example.com", Phone: "+49 30 1234567", TaxNumber: "de123456789", Registration: "HRB 12345, Amtsgericht Berlin", Currency: "eur",
		Bank: &salesv1.BankAccount{Number: "de89 3704 0044 0532 0130 00", BankCode: "cobadeffxxx"},
	}
}

func TestSeller(t *testing.T) {
	h := newHarness(t)
	// Until somebody saves it, it is what the setup asked.
	res, err := h.s.ReadSeller(h.ctx, &salesv1.ReadSellerRequest{})
	h.ok("read it", err)
	if s := res.GetSeller(); s.GetId() != "" || s.GetLegalName() != "Ada Hosting GmbH" || s.GetTaxNumber() != "DE123456789" || s.GetCurrency() != "EUR" ||
		!slices.Equal(s.GetAddress().GetLines(), []string{"Musterstraße 1", "10115 Berlin"}) || s.GetAddress().GetCountry() != "DE" || s.GetBank() != nil {
		t.Errorf("from the setup: %v", s)
	}

	saved, err := h.s.SaveSeller(h.ctx, &salesv1.SaveSellerRequest{Seller: seller()})
	h.ok("save it", err)
	s := saved.GetSeller()
	if s.GetId() == "" || s.GetLegalName() != "Ada Hosting GmbH" || s.GetAddress().GetCountry() != "DE" || len(s.GetAddress().GetLines()) != 1 ||
		s.GetTaxNumber() != "DE123456789" || s.GetCurrency() != "EUR" || s.GetBank().GetNumber() != "DE89370400440532013000" || s.GetBank().GetBankCode() != "COBADEFFXXX" {
		t.Errorf("saved %v", s)
	}

	// Another account: the log has enough to see it, and not all of it.
	other := seller()
	other.Bank = &salesv1.BankAccount{Number: "FR14 2004 1010 0505 0001 3M02 606"}
	again, err := h.s.SaveSeller(h.ctx, &salesv1.SaveSellerRequest{Seller: other})
	h.ok("save another account", err)
	if again.GetSeller().GetId() != s.GetId() {
		t.Error("there are two sellers")
	}
	if d := h.audited("sales.seller_saved"); d["bank_number"] != "FR14…2606" || d["old_bank_number"] != "DE89…3000" || d["address"] != "" || d["bank_code"] != "" && d["bank_code"] != "COBADEFFXXX" {
		t.Errorf("the audit log has %v", d)
	}
	other.Bank = nil
	gone, err := h.s.SaveSeller(h.ctx, &salesv1.SaveSellerRequest{Seller: other})
	h.ok("save no account", err)
	if gone.GetSeller().GetBank() != nil {
		t.Errorf("there is still an account: %v", gone.GetSeller().GetBank())
	}

	for words, change := range map[string]func(*salesv1.Seller){
		"enter the legal name":      func(s *salesv1.Seller) { s.LegalName = " " },
		"enter the street":          func(s *salesv1.Seller) { s.Address.Lines = nil },
		"enter the city":            func(s *salesv1.Seller) { s.Address.City = "" },
		"more than 3 lines":         func(s *salesv1.Seller) { s.Address.Lines = []string{"a", "b", "c", "d"} },
		"choose a country":          func(s *salesv1.Seller) { s.Address.Country = "Germany" },
		"choose the currency":       func(s *salesv1.Seller) { s.Currency = "XAU" },
		"valid email address":       func(s *salesv1.Seller) { s.Email = "bills" },
		"enter the phone number":    func(s *salesv1.Seller) { s.Phone = "call me" },
		"enter the tax number":      func(s *salesv1.Seller) { s.TaxNumber = "DE<script>" },
		"its check digits":          func(s *salesv1.Seller) { s.Bank.Number = "DE89 3704 0044 0532 0130 01" },
		"number of the bank":        func(s *salesv1.Seller) { s.Bank.Number = "" },
		"enter the IBAN or the acc": func(s *salesv1.Seller) { s.Bank.Number = "12$34567" },
		"BIC or number":             func(s *salesv1.Seller) { s.Bank.BankCode = "a very long one" },
		"more than 200 characters":  func(s *salesv1.Seller) { s.Registration = strings.Repeat("x", 201) },
	} {
		s := seller()
		change(s)
		_, err := h.s.SaveSeller(h.ctx, &salesv1.SaveSellerRequest{Seller: s})
		h.code(words, err, connect.CodeInvalidArgument, words)
	}
}

func TestIBAN(t *testing.T) {
	for number, right := range map[string]bool{
		"DE89370400440532013000": true, "GB82WEST12345698765432": true, "FR1420041010050500013M02606": true, "NO9386011117947": true, "MT84MALT011000012345MTLCAST001S": true,
		"DE98370400440532013000": false, "GB82WEST12345698765423": false, "DE89": false, "": false, "de89370400440532013000": false,
	} {
		if checkIBAN(number) != right {
			t.Errorf("%s: %v", number, !right)
		}
	}
}

func price(p salesv1.Period, units int64, currency string) *salesv1.NewPrice {
	return &salesv1.NewPrice{Period: p, Amount: &salesv1.Money{Units: units, Currency: currency}, TaxIncluded: true}
}

func (h *harness) hosting(name string, shelf salesv1.Shelf, prices ...*salesv1.NewPrice) *salesv1.CreateProductRequest {
	return &salesv1.CreateProductRequest{
		Kind: salesv1.ProductKind_PRODUCT_KIND_HOSTING, Prices: prices,
		Details: &salesv1.ProductDetails{Name: name, Shelf: shelf, PlanId: h.plan.String()},
	}
}

const (
	month = salesv1.Period_PERIOD_MONTH
	year  = salesv1.Period_PERIOD_YEAR
	once  = salesv1.Period_PERIOD_ONCE
)

// shown are a product's prices as the audit log and people have them.
func shown(prices []*salesv1.Price) string {
	var out []string
	for _, p := range prices {
		one := fmt.Sprintf("%s %s %d", periods[p.GetPeriod()], p.GetAmount().GetCurrency(), p.GetAmount().GetUnits())
		if p.GetSetup() != nil {
			one += fmt.Sprintf("+%d", p.GetSetup().GetUnits())
		}
		if p.GetEndedAt() != nil {
			one += " ended"
		}
		out = append(out, one)
	}
	return strings.Join(out, ", ")
}

func TestProducts(t *testing.T) {
	h := newHarness(t)
	withFee := price(year, 5000, "EUR")
	withFee.Setup = &salesv1.Money{Units: 900, Currency: "EUR", Decimals: proto.Uint32(2)}
	req := h.hosting(" Small  hosting ", salesv1.Shelf_SHELF_ON_SALE, withFee, price(month, 600, "USD"), price(month, 500, "EUR"), price(month, 800, "JPY"))
	req.Details.Description = "For one site.\r\n\r\nWith mail.\x00 "
	made, err := h.s.CreateProduct(h.ctx, req)
	h.ok("make a product", err)
	p := made.GetProduct()
	if p.GetName() != "Small hosting" || p.GetDescription() != "For one site.\n\nWith mail." || p.GetPlanName() != "Small" || p.GetShelf() != salesv1.Shelf_SHELF_ON_SALE {
		t.Errorf("made %v", p)
	}
	if got, want := shown(p.GetPrices()), "month EUR 500, year EUR 5000+900, month JPY 800, month USD 600"; got != want {
		t.Errorf("its prices are %q, want %q", got, want)
	}
	if yen := p.GetPrices()[2].GetAmount(); yen.GetDecimals() != 0 || p.GetPrices()[0].GetAmount().GetDecimals() != 2 {
		t.Errorf("the digits after the point: %v", p.GetPrices())
	}
	if d := h.audited("sales.product_created"); d["EUR_year"] != "50.00 EUR, 9.00 EUR at the beginning, with tax" || d["JPY_month"] != "800 JPY, with tax" || d["plan"] != "Small" {
		t.Errorf("the audit log has %v", d)
	}

	// Prices: what is the same stays, another one has a successor, what is left out ends.
	h.now = h.now.Add(time.Hour)
	set, err := h.s.SetPrices(h.ctx, &salesv1.SetPricesRequest{ProductId: p.GetId(), Prices: []*salesv1.NewPrice{price(month, 550, "EUR"), withFee, price(month, 600, "USD")}})
	h.ok("set the prices", err)
	if got, want := shown(set.GetProduct().GetPrices()), "month EUR 550, year EUR 5000+900, month USD 600"; got != want {
		t.Errorf("the prices are %q, want %q", got, want)
	}
	if set.GetProduct().GetPrices()[1].GetId() != p.GetPrices()[1].GetId() || set.GetProduct().GetPrices()[0].GetId() == p.GetPrices()[0].GetId() {
		t.Error("the price that is the same is another one, or the other way round")
	}
	if d := h.audited("sales.prices_changed"); d["EUR_month"] != "5.50 EUR, with tax" || d["old_EUR_month"] != "5.00 EUR, with tax" || d["old_JPY_month"] == "" || d["JPY_month"] != "" || d["EUR_year"] != "" {
		t.Errorf("the audit log has %v", d)
	}
	all, err := h.s.ListPrices(h.ctx, &salesv1.ListPricesRequest{ProductId: p.GetId()})
	h.ok("list all prices", err)
	if got, want := shown(all.GetPrices()), "month EUR 550, month EUR 500 ended, year EUR 5000+900, month JPY 800 ended, month USD 600"; got != want {
		t.Errorf("all prices are %q, want %q", got, want)
	}
	before := h.events()
	_, err = h.s.SetPrices(h.ctx, &salesv1.SetPricesRequest{ProductId: p.GetId(), Prices: []*salesv1.NewPrice{price(month, 550, "EUR"), withFee, price(month, 600, "USD")}})
	h.ok("set the same prices", err)
	if h.events() != before {
		t.Error("nothing changed, and the audit log has it")
	}
	_, err = h.s.SetPrices(h.ctx, &salesv1.SetPricesRequest{ProductId: p.GetId()})
	h.code("no price for what is on sale", err, connect.CodeFailedPrecondition, "needs a price")

	// An extra, and something else. The list has what is on sale first.
	extra, err := h.s.CreateProduct(h.ctx, &salesv1.CreateProductRequest{
		Kind: salesv1.ProductKind_PRODUCT_KIND_EXTRA, Details: &salesv1.ProductDetails{Name: "More room", Shelf: salesv1.Shelf_SHELF_PREPARING, Extras: []*planv1.Limit{
			{Kind: planv1.LimitKind_LIMIT_KIND_MAILBOXES, Most: proto.Uint64(5)}, {Kind: planv1.LimitKind_LIMIT_KIND_DISK_SPACE, Most: proto.Uint64(10 << 30)},
		}},
	})
	h.ok("make an extra", err)
	if e := extra.GetProduct().GetExtras(); len(e) != 2 || e[0].GetKind() != planv1.LimitKind_LIMIT_KIND_DISK_SPACE || e[0].GetMost() != 10<<30 || e[1].GetMost() != 5 {
		t.Errorf("the extra gives %v", e)
	}
	_, err = h.s.CreateProduct(h.ctx, &salesv1.CreateProductRequest{Kind: salesv1.ProductKind_PRODUCT_KIND_OTHER, Prices: []*salesv1.NewPrice{price(once, 9000, "EUR")}, Details: &salesv1.ProductDetails{Name: "An hour of work", Shelf: salesv1.Shelf_SHELF_ON_REQUEST}})
	h.ok("make something else", err)
	list, err := h.s.ListProducts(h.ctx, &salesv1.ListProductsRequest{})
	h.ok("list", err)
	var names []string
	for _, p := range list.GetProducts() {
		names = append(names, p.GetName())
	}
	if !slices.Equal(names, []string{"Small hosting", "An hour of work", "More room"}) {
		t.Errorf("the products are %q", names)
	}

	// Change and remove.
	up := &salesv1.UpdateProductRequest{Id: p.GetId(), Details: &salesv1.ProductDetails{Name: "Small", Shelf: salesv1.Shelf_SHELF_RETIRED, PlanId: h.plan.String()}}
	changed, err := h.s.UpdateProduct(h.ctx, up)
	h.ok("change it", err)
	if c := changed.GetProduct(); c.GetName() != "Small" || c.GetShelf() != salesv1.Shelf_SHELF_RETIRED || c.GetDescription() != "" || len(c.GetPrices()) != 3 {
		t.Errorf("changed to %v", c)
	}
	up.Details.Name = "more ROOM"
	_, err = h.s.UpdateProduct(h.ctx, up)
	h.code("a name that another has", err, connect.CodeAlreadyExists, "another product")
	_, err = h.s.UpdateProduct(h.ctx, &salesv1.UpdateProductRequest{Id: extra.GetProduct().GetId(), Details: &salesv1.ProductDetails{Name: "More room", Shelf: salesv1.Shelf_SHELF_ON_SALE, Extras: extra.GetProduct().GetExtras()}})
	h.code("on sale without a price", err, connect.CodeFailedPrecondition, "needs a price")

	// The plan stays as long as something is sold with it.
	ps := plans.New(h.st, plans.Config{}, slog.New(slog.DiscardHandler))
	_, err = ps.RemovePlan(h.ctx, &planv1.RemovePlanRequest{Id: h.plan.String()})
	h.code("remove the plan", err, connect.CodeFailedPrecondition, "sold as Small has this plan")
	_, err = h.s.RemoveProduct(h.ctx, &salesv1.RemoveProductRequest{Id: p.GetId()})
	h.ok("remove it", err)
	_, err = h.s.ListPrices(h.ctx, &salesv1.ListPricesRequest{ProductId: p.GetId()})
	h.code("the prices of what is gone", err, connect.CodeNotFound, "no product")
	_, err = ps.RemovePlan(h.ctx, &planv1.RemovePlanRequest{Id: h.plan.String()})
	h.ok("remove the plan", err)
}

func TestProductsRefused(t *testing.T) {
	h := newHarness(t)
	good := func() *salesv1.CreateProductRequest {
		return h.hosting("Small", salesv1.Shelf_SHELF_ON_SALE, price(month, 500, "EUR"))
	}
	disk := &planv1.Limit{Kind: planv1.LimitKind_LIMIT_KIND_DISK_SPACE, Most: proto.Uint64(1 << 30)}
	for words, change := range map[string]func(*salesv1.CreateProductRequest){
		"what kind of product":      func(r *salesv1.CreateProductRequest) { r.Kind = 0 },
		"enter the product's name":  func(r *salesv1.CreateProductRequest) { r.Details.Name = "\n" },
		"more than 80 characters":   func(r *salesv1.CreateProductRequest) { r.Details.Name = strings.Repeat("é", 81) },
		"more than 2000 characters": func(r *salesv1.CreateProductRequest) { r.Details.Description = strings.Repeat("é", 2001) },
		"who can get":               func(r *salesv1.CreateProductRequest) { r.Details.Shelf = 0 },
		"choose the plan":           func(r *salesv1.CreateProductRequest) { r.Details.PlanId = "" },
		"only hosting has a plan":   func(r *salesv1.CreateProductRequest) { r.Kind = salesv1.ProductKind_PRODUCT_KIND_OTHER },
		"only an extra gives more":  func(r *salesv1.CreateProductRequest) { r.Details.Extras = []*planv1.Limit{disk} },
		"say of what there is more": func(r *salesv1.CreateProductRequest) {
			r.Kind, r.Details.PlanId = salesv1.ProductKind_PRODUCT_KIND_EXTRA, ""
		},
		"there cannot be more of SSH": func(r *salesv1.CreateProductRequest) {
			r.Kind, r.Details.PlanId = salesv1.ProductKind_PRODUCT_KIND_EXTRA, ""
			r.Details.Extras = []*planv1.Limit{{Kind: planv1.LimitKind_LIMIT_KIND_SSH, Most: proto.Uint64(1)}}
		},
		"disk space is there twice": func(r *salesv1.CreateProductRequest) {
			r.Kind, r.Details.PlanId = salesv1.ProductKind_PRODUCT_KIND_EXTRA, ""
			r.Details.Extras = []*planv1.Limit{disk, disk}
		},
		"enter how much more": func(r *salesv1.CreateProductRequest) {
			r.Kind, r.Details.PlanId = salesv1.ProductKind_PRODUCT_KIND_EXTRA, ""
			r.Details.Extras = []*planv1.Limit{{Kind: planv1.LimitKind_LIMIT_KIND_DISK_SPACE}}
		},
		"how often":           func(r *salesv1.CreateProductRequest) { r.Prices[0].Period = 0 },
		"is no currency":      func(r *salesv1.CreateProductRequest) { r.Prices[0].Amount.Currency = "eur" },
		"less than nothing":   func(r *salesv1.CreateProductRequest) { r.Prices[0].Amount.Units = -1 },
		"is too high":         func(r *salesv1.CreateProductRequest) { r.Prices[0].Amount.Units = maxUnits + 1 },
		"2 digits after":      func(r *salesv1.CreateProductRequest) { r.Prices[0].Amount.Decimals = proto.Uint32(0) },
		"two prices in EUR":   func(r *salesv1.CreateProductRequest) { r.Prices = append(r.Prices, price(month, 1, "EUR")) },
		"up to 100 prices":    func(r *salesv1.CreateProductRequest) { r.Prices = slices.Repeat(r.Prices, 101) },
		"in USD, and the pri": func(r *salesv1.CreateProductRequest) { r.Prices[0].Setup = &salesv1.Money{Units: 1, Currency: "USD"} },
		"put it into the price": func(r *salesv1.CreateProductRequest) {
			r.Prices[0].Period, r.Prices[0].Setup = once, &salesv1.Money{Units: 1, Currency: "EUR"}
		},
	} {
		r := good()
		change(r)
		_, err := h.s.CreateProduct(h.ctx, r)
		h.code(words, err, connect.CodeInvalidArgument, words)
	}
	r := good()
	r.Prices = nil
	_, err := h.s.CreateProduct(h.ctx, r)
	h.code("on sale without a price", err, connect.CodeFailedPrecondition, "needs a price")
	r = good()
	r.Details.PlanId = uuid.NewString()
	_, err = h.s.CreateProduct(h.ctx, r)
	h.code("a plan that is not there", err, connect.CodeNotFound, "no plan")
	for _, id := range []string{"", "x", uuid.NewString()} {
		_, err = h.s.RemoveProduct(h.ctx, &salesv1.RemoveProductRequest{Id: id})
		h.code("remove "+id, err, connect.CodeNotFound, "no product")
		_, err = h.s.SetPrices(h.ctx, &salesv1.SetPricesRequest{ProductId: id})
		h.code("prices of "+id, err, connect.CodeNotFound, "no product")
	}
	if n := h.events(); n != 0 {
		t.Errorf("the audit log has %d events, and nothing happened", n)
	}

	// Where nothing is sold, nothing of it is there.
	h.exec(`UPDATE installation SET profile = 'personal_shared'`)
	_, err = h.s.CreateProduct(h.ctx, good())
	h.code("make a product on a server of one's own", err, connect.CodeFailedPrecondition, "nothing is sold here")
	_, err = h.s.ListProducts(h.ctx, &salesv1.ListProductsRequest{})
	h.code("list products", err, connect.CodeFailedPrecondition, "nothing is sold here")
	_, err = h.s.ReadSeller(h.ctx, &salesv1.ReadSellerRequest{})
	h.code("read the seller", err, connect.CodeFailedPrecondition, "nothing is sold here")
	_, err = h.s.SaveSeller(h.ctx, &salesv1.SaveSellerRequest{Seller: seller()})
	h.code("save the seller", err, connect.CodeFailedPrecondition, "nothing is sold here")
}

// Not even whoever gets at the database can change what somebody pays.
func TestPricesNeverChange(t *testing.T) {
	h := newHarness(t)
	made, err := h.s.CreateProduct(h.ctx, h.hosting("Small", salesv1.Shelf_SHELF_ON_SALE, price(month, 500, "EUR")))
	h.ok("make a product", err)
	id := made.GetProduct().GetPrices()[0].GetId()
	refused := func(what, sql string) {
		t.Helper()
		if _, err := h.st.Pool().Exec(t.Context(), sql, id); err == nil || !strings.Contains(err.Error(), "a price never changes") {
			t.Errorf("%s: %v", what, err)
		}
	}
	refused("another amount", `UPDATE product_prices SET amount = 1 WHERE id = $1`)
	refused("another amount as it ends", `UPDATE product_prices SET amount = 1, ended_at = now() WHERE id = $1`)
	refused("the same again", `UPDATE product_prices SET amount = amount WHERE id = $1`)
	h.exec(`UPDATE product_prices SET ended_at = now() WHERE id = $1`, id)
	refused("offered again", `UPDATE product_prices SET ended_at = NULL WHERE id = $1`)
	refused("ended at another time", `UPDATE product_prices SET ended_at = '2020-01-01' WHERE id = $1`)
}

func TestListCurrencies(t *testing.T) {
	res, err := newHarness(t).s.ListCurrencies(t.Context(), &salesv1.ListCurrenciesRequest{})
	if err != nil || len(res.GetCurrencies()) < 150 || !slices.ContainsFunc(res.GetCurrencies(), func(c *salesv1.Currency) bool { return c.GetCode() == "TND" && c.GetDecimals() == 3 }) {
		t.Errorf("%d currencies, %v", len(res.GetCurrencies()), err)
	}
}
