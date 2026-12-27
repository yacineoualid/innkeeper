// SPDX-License-Identifier: AGPL-3.0-only

package stripe

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/pay"
	"github.com/yacineoualid/innkeeper/internal/pay/stripe/stripetest"
)

// paid makes a payment over 6.50 euros and pays it.
func paid(t *testing.T, s *stripetest.Server, c *Client, number string) pay.Payment {
	t.Helper()
	p, err := c.Begin(t.Context(), anOrder(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Pay(p.ID, number, true); err != nil {
		t.Fatal(err)
	}
	s.Arrive(p.ID)
	if p, err = c.Look(t.Context(), p.ID); err != nil || p.State != pay.Paid || p.Money == "" {
		t.Fatalf("not paid: %+v, %v", p, err)
	}
	return p
}

func TestRefunds(t *testing.T) {
	s, c := there(t)
	p, id := paid(t, s, c, "4242424242424242"), uuid.New()
	if _, err := c.FindRefund(t.Context(), id, p.ID); !errors.Is(err, pay.ErrGone) {
		t.Errorf("found before it was made: %v", err)
	}
	s.Fail(stripetest.Fault{Call: "POST /v1/refunds", After: true, Status: 500})
	r, err := c.GiveBack(t.Context(), id, p.ID, sum(t, 20, "EUR")) // less than a payment can be
	if err != nil || r.Ref != id || r.Payment != p.ID || r.Amount != sum(t, 20, "EUR") || r.Failed || len(s.Refunds()) != 1 {
		t.Fatalf("given back: %+v, %v, %v", r, s.Refunds(), err)
	}
	if again, err := c.FindRefund(t.Context(), id, p.ID); err != nil || again != r {
		t.Errorf("found: %+v, %v", again, err)
	}
	s.FailRefund(r.ID)
	if r, err = c.LookRefund(t.Context(), r.ID); err != nil || !r.Failed || r.Problem != "expired or canceled card" {
		t.Errorf("failed: %+v, %v", r, err)
	}
	if _, err := c.GiveBack(t.Context(), uuid.New(), p.ID, sum(t, 651, "EUR")); err == nil || errors.Is(err, pay.ErrLater) {
		t.Errorf("more than was paid: %v", err)
	}
	if _, err := c.GiveBack(t.Context(), uuid.New(), p.ID, sum(t, 0, "EUR")); !errors.Is(err, pay.ErrAmount) {
		t.Errorf("nothing: %v", err)
	}
}

func TestDisputes(t *testing.T) {
	s, c := there(t)
	look := func(id string) pay.Dispute {
		t.Helper()
		d, err := c.LookDispute(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	p := paid(t, s, c, "4242424242424242")
	id := s.Dispute(p.ID, 650, "fraudulent", true)
	if d := look(id); d.State != pay.DisputeAsked || d.Taken || d.Payment != p.ID || d.Reason != "fraudulent" || d.AnswerBy.IsZero() || d.Amount != p.Amount {
		t.Errorf("asked: %+v", d)
	}
	s.Escalate(id)
	if d := look(id); d.State != pay.DisputeOpen || !d.Taken || d.Returned {
		t.Errorf("open: %+v", d)
	}
	s.CloseDispute(id, true)
	if d := look(id); d.State != pay.DisputeWon || !d.Returned || !d.AnswerBy.IsZero() {
		t.Errorf("won: %+v", d)
	}
	p = paid(t, s, c, "DE89370400440532013000")
	if d := look(s.Dispute(p.ID, 650, "debit_not_authorized", false)); d.State != pay.DisputeLost || !d.Taken || !d.AnswerBy.IsZero() {
		t.Errorf("a debit: %+v", d)
	}
}

func TestStatement(t *testing.T) {
	now := time.Date(2027, 1, 4, 10, 0, 0, 0, time.UTC)
	s, c := thereAt(t, func() time.Time { return now })
	s.Elsewhere(10_000)
	now = now.Add(time.Hour)
	since := now
	if all, next, err := c.Statement(t.Context(), "", since); err != nil || len(all) != 0 || next != "" {
		t.Errorf("before: %v, %q, %v", all, next, err)
	}
	p := paid(t, s, c, "4242424242424242")
	all, next, err := c.Statement(t.Context(), "", since)
	want := pay.Entry{Kind: pay.EntryPayment, Amount: sum(t, 650, "EUR"), Fee: sum(t, 35, "EUR"), Source: p.Money, At: since}
	if err != nil || len(all) != 1 || next != all[0].ID {
		t.Fatalf("one entry: %+v, %v", all, err)
	}
	if want.ID = all[0].ID; all[0] != want {
		t.Errorf("%+v, want %+v", all[0], want)
	}
	for range 230 { // more than two pages
		s.Elsewhere(100)
	}
	s.Charge(99)
	id, n := s.Payout()
	got, last, err := c.Statement(t.Context(), next, since)
	if err != nil || len(got) != 232 || got[0].Kind != pay.EntryPayment || got[230].Kind != pay.EntryFee || got[231].Kind != pay.EntryPayout || got[231].Source != id || got[231].Amount != sum(t, -n, "EUR") {
		t.Fatalf("%d entries: %v", len(got), err)
	}
	if !slices.IsSortedFunc(got, func(a, b pay.Entry) int { return len(a.ID) - len(b.ID) }) {
		t.Error("not the oldest first")
	}
	if got, same, err := c.Statement(t.Context(), last, since); err != nil || len(got) != 0 || same != last {
		t.Errorf("told twice: %v, %v", got, err)
	}
	all, _, err = c.Statement(t.Context(), "", since) // from the beginning, in three pages
	if err != nil || len(all) != 233 || all[0] != want {
		t.Errorf("all of it: %d, %v", len(all), err)
	}

	if _, err := c.PartsOf(t.Context(), id); !errors.Is(err, pay.ErrLater) {
		t.Errorf("too early: %v", err)
	}
	s.Reconcile(id)
	parts, err := c.PartsOf(t.Context(), id)
	total := sum(t, 0, "EUR")
	for _, e := range parts {
		fee, _ := e.Fee.Neg()
		total, _ = total.Add(e.Amount)
		total, _ = total.Add(fee)
	}
	if err != nil || len(parts) != 233 || total != sum(t, n, "EUR") {
		t.Errorf("the payout is made of %d, %v, and should be %d: %v", len(parts), total, n, err)
	}
	if b, err := c.Balance(t.Context()); err != nil || !slices.Equal(b, []money.Amount{sum(t, 0, "EUR")}) {
		t.Errorf("all was paid out: %v, %v", b, err)
	}
	s.FailPayout(id)
	if o, err := c.LookPayout(t.Context(), id); err != nil || !o.Failed || o.Amount != sum(t, n, "EUR") || !o.Arrives.Equal(since.AddDate(0, 0, 2)) {
		t.Errorf("the payout: %+v, %v", o, err)
	}
	if b, err := c.Balance(t.Context()); err != nil || !slices.Equal(b, []money.Amount{sum(t, n, "EUR")}) {
		t.Errorf("it came back: %v, %v", b, err)
	}
}

func TestAnnounce(t *testing.T) {
	s, c := there(t)
	const name = "panel.example.com"
	s.AppleRefuses("The domain cannot be reached")
	for range 2 {
		if got, err := c.Announce(t.Context(), name); err != nil || !slices.Equal(got, []string{"Apple Pay: The domain cannot be reached"}) {
			t.Errorf("Apple does not want it: %q, %v", got, err)
		}
	}
	s.AppleRefuses("")
	if got, err := c.Announce(t.Context(), name); err != nil || len(got) != 0 {
		t.Errorf("all is well: %q, %v", got, err)
	}
	if h := s.Hosts(); !slices.Equal(h, []string{name}) {
		t.Errorf("Stripe knows %v", h)
	}
	s.TurnOff()
	if got, err := c.Announce(t.Context(), name); err != nil || len(got) != 1 {
		t.Errorf("turned off: %q, %v", got, err)
	}
}

func TestTaxes(t *testing.T) {
	s, c := there(t)
	if got, err := c.TaxStates(t.Context()); err != nil || !slices.Equal(got, []string{"NY", "TX"}) {
		t.Errorf("registered in %v, %v", got, err)
	}
	sale := pay.Sale{Currency: "USD", Lines: []string{"1100 Congress Ave"}, City: "Austin", Region: "texas", Postcode: "78701", Parts: []pay.SalePart{{Name: "1", Net: sum(t, 2000, "USD")}, {Name: "2", Net: sum(t, 5000, "USD"), ByHand: true}}}
	a, err := c.Tax(t.Context(), sale)
	if err != nil {
		t.Fatal(err)
	}
	// Texas lets a fifth of it off, and does not tax work by hand.
	want := []pay.PlaceTax{{Place: "Texas", Rate: "6.25", On: sum(t, 1600, "USD"), Tax: sum(t, 100, "USD")}, {Place: "Austin", Rate: "1", On: sum(t, 1600, "USD"), Tax: sum(t, 16, "USD")}, {Place: "Austin MTA", Rate: "1", On: sum(t, 1600, "USD"), Tax: sum(t, 16, "USD")}}
	if one, two := a.Parts["1"], a.Parts["2"]; one.Tax != sum(t, 132, "USD") || !slices.Equal(one.Places, want) || two.Tax != sum(t, 0, "USD") || len(two.Places) != 0 {
		t.Errorf("the tax: %+v", a)
	}
	id, parts, err := c.TellSale(t.Context(), a.Calculation, "INV-1 aaaa", time.Now())
	if err != nil || id == "" || len(parts) != 2 {
		t.Fatalf("told: %q, %v, %v", id, parts, err)
	}
	if again, _, err := c.TellSale(t.Context(), a.Calculation, "INV-1 aaaa", time.Now()); err != nil || again != id {
		t.Errorf("told twice at once: %q, %v", again, err)
	}
	if _, err := c.TellCredit(t.Context(), id, "INV-1 aaaa", []pay.TaxBack{{Part: parts["1"], Name: "1", Net: sum(t, 1, "USD"), Tax: sum(t, 0, "USD")}}); !errors.Is(err, pay.ErrTold) {
		t.Errorf("a reference that was used: %v", err)
	}
	back := []pay.TaxBack{{Part: parts["1"], Name: "1", Net: sum(t, 1000, "USD"), Tax: sum(t, 66, "USD")}, {Part: parts["2"], Name: "2", Net: sum(t, 5000, "USD"), Tax: sum(t, 0, "USD")}}
	if _, err := c.TellCredit(t.Context(), id, "CN-1 bbbb", back); err != nil {
		t.Error(err)
	}
	if net, tax, n := s.TaxTold(); net != 1000 || tax != 66 || n != 2 {
		t.Errorf("Stripe has %d and %d, of %d", net, tax, n)
	}

	sale.Exempt = true
	if a, err := c.Tax(t.Context(), sale); err != nil || !a.Parts["1"].Tax.IsZero() {
		t.Errorf("exempt: %+v, %v", a, err)
	}
	sale.Region, sale.Exempt = "Ohio", false
	if a, err := c.Tax(t.Context(), sale); err != nil || !a.Parts["1"].Tax.IsZero() || len(a.Parts["1"].Places) != 0 {
		t.Errorf("where the host is not registered: %+v, %v", a, err)
	}
	sale.Postcode = "00000"
	if _, err := c.Tax(t.Context(), sale); !errors.Is(err, pay.ErrAddress) {
		t.Errorf("a wrong place: %v", err)
	}
	s.TaxOff(true)
	if _, err := c.Tax(t.Context(), sale); !errors.Is(err, pay.ErrNotReady) {
		t.Errorf("not set up: %v", err)
	}
	if _, err := c.TaxStates(t.Context()); !errors.Is(err, pay.ErrNotReady) || err.Error() != "the payment service is not set up for this yet: head office" {
		t.Errorf("not set up: %v", err)
	}
	for text, want := range map[string]string{" new york ": "NY", "ny": "NY", "TX": "TX", "Bavaria": "", "": ""} {
		if got := stateOf(text); got != want {
			t.Errorf("%q is %q, not %q", text, got, want)
		}
	}
}
