// SPDX-License-Identifier: AGPL-3.0-only

package oldbilling

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	oldbillingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/oldbilling/v1"
	"github.com/yacineoualid/innkeeper/internal/inside"
	"github.com/yacineoualid/innkeeper/internal/migrate/whmcstest"
	"github.com/yacineoualid/innkeeper/internal/secrets"
)

func TestAddress(t *testing.T) {
	for in, want := range map[string]string{
		"https://billing.example.com":                       "https://billing.example.com",
		" https://Example.com/whmcs/ ":                      "https://Example.com/whmcs",
		"https://example.com/whmcs/includes/api.php":        "https://example.com/whmcs",
		"https://example.com/whmcs/clientarea.php?action=x": "https://example.com/whmcs",
		"https://example.com:8443/index.php#top":            "https://example.com:8443",
		"http://example.com":                                "",
		"https://":                                          "",
		"example.com":                                       "",
		"https://ada:secret@example.com":                    "",
		"https://example.com/a b":                           "",
		"https://example.com/" + strings.Repeat("a", 500):   "",
	} {
		got, err := address(in)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q, %v", in, got, err)
		}
	}
}

// program is a made-up WHMCS that can fall ill.
type program struct {
	*httptest.Server
	mu    sync.Mutex
	tired int // how often it does not answer from now on
	asked int
	then  func(n int) // before each answer
	other string      // where it sends whoever asks
}

// has sets how often it does not answer, and what happens before each answer.
func (p *program) has(tired int, then func(n int)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tired, p.then = tired, then
}

func (p *program) times() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.asked
}

func (h *harness) program(host *whmcstest.Host) *program {
	h.t.Helper()
	p := &program{}
	all := host.Interface("id", "very-secret")
	p.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.asked++
		n, tired, then := p.asked, p.tired > 0, p.then
		if tired {
			p.tired--
		}
		p.mu.Unlock()
		if p.other != "" {
			http.Redirect(w, r, p.other+r.URL.Path, http.StatusTemporaryRedirect)
			return
		}
		if tired {
			http.Error(w, "tired", http.StatusServiceUnavailable)
			return
		}
		if then != nil {
			then(n)
		}
		all.ServeHTTP(w, r)
	}))
	h.t.Cleanup(p.Close)
	keyring, _, err := secrets.LoadOrCreate(h.dir + ".key")
	h.ok("a key", err)
	h.s.cfg.Keyring, h.s.cfg.Pause = keyring, time.Millisecond
	h.s.cfg.Trust = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: p.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs}
	h.s.cfg.Reach = func(netip.AddrPort, bool) error { return nil }
	return p
}

func (h *harness) ask(p *program, secret string) error {
	h.t.Helper()
	_, err := h.s.AskOldBilling(h.ctx, &oldbillingv1.AskOldBillingRequest{Url: p.URL, Identifier: " id ", Secret: secret})
	return err
}

func (h *harness) words() *oldbillingv1.OldWords { h.t.Helper(); return h.read().GetBook().GetWords() }

// noKey says that no key is kept.
func (h *harness) noKey(when string) {
	h.t.Helper()
	if n := h.number(`SELECT count(*) FROM old_words WHERE key_sealed IS NOT NULL OR asking_since IS NOT NULL`); n != 0 {
		h.t.Errorf("%s: the key is there still", when)
	}
}

func (h *harness) said() []*oldbillingv1.OldOdd {
	h.t.Helper()
	r, err := h.s.ListOldOdds(h.ctx, &oldbillingv1.ListOldOddsRequest{Kind: oldbillingv1.OldOddKind_OLD_ODD_KIND_SAID})
	h.ok("list what it says", err)
	return r.GetOdds()
}

