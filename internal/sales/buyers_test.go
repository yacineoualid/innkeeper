// SPDX-License-Identifier: AGPL-3.0-only

package sales

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/tax/vies"
)

// taxOffice is a made-up VIES: it answers what it is told to, and keeps what it was asked.
type taxOffice struct {
	answer string
	asked  []map[string]string
}

func (o *taxOffice) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := map[string]string{}
	_ = json.NewDecoder(r.Body).Decode(&q)
	o.asked = append(o.asked, q)
	_, _ = w.Write([]byte(o.answer))
}

const (
	saysGood  = `{"valid":true,"name":"BOULANGERIE ANNA SARL","address":"1 RUE DU PAIN\n75001 PARIS","requestIdentifier":"WAPI1"}`
	saysBad   = `{"valid":false,"name":"---","address":"---"}`
	saysLater = `{"actionSucceed":false,"errorWrappers":[{"error":"MS_UNAVAILABLE"}]}`
)

// buyers has a seller in Berlin, a customer, and a tax office.
func buyers(t *testing.T) (h *harness, customer uuid.UUID, office *taxOffice, events func() []jobs.Event) {
	t.Helper()
	h = newHarness(t)
	office = &taxOffice{answer: saysGood}
	srv := httptest.NewServer(office)
	t.Cleanup(srv.Close)
	var sent []jobs.Event
	h.s.cfg.VIES = &vies.Client{URL: srv.URL}
	h.s.cfg.Publish = func(_ context.Context, _ pgx.Tx, e jobs.Event) error {
		sent = append(sent, e)
		return nil
	}
	_, err := h.s.SaveSeller(h.ctx, &salesv1.SaveSellerRequest{Seller: seller()})
	h.ok("save the seller", err)
	customer = h.one(`INSERT INTO organizations (name, kind) VALUES ('Annas Bakery', 'customer') RETURNING id`)
	return h, customer, office, func() []jobs.Event {
		out := sent
		sent = nil
		return out
	}
}

func french() *salesv1.Buyer {
	return &salesv1.Buyer{
		Firm: true, Name: " Boulangerie  Anna SARL", TaxNumber: "fr 12 345678901", Email: "compta@anna.example",
		Address: &salesv1.PostalAddress{Lines: []string{"1 rue du Pain"}, Postcode: "75001", City: "Paris", Country: "fr"},
	}
}

func (h *harness) read(customer uuid.UUID) *salesv1.ReadBuyerResponse {
	h.t.Helper()
	res, err := h.s.ReadBuyer(h.ctx, &salesv1.ReadBuyerRequest{CustomerId: customer.String()})
	h.ok("read who buys", err)
	return res
}

func (h *harness) saveBuyer(customer uuid.UUID, b *salesv1.Buyer) *salesv1.Buyer {
	h.t.Helper()
	res, err := h.s.SaveBuyer(h.ctx, &salesv1.SaveBuyerRequest{CustomerId: customer.String(), Buyer: b})
	h.ok("save who buys", err)
	return res.GetBuyer()
}

