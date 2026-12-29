// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1/billingv1connect"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/ledger/ledgertest"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/pay/stripe/stripetest"
	"github.com/yacineoualid/innkeeper/internal/sellers"
)

// firm is a made-up one that sells hosting. Its vouchers, products and bills have the same names and numbers as
// those of the other one, and the currency is the same, so that nothing shows by itself whose it is. All else is
// different: the country, the taxes, the prices, and the days.
type firm struct {
	*openShop
	// name is that of its customers, and seller who it is.
	name               string
	seller             *salesv1.Seller
	zone               string
	lead, due          uint32
	letters            *billingv1.LateRules
	month, setup, year int64
	percent            uint32
	oneStop            bool
	settings           *shopv1.ShopSettings
	public, secret     string
	account            *stripetest.Server
	id                 uuid.UUID
	at                 brands.Brand
	// reseller is who sells as this firm, if that is not the host.
	reseller uuid.UUID
	// sold is whether it is one of a reseller's.
	resold bool
	ctx    context.Context //nolint:containedctx // of its staff, for the calls of a test
	// customersIn is the country of most of its customers, and street where they live.
	customersIn, street string
	// product is what it sells, with its prices.
	product, small, yearly string
	guests                 map[string]*guest
	names                  []string // of the guests, in the order in which they came
	// payment is one that is still to arrive, or that somebody takes back.
	payment string
	// read are the emails that went out, and early are pages as they were when something was on them.
	read  []string
	early string
}

func red() *firm {
	return &firm{
		name: "Red", customersIn: "DE", street: "Backstraße 2", oneStop: true, settings: &shopv1.ShopSettings{Open: true, Looks: shopv1.ShopLooks_SHOP_LOOKS_NONE}, zone: "Europe/Berlin", lead: 7, due: 14, month: 650, setup: 900, year: 6500, percent: 5000,
		public: stripetest.RealPublic, secret: stripetest.RealKey, letters: &billingv1.LateRules{On: true, FirstLetterDays: 3, SuspendDays: 14, EndDays: 45, Least: []*salesv1.Money{euros(100)}},
		seller: &salesv1.Seller{
			LegalName: "Red Hosting GmbH", TradeName: "Red Hosting", Address: &salesv1.PostalAddress{Lines: []string{"Musterstraße 1"}, Postcode: "10115", City: "Berlin", Country: "DE"},
			Currency: "EUR", Email: "hello@red.example", Phone: "+49 30 123456", TaxNumber: "DE123456788", Bank: &salesv1.BankAccount{Number: "DE89370400440532013000"},
		},
	}
}

// resold is a firm of a reseller, in every other way the same.
func resold(f *firm) *firm {
	f.resold = true
	return f
}

func blue() *firm {
	return &firm{
		name: "Blue", customersIn: "GB", street: "10 High Street", settings: &shopv1.ShopSettings{Open: true, Looks: shopv1.ShopLooks_SHOP_LOOKS_NONE, WaitForDebits: true}, zone: "Europe/Dublin", lead: 3, due: 7, month: 1000, setup: 0, year: 9900, percent: 1000,
		public: stripetest.SecondPublic, secret: stripetest.SecondKey, letters: &billingv1.LateRules{On: true, FirstLetterDays: 5, SuspendDays: 10, EndDays: 30, Least: []*salesv1.Money{euros(300)}},
		seller: &salesv1.Seller{
			LegalName: "Blue Hosting Limited", TradeName: "Blue Hosting", Address: &salesv1.PostalAddress{Lines: []string{"1 Market Street"}, Postcode: "D02 X285", City: "Dublin", Country: "IE"},
			Currency: "EUR", Email: "hello@blue.example", Phone: "+353 1 555 0100", TaxNumber: "IE6388047V", Bank: &salesv1.BankAccount{Number: "IE29AIBK93115212345678"},
		},
	}
}

