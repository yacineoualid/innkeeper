// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// madeUpHost makes projects and sites that are in the database only.
type madeUpHost struct {
	h *openShop

	mu sync.Mutex
	// here are the domains that lead to it.
	here map[string]bool
	made []hosting.Ordered
	// fails is what making a site answers, and state how one is.
	fails error
	state hosting.OrderedState
	// answers are what a visitor finds, one after the other; nothing at the end.
	answers []string
	visited []string
	retried int
	added   []string
	leftOut string
	// shows are the domains that somebody has to show to be theirs, with the word for each.
	shows map[string]string
	asked int
	waits string
	// project is one that the staff made by hand.
	project uuid.UUID
}

func (m *madeUpHost) CheckDomain(_ context.Context, _ *db.Queries, name string) (string, error) {
	if !strings.Contains(name, ".") {
		return "", errors.New("no domain")
	}
	return strings.ToLower(name), nil
}

func (m *madeUpHost) LeadsHere(_ context.Context, _ uuid.UUID, domain string) (bool, error) {
	return m.here[domain], nil
}

func (m *madeUpHost) DomainProof(_ context.Context, _ *db.Queries, _ uuid.UUID, domain string) (*hostingv1.DomainProof, error) {
	if m.shows[domain] == "" {
		return nil, nil //nolint:nilnil // nothing to show
	}
	return &hostingv1.DomainProof{Domain: domain, RecordName: "_innkeeper." + domain, RecordValue: m.shows[domain]}, nil
}

func (m *madeUpHost) MakeOrdered(ctx context.Context, tx pgx.Tx, _ *db.Queries, o hosting.Ordered, now time.Time) (out hosting.MadeSite, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fails != nil {
		out.Project = m.project
		return out, m.fails
	}
	m.made = append(m.made, o)
	name := fmt.Sprintf("project%d", len(m.made))
	if err := tx.QueryRow(ctx, `INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, disk_bytes, customer_id, subscription_id, plan_id, created_at, updated_at)
		SELECT $1, id, 100, 1073741824, 100, 1073741824, $2, $3, (SELECT p.plan_id FROM subscriptions s JOIN products p ON p.id = s.product_id WHERE s.id = $3), $4, $4 FROM nodes LIMIT 1 RETURNING id`, name, o.Customer, o.Subscription, now).Scan(&out.Project); err != nil {
		return out, err
	}
	if m.leftOut != "" && o.Domain != "" {
		out.LeftOut = m.leftOut
	}
	return out, tx.QueryRow(ctx, `INSERT INTO sites (account_id, name, kind, created_at, updated_at) VALUES ($1, 'website', 'static', $2, $2) RETURNING id`, out.Project, now).Scan(&out.Site)
}

func (m *madeUpHost) OrderedState(context.Context, *db.Queries, uuid.UUID) (hosting.OrderedState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state, nil
}

func (m *madeUpHost) RetryOrdered(context.Context, hosting.OrderedState, time.Time) error {
	m.retried++
	return nil
}

func (m *madeUpHost) SiteAnswers(_ context.Context, _ hosting.OrderedState, address string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.visited = append(m.visited, address)
	if len(m.answers) == 0 {
		return "", nil
	}
	out := m.answers[0]
	m.answers = m.answers[1:]
	return out, nil
}

func (m *madeUpHost) AddOrderedDomain(_ context.Context, _ pgx.Tx, _ *db.Queries, _ uuid.UUID, domain string, _ time.Time) (string, error) {
	m.added = append(m.added, domain)
	return m.leftOut, nil
}

func (m *madeUpHost) PrepareForSites(context.Context) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.asked++
	return m.waits, nil
}

// withHost has the shop make sites.
func withHost(h *openShop) *madeUpHost {
	h.exec(`UPDATE installation SET answers = '{"identity": {"publicIpv4": "192.0.2.10"}}'`)
	m := &madeUpHost{h: h, here: map[string]bool{}, state: hosting.OrderedState{Address: "https://calm-otter.sites.example.com", Project: "project1"}}
	h.s.cfg.Hosting = m
	return m
}

