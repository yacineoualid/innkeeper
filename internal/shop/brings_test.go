// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/registrar/registrartest"
)

// bringsOne is a customer who had some hosting for 20 days, and orders that their domain moves here.
func bringsOne(t *testing.T, code string) (h *both, placed *shopv1.OrderAgainResponse) {
	h = &both{lost: &lost{openShop: newShop(t)}}
	withHost(h.openShop)
	h.token = h.bought(h.small, "de", goodCard, anna(), 20)
	var host *noServer
	h.world, host = withDomains(h.openShop)
	h.ctx, h.customer = h.owner(h.token, "anna@example.com")
	project := h.one(`INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at, customer_id) SELECT 'tulips', id, 1, 1, 1, now(), now(), $1 FROM nodes LIMIT 1 RETURNING id`, h.customer)
	ends := time.Date(h.now.Year(), h.now.Month()+3, 20, 0, 0, 0, 0, time.UTC)
	h.world.Set(func(w *registrartest.World) { w.Put("tulips.de", registrartest.Elsewhere{Code: "geheim", Ends: ends}) })

	i := slices.IndexFunc(h.finds(h.ctx, h.customer, "tulips.de").GetDomains(), func(d *shopv1.FoundDomain) bool { return d.GetName() == "tulips.de" && d.GetCanMove() })
	if i < 0 {
		t.Error("nobody says that it can move here")
	}
	look, err := h.s.LookAtMove(h.ctx, &shopv1.LookAtMoveRequest{CustomerId: h.customer, Name: " https://www.Tulips.de/ "})
	h.ok("look at it", err)
	d := look.GetDomain()
	if d.GetDomain().GetName() != "tulips.de" || d.GetDomain().GetEach().GetUnits() != 890 || d.GetDomain().GetPriceId() == "" || d.GetLeadsHere() || d.GetSigned() || !slices.Equal(d.GetNameServers(), []string{"ns1.elsewhere.example", "ns2.elsewhere.example"}) {
		t.Errorf("it is %v", d)
	}
	if d.GetProjectId() != "" {
		t.Errorf("its DNS is in %q", d.GetProjectId())
	}
	host.has = &project
	if look, err = h.s.LookAtMove(h.ctx, &shopv1.LookAtMoveRequest{CustomerId: h.customer, Name: "tulips.de"}); err != nil || look.GetDomain().GetProjectId() != project.String() {
		t.Errorf("with DNS here, it is %v, %v", look, err)
	}
	wish := &shopv1.DomainWish{
		Name: "tulips.de", Holder: holder(), ProjectId: project.String(), Move: true, Code: code,
		Records: []*hostingv1.Record{{Name: "@", Type: "MX", Ttl: 300, Data: "10 mail.elsewhere.example."}},
	}
	req, q := h.wishes(h.ctx, h.customer, d.GetDomain().GetPriceId(), wish)
	facts := strings.Join(q.GetFacts(), "\n")
	for _, want := range []string{"Domain tulips.de", "Preis: 8,90 € im Jahr", "Sie zieht mit dem Code ihres bisherigen Anbieters zu uns um.", "nach 30 Tagen nicht hier, bekommen Sie Ihr Geld zurück", "kommt Ihre nächste Rechnung erst für die Zeit danach"} {
		if !strings.Contains(facts, want) {
			t.Errorf("without %q, the facts are\n%s", want, facts)
		}
	}
	if strings.Contains(facts, "Die Vergabestelle nimmt sie nicht zurück") {
		t.Errorf("the facts are those of a new one:\n%s", facts)
	}
	h.post()
	h.mails()
	placed, err = h.s.OrderAgain(h.ctx, req)
	h.ok("order it", err)
	h.id = h.one(`SELECT id FROM domains`)
	h.ok("begin", h.s.cfg.Domains.Tend(t.Context()))
	return h, placed
}

