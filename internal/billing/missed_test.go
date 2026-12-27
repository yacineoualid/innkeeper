// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"fmt"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/pay/stripe/stripetest"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// tables are those that a copy brings back, each after what it needs.
var tables = []string{
	"ledger_movements", "invoices", "invoice_lines", "invoice_taxes", "ledger_entries", "invoice_papers", "invoice_emails", "pay_links", "payment_services", "payers", "ways_to_pay", "keep_links",
	"payment_attempts", "gateway_refunds", "gateway_disputes", "gateway_payouts", "gateway_entries", "us_tax_reports", "lost_payments",
}

// copy makes a copy of all about bills, and back puts it back, as a restore does.
func (h *harness) copy() (back func()) {
	h.t.Helper()
	at := h.now
	for _, t := range tables {
		h.exec(`CREATE TABLE copy_of_` + t + ` AS TABLE ` + t)
	}
	return func() {
		h.t.Helper()
		h.ok("put the copy back", h.s.store.TxPgx(h.ctx, func(tx pgx.Tx, q *db.Queries) error {
			// Triggers keep what is in the books from being changed, and are not about this.
			all := []string{`SET LOCAL session_replication_role = replica`}
			for _, t := range tables {
				columns := ""
				if t == "ledger_entries" {
					columns = " OVERRIDING SYSTEM VALUE"
				}
				all = append(all, `DELETE FROM `+t, `INSERT INTO `+t+columns+` SELECT * FROM copy_of_`+t)
			}
			for _, sql := range all {
				if _, err := tx.Exec(h.ctx, sql); err != nil {
					return fmt.Errorf("%s: %w", sql, err)
				}
			}
			return Missed(h.ctx, q, at)
		}))
	}
}

func TestPaidSinceTheBackup(t *testing.T) {
	h, first, _ := online(t)
	second := h.bill(h.anna, line("Hosting", 2000))
	third := h.bill(h.anna, line("Hosting", 3000))
	token := h.token(h.anna, third)
	_, err := h.start(token, 3000) // in the copy, a payment is open that ends after it
	h.ok("begin to pay", err)
	h.hour()
	back := h.copy()

	h.now = h.now.Add(time.Hour)
	h.stripe.Foreign(700) // of the host's other shop, which nobody here asks about
	h.paysOnline(h.anna, first, goodCard)
	h.paysOnline(h.anna, second, goodDebit)
	_, err = h.credit(h.anna, third.GetInvoice().GetId(), &billingv1.CreditLine{Line: 1, Amount: eur(1000)})
	h.ok("take a part of it back", err)
	h.watch() // which ends the open payment, as it is over another sum
	h.paysOnline(h.anna, h.read(h.anna, third.GetInvoice().GetId()), goodCard)
	lost := h.paysOnline(h.anna, h.bill(h.anna, line("Hosting", 5000)), goodCard)
	h.now = h.now.AddDate(0, 0, 1) // after a day, it is clear that nobody here knows the other shop's
	h.hour()
	h.same("before the server is gone")
	h.now = h.now.AddDate(0, 0, 40) // longer than Stripe keeps its news

	back()
	h.told = nil
	// Until Innkeeper knows what was paid, nobody pays, and nothing is taken by itself.
	if h.read(h.anna, first.GetInvoice().GetId()).GetPayUrl() != "" {
		t.Error("a bill can be paid a second time")
	}
	down := stripetest.Fault{Call: "GET /v1/payment_intents", Status: 503}
	h.stripe.Fail(down, down, down)
	_, err = h.s.SetAutomaticBilling(h.ctx, &billingv1.SetAutomaticBillingRequest{Automatic: true, LeadDays: 14})
	h.code("turn it on without an answer", err, connect.CodeUnavailable, "which bills were paid since")
	h.automatic(14)

	owed, _, credit, _ := h.account(h.anna)
	if owed != 1000 || credit != 0 { // 30 euros, of which 20 were paid, as the credit note is gone
		t.Errorf("owed %d, credit %d", owed, credit)
	}
	r, err := h.s.ReadGateway(h.ctx, &billingv1.ReadGatewayRequest{})
	h.ok("read the account", err)
	if l := r.GetLost(); len(l) != 1 || l[0].GetPaymentId() != lost || l[0].GetCustomerName() != "Annas Bakery" || l[0].GetAmount().GetUnits() != 5000 || l[0].GetInvoiceNumber() == "" || r.GetGateway().GetCatchingUp() || len(h.told) != 1 {
		t.Errorf("the payment whose bill is gone: %v, told %v", l, h.told)
	}

	// After a day, it is not from Innkeeper. Then somebody writes the bill again.
	h.hour()
	h.same("while nobody said whose it is")
	if h.has("elsewhere") != -5700 {
		t.Errorf("elsewhere has %d", h.has("elsewhere"))
	}
	again := h.bill(h.anna, line("Hosting", 5000))
	place := func(customer uuid.UUID, bill string) error {
		_, err := h.s.PlaceLostPayment(h.ctx, &billingv1.PlaceLostPaymentRequest{PaymentId: lost, CustomerId: customer.String(), InvoiceId: bill})
		return err
	}
	h.code("for a bill of somebody else", place(h.customer("Bert"), again.GetInvoice().GetId()), connect.CodeNotFound, "no such bill")
	h.ok("say whose it is", place(h.anna, again.GetInvoice().GetId()))
	h.code("twice", place(h.anna, ""), connect.CodeNotFound, "somebody was faster")
	if owed, _, _, _ := h.account(h.anna); owed != 1000 || h.has("elsewhere") != -700 || h.read(h.anna, again.GetInvoice().GetId()).GetInvoice().GetState() != billingv1.InvoiceState_INVOICE_STATE_SETTLED {
		t.Errorf("owed %d, elsewhere %d", owed, h.has("elsewhere"))
	}
	h.hour()
	h.same("after somebody said whose it is")
}

