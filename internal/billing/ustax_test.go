// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/pay/stripe/stripetest"
)

// american has Stripe say the taxes for buyers in the USA, and returns a customer there.
func american(t *testing.T, state, zip string) (*harness, uuid.UUID) {
	t.Helper()
	h := newHarness(t)
	h.bank = rates(h.now.Format(time.DateOnly), "USD", "1.25")
	_, err := h.connect(stripetest.RealPublic, stripetest.RealKey)
	h.ok("connect Stripe", err)
	_, err = h.s.SetUsTaxes(h.ctx, &billingv1.SetUsTaxesRequest{On: true})
	h.ok("have Stripe say the taxes", err)
	c := h.customer("Carols Tacos LLC")
	h.moves(c, state, zip)
	return h, c
}

// moves has a customer live in the USA.
func (h *harness) moves(customer uuid.UUID, state, zip string) {
	h.t.Helper()
	h.exec(`UPDATE buyers SET country = 'US', region = $2, postcode = $3, city = 'Somewhere', firm = true WHERE customer_id = $1`, customer, state, zip)
}

func dollars(text string, n int64, byHand bool) *billingv1.InvoiceLine {
	return &billingv1.InvoiceLine{Description: text, Quantity: 1, Price: units(n, "USD"), ByHand: byHand}
}

func (h *harness) tryDraft(customer uuid.UUID, lines ...*billingv1.InvoiceLine) (*billingv1.InvoiceDetails, error) {
	res, err := h.s.SaveDraft(h.ctx, &billingv1.SaveDraftRequest{CustomerId: customer.String(), Lines: lines})
	return res.GetDetails(), err
}

func (h *harness) issue(customer uuid.UUID, draft *billingv1.InvoiceDetails) (*billingv1.InvoiceDetails, error) {
	res, err := h.s.IssueInvoice(h.ctx, &billingv1.IssueInvoiceRequest{CustomerId: customer.String(), InvoiceId: draft.GetInvoice().GetId()})
	return res.GetDetails(), err
}

func TestTaxOfTexas(t *testing.T) {
	h, carol := american(t, "Texas", "78701")
	d, err := h.tryDraft(carol, dollars("Hosting", 2000, false), dollars("Moving a site", 5000, true), dollars("Backups", 1000, false))
	h.ok("save a draft", err)
	if d.GetInvoice().GetTax().GetUnits() != 198 { // 6.25% and twice 1%, on 80% of 30 dollars
		t.Errorf("the draft has %v of tax", d.GetInvoice().GetTax())
	}
	asked := h.stripe.Calculations()
	d, err = h.issue(carol, d)
	h.ok("issue the bill", err)
	if h.stripe.Calculations() != asked+1 {
		t.Errorf("asked %d times for one bill", h.stripe.Calculations()-asked)
	}
	x := d.GetTaxes()
	if len(x) != 2 || x[0].GetTax().GetKind() != salesv1.SaleKind_SALE_KIND_ASKED || x[0].GetNet().GetUnits() != 3000 || x[0].GetAmount().GetUnits() != 198 || x[1].GetNet().GetUnits() != 5000 || x[1].GetAmount().GetUnits() != 0 {
		t.Fatalf("the taxes: %v", x)
	}
	if p := x[0].GetPlaces(); len(p) != 3 || p[0].GetPlace() != "Texas" || p[0].GetRate() != "6.25" || p[0].GetOn().GetUnits() != 2400 || p[0].GetAmount().GetUnits() != 150 {
		t.Errorf("the places: %v", p)
	}
	if d.GetInvoice().GetGross().GetUnits() != 8198 || h.owesIn(carol, "USD") != 8198 || d.GetHomeTax() != nil {
		t.Errorf("the bill: %v, and at home %v", d.GetInvoice(), d.GetHomeTax())
	}
	// The paper names the places, and has no data of the European standard.
	pdf, err := h.s.ReadPaper(h.ctx, &billingv1.ReadPaperRequest{CustomerId: carol.String(), InvoiceId: d.GetInvoice().GetId()})
	h.ok("read the paper", err)
	if !bytes.HasPrefix(pdf.GetPaper().GetContent(), []byte("%PDF")) {
		t.Error("no paper")
	}
	_, err = h.s.ReadPaper(h.ctx, &billingv1.ReadPaperRequest{CustomerId: carol.String(), InvoiceId: d.GetInvoice().GetId(), Format: billingv1.PaperFormat_PAPER_FORMAT_XML})
	h.code("data for programs", err, connect.CodeFailedPrecondition, "no data in the European format")

	// Half of the first line comes back, and later all of the rest.
	h.watch()
	if net, tax, n := h.stripe.TaxTold(); net != 8000 || tax != 198 || n != 1 {
		t.Errorf("Stripe heard of %d and %d, in %d papers", net, tax, n)
	}
	n, err := h.credit(carol, d.GetInvoice().GetId(), &billingv1.CreditLine{Line: 1, Amount: units(1066, "USD")})
	h.ok("take a half back", err)
	if x := n.GetTaxes(); x[0].GetNet().GetUnits() != 1000 || x[0].GetAmount().GetUnits() != 66 || len(x[0].GetPlaces()) != 3 || x[0].GetPlaces()[0].GetAmount().GetUnits() != 50 || x[0].GetPlaces()[0].GetOn().GetUnits() != 800 {
		t.Errorf("what comes back: %v", x)
	}
	_, err = h.credit(carol, d.GetInvoice().GetId())
	h.ok("take the rest back", err)
	h.watch()
	if net, tax, n := h.stripe.TaxTold(); net != 0 || tax != 0 || n != 3 {
		t.Errorf("after all came back, Stripe has %d and %d, in %d papers", net, tax, n)
	}
	if h.owesIn(carol, "USD") != 0 || h.has("tax") != 0 || h.has("income") != 0 {
		t.Errorf("owed %d, tax %d, income %d", h.owesIn(carol, "USD"), h.has("tax"), h.has("income"))
	}
	h.watch()
	if _, _, n := h.stripe.TaxTold(); n != 3 || len(h.told) != 0 {
		t.Errorf("told again: %d papers, and the staff heard %v", n, h.told)
	}
}