// TestBringsADomain: a customer has their domain moved here with the code, and pays the next year after
// what was left of the last one.
func TestBringsADomain(t *testing.T) {
	h, placed := bringsOne(t, "geheim")
	r := h.reads(placed.GetToken()).GetRegisters()
	if r.GetStep() != shopv1.DomainStep_DOMAIN_STEP_REGISTRY || !r.GetMoves() || r.GetNeedsThem() || r.GetWaitsForHolder() || r.GetCustomerId() != h.customer || r.GetDomainId() != h.id.String() {
		t.Errorf("on its way, the page has %v", r)
	}
	mails := h.letters()
	if i := slices.IndexFunc(mails, func(m mailer.Email) bool { return strings.HasPrefix(m.Subject, "Ihre Bestellung ") }); i < 0 || !strings.Contains(mails[i].Text, "Die Domain zieht jetzt zu uns um.") || strings.Contains(mails[i].Text, "Die Domain wird jetzt registriert.") || strings.Contains(mails[i].Text, "geheim") {
		t.Errorf("the confirmation is %v", mails)
	}
	h.days(5)
	if r := h.reads(placed.GetToken()).GetRegisters(); r.GetStep() != shopv1.DomainStep_DOMAIN_STEP_READY || !r.GetMoves() {
		t.Errorf("once it is here, the page has %v", r)
	}
	if mails = h.letters(); !slices.ContainsFunc(mails, func(m mailer.Email) bool { return m.Subject == "tulips.de ist da" }) {
		t.Errorf("nobody tells them: %v", mails)
	}
	d, _ := h.world.Copy("tulips.de")
	if n := h.count(`SELECT count(*) FROM subscriptions WHERE id = $1::uuid AND billed_to = $2::date`, h.contract("domain"), h.page().GetEndsAt().AsTime().AddDate(0, 0, -1)); n != 1 || d.Ends.Day() != 20 {
		t.Errorf("it ends on %v, and is not billed to the day before", d.Ends)
	}
	if n := h.count(`SELECT count(*) FROM audit_events WHERE details::text LIKE '%geheim%'`); n != 0 {
		t.Error("the log has the code")
	}
}

// TestBringsWithAWrongCode: they hear of it, enter another one, and may stop.
func TestBringsWithAWrongCode(t *testing.T) {
	h, placed := bringsOne(t, "falsch")
	r := h.reads(placed.GetToken()).GetRegisters()
	if !r.GetNeedsThem() || r.GetDomainId() == "" {
		t.Errorf("with a wrong code, the page has %v", r)
	}
	if mails := h.letters(); !slices.ContainsFunc(mails, func(m mailer.Email) bool {
		return m.Subject == "tulips.de kann noch nicht zu uns umziehen" && strings.Contains(m.Text, "/panel/domains/"+h.customer+"/"+h.id.String())
	}) {
		t.Errorf("nobody tells them: %v", mails)
	}
	if h.paid() == 0 {
		h.charged(placed.GetInvoiceId())
	}
	_, err := h.s.cfg.Domains.StopOwnMove(h.ctx, &domainv1.StopOwnMoveRequest{CustomerId: h.customer, Id: h.id.String()})
	h.ok("stop", err)
	h.state("lost")
	if h.goesOn("domain") || h.refunded() != 890 {
		t.Errorf("%d cents came back", h.refunded())
	}
	if mails := h.letters(); !slices.ContainsFunc(mails, func(m mailer.Email) bool {
		return m.Subject == "tulips.de ist nicht zu uns umgezogen" && strings.Contains(m.Text, "Sie wollten tulips.de doch nicht zu uns umziehen.")
	}) {
		t.Errorf("nobody tells them: %v", mails)
	}
	if r := h.reads(placed.GetToken()).GetRegisters(); r.GetStep() != shopv1.DomainStep_DOMAIN_STEP_LOST {
		t.Errorf("at the end, the page has %v", r)
	}
}

// paid is how many bills were paid with what they keep.
func (h *both) paid() int64 {
	return h.count(`SELECT count(*) FROM payment_attempts a JOIN orders o ON o.invoice_id = a.invoice_id JOIN order_domains d ON d.order_id = o.id WHERE a.state = 'paid'`)
}

