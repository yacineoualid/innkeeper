// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/domains"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/registrar/registrartest"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// lost is a customer whose domain ran out, as they ended its contract.
type lost struct {
	*openShop
	world    *registrartest.World
	ctx      context.Context
	customer string
	id       uuid.UUID
	// ends is the day on which it ran out.
	ends time.Time
}

// days lets some go by, here and at the registrar.
func (h *lost) days(n int) {
	h.t.Helper()
	h.pass(n)
	h.world.Pass(time.Duration(n) * 24 * time.Hour)
	h.goes()
}

func (h *lost) goes() {
	h.t.Helper()
	for range 5 {
		h.ok("look after the domains", h.s.cfg.Domains.Tend(h.t.Context()))
		h.now = h.now.Add(time.Second)
	}
}

func (h *lost) state(want string) {
	h.t.Helper()
	if n := h.count(`SELECT count(*) FROM domains WHERE id = $1 AND state = $2`, h.id, want); n != 1 {
		h.t.Errorf("the domain is not %q", want)
	}
}

func outOf(t *testing.T, after int) *lost {
	h := &lost{openShop: newShop(t)}
	withHost(h.openShop)
	first := h.bought(h.small, "en", goodCard, anna(), 40)
	h.world, _ = withDomains(h.openShop)
	h.ctx, h.customer = h.owner(first, "anna@example.com")
	wish := &shopv1.DomainWish{Name: "tulips.com", Holder: holder(), NameServers: []string{"ns1.x.example", "ns2.x.example"}}
	req, _ := h.wishes(h.ctx, h.customer, h.finds(h.ctx, h.customer, "tulips.com").GetDomains()[0].GetPriceId(), wish)
	placed, err := h.s.OrderAgain(h.ctx, req)
	h.ok("order it", err)
	h.charged(placed.GetInvoiceId())
	h.goes()
	h.id = h.one(`SELECT id FROM domains`)
	h.exec(`UPDATE subscriptions s SET ended_at = now() WHERE NOT EXISTS (SELECT 1 FROM domains d WHERE d.subscription_id = s.id)`) // so that it is about the domain alone
	h.exec(`UPDATE subscriptions s SET ends_on = s.billed_to, ending_at = now(), ending_how = 'customer' FROM domains d WHERE d.subscription_id = s.id`)
	h.ends = h.now.UTC().AddDate(1, 0, 0)
	h.days(int(h.ends.Sub(h.now)/(24*time.Hour)) + after)
	h.over()
	h.state("out")
	h.letters()
	return h
}

