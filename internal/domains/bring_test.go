// SPDX-License-Identifier: AGPL-3.0-only

package domains

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/registrar/registrartest"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const theCode = "sEcr3t-c0de"

// oldEnd is until when the domains were registered that move here.
var oldEnd = time.Date(2027, 6, 30, 0, 0, 0, 0, time.UTC)

func oldRecords() []*hostingv1.Record {
	return []*hostingv1.Record{
		{Name: "@", Type: "A", Ttl: 300, Data: "203.0.113.5"},
		{Name: "www", Type: "CNAME", Ttl: 300, Data: "old.example."},
		{Name: "@", Type: "MX", Ttl: 300, Data: "10 mail.old.example."},
		{Name: "blog", Type: "A", Ttl: 300, Data: "203.0.113.6"},
	}
}

func (b buyer) brings(name string) Wish {
	w := b.wish(name)
	w.Code, w.Records = theCode, oldRecords()
	return w
}

// elsewhere has somebody have a domain with another registrar.
func (h *harness) elsewhere(name string, e registrartest.Elsewhere) {
	if e.Code == "" {
		e.Code = theCode
	}
	if e.Ends.IsZero() {
		e.Ends = oldEnd
	}
	h.at(name).Set(func(w *registrartest.World) { w.Put(name, e) })
}

// bringing is having for a domain that is not here yet.
func (h *harness) bringing(b buyer, w Wish) *having {
	h.t.Helper()
	user := h.id(`INSERT INTO users (email, name, webauthn_handle) VALUES ('anna@tulips.example', 'Anna', 'b') RETURNING id`)
	out := &having{harness: h, buyer: b, ctx: auth.WithPrincipal(h.t.Context(), &auth.Principal{UserID: user, Name: "Anna"}), id: h.orders(b, w), name: w.Name}
	h.tend()
	return out
}

func (h *having) again(code string) (*domainv1.OwnDomain, error) {
	r, err := h.s.MoveOwnDomainAgain(h.ctx, &domainv1.MoveOwnDomainAgainRequest{CustomerId: h.customer.String(), Id: h.id.String(), Code: code})
	return r.GetDomain(), err
}

func (h *having) stops() error {
	_, err := h.s.StopOwnMove(h.ctx, &domainv1.StopOwnMoveRequest{CustomerId: h.customer.String(), Id: h.id.String()})
	return err
}

// codes is how many codes there are in the database.
func (h *harness) codes() int64 {
	h.t.Helper()
	return h.number(`SELECT (SELECT count(*) FROM domains WHERE code_sealed IS NOT NULL) + (SELECT count(*) FROM order_domains WHERE code_sealed IS NOT NULL)`)
}

