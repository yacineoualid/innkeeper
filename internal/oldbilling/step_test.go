// SPDX-License-Identifier: AGPL-3.0-only

package oldbilling

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	oldbillingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/oldbilling/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/access"
	"github.com/yacineoualid/innkeeper/internal/billing"
	"github.com/yacineoualid/innkeeper/internal/customers"
	"github.com/yacineoualid/innkeeper/internal/domains"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/ledger/ledgertest"
	"github.com/yacineoualid/innkeeper/internal/migrate/whmcs"
	"github.com/yacineoualid/innkeeper/internal/migrate/whmcstest"
	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/resellers"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// moves is a harness in which clients can come, with all that sells and bills.
func moves(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	log, clock := slog.New(slog.DiscardHandler), func() time.Time { return h.now }
	stop := func(ctx context.Context, _ pgx.Tx, q *db.Queries, id uuid.UUID, kind suspend.Kind, reason string, by *uuid.UUID, now time.Time) (bool, error) {
		_, err := suspend.Set(ctx, q, id, kind, reason, by, nil, now)
		return true, err
	}
	nothing := func(context.Context, pgx.Tx, uuid.UUID) error { return nil }
	re := resellers.New(h.st, resellers.Config{Now: clock, Suspend: stop, Apply: func(context.Context, pgx.Tx, *db.Queries, []uuid.UUID, time.Time) error { return nil }}, log)
	h.sales = sales.New(h.st, sales.Config{Now: clock, Access: access.New(h.st, nil), ProjectChanged: nothing, Suspend: stop, Resellers: re}, log)
	h.with, h.log = billing.Config{
		Now: clock, Sales: h.sales, Suspend: stop, Resellers: re, PublicURL: "https://panel.example.com",
		Emails: func(context.Context, *db.Queries) (bool, error) { return false, nil },
		Tell:   func(context.Context, pgx.Tx, *db.Queries, string, string) (bool, error) { return true, nil },
	}, log
	h.billing = billing.New(h.st, h.with, log)
	h.s.cfg.Sales, h.s.cfg.Billing, h.s.cfg.Suspend = h.sales, h.billing, stop
	h.s.cfg.Domains = h
	h.accounts, h.silent = map[string]time.Time{}, map[string]error{}
	h.s.cfg.Move = customers.New(h.st, customers.Config{Now: clock, ProjectChanged: nothing}, log).Move
	return h
}

func (h *harness) day() *oldbillingv1.ReadOldMoveResponse {
	h.t.Helper()
	r, err := h.s.ReadOldMove(h.ctx, &oldbillingv1.ReadOldMoveRequest{})
	h.ok("read the day", err)
	return r
}

// stops says that WHMCS is stopped, and sends its last database.
func (h *harness) stops(host *whmcstest.Host) {
	h.t.Helper()
	_, err := h.s.SayOldStopped(h.ctx, &oldbillingv1.SayOldStoppedRequest{Stopped: true})
	h.ok("say that it is stopped", err)
	h.now = h.now.Add(time.Minute)
	h.upload(h.dump(host))
}

func (h *harness) comes(numbers ...uint64) {
	h.t.Helper()
	_, err := h.s.MoveOldClients(h.ctx, &oldbillingv1.MoveOldClientsRequest{Numbers: numbers, All: len(numbers) == 0, EvenSo: true})
	h.ok("have clients come", err)
	h.ok("a round", h.s.MoveRound(h.t.Context()))
}

func (h *harness) movers(state oldbillingv1.OldMoverState) (out []*oldbillingv1.OldMover) {
	h.t.Helper()
	for after := uint64(0); ; {
		r, err := h.s.ListOldMovers(h.ctx, &oldbillingv1.ListOldMoversRequest{State: state, After: after})
		h.ok("list who came", err)
		out = append(out, r.GetMovers()...)
		if after = r.GetNext(); after == 0 {
			return out
		}
	}
}

// allCame fails the test for each client with whom it did not work.
func (h *harness) allCame() {
	h.t.Helper()
	for _, m := range h.movers(oldbillingv1.OldMoverState_OLD_MOVER_STATE_FAILED) {
		h.t.Errorf("client %d did not come: %s", m.GetNumber(), m.GetProblem())
	}
}

func needs(r *oldbillingv1.ReadOldMoveResponse) string {
	var out []string
	for _, n := range r.GetNeeds() {
		if !n.GetDone() {
			out = append(out, strings.TrimPrefix(n.GetKind().String(), "OLD_NEED_KIND_"))
		}
	}
	return strings.Join(out, " ")
}

// TestAllCome has all clients of a host come: what each owes, has and is billed is what WHMCS has, by its own reckoning.
func TestAllCome(t *testing.T) {
	h := moves(t)
	host := usual(2, 80)
	h.world(host)
	if got := needs(h.day()); got != "READ" {
		t.Errorf("at first, it needs %s", got)
	}
	h.upload(h.dump(host))
	if got := needs(h.day()); got != "PRODUCTS STOPPED LAST" {
		t.Errorf("with a database, it needs %s", got)
	}
	_, err := h.s.MoveOldClients(h.ctx, &oldbillingv1.MoveOldClientsRequest{All: true})
	h.code("before it is stopped", err, connect.CodeFailedPrecondition, "say that WHMCS writes no bills")
	h.stops(host)
	d := h.day()
	if got := needs(d); got != "PRODUCTS" || d.GetStoppedBy() != "Ada" || d.GetReady() == 0 || d.GetUndecided() == 0 {
		t.Errorf("on the day, it needs %s: %v", got, d)
	}
	h.comes()
	after := h.day()
	h.allCame()
	if after.GetHere() != d.GetReady() || after.GetReady() != 0 || after.GetWaiting() != 0 {
		t.Errorf("of %d, there came %v", d.GetReady(), after)
	}
	ledgertest.Check(t, h.st.Pool(), "with all of them")
	owing := 0
	for _, m := range h.movers(oldbillingv1.OldMoverState_OLD_MOVER_STATE_HERE) {
		c := host.Clients[m.GetNumber()-1]
		customer := uuid.MustParse(m.GetCustomerId())
		owes := h.number(`SELECT coalesce(sum(amount), 0)::integer FROM ledger_entries WHERE account = 'receivable' AND customer_id = $1`, customer)
		has := -h.number(`SELECT coalesce(sum(amount), 0)::integer FROM ledger_entries WHERE account = 'credit' AND customer_id = $1`, customer)
		// Credit has paid what was open.
		if want := int(host.Owed(c.ID) - c.Credit); owes-has != want {
			t.Errorf("client %d owes %d and has %d here, and %d there", c.ID, owes, has, want)
		}
		if host.Owed(c.ID) > 0 {
			owing++
		}
	}
	if owing == 0 {
		t.Error("nobody who came owes anything")
	}
	_, err = h.s.MoveOldClients(h.ctx, &oldbillingv1.MoveOldClientsRequest{All: true})
	h.code("once more", err, connect.CodeFailedPrecondition, "nobody can come now")
	_, err = h.s.SayOldStopped(h.ctx, &oldbillingv1.SayOldStoppedRequest{})
	h.code("go on with WHMCS", err, connect.CodeFailedPrecondition, "take them back first")
}

