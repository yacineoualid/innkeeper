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
	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/registrar/registrartest"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// both is an order of hosting and the domain tulips.de, by somebody new who paid with a card.
type both struct {
	*lost
	token string
}

func (h *both) contract(kind string) string {
	h.t.Helper()
	return h.one(`SELECT s.id FROM subscriptions s JOIN products p ON p.id = s.product_id WHERE p.kind = $1 ORDER BY s.started_at DESC LIMIT 1`, kind).String()
}

func (h *both) goesOn(kind string) bool {
	h.t.Helper()
	return h.count(`SELECT count(*) FROM subscriptions s JOIN products p ON p.id = s.product_id WHERE p.kind = $1 AND s.ended_at IS NULL`, kind) > 0
}

func (h *both) right(kind string) *billingv1.Right {
	h.t.Helper()
	all, sub := h.rights(h.token).GetRights(), h.contract(kind)
	i := slices.IndexFunc(all, func(r *billingv1.Right) bool { return r.GetSubscriptionId() == sub })
	if i < 0 {
		h.t.Fatalf("they cannot withdraw from their %s: %v", kind, all)
	}
	return all[i]
}

func (h *both) out(kind string) {
	h.t.Helper()
	_, err := h.billing.WithdrawFrom(h.ctx, &billingv1.WithdrawFromRequest{CustomerId: h.customer, SubscriptionId: h.contract(kind)})
	h.ok("withdraw from their "+kind, err)
}

func (h *both) page() *domainv1.OwnDomain {
	h.t.Helper()
	r, err := h.s.cfg.Domains.ReadOwnDomain(h.ctx, &domainv1.ReadOwnDomainRequest{CustomerId: h.customer, Id: h.id.String()})
	h.ok("read the page of the domain", err)
	return r.GetDomain()
}

// refunded is what went back to the card.
func (h *both) refunded() int64 {
	h.t.Helper()
	return h.count(`SELECT coalesce(sum(amount), 0)::bigint FROM gateway_refunds WHERE state = 'done'`)
}

// bothOf orders the two, and has some days go by. registered says whether the registry has the domain.
func bothOf(t *testing.T, days int, registered bool) *both {
	h := &both{lost: &lost{openShop: newShop(t)}}
	withHost(h.openShop)
	h.world, _ = withDomains(h.openShop)
	p, _ := h.asksFor("tulips.de", "", "en", anna())
	h.token = h.placesAll(p)
	h.pays(h.token, goodCard)
	h.finish(h.token)
	h.id = h.one(`SELECT id FROM domains`)
	if registered {
		h.registers()
		h.world.Set(func(w *registrartest.World) { w.Have("tulips.de").Proven = h.now })
	}
	h.ctx, h.customer = h.owner(h.token, "anna@example.com")
	h.pass(days)
	h.world.Pass(time.Duration(days) * 24 * time.Hour)
	h.mails()
	return h
}

func (h *both) registry() registrar.State {
	h.t.Helper()
	d, there := h.world.Copy("tulips.de")
	if !there {
		return ""
	}
	return d.State
}

// TestWithdrawsFromADomain: the domain that came with the hosting is a contract of its own. Whoever
// withdraws from it pays the days, and has one more to take it along. Then it goes back.
func TestWithdrawsFromADomain(t *testing.T) {
	h := bothOf(t, 3, true)
	if r := h.right("hosting"); r.GetKeepsDomain() != "tulips.de" || r.GetDomainName() != "" || r.GetProjectName() == "" {
		t.Errorf("of the hosting, the panel has %v", r)
	}
	// 362 of 365 days of €8.90.
	const back = 883
	if r := h.right("domain"); r.GetDomainName() != "tulips.de" || r.GetProjectName() != "" || r.GetBack().GetUnits() != back || r.GetKept().GetUnits() != 890-back || r.GetDomainTaken() || r.GetKeptForBack() {
		t.Errorf("of the domain, the panel has %v", r)
	}
	h.out("domain")
	if h.goesOn("domain") || !h.goesOn("hosting") || h.refunded() != back {
		t.Errorf("the hosting goes on: %t, and %d went back", h.goesOn("hosting"), h.refunded())
	}
	mails := h.mails()
	if len(mails) != 2 {
		t.Fatalf("they read %v", mails)
	}
	h.says(mails[1], "anna@example.com", "Your withdrawal is done: Domain tulips.de", "On 8 January 2027, 11:00, the domain tulips.de goes back to its registry.", "/panel/domains/"+h.customer+"/"+h.id.String(), "You get €8.83 back.", "€0.07 of what you paid is for the 3 days")
	h.goes()
	if d := h.page(); d.GetGoesBackAt() == nil || d.GetState() != domainv1.OwnDomainState_OWN_DOMAIN_STATE_THERE || h.registry() != registrar.StateActive {
		t.Errorf("within the day, they see %v", d)
	}
	h.days(1)
	h.state("ended")
	if d := h.page(); d.GetState() != domainv1.OwnDomainState_OWN_DOMAIN_STATE_WENT_BACK || d.GetLeftAt() == nil || h.registry() != registrar.StateEnded {
		t.Errorf("a day later, they see %v, and the registry has %q", d, h.registry())
	}
	if n := h.count(`SELECT count(*) FROM audit_events WHERE action = 'domain.went_back'`); n != 1 {
		t.Errorf("it is in the log %d times", n)
	}
	mails = h.mails()
	if len(mails) != 1 {
		t.Fatalf("they read %v", mails)
	}
	h.says(mails[0], "anna@example.com", "tulips.de is back with its registry", "You withdrew from tulips.de")
	if len(h.rights(h.token).GetRights()) != 1 {
		t.Error("they can withdraw from it once more")
	}
}