// begins orders with a wish for the site.
func (h *openShop) begins(language string, how shopv1.SiteBegins, domain string, change func(*shopv1.PlaceOrderRequest)) *shopv1.PlaceOrderResponse {
	h.t.Helper()
	p := order(h.ask(h.small, "", language, anna()))
	p.Begins, p.Domain = how, domain
	if change != nil {
		change(p)
	}
	res, err := h.s.PlaceOrder(h.stranger(), p)
	h.ok("order", err)
	return res
}

func (h *openShop) step() {
	h.t.Helper()
	h.now = h.now.Add(siteLater)
	h.ok("make the sites", h.s.MakeSites(h.t.Context()))
}

const withWordPress, empty = shopv1.SiteBegins_SITE_BEGINS_WORD_PRESS, shopv1.SiteBegins_SITE_BEGINS_EMPTY

// TestSiteOfAnOrder: once somebody has paid, their site is made step by step, and they see how
// far it is, and hear when it is there.
func TestSiteOfAnOrder(t *testing.T) {
	h := newShop(t)
	host := withHost(h)
	placed := h.begins("de", withWordPress, "Annas-Bakery.de", nil)
	if site := h.finish(placed.GetToken()).GetSite(); site != nil {
		t.Errorf("before the payment, there is %v", site)
	}
	h.step()
	if len(host.made) > 0 {
		t.Fatal("a site was made that nobody has paid")
	}
	h.pays(placed.GetToken(), goodCard)
	sees := func(step shopv1.SiteStep) *shopv1.OrderedSite {
		t.Helper()
		site := h.finish(placed.GetToken()).GetSite()
		if site.GetStep() != step || site.GetBegins() != withWordPress || site.GetDomain() != "annas-bakery.de" || site.GetLate() || (site.GetAddress() != "") != (step == shopv1.SiteStep_SITE_STEP_READY) {
			t.Errorf("they see %v, want %v", site, step)
		}
		return site
	}
	sees(shopv1.SiteStep_SITE_STEP_PROJECT)
	h.post()
	h.step()
	o := h.row(placed.GetToken())
	if len(host.made) != 1 || host.made[0] != (hosting.Ordered{Customer: o.CustomerID, Subscription: *o.SubscriptionID, WordPress: true, Title: "annas-bakery.de", Email: "anna@example.com", Language: "de", Country: "DE"}) {
		t.Errorf("made %+v", host.made)
	}
	for _, s := range []struct {
		is   hosting.OrderedStep
		sees shopv1.SiteStep
	}{{hosting.StepProject, shopv1.SiteStep_SITE_STEP_PROJECT}, {hosting.StepSite, shopv1.SiteStep_SITE_STEP_SITE}, {hosting.StepApp, shopv1.SiteStep_SITE_STEP_APP}} {
		host.state.Step = s.is
		h.step()
		sees(s.sees)
	}
	if len(host.visited) > 0 {
		t.Errorf("visited %v before it was there", host.visited)
	}
	host.state.Step, host.answers = hosting.StepAnswer, []string{"it has no certificate"}
	h.step()
	sees(shopv1.SiteStep_SITE_STEP_ANSWER)
	if list := h.orders(); !list[0].GetSiteWaits() || list[0].GetSiteProblem() != "it has no certificate" {
		t.Errorf("the staff see %v", list[0])
	}
	h.step()
	site := sees(shopv1.SiteStep_SITE_STEP_READY)
	if site.GetAddress() != "https://calm-otter.sites.example.com" || site.GetDomainLeftOut() || len(site.GetRecords()) != 2 || site.GetRecords()[0].GetName() != "annas-bakery.de" ||
		site.GetRecords()[1].GetName() != "www.annas-bakery.de" || site.GetRecords()[1].GetType() != "A" || site.GetRecords()[1].GetValue() != "192.0.2.10" {
		t.Errorf("at the end, they see %v", site)
	}
	if !slices.Equal(host.visited, []string{"https://calm-otter.sites.example.com", "https://calm-otter.sites.example.com"}) || !slices.Equal(host.added, []string{"annas-bakery.de"}) || len(host.made) != 1 {
		t.Errorf("visited %v, added %v, made %d", host.visited, host.added, len(host.made))
	}
	if list := h.orders(); list[0].GetSiteWaits() || list[0].GetSiteProblem() != "" {
		t.Errorf("the staff see %v", list[0])
	}
	sent := h.post()
	if len(sent) != 1 || sent[0].Subject != "Ihre Website ist da" || sent[0].To != "anna@example.com" {
		t.Fatalf("sent %v", sent)
	}
	for _, want := range []string{"online:\nhttps://calm-otter.sites.example.com", "WordPress ist schon darin", "unter annas-bakery.de", "www.annas-bakery.de  A  192.0.2.10", "ziehen Sie WordPress auf die Domain um", "https://panel.example.com/panel"} {
		if !strings.Contains(sent[0].Text, want) {
			t.Errorf("the email lacks %q:\n%s", want, sent[0].Text)
		}
	}
	h.step()
	if len(host.visited) != 2 || len(h.post()) != 0 || len(h.told) != 0 {
		t.Errorf("it goes on: visited %v, told %v", host.visited, h.told)
	}
	// Two that look at the same time make one.
	o.SiteID, o.SiteReadyAt = nil, nil
	h.ok("make it a second time", h.s.makeSite(t.Context(), o))
	if now := h.row(placed.GetToken()); len(host.made) != 1 || now.SiteID == nil {
		t.Errorf("made %d, and the order has the site %v", len(host.made), now.SiteID)
	}
	// Once it is gone, nobody sees it any more.
	host.state.Gone = true
	if site := h.finish(placed.GetToken()).GetSite(); site != nil {
		t.Errorf("after its end, they see %v", site)
	}
}