// TestMovesHere: its DNS is here before it is, with what it had, and nobody hears of anything until it
// has arrived. What was left of its year goes on.
func TestMovesHere(t *testing.T) {
	for _, name := range []string{"tulips.de", "tulips.com"} {
		t.Run(name, func(t *testing.T) {
			h, b := begin(t)
			old := []string{"ns1.old.example", "ns2.old.example"}
			h.elsewhere(name, registrartest.Elsewhere{NameServers: old})
			h.host.ready = false
			o := h.bringing(b, b.brings(name))
			if n := h.at(name).Asked("move"); n != 0 || len(h.host.zones) != 1 {
				t.Errorf("the registrar was asked %d times before its DNS was there: %v", n, h.host.zones)
			}
			// Until it is here, visitors get to where the site was.
			if r := h.host.brought[name]; strings.Count(r, `"data"`) != 4 || !strings.Contains(r, "203.0.113.5") || !strings.Contains(r, "mail.old.example.") || len(h.host.tookOver) != 0 {
				t.Errorf("the records are %s", r)
			}
			if n := h.codes(); n != 1 {
				t.Errorf("there are %d codes", n)
			}
			if n := h.number(`SELECT count(*) FROM domains WHERE position($1::bytea in code_sealed) > 0`, []byte(theCode)); n != 0 {
				t.Error("anybody can read the code in the database")
			}
			h.host.ready = true
			h.pass(zoneLook)
			h.tend()
			d := h.domain(o.id)
			if d.State != stateAsked || d.Waits != "registry" || d.Problem != "" || d.NextAt == nil {
				t.Errorf("on its way: %+v", d)
			}
			if m := o.read().GetDomain(); m.GetState() != domainv1.OwnDomainState_OWN_DOMAIN_STATE_COMING || !m.GetMove().GetOnItsWay() || m.GetMove().GetNeeds() != 0 || m.GetMove().GetWaitsForHolder() || m.GetLate() {
				t.Errorf("its page says %v", m)
			}
			if s := h.step(o.id); s.Step != StepRegistry || !s.Brought || s.Needs || s.Late || s.ID != o.id || s.Customer != b.customer {
				t.Errorf("the order's page says %+v", s)
			}
			_, err := o.again(theCode)
			o.refused("again while it is on its way", err, connect.CodeFailedPrecondition, "nothing to do")
			o.refused("staying while it is on its way", o.stops(), connect.CodeFailedPrecondition, "nothing to do")

			// Hours later, the staff do not hear that somebody waits.
			h.pass(3 * 24 * time.Hour)
			h.tend()
			if len(h.staff) != 0 || len(h.letters) != 0 || h.at(name).Asked("move") > 1 {
				t.Errorf("after three days: staff %q, letters %q, asked %d times", h.staff, h.letters, h.at(name).Asked("move"))
			}
			h.pass(2 * 24 * time.Hour)
			h.tend()
			d = h.domain(o.id)
			if d.State != stateActive || d.ReadyAt == nil || d.LeadSince != nil || d.CodeSealed != nil || d.Records != nil || d.Waits != "" || !d.Locked {
				t.Errorf("here: %+v", d)
			}
			got, _ := h.at(name).Copy(name)
			if !slices.Equal(got.NameServers, []string{"ns1.ada.example", "ns2.ada.example"}) || got.Itself || got.Holder.LastName != "Müller" {
				t.Errorf("the registry has %+v", got)
			}
			if n := h.codes(); n != 0 {
				t.Errorf("%d codes are left", n)
			}
			// Openprovider wants to hear of a renewal some days before.
			ends := d.EndsAt.UTC()
			if ends.Year() != 2028 || ends.Month() != time.June || ends.Day() < 27 {
				t.Errorf("it ends on %v", ends)
			}
			if h.host.claimed[name] != b.customer || !slices.Equal(h.host.sites, []string{name}) {
				t.Errorf("claimed: %v, sites: %v", h.host.claimed, h.host.sites)
			}
			if !slices.Equal(h.host.tookOver, []string{h.host.brought[name]}) {
				t.Errorf("the site took over %q", h.host.tookOver)
			}
			o.says(name+" is here", "registered until", "June 2028", "/panel/projects/"+b.project.String()+"/domains")
		})
	}
}

// TestBroughtYear: what was left of the year is not billed again.
func TestBroughtYear(t *testing.T) {
	h, b := begin(t)
	h.elsewhere("tulips.com", registrartest.Elsewhere{})
	o := h.bringing(b, b.brings("tulips.com"))
	sub := h.domain(o.id).SubscriptionID
	h.exec(`UPDATE subscriptions SET fresh = false, anchor = 4, billed_to = '2028-01-03' WHERE id = $1`, sub)
	h.pass(5 * 24 * time.Hour)
	h.tend()
	if n := h.number(`SELECT count(*) FROM subscriptions WHERE id = $1 AND billed_to = '2028-06-29' AND anchor = 30`, sub); n != 1 {
		s, _ := h.st.Queries().GetSubscription(t.Context(), sub)
		t.Errorf("it is billed to %v, from day %v", s.BilledTo, s.Anchor)
	}
	// Never back: a registry may say that it ends earlier than it is paid.
	h.ok(h.st.Queries().BroughtYear(t.Context(), db.BroughtYearParams{ID: sub, Last: time.Date(2027, 5, 1, 0, 0, 0, 0, time.UTC), Anchor: 2}))
	if n := h.number(`SELECT count(*) FROM subscriptions WHERE id = $1 AND billed_to = '2028-06-29' AND anchor = 30`, sub); n != 1 {
		t.Error("it is billed for less than they paid")
	}
}