// settles has a firm set up all that it needs to sell. The first one is there from the start; another has a
// brand of its own.
func (f *firm) settles(h *openShop, first bool) {
	h.t.Helper()
	f.openShop, f.guests = h, map[string]*guest{}
	f.account = h.stripe
	if f.public == stripetest.SecondPublic {
		f.account = h.second
	}
	if first {
		f.id, f.at = h.one(`SELECT seller_id FROM brands WHERE host IS NULL`), brands.Brand{}
	} else {
		var of *uuid.UUID
		if f.resold {
			f.reseller = h.one(`INSERT INTO organizations (name, kind) VALUES ($1, 'customer') RETURNING id`, f.name+"s agency")
			plan := h.one(`INSERT INTO reseller_plans (name, largest_id, own_brand, sells, created_at, updated_at) SELECT 'Sells', id, true, true, now(), now() FROM plans WHERE reseller_id IS NULL LIMIT 1 RETURNING id`)
			h.one(`INSERT INTO resellers (organization_id, plan_id, since) VALUES ($1, $2, now()) RETURNING organization_id`, f.reseller, plan)
			of = &f.reseller
		}
		f.id = h.one(`INSERT INTO sellers (legal_name, address_lines, city, country, currency, reseller_id, created_at, updated_at) VALUES ($1, '{x}', 'x', $2, $3, $4, now(), now()) RETURNING id`, f.seller.GetLegalName(), f.seller.GetAddress().GetCountry(), f.seller.GetCurrency(), of)
		f.at = brands.Brand{Seller: f.id, Name: f.seller.GetTradeName(), URL: "https://panel.blue.example", Host: "panel.blue.example", Email: f.seller.GetEmail(), ShopOpen: !f.resold, OfReseller: f.resold, Sells: true}
		f.at.ID = h.one(`INSERT INTO brands (seller_id, name, host, email, shop_open, reseller_id, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6, now(), now()) RETURNING id`, f.id, f.at.Name, f.at.Host, f.at.Email, f.at.ShopOpen, of)
	}
	f.ctx = sellers.Ask(h.ctx, f.id)
	if f.resold {
		// Its owner looks after it, and not the staff.
		id := h.one(`INSERT INTO users (email, name, webauthn_handle) VALUES ('owner@blue.example', 'Ada', '\x01') RETURNING id`)
		h.one(`INSERT INTO memberships (user_id, organization_id, role) VALUES ($1, $2, 'owner') RETURNING user_id`, id, f.reseller)
		f.ctx = sellers.Ask(auth.WithPrincipal(h.ctx, &auth.Principal{UserID: id, Email: "owner@blue.example", Name: "Ada", RecentlyVerified: true}), f.id)
	}
	_, err := h.sales.SaveSeller(f.ctx, &salesv1.SaveSellerRequest{Seller: f.seller})
	h.ok("save the seller", err)
	_, err = h.sales.SaveTaxes(f.ctx, &salesv1.SaveTaxesRequest{Settings: &salesv1.TaxSettings{Status: salesv1.TaxStatus_TAX_STATUS_REGISTERED, OneStop: f.oneStop}})
	h.ok("say how taxes are", err)
	f.numbers(1, 1)
	_, err = h.billing.SetAutomaticBilling(f.ctx, &billingv1.SetAutomaticBillingRequest{Automatic: true, LeadDays: f.lead})
	h.ok("have bills come by themselves", err)
	_, err = h.billing.SaveLateRules(f.ctx, &billingv1.SaveLateRulesRequest{Rules: f.letters})
	h.ok("have letters go out", err)
	_, err = h.billing.SaveRemoval(f.ctx, &billingv1.SaveRemovalRequest{Remove: true, RemoveDays: f.letters.GetEndDays()})
	h.ok("have projects removed", err)
	for name, role := range map[string]salesv1.TermsRole{
		"Terms of service": salesv1.TermsRole_TERMS_ROLE_TERMS, "Privacy notice": salesv1.TermsRole_TERMS_ROLE_PRIVACY, "Withdrawal": salesv1.TermsRole_TERMS_ROLE_WITHDRAWAL, "Provider": salesv1.TermsRole_TERMS_ROLE_PROVIDER,
	} {
		_, err := h.sales.CreateTerms(f.ctx, &salesv1.CreateTermsRequest{Name: name, Role: role, Version: &salesv1.NewVersion{Body: name + " of " + f.seller.GetTradeName()}})
		h.ok("add "+name, err)
	}
	plan := h.one(`INSERT INTO plans (name, reseller_id, created_at, updated_at) VALUES ($1, $2, now(), now()) RETURNING id`, f.name, f.of())
	made, err := h.sales.CreateProduct(f.ctx, &salesv1.CreateProductRequest{
		Kind: salesv1.ProductKind_PRODUCT_KIND_HOSTING, Details: &salesv1.ProductDetails{Name: "Small hosting", Shelf: salesv1.Shelf_SHELF_ON_SALE, PlanId: plan.String()},
		Prices: []*salesv1.NewPrice{
			{Period: salesv1.Period_PERIOD_MONTH, Amount: euros(f.month), Setup: euros(f.setup), TaxIncluded: true}, {Period: salesv1.Period_PERIOD_YEAR, Amount: euros(f.year), TaxIncluded: true},
		},
	})
	h.ok("make a product", err)
	f.product = made.GetProduct().GetId()
	for _, p := range made.GetProduct().GetPrices() {
		if p.GetPeriod() == salesv1.Period_PERIOD_MONTH {
			f.small = p.GetId()
		} else {
			f.yearly = p.GetId()
		}
	}
	_, err = h.sales.CreateVoucher(f.ctx, &salesv1.CreateVoucherRequest{Voucher: &salesv1.Voucher{Code: "welcome", Kind: salesv1.VoucherKind_VOUCHER_KIND_PERCENT, Percent: f.percent, Periods: 3}})
	h.ok("make a voucher", err)
	_, err = h.billing.ConnectGateway(f.ctx, &billingv1.ConnectGatewayRequest{Service: "stripe", PublicKey: f.public, SecretKey: f.secret})
	h.ok("connect Stripe", err)
	_, err = h.s.SetShop(f.ctx, &shopv1.SetShopRequest{Settings: f.settings})
	h.ok("open the shop", err)
	if f.name == "Blue" {
		// Something in another currency, and a tax that only this one has entered.
		_, err = h.sales.CreateProduct(f.ctx, &salesv1.CreateProductRequest{
			Kind: salesv1.ProductKind_PRODUCT_KIND_OTHER, Details: &salesv1.ProductDetails{Name: "Overseas", Shelf: salesv1.Shelf_SHELF_ON_SALE},
			Prices: []*salesv1.NewPrice{{Period: salesv1.Period_PERIOD_MONTH, Amount: &salesv1.Money{Units: 700, Currency: "USD"}}},
		})
		h.ok("make another product", err)
		_, err = h.sales.AddTaxRate(f.ctx, &salesv1.AddTaxRateRequest{Rate: &salesv1.TaxRate{Country: "FR", Name: "VAT", Rate: 1350, HoldsFrom: timestamppb.New(h.now.Truncate(24 * time.Hour))}})
		h.ok("enter a rate", err)
	}
}

// of is the reseller who sells as this firm; nil for the host.
func (f *firm) of() *uuid.UUID {
	if !f.resold {
		return nil
	}
	return &f.reseller
}

// numbers says how papers are numbered, and which numbers come next.
func (f *firm) numbers(bill, note uint64) {
	f.t.Helper()
	_, err := f.billing.SaveBillingSettings(f.ctx, &billingv1.SaveBillingSettingsRequest{Settings: &billingv1.BillingSettings{
		Invoices: &billingv1.NumberSeries{Prefix: "INV-{year}-", Digits: 4, Next: bill}, CreditNotes: &billingv1.NumberSeries{Prefix: "CN-{year}-", Digits: 4, Next: note}, DueDays: f.due, Language: "en", TimeZone: f.zone,
	}})
	f.ok("say how bills are numbered", err)
}