// over has billing end the contract of the domain, and take what is owed for the hosting.
func (h *lost) over() {
	h.t.Helper()
	ctx, stop := context.WithCancel(h.t.Context())
	done := make(chan struct{})
	go func() { defer close(done); h.billing.Run(ctx) }()
	defer func() { stop(); <-done }()
	for range 100 {
		h.billing.Wake()
		if h.count(`SELECT count(*) FROM subscriptions WHERE ended_at IS NULL`) == 0 && h.count(`SELECT coalesce(sum(amount), 0) FROM ledger_entries WHERE account = 'receivable'`) == 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	h.t.Fatal("billing does not get to it")
}

func (h *lost) quote() (*shopv1.OrderAgainRequest, *shopv1.QuoteResponse, error) {
	wish := &shopv1.DomainWish{BackId: h.id.String()}
	res, err := h.s.QuoteAgain(h.ctx, &shopv1.QuoteAgainRequest{CustomerId: h.customer, Wish: wish})
	q := res.GetQuote()
	return &shopv1.OrderAgainRequest{CustomerId: h.customer, Key: uuid.NewString(), Gross: q.GetGross(), Facts: q.GetFacts(), Consents: q.GetConsents(), Wish: wish}, q, err
}

func (h *lost) orders() *shopv1.OrderAgainResponse {
	h.t.Helper()
	req, _, err := h.quote()
	h.ok("ask what it costs", err)
	placed, err := h.s.OrderAgain(h.ctx, req)
	h.ok("order it back", err)
	return placed
}

// lines are what a bill has, with its days counted from the one on which the domain ran out.
func (h *lost) lines(invoice string) (out []string) {
	h.t.Helper()
	rows, err := h.st.Pool().Query(h.t.Context(), `SELECT description || ' ' || price || coalesce(' until ' || period_to, '') FROM invoice_lines WHERE invoice_id = $1 ORDER BY position`, uuid.MustParse(invoice))
	h.ok("read a bill", err)
	defer rows.Close()
	for rows.Next() {
		var l string
		h.ok("read a line", rows.Scan(&l))
		out = append(out, l)
	}
	return out
}

// TestHasItBack: in the first days, a domain comes back for the price of a year, and later the host's
// price for that comes on top. The year at the registry began when it ran out.
func TestHasItBack(t *testing.T) {
	for after, want := range map[int]struct {
		gross int64
		cost  int64
	}{5: {1690, 10_52}, 45: {1690 + 9900, 80_00}} {
		h := outOf(t, after)
		req, q, err := h.quote()
		h.ok("ask what it costs", err)
		until := h.ends.AddDate(1, 0, -2-1) // Openprovider ends it two days before the registry does
		facts := strings.Join(q.GetFacts(), "\n")
		words := []string{"Domain tulips.com\n", "Price: €16.90 a year", "until", "We get it back as soon as it is paid, and it leads where it led.", "You take it until " + until.Format("2 January 2006") + " at least."}
		if want.gross > 1690 {
			words = append(words, "Once, for getting it back: €99.00.")
		}
		words[2] = until.Format("2 January 2006")
		for _, w := range words {
			if !strings.Contains(facts+"\n", w) {
				t.Errorf("without %q, the facts are\n%s", w, facts)
			}
		}
		if q.GetGross().GetUnits() != want.gross || strings.Contains(facts, "at the beginning") || strings.Contains(facts, "a year at least") || !slices.Contains(kinds(q), "DOMAIN") {
			t.Errorf("it costs %v, and they tick %v", q.GetGross(), kinds(q))
		}
		before := h.world.Balance()
		placed, err := h.s.OrderAgain(h.ctx, req)
		h.ok("order it", err)
		lines := []string{"Domain tulips.com 1690 until " + until.Format(time.DateOnly)}
		if want.gross > 1690 {
			lines = append([]string{"Domain tulips.com, getting it back 9900"}, lines...)
		}
		if got := h.lines(placed.GetInvoiceId()); !slices.Equal(got, lines) {
			t.Errorf("the bill has %q, want %q", got, lines)
		}
		h.goes()
		h.state("out")
		if r := h.reads(placed.GetToken()).GetRegisters(); !r.GetBack() || r.GetStep() != shopv1.DomainStep_DOMAIN_STEP_REGISTRY || r.GetProofOpen() {
			t.Errorf("before it is paid, the page has %v", r)
		}
		h.charged(placed.GetInvoiceId())
		h.now = h.now.Add(time.Hour)
		h.goes()
		h.state("active")
		if d, _ := h.world.Copy("tulips.com"); d.State != "active" || !slices.Equal(d.NameServers, []string{"ns1.x.example", "ns2.x.example"}) || before-h.world.Balance() != want.cost {
			t.Errorf("the registry has %+v, and it cost %d", d, before-h.world.Balance())
		}
		if r := h.reads(placed.GetToken()).GetRegisters(); r.GetStep() != shopv1.DomainStep_DOMAIN_STEP_READY {
			t.Errorf("at the end, the page has %v", r)
		}
		mails := h.letters()
		for subject, text := range map[string]string{"Your order ": "The domain comes back as soon as this is paid.", "tulips.com is yours again": "until " + h.ends.AddDate(1, 0, -2).Format("2 January 2006")} {
			if !slices.ContainsFunc(mails, func(m mailer.Email) bool {
				return strings.HasPrefix(m.Subject, subject) && strings.Contains(m.Text, text)
			}) {
				t.Errorf("without %q, they read %v", text, mails)
			}
		}
		// The next year costs what others do, and is billed by the day of the registry.
		if n := h.count(`SELECT count(*) FROM subscriptions s JOIN domains d ON d.subscription_id = s.id JOIN product_prices p ON p.id = s.price_id WHERE s.ended_at IS NULL AND s.billed_to = $1 AND p.amount = 1690 AND p.setup = 0 AND p.ended_at IS NULL AND s.anchor = extract(day FROM $1::date + 1)`, until); n != 1 {
			t.Error("its contract does not go on like others")
		}
		prices, err := h.st.Queries().ListAllPrices(h.ctx, h.one(`SELECT p.product_id FROM order_domains o JOIN orders r ON r.id = o.order_id JOIN product_prices p ON p.id = r.price_id WHERE o.back_id = $1`, h.id))
		h.ok("list the prices", err)
		if len(prices) != 2 { // of a year, and of getting one back
			t.Errorf("the staff see %v", prices)
		}
		_, _, err = h.quote()
		h.code("again", err, connect.CodeFailedPrecondition, "did not run out")
	}
}

// TestNotBack: who cannot have a domain back, and why.
func TestNotBack(t *testing.T) {
	h := outOf(t, 5)
	late, _, err := h.quote()
	h.ok("ask in the first days", err)
	other := h.one(`INSERT INTO organizations (name, kind) VALUES ('Berts Bikes', 'customer') RETURNING id`)
	h.exec(`INSERT INTO buyers (customer_id, firm, name, address_lines, postcode, city, region, country, email, language, tax_number, number_state, created_at, updated_at) SELECT $1, firm, name, address_lines, postcode, city, region, country, email, language, tax_number, number_state, now(), now() FROM buyers LIMIT 1`, other)
	_, err = h.s.QuoteAgain(h.ctx, &shopv1.QuoteAgainRequest{CustomerId: other.String(), Wish: &shopv1.DomainWish{BackId: h.id.String()}})
	h.code("somebody else's", err, connect.CodeNotFound, "")
	h.days(40)
	_, err = h.s.OrderAgain(h.ctx, late)
	h.code("at the old price", err, connect.CodeAborted, "")
	h.exec(`UPDATE product_prices SET ended_at = now() WHERE period = 'once' AND ended_at IS NULL`)
	_, _, err = h.quote()
	h.code("the host has no price for that", err, connect.CodeFailedPrecondition, "Please ask us")
	// If its project is gone, the page does not say that it leads where it led.
	project := h.one(`INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at, customer_id, removed_at) SELECT 'tulips', id, 1, 1, 1, now(), now(), $1, now() FROM nodes LIMIT 1 RETURNING id`, h.customer)
	h.exec(`UPDATE domains SET project_id = $1, name_servers = '{}'`, project)
	// An ending that is not on sale any more still has its price.
	h.exec(`UPDATE products SET shelf = 'preparing' WHERE kind = 'domain'`)
	h.exec(`UPDATE domains SET back_early = true`)
	_, q, err := h.quote()
	h.ok("one whose ending is not on sale", err)
	if facts := strings.Join(q.GetFacts(), "\n"); !strings.Contains(facts, "you say afterwards where it leads") || strings.Contains(facts, "where it led.") {
		t.Errorf("without its project, the facts are\n%s", facts)
	}
}

// TestBackTooLate: if somebody orders in the first days and pays once it costs more, the staff decide. If
// they give it up, all of the money goes back.
func TestBackTooLate(t *testing.T) {
	h := outOf(t, 30)
	h.exec(`UPDATE ways_to_pay SET removed_at = now()`)
	placed := h.orders()
	_, _, err := h.quote()
	h.code("a second time", err, connect.CodeFailedPrecondition, "only its bill has to be paid")
	h.days(15)
	if n := h.count(`SELECT count(*) FROM subscriptions s JOIN domains d ON d.subscription_id = s.id WHERE s.ended_at IS NOT NULL`); n != 1 {
		t.Error("they still owe something for a domain that costs more by now")
	}
	if n := h.count(`SELECT coalesce(sum(amount), 0) FROM ledger_entries WHERE account IN ('receivable', 'credit')`); n != 0 {
		t.Errorf("%d are owed or left", n)
	}
	if mails := h.letters(); !slices.ContainsFunc(mails, func(m mailer.Email) bool {
		return m.Subject == "The contract for tulips.com has ended" && strings.Contains(m.Text, "you owe nothing") && !strings.Contains(m.Text, "What you paid") &&
			strings.Contains(m.Text, "The registry wants more for that than for a year.") && strings.Contains(m.Text, "/panel/domains/"+h.customer+"/"+h.id.String())
	}) {
		t.Errorf("they read %v", mails)
	}
	if r := h.reads(placed.GetToken()).GetRegisters(); !r.GetBack() || r.GetStep() != shopv1.DomainStep_DOMAIN_STEP_LOST {
		t.Errorf("the page of the order has %v", r)
	}
	// Between the price and the order, it can begin to cost more, or somebody else of them can be faster.
	o := h.row(placed.GetToken())
	starts := func(customer uuid.UUID) error {
		return h.st.TxPgx(h.ctx, func(_ pgx.Tx, q *db.Queries) error {
			return h.s.cfg.Domains.Start(h.ctx, q, o.ID, customer, *o.SubscriptionID, false, h.now)
		})
	}
	for _, c := range []struct {
		name     string
		customer uuid.UUID
		change   string
		want     domains.Fault
	}{
		{"it costs more by now", o.CustomerID, `SELECT 1`, domains.TooLate},
		{"somebody else", uuid.New(), `UPDATE domains SET back_early = true`, domains.NotOut},
		{"it is back", o.CustomerID, `UPDATE domains SET state = 'active'`, domains.NotOut},
	} {
		h.exec(c.change)
		var no *domains.OrderError
		if err := starts(c.customer); !errors.As(err, &no) || no.Kind != c.want {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	h.exec(`UPDATE domains SET state = 'out'`)
	h.ok("in time", starts(o.CustomerID))

	h = outOf(t, 30)
	placed = h.orders()
	h.charged(placed.GetInvoiceId())
	h.world.Set(func(w *registrartest.World) { w.Down(true) })
	h.days(15)
	h.world.Set(func(w *registrartest.World) { w.Down(false) })
	h.now = h.now.Add(time.Hour)
	h.goes()
	h.state("out")
	if n := h.count(`SELECT count(*) FROM domains WHERE stuck AND problem LIKE '%costs you more than a year by now%'`); n != 1 {
		t.Error("the staff do not hear that it costs more")
	}
	_, err = h.s.cfg.Domains.GiveUpSoldDomain(h.harness.ctx, &domainv1.GiveUpSoldDomainRequest{Id: h.id.String()})
	h.ok("give it up", err)
	if mails := h.letters(); !slices.ContainsFunc(mails, func(m mailer.Email) bool {
		return m.Subject == "The contract for tulips.com has ended" && strings.Contains(m.Text, "What you paid for it goes back to where it came from.")
	}) {
		t.Errorf("they read %v", mails)
	}
	if r := h.reads(placed.GetToken()).GetRegisters(); r.GetStep() != shopv1.DomainStep_DOMAIN_STEP_LOST {
		t.Errorf("the page of the order has %v", r)
	}
	if n := h.count(`SELECT count(*) FROM withdrawals WHERE how = 'host' AND back = 1690 AND sent = 1690`); n != 1 {
		t.Errorf("%d times the money went back", n)
	}
	h.state("out")
	if _, q, err := h.quote(); err != nil || q.GetGross().GetUnits() != 1690+9900 {
		t.Errorf("then it costs %v, %v", q.GetGross(), err)
	}
}

// TestPaidAndGone: somebody pays to have a domain back, and the registry gives it to nobody any more by
// the time it is asked. All of the money goes back.
func TestPaidAndGone(t *testing.T) {
	h := outOf(t, 45)
	placed := h.orders()
	h.charged(placed.GetInvoiceId())
	h.letters()
	h.world.Set(func(w *registrartest.World) { w.Down(true) })
	h.days(40)
	h.state("out")
	h.world.Set(func(w *registrartest.World) { w.Down(false) })
	h.now = h.now.Add(24 * time.Hour)
	h.goes()
	h.state("ended")
	if n := h.count(`SELECT count(*) FROM withdrawals WHERE how = 'host' AND back = 11590 AND sent = 11590`); n != 1 {
		t.Errorf("%d times the money went back", n)
	}
	if n := h.count(`SELECT count(*) FROM subscriptions WHERE ended_at IS NULL`); n != 0 {
		t.Errorf("%d contracts go on", n)
	}
	if mails := h.letters(); !slices.ContainsFunc(mails, func(m mailer.Email) bool {
		return m.Subject == "tulips.com is gone" && strings.Contains(m.Text, "we could not get tulips.com back") && strings.Contains(m.Text, "What you paid for it goes back")
	}) {
		t.Errorf("they read %v", mails)
	}
	if r := h.reads(placed.GetToken()).GetRegisters(); r.GetStep() != shopv1.DomainStep_DOMAIN_STEP_LOST {
		t.Errorf("the page of the order has %v", r)
	}
	_, _, err := h.quote()
	h.code("order it once more", err, connect.CodeFailedPrecondition, "did not run out")
}