// TestStaysWhereItLeads: with its own name servers, nothing is made here, and its DNS may be signed.
func TestStaysWhereItLeads(t *testing.T) {
	h, b := begin(t)
	h.host.signed, h.host.blind = true, true // nobody has to know
	h.elsewhere("tulips.com", registrartest.Elsewhere{})
	o := h.bringing(b, Wish{Name: "tulips.com", Holder: anna(), Code: "  " + theCode + "\n", NameServers: []string{"ns1.old.example", "ns2.old.example"}})
	h.pass(5 * 24 * time.Hour)
	h.tend()
	d := h.domain(o.id)
	if got, _ := h.opensrs.World.Copy("tulips.com"); d.ReadyAt == nil || d.LeadSince != nil || len(h.host.zones) != 0 || !slices.Equal(got.NameServers, []string{"ns1.old.example", "ns2.old.example"}) {
		t.Errorf("it is %+v, and the registry has %+v", d, got)
	}
	o.says("tulips.com is here", "ns1.old.example, ns2.old.example", "/panel/domains")
}

// TestNeedsThem: a wrong code, a lock and a no of the old registrar are the customer's to mend, and
// they can try as often as they like for 30 days.
func TestNeedsThem(t *testing.T) {
	for _, name := range []string{"tulips.de", "tulips.com"} {
		t.Run(name, func(t *testing.T) {
			h, b := begin(t)
			h.elsewhere(name, registrartest.Elsewhere{Code: "another"})
			o := h.bringing(b, b.brings(name))
			needs := func(what string, want domainv1.MoveNeeds, why string) {
				t.Helper()
				m := o.read().GetDomain().GetMove()
				if m.GetNeeds() != want || m.GetWhy() != why || m.GetOnItsWay() || !m.GetUntil().AsTime().Equal(h.domain(o.id).BeganAt.Add(moveHereFor)) {
					t.Errorf("%s: its page says %v", what, m)
				}
				if s := h.step(o.id); !s.Needs || s.Late {
					t.Errorf("%s: the order's page says %+v", what, s)
				}
				sold, err := h.s.ListSoldDomains(h.ctx, &domainv1.ListSoldDomainsRequest{})
				h.ok(err)
				if s := sold.GetDomains()[0]; s.GetMove().GetNeeds() != want || s.GetStuck() || len(h.staff) != 0 {
					t.Errorf("%s: the staff have %v, and hear %q", what, s, h.staff)
				}
			}
			page := "/panel/domains/" + b.customer.String() + "/" + o.id.String()
			needs("a wrong code", domainv1.MoveNeeds_MOVE_NEEDS_CODE, "")
			o.says(name+" cannot move to us yet", "does not take the code", page, "Until 3 February 2027")
			asked := h.at(name).Asked("move")
			h.pass(24 * time.Hour)
			h.tend()
			if n := h.at(name).Asked("move"); n != asked || len(h.letters) != 0 {
				t.Errorf("it is tried again by itself: %d times, letters %q", n-asked, h.letters)
			}
			for _, code := range []string{"", "two words", strings.Repeat("x", 101)} {
				_, err := o.again(code)
				o.refused("the code "+code, err, connect.CodeInvalidArgument, "enter the code")
			}

			// The right one, and the domain is locked.
			h.elsewhere(name, registrartest.Elsewhere{Code: "right", Locked: true})
			m, err := o.again(" right ")
			h.ok(err)
			if m.GetMove().GetNeeds() != 0 {
				t.Errorf("tried again: %v", m)
			}
			h.tend()
			needs("a lock", domainv1.MoveNeeds_MOVE_NEEDS_UNLOCK, "")
			o.says(name+" cannot move to us yet", "It is locked at its present provider, or too young", page)
			_, err = o.again("two words")
			o.refused("a code that is none", err, connect.CodeInvalidArgument, "enter the code")

			// Without the lock, the old registrar says no.
			h.elsewhere(name, registrartest.Elsewhere{Code: "right"})
			_, err = o.again("")
			h.ok(err)
			h.tend()
			if m := o.read().GetDomain().GetMove(); !m.GetOnItsWay() {
				t.Errorf("on its way: %v", m)
			}
			h.at(name).Set(func(w *registrartest.World) { w.Stay(name, "Owner declined.") })
			h.pass(askRarely)
			h.tend()
			why := ""
			if name == "tulips.com" {
				why = "Owner declined" // Openprovider does not say why
			}
			needs("a no", domainv1.MoveNeeds_MOVE_NEEDS_AGAIN, why)
			o.says(name+" cannot move to us yet", "not let it go", page)

			_, err = o.again("")
			h.ok(err)
			h.tend()
			h.pass(5 * 24 * time.Hour)
			h.tend()
			if d := h.domain(o.id); d.ReadyAt == nil || d.Needs != "" || d.NeedsWhy != "" {
				t.Errorf("at last: %+v", d)
			}
			o.says(name + " is here")
			if a, s := o.inLog("domain.move_again"), o.inLog("domain.move_stopped"); a != 3 || s != 3 {
				t.Errorf("the log has %d times again, and %d times stopped", a, s)
			}
		})
	}
}