// orders has somebody new order something at the firm's address, and pay with a card or an account, or by
// transfer without one. They are with both firms, with the same email address.
func (f *firm) orders(name, price, voucher, card string) (token string) {
	f.t.Helper()
	b := &salesv1.Buyer{Name: name + " " + f.name, Email: strings.ToLower(name) + "@customers.example", Address: &salesv1.PostalAddress{Lines: []string{f.street}, Postcode: "80331", City: "Town", Country: f.customersIn}}
	switch name {
	case "Dora": // of a third country, for the figures that go abroad
		b.Address.Country = "FR"
	case "Nina": // and a firm, which pays the tax itself
		b.Firm, b.TaxNumber, b.Address = true, "NL000099998B57", &salesv1.PostalAddress{Lines: []string{"Broodstraat 1"}, Postcode: "1011", City: "Amsterdam", Country: "NL"}
	case "Mallory":
		b.Email = "mallory@blue.example"
	}
	at := brands.With(f.t.Context(), f.at)
	what := &shopv1.QuoteRequest{PriceId: price, Voucher: voucher, Language: "en", Buyer: b}
	q, err := f.s.Quote(at, what)
	f.ok("ask what it costs", err)
	p := order(what, q)
	if p.Begins = empty; card == "" {
		p.Transfer, p.KeepText = true, ""
	}
	res, err := f.s.PlaceOrder(at, p)
	f.ok(name+" orders", err)
	if card != "" {
		f.ok(name+" pays", f.account.Pay(*f.row(res.GetToken()).PaymentID, card, true))
		_, err = f.s.FinishOrder(at, &shopv1.FinishOrderRequest{Token: res.GetToken()})
		f.ok("finish the order of "+name, err)
	}
	return res.GetToken()
}

// comes has somebody order as orders does, and be a customer who can sign in.
func (f *firm) comes(name, price, voucher, card string) {
	f.t.Helper()
	token := f.orders(name, price, voucher, card)
	g := &guest{name: name, at: f.at}
	g.ctx, g.id = f.owner(token, strings.ToLower(name)+"@customers.example")
	g.ctx = brands.With(g.ctx, f.at)
	f.guests[name], f.names = g, append(f.names, name)
}

// contract is the only one that a guest has now.
func (f *firm) contract(name string) string {
	f.t.Helper()
	res, err := f.sales.ListSubscriptions(f.ctx, &salesv1.ListSubscriptionsRequest{CustomerId: f.guests[name].id})
	f.ok("list what "+name+" has", err)
	for _, s := range res.GetSubscriptions() {
		if s.GetEndedAt() == nil {
			return s.GetId()
		}
	}
	f.t.Fatalf("%s has nothing", name)
	return ""
}