func (h *harness) owesIn(customer uuid.UUID, currency string) int64 {
	h.t.Helper()
	return h.number(`SELECT coalesce(sum(amount), 0) FROM ledger_entries WHERE account = 'receivable' AND customer_id = $1 AND currency = $2`, customer, currency)
}

func TestTaxWithoutAnswer(t *testing.T) {
	h, carol := american(t, "NY", "10001")
	d, err := h.tryDraft(carol, dollars("Hosting", 1000, false))
	h.ok("save a draft", err)
	if d.GetInvoice().GetTax().GetUnits() != 89 { // 8.875%
		t.Errorf("New York has %v of tax", d.GetInvoice().GetTax())
	}
	down := stripetest.Fault{Call: "POST /v1/tax/calculations", Status: 503}
	h.stripe.Fail(down)
	_, err = h.issue(carol, d)
	h.code("Stripe does not answer", err, connect.CodeUnavailable, "there is none yet")
	if h.number(`SELECT count(*) FROM invoices WHERE number IS NOT NULL`) != 0 {
		t.Error("a bill was written without its tax")
	}
	h.moves(carol, "NY", "00000")
	_, err = h.issue(carol, d)
	h.code("no such address", err, connect.CodeFailedPrecondition, "ZIP code")
	h.moves(carol, "NY", "10001")

	// A bill that Stripe does not take for its reports. Its credit note is not taken either.
	i, err := h.issue(carol, d)
	h.ok("issue the bill", err)
	h.stripe.Fail(stripetest.Fault{Call: "POST /v1/tax/transactions/create_from_calculation", Status: 400})
	h.watch()
	_, err = h.credit(carol, i.GetInvoice().GetId())
	h.ok("take it back", err)
	h.watch()
	r, err := h.s.ReadGateway(h.ctx, &billingv1.ReadGatewayRequest{})
	h.ok("read the account", err)
	if m := r.GetMissingReports(); len(m) != 2 || len(h.told) != 2 || !r.GetGateway().GetSaysUsTaxes() || strings.Join(r.GetGateway().GetUsStates(), " ") != "NY TX" {
		t.Errorf("missing at Stripe: %v, told %v, %v", m, h.told, r.GetGateway())
	}

	// It cannot be disconnected before somebody turns it off. Then there is no tax.
	_, err = h.s.DisconnectGateway(h.ctx, &billingv1.DisconnectGatewayRequest{})
	h.code("disconnect Stripe", err, connect.CodeFailedPrecondition, "turn that off first")
	_, err = h.s.SetUsTaxes(h.ctx, &billingv1.SetUsTaxesRequest{})
	h.ok("turn it off", err)
	d, err = h.tryDraft(carol, dollars("Hosting", 1000, false))
	if err != nil || d.GetInvoice().GetTax().GetUnits() != 0 || d.GetTaxes()[0].GetTax().GetKind() != salesv1.SaleKind_SALE_KIND_OUTSIDE {
		t.Errorf("after it was turned off: %v, %v", d.GetTaxes(), err)
	}
	h.stripe.TaxOff(true)
	_, err = h.s.SetUsTaxes(h.ctx, &billingv1.SetUsTaxesRequest{On: true})
	h.code("turn it on before it is set up", err, connect.CodeFailedPrecondition, "enter the address of your firm there first")
}