func TestBuyer(t *testing.T) {
	h, customer, office, events := buyers(t)
	if got := h.read(customer); got.GetBuyer() != nil || got.GetTax().GetKind() != salesv1.SaleKind_SALE_KIND_HOME || got.GetTax().GetCaution() != salesv1.TaxCaution_TAX_CAUTION_UNKNOWN {
		t.Errorf("before anybody said anything: %v", got)
	}
	saved := h.saveBuyer(customer, french())
	if saved.GetName() != "Boulangerie Anna SARL" || saved.GetTaxNumber() != "FR12345678901" || saved.GetNumberState() != salesv1.NumberState_NUMBER_STATE_ASKING || saved.GetAddress().GetCountry() != "FR" {
		t.Errorf("saved %v", saved)
	}
	if d := h.audited("sales.buyer_saved"); d["customer"] != "Annas Bakery" || d["kind"] != "firm" || d["tax_number"] != "FR12345678901" || d["address"] != "1 rue du Pain, 75001, Paris, FR" || d["old_name"] != "" {
		t.Errorf("the audit log has %v", d)
	}
	asked := events()
	if len(asked) != 1 || asked[0].Subject != customer.String() || len(asked[0].Data) != 0 {
		t.Fatalf("asked %v", asked)
	}

	// Until there is an answer, they pay as a consumer would, and the job tries again.
	office.answer = saysLater
	if err := h.s.askNumber(h.ctx, asked[0]); !errors.Is(err, vies.ErrLater) {
		t.Errorf("nobody can say now: %v", err)
	}
	if got := h.read(customer); got.GetTax().GetKind() != salesv1.SaleKind_SALE_KIND_HOME || got.GetTax().GetCaution() != salesv1.TaxCaution_TAX_CAUTION_NOT_PROVEN || got.GetBuyer().GetNumberState() != salesv1.NumberState_NUMBER_STATE_ASKING {
		t.Errorf("without an answer: %v", got)
	}
	office.answer = saysGood
	h.ok("ask again", h.s.askNumber(h.ctx, asked[0]))
	if q := office.asked[1]; q["countryCode"] != "FR" || q["vatNumber"] != "12345678901" || q["requesterMemberStateCode"] != "DE" || q["requesterNumber"] != "123456789" {
		t.Errorf("asked %v", q)
	}
	got := h.read(customer)
	if b := got.GetBuyer(); got.GetTax().GetKind() != salesv1.SaleKind_SALE_KIND_REVERSE || b.GetNumberState() != salesv1.NumberState_NUMBER_STATE_GOOD || b.GetNumberName() != "BOULANGERIE ANNA SARL" || b.GetNumberProof() != "WAPI1" || b.GetNumberAt() == nil {
		t.Errorf("once it is good: %v", got)
	}
	if d := h.audited("sales.tax_number_checked"); d["result"] != "good" || d["proof"] != "WAPI1" {
		t.Errorf("the audit log has %v", d)
	}
	// Once more changes nothing: jobs come at least once.
	h.ok("the same job again", h.s.askNumber(h.ctx, asked[0]))
	if len(office.asked) != 2 {
		t.Errorf("asked %d times", len(office.asked))
	}

	// Another address keeps what is known of the number, another firm does not.
	moved := french()
	moved.Address.Lines = []string{"2 rue du Pain"}
	if b := h.saveBuyer(customer, moved); b.GetNumberState() != salesv1.NumberState_NUMBER_STATE_GOOD || b.GetNumberProof() != "WAPI1" || len(events()) != 0 {
		t.Errorf("after they moved: %v", b)
	}
	moved.Name = "Somebody Else SARL"
	if b := h.saveBuyer(customer, moved); b.GetNumberState() != salesv1.NumberState_NUMBER_STATE_ASKING || b.GetNumberProof() != "" || b.GetNumberName() != "" || len(events()) != 1 {
		t.Errorf("another firm with the number: %v", b)
	}
}

// TestCopies: a bookkeeper gets each bill, too.
func TestCopies(t *testing.T) {
	h, customer, _, _ := buyers(t)
	in := french()
	in.Email, in.Copies = "anna@bakery.example", []string{"Books@bakery.example", "anna@bakery.example", "books@bakery.example ", "two@bakery.example"}
	if b := h.saveBuyer(customer, in); !slices.Equal(b.GetCopies(), []string{"Books@bakery.example", "two@bakery.example"}) {
		t.Errorf("copies go to %v", b.GetCopies())
	}
	if d := h.audited("sales.buyer_saved"); d["copies"] != "Books@bakery.example, two@bakery.example" {
		t.Errorf("the audit log has %v", d)
	}
	for what, bad := range map[string][]string{"no address": {"books"}, "a crowd": {"1@a.example", "2@a.example", "3@a.example", "4@a.example", "5@a.example", "6@a.example"}} {
		in.Copies = bad
		if _, err := h.s.SaveBuyer(h.ctx, &salesv1.SaveBuyerRequest{CustomerId: customer.String(), Buyer: in}); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", what, err)
		}
	}
	in.Copies = nil
	if b := h.saveBuyer(customer, in); len(b.GetCopies()) != 0 {
		t.Errorf("they still go to %v", b.GetCopies())
	}
}

// TestBroughtBuyer: who gets the bills as another program has them.
func TestBroughtBuyer(t *testing.T) {
	ok := BroughtBuyer{Firm: true, Name: "Boulangerie Anna SARL", Lines: []string{"1 rue du Pain", ""}, Postcode: "75001", City: "Paris", Country: "FR", Email: "anna@bakery.example", TaxNumber: "FR12345678901", Copies: []string{"books@bakery.example"}}
	for what, c := range map[string]struct {
		change func(*BroughtBuyer)
		number string
		state  string
		proven bool
	}{
		"exempt for its number":    {func(b *BroughtBuyer) { b.Exempt = true }, "FR12345678901", numberAccepted, true},
		"not exempt":               {func(*BroughtBuyer) {}, "FR12345678901", numberUnasked, false},
		"a number that is none":    {func(b *BroughtBuyer) { b.Exempt, b.TaxNumber = true, "12" }, "", numberNone, false},
		"exempt without a number":  {func(b *BroughtBuyer) { b.Exempt, b.TaxNumber = true, "" }, "", numberNone, false},
		"a person with one":        {func(b *BroughtBuyer) { b.Firm, b.Exempt = false, true }, "", numberNone, false},
		"one outside of the union": {func(b *BroughtBuyer) { b.Country, b.TaxNumber, b.Exempt = "CH", "CHE-123.456.789", true }, "CHE-123.456.789", numberAccepted, true},
	} {
		b := ok
		c.change(&b)
		got, err := BuyerOf(b)
		if err != nil || got.TaxNumber != c.number || got.NumberState != c.state || TaxBuyer(got).Proven != c.proven || got.City != "Paris" || len(got.AddressLines) != 1 || !slices.Equal(got.Copies, []string{"books@bakery.example"}) {
			t.Errorf("%s: %+v, %v", what, got, err)
		}
	}
	for what, change := range map[string]func(*BroughtBuyer){
		"no city": func(b *BroughtBuyer) { b.City = "" }, "no street": func(b *BroughtBuyer) { b.Lines = nil }, "no country": func(b *BroughtBuyer) { b.Country = "" }, "no name": func(b *BroughtBuyer) { b.Name = "" },
	} {
		b := ok
		change(&b)
		if _, err := BuyerOf(b); err == nil {
			t.Errorf("%s: it was taken", what)
		}
	}
}