// happens is what goes on at the firm on a day. What can happen with money happens at both, or at one of them
// alone, and the other one must not notice.
func (f *firm) happens(day int) {
	f.t.Helper()
	only := func(name string, do func()) {
		if f.name == name {
			do()
		}
	}
	of := func(name string) string { return f.guests[name].id }
	bills := func(name string) []*billingv1.Invoice {
		res, err := f.billing.ListInvoices(f.ctx, &billingv1.ListInvoicesRequest{CustomerId: of(name)})
		f.ok("list the bills of "+name, err)
		return res.GetInvoices()
	}
	transfer := func(name string, n int64) {
		_, err := f.billing.RecordPayment(f.ctx, &billingv1.RecordPaymentRequest{CustomerId: of(name), Amount: euros(n), Method: billingv1.PaymentMethod_PAYMENT_METHOD_TRANSFER, Key: uuid.NewString()})
		f.ok("write a transfer of "+name+" down", err)
	}
	switch day {
	case 1:
		f.comes("Anna", f.small, "welcome", goodCard)
	case 2:
		f.comes("Bert", f.yearly, "", "")
	case 3:
		f.comes("Cleo", f.small, "", goodCard)
	case 4:
		_, err := f.billing.RemoveWay(f.guests["Cleo"].ctx, &billingv1.RemoveWayRequest{CustomerId: of("Cleo")}) // and pays nothing ever after
		f.ok("take the card away", err)
	case 5:
		transfer("Bert", f.year)
	case 6:
		f.comes("Dora", f.yearly, "welcome", goodCard)
	case 7:
		f.comes("Yves", f.small, "", goodCard)
	case 8:
		f.comes("Zoe", f.small, "", goodCard)
	case 9:
		f.comes("Nina", f.small, "", goodCard)
	case 10:
		f.payment = *f.row(f.orders("Dave", f.small, "", goodDebit)).PaymentID // Blue waits until it is there
	case 13:
		f.comes("Kim", f.small, "", goodCard)
	case 14:
		f.account.Arrive(f.payment)
	case 11:
		// Whoever does not sign in says it at the address of the firm that it is about.
		for _, who := range []string{"zoe", "nobody"} {
			_, err := f.billing.Withdraw(brands.With(f.t.Context(), f.at), &billingv1.WithdrawRequest{Name: who, Contract: "my hosting", Email: who + "@customers.example", Language: "en"})
			f.ok("withdraw", err)
		}
	case 15:
		for _, who := range []string{"yves", "nobody"} {
			_, err := f.billing.Cancel(brands.With(f.t.Context(), f.at), &billingv1.CancelRequest{Name: who, Contract: "Small hosting", Email: who + "@customers.example", Language: "en"})
			f.ok("cancel", err)
		}
	case 20:
		// More, as a customer, and with what is kept.
		g := f.guests["Anna"]
		q, err := f.s.QuoteAgain(g.ctx, &shopv1.QuoteAgainRequest{CustomerId: g.id, PriceId: f.yearly})
		f.ok("ask what one more costs", err)
		_, err = f.s.OrderAgain(g.ctx, &shopv1.OrderAgainRequest{CustomerId: g.id, Key: uuid.NewString(), PriceId: f.yearly, Gross: q.GetQuote().GetGross(), Facts: q.GetQuote().GetFacts(), Consents: q.GetQuote().GetConsents(), Begins: empty})
		f.ok("order one more", err)
	case 25:
		// Nobody can bill whoever says no more who they are.
		f.exec(`DELETE FROM buyers WHERE customer_id = $1`, uuid.MustParse(of("Kim")))
	case 30:
		id, _ := f.account.Payout()
		if id == "" {
			f.t.Error("nothing was paid out")
		}
	case 40:
		// A part of a bill comes back, as a transfer.
		_, err := f.billing.CreditInvoice(f.ctx, &billingv1.CreditInvoiceRequest{CustomerId: of("Bert"), InvoiceId: bills("Bert")[0].GetId(), Reason: "Sorry.", Lines: []*billingv1.CreditLine{{Line: 1, Amount: euros(f.year / 10)}}})
		f.ok("take a part of a bill back", err)
		_, err = f.billing.RecordRefund(f.ctx, &billingv1.RecordRefundRequest{CustomerId: of("Bert"), Amount: euros(f.year / 10), Method: billingv1.PaymentMethod_PAYMENT_METHOD_TRANSFER, Key: uuid.NewString()})
		f.ok("pay out", err)
	case 50:
		// Money that somebody sent too much stays with whom they sent it.
		transfer("Bert", 77)
		transfer("Yves", 55) // who has nothing any more
	case 58:
		// Red has said that it suspends somebody today.
		only("Blue", func() {
			rules := proto.CloneOf(f.letters)
			rules.SuspendDays = 0
			_, err := f.billing.SaveLateRules(f.ctx, &billingv1.SaveLateRulesRequest{Rules: rules})
			f.ok("suspend nobody", err)
		})
	case 59:
		only("Blue", func() {
			_, err := f.billing.SaveLateRules(f.ctx, &billingv1.SaveLateRulesRequest{Rules: f.letters})
			f.ok("suspend again", err)
		})
	case 60:
		anna, sub := f.guests["Anna"], f.contract("Anna")
		_, err := f.billing.PlanEnding(anna.ctx, &billingv1.PlanEndingRequest{CustomerId: anna.id, SubscriptionId: sub})
		f.ok("cancel something", err)
		_, err = f.billing.SayWhyItEnds(anna.ctx, &billingv1.SayWhyItEndsRequest{CustomerId: anna.id, SubscriptionId: sub, Words: "Not for me, " + f.name + "."})
		f.ok("say why", err)
	case 70:
		res, err := f.billing.ListGiveBacks(f.ctx, &billingv1.ListGiveBacksRequest{CustomerId: of("Dora")})
		f.ok("list the payments", err)
		p := res.GetPayments()[0]
		f.account.Dispute(f.paid(p.GetId()), p.GetAmount().GetUnits(), "fraudulent", false)
	case 75:
		// The bank's file has a payment without a word, and the staff know whose it is.
		f.bank([3]string{"Bert's bank", bertsBank, "thanks"})
		res, err := f.billing.ListBankEntries(f.ctx, &billingv1.ListBankEntriesRequest{})
		f.ok("list what came in", err)
		booked, err := f.billing.BookBankEntries(f.ctx, &billingv1.BookBankEntriesRequest{Bookings: []*billingv1.BankBooking{{EntryId: res.GetEntries()[0].GetId(), CustomerId: of("Bert")}}})
		if f.ok("book it", err); booked.GetBooked() != 1 {
			f.t.Errorf("it is not booked: %v", booked)
		}
	case 76:
		// The banks of both make the same table, and each firm has said what is in it.
		_, err := f.billing.LoadBankFile(f.ctx, &billingv1.LoadBankFileRequest{Content: []byte(table), Columns: &billingv1.BankColumns{Date: 1, Amount: 2, Payer: map[string]uint32{"Red": 3, "Blue": 4}[f.name]}})
		f.ok("load a table", err)
	case 77:
		res, err := f.billing.LoadBankFile(f.ctx, &billingv1.LoadBankFileRequest{Content: []byte(table)})
		f.ok("load a table that is known", err)
		f.sees("the table", res)
	case 80:
		_, err := f.s.AddUnwelcome(f.ctx, &shopv1.AddUnwelcomeRequest{Kind: shopv1.UnwelcomeKind_UNWELCOME_KIND_EMAIL, Value: "mallory@" + strings.ToLower(f.name) + ".example", Reason: "Never pays."})
		f.ok("take nothing from somebody", err)
	case 82:
		only("Blue", func() { f.payment = *f.row(f.orders("Mia", f.small, "", otherCard)).PaymentID })
	case 84:
		only("Blue", func() { f.account.Dispute(f.payment, f.month, "fraudulent", false) })
	case 85:
		only("Red", func() {
			_, err := f.s.SetShop(f.ctx, &shopv1.SetShopRequest{Settings: &shopv1.ShopSettings{Open: true, Looks: shopv1.ShopLooks_SHOP_LOOKS_SIGNS}})
			f.ok("look at what is strange", err)
			f.orders("Ned", f.small, "", otherCard)
		})
	case 87:
		only("Red", func() { f.orders("Mallory", f.small, "", goodCard) }) // whom only Blue does not want
	case 88:
		orders, err := f.s.ListOrders(f.ctx, &shopv1.ListOrdersRequest{})
		f.ok("list the orders", err)
		f.sees("the orders", orders)
	case 90:
		// The next number is above those of this firm, whatever the other one has given.
		only("Blue", func() { f.numbers(100, 100) })
	case 95:
		only("Blue", func() {
			made, err := f.sales.SetPrices(f.ctx, &salesv1.SetPricesRequest{ProductId: f.product, Prices: []*salesv1.NewPrice{{Period: salesv1.Period_PERIOD_MONTH, Amount: euros(f.month + 200), TaxIncluded: true}, {Period: salesv1.Period_PERIOD_YEAR, Amount: euros(f.year), TaxIncluded: true}}})
			f.ok("ask for more", err)
			prices := made.GetProduct().GetPrices()
			i := slices.IndexFunc(prices, func(p *salesv1.Price) bool { return p.GetPeriod() == salesv1.Period_PERIOD_MONTH })
			_, err = f.billing.StartPriceChange(f.ctx, &billingv1.StartPriceChangeRequest{FromPriceId: f.small, ToPriceId: prices[i].GetId(), StartsOn: timestamppb.New(f.now.AddDate(0, 0, 30))})
			f.ok("tell the customers", err)
		})
	case 108:
		only("Red", func() { f.numbers(50, 50) })
	case 110:
		// One of them does not know its numbers any more. Its customers are not billed, and nobody can order there.
		only("Blue", func() {
			f.exec(`UPDATE billing_settings SET automatic = false, restored_from = $2 WHERE seller_id = $1`, f.id, f.now)
		})
	case 112:
		only("Red", func() { f.orders("Rita", f.small, "", goodCard) })
	case 114:
		shop, err := f.s.ReadShop(f.ctx, &shopv1.ReadShopRequest{})
		f.ok("read the shop", err)
		f.sees("the shop", shop)
		has, err := f.sales.ListSubscriptions(f.ctx, &salesv1.ListSubscriptionsRequest{CustomerId: of("Nina")})
		f.ok("read what somebody has", err)
		f.sees("what somebody has", has)
		orders, err := f.s.ListOrders(f.ctx, &shopv1.ListOrdersRequest{})
		f.ok("list the orders", err)
		f.sees("the orders", orders)
	case 116:
		only("Blue", func() {
			_, err := f.billing.SetAutomaticBilling(f.ctx, &billingv1.SetAutomaticBillingRequest{Automatic: true, LeadDays: f.lead})
			f.ok("have bills come by themselves again", err)
		})
	}
}

