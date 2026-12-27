// SPDX-License-Identifier: AGPL-3.0-only

package customers

import (
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// TestLetterForAnOrder: whoever ordered in the shop is invited by nobody, and reads that in
// their language.
func TestLetterForAnOrder(t *testing.T) {
	inv := db.InvitationToEmailRow{OrganizationName: "Anna Müller", Kind: "customer", Role: auth.CustomerOwner, OrderNumber: "B7K2-9QXM", Host: "Ada Hosting", ExpiresAt: time.Date(2027, 1, 11, 10, 0, 0, 0, time.UTC)}
	for language, want := range map[string]string{"en": "Your panel at Ada Hosting", "de": "Ihr Kundenbereich bei Ada Hosting", "": "Your panel at Ada Hosting"} {
		inv.OrderLanguage = language
		subject, text := letter(inv, "https://panel.example.com/invite#token=x")
		if subject != want {
			t.Errorf("%q: the subject is %q", language, subject)
		}
		for _, w := range []string{"B7K2-9QXM", "Ada Hosting", "2027-01-11, 10:00 UTC", "https://panel.example.com/invite#token=x"} {
			if !strings.Contains(text, w) {
				t.Errorf("%q: it does not say %q: %s", language, w, text)
			}
		}
	}
}
