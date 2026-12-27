// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/registrar/registrartest"
)

// asksFor asks what hosting costs together with a domain, and returns what the page sends for it.
func (h *openShop) asksFor(name, voucher, language string, buyer *salesv1.Buyer) (*shopv1.PlaceOrderRequest, *shopv1.QuoteResponse) {
	h.t.Helper()
	r := &shopv1.QuoteRequest{PriceId: h.small, Voucher: voucher, Language: language, Buyer: buyer, Wish: &shopv1.DomainWish{Name: name}}
	q, err := h.s.Quote(h.stranger(), r)
	h.ok("ask what it costs with a domain", err)
	p := order(r, q)
	p.Begins = shopv1.SiteBegins_SITE_BEGINS_WORD_PRESS
	p.What.Wish.Holder = holder()
	return p, q
}

func (h *openShop) placesAll(p *shopv1.PlaceOrderRequest) string {
	h.t.Helper()
	res, err := h.s.PlaceOrder(h.stranger(), p)
	h.ok("order", err)
	return res.GetToken()
}

// registers has the project made, and then the domain registered.
func (h *openShop) registers() {
	h.t.Helper()
	h.ok("make the site", h.s.MakeSites(h.t.Context()))
	for range 3 { // the registry, what is left of it, and WordPress
		h.ok("register the domain", h.s.cfg.Domains.Tend(h.t.Context()))
		h.now = h.now.Add(time.Second)
	}
}