func (h *openShop) orders() []*shopv1.Order {
	h.t.Helper()
	res, err := h.s.ListOrders(h.ctx, &shopv1.ListOrdersRequest{})
	h.ok("list the orders", err)
	return res.GetOrders()
}

// TestOrderThatBrings: whoever has a website gets an empty project for it, and the way to bring it
// there. Nobody tells them to change their domain before that.
func TestOrderThatBrings(t *testing.T) {
	h := newShop(t)
	host := withHost(h)
	project := uuid.New()
	host.state.Step, host.state.ProjectID = hosting.StepAnswer, project
	placed := h.begins("en", shopv1.SiteBegins_SITE_BEGINS_BRING, "annas-bakery.de", nil)
	h.pays(placed.GetToken(), goodCard)
	h.finish(placed.GetToken())
	h.post()
	h.step()
	h.step()
	if len(host.made) != 1 || host.made[0].WordPress {
		t.Errorf("made %+v", host.made)
	}
	site := h.finish(placed.GetToken()).GetSite()
	if site.GetBegins() != shopv1.SiteBegins_SITE_BEGINS_BRING || site.GetStep() != shopv1.SiteStep_SITE_STEP_READY || site.GetProjectId() != project.String() || len(site.GetRecords()) != 0 {
		t.Errorf("they see %v", site)
	}
	sent := h.post()
	if len(sent) != 1 || sent[0].Subject != "Now bring your site here" || !strings.Contains(sent[0].Text, "https://panel.example.com/panel/projects/"+project.String()+"/bring") ||
		!strings.Contains(sent[0].Text, "Leave your domain as it is for now") || strings.Contains(sent[0].Text, "192.0.2.10") {
		t.Errorf("sent %v", sent)
	}
	// The shop offers it as long as the host lets customers do it.
	offers := func() bool {
		t.Helper()
		front, err := h.s.ReadShopfront(h.stranger(), &shopv1.ReadShopfrontRequest{Language: "en"})
		h.ok("read the shop", err)
		return slices.ContainsFunc(front.GetGoods(), func(g *shopv1.Goods) bool { return g.GetBring() })
	}
	if !offers() {
		t.Error("the shop does not offer it")
	}
	h.ok("turn it off", h.st.Queries().SaveBringSettings(h.ctx, db.SaveBringSettingsParams{Now: h.now}))
	if offers() {
		t.Error("the shop offers it although the host does not want that")
	}
}