// TestTakesItAlong: whoever gets the code in time moves the domain, and it does not go back before.
// If they lock it again, they have another day.
func TestTakesItAlong(t *testing.T) {
	h := bothOf(t, 3, true)
	h.out("domain")
	h.goes()
	code := func() {
		h.t.Helper()
		_, err := h.s.cfg.Domains.ReadMovingCode(h.ctx, &domainv1.ReadMovingCodeRequest{CustomerId: h.customer, Id: h.id.String()})
		h.ok("get the code", err)
	}
	code()
	h.days(2)
	if d := h.page(); d.GetGoesBackAt() != nil || h.registry() != registrar.StateActive {
		t.Errorf("with the code, they see %v", d)
	}
	_, err := h.s.cfg.Domains.LockOwnDomain(h.ctx, &domainv1.LockOwnDomainRequest{CustomerId: h.customer, Id: h.id.String(), Locked: true})
	h.ok("lock it again", err)
	h.goes()
	if d := h.page(); d.GetGoesBackAt() == nil || d.GetGoesBackAt().AsTime().Sub(h.now) < 23*time.Hour {
		t.Errorf("locked again, they see %v", d)
	}
	code()
	h.world.Set(func(w *registrartest.World) { w.Leave("tulips.de") })
	h.now = h.now.Add(2 * time.Hour)
	h.goes()
	if d := h.page(); d.GetState() != domainv1.OwnDomainState_OWN_DOMAIN_STATE_LEFT {
		t.Errorf("once it is elsewhere, they see %v", d)
	}
}

// TestWithdrawsFromAll: whoever names the order withdraws from all of it. It is over a day later, and the
// domain goes back with it.
func TestWithdrawsFromAll(t *testing.T) {
	h := bothOf(t, 3, true)
	h.withdraws("order "+h.row(h.token).Number, "anna@example.com")
	mails := h.mails()
	if len(mails) != 2 {
		t.Fatalf("they read %v", mails)
	}
	h.says(mails[1], "anna@example.com", "Domain tulips.de", "the project ", "On 8 January 2027, 11:00, the domain tulips.de goes back to its registry.")
	h.pass(1)
	h.world.Pass(24 * time.Hour)
	h.look()
	if h.goesOn("hosting") || h.goesOn("domain") {
		t.Error("some of it goes on")
	}
	mails = h.mails()
	if len(mails) != 1 {
		t.Fatalf("they read %v", mails)
	}
	// 3 of 31 days of €6.50, and of 365 days of €8.90.
	h.says(mails[0], "anna@example.com", "The domain tulips.de goes back to its registry now.", "You get €23.70 back.", "€0.70 of what you paid is for the 3 days")
	h.goes()
	if h.registry() != registrar.StateEnded {
		t.Errorf("the registry has %q", h.registry())
	}
}