// TestHostingWithADomain: a stranger finds a name, orders it with their hosting, and pays both at
// once. There is one bill with both, and the domain leads to their new site.
func TestHostingWithADomain(t *testing.T) {
	h := newShop(t)
	made := withHost(h)
	world, host := withDomains(h)
	front, err := h.s.ReadShopfront(h.stranger(), &shopv1.ReadShopfrontRequest{Language: "de"})
	h.ok("read the shop", err)
	if !front.GetDomains() {
		t.Error("the shop does not say that there are domains")
	}
	found, err := h.s.FindNames(h.stranger(), &shopv1.FindNamesRequest{Text: "tulips.de", Language: "de"})
	h.ok("look for a name", err)
	if d := found.GetFound().GetDomains(); len(d) != 3 || d[0].GetName() != "tulips.de" || d[0].GetFree() != shopv1.DomainFree_DOMAIN_FREE_YES || d[0].GetEach().GetUnits() != 890 {
		t.Errorf("a stranger finds %v", d)
	}

	p, q := h.asksFor("tulips.de", "", "de", anna())
	if q.GetGross().GetUnits() != 1550+890 || len(q.GetLines()) != 3 || q.GetDomainProblem() != "" || q.GetDomainName() != "Domain tulips.de" {
		t.Errorf("both cost %v", q)
	}
	facts := q.GetFacts()
	i := slices.Index(facts, "Domain tulips.de")
	if i < 1 || !strings.HasPrefix(facts[0], "Kleines Hosting") || facts[len(facts)-1] != "Jetzt für beides zu bezahlen: 24,40 €." {
		t.Fatalf("the facts are\n%s", strings.Join(facts, "\n"))
	}
	first, second := strings.Join(facts[:i], "\n"), strings.Join(facts[i:], "\n")
	for _, want := range []string{"Preis: 6,50 € im Monat", "Der erste Zeitraum geht vom 4. Januar 2027 bis zum 3. Februar 2027.", "jeden Monat"} {
		if !strings.Contains(first, want) {
			t.Errorf("without %q, the hosting has\n%s", want, first)
		}
	}
	for _, want := range []string{"Preis: 8,90 € im Jahr", "bis zum 3. Januar 2028.", "jedes Jahr", "Registriert wird bei Openprovider", "sobald Ihre Zahlung da ist"} {
		if !strings.Contains(second, want) {
			t.Errorf("without %q, the domain has\n%s", want, second)
		}
	}
	if strings.Contains(first+second, "Jetzt zu bezahlen") || strings.Contains(second, "im Monat.") {
		t.Errorf("the facts are\n%s\n%s", first, second)
	}
	if k := kinds(q); !slices.Contains(k, "DOMAIN") {
		t.Errorf("they tick %v", k)
	}

	token := h.placesAll(p)
	if n := h.count(`SELECT count(*) FROM domains`); n != 0 {
		t.Error("it is registered before it is paid")
	}
	if o := h.reads(token); o.GetProductName() != "Kleines Hosting" || o.GetRegisters().GetName() != "tulips.de" || o.GetRegisters().GetStep() != shopv1.DomainStep_DOMAIN_STEP_UNSPECIFIED {
		t.Errorf("before it is paid, the page has %v", o)
	}
	h.pays(token, goodCard)
	h.finish(token)
	h.state(token, orderAccepted)
	h.ok("nothing is due before the site is there", h.s.cfg.Domains.Tend(t.Context()))
	if _, there := world.Copy("tulips.de"); there {
		t.Error("it is registered before there is a project for its DNS")
	}
	if r := h.reads(token).GetRegisters(); r.GetStep() != shopv1.DomainStep_DOMAIN_STEP_DNS || r.GetLate() {
		t.Errorf("before the site is there, the page has %v", r)
	}
	h.registers()
	if d, there := world.Copy("tulips.de"); !there || d.Holder.LastName != "Müller" {
		t.Errorf("the registry has %+v", d)
	}
	if !slices.Equal(host.sites, []string{"tulips.de"}) || len(made.made) != 1 || made.made[0].Title != "tulips.de" || made.made[0].Domain != "" {
		t.Errorf("the sites have %v, and there was made %+v", host.sites, made.made)
	}
	if !slices.Equal(host.moved, []string{"tulips.de"}) {
		t.Errorf("WordPress moved to %v", host.moved)
	}
	o := h.row(token)
	for what, sql := range map[string]string{
		"contracts":                    `SELECT count(*) - 1 FROM subscriptions WHERE customer_id = $1 AND ended_at IS NULL`,
		"domains at the site":          `SELECT count(*) FROM domains d JOIN sites s ON s.id = d.site_id AND s.account_id = d.project_id WHERE d.customer_id = $1 AND d.state = 'active'`,
		"bills":                        `SELECT count(*) FROM invoices WHERE customer_id = $1 AND gross = 2440`,
		"lines for the domain":         `SELECT count(*) FROM invoice_lines l JOIN invoices i ON i.id = l.invoice_id WHERE i.customer_id = $1 AND l.description = 'Domain tulips.de'`,
		"orders with it in the log":    `SELECT count(*) FROM audit_events WHERE action = 'shop.order_accepted' AND details->>'domain' = 'tulips.de' AND $1::uuid IS NOT NULL`,
		"payments for all of the bill": `SELECT count(*) FROM payment_attempts WHERE customer_id = $1 AND state = 'paid' AND amount = 2440`,
	} {
		if n := h.count(sql, o.CustomerID); n != 1 {
			t.Errorf("there are %d %s", n, what)
		}
	}
	if h.owed(token) != 0 {
		t.Errorf("%d are owed", h.owed(token))
	}
	if l := h.listed(token); l.GetRegisters() != "tulips.de" {
		t.Errorf("the staff see %v", l)
	}
	mails := h.letters()
	i = slices.IndexFunc(mails, func(m mailer.Email) bool { return strings.HasPrefix(m.Subject, "Ihre Bestellung ") })
	if i < 0 || !strings.Contains(mails[i].Text, "Ihre Website wird jetzt eingerichtet.") || !strings.Contains(mails[i].Text, "Die Domain wird jetzt registriert.") || !strings.Contains(mails[i].Text, "- Jetzt für beides zu bezahlen: 24,40 €.") {
		t.Errorf("the confirmation is %v", mails)
	}
	if !slices.ContainsFunc(mails, func(m mailer.Email) bool { return m.Subject == "tulips.de gehört Ihnen" }) {
		t.Errorf("nobody tells them that it is there: %v", mails)
	}
}