// decides answers what is open of a host's things, so that most clients can come: whoever hosts for others gets a plan for it, and domains are
// in the host's account.
func (h *harness) decides(host *whmcstest.Host) {
	h.t.Helper()
	reselling := h.one(`INSERT INTO reseller_plans (name, largest_id, created_at, updated_at) SELECT 'Resellers', id, now(), now() FROM plans LIMIT 1 RETURNING id`)
	a := Answers{Products: map[string]ProductAnswer{}, Things: map[string]ThingAnswer{}}
	for _, p := range host.Products {
		if p.Kind == resellerAccount {
			a.Products[number(int64(p.ID))] = ProductAnswer{Reseller: &reselling}
		}
	}
	for _, d := range host.Domains {
		if d.Status == "Active" {
			h.has(d.Name, d.Ends, d.Ends)
		}
	}
	for _, s := range host.Services {
		if p := host.Products[s.Product-1]; p.Kind == resellerAccount {
			a.Things["service:"+number(int64(s.ID))] = ThingAnswer{None: true}
		}
	}
	raw, err := json.Marshal(a)
	h.ok("write the answers", err)
	h.exec(`UPDATE old_billings SET answers = $1`, raw)
}

func (h *harness) result() *Result {
	h.t.Helper()
	v, err := h.s.look(h.ctx, h.st.Queries())
	h.ok("look", err)
	return v.result
}

// TestTheirYear has the code that writes our bills do so for a year after the move, day by day: what comes of it is what the try has said.
func TestTheirYear(t *testing.T) {
	h := moves(t)
	host := usual(6, 20)
	h.world(host)
	h.stops(host)
	h.decides(host)
	says := map[int64]whmcs.Amount{}
	for _, c := range h.result().Clients {
		says[c.Number] = c.Here
	}
	h.comes()
	h.allCame()
	if d := h.day(); d.GetHere() < 12 {
		t.Fatalf("there came %v", d)
	}
	h.exec(`INSERT INTO billing_settings (seller_id, due_days, footer, lead_days, automatic, updated_at) VALUES ($1, 14, '', $2, true, now()) ON CONFLICT (seller_id) DO UPDATE SET lead_days = $2, automatic = true`, h.seller, usualLead)
	until := today.AddDate(1, 0, -usualLead)
	for ; !h.now.Truncate(24 * time.Hour).After(until); h.now = h.now.AddDate(0, 0, 1) {
		h.ok("a day", h.billing.Round(h.t.Context()))
	}
	ledgertest.Check(t, h.st.Pool(), "after a year")
	// A domain is billed earlier than other things, on a bill of its own if need be: what begins after that year does not count, and each bill can
	// be a cent more or less.
	last, bills, registered := today.AddDate(1, 0, 0), 0, 0
	for _, m := range h.movers(oldbillingv1.OldMoverState_OLD_MOVER_STATE_HERE) {
		customer := uuid.MustParse(m.GetCustomerId())
		got := h.number(`SELECT coalesce(sum(gross), 0)::integer FROM invoices WHERE kind = 'invoice' AND number IS NOT NULL AND customer_id = $1`, customer)
		cents := 0
		if n := h.number(`SELECT count(*) FROM domains WHERE customer_id = $1`, customer); n > 0 {
			registered += n
			got = h.number(`SELECT coalesce(sum(round(l.net * (1 + x.rate / 10000.0))), 0)::integer FROM invoices i JOIN invoice_lines l ON l.invoice_id = i.id JOIN invoice_taxes x ON x.invoice_id = i.id AND x.position = l.tax_position
				WHERE i.kind = 'invoice' AND i.customer_id = $1 AND (l.period_from IS NULL OR l.period_from <= $2)`, customer, last)
			cents = h.number(`SELECT count(*) FROM invoices i JOIN invoice_lines l ON l.invoice_id = i.id WHERE i.kind = 'invoice' AND i.customer_id = $1`, customer)
		}
		want := int(says[int64(m.GetNumber())] / 100) //nolint:gosec // a small number
		if got > want+cents || got < want-cents {
			t.Errorf("client %d was billed %d.%02d, and the try has said %d.%02d", m.GetNumber(), got/100, got%100, want/100, want%100)
		}
		if got > 0 {
			bills++
		}
	}
	if bills < 8 || registered < 5 {
		t.Errorf("only %d of them got bills, and %d have domains", bills, registered)
	}
}

// one is a WHMCS with one client, who has a site, looked after by the module, and owes a bill.
func one(t *testing.T, change func(*whmcstest.Host)) (h *harness, project, program uuid.UUID) {
	t.Helper()
	h = moves(t)
	day := func(month time.Month, n int) time.Time { return time.Date(2026, month, n, 0, 0, 0, 0, time.UTC) }
	host := usual(2, 1)
	host.Clients = []whmcstest.Client{{ID: 1, First: "John", Last: "Smith", Email: "john@shoes.example", Street: "Hauptstraße 1", City: "Berlin", Post: "10115", Country: "DE", Status: "Active", Currency: 1, Since: day(1, 5)}}
	host.Products = host.Products[:1]
	host.Products[0].Name = "Small"
	host.Services = []whmcstest.Service{{ID: 1, Client: 1, Product: 1, Domain: "shoes.example", User: "shoes", Cycle: "Monthly", Status: "Active", Price: 1000, Since: day(1, 5), Next: time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC), Gateway: "stripe"}}
	host.Extras, host.Domains, host.Items, host.Invoices, host.Money, host.Credits, host.Tickets = nil, nil, nil, nil, nil, nil, nil
	if change != nil {
		change(host)
	}
	node := h.one(`INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, facts) VALUES (gen_random_uuid(), 'n', '{web}', now(), 's', now(), '{}') RETURNING id`)
	h.one(`INSERT INTO plans (name, created_at, updated_at) VALUES ($1, now(), now()) RETURNING id`, host.Products[0].Plan)
	project = h.one(`INSERT INTO hosting_accounts (name, uid, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at) VALUES ('shoes', 100001, $1, 100, 1, 1, now(), now()) RETURNING id`, node)
	h.exec(`INSERT INTO project_limits (account_id, kind, most) VALUES ($1, 'sites', 3), ($1, 'cpu', 100), ($1, 'memory', 1), ($1, 'processes', 1)`, project)
	program = h.one(`INSERT INTO users (email, name, webauthn_handle, program) VALUES ('w@program.invalid', 'WHMCS', 'w', true) RETURNING id`)
	h.exec(`INSERT INTO programs (id, may, created_at) VALUES ($1, '{}', now())`, program)
	h.exec(`INSERT INTO elsewhere_services (project_id, program_id, number, client_number, created_at) VALUES ($1, $2, '1', '1', '2026-01-05')`, project, program)
	h.stops(host)
	return h, project, program
}