// TestOwnWord asks a made-up WHMCS for its clients, which says what its database says, until something changes there.
func TestOwnWord(t *testing.T) {
	h := newHarness(t)
	host := usual(3, 100)
	p := h.program(host)
	h.code("before there is a dump", h.ask(p, "very-secret"), connect.CodeFailedPrecondition, "upload a dump of the database first")
	h.upload(h.dump(host))
	h.exec(`UPDATE installation SET answers = answers || '{"identity": {"publicIpv4": "203.0.113.5"}}'`)
	if at := h.read().GetFrom(); !slices.Equal(at, []string{"203.0.113.5"}) {
		t.Errorf("it asks from %v", at)
	}
	if h.words() != nil || len(h.said()) != 0 {
		t.Errorf("nobody has asked, and it says %v", h.words())
	}
	for what, bad := range map[string]*oldbillingv1.AskOldBillingRequest{
		"no key": {Url: p.URL}, "no secret": {Url: p.URL, Identifier: "id"}, "no address": {Identifier: "id", Secret: "s"}, "a long key": {Url: p.URL, Identifier: "id", Secret: strings.Repeat("s", 201)},
	} {
		_, err := h.s.AskOldBilling(h.ctx, bad)
		h.code(what, err, connect.CodeInvalidArgument, "write the")
	}

	h.now = h.now.Add(48 * time.Hour)
	h.ok("ask", h.ask(p, "very-secret"))
	if until := h.read().GetBook().GetKeptUntil().AsTime(); !until.Equal(h.now.Add(keptFor)) {
		t.Errorf("it is used, and goes on %v", until)
	}
	if w := h.words(); !w.GetAsking() || w.GetAsked() != 0 || w.GetClients() != 100 || w.GetUrl() != p.URL {
		t.Errorf("at first: %v", w)
	}
	if n := h.number(`SELECT count(*) FROM old_words WHERE position('very-secret'::bytea in key_sealed) > 0`); n != 0 {
		t.Error("the key is there for everybody to read")
	}
	h.ok("a round", h.s.AskRound(t.Context()))
	w := h.words()
	if w.GetAsking() || w.GetProblem() != "" || w.GetAsked() != 100 || w.GetGone() != 0 || w.GetSame().GetAll() != 100 || w.GetSame().GetGood() != 100 || !w.GetAskedAt().AsTime().Equal(h.now) || len(h.said()) != 0 {
		t.Errorf("it says %v, and %v", w, h.said())
	}
	h.noKey("after all were asked for")
	if n := h.number(`SELECT count(*) FROM audit_events WHERE action = 'old_billing.asked' AND details->>'url' = $1`, p.URL); n != 1 {
		t.Errorf("%d times in the audit log", n)
	}
	if n := h.number(`SELECT count(*) FROM audit_events WHERE details::text LIKE '%very-secret%'`); n != 0 {
		t.Error("the key is in the audit log")
	}

	// Somebody pays and somebody gets credit after the dump, and a client is gone.
	owes := slices.IndexFunc(host.Clients, func(c whmcstest.Client) bool { return host.Owed(c.ID) != 0 })
	was := host.Owed(owes + 1)
	for i := range host.Invoices {
		if x := &host.Invoices[i]; x.Client == owes+1 && x.Status == "Unpaid" {
			x.Status = "Paid"
		}
	}
	host.Clients[owes].Credit += 100
	host.Clients = host.Clients[:99]
	p.has(2, nil) // it does not answer at once
	h.ok("ask again", h.ask(p, "very-secret"))
	if w := h.words(); !w.GetAsking() || w.GetAsked() != 0 {
		t.Errorf("anew: %v", w)
	}
	h.ok("a round", h.s.AskRound(t.Context()))
	if w = h.words(); w.GetAsked() != 100 || w.GetGone() != 1 || w.GetSame().GetAll() != 99 || w.GetSame().GetGood() != 98 || w.GetProblem() != "" {
		t.Errorf("a day later: %v", w)
	}
	odd := h.said()
	if len(odd) != 2 || odd[0].GetClient() != uint64(owes+1) || odd[0].GetIs() != "0.00" || odd[0].GetShould() == "0.00" || odd[0].GetText() != "what they owe, as WHMCS says it" || odd[1].GetText() != "their credit, as WHMCS says it" || odd[0].GetClientName() == "" {
		t.Errorf("what does not agree, of %d: %v", was, odd)
	}

	// A newer dump begins without it.
	h.upload(h.dump(host))
	if h.words() != nil || h.number(`SELECT count(*) FROM old_said`) != 0 {
		t.Errorf("after a newer dump: %v", h.words())
	}
}

