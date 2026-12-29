// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/ledger/ledgertest"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// TestFromFirmToFirm: a customer goes from one firm to the other once nothing runs and nothing is owed. What they
// had stays with the first one, also if a bank takes the money for it back long after.
func TestFromFirmToFirm(t *testing.T) {
	h := newServices(t)
	h.valid = true
	withHost(h)
	one, two := red(), blue()
	one.settles(h, true)
	two.settles(h, false)
	one.comes("Zoe", one.small, "", goodCard)
	one.comes("Anna", one.small, "", goodCard)
	zoe := one.guests["Zoe"]
	id := uuid.MustParse(zoe.id)
	of := func(customer string) *billingv1.ReadAccountRequest {
		return &billingv1.ReadAccountRequest{CustomerId: customer}
	}
	goes := func(brand uuid.UUID) error {
		return h.st.Tx(t.Context(), func(q *db.Queries) error {
			org, err := q.LockCustomer(t.Context(), id)
			if err != nil {
				return err
			}
			if err := sellers.Goes(t.Context(), q, org, brand, h.now); err != nil {
				return err
			}
			return q.SetBrandOfCustomer(t.Context(), db.SetBrandOfCustomerParams{ID: id, BrandID: brand})
		})
	}
	credit := func() int64 {
		res, err := h.billing.ReadAccount(h.ctx, of(zoe.id))
		h.ok("read the account", err)
		var n int64
		for _, b := range res.GetBalances() {
			n += b.GetCredit().GetUnits() - b.GetOwed().GetUnits()
		}
		return n
	}

	// No shop sells what the other one does, to nobody, though everybody can read its prices there.
	for _, f := range []*firm{one, two} {
		other := two
		if f == two {
			other = one
		}
		_, err := h.s.Quote(brands.With(t.Context(), f.at), &shopv1.QuoteRequest{PriceId: other.small, Language: "en"})
		h.code("ask "+f.name+" for a price of "+other.name, err, connect.CodeFailedPrecondition, "not on sale")
	}
	_, err := h.s.QuoteAgain(zoe.ctx, &shopv1.QuoteAgainRequest{CustomerId: zoe.id, PriceId: two.small})
	h.code("ask for more, of the other firm", err, connect.CodeFailedPrecondition, "not on sale")

	// What they have can become something of the same firm, and nothing of the other.
	can, err := h.billing.ListChoices(one.ctx, &billingv1.ListChoicesRequest{CustomerId: zoe.id, SubscriptionId: one.contract("Zoe")})
	h.ok("list what it can become", err)
	if len(can.GetChoices()) == 0 {
		t.Error("it can become nothing")
	}
	for _, c := range can.GetChoices() {
		if of := h.one(`SELECT p.seller_id FROM product_prices c JOIN products p ON p.id = c.product_id WHERE c.id = $1`, c.GetPrice().GetId()); of != one.id {
			t.Errorf("it can become %s of another firm", c.GetProductName())
		}
	}
	_, err = h.billing.ChangeSubscription(one.ctx, &billingv1.ChangeSubscriptionRequest{CustomerId: zoe.id, SubscriptionId: one.contract("Zoe"), PriceId: two.yearly, AtOnce: true})
	h.code("have it become something of the other firm", err, connect.CodeFailedPrecondition, "")

	h.code("go with a product", goes(two.at.ID), connect.CodeFailedPrecondition, "still has a product")
	h.pass(5)
	_, err = h.billing.EndSubscription(one.ctx, &billingv1.EndSubscriptionRequest{CustomerId: zoe.id, SubscriptionId: one.contract("Zoe"), KeepProject: true})
	h.ok("end what they have", err)
	if credit() <= 0 {
		t.Fatalf("their credit is %d after what they had ended early", credit())
	}
	h.code("go with money of theirs", goes(two.at.ID), connect.CodeFailedPrecondition, "still has open bills, or credit")
	payments, err := h.billing.ListGiveBacks(one.ctx, &billingv1.ListGiveBacksRequest{CustomerId: zoe.id})
	h.ok("list the payments", err)
	paid := one.paid(payments.GetPayments()[0].GetId())
	_, err = h.billing.GiveBack(one.ctx, &billingv1.GiveBackRequest{CustomerId: zoe.id, PaymentId: payments.GetPayments()[0].GetId(), Amount: euros(credit()), Key: uuid.NewString()})
	h.ok("give the rest back", err)
	// Something that nobody wrote yet goes with nobody.
	_, err = h.billing.SaveDraft(one.ctx, &billingv1.SaveDraftRequest{CustomerId: zoe.id, Lines: []*billingv1.InvoiceLine{{Description: "Work", Quantity: 1, Price: euros(1000), TaxIncluded: true}}})
	h.ok("begin a bill", err)
	h.ok("go where the same firm sells", goes(brands.First))
	if h.count(`SELECT count(*) FROM buyers WHERE customer_id = $1`, id) != 1 {
		t.Fatal("within one firm, what they entered is gone")
	}
	h.ok("go to the other firm", goes(two.at.ID))

	// The next firm asks for everything anew, and has nothing of the first one's.
	zoe.ctx = brands.With(zoe.ctx, two.at)
	buyer, err := h.sales.ReadBuyer(zoe.ctx, &salesv1.ReadBuyerRequest{CustomerId: zoe.id})
	if h.ok("read their billing details", err); buyer.GetBuyer() != nil {
		t.Errorf("their billing details went along: %v", buyer.GetBuyer())
	}
	way, err := h.billing.ReadWay(zoe.ctx, &billingv1.ReadWayRequest{CustomerId: zoe.id})
	if h.ok("read their way to pay", err); way.GetWay() != nil || !way.GetOffered() {
		t.Errorf("their way to pay = %v", way)
	}
	_, err = h.sales.SaveBuyer(zoe.ctx, &salesv1.SaveBuyerRequest{CustomerId: zoe.id, Buyer: &salesv1.Buyer{Name: "Zoe", Email: "zoe@customers.example", Address: &salesv1.PostalAddress{Lines: []string{"1 Quay"}, City: "Dublin", Country: "IE"}}})
	h.ok("say who they are again", err)
	start := func(product, price string) error {
		_, err := h.sales.StartSubscription(h.ctx, &salesv1.StartSubscriptionRequest{CustomerId: zoe.id, ProductId: product, PriceId: price})
		return err
	}
	h.code("sell them something of the first one", start(one.product, one.small), connect.CodeFailedPrecondition, "buys from another firm here")
	h.ok("sell them something", start(two.product, two.small))
	_, err = h.billing.BillNow(two.ctx, &billingv1.BillNowRequest{CustomerId: zoe.id})
	h.ok("bill it", err)

	// They read what they had from both, and the firms have it apart.
	bills, err := h.billing.ListInvoices(zoe.ctx, &billingv1.ListInvoicesRequest{CustomerId: zoe.id})
	h.ok("list the bills", err)
	var from []string
	for _, b := range bills.GetInvoices() {
		from = append(from, b.GetSellerName())
		if _, err := h.billing.ReadInvoice(zoe.ctx, &billingv1.ReadInvoiceRequest{CustomerId: zoe.id, InvoiceId: b.GetId()}); err != nil {
			t.Errorf("read %s of %s: %v", b.GetNumber(), b.GetSellerName(), err)
		}
	}
	slices.Sort(from)
	if want := []string{"Blue Hosting", "Red Hosting", "Red Hosting"}; !slices.Equal(from, want) {
		t.Errorf("their bills are from %v, want %v", from, want)
	}
	if n := -credit(); n != two.month {
		t.Errorf("they owe %d here, want %d", n, two.month)
	}

	account, err := h.billing.ReadAccount(two.ctx, of(zoe.id))
	if h.ok("read the account with the second firm", err); len(account.GetMovements()) != 1 {
		t.Errorf("with the second firm, there moved %v", account.GetMovements())
	}
	back, err := h.billing.ListGiveBacks(two.ctx, &billingv1.ListGiveBacksRequest{CustomerId: zoe.id})
	if h.ok("list what the second firm can give back", err); len(back.GetPayments()) != 0 {
		t.Errorf("the second firm can give back %v", back.GetPayments())
	}

	// Later, the bank takes the money for the first bill back. That is the first firm's, and the bill is open
	// again there.
	h.pass(20)
	n := payments.GetPayments()[0].GetAmount().GetUnits()
	h.exec(`UPDATE organizations SET new_until = $2 WHERE id = $1`, id, h.now.AddDate(0, 0, 9))
	project := h.one(`INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, customer_id, created_at, updated_at) SELECT 'zoes', id, 100, 1073741824, 100, $1, now(), now() FROM nodes LIMIT 1 RETURNING id`, id)
	one.account.Dispute(paid, n, "fraudulent", false)
	_, err = h.billing.AskGateway(one.ctx, &billingv1.AskGatewayRequest{})
	h.ok("ask Stripe what is new", err)
	// That a stolen card may have paid the first firm stops nothing that the second one sells them.
	if h.count(`SELECT count(*) FROM fraud_warnings`) != 1 || h.count(`SELECT count(*) FROM suspensions WHERE account_id = $1`, project) != 0 {
		t.Error("a warning about the first firm's money stops what the second one sells")
	}
	h.ok("look after the bills", h.billing.Round(t.Context()))
	if n := -credit(); n != two.month {
		t.Errorf("they owe the second firm %d after the bank took the money of the first one back, want %d", n, two.month)
	}
	numbers := func(f *firm) (all []string) {
		late, err := h.billing.ListLate(f.ctx, &billingv1.ListLateRequest{})
		h.ok("list what is late", err)
		for _, b := range late.GetBills() {
			if b.GetCustomerId() == zoe.id {
				all = append(all, b.GetNumber())
			}
		}
		return all
	}
	first := numbers(one)
	if len(first) != 1 || len(numbers(two)) != 1 {
		t.Errorf("late are %v with the first firm, and %v with the second", first, numbers(two))
	}

	// Money that comes to a bank is for bills of that firm, and for nobody whom it does not know.
	book := func(f *firm, customer, invoice string) *billingv1.BookBankEntriesResponse {
		f.bank([3]string{"Somebody", "", uuid.NewString()})
		entries, err := h.billing.ListBankEntries(f.ctx, &billingv1.ListBankEntriesRequest{})
		h.ok("list what came in", err)
		got, err := h.billing.BookBankEntries(f.ctx, &billingv1.BookBankEntriesRequest{Bookings: []*billingv1.BankBooking{{EntryId: entries.GetEntries()[0].GetId(), CustomerId: customer, InvoiceId: invoice}}})
		h.ok("book", err)
		return got
	}
	if got := book(two, one.guests["Anna"].id, ""); got.GetBooked() != 0 || len(got.GetProblems()) != 1 || got.GetProblems()[0].GetProblem() != "Anna Red buys from another firm here, and has no bills of this one" {
		t.Errorf("book the money of one firm for a customer of the other = %v", got)
	}
	if got := book(two, zoe.id, invoiceOf(t, h, one, first[0])); got.GetBooked() != 0 {
		t.Errorf("book the money of one firm for a bill of the other = %v", got)
	}
	if got := book(one, zoe.id, invoiceOf(t, h, one, first[0])); got.GetBooked() != 1 {
		t.Errorf("book money for a bill from before = %v", got)
	}
	if n := numbers(one); len(n) != 0 {
		t.Errorf("late with the first firm are still %v", n)
	}
	if n := -credit(); n != two.month {
		t.Errorf("they owe the second firm %d after they paid the first one, want %d", n, two.month)
	}
	// What was too much is with the first firm, and goes back from there.
	res, err := h.billing.ReadAccount(h.ctx, of(zoe.id))
	h.ok("read the account", err)
	if o := res.GetOthers(); len(o) != 1 || o[0].GetSellerName() != "Red Hosting" || len(o[0].GetBalances()) != 1 || o[0].GetBalances()[0].GetCredit().GetUnits() != 4200-n {
		t.Fatalf("what is open with the first firm = %v", o)
	}
	pay := func(f *firm) error {
		_, err := h.billing.RecordRefund(f.ctx, &billingv1.RecordRefundRequest{CustomerId: zoe.id, Amount: euros(4200 - n), Method: billingv1.PaymentMethod_PAYMENT_METHOD_TRANSFER, Key: uuid.NewString()})
		return err
	}
	h.code("pay it out from the second firm", pay(two), connect.CodeFailedPrecondition, "of credit")
	h.ok("pay it out from the first firm", pay(one))
	if res, err = h.billing.ReadAccount(h.ctx, of(zoe.id)); len(res.GetOthers()) != 0 || err != nil {
		t.Errorf("open with the first firm is still %v, %v", res.GetOthers(), err)
	}
	// The first firm takes a part of its bill back. That is a paper of its own, with its next number, and it writes that
	// itself.
	h.delivers()
	h.sees = func(brand uuid.UUID, m mailer.Email) {
		if brand != brands.First || m.From != "Red Hosting" || !strings.HasPrefix(m.Subject, "Credit note CN-2027-") {
			t.Errorf("%q goes to %s from %q of the brand %s", m.Subject, m.To, m.From, brand)
		}
	}
	half := func(f *firm, number string) *billingv1.InvoiceDetails {
		res, err := h.billing.CreditInvoice(f.ctx, &billingv1.CreditInvoiceRequest{CustomerId: zoe.id, InvoiceId: invoiceOf(t, h, f, number), Reason: "We talked.", Lines: []*billingv1.CreditLine{{Line: 1, Amount: euros(100)}}})
		h.ok("take a part of a bill back", err)
		return res.GetDetails()
	}
	note := half(one, first[0])
	if s := note.GetParties().GetSeller(); s.GetName() != "Red Hosting GmbH" || s.GetTradeName() != "Red Hosting" || s.GetEmail() != "hello@red.example" || s.GetBank().GetNumber() != one.seller.GetBank().GetNumber() || note.GetInvoice().GetSellerId() != one.id.String() {
		t.Errorf("the credit note is from %v", s)
	}
	h.delivers()
	h.sees = nil
	if again := half(two, numbers(two)[0]); again.GetParties().GetSeller().GetName() != "Blue Hosting Limited" {
		t.Errorf("that of the second firm is from %v", again.GetParties().GetSeller())
	}
	ledgertest.Check(t, h.st.Pool(), "after somebody went from one firm to the other")
}

// invoiceOf is the ID of a firm's bill.
func invoiceOf(t *testing.T, h *openShop, f *firm, number string) string {
	t.Helper()
	res, err := h.billing.ListAllInvoices(f.ctx, &billingv1.ListAllInvoicesRequest{Search: number})
	h.ok("find a bill", err)
	if len(res.GetInvoices()) != 1 {
		t.Fatalf("%d bills have the number %s", len(res.GetInvoices()), number)
	}
	return res.GetInvoices()[0].GetId()
}