// bill is one of John's.
func bill(id int, due time.Time, lines ...whmcstest.Line) whmcstest.Invoice {
	i := whmcstest.Invoice{ID: id, Client: 1, Number: "R-" + number(int64(id)), Date: due.AddDate(0, 0, -14), Due: due, Status: "Unpaid", Gateway: "stripe", Lines: lines}
	for _, l := range lines {
		i.Subtotal += l.Amount
	}
	i.Total = i.Subtotal
	return i
}

// all is what is in the tables that a move changes, without what counts changes and says when.
func (h *harness) all() map[string]string {
	h.t.Helper()
	out := map[string]string{}
	for _, table := range strings.Fields("organizations hosting_accounts elsewhere_services elsewhere_clients suspensions subscriptions buyers project_limits memberships late_bills late_projects old_moved resellers") {
		var s string
		h.ok("read "+table, h.st.Pool().QueryRow(h.t.Context(), `SELECT coalesce(string_agg(x, E'\n' ORDER BY x), '') FROM (SELECT (to_jsonb(t) - ARRAY['generation', 'updated_at', 'at', 'by', 'suspended_at', 'suspended_by'])::text AS x FROM `+table+` t) y`).Scan(&s))
		out[table] = s
	}
	return out
}

func (h *harness) same(what string, was map[string]string) {
	h.t.Helper()
	is := h.all()
	for table := range was {
		if is[table] != was[table] {
			h.t.Errorf("%s, %s are not as before:\n%s\n---\n%s", what, table, is[table], was[table])
		}
	}
}

func (h *harness) back(n uint64) error {
	_, err := h.s.TakeOldClientBack(h.ctx, &oldbillingv1.TakeOldClientBackRequest{Number: n})
	return err
}

func (h *harness) text(sql string, args ...any) (s string) {
	h.t.Helper()
	if err := h.st.Pool().QueryRow(h.t.Context(), sql, args...).Scan(&s); err != nil {
		h.t.Fatalf("%s: %v", sql, err)
	}
	return s
}

// TestOneComes has one client come whom the module knows and has suspended, and go back: all is as it was.
func TestOneComes(t *testing.T) {
	due := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	h, project, program := one(t, func(host *whmcstest.Host) {
		host.Clients[0].Credit = 300
		host.Credits = []whmcstest.Credited{{Client: 1, On: due, Text: "Kind", Amount: 300}}
		host.Services[0].Status, host.Services[0].Next = "Suspended", due
		host.Extras = []whmcstest.Extra{{ID: 1, Client: 1, Service: 1, Name: "Care", Cycle: "Monthly", Price: 500, Since: due, Next: due.AddDate(0, 1, 0), Status: "Active", Gateway: "stripe"}}
		host.Items = []whmcstest.Item{{ID: 1, Client: 1, Text: "A new logo", Amount: 9900, Action: 3, On: due.AddDate(0, 2, 0)}}
		host.Invoices = []whmcstest.Invoice{
			bill(90, due, whmcstest.Line{Kind: "Hosting", For: 1, Text: "Small - shoes.example (05/12/2026 - 04/01/2027)\nSpace: 10 GB", Amount: 1000, Due: due}, whmcstest.Line{Kind: "", Text: "Late fee", Amount: 250}),
			bill(91, due.AddDate(0, 0, 40), whmcstest.Line{Kind: "", Text: "Advice", Amount: 700}),
		}
	})
	john := h.one(`INSERT INTO organizations (name, kind, brand_id, created_at) SELECT 'John', 'customer', id, now() FROM brands WHERE host IS NULL RETURNING id`)
	h.exec(`INSERT INTO elsewhere_clients (program_id, number, customer_id, email, created_at) VALUES ($1, '1', $2, 'john@shoes.example', now())`, program, john)
	h.exec(`UPDATE hosting_accounts SET customer_id = $1, suspended_at = now(), suspended_for = 'Pay first' WHERE id = $2`, john, project)
	h.exec(`INSERT INTO suspensions (account_id, kind, at, reason) VALUES ($1, 'elsewhere', now(), 'Pay first')`, project)
	was := h.all()

	h.comes(1)
	h.allCame()
	ledgertest.Check(t, h.st.Pool(), "once they are here")
	m := h.movers(oldbillingv1.OldMoverState_OLD_MOVER_STATE_HERE)
	if len(m) != 1 || m[0].GetCustomerId() != john.String() || m[0].GetName() != "John Smith" || m[0].GetCustomerName() != "John" || !m[0].GetCameAt().AsTime().Equal(h.now) {
		t.Fatalf("who came: %v", m)
	}
	for what, x := range map[string][2]string{
		"their contracts": {
			h.text(`SELECT string_agg(coalesce(nullif(s.called, ''), p.name) || ' ' || coalesce(s.agreed_amount, c.amount) || ' ' || c.period || ' from ' || (s.billed_to + 1), ', ' ORDER BY s.called) FROM subscriptions s JOIN products p ON p.id = s.product_id JOIN product_prices c ON c.id = s.price_id WHERE s.customer_id = $1`, john),
			"Small 1000 month from 2027-01-05, A new logo 9900 once from 2027-02-05, Care (shoes.example) 500 month from 2027-01-05",
		},
		// Their credit has paid a part of the first bill.
		"their bills": {
			h.text(`SELECT string_agg(i.number || ' of ' || i.issued_on || ' due ' || i.due_on || ' ' || i.gross || ' open ' || (SELECT sum(amount) FROM ledger_entries e WHERE e.invoice_id = i.id), ', ' ORDER BY i.number) FROM invoices i WHERE i.customer_id = $1`, john),
			"R-90 of 2026-11-21 due 2026-12-05 1250 open 950, R-91 of 2026-12-31 due 2027-01-14 700 open 700",
		},
		"the lines": {
			h.text(`SELECT string_agg(l.description || ' ' || l.net || coalesce(' ' || l.period_from || ' to ' || l.period_to, '') || CASE WHEN l.subscription_id IS NULL THEN '' ELSE ' of theirs' END, ', ' ORDER BY i.number, l.position) FROM invoices i JOIN invoice_lines l ON l.invoice_id = i.id WHERE i.customer_id = $1`, john),
			"Small - shoes.example (05/12/2026 - 04/01/2027) Space: 10 GB 1000 2026-12-05 to 2027-01-04 of theirs, Late fee 250, Advice 700",
		},
		"their project":      {h.text(`SELECT string_agg(u.kind || ': ' || u.reason, ', ') FROM hosting_accounts a JOIN plans p ON p.id = a.plan_id JOIN suspensions u ON u.account_id = a.id WHERE a.customer_id = $1 AND a.suspended_at IS NOT NULL`, john), "unpaid: Invoice R-90 is not paid. The project goes on by itself as soon as it is."},
		"who looks after it": {h.text(`SELECT count(*)::text FROM elsewhere_services`), "0"},
		"their details":      {h.text(`SELECT name || ', ' || array_to_string(address_lines, ' / ') || ', ' || postcode || ' ' || city || ', ' || country || ', ' || email || ', ' || firm FROM buyers WHERE customer_id = $1`, john), "John Smith, Hauptstraße 1, 10115 Berlin, DE, john@shoes.example, false"},
	} {
		if x[0] != x[1] {
			t.Errorf("%s:\n  %s, and not\n  %s", what, x[0], x[1])
		}
	}
	// The bills are written down by their IDs, as the old addresses have these.
	if got := h.text(`SELECT string_agg(kind || ' ' || number, ', ' ORDER BY kind, number) FROM old_moved`); got != "addon 1, bill 90, bill 91, item 1, service 1" {
		t.Errorf("it is written down: %s", got)
	}

	h.ok("take them back", h.back(1))
	h.same("back again", was)
	ledgertest.Check(t, h.st.Pool(), "once they are back")
	h.code("take them back twice", h.back(1), connect.CodeNotFound, "this client is not here")
	if d := h.day(); d.GetBack() != 1 || d.GetHere() != 0 || d.GetReady() != 1 {
		t.Errorf("after that, it is %v", d)
	}
	// Once more, it goes as the first time. Once they pay, the project goes on.
	h.now = h.now.Add(time.Hour)
	h.comes(1)
	h.allCame()
	ledgertest.Check(t, h.st.Pool(), "once they are here again")
	if n := h.number(`SELECT count(*) FROM products`); n != 3 {
		t.Errorf("there are %d products, and not one for each kind of thing", n)
	}
	open := h.one(`SELECT i.id FROM invoices i WHERE i.number = 'R-90' AND (SELECT sum(amount) FROM ledger_entries e WHERE e.invoice_id = i.id) > 0`)
	_, err := h.billing.RecordPayment(h.ctx, &billingv1.RecordPaymentRequest{CustomerId: john.String(), InvoiceId: open.String(), Amount: &salesv1.Money{Units: 950, Currency: "EUR"}, Method: billingv1.PaymentMethod_PAYMENT_METHOD_TRANSFER, ReceivedOn: timestamppb.New(h.now), Key: uuid.NewString()})
	h.ok("pay", err)
	if n := h.number(`SELECT count(*) FROM suspensions`); n != 0 {
		t.Errorf("the project is suspended for %d reasons, though they have paid", n)
	}
	h.code("go back after a payment", h.back(1), connect.CodeFailedPrecondition, "something has been booked")
}

