// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/mailer"
)

// ownedBy makes somebody a customer's owner.
func (h *harness) ownedBy(customer uuid.UUID, email string) {
	h.t.Helper()
	user := h.one(`INSERT INTO users (email, name, webauthn_handle) VALUES ($1, 'Owner', $2) RETURNING id`, email, []byte(email))
	h.exec(`INSERT INTO memberships (user_id, organization_id, role) VALUES ($1, $2, 'owner')`, user, customer)
}

// cancels sends the form, has it looked at, and sends the confirmation.
func (h *harness) cancels(r *billingv1.CancelRequest) *billingv1.CancelResponse {
	h.t.Helper()
	h.asked = nil
	res, err := h.s.Cancel(h.t.Context(), r)
	h.ok("cancel", err)
	h.ok("look at it", h.s.LookAtCancellations(h.ctx))
	for _, e := range h.asked {
		if e.Type == eventReceipt {
			h.ok("confirm it", h.s.deliver(h.ctx, e))
		}
	}
	return res
}

func (h *harness) mailed(to string, words ...string) mailer.Email {
	h.t.Helper()
	if len(h.sent) == 0 {
		h.t.Fatal("no email went out")
	}
	m := h.sent[len(h.sent)-1]
	if m.To != to {
		h.t.Errorf("it went to %s", m.To)
	}
	for _, w := range words {
		if !strings.Contains(m.Subject+"\n"+m.Text, w) {
			h.t.Errorf("without %q, it says\n%s\n%s", w, m.Subject, m.Text)
		}
	}
	return m
}

func (h *harness) waiting() []*billingv1.Cancellation {
	h.t.Helper()
	res, err := h.s.ListCancellations(h.ctx, &billingv1.ListCancellationsRequest{})
	h.ok("list cancellations", err)
	return res.GetCancellations()
}