const (
	bertsBank = "FR1420041010050500013M02606"
	table     = "Wann;Wieviel;Wer;Sonst\n04.01.2027;-5,00;Strom;Wasser\n"
	otherCard = "4000001240000000"
)

// sees keeps a page as it is now, for the end.
func (f *firm) sees(page string, m proto.Message) {
	f.early += f.now.Format(time.DateOnly) + ", " + page + ":\n" + plain(protojson.Format(m)) + "\n"
}

// bank loads the bank's file with payments of 42.00, each of a payer, from an account, with some words.
func (f *firm) bank(all ...[3]string) {
	f.t.Helper()
	var b strings.Builder
	b.WriteString(`<Document xmlns="urn:iso:std:iso:20022:tech:xsd:camt.053.001.02"><BkToCstmrStmt><Stmt><Acct><Id><IBAN>` + f.seller.GetBank().GetNumber() + `</IBAN></Id></Acct>`)
	for i, p := range all {
		fmt.Fprintf(&b, `<Ntry><Amt Ccy="EUR">42.00</Amt><CdtDbtInd>CRDT</CdtDbtInd><Sts>BOOK</Sts><BookgDt><Dt>%s</Dt></BookgDt><NtryDtls><TxDtls><RltdPties><Dbtr><Nm>%s</Nm></Dbtr><DbtrAcct><Id><IBAN>%s</IBAN></Id></DbtrAcct></RltdPties><RmtInf><Ustrd>%s</Ustrd></RmtInf></TxDtls></NtryDtls></Ntry>`,
			f.now.AddDate(0, 0, -i).Format(time.DateOnly), p[0], p[1], p[2])
	}
	_, err := f.billing.LoadBankFile(f.ctx, &billingv1.LoadBankFileRequest{Content: []byte(b.String() + `</Stmt></BkToCstmrStmt></Document>`)})
	f.ok("load the bank's file", err)
}

// arrives is what comes to the bank at the end, and is not booked: for a bill that is open, with the number of
// one that is paid, with nothing but the account from which it came, and with nothing but the sum.
func (f *firm) arrives() {
	f.t.Helper()
	id := f.guests["Dora"].id // who has no credit that would pay it at once
	draft, err := f.billing.SaveDraft(f.ctx, &billingv1.SaveDraftRequest{CustomerId: id, Lines: []*billingv1.InvoiceLine{{Description: "Work", Quantity: 1, Price: euros(4200), TaxIncluded: true}}})
	f.ok("write a bill", err)
	bill, err := f.billing.IssueInvoice(f.ctx, &billingv1.IssueInvoiceRequest{CustomerId: id, InvoiceId: draft.GetDetails().GetInvoice().GetId()})
	f.ok("issue it", err)
	f.bank([3]string{"Somebody", "", bill.GetDetails().GetInvoice().GetNumber()}, [3]string{"Somebody", "", "INV-2027-0001"}, [3]string{"Somebody", bertsBank, "of us"}, [3]string{"Somebody", "", "hello"})
}

func (f *firm) paid(attempt string) (id string) {
	f.t.Helper()
	f.ok("find a payment", f.st.Pool().QueryRow(f.t.Context(), `SELECT payment_id FROM payment_attempts WHERE id = $1`, uuid.MustParse(attempt)).Scan(&id))
	return id
}

// exports is the file with the books of a time, as a browser gets it.
func (f *firm) exports(first, last *timestamppb.Timestamp) *zip.Reader {
	f.t.Helper()
	server, mux := connect.NewServer(), http.NewServeMux()
	billingv1connect.RegisterBooksServiceHandler(server, f.billing)
	connecthttp.Mount(mux, server)
	ts := httptest.NewUnstartedServer(mux)
	ts.Config.BaseContext = func(net.Listener) context.Context { return f.ctx }
	ts.Start()
	defer ts.Close()
	stream, err := billingv1connect.NewBooksServiceClient(connect.NewClient(connecthttp.NewTransport(ts.Client(), ts.URL))).ExportBooks(f.t.Context(), &billingv1.ExportBooksRequest{First: first, Last: last, Papers: true})
	f.ok("export the books", err)
	var all bytes.Buffer
	for {
		r, err := stream.Receive()
		if errors.Is(err, io.EOF) {
			break
		}
		f.ok("receive the books", err)
		all.Write(r.GetPart())
	}
	z, err := zip.NewReader(bytes.NewReader(all.Bytes()), int64(all.Len()))
	f.ok("open the books", err)
	return z
}