// TestDomainGoneMeanwhile: somebody elsewhere was faster. The money for the domain goes back to the
// card, and the hosting goes on.
func TestDomainGoneMeanwhile(t *testing.T) {
	h := newShop(t)
	withHost(h)
	world, host := withDomains(h)
	p, _ := h.asksFor("tulips.de", "", "en", anna())
	token := h.placesAll(p)
	h.pays(token, goodCard)
	h.finish(token)
	world.Set(func(w *registrartest.World) { w.Put("tulips.de", registrartest.Elsewhere{}) })
	h.registers()
	if r := h.reads(token).GetRegisters(); r.GetStep() != shopv1.DomainStep_DOMAIN_STEP_LOST {
		t.Errorf("the page has %v", r)
	}
	if n := h.count(`SELECT count(*) FROM withdrawals WHERE how = 'host' AND back = 890 AND sent = 890`); n != 1 || len(host.sites) != 0 {
		t.Errorf("%d times the money went back, and the sites have %v", n, host.sites)
	}
	if n := h.count(`SELECT coalesce(sum(amount), 0)::bigint FROM ledger_entries WHERE account IN ('receivable', 'credit')`); n != 0 {
		t.Errorf("%d are owed or left", n)
	}
	if !h.lives(token) {
		t.Error("the hosting is over, too")
	}
}

// TestSameNameTwice: two strangers pay for the same name. The second one gets their money back, and
// their hosting all the same.
func TestSameNameTwice(t *testing.T) {
	h := newShop(t)
	withHost(h)
	world, _ := withDomains(h)
	bert := anna()
	bert.Name, bert.Email = "Bert", "bert@example.com"
	one, _ := h.asksFor("tulips.de", "", "en", anna())
	two, _ := h.asksFor("tulips.de", "", "en", bert)
	a, b := h.placesAll(one), h.placesAll(two)
	for _, token := range []string{b, a} {
		h.pays(token, goodCard)
		h.finish(token)
		h.state(token, orderAccepted)
	}
	h.registers()
	h.now = h.now.Add(2 * time.Minute)
	h.ok("give the money back", h.s.cfg.Domains.Tend(t.Context()))
	if d := h.reads(b).GetRegisters(); d.GetStep() != shopv1.DomainStep_DOMAIN_STEP_READY {
		t.Errorf("whoever paid first has %v", d)
	}
	if d := h.reads(a).GetRegisters(); d.GetStep() != shopv1.DomainStep_DOMAIN_STEP_LOST || !h.lives(a) {
		t.Errorf("the other one has %v", d)
	}
	if n := h.count(`SELECT count(*) FROM withdrawals WHERE how = 'host' AND back = 890 AND sent = 890 AND customer_id = $1`, h.row(a).CustomerID); n != 1 {
		t.Errorf("%d times the money went back", n)
	}
	if world.Calls("Register") > 1 {
		t.Errorf("it was registered %d times", world.Calls("Register"))
	}
	if mails := h.letters(); !slices.ContainsFunc(mails, func(m mailer.Email) bool {
		return m.Subject == "tulips.de could not be registered" && strings.Contains(m.Text, "Somebody else was faster.")
	}) {
		t.Errorf("they read %v", mails)
	}
}

