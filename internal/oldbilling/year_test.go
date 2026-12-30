// SPDX-License-Identifier: AGPL-3.0-only

package oldbilling

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	oldbillingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/oldbilling/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/ledger/ledgertest"
	"github.com/yacineoualid/innkeeper/internal/migrate/whmcs"
	"github.com/yacineoualid/innkeeper/internal/migrate/whmcstest"
)

// years are the hosts that TestYearAfter makes up: two, or more with INNKEEPER_YEARS=1-40.
func years(t *testing.T) (out []int64) {
	from, to, ok := strings.Cut(os.Getenv("INNKEEPER_YEARS"), "-")
	if !ok {
		return []int64{3, 4}
	}
	a, err := strconv.ParseInt(from, 10, 32)
	b, err2 := strconv.ParseInt(to, 10, 32)
	if err != nil || err2 != nil {
		t.Fatalf("INNKEEPER_YEARS is %q, want something like 1-20", os.Getenv("INNKEEPER_YEARS"))
	}
	for n := a; n <= b; n++ {
		out = append(out, n)
	}
	return out
}

// rules are what a host has set in its WHMCS, another set for each.
func rules(n int64) whmcstest.Rules {
	bit := func(b int64) bool { return n>>b&1 == 1 }
	return whmcstest.Rules{
		Lead: []int{14, 7, 14, 21}[n%4], DomainLead: []int{14, 30, 14, 14}[n/4%4], PerLine: !bit(1), Continuous: bit(2), TaxDomains: !bit(3), TaxItems: !bit(0), Inclusive: n%5 == 4, Compound: n%7 == 6, CreditBeside: true,
	}
}

// TestYearAfter has made-up hosts leave WHMCS, and then live on here for a year (ADR-0072, decision 7). Their customers pay on time, late or never.
// Whoever pays has to get the bills that WHMCS would have written, but for what the try has named, and nobody is billed twice for a day.
func TestYearAfter(t *testing.T) {
	for _, seed := range years(t) {
		t.Run(strconv.FormatInt(seed, 10), func(t *testing.T) {
			t.Parallel()
			yearAfter(t, seed)
		})
	}
}