func TestCancellationPage(t *testing.T) {
	h := newHarness(t)
	h.relay = true
	p, err := h.s.ReadCancellationPage(t.Context(), &billingv1.ReadCancellationPageRequest{})
	h.ok("read the page", err)
	if !p.GetOffered() || p.GetHost() != "Ada Hosting GmbH" || p.GetLanguage() != "de" {
		t.Errorf("the page is %v", p)
	}
	h.automatic(0)
	small, monthly := h.product("hosting", "Small", "month", 1000, 0)
	large, yearly := h.product("hosting", "Large", "year", 9000, 0)
	h.ownedBy(h.anna, "anna@bakery.example")
	first := h.give(h.anna, small, monthly, "")
	h.run()
	ask := func(r *billingv1.CancelRequest) *billingv1.CancelRequest {
		r.Name, r.Language = "Anna Example", "de"
		if r.Email == "" {
			r.Email = "Anna@bakery.example"
		}
		return r
	}

	// She has one contract: whatever she calls it, that one is meant.
	res := h.cancels(ask(&billingv1.CancelRequest{Contract: "Mein Webspace"}))
	if !res.GetEmailed() || !strings.Contains(res.GetText(), "Ihre Kündigung ist bei Ada Hosting GmbH eingegangen, am 4. Januar 2027, 11:00:00 Uhr.") || !strings.Contains(res.GetText(), "Vertrag: Mein Webspace") || strings.Contains(res.GetText(), "Small") {
		t.Errorf("the page says %v", res)
	}
	m := h.mailed("Anna@bakery.example", "Ihre Kündigung bei Ada Hosting GmbH", "Art: ordentliche Kündigung", "Zum: frühestmöglichen Zeitpunkt", "Small endet am 3. Februar 2027")
	if m.From != "Ada Hosting GmbH" {
		t.Errorf("it is from %s", m.From)
	}
	h.lastLetter("Your contract ends on 3 February 2027: Small", "ended by Anna Example on 4 January 2027")
	if len(h.waiting()) != 0 || len(h.told) != 0 || h.number(`SELECT count(*) FROM subscriptions WHERE ends_on = '2027-02-03' AND ending_how = 'page' AND ending_by IS NULL`) != 1 {
		t.Errorf("it was not entered by itself; the staff hear %q", h.told)
	}
	list, err := h.s.ListEndings(h.ctx, &billingv1.ListEndingsRequest{})
	h.ok("list what ends", err)
	if e := list.GetEndings(); len(e) != 1 || !e[0].GetByCustomer() || e[0].GetSaidBy() != "" {
		t.Errorf("the staff see %v", e)
	}

	// Without its confirmation, somebody has to write to her.
	h.exec(`DELETE FROM cancellations`)
	h.exec(`UPDATE subscriptions SET ends_on = NULL, ending_at = NULL, ending_how = NULL`)
	h.refuse = &mailer.Error{Reason: "the relay refused it", Final: true}
	h.asked = nil
	_, err = h.s.Cancel(t.Context(), ask(&billingv1.CancelRequest{Contract: "Small"}))
	h.ok("cancel", err)
	h.ok("look at it", h.s.LookAtCancellations(h.ctx))
	for _, e := range h.asked {
		_ = h.s.deliver(h.ctx, e)
	}
	h.refuse = nil
	w := h.waiting()
	if len(w) != 1 || w[0].GetEntered() != "Small" || w[0].GetEnteredOn().AsTime() != ymd(2027, 2, 3) || w[0].GetProblem() != "the relay refused it" {
		t.Fatalf("waiting are %v", w)
	}
	_, err = h.s.CloseCancellation(h.ctx, &billingv1.CloseCancellationRequest{Id: w[0].GetId()})
	h.ok("close it", err)

	// Among several, by the project, a domain of it, or the product.
	_, err = h.s.TakeBackEnding(h.ctx, &billingv1.TakeBackEndingRequest{CustomerId: h.anna.String(), SubscriptionId: first})
	h.ok("take it back", err)
	project := h.project("bakery", h.anna, first)
	site := h.one(`INSERT INTO sites (account_id, name, kind, created_at, updated_at) VALUES ($1, 'shop', 'static', now(), now()) RETURNING id`, project)
	h.exec(`INSERT INTO site_domains (name, site_id, is_primary, created_at) VALUES ('bakery.example', $1, true, now())`, site)
	second := h.give(h.anna, small, monthly, "")
	h.project("garden", h.anna, second)
	third := h.give(h.anna, large, yearly, "")
	h.run()
	for _, tc := range []struct{ words, sub string }{
		{"Bitte www.bakery.example kündigen", first}, {"Projekt GARDEN", second}, {"Large", third}, {"Small", ""}, {"alles", ""}, {"bakery.example und garden", ""},
	} {
		h.now = h.now.Add(25 * time.Hour)
		h.told = nil
		before := len(h.waiting())
		h.cancels(ask(&billingv1.CancelRequest{Contract: tc.words}))
		var ends string
		for _, s := range []string{first, second, third} {
			if h.number(`SELECT count(*) FROM subscriptions WHERE id = $1 AND ends_on IS NOT NULL`, s) == 1 {
				ends += s
				_, err := h.s.TakeBackEnding(h.ctx, &billingv1.TakeBackEndingRequest{CustomerId: h.anna.String(), SubscriptionId: s})
				h.ok("take it back", err)
			}
		}
		if ends != tc.sub {
			t.Errorf("%q ends %q, want %q", tc.words, ends, tc.sub)
		}
		if waits := len(h.waiting()) - before; (tc.sub == "") != (waits == 1) || (tc.sub == "") != (len(h.told) == 1) {
			t.Errorf("%q: %d wait for the staff, who hear %q", tc.words, waits, h.told)
		}
	}
	h.mailed("Anna@bakery.example", "Wir suchen jetzt den Vertrag")

	// The staff look at the rest.
	w = h.waiting()
	if len(w) != 3 || w[0].GetCustomerName() != "Annas Bakery" || w[0].GetContract() != "Small" {
		t.Fatalf("waiting are %v", w)
	}
	_, err = h.s.CloseCancellation(h.ctx, &billingv1.CloseCancellationRequest{Id: w[0].GetId()})
	h.ok("close one", err)
	_, err = h.s.CloseCancellation(h.ctx, &billingv1.CloseCancellationRequest{Id: w[0].GetId()})
	h.code("close it twice", err, connect.CodeNotFound, "nobody has to look")

	// For a good cause, somebody has to judge.
	r := ask(&billingv1.CancelRequest{Contract: "garden", Extraordinary: true, Reason: "The site was down\nfor a week."})
	h.cancels(r)
	h.mailed("Anna@bakery.example", "Art: außerordentliche Kündigung", "Kündigungsgrund: The site was down\n    for a week.")
	if h.number(`SELECT count(*) FROM subscriptions WHERE ends_on IS NOT NULL`) != 0 {
		t.Error("it was entered by itself")
	}
}

func TestCancelOnADay(t *testing.T) {
	h := newHarness(t)
	h.automatic(0)
	large, yearly := h.product("hosting", "Large", "year", 9000, 0)
	h.ownedBy(h.anna, "anna@bakery.example")
	bert := h.customer("Berts Bikes")
	h.buyer(bert, &salesv1.Buyer{Firm: true, Email: "bills@bikes.example"})
	h.give(h.anna, large, yearly, "")
	h.give(bert, large, yearly, "")
	h.run()
	h.now = ymd(2028, 3, 10).Add(10 * time.Hour)
	h.run()
	for _, tc := range []struct {
		name, email string
		on, want    time.Time
	}{
		{"too early", "anna@bakery.example", ymd(2028, 3, 20), ymd(2028, 4, 10)},
		{"on that day", "anna@bakery.example", ymd(2028, 7, 31), ymd(2028, 7, 31)},
		{"in a year", "anna@bakery.example", ymd(2029, 2, 28), ymd(2029, 2, 28)},
		{"a firm, in a period", "bills@bikes.example", ymd(2028, 7, 31), ymd(2029, 1, 3)},
		{"a firm, in the next one", "bills@bikes.example", ymd(2029, 7, 31), ymd(2030, 1, 3)},
	} {
		h.cancels(&billingv1.CancelRequest{Name: "A", Contract: "Large", Email: tc.email, EndsOn: timestamppb.New(tc.on)})
		if h.number(`SELECT count(*) FROM subscriptions WHERE ends_on = $1::date`, tc.want) != 1 {
			t.Errorf("%s: it does not end on %s", tc.name, tc.want.Format(time.DateOnly))
		}
		h.exec(`UPDATE subscriptions SET ends_on = NULL, ending_at = NULL, ending_how = NULL`)
	}
}