// says has the kept database say something else.
func (h *harness) says(change func(*Kept)) {
	h.t.Helper()
	k, _, row, err := h.s.kept(h.ctx, h.st.Queries(), h.seller)
	h.ok("read what is kept", err)
	change(k)
	var out bytes.Buffer
	z := gzip.NewWriter(&out)
	h.ok("write it", json.NewEncoder(z).Encode(k))
	h.ok("write it", z.Close())
	h.exec(`UPDATE old_billings SET book = $1, read_at = $2`, out.Bytes(), row.ReadAt.Add(time.Second))
}

var owed = time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)

// TestNothingIsLeft: if a sum is another one in the end, or something goes wrong on the way, nothing was done.
func TestNothingIsLeft(t *testing.T) {
	owes := func(host *whmcstest.Host) {
		host.Clients[0].Credit = 300
		host.Invoices = []whmcstest.Invoice{bill(90, owed, whmcstest.Line{Kind: "Hosting", For: 1, Text: "Small", Amount: 1000, Due: owed})}
	}
	for name, c := range map[string]struct {
		change func(h *harness)
		why    string
	}{
		"they owe more": {func(h *harness) { h.says(func(k *Kept) { k.Book.Summed[0].Owed += 100 }) }, "They would owe 10.00 EUR, and WHMCS says 10.01."},
		"they have less": {func(h *harness) {
			h.exec(`CREATE FUNCTION less() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.account IN ('credit', 'opening') AND abs(NEW.amount) = 300 THEN NEW.amount := sign(NEW.amount) * 299; END IF; RETURN NEW; END $$; CREATE TRIGGER less BEFORE INSERT ON ledger_entries FOR EACH ROW EXECUTE FUNCTION less()`)
		}, "They would have a credit of 2.99 EUR, and WHMCS says 3.00."},
		"another price": {func(h *harness) {
			h.exec(`CREATE FUNCTION dearer() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN NEW.agreed_amount := 1001; NEW.agreed_at := now(); RETURN NEW; END $$; CREATE TRIGGER dearer BEFORE INSERT ON subscriptions FOR EACH ROW EXECUTE FUNCTION dearer()`)
		}, "They would be billed 142.92 EUR, and for the next year, the try has said 142.80."},
		"another day": {func(h *harness) {
			h.exec(`CREATE FUNCTION early() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN NEW.billed_to := NEW.billed_to - 31; RETURN NEW; END $$; CREATE TRIGGER early BEFORE INSERT ON subscriptions FOR EACH ROW EXECUTE FUNCTION early()`)
		}, "They would be billed 154.70 EUR, and for the next year, the try has said 142.80."},
		"other taxes": {func(h *harness) {
			h.exec(`CREATE FUNCTION exempt() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN NEW.country := 'CH'; RETURN NEW; END $$; CREATE TRIGGER exempt BEFORE INSERT ON buyers FOR EACH ROW EXECUTE FUNCTION exempt()`)
		}, "They would be billed 120.00 EUR, and for the next year, the try has said 142.80."},
		"paid too much":             {func(h *harness) { h.says(func(k *Kept) { k.Book.Owing[0].Open = -100 }) }, "Of bill R-90, more was paid than it is for, and it is not paid: correct it in WHMCS."},
		"half a cent":               {func(h *harness) { h.says(func(k *Kept) { k.Book.Owing[0].Open += 50 }) }, "What is open of bill R-90 is 10.005, which is no amount in EUR."},
		"a client who is not there": {func(h *harness) { h.says(func(k *Kept) { delete(k.Book.Clients, 1) }) }, "This database has no such client any more."},
		"a fault of ours":           {func(h *harness) { h.exec(`ALTER TABLE old_moved ADD CHECK (kind <> 'bill')`) }, "Something went wrong, and nothing was changed."},
		"whoever asked is gone":     {func(h *harness) { h.exec(`UPDATE old_clients SET asked_by = NULL`) }, "Whoever asked for this is gone: ask again."},
		"a plan that is gone":       {func(h *harness) { h.exec(`DELETE FROM plans`) }, "Small: nobody has said yet what it becomes."},
		"the project was sold": {func(h *harness) {
			h.exec(`INSERT INTO organizations (name, kind, brand_id, created_at) SELECT 'Mary', 'customer', id, now() FROM brands WHERE host IS NULL`)
			h.exec(`UPDATE hosting_accounts SET customer_id = (SELECT id FROM organizations WHERE name = 'Mary')`)
		}, "Shoes.example: The project shoes belongs to Mary."},
	} {
		h, _, _ := one(t, owes)
		// It changes once they were asked to come.
		_, err := h.s.MoveOldClients(h.ctx, &oldbillingv1.MoveOldClientsRequest{Numbers: []uint64{1}, EvenSo: true})
		h.ok("ask", err)
		c.change(h)
		was := h.all()
		products := h.number(`SELECT count(*) FROM products`)
		h.ok("a round", h.s.MoveRound(t.Context()))
		m := h.movers(oldbillingv1.OldMoverState_OLD_MOVER_STATE_UNSPECIFIED)
		if len(m) != 1 || m[0].GetState() != oldbillingv1.OldMoverState_OLD_MOVER_STATE_FAILED || !strings.Contains(m[0].GetProblem(), c.why) || m[0].GetProblem() == "" {
			t.Errorf("%s: %v, and not %q", name, m, c.why)
		}
		h.same(name, was)
		if n := h.number(`SELECT count(*) FROM products`); n != products {
			t.Errorf("%s: there are %d products, and %d before", name, n, products)
		}
		if n := h.number(`SELECT count(*) FROM invoices`) + h.number(`SELECT count(*) FROM ledger_movements`); n != 0 {
			t.Errorf("%s: %d things are left in the books", name, n)
		}
	}
}