func TestTaxExempt(t *testing.T) {
	h, carol := american(t, "TX", "78701")
	h.exec(`UPDATE buyers SET tax_number = '12-3456789', number_state = 'accepted' WHERE customer_id = $1`, carol)
	d, err := h.tryDraft(carol, dollars("Hosting", 1000, false))
	if err != nil || d.GetInvoice().GetTax().GetUnits() != 0 || len(d.GetTaxes()) != 1 || d.GetTaxes()[0].GetTax().GetKind() != salesv1.SaleKind_SALE_KIND_ASKED {
		t.Errorf("a firm that has shown its papers: %v, %v", d.GetTaxes(), err)
	}
}

// TestTaxOnRenewal has bills come by themselves, for a price with German tax in it.
func TestTaxOnRenewal(t *testing.T) {
	h, carol := american(t, "TX", "78701")
	h.automatic(14)
	product, price := h.product("hosting", "Small", "month", 1190, 0)
	h.give(carol, product, price, "")
	h.run()
	bills := h.bills(carol)
	if len(bills) != 1 || bills[0].GetInvoice().GetNet().GetUnits() != 1000 || bills[0].GetInvoice().GetTax().GetUnits() != 66 {
		t.Fatalf("the first bill: %v", bills)
	}
	r, err := h.s.ReadRenewals(h.ctx, &billingv1.ReadRenewalsRequest{CustomerId: carol.String()})
	h.ok("read what comes", err)
	if c := r.GetComing(); len(c) == 0 || !c[0].GetPlusTax() || c[0].GetGross().GetUnits() != 1000 {
		t.Errorf("what comes: %v", c)
	}
	// Without an answer there is no bill, the staff hear of it, and the next hour has it.
	h.now = h.now.AddDate(0, 1, 0)
	h.stripe.Fail(stripetest.Fault{Call: "POST /v1/tax/calculations", Status: 503})
	h.run()
	if n := len(h.bills(carol)); n != 1 || len(h.told) != 1 || h.told[0] != "Innkeeper: a customer could not be billed" {
		t.Errorf("%d bills without an answer, and the staff heard %v", n, h.told)
	}
	h.run()
	if n := len(h.bills(carol)); n != 2 {
		t.Errorf("%d bills an hour later", n)
	}
}

// TestTwoTaxOffices has a bill with work by people in Germany for somebody in Texas, which is
// taxed in Germany, next to their hosting, which is taxed there.
func TestTwoTaxOffices(t *testing.T) {
	h, carol := american(t, "TX", "78701")
	h.exec(`UPDATE buyers SET firm = false WHERE customer_id = $1`, carol)
	d, err := h.tryDraft(carol, dollars("Hosting", 2000, false), dollars("Moving a site", 5000, true))
	h.ok("save a draft", err)
	d, err = h.issue(carol, d)
	h.ok("issue the bill", err)
	// 19% of 50 dollars are 9.50, which are 7.60 euros.
	if x := d.GetTaxes(); len(x) != 2 || x[0].GetAmount().GetUnits() != 132 || x[1].GetAmount().GetUnits() != 950 || d.GetHomeTax().GetUnits() != 760 {
		t.Fatalf("the taxes: %v, and at home %v", x, d.GetHomeTax())
	}
	n, err := h.credit(carol, d.GetInvoice().GetId(), &billingv1.CreditLine{Line: 1, Amount: units(2132, "USD")})
	if err != nil || n.GetHomeTax() != nil || n.GetInvoice().GetTax().GetUnits() != 132 {
		t.Errorf("the hosting comes back: %v, %v", n.GetHomeTax(), err)
	}
	n, err = h.credit(carol, d.GetInvoice().GetId())
	if err != nil || n.GetHomeTax().GetUnits() != 760 || n.GetInvoice().GetTax().GetUnits() != 950 {
		t.Errorf("the work comes back: %v, %v", n.GetHomeTax(), err)
	}
}