// TestShortGap has a copy that is a few minutes old, as after an update that did not go well.
// Nobody says that it is one, and what is new has all of it.
func TestShortGap(t *testing.T) {
	h, bill, _ := online(t)
	back := h.copy()
	h.paysOnline(h.anna, bill, goodCard)
	back()
	h.exec(`UPDATE payment_services SET missed_since = NULL`)
	h.watch()
	if h.owes(h.anna) != 0 || h.booked() != 1190 {
		t.Errorf("owed %d, booked %d", h.owes(h.anna), h.booked())
	}
}

func TestLostPaymentOfNobody(t *testing.T) {
	h, _, _ := online(t)
	back := h.copy()
	lost := h.paysOnline(h.anna, h.bill(h.anna, line("Hosting", 5000)), goodCard)
	back()
	h.told = nil
	h.watch()
	if len(h.told) != 1 || h.told[0] != "A payment for a bill that is gone" {
		t.Errorf("the staff heard %q", h.told)
	}
	_, err := h.s.PlaceLostPayment(h.ctx, &billingv1.PlaceLostPaymentRequest{PaymentId: lost})
	h.ok("take it off the list", err)
	h.watch()
	r, err := h.s.ReadGateway(h.ctx, &billingv1.ReadGatewayRequest{})
	if err != nil || len(r.GetLost()) != 0 {
		t.Errorf("it is on the list again: %v, %v", r.GetLost(), err)
	}
}

// TestLostCustomer: whoever ordered after the backup is no customer any more. The staff hear what
// to do, which is not the same as for a bill.
func TestLostCustomer(t *testing.T) {
	h, _, _ := online(t)
	back := h.copy()
	bert := h.customer("Bert")
	h.paysOnline(bert, h.bill(bert, line("Hosting", 5000)), goodCard)
	back()
	h.exec(`DELETE FROM organizations WHERE id = $1`, bert)
	h.told = nil
	h.watch()
	if len(h.told) != 1 || h.told[0] != "A payment of a customer who is gone" {
		t.Errorf("the staff heard %q", h.told)
	}
}

// TestNumbersWait: after a restore, only the staff write bills and credit notes, as nobody else
// can look at the numbers.
func TestNumbersWait(t *testing.T) {
	h := newHarness(t)
	h.relay = true
	h.address(h.anna, "en")
	h.ownedBy(h.anna, "anna@bakery.example")
	h.automatic(14)
	product, price := h.product("hosting", "Small", "month", 650, 0)
	sub := h.give(h.anna, product, price, "")
	_, large := h.product("hosting", "Large", "month", 1900, 0)
	h.run()
	n := h.number(`SELECT count(*) FROM invoices`)
	h.exec(`INSERT INTO shop_settings (seller_id, open, updated_at) SELECT id, true, now() FROM sellers`)
	held, err := Hold(h.ctx, h.s.store.Queries(), h.now)
	h.ok("put a backup back", err)
	if !held || h.number(`SELECT count(*) FROM shop_settings WHERE open`) != 0 || h.number(`SELECT count(*) FROM billing_settings WHERE automatic`) != 0 {
		t.Error("bills come by themselves, or the shop is open")
	}

	// Their owner.
	owner := auth.WithPrincipal(t.Context(), &auth.Principal{UserID: h.one(`SELECT user_id FROM memberships WHERE organization_id = $1`, h.anna)})
	_, err = h.changes(owner, h.anna, sub, large, false)
	h.code("change to something that costs more", err, connect.CodeFailedPrecondition, "somebody has to look at the numbers first")
	// Without a sign-in, it waits for the staff, with a confirmation.
	h.told, h.sent = nil, nil
	h.cancels(&billingv1.CancelRequest{Name: "Anna", Contract: "Small", Email: "anna@bakery.example"})
	if len(h.told) != 1 || len(h.sent) != 1 || h.number(`SELECT count(*) FROM subscriptions WHERE ends_on IS NOT NULL`) != 0 {
		t.Errorf("a cancellation is entered by itself: %v", h.told)
	}
	if m := h.number(`SELECT count(*) FROM invoices`); m != n {
		t.Errorf("%d bills, and there were %d", m, n)
	}
	// The staff know what they do.
	h.bill(h.anna, line("Hosting", 1000))
	h.automatic(14)
	_, err = h.changes(owner, h.anna, sub, large, false)
	h.ok("change to something that costs more, once bills are on again", err)

	// A shop is closed also if bills had never come by themselves.
	h.exec(`UPDATE billing_settings SET automatic = false`)
	h.exec(`UPDATE shop_settings SET open = true`)
	held, err = Hold(h.ctx, h.s.store.Queries(), h.now)
	if err != nil || !held || h.number(`SELECT count(*) FROM shop_settings WHERE open`) != 0 || h.number(`SELECT count(*) FROM billing_settings WHERE restored_from IS NOT NULL`) != 1 {
		t.Errorf("only the shop was open: %v, %v", held, err)
	}
	if held, err = Hold(h.ctx, h.s.store.Queries(), h.now); err != nil || held {
		t.Errorf("nothing was on: %v, %v", held, err)
	}
}