// TestNobodyGoesBack with whom something has happened.
func TestNobodyGoesBack(t *testing.T) {
	h, project, _ := one(t, func(host *whmcstest.Host) {
		host.Invoices = []whmcstest.Invoice{bill(90, owed, whmcstest.Line{Kind: "Hosting", For: 1, Text: "Small", Amount: 1000, Due: owed})}
	})
	h.comes(1)
	h.allCame()
	john := uuid.MustParse(h.movers(oldbillingv1.OldMoverState_OLD_MOVER_STATE_HERE)[0].GetCustomerId())
	if name := h.text(`SELECT name FROM organizations WHERE id = $1`, john); name != "John Smith" {
		t.Errorf("they are called %s", name)
	}
	later := h.now.Add(time.Hour)
	for _, c := range []struct{ why, do, undo string }{
		{"a bill was written", `INSERT INTO invoices (seller_id, customer_id, kind, currency, net, tax, gross, language, created_at, updated_at) SELECT seller_id, $1, 'invoice', 'EUR', 1, 0, 1, 'en', $2, $2 FROM brands WHERE host IS NULL`, `DELETE FROM invoices WHERE kind = 'invoice'`},
		{"they have written to you", `INSERT INTO tickets (number, thread, customer_id, topic, subject, since, language, created_at, changed_at) VALUES ('T-1', 't', $1, 'other', 'Hello', $2, 'en', $2, $2)`, `DELETE FROM tickets`},
		{"somebody of them has signed in", `INSERT INTO memberships (user_id, organization_id, role, created_at) SELECT id, $1, 'owner', $2 FROM users WHERE name = 'Ada'`, `DELETE FROM memberships WHERE role = 'owner'`},
		{"what they have was changed", `INSERT INTO subscriptions (customer_id, product_id, price_id, started_at) SELECT $1, product_id, price_id, $2 FROM subscriptions LIMIT 1`, `DELETE FROM subscriptions WHERE billed_to IS NULL`},
		{"they have customers of their own", `WITH p AS (INSERT INTO reseller_plans (name, largest_id, created_at, updated_at) SELECT 'R', id, now(), now() FROM plans LIMIT 1 RETURNING id), r AS (INSERT INTO resellers (organization_id, plan_id, since) SELECT $1, id, now() FROM p RETURNING organization_id) INSERT INTO organizations (name, kind, brand_id, reseller_id, created_at) SELECT 'Below', 'customer', b.id, r.organization_id, $2 FROM brands b, r WHERE b.host IS NULL`, ``},
	} {
		h.exec(c.do, john, later)
		h.code(c.why, h.back(1), connect.CodeFailedPrecondition, "John Smith cannot go back: since they came, "+c.why)
		if c.undo != "" {
			h.exec(c.undo)
		}
	}
	h.exec(`DELETE FROM organizations WHERE name = 'Below'`)
	h.exec(`DELETE FROM resellers`)
	h.exec(`UPDATE old_moved SET subscription_id = NULL WHERE kind = 'service'`)
	h.code("a contract that is gone", h.back(1), connect.CodeFailedPrecondition, "what they had was changed")
	h.exec(`UPDATE old_moved SET subscription_id = (SELECT id FROM subscriptions) WHERE kind = 'service'`)
	h.ok("after all that, they go back", h.back(1))
	ledgertest.Check(t, h.st.Pool(), "without them")
	// The move had made the customer. What was open is on no list any more.
	if n := h.number(`SELECT count(*) FROM organizations WHERE kind = 'customer'`); n != 0 {
		t.Errorf("%d customers are left", n)
	}
	if n := h.number(`SELECT count(*) FROM hosting_accounts WHERE id = $1 AND customer_id IS NULL AND subscription_id IS NULL`, project); n != 1 {
		t.Error("the project is not the host's again")
	}
	r, err := h.billing.ListAllInvoices(h.ctx, &billingv1.ListAllInvoicesRequest{})
	h.ok("list bills", err)
	if len(r.GetInvoices()) != 0 {
		t.Errorf("there are still bills: %v", r.GetInvoices())
	}
	h.comes(1)
	h.exec(`UPDATE old_clients SET customer_id = NULL`)
	h.code("a customer who is gone", h.back(1), connect.CodeFailedPrecondition, "was removed")
	if err := h.s.carry(t.Context(), h.seller, 1); !errors.Is(err, errNotWaiting) {
		t.Errorf("somebody who is here comes: %v", err)
	}
}