// TestDoesNotMove: after 30 days, or if they do not want it any more, the money goes back, and what was
// made for it goes.
func TestDoesNotMove(t *testing.T) {
	begins := func(t *testing.T) *having {
		h, b := begin(t)
		h.elsewhere("tulips.com", registrartest.Elsewhere{Code: "another"})
		o := h.bringing(b, b.brings("tulips.com"))
		h.letters = nil
		return o
	}
	over := func(o *having) {
		o.t.Helper()
		d := o.domain(o.id)
		if d.State != stateLost || d.Needs != "" || o.codes() != 0 || d.Records != nil || o.host.dropped != 1 || len(o.sent) != 1 || o.undone[d.SubscriptionID] != "The domain tulips.com did not move to us." {
			o.t.Errorf("it is over: %+v, %d zones dropped, sent %v, because %q", d, o.host.dropped, o.sent, o.undone)
		}
		if o.inLog("domain.lost") != 1 || len(o.staff) != 0 {
			o.t.Errorf("the staff hear %q", o.staff)
		}
	}
	t.Run("in time", func(t *testing.T) {
		o := begins(t)
		o.pass(moveHereFor - time.Second)
		o.tend()
		if d := o.domain(o.id); d.State != stateOrdered {
			t.Fatalf("a second before: %+v", d)
		}
		o.pass(time.Second)
		o.tend()
		over(o)
		o.says("tulips.com did not move to us", "did not come here within 30 days", "with its present provider as before", "What you paid for it goes back")
	})
	t.Run("they do not want it", func(t *testing.T) {
		o := begins(t)
		h, b := o.harness, o.buyer
		h.ok(o.stops())
		over(o)
		o.says("tulips.com did not move to us", "You did not want to go on", "with its present provider as before")
		_, err := o.again("x")
		o.refused("again", err, connect.CodeNotFound, "no domain")
		// And they can order it once more.
		_, err = h.wants(b, b.brings("tulips.com"))
		h.ok(err)
	})
	t.Run("the registrar has it after all", func(t *testing.T) {
		o := begins(t)
		o.opensrs.World.Set(func(w *registrartest.World) {
			w.Show(registrartest.Domain{Name: "tulips.com", State: registrar.StateActive, Ends: oldEnd.AddDate(1, 0, 0)})
		})
		if err := o.stops(); connect.CodeOf(err) != connect.CodeFailedPrecondition || o.domain(o.id).State != stateOrdered {
			t.Errorf("it is given up although it is here: %v", err)
		}
	})
}