// TestSiteAtItsDomain: a domain that leads here is the site's from the start.
func TestSiteAtItsDomain(t *testing.T) {
	h := newShop(t)
	host := withHost(h)
	host.here["annas.example"], host.state.Step = true, hosting.StepAnswer
	placed := h.begins("en", empty, "annas.example", nil)
	h.pays(placed.GetToken(), goodCard)
	h.finish(placed.GetToken())
	h.post()
	h.step()
	h.step()
	if host.made[0].Domain != "annas.example" || host.made[0].WordPress || !slices.Equal(host.visited, []string{"https://annas.example"}) {
		t.Errorf("made %+v, visited %v", host.made, host.visited)
	}
	if site := h.finish(placed.GetToken()).GetSite(); site.GetAddress() != "https://annas.example" || len(site.GetRecords()) != 0 || site.GetBegins() != empty {
		t.Errorf("they see %v", site)
	}
	if sent := h.post(); len(sent) != 1 || strings.Contains(sent[0].Text, "WordPress") || strings.Contains(sent[0].Text, "DNS") {
		t.Errorf("sent %v", sent)
	}

	// An empty site is at its domain as soon as that leads here: there is nothing to move.
	placed = h.begins("en", empty, "bert.example", func(p *shopv1.PlaceOrderRequest) { p.What.Buyer.Email = "bert@example.com" })
	h.pays(placed.GetToken(), goodCard)
	h.finish(placed.GetToken())
	h.post()
	h.step()
	h.step()
	if sent := h.post(); len(sent) != 1 || !strings.Contains(sent[0].Text, "bert.example  A  192.0.2.10\nwww.bert.example  A  192.0.2.10\n\nThat takes up to some hours. Then it answers there, too.") || strings.Contains(sent[0].Text, "WordPress") {
		t.Errorf("sent %v", sent)
	}
}

// TestSiteWhoseDomainWasHere: whoever orders for a domain that led here before reads what shows
// that it is theirs (ADR-0052, decision 17).
func TestSiteWhoseDomainWasHere(t *testing.T) {
	h := newShop(t)
	host := withHost(h)
	host.state.Step, host.shows = hosting.StepAnswer, map[string]string{"annas.example": "aword"}
	placed := h.begins("de", empty, "annas.example", nil)
	h.pays(placed.GetToken(), goodCard)
	h.finish(placed.GetToken())
	h.post()
	h.step()
	h.step()
	site := h.finish(placed.GetToken()).GetSite()
	if r := site.GetRecords(); len(r) != 3 || r[0].GetName() != "_innkeeper.annas.example" || r[0].GetType() != "TXT" || r[0].GetValue() != "aword" || strings.Contains(site.GetAddress(), "annas.example") {
		t.Errorf("they see %v", site)
	}
	if sent := h.post(); len(sent) != 1 || !strings.Contains(sent[0].Text, "_innkeeper.annas.example  TXT  aword\nannas.example  A") || !strings.Contains(sent[0].Text, "Der erste zeigt uns, dass die Domain Ihnen gehört") {
		t.Errorf("sent %v", sent)
	}
}

// TestSiteAfterATransfer: it begins once the money is here.
func TestSiteAfterATransfer(t *testing.T) {
	h := newShop(t)
	host := withHost(h)
	placed := h.begins("en", withWordPress, "", func(p *shopv1.PlaceOrderRequest) { p.Transfer, p.KeepText = true, "" })
	h.step()
	if site := h.finish(placed.GetToken()).GetSite(); site.GetStep() != shopv1.SiteStep_SITE_STEP_MONEY || len(host.made) != 0 {
		t.Errorf("before the money, they see %v, and %d are made", site, len(host.made))
	}
	h.now = h.now.Add(3 * 24 * time.Hour)
	o := h.row(placed.GetToken())
	_, err := h.billing.RecordPayment(h.ctx, &billingv1.RecordPaymentRequest{CustomerId: o.CustomerID.String(), Amount: euros(1550), Method: billingv1.PaymentMethod_PAYMENT_METHOD_TRANSFER, InvoiceId: o.InvoiceID.String(), Key: uuid.NewString()})
	h.ok("book the transfer", err)
	h.ok("look after the orders", h.s.Tend(t.Context()))
	h.step()
	if len(host.made) != 1 || host.made[0].Title != "My website" {
		t.Errorf("made %+v", host.made)
	}
	// They have waited for their site since the money came, and not for three days.
	if len(h.told) != 0 {
		t.Errorf("the staff heard %v", h.told)
	}
}

