// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
)

// raise changes a price for those who have it.
func (h *harness) raise(from, to uuid.UUID, on time.Time, ask, preview bool) (*billingv1.StartPriceChangeResponse, error) {
	return h.s.StartPriceChange(h.ctx, &billingv1.StartPriceChangeRequest{FromPriceId: from.String(), ToPriceId: to.String(), StartsOn: timestamppb.New(on), Ask: ask, Preview: preview})
}

func (h *harness) subscription(customer uuid.UUID) *salesv1.Subscription {
	h.t.Helper()
	res, err := h.sales.ListSubscriptions(h.ctx, &salesv1.ListSubscriptionsRequest{CustomerId: customer.String()})
	h.ok("list what they have", err)
	return res.GetSubscriptions()[0]
}

func TestHigherPrice(t *testing.T) {
	h := newHarness(t) // it is 4 January 2027
	h.automatic(14)
	small, old := h.product("hosting", "Small", "month", 1000, 0)
	_, other := h.product("hosting", "Large", "month", 3000, 0)
	bert, cleo, dora := h.customer("Berts Bikes"), h.customer("Cleos Cafe"), h.customer("Doras Den")
	h.buyer(bert, &salesv1.Buyer{Firm: true})
	h.buyer(cleo, &salesv1.Buyer{Language: "de"})
	subs := map[uuid.UUID]string{}
	for _, c := range []uuid.UUID{h.anna, bert, cleo, dora} {
		subs[c] = h.give(c, small, old, "")
	}
	h.run()
	_, err := h.sales.AgreePrice(h.ctx, &salesv1.AgreePriceRequest{SubscriptionId: subs[dora], Agreed: eur(500)})
	h.ok("agree with Dora", err)
	h.exec(`UPDATE product_prices SET ended_at = now() WHERE id = $1`, old)
	higher, year := h.price(small, "month", 1200), h.price(small, "year", 9000)

	on := ymd(2027, 2, 10)
	for _, tc := range []struct {
		name     string
		from, to uuid.UUID
		on       time.Time
		want     string
		code     connect.Code
	}{
		{"another product's", old, other, on, "two prices of one product", connect.CodeFailedPrecondition},
		{"another period's", old, year, on, "two prices of one product", connect.CodeFailedPrecondition},
		{"one that is not offered", higher, old, on, "two prices of one product", connect.CodeFailedPrecondition},
		{"nobody's", higher, higher, on, "two prices of one product", connect.CodeFailedPrecondition},
		{"too soon", old, higher, ymd(2027, 1, 20), "needs 30 days: choose 2027-02-03 or later", connect.CodeInvalidArgument},
		{"in the past", old, higher, ymd(2027, 1, 1), "from today on", connect.CodeInvalidArgument},
	} {
		_, err := h.raise(tc.from, tc.to, tc.on, false, true)
		h.code(tc.name, err, tc.code, tc.want)
	}
	h.wrote = nil
	p, err := h.raise(old, higher, on, false, true)
	h.ok("see how many it would be", err)
	if p.GetAsked() != 2 || p.GetTold() != 1 || p.GetLeftOut() != 1 || len(h.wrote) != 0 || h.number(`SELECT count(*) FROM price_changes`) != 0 {
		t.Errorf("it would be %v, and %d were written to", p, len(h.wrote))
	}

	// The host only wants to tell them. Consumers in Germany have to be asked all the same.
	_, err = h.raise(old, higher, on, false, false)
	h.ok("raise it", err)
	all := strings.Join(h.wrote, "\n")
	for _, w := range []string{
		"From 4 March 2027 on, we would like to have €12.00 a month for Small, in place of €10.00 a month. That is only so if you agree.",
		"From 4 March 2027 on, the price is €12.00 a month for Small, in place of €10.00 a month.",
		"Ab dem 4. März 2027 möchten wir 12,00 € im Monat für Small, statt 10,00 € im Monat.",
	} {
		if !strings.Contains(all, w) {
			t.Errorf("without %q, they get\n%s", w, all)
		}
	}
	if s := h.subscription(h.anna); s.GetOffer().GetState() != salesv1.OfferState_OFFER_STATE_ASKED || s.GetOffer().GetFrom().AsTime() != ymd(2027, 3, 4) || s.GetOffer().GetPays().GetGross().GetUnits() != 1200 {
		t.Errorf("Anna sees %v", s.GetOffer())
	}
	answer := func(customer uuid.UUID, agree bool) error {
		_, err := h.s.AnswerPriceChange(h.owner(fmt.Sprintf("owner%d", h.number(`SELECT count(*) FROM users`))), &billingv1.AnswerPriceChangeRequest{CustomerId: customer.String(), SubscriptionId: subs[customer], Agree: agree})
		return err
	}
	_, err = h.s.AnswerPriceChange(h.ctx, &billingv1.AnswerPriceChangeRequest{CustomerId: h.anna.String(), SubscriptionId: subs[h.anna], Agree: true})
	h.code("agree for her", err, connect.CodePermissionDenied, "only the customer")
	h.ok("Anna agrees", answer(h.anna, true))
	h.code("Bert is not asked", answer(bert, true), connect.CodeFailedPrecondition, "nobody asks")
	h.ok("Cleo says no", answer(cleo, false))

	h.now = ymd(2027, 1, 25).Add(10 * time.Hour)
	h.run()
	h.want("February for Anna", h.newest(h.anna), "Small 2027-02-04 to 2027-03-03 10.00 EUR")
	h.now = ymd(2027, 2, 20).Add(10 * time.Hour)
	h.run()
	for c, price := range map[uuid.UUID]string{h.anna: "12.00", bert: "12.00", cleo: "10.00", dora: "5.00"} {
		h.want("March", h.newest(c), "Small 2027-03-04 to 2027-04-03 "+price+" EUR")
	}
	if s := h.subscription(h.anna); s.GetOffer() != nil || s.GetPrice().GetAmount().GetUnits() != 1200 {
		t.Errorf("Anna has %v", s)
	}
	list, err := h.s.ListPriceChanges(h.ctx, &billingv1.ListPriceChangesRequest{})
	h.ok("list the changes", err)
	c := list.GetChanges()[0]
	if c.GetApplied() != 2 || c.GetDeclined() != 1 || c.GetAsked() != 0 || len(c.GetWithout()) != 1 || c.GetWithout()[0].GetCustomerName() != "Cleos Cafe" {
		t.Errorf("the change is %v", c)
	}
	h.run()
	if n := h.number(`SELECT count(*) FROM invoices WHERE kind = 'invoice'`); n != 12 {
		t.Errorf("%d bills", n)
	}
}