// TestOwnWordStops has all go wrong that can.
func TestOwnWordStops(t *testing.T) {
	h := newHarness(t)
	host := usual(4, 100)
	p := h.program(host)
	h.upload(h.dump(host))
	round := func(what, problem string, asked uint32) {
		t.Helper()
		h.ok(what, h.s.AskRound(t.Context()))
		if w := h.words(); w.GetAsking() || !strings.Contains(w.GetProblem(), problem) || w.GetAsked() != asked || strings.Contains(w.GetProblem(), "api.php") {
			t.Errorf("%s: %v", what, w)
		}
		h.noKey(what)
	}
	h.exec(`UPDATE old_billings SET file_name = 'x', file_size = 1, file_at = now(), reading_since = now()`)
	h.code("while a dump is read", h.ask(p, "very-secret"), connect.CodeFailedPrecondition, "just being read")
	h.exec(`UPDATE old_billings SET file_name = '', file_at = NULL, reading_since = NULL`)
	h.ok("ask", h.ask(p, "wrong"))
	round("a wrong key", "WHMCS says: Authentication Failed.", 0)
	if n := p.times(); n != 1 {
		t.Errorf("with a wrong key, it asked %d times", n)
	}
	h.ok("ask", h.ask(p, "very-secret"))
	p.has(1_000, nil)
	round("it is ill", "It does not answer: it answered with 503", 0)
	if n := p.times(); n != 1+tries {
		t.Errorf("it asked %d times", n)
	}
	p.has(0, nil)

	// The key goes nowhere that an answer says.
	strangers := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("a stranger was given the key") }))
	defer strangers.Close()
	h.ok("ask", h.ask(p, "very-secret"))
	p.other = strangers.URL
	round("sent elsewhere", "It sends us somewhere else.", 0)
	p.other = ""

	// Nothing goes to where outsiders cannot.
	var tried atomic.Int32
	h.s.cfg.Reach = func(to netip.AddrPort, private bool) error {
		tried.Add(1)
		if !private {
			return inside.ErrInside
		}
		return nil
	}
	h.ok("ask", h.ask(p, "very-secret"))
	before := p.times()
	round("inside", "Nothing was asked: this is a machine in a private network: say that it may be one.", 0)
	if p.times() != before || tried.Load() != 1 {
		t.Error("it was asked all the same")
	}
	h.s.cfg.Reach = inside.Reach
	h.ok("ask", h.ask(p, "very-secret"))
	round("this server", "Nothing was asked: this is the server itself", 0)
	h.s.cfg.Reach = func(netip.AddrPort, bool) error { return nil }

	// Nobody trusts a certificate that anybody can make.
	trust := h.s.cfg.Trust
	h.s.cfg.Trust = &tls.Config{MinVersion: tls.VersionTLS12}
	h.ok("ask", h.ask(p, "very-secret"))
	round("a certificate of anybody's", "It does not answer: tls: failed to verify certificate", 0)
	h.s.cfg.Trust = trust

	// Somebody stops it in the middle. What was said stays.
	h.ok("ask", h.ask(p, "very-secret"))
	before = p.times()
	p.has(0, func(n int) {
		if n-before == 40 {
			if _, err := h.s.StopAskingOldBilling(h.ctx, &oldbillingv1.StopAskingOldBillingRequest{}); err != nil {
				t.Error(err)
			}
		}
	})
	round("stopped", "Somebody stopped it.", 1+batch)
	if n := p.times() - before; n > 1+2*batch {
		t.Errorf("after that, it went on to %d", n)
	}

	// Somebody begins anew in the middle: the round before does not get in its way.
	h.ok("ask", h.ask(p, "very-secret"))
	before = p.times()
	p.has(0, func(n int) {
		if n-before == 40 {
			h.exec(`UPDATE old_words SET asking_since = asking_since + interval '1 second'`)
		}
	})
	h.ok("a round that is over", h.s.AskRound(t.Context()))
	if w := h.words(); !w.GetAsking() || w.GetAsked() != 1+batch {
		t.Errorf("after a new beginning: %v", w)
	}

	// The control plane ends in the middle, and goes on where it was.
	h.ok("ask", h.ask(p, "very-secret"))
	ctx, stop := context.WithCancel(t.Context())
	before = p.times()
	p.has(0, func(n int) {
		if n-before == 40 {
			stop()
		}
	})
	if err := h.s.AskRound(ctx); err == nil {
		t.Error("it ended without an error")
	}
	p.has(0, nil)
	if w := h.words(); !w.GetAsking() || w.GetAsked() != 1+batch {
		t.Errorf("after the end: %v", w)
	}
	round("after a new start", "", 100)
	if n := p.times() - before; n > 100+batch+atOnce {
		t.Errorf("it asked %d times for 100 clients", n)
	}
	_, err := h.s.StopAskingOldBilling(h.ctx, &oldbillingv1.StopAskingOldBillingRequest{})
	h.ok("stop what has ended", err)
	if w := h.words(); w.GetProblem() != "" || w.GetSame().GetGood() != 100 {
		t.Errorf("after that: %v", w)
	}

	// The key goes with the try.
	h.ok("ask", h.ask(p, "very-secret"))
	_, err = h.s.ForgetOldBilling(h.ctx, &oldbillingv1.ForgetOldBillingRequest{})
	h.ok("forget", err)
	if n := h.number(`SELECT count(*) FROM old_words`) + h.number(`SELECT count(*) FROM old_said`); n != 0 {
		t.Errorf("%d lines are there still", n)
	}
	h.ok("a round", h.s.AskRound(t.Context()))
}

func TestWaitingOrder(t *testing.T) {
	h := newHarness(t)
	h.upload(h.dump(usual(5, 60)))
	k, _, _, err := h.s.kept(h.ctx, h.st.Queries(), h.seller)
	h.ok("what is kept", err)
	all, sums := waiting(k, nil), k.sums()
	if len(all) != 60 {
		t.Fatalf("%d clients wait", len(all))
	}
	nothing := false
	for i, id := range all {
		s := sums[id]
		has := s.Owed != 0 || s.Credit != 0 || s.Year != 0
		if has && nothing || i > 0 && !has == nothing && id < all[i-1] {
			t.Errorf("client %d comes at the wrong place", id)
		}
		nothing = !has
	}
	if !nothing {
		t.Error("all of them have something")
	}
}