// TestSiteThatWaits: what fails is tried again, ever more seldom, and the staff hear of it once.
func TestSiteThatWaits(t *testing.T) {
	h := newShop(t)
	host := withHost(h)
	host.fails = errors.New("no server has the web role")
	placed := h.begins("en", withWordPress, "", nil)
	h.pays(placed.GetToken(), goodCard)
	h.finish(placed.GetToken())
	paid := h.now
	next := func() time.Duration { return h.row(placed.GetToken()).SiteNextAt.Sub(h.now) }
	if err := h.s.MakeSites(t.Context()); err == nil || !strings.Contains(err.Error(), "no server has the web role") {
		t.Errorf("the log says %v", err)
	}
	if next() != siteLater {
		t.Errorf("after a fault, it looks again in %s", next())
	}
	if h.ok("not yet", h.s.MakeSites(t.Context())); h.finish(placed.GetToken()).GetSite().GetLate() || len(h.told) != 0 {
		t.Errorf("told at once: %v", h.told)
	}
	for _, at := range []time.Duration{siteLate + time.Second, siteLate + time.Minute, 2 * time.Hour} {
		h.now = paid.Add(at)
		_ = h.s.MakeSites(t.Context())
	}
	if len(h.told) != 1 || !strings.Contains(h.told[0], "A customer waits for the site of the order") || next() != siteRarely {
		t.Errorf("the staff heard %v, and it looks again in %s", h.told, next())
	}
	if site := h.finish(placed.GetToken()).GetSite(); !site.GetLate() || site.GetStep() != shopv1.SiteStep_SITE_STEP_PROJECT {
		t.Errorf("they see %v", site)
	}
	if o := h.orders()[0]; !o.GetSiteWaits() || o.GetSiteProblem() != "no server has the web role" {
		t.Errorf("the staff see %v", o)
	}
	// It works again: they get their site after all.
	host.fails = nil
	h.now = h.now.Add(siteRarely)
	h.ok("make the site", h.s.MakeSites(t.Context()))
	if len(host.made) != 1 {
		t.Fatalf("made %d", len(host.made))
	}
	// An installation that failed is begun again.
	id := uuid.New()
	host.state = hosting.OrderedState{Step: hosting.StepApp, Problem: "wordpress.org does not answer", Failed: &id}
	h.now = h.now.Add(siteRarely)
	h.ok("go on", h.s.MakeSites(t.Context()))
	if host.retried != 1 || h.orders()[0].GetSiteProblem() != "wordpress.org does not answer" {
		t.Errorf("tried again %d times, and the staff see %v", host.retried, h.orders()[0])
	}
	host.state = hosting.OrderedState{Step: hosting.StepAnswer, Address: "https://calm-otter.sites.example.com"}
	h.now = h.now.Add(siteRarely)
	h.ok("finish", h.s.MakeSites(t.Context()))
	if site := h.finish(placed.GetToken()).GetSite(); site.GetLate() || site.GetStep() != shopv1.SiteStep_SITE_STEP_READY {
		t.Errorf("at the end, they see %v", site)
	}
}

// TestSiteWithoutItsDomain: the site is there all the same, and the staff hear why.
func TestSiteWithoutItsDomain(t *testing.T) {
	h := newShop(t)
	host := withHost(h)
	host.leftOut, host.state.Step = "somebody else has it", hosting.StepAnswer
	placed := h.begins("en", withWordPress, "annas.example", nil)
	h.pays(placed.GetToken(), goodCard)
	h.finish(placed.GetToken())
	h.post()
	h.step()
	h.step()
	if site := h.finish(placed.GetToken()).GetSite(); !site.GetDomainLeftOut() || len(site.GetRecords()) != 0 || site.GetAddress() != "https://calm-otter.sites.example.com" {
		t.Errorf("they see %v", site)
	}
	if sent := h.post(); len(sent) != 1 || !strings.Contains(sent[0].Text, "annas.example could not be added to it. We look into that.") || strings.Contains(sent[0].Text, "somebody else") {
		t.Errorf("sent %v", sent)
	}
	if len(h.told) != 1 || !strings.Contains(h.told[0], "The domain of the order") {
		t.Errorf("the staff heard %v", h.told)
	}
}