// TestMoveUnsure: an answer that is lost costs nobody anything twice, and money that is missing is the
// staff's to mend.
func TestMoveUnsure(t *testing.T) {
	h, b := begin(t)
	h.elsewhere("tulips.com", registrartest.Elsewhere{})
	h.opensrs.World.Set(func(w *registrartest.World) { w.SetBalance(100) })
	o := h.bringing(b, b.brings("tulips.com"))
	if d := h.domain(o.id); d.State != stateOrdered || !d.Stuck || !strings.Contains(d.Problem, "not enough money") || len(h.staff) != 1 || len(h.letters) != 0 {
		t.Errorf("without money: %+v, staff %q, letters %q", d, h.staff, h.letters)
	}
	h.opensrs.World.Set(func(w *registrartest.World) { w.SetBalance(100_00) })
	before := h.opensrs.World.Balance()
	for range 20 {
		h.pass(askLater)
		h.opensrs.World.Set(func(w *registrartest.World) { w.Lose(1) })
		h.ok(h.s.Tend(t.Context()))
	}
	h.opensrs.World.Set(func(w *registrartest.World) { w.Lose(0) })
	h.pass(askRarely)
	h.tend()
	if paid := before - h.opensrs.World.Balance(); paid != 9_77 {
		t.Errorf("it cost %d cents", paid)
	}
	h.pass(5 * 24 * time.Hour)
	h.tend()
	if d := h.domain(o.id); d.State != stateActive {
		t.Errorf("at last: %+v", d)
	}
}

// TestMoveWithoutAnAnswer: it may be on its way although the registrar does not show it yet. So it is
// not asked, and paid, a second time at once.
func TestMoveWithoutAnAnswer(t *testing.T) {
	h, b := begin(t)
	h.elsewhere("tulips.com", registrartest.Elsewhere{Code: "another"})
	o := h.bringing(b, b.brings("tulips.com"))
	h.exec(`UPDATE domains SET state = 'asked', asked_at = $2, needs = '', needs_why = '', next_at = $2 WHERE id = $1`, o.id, h.now)
	asked := h.opensrs.World.Asked("move")
	h.pass(unsureFor - time.Second)
	h.tend()
	if n := h.opensrs.World.Asked("move"); n != asked || h.domain(o.id).Needs != "" {
		t.Errorf("it is asked %d times more, too early", n-asked)
	}
	h.pass(askSoon)
	h.tend()
	if n := h.opensrs.World.Asked("move"); n != asked+1 || h.domain(o.id).Needs != needsCode {
		t.Errorf("it is asked %d times more: %+v", n-asked, h.domain(o.id))
	}
}

