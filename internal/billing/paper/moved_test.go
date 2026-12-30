// SPDX-License-Identifier: AGPL-3.0-only

package paper

import (
	"strings"
	"testing"
	"time"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
)

func TestMovedLetter(t *testing.T) {
	until := time.Date(2027, 1, 13, 9, 0, 0, 0, time.UTC)
	euro := func(n int64) *salesv1.Money { return &salesv1.Money{Units: n, Currency: "EUR"} }
	visa := &billingv1.Way{Kind: "card", Brand: "visa", Last4: "4242"}
	for name, c := range map[string]struct {
		m          MovedLetter
		subject    string
		has, lacks []string
	}{
		"invited": {MovedLetter{Language: "en", Link: "https://p.example/invite#token=x", Until: &until, Card: visa, Open: euro(1250), Bills: 1, Note: "We are closed on Monday.", Host: "Ada"}, "Ada: your account has a new address", []string{
			"Hello,\n\n", "It works once, until 13 January 2027:\n\nhttps://p.example/invite#token=x\n\n", "no password any more", "Your Visa card ending in 4242 came along", "Still to be paid: €12.50. You find the invoice", "\n\nWe are closed on Monday.\n\nIf something", "\n\nAda\n",
		}, []string{"already", "credit", "did not come along"}},
		"known": {MovedLetter{Language: "en", Link: "https://p.example", AskCard: true, Open: euro(1250), Bills: 3, Credit: euro(100), Host: "Ada"}, "Ada: your account has a new address", []string{
			"Sign in as you do it today:\n\nhttps://p.example\n\n", "did not come along", "Still to be paid: €12.50, for 3 invoices.", "a credit of €1.00",
		}, []string{"password", "works once", "came along. What"}},
		"in German": {MovedLetter{Language: "de", Link: "https://p.example/invite#token=x", Until: &until, Card: visa, Open: euro(1250), Bills: 2, Credit: euro(100), Host: "Ada"}, "Ada: Ihr Kundenkonto hat eine neue Adresse", []string{
			"Guten Tag,\n\n", "bis 13. Januar 2027:", "Ihre Visa-Karte mit den Endziffern 4242 ist mitgekommen", "Noch zu bezahlen: 12,50 € für 2 Rechnungen.", "Guthaben von 1,00 €",
		}, []string{"Hello", "nicht mitgekommen"}},
		"in German, with less": {MovedLetter{Language: "de", Link: "https://p.example", AskCard: true, Open: euro(1250), Bills: 1, Host: "Ada"}, "Ada: Ihr Kundenkonto hat eine neue Adresse", []string{"Melden Sie sich an wie bisher", "nicht mitgekommen", "Noch zu bezahlen: 12,50 €. Sie finden die Rechnung"}, []string{"Guthaben", "Passwort"}},
		"in another language":  {MovedLetter{Language: "fr", Link: "https://p.example", Host: "Ada"}, "Ada: your account has a new address", []string{"Hello,"}, []string{"Still to be paid", "card"}},
	} {
		subject, text := c.m.Letter()
		if subject != c.subject || strings.Contains(text, "\u00a0") || strings.Contains(text, "%!") || strings.Contains(text, "\n\n\n") {
			t.Errorf("%s: %s\n%s", name, subject, text)
		}
		for _, x := range c.has {
			if !strings.Contains(text, x) {
				t.Errorf("%s: it lacks %q:\n%s", name, x, text)
			}
		}
		for _, x := range c.lacks {
			if strings.Contains(text, x) {
				t.Errorf("%s: it has %q:\n%s", name, x, text)
			}
		}
	}
}