// TestNoSite: there is none if nobody asked for it, if the plan has none, or if there is a
// project already.
func TestNoSite(t *testing.T) {
	h := newShop(t)
	host := withHost(h)
	host.state.Step = hosting.StepAnswer
	pay := func(token string) {
		t.Helper()
		h.pays(token, goodCard)
		if site := h.finish(token).GetSite(); site != nil && host.fails == nil {
			t.Errorf("they see %v", site)
		}
		h.step()
	}
	pay(h.begins("en", shopv1.SiteBegins_SITE_BEGINS_UNSPECIFIED, "annas.example", nil).GetToken())
	h.exec(`INSERT INTO plan_limits (plan_id, kind, most) SELECT id, 'sites', 0 FROM plans`)
	pay(h.begins("en", withWordPress, "annas.example", nil).GetToken())
	if len(host.made) != 0 {
		t.Errorf("made %+v", host.made)
	}
	// Without databases, there is no WordPress.
	h.exec(`UPDATE plan_limits SET kind = 'databases' WHERE kind = 'sites'`)
	f, err := h.s.ReadShopfront(h.stranger(), &shopv1.ReadShopfrontRequest{})
	h.ok("read the shop", err)
	if g := f.GetGoods()[0]; !g.GetSite() || g.GetWordPress() {
		t.Errorf("the shop offers %v", g)
	}
	token := h.begins("en", withWordPress, "", nil).GetToken()
	h.pays(token, goodCard)
	h.finish(token)
	h.step()
	if len(host.made) != 1 || host.made[0].WordPress {
		t.Errorf("made %+v", host.made)
	}
	// Somebody made one by hand before: nobody waits, and nobody is written to.
	h.step()
	h.post()
	token = h.begins("en", empty, "", nil).GetToken()
	h.pays(token, goodCard)
	h.finish(token)
	h.post()
	host.fails = hosting.ErrNoPlace
	h.step()
	if o := h.row(token); o.SiteReadyAt == nil || o.SiteID != nil || len(h.post()) != 0 || h.finish(token).GetSite() != nil {
		t.Errorf("the order %+v", o)
	}
	_, err = h.s.PlaceOrder(h.stranger(), func() *shopv1.PlaceOrderRequest {
		p := order(h.ask(h.small, "", "de", anna()))
		p.Begins, p.Domain = empty, "keine"
		return p
	}())
	h.code("something that is no domain", err, connect.CodeInvalidArgument, "geben Sie eine Domain ein")
}

// TestAnotherWish: until somebody pays, they can change how their site begins, and it stays the
// same order.
func TestAnotherWish(t *testing.T) {
	h := newShop(t)
	host := withHost(h)
	first := h.begins("en", withWordPress, "typo.example", nil)
	again := h.begins("en", empty, "annas.example", func(p *shopv1.PlaceOrderRequest) { p.Token = first.GetToken() })
	if again.GetToken() != first.GetToken() || again.GetForBrowser() != first.GetForBrowser() {
		t.Error("it is another order")
	}
	h.pays(first.GetToken(), goodCard)
	h.finish(first.GetToken())
	h.begins("en", withWordPress, "late.example", func(p *shopv1.PlaceOrderRequest) { p.Token = first.GetToken() })
	h.step()
	if len(host.made) != 1 || host.made[0].WordPress || h.row(first.GetToken()).Domain != "annas.example" {
		t.Errorf("made %+v at %s", host.made, h.row(first.GetToken()).Domain)
	}
}