// TestMayMove: what is said before anybody pays.
func TestMayMove(t *testing.T) {
	h, b := begin(t)
	h.elsewhere("tulips.com", registrartest.Elsewhere{})
	h.elsewhere("tulips.eu", registrartest.Elsewhere{})
	h.opensrs.World.Set(func(w *registrartest.World) { w.Premium("roses.com") })
	look := func(name string) (Movable, error) {
		return h.s.LookAtMove(t.Context(), h.st.Queries(), h.first(), b.customer, false, name, func() error { return nil })
	}
	m, err := look("tulips.com")
	h.ok(err)
	if !m.Brought || m.Sold.Ending.Name != "com" || !slices.Equal(m.Servers, h.host.servers) || m.Here || m.Signed {
		t.Errorf("tulips.com: %+v", m)
	}
	h.host.signed, h.host.here = true, true
	h.host.has = &b.project
	if m, err = look("tulips.com"); err != nil || !m.Here || !m.Signed || m.Project == nil || *m.Project != b.project {
		t.Errorf("signed here: %+v, %v", m, err)
	}
	h.ok(errOf(h.wants(b, b.brings("tulips.com")))) // it leads here already
	h.host.here = false
	h.isFault("a signed one", errOf(h.wants(b, b.brings("tulips.com"))), Signed, "")
	h.host.signed, h.host.blind = false, true
	h.isFault("nobody says", errOf(look("tulips.com")), NobodyKnows, "")
	h.isFault("nobody says, and it is ordered", errOf(h.wants(b, b.brings("tulips.com"))), NobodyKnows, "")
	h.host.blind = false

	h.isFault("a free one", errOf(look("lilies.com")), NobodyHasIt, "")
	h.isFault("a dear one", errOf(look("roses.com")), NobodyHasIt, "")
	h.isFault("no name", errOf(look("-.com")), NotAName, "")
	h.isFault("another ending", errOf(look("tulips.org")), NotSold, "")
	h.exec(`UPDATE domain_endings SET moves_by_code = false WHERE name = 'eu'`)
	h.isFault("an ending without codes", errOf(look("tulips.eu")), NotMovable, "")
	h.exec(`UPDATE domain_endings SET moves_by_code = true WHERE name = 'eu'`)

	for what, change := range map[string]func(w *Wish){
		"no code": func(w *Wish) { w.Code = " " }, "a code of two words": func(w *Wish) { w.Code = "two words" },
	} {
		w := b.brings("tulips.com")
		change(&w)
		got, err := h.s.Want(t.Context(), h.st.Queries(), h.first(), false, w.Name, true, func() error { return nil })
		h.ok(err)
		h.isFault(what, errOf(h.s.Check(t.Context(), h.st.Queries(), b.customer, w, got, "en")), NoCode, "")
	}
	w := b.brings("tulips.com")
	w.Records = []*hostingv1.Record{{Name: "@", Type: "A", Ttl: 300, Data: "here"}}
	var f *OrderError
	if _, err := h.wants(b, w); !errors.As(err, &f) || f.Kind != NoPlace || f.Text == "" {
		t.Errorf("a record that is none: %v", err)
	}
	w = b.brings("tulips.com")
	w.Project = ""
	h.isFault("nowhere", errOf(h.wants(b, w)), NoTarget, "")
	h.host.no = "this project is suspended"
	if _, err := h.wants(b, b.brings("tulips.com")); !errors.As(err, &f) || f.Kind != NoPlace || f.Text != "this project is suspended" {
		t.Errorf("a suspended project: %v", err)
	}
	h.host.no, h.host.notHere = "", "this domain leads here already"
	if _, err := h.wants(b, b.brings("tulips.com")); !errors.As(err, &f) || f.Kind != NoPlace || f.Text != "this domain leads here already" {
		t.Errorf("one that leads here, and not to them: %v", err)
	}
	h.ok(errOf(h.wants(b, b.wish("violets.com")))) // that is about those that somebody has
	h.host.notHere = ""

	// Once somebody has it moved here, nobody else can.
	h.orders(b, b.brings("tulips.com"))
	h.isFault("one that moves here", errOf(look("tulips.com")), IsHere, "")
	for _, language := range []string{"en", "de"} {
		for k := NobodyHasIt; k <= Signed; k++ {
			if err := Say(language, "tulips.com", fault(k)); strings.Contains(err.Error(), "%!") || len(err.Error()) < 20 {
				t.Errorf("fault %d in %s: %v", k, language, err)
			}
		}
	}
}

// TestMovedStaysTheirs: it was theirs before. So it does not go back to its registry if they withdraw,
// and nobody takes one along that a stolen card paid.
func TestMovedStaysTheirs(t *testing.T) {
	for _, why := range []string{"withdrawn", goesBackStolen} {
		t.Run(why, func(t *testing.T) {
			h, b := begin(t)
			h.elsewhere("tulips.com", registrartest.Elsewhere{})
			o := h.bringing(b, b.brings("tulips.com"))
			h.pass(5 * 24 * time.Hour)
			h.tend()
			h.letters = nil
			sub := h.domain(o.id).SubscriptionID
			h.ok(h.st.Queries().EndSubscription(t.Context(), db.EndSubscriptionParams{ID: sub, Now: h.now}))
			h.ok(h.st.Queries().DomainGoesBack(t.Context(), db.DomainGoesBackParams{SubscriptionID: sub, At: h.now, Why: why, Now: h.now}))
			h.tend()
			h.pass(48 * time.Hour)
			h.tend()
			if d := h.domain(o.id); d.State != stateActive || d.GoesBackAt != nil {
				t.Errorf("it is %+v", d)
			}
			if _, there := h.opensrs.World.Copy("tulips.com"); !there || len(h.letters) != 0 {
				t.Errorf("it is gone; letters %q", h.letters)
			}
			_, err := h.s.ReadMovingCode(o.ctx, &domainv1.ReadMovingCodeRequest{CustomerId: b.customer.String(), Id: o.id.String()})
			if why == goesBackStolen {
				o.refused("the code", err, connect.CodeFailedPrecondition, "Ask your host")
				return
			}
			h.ok(err)
		})
	}
}

