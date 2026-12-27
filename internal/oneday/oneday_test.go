// SPDX-License-Identifier: AGPL-3.0-only

package oneday

import (
	"strings"
	"testing"
)

func TestIs(t *testing.T) {
	for email, want := range map[string]bool{
		"x@mailinator.com": true, "x@guerrillamail.com": true, " X@YopMail.com ": true, "x@some.mailinator.com": true,
		"anna@example.com": false, "anna@gmail.com": false, "anna@gmx.de": false, "anna@duck.com": false, "anna@mozmail.com": false, "anna@privaterelay.appleid.com": false,
		"": false, "anna": false, "mailinator.com": false, "x@notmailinator.company": false,
	} {
		if Is(email) != want {
			t.Errorf("Is(%q) = %v", email, !want)
		}
	}
	// Whoever fetches a new list sees at once if it is something else.
	if n := len(domains()); n < 10_000 {
		t.Errorf("only %d domains", n)
	}
	for d := range domains() {
		if d != strings.ToLower(d) || !strings.Contains(d, ".") || strings.ContainsAny(d, " \t@/#") {
			t.Errorf("%q is no domain", d)
		}
	}
}