// madeUp are the IDs, links and numbers that are different each time that something happens.
var madeUp = []struct{ of, to string }{
	{`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`, "ID"},
	{`https://panel\.(example\.com|blue\.example)`, "https://PANEL"},
	{`/(pay|store/done|store/order)/[A-Za-z0-9_-]+`, "/$1/TOKEN"},
	{`\b[2-9A-HJ-NP-TV-Z]{4}-[2-9A-HJ-NP-TV-Z]{4}\b`, "ORDER"},
	{`"(sha256|payCode|token)": *"[^"]*"`, "$1"},
	{`\bproject\d+\b`, "PROJECT"},
}

func plain(text string) string {
	for _, m := range madeUp {
		text = regexp.MustCompile(m.of).ReplaceAllString(text, m.to)
	}
	return text
}

// all is everything that the staff can read of the firm, and that its customers can: page by page.
func (f *firm) all() map[string]string {
	f.t.Helper()
	slices.Sort(f.read) // those of a day are in no order
	out := map[string]string{"letters": strings.Join(f.read, "\n\n"), "pages on the way": f.early}
	says := func(page string, m proto.Message, err error) {
		f.t.Helper()
		f.ok("read "+page, err)
		b, err := protojson.MarshalOptions{Multiline: true}.Marshal(m)
		f.ok("write "+page, err)
		out[page] += plain(string(b)) + "\n"
	}
	bills, err := f.billing.ListAllInvoices(f.ctx, &billingv1.ListAllInvoicesRequest{})
	says("bills", bills, err)
	for _, i := range bills.GetInvoices() {
		d, err := f.billing.ReadAnyInvoice(f.ctx, &billingv1.ReadAnyInvoiceRequest{InvoiceId: i.GetId()})
		says("each bill", d, err)
	}
	first, last := timestamppb.New(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)), timestamppb.New(time.Date(2027, 12, 31, 0, 0, 0, 0, time.UTC))
	for _, file := range f.exports(first, last).File {
		r, err := file.Open()
		f.ok("open "+file.Name, err)
		b, err := io.ReadAll(r)
		f.ok("read "+file.Name, err)
		if strings.HasPrefix(file.Name, "papers/") {
			out["papers"] += file.Name + "\n"
			continue
		}
		out[file.Name] = string(b)
		if file.Name == "ledger.csv" {
			// What happened at the same moment is in no order.
			lines := strings.Split(string(b), "\n")
			for i, l := range lines {
				_, lines[i], _ = strings.Cut(l, ",")
			}
			slices.Sort(lines)
			out[file.Name] = strings.Join(lines, "\n")
		}
	}
	figures, err := f.billing.ReadFigures(f.ctx, &billingv1.ReadFiguresRequest{First: first, Last: last})
	says("figures for the tax office", figures, err)
	distance, err := f.billing.ReadDistanceSales(f.ctx, &billingv1.ReadDistanceSalesRequest{})
	says("distance sales", distance, err)
	numbers, err := f.billing.ReadNumbers(f.ctx, &billingv1.ReadNumbersRequest{})
	says("numbers", numbers, err)
	late, err := f.billing.ListLate(f.ctx, &billingv1.ListLateRequest{})
	says("late bills", late, err)
	renewals, err := f.billing.ReadRenewals(f.ctx, &billingv1.ReadRenewalsRequest{})
	says("renewals", renewals, err)
	endings, err := f.billing.ListEndings(f.ctx, &billingv1.ListEndingsRequest{})
	says("endings", endings, err)
	ended, err := f.billing.ListEnded(f.ctx, &billingv1.ListEndedRequest{})
	says("ended projects", ended, err)
	settings, err := f.billing.ReadBillingSettings(f.ctx, &billingv1.ReadBillingSettingsRequest{})
	says("settings", settings, err)
	gateway, err := f.billing.ReadGateway(f.ctx, &billingv1.ReadGatewayRequest{})
	says("Stripe", gateway, err)
	money, err := f.billing.ReadGatewayMoney(f.ctx, &billingv1.ReadGatewayMoneyRequest{})
	says("Stripe", money, err)
	entries, err := f.billing.ListBankEntries(f.ctx, &billingv1.ListBankEntriesRequest{})
	says("the bank", entries, err)
	withdrawals, err := f.billing.ListWithdrawals(f.ctx, &billingv1.ListWithdrawalsRequest{})
	says("withdrawals", withdrawals, err)
	cancellations, err := f.billing.ListCancellations(f.ctx, &billingv1.ListCancellationsRequest{})
	says("cancellations", cancellations, err)
	changes, err := f.billing.ListPriceChanges(f.ctx, &billingv1.ListPriceChangesRequest{})
	says("changes of prices", changes, err)
	warnings, err := f.billing.ListFraudWarnings(f.ctx, &billingv1.ListFraudWarningsRequest{})
	says("warnings of banks", warnings, err)
	unwelcome, err := f.s.ListUnwelcome(f.ctx, &shopv1.ListUnwelcomeRequest{})
	says("those who are not welcome", unwelcome, err)
	orders, err := f.s.ListOrders(f.ctx, &shopv1.ListOrdersRequest{})
	says("orders", orders, err)
	shop, err := f.s.ReadShop(f.ctx, &shopv1.ReadShopRequest{})
	says("the shop", shop, err)
	products, err := f.sales.ListProducts(f.ctx, &salesv1.ListProductsRequest{})
	says("products", products, err)
	vouchers, err := f.sales.ListVouchers(f.ctx, &salesv1.ListVouchersRequest{})
	says("vouchers", vouchers, err)
	terms, err := f.sales.ListTerms(f.ctx, &salesv1.ListTermsRequest{})
	says("terms", terms, err)
	taxes, err := f.sales.ReadTaxes(f.ctx, &salesv1.ReadTaxesRequest{})
	says("taxes", taxes, err)
	seller, err := f.sales.ReadSeller(f.ctx, &salesv1.ReadSellerRequest{})
	says("the seller", seller, err)
	front, err := f.s.ReadShopfront(brands.With(f.t.Context(), f.at), &shopv1.ReadShopfrontRequest{})
	says("the shop's front", front, err)
	for _, name := range f.names {
		g := f.guests[name]
		account, err := f.billing.ReadAccount(g.ctx, &billingv1.ReadAccountRequest{CustomerId: g.id})
		says("accounts", account, err)
		has, err := f.sales.ListSubscriptions(g.ctx, &salesv1.ListSubscriptionsRequest{CustomerId: g.id})
		says("what customers have", has, err)
		way, err := f.billing.ReadWay(g.ctx, &billingv1.ReadWayRequest{CustomerId: g.id})
		says("ways to pay", way, err)
	}
	return out
}