// TestWithdrawsFromAMove: the domain was theirs before, so it stays theirs, with us or on its way.
func TestWithdrawsFromAMove(t *testing.T) {
	t.Run("here", func(t *testing.T) {
		h, placed := bringsOne(t, "geheim")
		h.charged(placed.GetInvoiceId())
		h.days(5)
		h.letters()
		r := h.right("domain")
		// 360 of 365 days of €8.90.
		if !r.GetDomainStays() || r.GetDomainName() != "tulips.de" || r.GetBack().GetUnits() != 878 || r.GetKept().GetUnits() != 12 {
			t.Errorf("the panel has %v", r)
		}
		h.out("domain")
		h.days(3)
		h.state("active")
		if h.goesOn("domain") || h.registry() != registrar.StateActive || h.refunded() != 878 {
			t.Errorf("it goes on, or the registry has %q, or %d came back", h.registry(), h.refunded())
		}
		mails := h.letters()
		if !slices.ContainsFunc(mails, func(m mailer.Email) bool {
			return strings.Contains(m.Text, "Die Domain tulips.de bleibt Ihre") && strings.Contains(m.Text, "/panel/domains/"+h.customer+"/"+h.id.String()) && !strings.Contains(m.Text, "zurück an die Vergabestelle")
		}) {
			t.Errorf("they read %v", mails)
		}
		if p := h.page(); p.GetGoesBackAt() != nil || p.GetState() != domainv1.OwnDomainState_OWN_DOMAIN_STATE_THERE {
			t.Errorf("its page has %v", p)
		}
	})
	t.Run("on its way", func(t *testing.T) {
		h, placed := bringsOne(t, "geheim")
		h.charged(placed.GetInvoiceId())
		h.letters()
		if r := h.right("domain"); !r.GetDomainStays() || r.GetBack().GetUnits() != 890 || r.GetKept().GetUnits() != 0 {
			t.Errorf("the panel has %v", r)
		}
		h.out("domain")
		h.days(1)
		if mails := h.letters(); !slices.ContainsFunc(mails, func(m mailer.Email) bool {
			return strings.Contains(m.Text, "Die Domain tulips.de war auf dem Weg zu uns.")
		}) {
			t.Errorf("they read %v", mails)
		}
		h.days(5)
		h.state("active")
		if mails := h.letters(); !slices.ContainsFunc(mails, func(m mailer.Email) bool {
			return m.Subject == "tulips.de ist da" && strings.Contains(m.Text, "Ihr Vertrag dafür ist inzwischen zu Ende")
		}) {
			t.Errorf("once it is here, they read %v", mails)
		}
	})
}

// TestLooksAtAMove: what stands in the way is said in their language, and to them alone.
func TestLooksAtAMove(t *testing.T) {
	h := newShop(t)
	withHost(h)
	first := h.bought(h.small, "de", goodCard, anna(), 40)
	world, _ := withDomains(h)
	ctx, customer := h.owner(first, "anna@example.com")
	world.Set(func(w *registrartest.World) { w.Put("tulips.com", registrartest.Elsewhere{Code: "x"}) })
	look := func(ctx context.Context, name string) error {
		_, err := h.s.LookAtMove(ctx, &shopv1.LookAtMoveRequest{CustomerId: customer, Name: name})
		return err
	}
	h.ok("one that somebody has", look(ctx, "tulips.com"))
	h.code("a free one", look(ctx, "lilies.de"), connect.CodeFailedPrecondition, "lilies.de hat niemand")
	h.code("another ending", look(ctx, "tulips.org"), connect.CodeFailedPrecondition, "Domains mit dieser Endung gibt es hier nicht")
	h.code("no name", look(ctx, ""), connect.CodeFailedPrecondition, "gibt es hier nicht")
	price := h.finds(ctx, customer, "tulips.com").GetDomains()[0].GetPriceId()
	_, err := h.s.QuoteAgain(ctx, &shopv1.QuoteAgainRequest{CustomerId: customer, PriceId: price, Wish: &shopv1.DomainWish{Name: "tulips.com"}})
	h.code("without saying that it moves", err, connect.CodeFailedPrecondition, "tulips.com hat schon jemand")
	wish := &shopv1.DomainWish{Name: "tulips.com", Holder: holder(), NameServers: []string{"ns1.elsewhere.example", "ns2.elsewhere.example"}, Move: true}
	req, _ := h.wishes(ctx, customer, price, wish)
	_, err = h.s.OrderAgain(ctx, req)
	h.code("without the code", err, connect.CodeInvalidArgument, "geben Sie den Code ein")
	if n := h.count(`SELECT count(*) FROM orders WHERE again`) + h.count(`SELECT count(*) FROM order_domains`); n != 0 {
		t.Errorf("%d things are left", n)
	}
}