// TestWhichOfTheTwo: a name can be that of a domain, and of a site in the hosting.
func TestWhichOfTheTwo(t *testing.T) {
	for words, want := range map[string]string{
		"tulips.de": "", "Domain tulips.de": "domain", "die Domain www.tulips.de.": "domain", "Vertrag: Domain tulips.de": "domain", "Small hosting, tulips.de": "", "Hosting for the domain tulips.de": "", "small hosting": "hosting", "everything": "",
	} {
		h := bothOf(t, 3, true)
		h.exec(`INSERT INTO site_domains (site_id, name, created_at) SELECT id, 'tulips.de', now() FROM sites LIMIT 1 ON CONFLICT DO NOTHING`)
		h.withdraws(words, "anna@example.com")
		h.pass(1)
		h.look()
		got := ""
		for _, kind := range []string{"hosting", "domain"} {
			if !h.goesOn(kind) {
				got += kind
			}
		}
		if got != want || (want == "") != (len(h.todo()) == 1) {
			t.Errorf("%q ends %q, want %q, and the staff have %v", words, got, want, h.todo())
		}
	}
}

// TestWithdrawsBeforeItIsThere: nobody pays for a domain that was not registered yet, and it is not
// registered any more. If the registry is about it, it goes back as soon as it is there.
func TestWithdrawsBeforeItIsThere(t *testing.T) {
	for _, asked := range []bool{false, true} {
		h := bothOf(t, 0, false)
		h.ok("make the site", h.s.MakeSites(t.Context()))
		if asked {
			h.world.Set(func(w *registrartest.World) { w.Slow(true) })
			h.goes()
			h.state("asked")
		}
		h.pass(3)
		if r := h.right("domain"); r.GetBack().GetUnits() != 890 || r.GetKept() != nil || r.GetDomainName() != "" {
			t.Errorf("asked %t: the panel has %v", asked, r)
		}
		h.out("domain")
		if asked {
			h.goes()
			h.state("asked") // the registry is still about it
		}
		h.world.Set(func(w *registrartest.World) { w.Slow(false) })
		h.world.Pass(3 * 24 * time.Hour)
		h.goes()
		if !asked {
			h.state("lost")
			if n := h.world.Asked("register"); n != 0 {
				t.Errorf("it is registered %d times", n)
			}
			continue
		}
		h.days(1)
		h.now = h.now.Add(time.Hour)
		h.goes()
		h.state("ended")
		if h.registry() != registrar.StateEnded || h.refunded() != 890 {
			t.Errorf("the registry has %q, and %d went back", h.registry(), h.refunded())
		}
	}
}

// TestWithdrawsWhileUnsure: if the registrar did not answer, it may have the domain all the same. So it is
// looked for, for a while, and given back if it is there.
func TestWithdrawsWhileUnsure(t *testing.T) {
	for _, there := range []bool{true, false} {
		h := bothOf(t, 0, false)
		h.ok("make the site", h.s.MakeSites(t.Context()))
		var hidden registrartest.Domain
		for range 3 { // what comes before it, such as the holder, is a call of its own
			h.world.Set(func(w *registrartest.World) { w.Lose(1) })
			h.ok("register it", h.s.cfg.Domains.Tend(t.Context()))
			var there bool
			if hidden, there = h.world.Copy("tulips.de"); there {
				break
			}
			h.now = h.now.Add(11 * time.Minute)
		}
		if n := h.count(`SELECT count(*) FROM domains WHERE asked_at IS NOT NULL AND registered_at IS NULL`); n != 1 || hidden.Name == "" {
			t.Fatalf("the answer was not lost: %+v", hidden)
		}
		h.world.Set(func(w *registrartest.World) { w.Leave("tulips.de") })
		h.out("domain")
		h.now = h.now.Add(2 * time.Minute)
		h.goes()
		if n := h.count(`SELECT count(*) FROM domains WHERE state IN ('ordered', 'asked')`); n != 1 {
			t.Error("nobody looks for it any more")
		}
		if there {
			h.world.Set(func(w *registrartest.World) { w.Show(hidden) })
		}
		h.now = h.now.Add(20 * time.Minute)
		h.goes()
		if !there {
			h.state("lost")
			continue
		}
		h.now = h.now.Add(24 * time.Hour)
		h.goes()
		h.state("ended")
		if h.registry() != registrar.StateEnded {
			t.Errorf("the registry has %q", h.registry())
		}
	}
}