// lived has firms live side by side in one installation for some months, and returns what each of them reads
// then, what the staff were told, and what a reseller among them was.
func lived(t *testing.T, firms ...*firm) (all []map[string]string, told, theirs []string) {
	t.Helper()
	h := newServices(t)
	h.valid = true
	withHost(h)
	t.Cleanup(func() {
		if t.Failed() && h.logged.Len() > 0 {
			t.Logf("%s, with %d firms: %s", h.now.Format(time.DateOnly), len(firms), h.logged.String())
		}
	})
	for i, f := range firms {
		f.settles(h, i == 0)
	}
	h.sees = func(brand uuid.UUID, m mailer.Email) {
		i := slices.IndexFunc(firms, func(f *firm) bool { return cmp.Or(f.at.ID, brands.First) == brand })
		if i < 0 {
			t.Errorf("an email of nobody's to %s: %s", m.To, m.Subject)
			return
		}
		files := make([]string, len(m.Files))
		for n, f := range m.Files {
			files[n] = f.Name
		}
		firms[i].read = append(firms[i].read, h.now.Format(time.DateOnly)+" "+plain(fmt.Sprintf("From: %s <%s>\nTo: %s\nSubject: %s\nFiles: %v\n\n%s", m.From, m.ReplyTo, m.To, m.Subject, files, m.Text)))
	}
	for day := 1; day <= 160; day++ {
		h.pass(1)
		for _, f := range firms {
			f.happens(day)
			_, err := h.billing.SayTransfersBooked(f.ctx, &billingv1.SayTransfersBookedRequest{})
			h.ok("say that all is booked", err)
			_, err = h.billing.AskGateway(f.ctx, &billingv1.AskGatewayRequest{})
			h.ok("ask Stripe what is new", err)
		}
		h.ok("look after the orders", h.s.Tend(t.Context()))
		h.ok("make the sites", h.s.MakeSites(t.Context()))
		h.ok("bill all", h.billing.Round(t.Context()))
		h.ok("look at the withdrawals", h.billing.LookAtWithdrawals(t.Context()))
		h.ok("look at the cancellations", h.billing.LookAtCancellations(t.Context()))
		h.delivers()
	}
	ledgertest.Check(t, h.st.Pool(), "at the end")
	// They would come in either order, and nothing could be compared.
	if same := h.tells(`SELECT coalesce(string_agg(x.day, ', '), '') FROM (SELECT s.legal_name || ' on ' || i.issued_on AS day FROM invoices i JOIN sellers s ON s.id = i.seller_id
		WHERE i.number IS NOT NULL GROUP BY s.legal_name, i.issued_on, i.kind HAVING count(DISTINCT i.customer_id) > 1) x`); same != "" {
		t.Fatalf("two customers get bills on one day: %s. Let one of them order on another day", same)
	}
	for _, f := range firms {
		f.arrives()
	}
	for _, f := range firms {
		all = append(all, f.all())
	}
	for i, s := range h.texts {
		h.texts[i] = plain(s)
	}
	slices.Sort(h.texts)
	for _, s := range h.theirs {
		if i := slices.IndexFunc(firms, func(f *firm) bool { return f.resold && f.reseller == s.to }); i < 0 {
			t.Errorf("an email about sales to nobody's reseller: %s", s.text)
		}
		theirs = append(theirs, plain(s.text))
	}
	slices.Sort(theirs)
	return all, h.texts, theirs
}