// TestArrivesTooLate: their contract ended while it was on its way.
func TestArrivesTooLate(t *testing.T) {
	h, b := begin(t)
	old := []string{"ns1.old.example", "ns2.old.example"}
	h.elsewhere("tulips.com", registrartest.Elsewhere{NameServers: old})
	o := h.bringing(b, b.brings("tulips.com"))
	h.ok(h.st.Queries().EndSubscription(t.Context(), db.EndSubscriptionParams{ID: h.domain(o.id).SubscriptionID, Now: h.now}))
	h.pass(time.Hour)
	h.tend()
	if d := h.domain(o.id); d.State != stateAsked {
		t.Fatalf("on its way: %+v", d)
	}
	h.pass(5 * 24 * time.Hour)
	h.tend()
	d := h.domain(o.id)
	if d.State != stateActive || d.LeadSince != nil || d.CodeSealed != nil || len(h.host.sites) != 0 {
		t.Errorf("here: %+v, sites %v", d, h.host.sites)
	}
	if got, _ := h.opensrs.World.Copy("tulips.com"); !slices.Equal(got.NameServers, old) {
		t.Errorf("it is led elsewhere, without a contract: %v", got.NameServers)
	}
	o.says("tulips.com is here", "30 June 2028", "Your contract for it is over", "/panel/domains")
}

// TestCodesAreForgotten: those of orders that came to nothing.
func TestCodesAreForgotten(t *testing.T) {
	h, b := begin(t)
	h.elsewhere("tulips.com", registrartest.Elsewhere{})
	got, err := h.wants(b, b.brings("tulips.com"))
	h.ok(err)
	price := h.id(`SELECT id FROM product_prices WHERE product_id = $1 AND period = 'year' AND ended_at IS NULL`, got.Sold.Product.ID)
	order := h.id(`INSERT INTO orders (seller_id, number, customer_id, again, product_id, price_id, buyer, language, currency, gross, facts, agreed, real, created_at, looked_at, accepted_at, state)
		VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'a', $1, true, $2, $3, '{}', 'en', 'EUR', 1690, '{}', '[]', true, $4, $4, $4, 'waiting') RETURNING id`, b.customer, got.Sold.Product.ID, price, h.now)
	h.ok(h.s.tx(t.Context(), func(_ pgx.Tx, q *db.Queries) error { return h.s.Keep(t.Context(), q, order, price, got) }))
	look := func(when string, want int64) {
		t.Helper()
		h.pass(compareEvery)
		h.ok(h.s.Tend(t.Context()))
		if n := h.codes(); n != want {
			t.Errorf("%s: %d codes", when, n)
		}
	}
	look("while it waits for the money", 1)
	h.ok(h.st.Queries().LapseOrder(t.Context(), db.LapseOrderParams{ID: order, Now: h.now}))
	look("once nobody pays it", 0)

	// Somebody was faster: the second one pays for nothing, and reads that it did not move.
	o := h.bringing(b, b.brings("tulips.com"))
	sub := h.id(`INSERT INTO subscriptions (customer_id, product_id, price_id, started_at) VALUES ($1, $2, $3, $4) RETURNING id`, b.customer, got.Sold.Product.ID, price, h.now)
	second := h.id(`INSERT INTO orders (seller_id, number, customer_id, again, product_id, price_id, buyer, language, currency, gross, facts, agreed, real, created_at, looked_at, accepted_at, state)
		VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'b', $1, true, $2, $3, '{}', 'en', 'EUR', 1690, '{}', '[]', true, $4, $4, $4, 'waiting') RETURNING id`, b.customer, got.Sold.Product.ID, price, h.now)
	starts := func(order uuid.UUID, paid bool) error {
		return h.s.tx(t.Context(), func(_ pgx.Tx, q *db.Queries) error {
			if err := h.s.Keep(t.Context(), q, order, price, got); err != nil {
				return err
			}
			return h.s.Start(t.Context(), q, order, b.customer, sub, paid, h.now)
		})
	}
	h.isFault("a second one that is not paid", starts(second, false), IsHere, "")
	h.letters = nil
	h.ok(starts(second, true))
	h.pass(askSoon)
	h.tend()
	o.says("tulips.com did not move to us", "We are sorry: tulips.com could not be moved to us.", "What you paid for it goes back")
	if h.domain(o.id).State != stateAsked {
		t.Error("the first one does not move any more")
	}
}
