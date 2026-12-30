// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/domains"
	"github.com/yacineoualid/innkeeper/internal/hosting"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/registrar/openprovider/openprovidertest"
	"github.com/yacineoualid/innkeeper/internal/registrar/registrartest"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// noServer is a host whose DNS is there at once, and who lets everybody have everything.
type noServer struct {
	sites []string
	no    string
	// nameless says that there are no name servers.
	nameless bool
	moved    []string
	// has is the project that has the DNS of all domains already.
	has *uuid.UUID
}

func (n *noServer) NameServers(context.Context, *db.Queries, uuid.UUID) ([]string, error) {
	if n.nameless {
		return nil, nil
	}
	return []string{"ns1.ada.example", "ns2.ada.example"}, nil
}

func (n *noServer) OwnNameServers(ctx context.Context, q *db.Queries) ([]string, error) {
	return n.NameServers(ctx, q, uuid.Nil)
}

func (n *noServer) MayRegister(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, string) error {
	if n.no != "" {
		return connect.NewError(connect.CodeFailedPrecondition, n.no)
	}
	return nil
}

func (*noServer) MayHave(context.Context, *db.Queries, uuid.UUID, string) error { return nil }

func (n *noServer) MayBring(ctx context.Context, customer, project, site uuid.UUID, name string) error {
	return n.MayRegister(ctx, customer, project, site, name)
}

func (n *noServer) HasZone(context.Context, *db.Queries, uuid.UUID, string) (*uuid.UUID, error) {
	return n.has, nil
}

func (*noServer) LeadsNow(context.Context, string) ([]string, bool, bool, error) {
	return []string{"ns1.elsewhere.example", "ns2.elsewhere.example"}, false, false, nil
}

func (*noServer) RecordsToBring(name string, records []*hostingv1.Record) ([]byte, error) {
	return (&hosting.Service{}).RecordsToBring(name, records)
}

func (*noServer) SiteTakesOver(context.Context, pgx.Tx, *db.Queries, uuid.UUID, []byte) error {
	return nil
}

func (*noServer) RegisteredZone(ctx context.Context, tx pgx.Tx, _ *db.Queries, project uuid.UUID, name string, _ []byte, now time.Time) (*uuid.UUID, bool, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `INSERT INTO zones (account_id, name, serial, created_at, updated_at) VALUES ($1, $2, 1, $3, $3) RETURNING id`, project, name, now).Scan(&id)
	return &id, true, err
}

func (*noServer) ZoneNow(context.Context, *db.Queries, uuid.UUID) (hosting.ZoneNow, error) {
	return hosting.ZoneNow{Ready: true}, nil
}

func (*noServer) LeaveSigning(context.Context, pgx.Tx, *db.Queries, uuid.UUID, time.Time) error {
	return nil
}

func (*noServer) UnsignRegistered(context.Context, pgx.Tx, *db.Queries, uuid.UUID, time.Time) error {
	return nil
}

func (*noServer) DropRegisteredZone(context.Context, pgx.Tx, *db.Queries, uuid.UUID, time.Time) error {
	return nil
}

func (*noServer) DomainRegistered(context.Context, pgx.Tx, *db.Queries, uuid.UUID, string, time.Time) error {
	return nil
}

func (n *noServer) AddRegisteredDomain(_ context.Context, _ pgx.Tx, _ *db.Queries, _ uuid.UUID, name string, _ time.Time) (string, error) {
	n.sites = append(n.sites, name)
	return "", nil
}

func (n *noServer) MoveToRegistered(_ context.Context, _ uuid.UUID, name string) (bool, error) {
	n.moved = append(n.moved, name)
	return true, nil
}