func TestBadNumber(t *testing.T) {
	h, customer, office, events := buyers(t)
	h.saveBuyer(customer, french())
	office.answer = saysBad
	h.ok("ask", h.s.askNumber(h.ctx, events()[0]))
	if got := h.read(customer); got.GetBuyer().GetNumberState() != salesv1.NumberState_NUMBER_STATE_BAD || got.GetTax().GetKind() != salesv1.SaleKind_SALE_KIND_HOME {
		t.Errorf("with a bad number: %v", got)
	}
	if len(h.told) != 1 || !strings.Contains(h.told[0], "FR12345678901 of Boulangerie Anna SARL is not valid") {
		t.Errorf("told %q", h.told)
	}

	// Somebody has it asked about again, but not at once.
	check := func() error {
		_, err := h.s.CheckTaxNumber(h.ctx, &salesv1.CheckTaxNumberRequest{CustomerId: customer.String()})
		return err
	}
	h.code("at once", check(), connect.CodeFailedPrecondition, "a moment ago")
	h.now = h.now.Add(2 * time.Minute)
	h.ok("ask again", check())
	h.code("and again", check(), connect.CodeFailedPrecondition, "a moment ago")
	office.answer = saysGood
	h.ok("ask", h.s.askNumber(h.ctx, events()[0]))
	if got := h.read(customer); got.GetTax().GetKind() != salesv1.SaleKind_SALE_KIND_REVERSE {
		t.Errorf("once it is good after all: %v", got)
	}
}

func TestAcceptNumber(t *testing.T) {
	h, customer, office, events := buyers(t)
	accept := func(why string) error {
		_, err := h.s.AcceptTaxNumber(h.ctx, &salesv1.AcceptTaxNumberRequest{CustomerId: customer.String(), Why: why})
		return err
	}
	h.code("without a number", accept("because"), connect.CodeFailedPrecondition, "there is no tax number")
	h.saveBuyer(customer, french())
	h.code("without a reason", accept(" "), connect.CodeInvalidArgument, "why the number is good")
	h.ok("accept it", accept("They sent the letter of the tax office"))
	got := h.read(customer)
	if b := got.GetBuyer(); b.GetNumberState() != salesv1.NumberState_NUMBER_STATE_ACCEPTED || b.GetAcceptedBy() != "Ada" || got.GetTax().GetKind() != salesv1.SaleKind_SALE_KIND_REVERSE {
		t.Errorf("accepted: %v", got)
	}
	if d := h.audited("sales.tax_number_accepted"); d["why"] != "They sent the letter of the tax office" || d["was"] != "asking" {
		t.Errorf("the audit log has %v", d)
	}
	// An answer that comes late does not undo what somebody decided.
	office.answer = saysBad
	h.ok("a late job", h.s.askNumber(h.ctx, events()[0]))
	if s := h.read(customer).GetBuyer().GetNumberState(); s != salesv1.NumberState_NUMBER_STATE_ACCEPTED || len(office.asked) != 0 {
		t.Errorf("after a late answer it is %v", s)
	}
}

