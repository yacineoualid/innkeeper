// SPDX-License-Identifier: AGPL-3.0-only

package oldbilling

import (
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	oldbillingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/oldbilling/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/customers"
	"github.com/yacineoualid/innkeeper/internal/migrate/whmcstest"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

func (h *harness) oldBills(customer string) (out []*oldbillingv1.OldBill) {
	h.t.Helper()
	for skip := uint32(0); ; {
		r, err := h.s.ListOldBills(h.ctx, &oldbillingv1.ListOldBillsRequest{CustomerId: customer, Skip: skip})
		h.ok("list old bills", err)
		if len(r.GetBills()) > billsOnPage {
			h.t.Errorf("%d bills are on a page", len(r.GetBills()))
		}
		out = append(out, r.GetBills()...)
		if skip = r.GetNext(); skip == 0 {
			return out
		}
	}
}

// TestOldBills: whoever comes can read what they got before. Nobody else can, and those of whoever stays are gone with the database.
func TestOldBills(t *testing.T) {
	var host *whmcstest.Host
	h, _, _ := one(t, func(made *whmcstest.Host) {
		host = made
		c := host.Clients[0]
		c.ID, c.Email = 2, "mary@shoes.example"
		host.Clients = append(host.Clients, c)
		for n := range 120 {
			x := bill(n+1, day(2026, 6, 1).AddDate(0, 0, n), whmcstest.Line{Kind: "Hosting", For: 1, Text: "Small - shoes.example", Amount: 1000, Taxed: true, Due: day(2026, 6, 1)}, whmcstest.Line{Text: "Advice", Amount: 250})
			x.Status, x.Paid, x.Tax, x.Rate, x.Credit = "Paid", x.Due.AddDate(0, 0, 2), 190, 19_000, 300
			x.Total = x.Subtotal + x.Tax - x.Credit
			host.Invoices = append(host.Invoices, x)
			host.Money = append(host.Money, whmcstest.Transaction{Client: 1, Invoice: n + 1, On: x.Paid, Gateway: "stripe", In: x.Total})
		}
		host.Invoices[3].Number = ""
		host.Invoices[4].Status, host.Invoices[5].Status = "Cancelled", "Draft"
		x := bill(121, day(2026, 6, 1), whmcstest.Line{Text: "Mary's", Amount: 100})
		x.Client = 2
		host.Invoices = append(host.Invoices, x)
	})
	if n := h.number(`SELECT count(*) FROM old_bills`); n != 120 {
		t.Errorf("%d bills are here, and not all but the draft", n)
	}
	h.upload(h.dump(host))
	if n := h.number(`SELECT count(*) FROM old_bills`); n != 120 {
		t.Errorf("%d bills are here once it was sent again", n)
	}
	h.comes(1)
	h.allCame()
	h.ok("take them back", h.back(1))
	h.comes(1)
	h.allCame()
	john := h.movers(oldbillingv1.OldMoverState_OLD_MOVER_STATE_HERE)[0].GetCustomerId()
	all := h.oldBills(john)
	if len(all) != 119 || all[0].GetNumber() != "R-120" || all[118].GetNumber() != "R-1" || all[115].GetNumber() != "4" || all[114].GetState() != oldbillingv1.OldBillState_OLD_BILL_STATE_CANCELLED || all[114].GetPaidOn() != nil {
		t.Fatalf("they are %d: %v", len(all), all[max(0, len(all)-6):])
	}
	read := func(id uint64, customer string) (*oldbillingv1.ReadOldBillResponse, error) {
		return h.s.ReadOldBill(h.ctx, &oldbillingv1.ReadOldBillRequest{CustomerId: customer, Id: id})
	}
	r, err := read(1, john)
	h.ok("read one", err)
	b := r.GetBill()
	if b.GetNumber() != "R-1" || !b.GetIssuedOn().AsTime().Equal(day(2026, 5, 18)) || !b.GetDueOn().AsTime().Equal(day(2026, 6, 1)) || !b.GetPaidOn().AsTime().Equal(day(2026, 6, 3)) || b.GetTotal() != "14.40" || b.GetCurrency() != "EUR" ||
		b.GetState() != oldbillingv1.OldBillState_OLD_BILL_STATE_PAID || r.GetNet() != "12.50" || r.GetTax() != "1.90" || r.GetCredit() != "3.00" || r.GetFirm() != "Ada Hosting GmbH" {
		t.Errorf("it is %v", r)
	}
	if l := r.GetLines(); len(l) != 2 || l[0].GetText() != "Small - shoes.example" || l[0].GetAmount() != "10.00" || l[1].GetText() != "Advice" {
		t.Errorf("its lines are %v", l)
	}
	mary := h.one(`INSERT INTO organizations (name, kind, brand_id, created_at) SELECT 'Mary', 'customer', id, now() FROM brands WHERE host IS NULL RETURNING id`)
	_, err = read(1, mary.String())
	h.code("somebody else's", err, connect.CodeNotFound, "no such bill")
	_, err = read(121, john)
	h.code("one of whoever has not come", err, connect.CodeNotFound, "no such bill")
	_, err = read(1, "x")
	h.code("nobody's", err, connect.CodeNotFound, "no such bill")
	// What the host sold is not for the people of a reseller who looks after them now.
	was := h.ctx
	h.ctx = auth.WithFirms(was, auth.Firms{Of: []auth.Firm{{ID: uuid.New()}}})
	if got := h.oldBills(john); len(got) != 0 {
		t.Errorf("another firm sees %d bills", len(got))
	}
	_, err = read(1, john)
	h.code("for another firm", err, connect.CodeNotFound, "no such bill")
	h.ctx = was

	// A database from before the day has no bills for anybody, and changes nothing of those.
	h.exec(`UPDATE old_moves SET stopped_at = $1`, h.now.Add(time.Hour))
	h.upload(h.dump(usual(3, 5)))
	if n := h.number(`SELECT count(*) FROM old_bills`); n != 120 {
		t.Errorf("after another database, there are %d", n)
	}
	_, err = h.s.ForgetOldBilling(h.ctx, &oldbillingv1.ForgetOldBillingRequest{})
	h.ok("forget what was read", err)
	if n := h.number(`SELECT count(*) FROM old_bills`); n != 119 || len(h.oldBills(john)) != 119 {
		t.Errorf("after that, there are %d", n)
	}
	h.exec(`UPDATE hosting_accounts SET customer_id = NULL, subscription_id = NULL`)
	h.ok("remove the customer", h.st.Tx(h.ctx, func(q *db.Queries) error { return customers.Close(h.ctx, q, uuid.MustParse(john)) }))
	if n := h.number(`SELECT count(*) FROM old_bills`); n != 0 {
		t.Errorf("without the customer, there are %d", n)
	}
}

// TestBillsOfNobody: whoever went back leaves none.
func TestBillsOfNobody(t *testing.T) {
	h, _, _ := one(t, func(host *whmcstest.Host) {
		host.Invoices = []whmcstest.Invoice{bill(90, owed, whmcstest.Line{Text: "Advice", Amount: 700})}
	})
	h.comes(1)
	h.allCame()
	h.ok("take them back", h.back(1))
	if n := h.number(`SELECT count(*) FROM old_bills`); n != 1 {
		t.Errorf("there are %d bills to come back to", n)
	}
	_, err := h.s.ForgetOldBilling(h.ctx, &oldbillingv1.ForgetOldBillingRequest{})
	h.ok("forget what was read", err)
	if n := h.number(`SELECT count(*) FROM old_bills`); n != 0 {
		t.Errorf("there are %d bills of nobody", n)
	}
}