// TestDomainByTransfer: nothing is registered before the money is here. If none comes, both are over.
func TestDomainByTransfer(t *testing.T) {
	h := newShop(t)
	withHost(h)
	world, _ := withDomains(h)
	transfer := func(name string, buyer *salesv1.Buyer) string {
		p, _ := h.asksFor(name, "", "en", buyer)
		p.Transfer, p.KeepText = true, ""
		return h.placesAll(p)
	}
	token := transfer("tulips.de", anna())
	h.state(token, orderWaiting)
	mails := h.letters()
	if len(mails) == 0 || !strings.Contains(mails[0].Text, "The domain is registered as soon as your money is here.") || strings.Contains(mails[0].Text, "is being registered now") {
		t.Errorf("the confirmation is %v", mails)
	}
	// Whoever comes later cannot order the name.
	p, q := h.asksFor("tulips.de", "", "en", func() *salesv1.Buyer { b := anna(); b.Email = "dora@example.com"; return b }())
	p.Transfer, p.KeepText = true, ""
	if _, err := h.s.PlaceOrder(h.stranger(), p); q.GetDomainProblem() == "" || err == nil {
		t.Errorf("a second one can order it: %q, %v", q.GetDomainProblem(), err)
	}
	h.now = h.now.AddDate(0, 0, 3)
	h.registers()
	if _, there := world.Copy("tulips.de"); there {
		t.Fatal("it is registered without the money")
	}
	if _, err := h.s.Quote(h.stranger(), &shopv1.QuoteRequest{PriceId: h.small, Language: "en", Wish: &shopv1.DomainWish{Name: "tulips.de"}}); err != nil {
		t.Fatal(err)
	}
	o := h.row(token)
	_, err := h.billing.RecordPayment(h.ctx, &billingv1.RecordPaymentRequest{Key: uuid.NewString(), CustomerId: o.CustomerID.String(), InvoiceId: o.InvoiceID.String(), Method: billingv1.PaymentMethod_PAYMENT_METHOD_TRANSFER, Amount: euros(2440)})
	h.ok("book the transfer", err)
	h.ok("look after the orders", h.s.Tend(t.Context()))
	h.state(token, orderAccepted)
	h.registers()
	if r := h.reads(token).GetRegisters(); r.GetStep() != shopv1.DomainStep_DOMAIN_STEP_READY {
		t.Errorf("once the money is here, the page has %v", r)
	}

	// Nobody pays the next one.
	bert := anna()
	bert.Name, bert.Email = "Bert", "bert@example.com"
	late := transfer("roses.de", bert)
	h.now = h.now.AddDate(0, 0, 15)
	h.ok("look after the orders", h.s.Tend(t.Context()))
	h.state(late, orderLapsed)
	h.registers()
	if n := h.count(`SELECT count(*) FROM subscriptions WHERE customer_id = $1 AND ended_at IS NULL`, h.row(late).CustomerID); n != 0 || h.owed(late) != 0 {
		t.Errorf("%d contracts go on, and %d are owed", n, h.owed(late))
	}
	if n := h.count(`SELECT count(*) FROM domains WHERE name = 'roses.de' AND state = 'lost' AND next_at IS NULL`); n != 1 {
		t.Error("the domain still waits")
	}
	// Somebody else can have the name.
	if _, q := h.asksFor("roses.de", "", "en", anna()); q.GetDomainProblem() != "" {
		t.Errorf("the name is kept: %s", q.GetDomainProblem())
	}

	// And one who withdraws before they paid.
	carl := anna()
	carl.Name, carl.Email = "Carl", "carl@example.com"
	leaves := transfer("lilies.de", carl)
	r := h.rights(leaves).GetRights()
	if len(r) != 1 {
		t.Fatalf("they can withdraw from %v", r)
	}
	_, err = h.billing.WithdrawFrom(h.ctx, &billingv1.WithdrawFromRequest{CustomerId: h.row(leaves).CustomerID.String(), SubscriptionId: r[0].GetSubscriptionId()})
	h.ok("withdraw", err)
	h.state(leaves, orderLapsed)
	if n := h.count(`SELECT count(*) FROM subscriptions WHERE customer_id = $1 AND ended_at IS NULL`, h.row(leaves).CustomerID); n != 0 || h.owed(leaves) != 0 {
		t.Errorf("after they withdrew, %d contracts go on, and %d are owed", n, h.owed(leaves))
	}
	if n := h.count(`SELECT count(*) FROM domains WHERE name = 'lilies.de' AND state = 'lost'`); n != 1 {
		t.Error("the domain still waits")
	}
}

// TestNoDomainWithIt: what is wrong with a wish for a domain is said beside it, with the price for
// the rest. The order is refused for the same.
func TestNoDomainWithIt(t *testing.T) {
	h := newShop(t)
	withHost(h)
	world, _ := withDomains(h)
	world.Set(func(w *registrartest.World) { w.Put("roses.de", registrartest.Elsewhere{}) })
	p, q := h.asksFor("roses.de", "", "de", anna())
	if !strings.Contains(q.GetDomainProblem(), "roses.de hat schon jemand") || q.GetGross().GetUnits() != 1550 || slices.Contains(kinds(q), "DOMAIN") || q.GetDomainName() != "" {
		t.Errorf("a name that is taken: %v", q)
	}
	_, err := h.s.PlaceOrder(h.stranger(), p)
	h.code("order it all the same", err, connect.CodeFailedPrecondition, "roses.de hat schon jemand")
	if _, q := h.asksFor("tulips.xyz", "", "en", anna()); !strings.Contains(q.GetDomainProblem(), "not on sale here") {
		t.Errorf("another ending: %v", q)
	}
	p, _ = h.asksFor("tulips.de", "", "de", anna())
	p.What.Wish.Holder.Phone = ""
	_, err = h.s.PlaceOrder(h.stranger(), p)
	h.code("without a telephone number", err, connect.CodeInvalidArgument, "Telefonnummer")
	// What the page showed was without it.
	plain := order(h.ask(h.small, "", "de", anna()))
	plain.What.Wish = &shopv1.DomainWish{Name: "tulips.de", Holder: holder()}
	_, err = h.s.PlaceOrder(h.stranger(), plain)
	h.code("with a domain that the page did not show", err, connect.CodeAborted, "etwas geändert")

	// Without a site, there is nothing to which it could lead.
	h.exec(`INSERT INTO plan_limits (plan_id, kind, most) SELECT id, 'sites', 0 FROM plans`)
	if _, q := h.asksFor("tulips.de", "", "en", anna()); !strings.Contains(q.GetDomainProblem(), "no domain can be ordered with this") {
		t.Errorf("without a site: %v", q)
	}
	h.exec(`DELETE FROM plan_limits WHERE kind = 'sites'`)
}