func TestBuyersOfAllKinds(t *testing.T) {
	h, customer, _, events := buyers(t)
	person := &salesv1.Buyer{Name: "Anna", Address: &salesv1.PostalAddress{Lines: []string{"Mannerheimintie 1"}, Postcode: "00100", City: "Helsinki", Country: "FI"}}
	if b := h.saveBuyer(customer, person); b.GetNumberState() != 0 || b.GetFirm() {
		t.Errorf("a person: %v", b)
	}
	swiss := french()
	swiss.Address.Country, swiss.TaxNumber = "CH", "che-123.456.789 mwst"
	if b := h.saveBuyer(customer, swiss); b.GetNumberState() != salesv1.NumberState_NUMBER_STATE_UNASKED || b.GetTaxNumber() != "CHE-123.456.789 MWST" {
		t.Errorf("a firm in Switzerland: %v", b)
	}
	if got := h.read(customer); got.GetTax().GetKind() != salesv1.SaleKind_SALE_KIND_OUTSIDE {
		t.Errorf("its tax: %v", got)
	}
	_, err := h.s.CheckTaxNumber(h.ctx, &salesv1.CheckTaxNumberRequest{CustomerId: customer.String()})
	h.code("ask about a Swiss number", err, connect.CodeFailedPrecondition, "nobody can be asked")
	if n := len(events()); n != 0 {
		t.Errorf("asked %d times", n)
	}
	for words, change := range map[string]func(*salesv1.Buyer){
		"the firm's legal name":        func(b *salesv1.Buyer) { b.Name = " " },
		"enter the street":             func(b *salesv1.Buyer) { b.Address.Lines = nil },
		"choose a country":             func(b *salesv1.Buyer) { b.Address.Country = "" },
		"no VAT number of the country": func(b *salesv1.Buyer) { b.TaxNumber = "DE123456789" },
		"only a firm has a tax number": func(b *salesv1.Buyer) { b.Firm = false },
		"email address":                func(b *salesv1.Buyer) { b.Email = "nobody" },
		"letters, digits":              func(b *salesv1.Buyer) { b.TaxNumber = "<b>" },
	} {
		b := french()
		change(b)
		_, err := h.s.SaveBuyer(h.ctx, &salesv1.SaveBuyerRequest{CustomerId: customer.String(), Buyer: b})
		h.code(words, err, connect.CodeInvalidArgument, words)
	}
	for _, id := range []string{"", uuid.NewString()} {
		_, err := h.s.SaveBuyer(h.ctx, &salesv1.SaveBuyerRequest{CustomerId: id, Buyer: french()})
		h.code("somebody who is not there", err, connect.CodeNotFound, "no customer")
	}
}

// TestPaysWithTax: what a customer has shows what they pay with the tax that is theirs.
func TestPaysWithTax(t *testing.T) {
	h, customer, _, events := buyers(t)
	start := func(r *salesv1.CreateProductRequest, agreed *salesv1.Money) {
		t.Helper()
		made, err := h.s.CreateProduct(h.ctx, r)
		h.ok("make a product", err)
		_, err = h.s.StartSubscription(h.ctx, &salesv1.StartSubscriptionRequest{
			CustomerId: customer.String(), ProductId: made.GetProduct().GetId(), PriceId: made.GetProduct().GetPrices()[0].GetId(), Agreed: agreed,
		})
		h.ok("give it", err)
	}
	start(h.hosting("Small", salesv1.Shelf_SHELF_ON_SALE, price(month, 500, "EUR")), nil)
	h.now = h.now.Add(time.Second)
	hour := price(once, 9000, "EUR")
	hour.TaxIncluded = false
	start(&salesv1.CreateProductRequest{Kind: salesv1.ProductKind_PRODUCT_KIND_OTHER, Prices: []*salesv1.NewPrice{hour}, Details: &salesv1.ProductDetails{Name: "An hour of work", Shelf: salesv1.Shelf_SHELF_ON_REQUEST, ByHand: true}},
		&salesv1.Money{Units: 6000, Currency: "EUR"})
	pays := func() [2]int64 {
		t.Helper()
		res, err := h.s.ListSubscriptions(h.ctx, &salesv1.ListSubscriptionsRequest{CustomerId: customer.String()})
		h.ok("list what they have", err)
		var out [2]int64
		for i, s := range res.GetSubscriptions() { // the hour, and then the hosting
			out[i] = s.GetPays().GetGross().GetUnits()
			if n := s.GetPays(); n.GetNet().GetUnits()+n.GetTax().GetUnits() != n.GetGross().GetUnits() {
				t.Errorf("it does not add up: %v", n)
			}
		}
		return out
	}
	if got, want := pays(), [2]int64{7140, 500}; got != want {
		t.Errorf("before they said where they are: %v, want %v", got, want)
	}
	h.saveBuyer(customer, french())
	h.ok("ask", h.s.askNumber(h.ctx, events()[0]))
	if got, want := pays(), [2]int64{6000, 420}; got != want {
		t.Errorf("a firm in France: %v, want %v", got, want)
	}
	// Whoever may see no prices sees no tax either.
	res, err := h.s.subscriptions(h.ctx, h.st.Queries(), customer, uuid.Nil, false, auth.Firms{All: true})
	h.ok("list without prices", err)
	for _, s := range res {
		if s.GetPays() != nil || s.GetTax() != nil || s.GetPrice() != nil {
			t.Errorf("shown to somebody who may see no prices: %v", s)
		}
	}
}
