// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"strings"
	"testing"

	"github.com/yacineoualid/innkeeper/internal/pay"
)

// TestSigns: one that is grave is enough, or two others.
func TestSigns(t *testing.T) {
	fine := known{country: "DE", email: "anna@example.com", domain: "tulips.example", seen: pay.Seen{Card: "x", Country: "DE"}, refusals: 2, fromThere: 1, withCard: 1}
	for _, c := range []struct {
		name   string
		change func(*known)
		// want are words of the signs, in their order.
		want []string
	}{
		{"nothing", func(*known) {}, nil},
		{"no card", func(k *known) { k.seen = pay.Seen{} }, nil},
		{"on the list", func(k *known) { k.unwelcome = true }, []string{"on your list"}},
		{"risky", func(k *known) { k.seen.Risky = true }, []string{"Stripe takes"}},
		{"wrong code", func(k *known) { k.seen.WrongCode = true }, []string{"back of the card"}},
		{"took money back", func(k *known) { k.tookBack = true }, []string{"took a payment back"}},
		{"address for a day", func(k *known) { k.email = "x@mailinator.com" }, []string{"use for a day"}},
		{"the third from there", func(k *known) { k.fromThere = 2 }, []string{"2 others ordered from the same internet connection"}},
		{"the third with the card", func(k *known) { k.withCard = 2 }, []string{"2 others ordered with the same card"}},
		{"a false name", func(k *known) { k.domain = "paypal-help.example" }, []string{"the name of PayPal"}},
		{"another country alone", func(k *known) { k.seen.Country = "CA" }, nil},
		{"prepaid alone", func(k *known) { k.seen.Prepaid = true }, nil},
		{"another postcode alone", func(k *known) { k.seen.WrongPostcode = true }, nil},
		{"many tries alone", func(k *known) { k.refusals = 5 }, nil},
		{"two of these", func(k *known) { k.seen.Country, k.seen.Prepaid = "CA", true }, []string{"another country (Canada) than the address (Germany)", "prepaid"}},
		{"two others of these", func(k *known) { k.seen.WrongPostcode, k.refusals = true, 3 }, []string{"another postcode", "3 tries"}},
		{"a grave one, and one of these", func(k *known) { k.seen.Risky, k.seen.Prepaid = true, true }, []string{"Stripe takes", "prepaid"}},
	} {
		k := fine
		c.change(&k)
		got := k.signs()
		if len(got) != len(c.want) {
			t.Errorf("%s: %q", c.name, got)
			continue
		}
		for i, w := range c.want {
			if !strings.Contains(got[i], w) {
				t.Errorf("%s: %q, want %q", c.name, got[i], w)
			}
		}
	}
}

func TestDomainsOf(t *testing.T) {
	for email, want := range map[string]string{"x@a.b.example.com": "a.b.example.com b.example.com example.com com", "x": "", "": ""} {
		if got := strings.Join(domainsOf(email), " "); got != want {
			t.Errorf("domainsOf(%q) = %q, want %q", email, got, want)
		}
	}
}