func yearAfter(t *testing.T, seed int64) {
	h := moves(t)
	host := whmcstest.With(rand.New(rand.NewSource(seed)), "9.0.11", today, 40, rules(seed)) //nolint:gosec // made up
	h.world(host)
	h.stops(host)
	h.decides(host)
	future := host.Future()
	says, there := map[int64]whmcs.Amount{}, 0
	for _, c := range h.result().Clients {
		says[c.Number] = c.Here
		if got, want := int64(c.Sum.Year)/100, future[int(c.Number)]; got != want && c.Word != Behind {
			t.Errorf("client %d is billed %d in a year by the try, and WHMCS would bill %d", c.Number, got, want)
		}
		if c.Sum.Year > 0 {
			there++
		}
	}
	h.comes()
	h.allCame()
	here := h.movers(oldbillingv1.OldMoverState_OLD_MOVER_STATE_HERE)
	if len(here) < 20 || there < 15 {
		t.Fatalf("only %d came, and %d of them are billed in a year", len(here), there)
	}
	h.exec(`INSERT INTO billing_settings (seller_id, due_days, footer, lead_days, automatic, updated_at) VALUES ($1, 14, '', $2, true, now()) ON CONFLICT (seller_id) DO UPDATE SET lead_days = $2, automatic = true`, h.seller, rules(seed).Lead)
	moved := h.now

	// How each of them pays: on the day, some days late, or never.
	chance := rand.New(rand.NewSource(seed)) //nolint:gosec // made up
	late := map[uuid.UUID]int{}
	for _, m := range here {
		late[uuid.MustParse(m.GetCustomerId())] = []int{0, 0, 0, 3, 3, 40, -1}[chance.Intn(7)]
	}
	pay := func() {
		type open struct {
			id, customer uuid.UUID
			sum          int64
			currency     string
			due          time.Time
		}
		var all []open
		rows, err := h.st.Pool().Query(t.Context(), `SELECT i.id, i.customer_id, sum(e.amount)::bigint, i.currency, i.due_at FROM invoices i JOIN ledger_entries e ON e.invoice_id = i.id WHERE i.due_at <= $1 GROUP BY i.id HAVING sum(e.amount) > 0 ORDER BY i.due_at, i.id`, h.now)
		h.ok("look for bills", err)
		for rows.Next() {
			var o open
			h.ok("read a bill", rows.Scan(&o.id, &o.customer, &o.sum, &o.currency, &o.due))
			all = append(all, o)
		}
		h.ok("read bills", rows.Err())
		for _, o := range all {
			if n := late[o.customer]; n < 0 || h.now.Before(o.due.AddDate(0, 0, n)) {
				continue
			}
			_, err := h.billing.RecordPayment(h.ctx, &billingv1.RecordPaymentRequest{
				CustomerId: o.customer.String(), InvoiceId: o.id.String(), Amount: &salesv1.Money{Units: o.sum, Currency: o.currency}, Method: billingv1.PaymentMethod_PAYMENT_METHOD_TRANSFER, ReceivedOn: timestamppb.New(h.now), Key: uuid.NewString(),
			})
			h.ok("pay", err)
		}
	}
	until := today.AddDate(1, 0, -rules(seed).Lead)
	for day := 0; !h.now.Truncate(24 * time.Hour).After(until); day++ {
		h.ok("a day", h.billing.Round(context.WithoutCancel(t.Context())))
		pay()
		if day%30 == 0 {
			ledgertest.Check(t, h.st.Pool(), fmt.Sprintf("on day %d", day))
		}
		h.now = h.now.AddDate(0, 0, 1)
	}
	ledgertest.Check(t, h.st.Pool(), "after a year")

	// A domain is billed earlier than other things, on a bill of its own if need be: what begins after that year does not count, and each bill can
	// be a cent more or less.
	last, billed := today.AddDate(1, 0, 0), 0
	for _, m := range here {
		customer := uuid.MustParse(m.GetCustomerId())
		if n := late[customer]; n < 0 || n > 3 {
			continue
		}
		got := h.number(`SELECT coalesce(sum(round(l.net * (1 + x.rate / 10000.0))), 0)::integer FROM invoices i JOIN invoice_lines l ON l.invoice_id = i.id JOIN invoice_taxes x ON x.invoice_id = i.id AND x.position = l.tax_position
			WHERE i.kind = 'invoice' AND i.customer_id = $1 AND (l.period_from IS NULL OR l.period_from <= $2)`, customer, last)
		cents := h.number(`SELECT count(*) FROM invoices i JOIN invoice_lines l ON l.invoice_id = i.id WHERE i.kind = 'invoice' AND i.customer_id = $1`, customer)
		want := int(says[int64(m.GetNumber())] / 100) //nolint:gosec // a small number
		if got > want+cents || got < want-cents {
			t.Errorf("client %d was billed %d.%02d, and the try has said %d.%02d", m.GetNumber(), got/100, got%100, want/100, want%100)
		}
		if got > 0 {
			billed++
		}
	}
	if n := h.number(`SELECT count(DISTINCT customer_id) FROM domains`); billed < 8 || n < 5 {
		t.Errorf("only %d of them got bills, and %d have domains", billed, n)
	}
	if n := h.number(`SELECT count(*) FROM invoices WHERE kind = 'invoice' AND issued_at < $1`, moved); n != 0 {
		t.Errorf("%d bills are from before the move", n)
	}
	// Nobody is billed twice for a day of something, or for one that WHMCS has billed.
	if n := h.number(`SELECT count(*) FROM invoice_lines a JOIN invoice_lines b ON b.subscription_id = a.subscription_id AND (b.invoice_id, b.position) > (a.invoice_id, a.position) AND b.period_from <= a.period_to AND a.period_from <= b.period_to`); n != 0 {
		t.Errorf("%d times, a day is billed twice", n)
	}
}
