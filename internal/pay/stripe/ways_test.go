// SPDX-License-Identifier: AGPL-3.0-only

package stripe

import (
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/pay"
	"github.com/yacineoualid/innkeeper/internal/pay/stripe/stripetest"
)

func aPayer(t *testing.T, c *Client) string {
	t.Helper()
	who := pay.Customer{ID: uuid.New(), Email: "books@anna.example"}
	id, err := c.Payer(t.Context(), who)
	if err != nil || id == "" {
		t.Fatalf("a payer: %q, %v", id, err)
	}
	if again, err := c.Payer(t.Context(), who); err != nil || again != id {
		t.Errorf("the same customer is %q and %q, %v", id, again, err)
	}
	who.Email = "" // no other call may take the name of this one
	if _, err := c.Payer(t.Context(), who); err != nil {
		t.Errorf("without an address: %v", err)
	}
	return id
}

func TestKeepWhilePaying(t *testing.T) {
	s, c := there(t)
	payer := aPayer(t, c)
	for number, kind := range map[string]string{"4242424242424242": "card", "DE89370400440532013000": "sepa_debit", "IDEAL": "sepa_debit"} {
		o := anOrder(t)
		p, err := c.Begin(t.Context(), o)
		if err != nil {
			t.Fatal(err)
		}
		// They decide only now that it is to be kept.
		if p, err = c.Change(t.Context(), p.ID, payer, true); err != nil || p.State != pay.Open {
			t.Fatalf("%s: %+v, %v", number, p, err)
		}
		if err := s.Pay(p.ID, number, true); err != nil {
			t.Fatal(err)
		}
		got, err := c.Look(t.Context(), p.ID)
		if err != nil || got.Kept == nil || got.Kept.Kind != kind || got.Kept.ID == "" || got.Kept.Last4 == "" {
			t.Errorf("%s: kept %+v, %v", number, got.Kept, err)
			continue
		}
		if !slices.Contains(s.Ways(), got.Kept.ID) {
			t.Errorf("%s: Stripe does not keep %s", number, got.Kept.ID)
		}
	}
	// Without the tick, nothing is kept.
	o := anOrder(t)
	o.Payer = payer
	p, err := c.Begin(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Pay(p.ID, "4242424242424242", true); err != nil {
		t.Fatal(err)
	}
	if got, err := c.Look(t.Context(), p.ID); err != nil || got.Kept != nil {
		t.Errorf("kept without a tick: %+v, %v", got.Kept, err)
	}
}

func TestTake(t *testing.T) {
	s, c := there(t)
	payer := aPayer(t, c)
	// way keeps a number, and returns Stripe's name for it.
	way := func(number string) string {
		t.Helper()
		k, err := c.Keep(t.Context(), payer, uuid.NewString())
		if err != nil || k.ForBrowser == "" || k.Way != nil {
			t.Fatalf("begin to keep: %+v, %v", k, err)
		}
		if err := s.SetUp(k.ID, number, true); err != nil {
			t.Fatal(err)
		}
		if k, err = c.LookKept(t.Context(), k.ID); err != nil || k.Way == nil {
			t.Fatalf("keep %s: %+v, %v", number, k, err)
		}
		return k.Way.ID
	}
	take := func(way string) (pay.Order, pay.Payment, error) {
		t.Helper()
		o := anOrder(t)
		o.Payer = payer
		p, err := c.Begin(t.Context(), o)
		if err != nil {
			t.Fatal(err)
		}
		p, err = c.Take(t.Context(), p.ID, way, o.Attempt)
		return o, p, err
	}
	for _, tt := range []struct {
		number string
		state  pay.State
		next   pay.Next
	}{
		{"4242424242424242", pay.Paid, ""},
		{"4000002500003155", pay.Paid, ""}, // the bank saw the customer when it was kept
		{"4000002760003184", pay.Open, pay.See},
		{"4000000000000341", pay.Open, pay.Again},
		{"4000000000000069", pay.Open, pay.Another},
		{"DE89370400440532013000", pay.Moving, ""},
		{"IDEAL", pay.Moving, ""},
	} {
		w := way(tt.number)
		o, p, err := take(w)
		if err != nil || p.State != tt.state || (p.Refusal == nil) != (tt.next == "") || p.Refusal != nil && p.Refusal.Next != tt.next {
			t.Errorf("%s: %+v, %+v, %v", tt.number, p, p.Refusal, err)
		}
		// The same once more, as after a lost answer.
		if again, err := c.Take(t.Context(), p.ID, w, o.Attempt); err != nil || again.State != p.State {
			t.Errorf("%s again: %+v, %v", tt.number, again, err)
		}
	}

	w := way("4242424242424242")
	s.Fail(stripetest.Fault{Call: "POST /v1/payment_intents/*/confirm", After: true, Status: 500})
	if _, p, err := take(w); err != nil || p.State != pay.Paid {
		t.Errorf("an answer is lost: %+v, %v", p, err)
	}
	if err := c.Forget(t.Context(), w); err != nil || slices.Contains(s.Ways(), w) {
		t.Errorf("forget it: %v", err)
	}
	if err := c.Forget(t.Context(), w); err != nil {
		t.Errorf("forget it twice: %v", err)
	}
	if err := c.Forget(t.Context(), "pm_none"); err != nil {
		t.Errorf("forget what is not there: %v", err)
	}
	if _, err := c.LookWay(t.Context(), w); !errors.Is(err, pay.ErrGone) {
		t.Errorf("look at what is forgotten: %v", err)
	}
	if _, p, err := take(w); err == nil {
		t.Errorf("paid with what is forgotten: %+v", p)
	}
}

func TestKeepRefused(t *testing.T) {
	s, c := there(t)
	k, err := c.Keep(t.Context(), aPayer(t, c), "a")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetUp(k.ID, "4000000000000002", true); err == nil {
		t.Error("a card that the bank refuses is kept")
	}
	if k, err = c.LookKept(t.Context(), k.ID); err != nil || k.Way != nil || k.Refusal == nil {
		t.Errorf("refused: %+v, %v", k, err)
	}
}

func TestNewCard(t *testing.T) {
	s, c := there(t)
	k, err := c.Keep(t.Context(), aPayer(t, c), "a")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetUp(k.ID, "4242424242424242", true); err != nil {
		t.Fatal(err)
	}
	way := s.Ways()[0]
	s.NewCard(way, "1111", 2035)
	news, _, err := c.News(t.Context(), "")
	if err != nil || !slices.Equal(news, []pay.News{{About: pay.AboutWay, ID: way}}) {
		t.Errorf("the news: %v, %v", news, err)
	}
	if w, err := c.LookWay(t.Context(), way); err != nil || w.Last4 != "1111" || w.Year != 2035 {
		t.Errorf("the new card: %+v, %v", w, err)
	}
}

// TestWaysOf: a customer whom another program has made has cards, and we see these alone.
func TestWaysOf(t *testing.T) {
	s, c := there(t)
	payer, all := s.Existing(true, "4242424242424242", "DE89370400440532013000", "4000000000009235")
	other, _ := s.Existing(true, "4242424242424242")
	ways, err := c.WaysOf(t.Context(), payer)
	if err != nil || len(ways) != 2 || ways[0].ID != all[2] || ways[1].ID != all[0] || ways[0].Last4 != "9235" || ways[1].Kind != "card" || ways[1].Month != 12 || ways[1].Year == 0 {
		t.Errorf("they have %+v, %v", ways, err)
	}
	if ways, err := c.WaysOf(t.Context(), other); err != nil || len(ways) != 1 {
		t.Errorf("somebody else has %+v, %v", ways, err)
	}
	if ways, err := c.WaysOf(t.Context(), aPayer(t, c)); err != nil || len(ways) != 0 {
		t.Errorf("a new one has %+v, %v", ways, err)
	}
	if _, err := c.WaysOf(t.Context(), "cus_none"); !errors.Is(err, pay.ErrGone) {
		t.Errorf("nobody has %v", err)
	}
}