// TestNotTakenBack: a registry that does not take a domain back has it until its end. Nobody renews it.
func TestNotTakenBack(t *testing.T) {
	h := bothOf(t, 3, true)
	h.out("domain")
	h.mails()
	h.world.Set(func(w *registrartest.World) { w.Keeps(true) })
	h.days(1)
	h.state("active")
	mails := h.mails()
	if len(mails) != 1 {
		t.Fatalf("they read %v", mails)
	}
	h.says(mails[0], "anna@example.com", "tulips.de stays registered until", "You owe nothing more for it.")
	if d := h.page(); d.GetGoesBackAt() != nil || d.GetRenewal() != domainv1.DomainRenewal_DOMAIN_RENEWAL_ENDS {
		t.Errorf("they see %v", d)
	}
	h.days(30)
	if n := len(h.mails()); n != 0 || h.registry() != registrar.StateActive {
		t.Errorf("a month later, there are %d emails, and the registry has %q", n, h.registry())
	}
}

// TestWithdrawsFromBack: getting a domain back is done once it is there, and has a price of its own. The
// order says so.
func TestWithdrawsFromBack(t *testing.T) {
	early := &both{lost: outOf(t, 5)}
	placed := early.orders()
	early.token = placed.GetToken()
	early.charged(placed.GetInvoiceId())
	early.now = early.now.Add(time.Hour)
	early.goes()
	early.days(2)
	if r := early.right("domain"); r.GetKeptForBack() || r.GetKept().GetUnits() == 0 || r.GetKept().GetUnits() > 20 {
		t.Errorf("for the price of a year, the panel has %v", r)
	}
	for _, there := range []bool{true, false} {
		l := outOf(t, 45)
		req, _, err := l.quote()
		l.ok("ask what it costs", err)
		if i := slices.IndexFunc(req.GetConsents(), func(c *shopv1.Consent) bool {
			return c.GetKind() == shopv1.ConsentKind_CONSENT_KIND_BEGIN
		}); i < 0 || !strings.HasSuffix(req.GetConsents()[i].GetText(), "If I withdraw, I pay for the time until then, and for getting the domain back once that is done.") {
			t.Errorf("they agree to %v", req.GetConsents())
		}
		placed, err := l.s.OrderAgain(l.ctx, req)
		l.ok("order it", err)
		h := &both{lost: l, token: placed.GetToken()}
		if there {
			h.charged(placed.GetInvoiceId())
			h.now = h.now.Add(time.Hour)
			h.goes()
			h.state("active")
		}
		h.mails()
		h.days(2)
		r := h.right("domain")
		if there && (!r.GetKeptForBack() || r.GetKept().GetUnits() < 9900 || r.GetBack().GetUnits()+r.GetKept().GetUnits() != 11590 || r.GetDomainName() != "tulips.com") {
			t.Errorf("once it is there, the panel has %v", r)
		}
		if !there && (r.GetKept() != nil || r.GetKeptForBack() || r.GetDomainName() != "") {
			t.Errorf("as long as it is not, the panel has %v", r)
		}
		h.out("domain")
		if n := h.count(`SELECT coalesce(sum(amount), 0) FROM ledger_entries WHERE account = 'receivable'`); n != 0 {
			t.Errorf("%d are owed", n)
		}
		mails := h.mails()
		if there {
			h.says(mails[len(mails)-1], "anna@example.com", "is for getting the domain back, and for the 2 days on which you had it")
			continue
		}
		h.goes()
		h.state("out")
		if d := h.page(); d.GetComesBack() || d.GetBillId() != "" {
			t.Errorf("they see %v", d)
		}
	}
}

// TestStolenDomain: a domain that was paid with a stolen card goes back at once, and nobody gets its code.
func TestStolenDomain(t *testing.T) {
	h := bothOf(t, 3, true)
	_, err := h.s.cfg.Domains.ReadMovingCode(h.ctx, &domainv1.ReadMovingCodeRequest{CustomerId: h.customer, Id: h.id.String()})
	h.ok("get the code", err)
	h.letters()
	h.world.Set(func(w *registrartest.World) { w.Down(true) })
	h.ok("end it", h.st.Tx(t.Context(), func(q *db.Queries) error {
		return q.DomainGoesBack(t.Context(), db.DomainGoesBackParams{SubscriptionID: uuid.MustParse(h.contract("domain")), At: h.now, Why: "stolen", Now: h.now})
	}))
	h.world.Set(func(w *registrartest.World) { w.Down(false) })
	_, err = h.s.cfg.Domains.ReadMovingCode(h.ctx, &domainv1.ReadMovingCodeRequest{CustomerId: h.customer, Id: h.id.String()})
	h.code("the code", err, connect.CodeFailedPrecondition, "goes back to its registry")
	h.goes()
	h.state("ended")
	if h.registry() != registrar.StateEnded || len(h.mails()) != 0 {
		t.Errorf("the registry has %q", h.registry())
	}
}