// TestVoucherForTheDomain: a voucher makes the first year of a domain cheaper, and not the hosting.
func TestVoucherForTheDomain(t *testing.T) {
	h := newShop(t)
	withHost(h)
	withDomains(h)
	product := h.one(`SELECT product_id FROM domain_endings WHERE name = 'de'`)
	_, err := h.sales.CreateVoucher(h.ctx, &salesv1.CreateVoucherRequest{Voucher: &salesv1.Voucher{Code: "FREENAME", Kind: salesv1.VoucherKind_VOUCHER_KIND_PERCENT, Percent: 10000, Periods: 1, ProductIds: []string{product.String()}}})
	h.ok("make a voucher", err)
	if _, q := h.ask(h.small, "FREENAME", "en", anna()); q.GetVoucherProblem() == "" {
		t.Error("it holds for the hosting alone")
	}
	p, q := h.asksFor("tulips.de", "FREENAME", "en", anna())
	if q.GetVoucherProblem() != "" || q.GetVoucher() != "FREENAME" || q.GetGross().GetUnits() != 1550 {
		t.Fatalf("with a free first year: %v", q)
	}
	facts := strings.Join(q.GetFacts(), "\n")
	if !strings.Contains(facts, "€8.90 a year") || !strings.Contains(facts, "FREENAME") {
		t.Errorf("the later price is not among\n%s", facts)
	}
	token := h.placesAll(p)
	h.pays(token, goodCard)
	h.finish(token)
	h.state(token, orderAccepted)
	if n := h.count(`SELECT count(*) FROM subscriptions s JOIN products p ON p.id = s.product_id WHERE p.kind = 'domain' AND s.voucher_id IS NOT NULL`); n != 1 {
		t.Error("the domain has no voucher")
	}
	if n := h.count(`SELECT count(*) FROM subscriptions s JOIN products p ON p.id = s.product_id WHERE p.kind = 'hosting' AND s.voucher_id IS NOT NULL`); n != 0 {
		t.Error("the hosting has the voucher, too")
	}
	h.registers()
	if r := h.reads(token).GetRegisters(); r.GetStep() != shopv1.DomainStep_DOMAIN_STEP_READY {
		t.Errorf("the page has %v", r)
	}

	// One for all that is sold is for the hosting, and once.
	_, err = h.sales.CreateVoucher(h.ctx, &salesv1.CreateVoucherRequest{Voucher: &salesv1.Voucher{Code: "HALF", Kind: salesv1.VoucherKind_VOUCHER_KIND_PERCENT, Percent: 5000, Periods: 1}})
	h.ok("make another voucher", err)
	bert := anna()
	bert.Name, bert.Email = "Bert", "bert@example.com"
	p, q = h.asksFor("roses.de", "HALF", "en", bert)
	if q.GetGross().GetUnits() >= 1550+890 || !strings.Contains(strings.Join(q.GetFacts(), "\n"), "Price: €8.90 a year") {
		t.Errorf("with half of the hosting: %v", q)
	}
	token = h.placesAll(p)
	h.pays(token, goodCard)
	h.finish(token)
	h.state(token, orderAccepted)
	if n := h.count(`SELECT count(*) FROM subscriptions s JOIN products p ON p.id = s.product_id WHERE s.customer_id = $1 AND (p.kind = 'hosting') = (s.voucher_id IS NOT NULL)`, h.row(token).CustomerID); n != 2 {
		t.Error("the voucher is not with the hosting alone")
	}
}

