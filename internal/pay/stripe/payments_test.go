// SPDX-License-Identifier: AGPL-3.0-only

package stripe

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/pay"
	"github.com/yacineoualid/innkeeper/internal/pay/stripe/stripetest"
)

func sum(t *testing.T, n int64, currency string) money.Amount {
	t.Helper()
	a, err := money.New(n, currency)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func anOrder(t *testing.T) pay.Order {
	return pay.Order{Ref: pay.Ref{Attempt: uuid.New(), Invoice: uuid.New(), Customer: uuid.New()}, Amount: sum(t, 650, "EUR"), Number: "INV-2027-0004"}
}

func TestPayment(t *testing.T) {
	s, c := there(t)
	o := anOrder(t)
	s.Fail(stripetest.Fault{Call: "POST /v1/payment_intents", After: true}) // the answer is lost, and it asks again
	p, err := c.Begin(t.Context(), o)
	if err != nil || p.State != pay.Open || p.Ref != o.Ref || p.Amount != o.Amount || !p.Real || p.ForBrowser == "" || p.Way != nil {
		t.Fatalf("began: %+v, %v", p, err)
	}
	if again, err := c.Begin(t.Context(), o); err != nil || again.ID != p.ID || len(s.Payments()) != 1 {
		t.Errorf("the same attempt has two payments: %v, %v", s.Payments(), err)
	}

	for _, tt := range []struct {
		number, code string
		next         pay.Next
	}{
		{"4000000000009995", "insufficient_funds", pay.Again},
		{"4000000000009987", "lost_card", pay.Another},
		{"4000000000000002", "generic_decline", pay.Again},
	} {
		if err := s.Pay(p.ID, tt.number, true); err == nil {
			t.Errorf("%s was paid with", tt.number)
		}
		got, err := c.Look(t.Context(), p.ID)
		if err != nil || got.State != pay.Open || got.Refusal == nil || got.Refusal.Code != tt.code || got.Refusal.Next != tt.next || got.Way == nil || got.Way.Last4 != tt.number[12:] {
			t.Errorf("%s: %+v, %+v, %v", tt.code, got, got.Refusal, err)
		}
	}

	if err := s.Pay(p.ID, "4000002500003155", false); err != nil {
		t.Fatal(err)
	}
	if got, err := c.Look(t.Context(), p.ID); err != nil || got.State != pay.Asked || got.Refusal != nil {
		t.Errorf("the bank asks: %+v, %v", got, err)
	}
	if err := s.Pay(p.ID, "4242 4242 4242 4242", false); err != nil {
		t.Fatal(err)
	}
	got, err := c.Look(t.Context(), p.ID)
	if err != nil || got.State != pay.Paid || got.Received != o.Amount || got.Way == nil || *got.Way != (pay.Way{ID: got.Way.ID, Kind: "card", Brand: "visa", Last4: "4242", Month: 12, Year: time.Now().Year() + 3}) || got.Kept != nil || time.Since(got.At) > time.Minute {
		t.Errorf("paid: %+v, %+v, %v", got, got.Way, err)
	}
	// Nobody cancels what was paid.
	if got, err := c.Cancel(t.Context(), p.ID); err != nil || got.State != pay.Paid {
		t.Errorf("cancelled after it was paid: %+v, %v", got, err)
	}
	if _, err := c.Look(t.Context(), "pi_none"); !errors.Is(err, pay.ErrGone) {
		t.Errorf("no such payment: %v", err)
	}
}

func TestSlowPayment(t *testing.T) {
	s, c := there(t)
	p, err := c.Begin(t.Context(), anOrder(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Pay(p.ID, "DE62 3704 0044 0532 0130 01", true); err != nil {
		t.Fatal(err)
	}
	if got, err := c.Look(t.Context(), p.ID); err != nil || got.State != pay.Moving || got.Way.Kind != "sepa_debit" || got.Way.Last4 != "3001" {
		t.Errorf("on its way: %+v, %v", got, err)
	}
	s.Arrive(p.ID)
	if got, err := c.Look(t.Context(), p.ID); err != nil || got.State != pay.Open || got.Refusal == nil || got.Refusal.Next != pay.Another {
		t.Errorf("refused after days: %+v, %+v, %v", got, got.Refusal, err)
	}
	if got, err := c.Cancel(t.Context(), p.ID); err != nil || got.State != pay.Cancelled {
		t.Errorf("cancelled: %+v, %v", got, err)
	}
}

func TestNews(t *testing.T) {
	now := time.Date(2027, 1, 4, 10, 0, 0, 0, time.UTC)
	s, c := thereAt(t, func() time.Time { return now })
	news, last, err := c.News(t.Context(), "")
	if err != nil || last != "" || len(news) != 0 {
		t.Fatalf("nothing happened: %v, %q, %v", news, last, err)
	}
	var made []string
	for range 230 {
		p, err := c.Begin(t.Context(), anOrder(t))
		if err != nil {
			t.Fatal(err)
		}
		made = append(made, p.ID)
	}
	if err := s.Pay(made[0], "4242424242424242", true); err != nil {
		t.Fatal(err)
	}
	paid := func(ids []string) (out []pay.News) {
		for _, id := range ids {
			out = append(out, pay.News{About: pay.AboutPayment, ID: id, Ours: true})
		}
		return out
	}
	if news, last, err = c.News(t.Context(), ""); err != nil || last == "" || !slices.Equal(news, paid(made[:1])) {
		t.Fatalf("the first look: %v, %q, %v", news, last, err)
	}
	for _, id := range made[1:] { // more than two pages
		if err := s.Pay(id, "4242424242424242", true); err != nil {
			t.Fatal(err)
		}
	}
	_ = s.Pay(made[5], "4242424242424242", true) // twice about one
	news, next, err := c.News(t.Context(), last)
	if err != nil || !slices.Equal(news, paid(made[1:])) || next == last {
		t.Fatalf("%d of %d, in their order: %v", len(news), len(made)-1, err)
	}
	if again, same, err := c.News(t.Context(), next); err != nil || len(again) != 0 || same != next {
		t.Errorf("told twice: %v, %v", again, err)
	}
	// The host's other shop has the same account.
	foreign := s.Foreign(1000)
	if news, next, err = c.News(t.Context(), next); err != nil || !slices.Equal(news, []pay.News{{About: pay.AboutPayment, ID: foreign}}) {
		t.Errorf("a payment that is not ours: %v, %v", news, err)
	}
	// All that was paid since a day, in three pages, and nothing of the other shop.
	var since []string
	if err := c.Since(t.Context(), now, func(p pay.Payment) error {
		since = append(since, p.ID)
		if p.State != pay.Paid || p.Ref.Attempt == uuid.Nil || p.Money == "" || p.Way == nil || p.Number == "" || p.At.IsZero() {
			t.Errorf("what is known of it: %+v", p)
		}
		return nil
	}); err != nil {
		t.Error(err)
	}
	slices.Reverse(since)
	if !slices.Equal(since, made) {
		t.Errorf("%d payments since then, and %d were made", len(since), len(made))
	}
	if err := c.Since(t.Context(), now.Add(time.Hour), func(p pay.Payment) error { return fmt.Errorf("%s is older", p.ID) }); err != nil {
		t.Error(err)
	}
	// The second page did not come. What was read is told, and the rest the next time.
	s.Fail(stripetest.Fault{Call: "GET /v1/events", Status: 400})
	if _, _, err := c.News(t.Context(), last); err == nil {
		t.Error("no error for a page that did not come")
	}
	now = now.AddDate(0, 0, 31)
	if _, _, err := c.News(t.Context(), next); !errors.Is(err, pay.ErrGone) {
		t.Errorf("too long ago: %v", err)
	}
}

func TestAmounts(t *testing.T) {
	for _, tt := range []struct {
		units    int64
		currency string
		want     int64
	}{
		{650, "EUR", 650},
		{50, "EUR", 50},
		{49, "EUR", 0},
		{0, "EUR", 0},
		{-650, "EUR", 0},
		{500, "JPY", 500},
		{5, "ISK", 500},
		{5, "UGX", 500},
		{500, "MGA", 5},
		{501, "MGA", 0}, // Stripe has no part of an ariary
		{5000, "KWD", 0},
		{17500, "HUF", 17500},
	} {
		n, currency, err := count(sum(t, tt.units, tt.currency))
		if n != tt.want || (tt.want == 0) != errors.Is(err, pay.ErrAmount) {
			t.Errorf("%d %s: %d, %v", tt.units, tt.currency, n, err)
		}
		if tt.want != 0 && amountOf(n, currency) != sum(t, tt.units, tt.currency) {
			t.Errorf("%d %s came back as %v", tt.units, tt.currency, amountOf(n, currency))
		}
	}
	for _, currency := range []string{"xyz", "", "kwd"} {
		if a := amountOf(100, currency); a != (money.Amount{}) {
			t.Errorf("%q is %v", currency, a)
		}
	}
	if a := amountOf(501, "isk"); a != (money.Amount{}) {
		t.Errorf("a part of a krona: %v", a)
	}
}

func TestOnStatement(t *testing.T) {
	for number, want := range map[string]string{
		"INV-2027-0004": "INV 0004", "RECHNUNG-12": "REC 12", "2027/0004": "NO 0004", "2027-1234567890": "NO 567890", "é-1": "NO 1", "X": "X", "": "NO",
	} {
		if got := onStatement(number); got != want || len(got) > 10 {
			t.Errorf("%q: %q, want %q", number, got, want)
		}
	}
}

func TestCheckout(t *testing.T) {
	c := &Client{Key: "rk_live_x", PublicKey: "pk_live_x"}
	got, err := c.Checkout(sum(t, 650, "EUR"))
	if err != nil || got != (pay.Checkout{Service: "stripe", Script: "https://js.stripe.com/endive/stripe.js", Key: "pk_live_x", Amount: 650, Currency: "eur"}) {
		t.Errorf("%+v, %v", got, err)
	}
	c.URL = "http://127.0.0.1:1/"
	if got, _ := c.Checkout(sum(t, 650, "EUR")); got.Script != "http://127.0.0.1:1/endive/stripe.js" {
		t.Errorf("for tests: %q", got.Script)
	}
}