// withDomains has the shop sell .de, .eu and .com, registered with a made-up Openprovider.
func withDomains(h *openShop) (*registrartest.World, *noServer) {
	h.t.Helper()
	made := openprovidertest.New(registrartest.New(h.now))
	service := httptest.NewServer(made)
	h.t.Cleanup(service.Close)
	keyring, err := secrets.NewKeyring(make([]byte, 32))
	h.ok("make a keyring", err)
	host := &noServer{}
	d := domains.New(h.st, domains.Config{
		Keyring: keyring, OpenproviderURL: service.URL, PublicURL: "https://panel.example.com", InCurrency: h.billing.InCurrency, Hosting: host, TakeBack: h.billing.TakeBack, SendBack: h.billing.SendUnmade, EndContract: h.billing.EndDomain, StartGiven: h.sales.StartGiven,
		ToCustomer: h.billing.ToCustomer, LanguageOf: h.billing.LanguageOf, Now: func() time.Time { return h.now },
	}, slog.New(slog.DiscardHandler))
	h.s.cfg.Domains = d
	_, err = d.ConnectRegistrar(h.ctx, &domainv1.ConnectRegistrarRequest{Kind: domainv1.RegistrarKind_REGISTRAR_KIND_OPENPROVIDER, Username: openprovidertest.Username, Secret: openprovidertest.Password})
	h.ok("connect the registrar", err)
	_, err = d.AddTlds(h.ctx, &domainv1.AddTldsRequest{Names: []string{"de", "com", "eu", "us"}})
	h.ok("add endings", err)
	l, err := d.ListTlds(h.ctx, &domainv1.ListTldsRequest{})
	h.ok("list the endings", err)
	set := &domainv1.SetTldPricesRequest{Currency: "EUR", TaxIncluded: true}
	var ids []string
	for i, e := range l.GetTlds()[:3] {
		set.Prices = append(set.Prices, &domainv1.SetTldPricesRequest_New{TldId: e.GetId(), Year: euros(int64(890 + 800*i)), Back: euros(9900)})
		ids = append(ids, e.GetId())
	}
	_, err = d.SetTldPrices(h.ctx, set)
	h.ok("price them", err)
	_, err = d.SellTlds(h.ctx, &domainv1.SellTldsRequest{Ids: ids, OnSale: true})
	h.ok("sell them", err)
	return made.World, host
}

func holder() *domainv1.Holder {
	return &domainv1.Holder{FirstName: "Anna", LastName: "Müller", Street: "Marktstr. 5a", Postcode: "10115", City: "Berlin", Country: "DE", Email: "anna@example.com", Phone: "+49 30 1234567"}
}

func (h *openShop) finds(ctx context.Context, customer, text string) *shopv1.FoundDomains {
	h.t.Helper()
	r, err := h.s.FindDomains(ctx, &shopv1.FindDomainsRequest{CustomerId: customer, Text: text})
	h.ok("look for "+text, err)
	return r.GetFound()
}

// wishes asks what a domain costs, and returns what the page sends for it.
func (h *openShop) wishes(ctx context.Context, customer, price string, wish *shopv1.DomainWish) (*shopv1.OrderAgainRequest, *shopv1.QuoteResponse) {
	h.t.Helper()
	res, err := h.s.QuoteAgain(ctx, &shopv1.QuoteAgainRequest{CustomerId: customer, PriceId: price, Wish: &shopv1.DomainWish{Name: wish.GetName(), Move: wish.GetMove()}})
	h.ok("ask what a domain costs", err)
	q := res.GetQuote()
	return &shopv1.OrderAgainRequest{CustomerId: customer, Key: uuid.NewString(), PriceId: price, Gross: q.GetGross(), Facts: q.GetFacts(), Consents: q.GetConsents(), Wish: wish}, q
}

// letters sends what the shop and billing have to write, and returns it.
func (h *openShop) letters() []mailer.Email {
	h.t.Helper()
	h.mu.Lock()
	due := h.jobs
	h.jobs, h.sent = nil, nil
	h.mu.Unlock()
	for _, e := range due {
		switch {
		case strings.HasPrefix(e.Type, "shop."):
			h.ok("write about "+e.Type, h.s.letter(h.t.Context(), e))
		case e.Type == "billing.letter":
			h.ok("write a letter", h.billing.Subscribers()[0].Handle(h.t.Context(), e))
		}
	}
	return h.sent
}