// TestWhatElseComes: something free, something that ends, a second name, and a number for the tax office.
func TestWhatElseComes(t *testing.T) {
	h, _, _ := one(t, func(host *whmcstest.Host) {
		c := &host.Clients[0]
		c.Company, c.TaxID, c.Exempt, c.Country, c.Contact = "Chaussures John SARL", "FR12345678901", true, "FR", "books@shoes.example"
		s := host.Services[0]
		s.ID, s.Domain, s.User, s.Cycle, s.Price, s.Since = 2, "free.example", "", "Free Account", 0, time.Time{}
		host.Services = append(host.Services, s)
		s.ID, s.Domain, s.Cycle, s.Price, s.Ends, s.Since = 3, "ends.example", "Annually", 5000, true, owed
		host.Services = append(host.Services, s)
	})
	h.exec(`INSERT INTO organizations (name, kind, brand_id, created_at) SELECT 'chaussures john sarl', 'customer', id, now() FROM brands WHERE host IS NULL`)
	none, err := json.Marshal(Answers{Things: map[string]ThingAnswer{"service:2": {None: true}, "service:3": {None: true}}})
	h.ok("answers", err)
	h.exec(`UPDATE old_billings SET answers = $1`, none)
	h.comes(1)
	h.allCame()
	for what, x := range map[string][2]string{
		"their name":    {h.movers(oldbillingv1.OldMoverState_OLD_MOVER_STATE_HERE)[0].GetCustomerName(), "Chaussures John SARL (1)"},
		"their details": {h.text(`SELECT name || ' ' || firm || ' ' || tax_number || ' ' || number_state || ' ' || accepted_why || ' ' || copies[1] FROM buyers`), "Chaussures John SARL true FR12345678901 accepted WHMCS took no taxes for it books@shoes.example"},
		"their contracts": {
			h.text(`SELECT string_agg(coalesce(nullif(s.called, ''), p.name) || ' ' || coalesce(s.agreed_amount, c.amount) || ' ' || c.period || ' since ' || s.started_at::date || ' billed to ' || s.billed_to || coalesce(' ends ' || s.ends_on || ' by ' || s.ending_how, ''), ', ' ORDER BY s.called) FROM subscriptions s JOIN products p ON p.id = s.product_id JOIN product_prices c ON c.id = s.price_id`),
			"Small 1000 month since 2026-01-05 billed to 2027-01-04, Small (ends.example) 5000 year since 2026-12-05 billed to 2027-01-04 ends 2027-01-04 by customer, Small (free.example) 0 month since 2026-12-29 billed to 2027-01-27",
		},
	} {
		if x[0] != x[1] {
			t.Errorf("%s:\n  %s, and not\n  %s", what, x[0], x[1])
		}
	}
	// What it is called is on their pages, too.
	r, err := h.sales.ListSubscriptions(h.ctx, &salesv1.ListSubscriptionsRequest{CustomerId: h.movers(oldbillingv1.OldMoverState_OLD_MOVER_STATE_HERE)[0].GetCustomerId()})
	h.ok("list what they have", err)
	if !slices.ContainsFunc(r.GetSubscriptions(), func(s *salesv1.Subscription) bool { return s.GetProductName() == "Small (ends.example)" }) {
		t.Errorf("what they have: %v", r.GetSubscriptions())
	}
}

// TestTheDay: what is needed before anybody comes, and how it is stopped.
func TestTheDay(t *testing.T) {
	h, _, _ := one(t, nil)
	ask := func(r *oldbillingv1.MoveOldClientsRequest) error {
		_, err := h.s.MoveOldClients(h.ctx, r)
		return err
	}
	h.code("nobody", ask(&oldbillingv1.MoveOldClientsRequest{}), connect.CodeInvalidArgument, "say who comes")
	h.code("some, and all", ask(&oldbillingv1.MoveOldClientsRequest{All: true, Numbers: []uint64{1}}), connect.CodeInvalidArgument, "say who comes")
	// There was no bill in the last year, so nobody knows how it reckons.
	if d := h.day(); needs(d) != "KNOWN" || len(d.GetBrands()) != 1 || d.GetBrands()[0].GetName() != "Ada Hosting GmbH" {
		t.Errorf("it is %v", d)
	}
	h.code("without a look", ask(&oldbillingv1.MoveOldClientsRequest{All: true}), connect.CodeFailedPrecondition, "reckons in this installation. Compare the sums yourself")
	h.code("a brand that is none", ask(&oldbillingv1.MoveOldClientsRequest{All: true, EvenSo: true, BrandId: uuid.NewString()}), connect.CodeFailedPrecondition, "choose a brand")
	h.code("somebody else", ask(&oldbillingv1.MoveOldClientsRequest{Numbers: []uint64{7}, EvenSo: true}), connect.CodeFailedPrecondition, "nobody can come now")
	h.exec(`UPDATE sellers SET city = ''`)
	h.code("a firm without a city", ask(&oldbillingv1.MoveOldClientsRequest{All: true, EvenSo: true}), connect.CodeFailedPrecondition, "say who sells")
	if got := needs(h.day()); got != "SELLER KNOWN" {
		t.Errorf("it needs %s", got)
	}
	h.exec(`UPDATE sellers SET city = 'Berlin'`)

	stop := func(is bool) error {
		_, err := h.s.SayOldStopped(h.ctx, &oldbillingv1.SayOldStoppedRequest{Stopped: is})
		return err
	}
	h.ok("ask", ask(&oldbillingv1.MoveOldClientsRequest{All: true, EvenSo: true}))
	if d := h.day(); d.GetWaiting() != 1 || d.GetReady() != 0 {
		t.Errorf("%v", d)
	}
	h.code("ask twice", ask(&oldbillingv1.MoveOldClientsRequest{All: true, EvenSo: true}), connect.CodeFailedPrecondition, "nobody can come now")
	r, err := h.s.StopMovingOldClients(h.ctx, &oldbillingv1.StopMovingOldClientsRequest{})
	h.ok("stop", err)
	h.ok("a round", h.s.MoveRound(t.Context()))
	if d := h.day(); r.GetStopped() != 1 || d.GetWaiting()+d.GetHere() != 0 {
		t.Errorf("%d were stopped: %v", r.GetStopped(), d)
	}
	// It goes on there: nobody comes until it is stopped again, and a newer database is here.
	h.ok("ask", ask(&oldbillingv1.MoveOldClientsRequest{All: true, EvenSo: true}))
	h.ok("say that it goes on", stop(false))
	h.now = h.now.Add(time.Hour)
	if d := h.day(); d.GetWaiting() != 0 || needs(d) != "KNOWN STOPPED LAST" || d.GetStoppedAt() != nil {
		t.Errorf("%v", d)
	}
	h.ok("say it twice", stop(false))
	was := h.text(`SELECT encode(book, 'base64') FROM old_billings`)
	h.upload(h.dump(usual(3, 5))) // while it goes on, there are no old bills
	if n := h.number(`SELECT count(*) FROM old_bills`); n != 0 {
		t.Errorf("there are %d old bills", n)
	}
	h.exec(`UPDATE old_billings SET book = decode($1, 'base64'), read_at = read_at + interval '1 second', sent_at = $2`, was, h.now.Add(-time.Hour))
	h.ok("stop it", stop(true))
	if got := needs(h.day()); got != "KNOWN LAST" {
		t.Errorf("it needs %s", got)
	}
	h.code("with a database from before", ask(&oldbillingv1.MoveOldClientsRequest{All: true, EvenSo: true}), connect.CodeFailedPrecondition, "is from before WHMCS was stopped")
	h.exec(`UPDATE old_billings SET sent_at = $1`, h.now)
	h.ok("ask", ask(&oldbillingv1.MoveOldClientsRequest{All: true, EvenSo: true}))
	// The file itself is old.
	h.says(func(k *Kept) { k.Book.Day = k.Book.Day.AddDate(0, 0, -3) })
	h.ok("a round", h.s.MoveRound(t.Context()))
	m := h.movers(oldbillingv1.OldMoverState_OLD_MOVER_STATE_UNSPECIFIED)
	if len(m) != 1 || !strings.Contains(m[0].GetProblem(), "The database that was read is from 25 December 2026") {
		t.Errorf("with an old file: %v", m)
	}
	if d := h.day(); d.GetFailed() != 1 {
		t.Errorf("%v", d)
	}
	h.exec(`DELETE FROM old_billings`)
	if d := h.day(); needs(d) != "READ" || h.movers(oldbillingv1.OldMoverState_OLD_MOVER_STATE_FAILED)[0].GetName() != "" {
		t.Errorf("without a database: %v", d)
	}
}

