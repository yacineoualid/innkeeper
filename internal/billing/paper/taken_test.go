// SPDX-License-Identifier: AGPL-3.0-only

package paper

import (
	"strings"
	"testing"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
)

func TestTakenLetters(t *testing.T) {
	visa := &billingv1.Way{Kind: "card", Brand: "visa", Last4: "4242"}
	two := uint32(2)
	sum := &salesv1.Money{Units: 1190, Currency: "EUR", Decimals: &two}
	for language := range languages {
		seen := map[string]bool{}
		for _, l := range []TakenLetter{
			{}, {Number: "INV-4", Sum: sum}, {Number: "INV-4", Sum: sum, Next: "see"}, {Number: "INV-4", Sum: sum, Next: "another"}, {Number: "INV-4", Sum: sum, Next: "again"},
		} {
			l.Language, l.Way, l.Host, l.Link = language, visa, "Ada Hosting", "https://panel.example.com/x"
			subject, text := l.Letter()
			all := subject + "\n" + text
			if strings.Contains(all, "%!") || seen[text] || !strings.Contains(text, "Ada Hosting\n") || !strings.Contains(text, "4242") || !strings.Contains(text, l.Link) || l.Number != "" && !strings.Contains(subject, l.Number) {
				t.Errorf("%s, %q:\n%s", language, l.Next, all)
			}
			seen[text] = true
		}
		if a := Agreement(language, "Ada Hosting"); !strings.Contains(a, "Ada Hosting") || strings.Contains(a, "%") {
			t.Errorf("%s: %s", language, a)
		}
	}
	for want, way := range map[string]*billingv1.Way{
		"Visa card ending in 4242": visa, "American Express card ending in 0005": {Kind: "card", Brand: "amex", Last4: "0005"}, "bank account ending in 3000": {Kind: "sepa_debit", Last4: "3000"},
		"PayPal account": {Kind: "paypal"}, "Revolut Pay": {Kind: "revolut_pay"}, "Some thing": {Kind: "some_thing"},
	} {
		if got := WayName("en", way); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