func TestPriceChangeStopped(t *testing.T) {
	h := newHarness(t)
	h.automatic(14)
	small, old := h.product("hosting", "Small", "month", 1000, 0)
	h.buyer(h.anna, &salesv1.Buyer{Firm: true})
	h.give(h.anna, small, old, "")
	h.run()
	next := func(units int64) uuid.UUID {
		h.exec(`UPDATE product_prices SET ended_at = now() WHERE ended_at IS NULL`)
		return h.price(small, "month", units)
	}
	higher := next(2000)
	_, err := h.raise(old, higher, ymd(2027, 2, 4), false, false)
	h.ok("raise it", err)
	list, err := h.s.ListPriceChanges(h.ctx, &billingv1.ListPriceChangesRequest{})
	h.ok("list the changes", err)
	id := list.GetChanges()[0].GetId()
	_, err = h.s.StopPriceChange(h.ctx, &billingv1.StopPriceChangeRequest{Id: id})
	h.ok("stop it", err)
	_, err = h.s.StopPriceChange(h.ctx, &billingv1.StopPriceChangeRequest{Id: id})
	h.code("stop it twice", err, connect.CodeNotFound, "stopped already")

	// Nobody has to agree to less, and it needs no notice.
	h.wrote = nil
	r, err := h.raise(old, next(800), ymd(2027, 1, 5), true, false)
	h.ok("lower it", err)
	if r.GetTold() != 1 || r.GetAsked() != 0 {
		t.Errorf("it is %v", r)
	}
	h.lastLetter("From 4 February 2027 on, you pay €8.00 a month for Small, in place of €10.00 a month. You need not do anything.")
	h.now = ymd(2027, 1, 25)
	h.run()
	h.want("February", h.newest(h.anna), "Small 2027-02-04 to 2027-03-03 8.00 EUR")
}

func TestReminders(t *testing.T) {
	h := newHarness(t)
	h.automatic(14)
	small, _ := h.product("hosting", "Small", "month", 1000, 0)
	year := h.price(small, "year", 9600)
	extra, month := h.product("extra", "More room", "month", 200, 0)
	place := h.give(h.anna, small, year, "")
	project := h.project("bakery", h.anna, place)
	h.give(h.anna, extra, month, project.String())
	h.run()
	h.wrote = nil
	h.now = ymd(2027, 6, 1)
	h.run()
	if len(h.wrote) != 0 {
		t.Errorf("too soon, she gets\n%s", strings.Join(h.wrote, "\n"))
	}
	h.now = ymd(2027, 7, 10).Add(10 * time.Hour)
	h.run()
	h.run()
	if len(h.wrote) != 1 {
		t.Fatalf("after half a year, %d emails came", len(h.wrote))
	}
	h.lastLetter("What you have at Ada Hosting GmbH", "- More room (bakery): €2.00 a month", "/panel/products")
	h.now = ymd(2027, 11, 21).Add(10 * time.Hour) // 45 days before is the 20th
	h.run()
	h.run()
	if len(h.wrote) != 2 {
		t.Fatalf("before the year, %d emails came", len(h.wrote))
	}
	h.lastLetter("Small (bakery) renews on 4 January 2028", "until 3 January 2029.", "It costs €96.00 a year.", "end it by 3 January 2028: https://panel.example.com/panel/products")
	h.now = ymd(2027, 12, 21).Add(10 * time.Hour)
	h.run()
	if len(h.wrote) != 2 {
		t.Error("she is reminded twice")
	}

	// A firm hears of its years only, and nobody of anything if the host wants it so.
	h.buyer(h.anna, &salesv1.Buyer{Firm: true})
	h.now = ymd(2028, 7, 1)
	h.run()
	if len(h.wrote) != 2 {
		t.Error("a firm hears of its months")
	}
	_, err := h.s.SaveReminders(h.ctx, &billingv1.SaveRemindersRequest{Days: 91})
	h.code("too long before", err, connect.CodeInvalidArgument, "90 days")
	_, err = h.s.SaveReminders(h.ctx, &billingv1.SaveRemindersRequest{})
	h.ok("have no reminders", err)
	h.now = ymd(2029, 1, 2)
	h.run()
	if len(h.wrote) != 2 {
		t.Error("somebody hears of it all the same")
	}
}