// TestServerGetsReady: while the shop is open, the servers have what new sites need.
func TestServerGetsReady(t *testing.T) {
	h := newShop(t)
	host := withHost(h)
	host.waits = "It is on its way."
	h.set(false, false)
	h.ok("look after a closed shop", h.s.Tend(t.Context()))
	if host.asked != 0 {
		t.Error("a closed shop has a server get ready")
	}
	res, err := h.s.ReadShop(h.ctx, &shopv1.ReadShopRequest{})
	h.ok("read the shop", err)
	i := slices.IndexFunc(res.GetNeeds(), func(n *shopv1.Need) bool { return n.GetKind() == shopv1.NeedKind_NEED_KIND_PREPARED })
	if i < 0 || res.GetNeeds()[i].GetMet() || !res.GetNeeds()[i].GetAdvice() || res.GetNeeds()[i].GetMissing() != "It is on its way." || !res.GetReady() {
		t.Errorf("the shop needs %v", res.GetNeeds())
	}
	h.set(true, false)
	host.asked = 0
	for _, wait := range []time.Duration{0, time.Minute, readyEvery} {
		h.now = h.now.Add(wait)
		h.ok("look after the shop", h.s.Tend(t.Context()))
	}
	if host.asked != 2 {
		t.Errorf("asked %d times in an hour", host.asked)
	}
	h.exec(`UPDATE products SET shelf = 'retired'`)
	res, err = h.s.ReadShop(h.ctx, &shopv1.ReadShopRequest{})
	h.ok("read the shop", err)
	if slices.ContainsFunc(res.GetNeeds(), func(n *shopv1.Need) bool { return n.GetKind() == shopv1.NeedKind_NEED_KIND_PREPARED }) {
		t.Error("without hosting, a server gets ready")
	}
}

// TestSiteBeginsAtOnce: nobody waits for the next minute.
func TestSiteBeginsAtOnce(t *testing.T) {
	h := newShop(t)
	host := withHost(h)
	host.state.Step = hosting.StepAnswer
	h.s.cfg.Now = time.Now
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); h.s.Run(ctx) }()
	defer func() { cancel(); <-done }()
	time.Sleep(100 * time.Millisecond) // it sleeps for a minute now
	placed := h.begins("en", withWordPress, "", nil)
	h.pays(placed.GetToken(), goodCard)
	began := time.Now()
	for h.finish(placed.GetToken()).GetSite().GetStep() != shopv1.SiteStep_SITE_STEP_READY {
		if time.Since(began) > 20*time.Second {
			t.Fatal("the site is not there")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if took := time.Since(began); took > 10*time.Second {
		t.Errorf("it took %s", took)
	}
}

// TestFirstDebitBounces: the project of a new customer is suspended on the day on which the bank
// does not pay what they ordered with.
func TestFirstDebitBounces(t *testing.T) {
	h := newShop(t)
	withHost(h)
	placed := h.begins("en", withWordPress, "", nil)
	h.pays(placed.GetToken(), badDebit)
	h.finish(placed.GetToken())
	h.state(placed.GetToken(), orderAccepted)
	h.step()
	o := h.row(placed.GetToken())
	suspended := func() int64 {
		return h.count(`SELECT count(*) FROM suspensions s JOIN hosting_accounts a ON a.id = s.account_id WHERE a.customer_id = $1 AND s.kind = 'unpaid'`, o.CustomerID)
	}
	h.now = h.now.Add(5 * 24 * time.Hour)
	h.news()
	if suspended() != 0 {
		t.Fatal("it is suspended while the money is on its way")
	}
	h.stripe.Arrive(*o.PaymentID)
	h.news()
	if suspended() != 1 || h.count(`SELECT count(*) FROM late_bills WHERE invoice_id = $1 AND suspended_on IS NOT NULL`, o.InvoiceID) != 1 {
		t.Error("the project goes on")
	}
	if n := h.count(`SELECT count(*) FROM invoice_emails WHERE invoice_id = $1 AND letter = 'suspended'`, o.InvoiceID); n != 1 {
		t.Errorf("%d letters say so", n)
	}
	h.news()
	if suspended() != 1 {
		t.Error("the next look lets it go on")
	}
	_, err := h.billing.RecordPayment(h.ctx, &billingv1.RecordPaymentRequest{CustomerId: o.CustomerID.String(), Amount: &salesv1.Money{Units: 1550, Currency: "EUR"}, Method: billingv1.PaymentMethod_PAYMENT_METHOD_TRANSFER, InvoiceId: o.InvoiceID.String(), Key: uuid.NewString()})
	h.ok("pay in another way", err)
	if suspended() != 0 {
		t.Error("it is suspended though it is paid")
	}
}