// TestCancelStranger: somebody who is no customer gets the same answer, and a confirmation
// that says nothing of whether there is one.
func TestCancelStranger(t *testing.T) {
	h := newHarness(t)
	h.relay = true
	h.automatic(0)
	small, monthly := h.product("hosting", "Small", "month", 1000, 0)
	h.ownedBy(h.anna, "anna@bakery.example")
	h.give(h.anna, small, monthly, "")
	h.run()
	ask := func(email string) *billingv1.CancelRequest {
		return &billingv1.CancelRequest{Name: "Anna Example", Contract: "Small", Email: email, Language: "en"}
	}
	known, stranger := h.cancels(ask("anna@bakery.example")), h.cancels(ask("mallory@evil.example"))
	if strings.ReplaceAll(known.GetText(), "anna@bakery.example", "") != strings.ReplaceAll(stranger.GetText(), "mallory@evil.example", "") || known.GetEmailed() != stranger.GetEmailed() {
		t.Errorf("the answers differ:\n%s\n%s", known, stranger)
	}
	if m := h.mailed("mallory@evil.example", "We look for the contract now"); strings.Contains(m.Text, "bakery") {
		t.Errorf("a stranger reads\n%s", m.Text)
	}
	if w := h.waiting(); len(w) != 1 || w[0].GetCustomerId() != "" {
		t.Errorf("waiting are %v", w)
	}

	for _, tc := range []struct {
		name string
		r    *billingv1.CancelRequest
		want string
	}{
		{"no name", &billingv1.CancelRequest{Contract: "Small", Email: "a@example.com"}, "your name"},
		{"no contract", &billingv1.CancelRequest{Name: "A", Email: "a@example.com"}, "the contract"},
		{"no address", &billingv1.CancelRequest{Name: "A", Contract: "Small"}, "email address"},
		{"no reason", &billingv1.CancelRequest{Name: "A", Contract: "Small", Email: "a@example.com", Extraordinary: true}, "say why"},
		{"a day that is over", &billingv1.CancelRequest{Name: "A", Contract: "Small", Email: "a@example.com", EndsOn: timestamppb.New(ymd(2026, 1, 1))}, "from today on"},
		{"a long name", &billingv1.CancelRequest{Name: strings.Repeat("a", 121), Contract: "Small", Email: "a@example.com"}, "your name"},
	} {
		_, err := h.s.Cancel(t.Context(), tc.r)
		h.code(tc.name, err, connect.CodeInvalidArgument, tc.want)
	}

	// Nobody can have an address flooded, nor do that from one network.
	var err error
	for range cancelsADay {
		_, err = h.s.Cancel(t.Context(), ask("Mallory@evil.example"))
	}
	h.code("too many for an address", err, connect.CodeResourceExhausted, "write an email to")
	h.s.cancels = auth.NewLimiter(2, time.Hour, h.s.cfg.Now)
	for _, a := range []string{"a@example.com", "b@example.com", "c@example.com"} {
		_, err = h.s.Cancel(t.Context(), ask(a))
	}
	h.code("too many from a network", err, connect.CodeResourceExhausted, "write an email to")

	// Emails to strangers wait for their turn. Those of customers do not.
	h.s.strangers = auth.NewLimiter(1, time.Hour, h.s.cfg.Now)
	h.s.cancels = auth.NewLimiter(100, time.Hour, h.s.cfg.Now)
	h.exec(`DELETE FROM cancellations`)
	h.sent = nil
	h.cancels(ask("a@example.com"))
	h.cancels(ask("b@example.com"))
	h.cancels(ask("anna@bakery.example"))
	if len(h.sent) != 2 || h.sent[1].To != "anna@bakery.example" {
		t.Errorf("%d went out", len(h.sent))
	}
	h.now = h.now.Add(time.Hour)
	h.ok("look again", h.s.LookAtCancellations(h.ctx))
	if h.number(`SELECT count(*) FROM cancellations WHERE state = 'new'`) != 0 {
		t.Error("one waits for ever")
	}

	// Where nothing is sold, there is no such page.
	h.exec(`UPDATE installation SET profile = 'personal_server'`)
	p, err := h.s.ReadCancellationPage(t.Context(), &billingv1.ReadCancellationPageRequest{})
	h.ok("read the page", err)
	if p.GetOffered() {
		t.Error("there is a page to end contracts that nobody can have")
	}
}