// TestWhichBill: a project stays suspended for the bill that is about it, and not for another one that is late, too.
func TestWhichBill(t *testing.T) {
	fee := whmcstest.Line{Text: "Late fee", Amount: 100}
	for name, c := range map[string]struct {
		lines []whmcstest.Line // of the second bill
		want  string
	}{
		"its own":          {[]whmcstest.Line{{Kind: "Hosting", For: 1, Text: "Small", Amount: 1000, Due: owed}}, "Invoice R-91 is not paid."},
		"that of an addon": {[]whmcstest.Line{{Kind: "Addon", For: 1, Text: "Care", Amount: 500, Due: owed}}, "Invoice R-91 is not paid."},
		"none of them":     {[]whmcstest.Line{fee}, "Invoice R-90 is not paid."},
	} {
		h, project, _ := one(t, func(host *whmcstest.Host) {
			host.Extras = []whmcstest.Extra{{ID: 1, Client: 1, Service: 1, Name: "Care", Cycle: "Monthly", Price: 500, Since: owed, Next: host.Services[0].Next, Status: "Active", Gateway: "stripe"}}
			host.Invoices = []whmcstest.Invoice{bill(90, owed.AddDate(0, 0, -9), fee), bill(91, owed, c.lines...), bill(92, owed.AddDate(0, 0, 60), whmcstest.Line{Kind: "Hosting", For: 1, Text: "Later", Amount: 1000, Due: owed.AddDate(0, 0, 60)})}
		})
		h.exec(`INSERT INTO suspensions (account_id, kind, at, reason) VALUES ($1, 'elsewhere', now(), 'Pay first')`, project)
		h.comes(1)
		h.allCame()
		if got := h.text(`SELECT string_agg(reason, ', ') FROM suspensions`); !strings.HasPrefix(got, c.want) {
			t.Errorf("%s: %s", name, got)
		}
	}
	// Nothing is late: the staff look at it. They had a reason of their own already, which stays when the client goes back.
	h, project, _ := one(t, nil)
	h.exec(`INSERT INTO suspensions (account_id, kind, at, reason) VALUES ($1, 'elsewhere', now(), 'He asked for it'), ($1, 'staff', now(), 'It sends spam')`, project)
	was := h.all()
	h.comes(1)
	h.allCame()
	if got := h.text(`SELECT string_agg(kind || ' ' || reason, ', ') FROM suspensions`); got != "staff It sends spam" {
		t.Errorf("with a reason of the staff: %s", got)
	}
	h.ok("take them back", h.back(1))
	if is := h.all(); is["suspensions"] != was["suspensions"] {
		t.Errorf("after that: %s, and not %s", is["suspensions"], was["suspensions"])
	}
	// Without the program, it is the staff who let it go on.
	h.exec(`DELETE FROM suspensions WHERE kind = 'staff'`)
	h.now = h.now.Add(time.Hour)
	h.comes(1)
	h.allCame()
	if got := h.text(`SELECT string_agg(kind || ' ' || reason, ', ') FROM suspensions`); got != "staff He asked for it" {
		t.Errorf("without a bill: %s", got)
	}
	h.exec(`DELETE FROM users WHERE program`)
	h.ok("take them back", h.back(1))
	if got := h.text(`SELECT string_agg(kind || ' ' || reason, ', ') FROM suspensions`); got != "staff He asked for it" {
		t.Errorf("without its program: %s", got)
	}
}

