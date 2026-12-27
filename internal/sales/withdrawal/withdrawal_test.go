// SPDX-License-Identifier: AGPL-3.0-only

package withdrawal

import (
	"strings"
	"testing"
)

var about = About{Name: "Ada Hosting GmbH", Address: "Musterstraße 1, 10115 Berlin, Germany", Phone: "+49 30 123456", Email: "hello@example.com", URL: "https://panel.example.com/withdraw"}

// TestFor has the sentences of the law word for word, with who sells filled in.
func TestFor(t *testing.T) {
	for language, want := range map[string][]string{
		"en": {
			"you must inform us (Ada Hosting GmbH, Musterstraße 1, 10115 Berlin, Germany, +49 30 123456, hello@example.com) of your decision to withdraw from this contract by an unequivocal statement",
			"The withdrawal period will expire after 14 days from the day of the conclusion of the contract.",
			"You can also exercise your right of withdrawal online at https://panel.example.com/withdraw. If you use this online feature, we will send you an acknowledgement of receipt",
			"If you requested to begin the performance of services during the withdrawal period, you shall pay us an amount which is in proportion",
			"- To Ada Hosting GmbH, Musterstraße 1, 10115 Berlin, Germany, hello@example.com:",
		},
		"de": {
			"müssen Sie uns (Ada Hosting GmbH, Musterstraße 1, 10115 Berlin, Germany, +49 30 123456, hello@example.com) mittels einer eindeutigen Erklärung",
			"Die Widerrufsfrist beträgt vierzehn Tage ab dem Tag des Vertragsabschlusses.",
			"Sie können Ihr Widerrufsrecht auch online unter https://panel.example.com/withdraw ausüben.",
			"Haben Sie verlangt, dass die Dienstleistungen während der Widerrufsfrist beginnen soll, so haben Sie uns einen angemessenen Betrag zu zahlen",
			"- An Ada Hosting GmbH, Musterstraße 1, 10115 Berlin, Germany, hello@example.com:",
		},
	} {
		got, ok := For(language, about)
		if !ok || got.Name == "" {
			t.Fatalf("%s: %v, %v", language, got.Name, ok)
		}
		for _, w := range want {
			if !strings.Contains(got.Body, w) {
				t.Errorf("%s does not say %q", language, w)
			}
		}
		if strings.ContainsAny(got.Body, "[]") {
			t.Errorf("%s has a blank that nobody filled in", language)
		}
	}
	if _, ok := For("fr", about); ok {
		t.Error("there is one in French")
	}
}

// Whoever has no telephone has no empty place in the text either.
func TestForWithoutTelephone(t *testing.T) {
	a := about
	a.Phone = ""
	got, _ := For("en", a)
	if !strings.Contains(got.Body, "(Ada Hosting GmbH, Musterstraße 1, 10115 Berlin, Germany, hello@example.com)") {
		t.Error("it has a hole where the telephone number would be")
	}
}