// charged waits until billing has taken the money for a bill with the card that they keep.
func (h *openShop) charged(invoice string) {
	h.t.Helper()
	ctx, stop := context.WithCancel(h.t.Context())
	done := make(chan struct{})
	go func() { defer close(done); h.billing.Run(ctx) }()
	defer func() { stop(); <-done }()
	for range 100 {
		h.billing.Wake()
		if h.count(`SELECT count(*) FROM payment_attempts WHERE invoice_id = $1 AND state = 'paid'`, uuid.MustParse(invoice)) == 1 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	h.t.Fatalf("nobody took the money: %d attempts, %d of them refused", h.count(`SELECT count(*) FROM payment_attempts WHERE invoice_id = $1`, uuid.MustParse(invoice)), h.count(`SELECT count(*) FROM payment_attempts WHERE invoice_id = $1 AND state = 'refused'`, uuid.MustParse(invoice)))
}

func (h *openShop) reads(token string) *shopv1.PlacedOrder {
	h.t.Helper()
	r, err := h.s.ReadOrder(h.stranger(), &shopv1.ReadOrderRequest{Token: token})
	h.ok("read the order", err)
	return r.GetOrder()
}

// TestOrdersADomain: a customer finds a name, orders it for a project, and has it: registered,
// billed under its name, and paid with what they keep.
func TestOrdersADomain(t *testing.T) {
	h := newShop(t)
	withHost(h)
	first := h.bought(h.small, "de", goodCard, anna(), 40)
	world, host := withDomains(h)
	ctx, customer := h.owner(first, "anna@example.com")
	project := h.one(`INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at, customer_id) SELECT 'tulips', id, 1, 1, 1, now(), now(), $1 FROM nodes LIMIT 1 RETURNING id`, customer)
	site := h.one(`INSERT INTO sites (account_id, name, kind, created_at, updated_at) VALUES ($1, 'main', 'static', now(), now()) RETURNING id`, project)

	world.Set(func(w *registrartest.World) { w.Put("tulips.com", registrartest.Elsewhere{}) })
	found := h.finds(ctx, customer, "https://www.Tulips.com/shop")
	var got []string
	for _, d := range found.GetDomains() {
		got = append(got, strings.TrimPrefix(d.GetName()+" "+d.GetFree().String(), " "))
	}
	if strings.Join(got, ", ") != "tulips.com DOMAIN_FREE_NO, tulips.de DOMAIN_FREE_YES, tulips.eu DOMAIN_FREE_YES" || found.GetLabel() != "tulips" || found.GetMore() || found.GetOtherEnding() != "" {
		t.Errorf("they find %v in %v", got, found)
	}
	de := found.GetDomains()[1]
	if de.GetEach().GetUnits() != 890 || len(found.GetDomains()[2].GetAsks()) != 1 {
		t.Errorf("tulips.de costs %v, and .eu asks %v", de.GetEach(), found.GetDomains()[2].GetAsks())
	}
	if f := h.finds(ctx, customer, "tulips.xyz"); f.GetOtherEnding() != "xyz" || len(f.GetDomains()) != 3 {
		t.Errorf("an ending that is not sold: %v", f)
	}
	if f := h.finds(ctx, customer, "花"); f.GetLabel() != "" || !f.GetChanged() || len(f.GetDomains()) != 0 {
		t.Errorf("no name: %v", f)
	}

	goods, err := h.s.ListGoods(ctx, &shopv1.ListGoodsRequest{CustomerId: customer})
	h.ok("read what is on sale", err)
	if k := goods.GetHolder(); !goods.GetDomains() || !goods.GetLeadsHere() || k.GetFirstName() != "Anna" || k.GetLastName() != "Müller" || k.GetCity() == "" || k.GetCountry() != "DE" || k.GetEmail() == "" || k.GetPhone() != "" {
		t.Errorf("before the first domain, the page knows %v", goods)
	}
	wish := &shopv1.DomainWish{Name: "tulips.de", Holder: holder(), ProjectId: project.String(), SiteId: site.String()}
	req, q := h.wishes(ctx, customer, de.GetPriceId(), wish)
	facts := strings.Join(q.GetFacts(), "\n")
	if strings.Contains(facts, "im Monat.") {
		t.Errorf("a name by the month:\n%s", facts)
	}
	for _, want := range []string{"Domain tulips.de\n", "Preis: 8,90 € im Jahr, inklusive 19 % Umsatzsteuer.", "Registriert wird bei Openprovider (Hosting Concepts B.V.).", "Die Vergabestelle nimmt sie nicht zurück."} {
		if !strings.Contains(facts+"\n", want) {
			t.Errorf("without %q, the facts are\n%s", want, facts)
		}
	}
	if k := kinds(q); !slices.Contains(k, "DOMAIN") || slices.Contains(k, "TERMS") {
		t.Errorf("they tick %v", k)
	}
	i := slices.IndexFunc(q.GetConsents(), func(c *shopv1.Consent) bool { return c.GetKind() == shopv1.ConsentKind_CONSENT_KIND_DOMAIN })
	if text := q.GetConsents()[i].GetText(); !strings.Contains(text, "https://www.openprovider.com/company/policies") || !strings.Contains(text, "DENIC-Domainbedingungen_DE.pdf") {
		t.Errorf("they agree to %q", text)
	}
	without := &shopv1.OrderAgainRequest{CustomerId: customer, Key: uuid.NewString(), PriceId: req.GetPriceId(), Gross: req.GetGross(), Facts: req.GetFacts(), Wish: wish}
	_, err = h.s.OrderAgain(ctx, without)
	h.code("without the ticks", err, connect.CodeInvalidArgument, "Häkchen")
	h.post()
	placed, err := h.s.OrderAgain(ctx, req)
	h.ok("order it", err)
	if again, err := h.s.OrderAgain(ctx, req); err != nil || again.GetToken() != placed.GetToken() {
		t.Errorf("a second click: %v, %v", again, err)
	}
	if !placed.GetPaying() {
		t.Error("it is not paid with what they keep")
	}
	o := h.reads(placed.GetToken())
	if r := o.GetRegisters(); o.GetProductName() != "Domain tulips.de" || r.GetName() != "tulips.de" || r.GetStep() != shopv1.DomainStep_DOMAIN_STEP_DNS || o.GetSite() != nil {
		t.Errorf("at first, the page has %v", o)
	}
	h.ok("register it", h.s.cfg.Domains.Tend(t.Context()))
	h.now = h.now.Add(time.Second)
	h.ok("finish it", h.s.cfg.Domains.Tend(t.Context()))
	if d, there := world.Copy("tulips.de"); !there || d.Holder.LastName != "Müller" {
		t.Errorf("the registry has %+v", d)
	}
	if r := h.reads(placed.GetToken()).GetRegisters(); r.GetStep() != shopv1.DomainStep_DOMAIN_STEP_READY || !slices.Equal(host.sites, []string{"tulips.de"}) {
		t.Errorf("at the end: %v, %v", r, host.sites)
	}
	// The next one has the same holder, unless they enter another.
	if goods, err = h.s.ListGoods(ctx, &shopv1.ListGoodsRequest{CustomerId: customer}); err != nil || goods.GetHolder().GetPhone() != "+49 30 1234567" {
		t.Errorf("after the first domain, the page knows %v, %v", goods.GetHolder(), err)
	}
	// The bill has its name.
	if n := h.count(`SELECT count(*) FROM invoice_lines WHERE invoice_id = $1 AND description = 'Domain tulips.de' AND period_to = period_from + interval '1 year' - interval '1 day'`, uuid.MustParse(placed.GetInvoiceId())); n != 1 {
		t.Errorf("%d lines of the bill have its name", n)
	}
	mails := h.letters()
	i = slices.IndexFunc(mails, func(m mailer.Email) bool { return strings.HasPrefix(m.Subject, "Ihre Bestellung ") })
	if i < 0 || !strings.Contains(mails[i].Text, "Die Domain wird jetzt registriert.") || strings.Contains(mails[i].Text, "Ihre Website wird jetzt eingerichtet") || !strings.Contains(mails[i].Text, "Als Inhaber von tulips.de") {
		t.Errorf("the confirmation is %v", mails)
	}
	if !slices.ContainsFunc(mails, func(m mailer.Email) bool {
		return m.Subject == "tulips.de gehört Ihnen" && strings.Contains(m.Text, "/panel/projects/"+project.String()+"/domains")
	}) {
		t.Errorf("nobody tells them that it is there: %v", mails)
	}
	// Somebody has it now.
	if f := h.finds(ctx, customer, "tulips.de"); f.GetDomains()[0].GetFree() != shopv1.DomainFree_DOMAIN_FREE_NO {
		t.Errorf("it is still to be had: %v", f)
	}
}

// TestDomainLost: somebody else was faster. What was paid goes back to the card, and the rest of
// what the customer has goes on.
func TestDomainLost(t *testing.T) {
	h := newShop(t)
	withHost(h)
	first := h.bought(h.small, "en", goodCard, anna(), 40)
	world, _ := withDomains(h)
	ctx, customer := h.owner(first, "anna@example.com")
	wish := &shopv1.DomainWish{Name: "tulips.de", Holder: holder(), NameServers: []string{"ns1.x.example", "ns2.x.example"}}
	req, _ := h.wishes(ctx, customer, h.finds(ctx, customer, "tulips.de").GetDomains()[0].GetPriceId(), wish)
	placed, err := h.s.OrderAgain(ctx, req)
	h.ok("order it", err)
	h.charged(placed.GetInvoiceId())
	world.Set(func(w *registrartest.World) { w.Put("tulips.de", registrartest.Elsewhere{}) })
	h.letters()
	h.ok("register it", h.s.cfg.Domains.Tend(t.Context()))
	if r := h.reads(placed.GetToken()).GetRegisters(); r.GetStep() != shopv1.DomainStep_DOMAIN_STEP_LOST {
		t.Errorf("the page has %v", r)
	}
	// Their hosting was billed for another month meanwhile: 6.50 of the 8.90 pay that.
	if n := h.count(`SELECT count(*) FROM withdrawals WHERE how = 'host' AND back = 240 AND sent = 240`); n != 1 {
		t.Errorf("%d times the money went back", n)
	}
	if n := h.count(`SELECT coalesce(sum(amount), 0) FROM ledger_entries WHERE account IN ('receivable', 'credit')`); n != 0 {
		t.Errorf("%d are owed or left", n)
	}
	if n := h.count(`SELECT count(*) FROM subscriptions WHERE ended_at IS NULL AND customer_id = $1`, uuid.MustParse(customer)); n != 1 {
		t.Errorf("%d contracts go on", n)
	}
	if mails := h.letters(); !slices.ContainsFunc(mails, func(m mailer.Email) bool {
		return m.Subject == "tulips.de could not be registered" && strings.Contains(m.Text, "Somebody else was faster.") && strings.Contains(m.Text, "What you paid for it goes back")
	}) {
		t.Errorf("they read %v", mails)
	}
}

// TestDomainRefused: what is wrong with an order for a domain is said in the customer's language, and
// nothing is written down.
func TestDomainRefused(t *testing.T) {
	h := newShop(t)
	withHost(h)
	first := h.bought(h.small, "de", goodCard, anna(), 40)
	world, host := withDomains(h)
	ctx, customer := h.owner(first, "anna@example.com")
	price := h.finds(ctx, customer, "tulips.de").GetDomains()[0].GetPriceId()
	wish := func(change func(w *shopv1.DomainWish)) *shopv1.OrderAgainRequest {
		w := &shopv1.DomainWish{Name: "tulips.de", Holder: holder(), NameServers: []string{"ns1.x.example", "ns2.x.example"}}
		req, _ := h.wishes(ctx, customer, price, w)
		if change != nil {
			change(req.GetWish())
		}
		return req
	}
	refused := func(what string, code connect.Code, words string, change func(w *shopv1.DomainWish)) {
		t.Helper()
		_, err := h.s.OrderAgain(ctx, wish(change))
		h.code(what, err, code, words)
	}
	before := h.count(`SELECT count(*) FROM orders`)
	refused("without a street", connect.CodeInvalidArgument, "geben Sie zum Inhaber noch an: Straße mit Hausnummer", func(w *shopv1.DomainWish) { w.Holder.Street = "" })
	refused("without the country's code", connect.CodeInvalidArgument, "Vorwahl des Landes", func(w *shopv1.DomainWish) { w.Holder.Phone = "030 1234567" })
	refused("without the house's number", connect.CodeFailedPrecondition, "der Registrar nimmt das nicht an: Openprovider wants the number of a house", func(w *shopv1.DomainWish) { w.Holder.Street = "Marktplatz" })
	refused("with one name server", connect.CodeInvalidArgument, "mindestens zwei Nameserver", func(w *shopv1.DomainWish) { w.NameServers = w.GetNameServers()[:1] })
	host.no = "this plan has no room"
	refused("without room", connect.CodeFailedPrecondition, "das Projekt kann sie nicht bekommen: this plan has no room", func(w *shopv1.DomainWish) { w.ProjectId = uuid.NewString() })
	refused("another name than was asked about", connect.CodeAborted, "etwas geändert", func(w *shopv1.DomainWish) { w.Name = "roses.de" })
	if n := h.count(`SELECT count(*) FROM orders`); n != before {
		t.Errorf("%d orders were written down", n-before)
	}
	quote := func(price string, wish *shopv1.DomainWish) error {
		_, err := h.s.QuoteAgain(ctx, &shopv1.QuoteAgainRequest{CustomerId: customer, PriceId: price, Wish: wish})
		return err
	}
	world.Set(func(w *registrartest.World) { w.Put("roses.de", registrartest.Elsewhere{}); w.Premium("lilies.de") })
	h.now = h.now.Add(time.Minute) // for so long, an answer holds
	h.code("a name that is taken", quote(price, &shopv1.DomainWish{Name: "roses.de"}), connect.CodeFailedPrecondition, "roses.de hat schon jemand")
	h.code("a premium name", quote(price, &shopv1.DomainWish{Name: "lilies.de"}), connect.CodeFailedPrecondition, "lilies.de kostet mehr")
	h.code("without a name", quote(price, nil), connect.CodeFailedPrecondition, "nicht mehr verkauft")
	h.code("with the price of another ending", quote(price, &shopv1.DomainWish{Name: "tulips.eu"}), connect.CodeFailedPrecondition, "nicht mehr verkauft")
	back := h.one(`SELECT c.id FROM product_prices c JOIN domain_endings e ON e.product_id = c.product_id WHERE e.name = 'de' AND c.period = 'once'`)
	h.code("with the price for getting one back", quote(back.String(), &shopv1.DomainWish{Name: "tulips.de"}), connect.CodeFailedPrecondition, "nicht mehr verkauft")
	// Strangers cannot order one alone.
	_, err := h.s.Quote(h.stranger(), &shopv1.QuoteRequest{PriceId: price, Language: "en"})
	h.code("a stranger", err, connect.CodeFailedPrecondition, "not on sale any more")
	// The details were wrong, and are right with the second click on the same page.
	req := wish(nil)
	req.Wish.Holder.City = "Bärlin"
	h.exec(`ALTER TABLE domains ADD CONSTRAINT not_now CHECK (name <> 'tulips.de')`)
	if _, err := h.s.OrderAgain(ctx, req); err == nil {
		t.Fatal("it was ordered")
	}
	h.exec(`ALTER TABLE domains DROP CONSTRAINT not_now`)
	req.Wish.Holder.City = "Berlin"
	_, err = h.s.OrderAgain(ctx, req)
	h.ok("order it with the right details", err)
	if n := h.count(`SELECT count(*) FROM domains WHERE holder->>'city' = 'Berlin'`); n != 1 {
		t.Errorf("%d domains have the right city", n)
	}
}

// TestManyNames: nobody can have the host ask a registrar for thousands of names.
func TestManyNames(t *testing.T) {
	h := newShop(t)
	withHost(h)
	first := h.bought(h.small, "en", goodCard, anna(), 40)
	withDomains(h)
	ctx, customer := h.owner(first, "anna@example.com")
	h.s.finds = auth.NewLimiter(3, 5*time.Second, func() time.Time { return h.now })
	for range 3 {
		h.finds(ctx, customer, "tulips")
	}
	_, err := h.s.FindDomains(ctx, &shopv1.FindDomainsRequest{CustomerId: customer, Text: "tulips"})
	h.code("a fourth time", err, connect.CodeResourceExhausted, "you looked for many names")
	h.now = h.now.Add(5 * time.Second)
	h.finds(ctx, customer, "tulips")
}