// TestEmptySiteStays: there is no WordPress that could move. A question of the ending is on the page.
func TestEmptySiteStays(t *testing.T) {
	h := newShop(t)
	withHost(h)
	_, host := withDomains(h)
	_, q := h.asksFor("tulips.eu", "", "en", anna())
	if len(q.GetDomainAsks()) == 0 {
		t.Error("nobody asks what .eu wants to know")
	}
	p, _ := h.asksFor("tulips.de", "", "en", anna())
	p.Begins = shopv1.SiteBegins_SITE_BEGINS_EMPTY
	token := h.placesAll(p)
	h.pays(token, goodCard)
	h.finish(token)
	h.registers()
	if r := h.reads(token).GetRegisters(); r.GetStep() != shopv1.DomainStep_DOMAIN_STEP_READY || len(host.moved) != 0 || len(host.sites) != 1 {
		t.Errorf("the page has %v, and something moved to %v", r, host.moved)
	}
}

// TestDomainWithoutHosting: the project was not made, so there is nothing to which the domain could
// lead. Its money goes back. If the staff made one by hand, the domain goes there.
func TestDomainWithoutHosting(t *testing.T) {
	h := newShop(t)
	made := withHost(h)
	world, _ := withDomains(h)
	p, _ := h.asksFor("tulips.de", "", "en", anna())
	token := h.placesAll(p)
	h.pays(token, goodCard)
	h.finish(token)
	made.fails = hosting.ErrNoPlace
	h.registers()
	if r := h.reads(token).GetRegisters(); r.GetStep() != shopv1.DomainStep_DOMAIN_STEP_LOST {
		t.Errorf("the page has %v", r)
	}
	if _, there := world.Copy("tulips.de"); there {
		t.Error("it is registered without a place")
	}
	if mails := h.letters(); !slices.ContainsFunc(mails, func(m mailer.Email) bool {
		return strings.Contains(m.Text, "The hosting to which it was to lead is not there.")
	}) {
		t.Errorf("they read %v", mails)
	}
	bert := anna()
	bert.Name, bert.Email = "Bert", "bert@example.com"
	p, _ = h.asksFor("roses.de", "", "en", bert)
	token = h.placesAll(p)
	h.pays(token, goodCard)
	h.finish(token)
	o := h.row(token)
	made.project = h.one(`INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at, customer_id, subscription_id) SELECT 'byhand', id, 1, 1, 1, now(), now(), $1, $2 FROM nodes LIMIT 1 RETURNING id`, o.CustomerID, o.SubscriptionID)
	h.registers()
	if n := h.count(`SELECT count(*) FROM domains WHERE name = 'roses.de' AND state = 'active' AND project_id = $1 AND site_id IS NULL AND move_at IS NULL`, made.project); n != 1 {
		t.Error("the domain is not in the project that the staff made")
	}
}

// TestHolderIsForgotten: of whoever did not become a customer, nothing is kept.
func TestHolderIsForgotten(t *testing.T) {
	h := newShop(t)
	withHost(h)
	withDomains(h)
	p, _ := h.asksFor("tulips.de", "", "en", anna())
	token := h.placesAll(p)
	if n := h.count(`SELECT count(*) FROM order_domains WHERE holder->>'phone' <> ''`); n != 1 {
		t.Fatal("there is no holder")
	}
	// The same page, with another holder.
	p.Token = token
	p.What.Wish.Holder.FirstName = "Berta"
	if again := h.placesAll(p); again != token {
		t.Errorf("it is another order")
	}
	if n := h.count(`SELECT count(*) FROM order_domains WHERE holder->>'firstName' = 'Berta'`); n != 1 {
		t.Error("the holder is still the first one")
	}
	h.now = h.now.Add(25 * time.Hour)
	h.ok("look after the orders", h.s.Tend(t.Context()))
	h.state(token, orderDropped)
	if n := h.count(`SELECT count(*) FROM order_domains`); n != 0 {
		t.Error("the holder of an order that nobody paid is still there")
	}
}