// TestTwoFirms: two firms in one installation end up with the same bills, books, numbers and letters as if each
// were alone, also if one of them is a reseller. Whatever forgets to ask whose something is shows up here.
func TestTwoFirms(t *testing.T) {
	worlds := []struct {
		name  string
		firms []*firm
		all   []map[string]string
		told  []string
		// theirs is what the reseller was told.
		theirs []string
	}{{name: "Red", firms: []*firm{red()}}, {name: "Blue", firms: []*firm{blue()}}, {name: "both", firms: []*firm{red(), blue()}}, {name: "with a reseller", firms: []*firm{red(), resold(blue())}}}
	if !t.Run("live", func(t *testing.T) {
		for i := range worlds {
			w := &worlds[i]
			t.Run(w.name, func(t *testing.T) {
				t.Parallel()
				w.all, w.told, w.theirs = lived(t, w.firms...)
			})
		}
	}) {
		return
	}
	told := worlds[2].told
	toldAlone := slices.Concat(worlds[0].told, worlds[1].told)
	for i, alone := range worlds[:2] {
		name := alone.name
		for page, want := range alone.all[0] {
			if len(want) < 20 && !slices.Contains([]string{"changes of prices", "warnings of banks"}, page) {
				t.Errorf("%s: of %s, there is nothing to compare: %s", name, page, want)
			}
			for _, w := range worlds[2:] {
				got, want := w.all[i][page], want
				if w.firms[i].resold {
					want = hostsAdvice.ReplaceAllString(want, "") // a reseller has no servers and backups
				} else if w.firms[1].resold && page == "terms" {
					want = regexp.MustCompile(`("customers": +)10`).ReplaceAllString(want, "${1}11") // the reseller is one, too
				}
				if got != want {
					t.Errorf("%s, %s, reads something else about %s than when it is alone:\n%s", name, w.name, page, differs(want, got))
				}
			}
		}
	}
	// What is about the sales of a reseller, only they hear, and the host as much as when it is alone.
	resells := worlds[3]
	for i, text := range resells.theirs {
		if strings.Contains(text, "/console/sales") && !strings.Contains(text, "?firm=ID") {
			t.Errorf("a letter to the reseller leads to no firm:\n%s", text)
		}
		resells.theirs[i] = strings.ReplaceAll(text, "?firm=ID", "")
	}
	for who, l := range map[string][2][]string{"the reseller": {worlds[1].told, resells.theirs}, "the host": {worlds[0].told, resells.told}} {
		if want, got := strings.Join(l[0], "\n"), strings.Join(l[1], "\n"); got != want {
			t.Errorf("%s hears something else:\n%s", who, differs(want, got))
		}
	}
	// Where there are two, each letter to the staff says which it is about, and leads to its pages.
	about := regexp.MustCompile(`^(Red|Blue) Hosting: ((?s:.*?))\n\nThis is about the sales of (Red|Blue) Hosting\.\n`)
	for i, text := range told {
		m := about.FindStringSubmatch(text)
		if m == nil || m[1] != m[3] || strings.Contains(text, map[string]string{"Red": " Blue", "Blue": " Red"}[m[1]]) ||
			strings.Contains(text, "/console/sales") && !strings.Contains(text, "?firm=ID") {
			t.Errorf("a letter to the staff about the wrong firm, or about none:\n%s", text)
			continue
		}
		told[i] = strings.ReplaceAll(about.ReplaceAllString(text, "$2\n"), "?firm=ID", "")
	}
	for i, text := range toldAlone {
		toldAlone[i] = strings.TrimPrefix(text, "Innkeeper: ")
	}
	slices.Sort(told)
	slices.Sort(toldAlone)
	if got, want := strings.Join(told, "\n"), strings.Join(toldAlone, "\n"); got != want {
		t.Errorf("the staff hear something else:\n%s", differs(want, got))
	}
}

// hostsAdvice is what a shop needs that is up to whoever has the servers.
var hostsAdvice = regexp.MustCompile(`(?s),\s*\{\s*"kind":\s*"NEED_KIND_(BACKUPS|PREPARED)".*?\}`)

// differs shows the first lines that are not the same.
func differs(want, got string) string {
	a, b := strings.Split(want, "\n"), strings.Split(got, "\n")
	for i := range max(len(a), len(b)) {
		if i >= len(a) || i >= len(b) || a[i] != b[i] {
			from, end := max(i-4, 0), i+8
			return fmt.Sprintf("line %d of %d and %d\nalone:\n%s\ntogether:\n%s", i+1, len(a), len(b), strings.Join(a[min(from, len(a)):min(end, len(a))], "\n"), strings.Join(b[min(from, len(b)):min(end, len(b))], "\n"))
		}
	}
	return ""
}

// TestWithdrawAtTheOtherFirm: whoever withdraws at the address of the wrong firm has not withdrawn from anything
// there, even with the number of their order. The staff of that firm hear of it, and nothing ends.
func TestWithdrawAtTheOtherFirm(t *testing.T) {
	h := newServices(t)
	h.valid = true
	withHost(h)
	one, two := red(), blue()
	one.settles(h, true)
	two.settles(h, false)
	one.comes("Zoe", one.small, "", goodCard)
	number := h.tells(`SELECT number FROM orders`)
	for _, email := range []string{"zoe@customers.example", "somebody@else.example"} {
		_, err := h.billing.Withdraw(brands.With(t.Context(), two.at), &billingv1.WithdrawRequest{Name: "Zoe", Contract: "the order " + number, Email: email, Language: "en"})
		h.ok("withdraw", err)
	}
	for range 3 {
		h.look()
		h.pass(1)
	}
	for f, want := range map[*firm]int{one: 0, two: 2} {
		res, err := h.billing.ListWithdrawals(f.ctx, &billingv1.ListWithdrawalsRequest{})
		if h.ok("list the withdrawals", err); len(res.GetWithdrawals()) != want {
			t.Errorf("%s has %d, want %d", f.name, len(res.GetWithdrawals()), want)
		}
		for _, w := range res.GetWithdrawals() {
			if w.GetCustomerId() != "" || w.GetCarriedOut() {
				t.Errorf("%s knows whose it is: %v", f.name, w)
			}
		}
	}
	one.contract("Zoe") // is still there
}

// TestOneAccountForEachFirm: what moves at Stripe is in the books of one firm.
func TestOneAccountForEachFirm(t *testing.T) {
	h := newServices(t)
	one, two := red(), blue()
	one.settles(h, true)
	two.settles(h, false)
	_, err := h.billing.DisconnectGateway(two.ctx, &billingv1.DisconnectGatewayRequest{})
	h.ok("disconnect", err)
	connects := func(f *firm) error {
		_, err := h.billing.ConnectGateway(two.ctx, &billingv1.ConnectGatewayRequest{Service: "stripe", PublicKey: f.public, SecretKey: f.secret})
		return err
	}
	h.code("the account of the other firm", connects(one), connect.CodeFailedPrecondition, "another firm here is connected with this account")
	h.ok("connect its own again", connects(two))
	// Once the other one has left it, it is free.
	_, err = h.billing.DisconnectGateway(two.ctx, &billingv1.DisconnectGatewayRequest{})
	h.ok("disconnect", err)
	_, err = h.billing.DisconnectGateway(one.ctx, &billingv1.DisconnectGatewayRequest{})
	h.ok("disconnect the first one", err)
	h.ok("connect what nobody has", connects(one))
	for _, f := range []*firm{one, two} {
		got, err := h.billing.ReadGateway(f.ctx, &billingv1.ReadGatewayRequest{})
		if h.ok("read the account", err); (got.GetGateway().GetAccountId() == stripetest.Account) != (f == two) {
			t.Errorf("%s is connected with %q", f.name, got.GetGateway().GetAccountId())
		}
	}
}