// TestSameProducts: what several clients have becomes one product, also for those who host for others twice. And whoever is here keeps their
// billing details.
func TestSameProducts(t *testing.T) {
	h, project, _ := one(t, func(host *whmcstest.Host) {
		host.Products = append(host.Products, whmcstest.Product{ID: 2, Name: "Studio", Kind: resellerAccount, Module: "cpanel", Plan: "studio", Monthly: 2000, Taxed: true})
		s := host.Services[0]
		host.Services = nil
		for n := range 3 {
			c := host.Clients[0]
			c.ID, c.Email = n+1, number(int64(n))+c.Email
			if n > 0 {
				host.Clients = append(host.Clients, c)
			}
			for i, product := range []int{1, 2, 2} {
				x := s
				x.ID, x.Client, x.Product, x.Domain, x.User = 3*n+i+1, n+1, product, "", ""
				host.Services = append(host.Services, x)
			}
		}
	})
	reselling := h.one(`INSERT INTO reseller_plans (name, largest_id, created_at, updated_at) SELECT 'Resellers', id, now(), now() FROM plans LIMIT 1 RETURNING id`)
	plan := h.one(`SELECT id FROM plans LIMIT 1`)
	a := Answers{Products: map[string]ProductAnswer{"1": {Plan: &plan}, "2": {Reseller: &reselling}}, Things: map[string]ThingAnswer{}}
	for n := int64(1); n <= 9; n++ {
		a.Things["service:"+number(n)] = ThingAnswer{None: true}
	}
	a.Things["service:1"] = ThingAnswer{Project: &project}
	raw, err := json.Marshal(a)
	h.ok("answers", err)
	h.exec(`UPDATE old_billings SET answers = $1`, raw)
	// The first one is here, and is taxed as somebody in Switzerland.
	john := h.one(`INSERT INTO organizations (name, kind, brand_id, created_at) SELECT 'John', 'customer', id, now() FROM brands WHERE host IS NULL RETURNING id`)
	h.exec(`INSERT INTO buyers (customer_id, firm, name, address_lines, postcode, city, region, country, email, language, tax_number, number_state, created_at, updated_at) VALUES ($1, false, 'John S.', '{Bahnhofstrasse 1}', '8001', 'Zürich', '', 'CH', '', 'de', '', 'none', now(), now())`, john)
	h.exec(`UPDATE old_billings SET answers = jsonb_set(answers, '{clients}', $1)`, `{"1": {"customer": "`+john.String()+`"}}`)
	h.comes(1, 2)
	h.allCame()
	if got := h.text(`SELECT string_agg(p.name || ' ' || p.kind || ' ' || (SELECT count(*) FROM subscriptions s WHERE s.product_id = p.id), ', ' ORDER BY p.name) FROM products p`); got != "Small hosting 2, Studio reselling 2, Studio, one more other 2" {
		t.Errorf("the products are %s", got)
	}
	if got := h.text(`SELECT name FROM buyers WHERE customer_id = $1`, john); got != "John S." {
		t.Errorf("their billing details are those of %s now", got)
	}
	// The project is John's now, by what he has. Nobody else can come with it.
	h.exec(`UPDATE old_billings SET answers = jsonb_set(answers, '{things,service:7}', $1)`, `{"project": "`+project.String()+`"}`)
	c, err := h.s.ReadOldClient(h.ctx, &oldbillingv1.ReadOldClientRequest{Number: 3})
	h.ok("read the third client", err)
	if !slices.ContainsFunc(c.GetThings(), func(x *oldbillingv1.OldThing) bool {
		return strings.Contains(x.GetText(), "The project shoes belongs to something that its customer has here already")
	}) {
		t.Errorf("the third client: %v", c.GetThings())
	}
	// John goes back, and is a customer still, with his details.
	h.ok("take John back", h.back(1))
	if got := h.text(`SELECT o.name || ' ' || b.name FROM organizations o JOIN buyers b ON b.customer_id = o.id WHERE o.id = $1`, john); got != "John John S." || h.number(`SELECT count(*) FROM resellers`) != 1 {
		t.Errorf("after that: %s", got)
	}
}

// TestPlanIsGone: a project had a plan that nobody has any more when its customer goes back. It keeps what it has.
func TestPlanIsGone(t *testing.T) {
	h, project, _ := one(t, nil)
	old := h.one(`INSERT INTO plans (name, created_at, updated_at) VALUES ('Old', now(), now()) RETURNING id`)
	h.exec(`INSERT INTO plan_limits (plan_id, kind, most) SELECT id, 'sites', 7 FROM plans WHERE name <> 'Old'`)
	h.exec(`UPDATE hosting_accounts SET plan_id = $1 WHERE id = $2`, old, project)
	h.comes(1)
	h.allCame()
	h.exec(`DELETE FROM plans WHERE id = $1`, old)
	h.ok("take them back", h.back(1))
	if n := h.number(`SELECT count(*) FROM project_limits l JOIN hosting_accounts a ON a.id = l.account_id WHERE a.plan_id IS NULL AND l.kind = 'sites' AND l.most = 7`); n != 1 {
		t.Error("the project has other limits now")
	}
}

// AskFor and HandOver are a registrar who has what h.accounts says, and is silent about what h.silent has.
func (h *harness) AskFor(_ context.Context, seller uuid.UUID, name string) (domains.There, error) {
	if err := h.silent[name]; err != nil {
		return domains.There{}, err
	}
	end, ok := h.accounts[name]
	if !ok || seller != h.seller {
		return domains.There{}, domains.ErrNotThere
	}
	return domains.There{Domain: registrar.Domain{Name: name, State: registrar.StateActive, Ends: end}, Registrar: h.registrar, Holder: []byte("{}")}, nil
}

func (h *harness) HandOver(ctx context.Context, _ pgx.Tx, q *db.Queries, _ form.Caller, customer, contract uuid.UUID, there domains.There, now time.Time) (uuid.UUID, error) {
	d, err := q.InsertGivenDomain(ctx, db.InsertGivenDomainParams{Name: there.Name, CustomerID: customer, SubscriptionID: contract, RegistrarID: there.Registrar, Holder: there.Holder, NameServers: []string{}, RegisteredAt: &now, EndsAt: &there.Ends, Now: now})
	if err != nil {
		return uuid.Nil, err
	}
	return d.ID, q.DropUnsold(ctx, there.Name)
}

// has has a domain be in the host's account until a day, by the list and by the registrar itself.
func (h *harness) has(name string, listed, ends time.Time) {
	h.t.Helper()
	if h.registrar == uuid.Nil {
		h.registrar = h.one(`INSERT INTO registrars (seller_id, kind, account_id, trial, username, secret_sealed, currency, balance, checked_at, connected_at) VALUES ($1, 'openprovider', '1', false, 'x', 'x', 'EUR', 0, now(), now()) RETURNING id`, h.seller)
		for _, ending := range []string{"example", "com", "de", "net"} {
			p := h.one(`INSERT INTO products (seller_id, name, kind, shelf, created_at, updated_at) VALUES ($1, '.' || $2::text, 'domain', 'on_request', now(), now()) RETURNING id`, h.seller, ending)
			h.exec(`INSERT INTO domain_endings (name, product_id, registrar_id, place, looked_at) VALUES ($1, $2, $3, 1, now())`, ending, p, h.registrar)
		}
	}
	h.exec(`INSERT INTO unsold_domains (registrar_id, name, ends_at, found_at) VALUES ($1, $2, $3, now()) ON CONFLICT (registrar_id, name) DO UPDATE SET ends_at = $3`, h.registrar, name, listed)
	h.accounts[name] = ends
}