// TestStrangeName: a name that false pages like to use has the staff look first.
func TestStrangeName(t *testing.T) {
	h := newShop(t)
	withHost(h)
	withDomains(h)
	p, _ := h.asksFor("paypal-login.de", "", "en", anna())
	token := h.placesAll(p)
	h.pays(token, goodCard)
	h.finish(token)
	h.state(token, orderReview)
	if l := h.listed(token); len(l.GetSigns()) == 0 || !strings.Contains(l.GetSigns()[0], "paypal-login.de") || l.GetRegisters() != "paypal-login.de" {
		t.Errorf("the staff see %v", l)
	}
	if n := h.count(`SELECT count(*) FROM domains`); n != 0 {
		t.Error("it is on its way")
	}
}

// TestDomainPrices: all prices stand on a page, with who registers.
func TestDomainPrices(t *testing.T) {
	h := newShop(t)
	withHost(h)
	if r, err := h.s.ListDomainPrices(h.stranger(), &shopv1.ListDomainPricesRequest{}); err != nil || len(r.GetPrices()) != 0 {
		t.Errorf("without domains: %v, %v", r, err)
	}
	_, err := h.s.FindNames(h.stranger(), &shopv1.FindNamesRequest{Text: "tulips"})
	h.code("without domains", err, connect.CodeFailedPrecondition, "")
	_, host := withDomains(h)
	r, err := h.s.ListDomainPrices(h.stranger(), &shopv1.ListDomainPricesRequest{Language: "en"})
	h.ok("list the prices", err)
	if p := r.GetPrices(); len(p) != 3 || p[0].GetEnding() != "de" || p[0].GetEach().GetUnits() != 890 || p[0].GetBack().GetUnits() != 9900 || !strings.HasPrefix(p[0].GetRegistrar(), "Openprovider") || p[0].GetAgreementUrl() == "" || !strings.HasPrefix(r.GetRightsUrl(), "https://www.icann.org/") {
		t.Errorf("the prices are %v", r)
	}
	shop, err := h.s.ReadShop(h.ctx, &shopv1.ReadShopRequest{})
	h.ok("read what the shop needs", err)
	for _, n := range shop.GetNeeds() {
		if strings.Contains(n.GetMissing(), ".de") {
			t.Errorf("an ending is to be translated: %s", n.GetMissing())
		}
	}
	// Without name servers, a domain cannot lead to a site here.
	host.nameless = true
	if f, err := h.s.ReadShopfront(h.stranger(), &shopv1.ReadShopfrontRequest{}); err != nil || f.GetDomains() {
		t.Errorf("without name servers: %v, %v", f.GetDomains(), err)
	}
}

// TestManyPricesWithNames: asking for prices is no way round the limit for names.
func TestManyPricesWithNames(t *testing.T) {
	h := newShop(t)
	withHost(h)
	withDomains(h)
	h.s.finds = auth.NewLimiter(2, 5*time.Second, func() time.Time { return h.now })
	for _, name := range []string{"tulips.de", "tulips.de", "tulips.de", "roses.de"} {
		if _, q := h.asksFor(name, "", "en", anna()); q.GetDomainProblem() != "" {
			t.Errorf("%s: %s", name, q.GetDomainProblem())
		}
	}
	if _, q := h.asksFor("lilies.de", "", "en", anna()); !strings.Contains(q.GetDomainProblem(), "many names") {
		t.Errorf("a third name: %v", q.GetDomainProblem())
	}
}

// TestRenewsInTheUSA: there, people agree to what renews by itself, with the price of each.
func TestRenewsInTheUSA(t *testing.T) {
	h := newShop(t)
	withHost(h)
	withDomains(h)
	buyer := anna()
	buyer.Address = &salesv1.PostalAddress{Lines: []string{"1 Bread Street"}, Postcode: "10001", City: "New York", Region: "NY", Country: "US"}
	_, q := h.asksFor("tulips.de", "", "en", buyer)
	i := slices.IndexFunc(q.GetConsents(), func(c *shopv1.Consent) bool { return c.GetKind() == shopv1.ConsentKind_CONSENT_KIND_RENEWAL })
	if i < 0 {
		t.Fatalf("they agree to %v", q.GetConsents())
	}
	if text := q.GetConsents()[i].GetText(); !strings.Contains(text, " a month") || !strings.Contains(text, "tulips.de") || !strings.Contains(text, " a year") {
		t.Errorf("they agree to %q", text)
	}
}
