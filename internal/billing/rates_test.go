// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	"github.com/yacineoualid/innkeeper/internal/money"
)

func TestInCurrency(t *testing.T) {
	h := newHarness(t)
	in := func(units int64, from, to string) (int64, error) {
		t.Helper()
		a, err := money.New(units, from)
		h.ok("make an amount", err)
		got, err := h.s.InCurrency(h.ctx, a, to)
		if err == nil && got.Currency() != to {
			t.Errorf("%s is %s", a, got)
		}
		return got.Units(), err
	}
	// Without the bank, only what is in the currency already can be said.
	if n, err := in(9_77, "EUR", "EUR"); err != nil || n != 9_77 {
		t.Errorf("euros in euros: %d, %v", n, err)
	}
	if _, err := in(9_77, "USD", "EUR"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("without a rate: %v", err)
	}
	h.bank = rates("2027-01-04", "USD", "1.25", "JPY", "160")
	h.now = h.now.Add(5 * time.Hour)
	for _, c := range []struct {
		units    int64
		from, to string
		want     int64
	}{
		{10_00, "USD", "EUR", 8_00}, {10_00, "EUR", "USD", 12_50}, {10_52, "USD", "EUR", 8_42}, {10_00, "EUR", "JPY", 1600}, {1600, "JPY", "USD", 12_50},
	} {
		if n, err := in(c.units, c.from, c.to); err != nil || n != c.want {
			t.Errorf("%d %s in %s is %d, and not %d, %v", c.units, c.from, c.to, n, c.want, err)
		}
	}
	if _, err := in(1, "EUR", "TND"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("a currency of which the bank says nothing: %v", err)
	}
}
