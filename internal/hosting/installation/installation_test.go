// SPDX-License-Identifier: AGPL-3.0-only

package installation

import (
	"strings"
	"testing"
)

func TestChecks(t *testing.T) {
	for name, c := range map[string]struct {
		check     func(string) error
		good, bad []string
	}{
		"title": {
			CheckTitle,
			[]string{"Ma boutique", `Ada's "Café" & <b>co</b> $(id)`, "店", strings.Repeat("é", 200)},
			[]string{"", "  ", strings.Repeat("é", 201), "a\nb", "a\x00b", "\xff"},
		},
		"language": {
			CheckLanguage,
			[]string{"en_US", "fr_FR", "ar", "kab", "de_DE_formal", "pt_PT_ao90"},
			[]string{"", "fr-FR", "FR", "fr_FR; id", "../fr", "--path=x", "ca_valencia_x_y"},
		},
		"user": {
			CheckAdminUser,
			[]string{"ada", "ada.lovelace", "a-b_c", "007"},
			[]string{"", "ab", "Ada", "-ada", "ada-", "a..b", "ada lovelace", "--url=x", "ada@example.com", strings.Repeat("a", 61)},
		},
		"email": {
			CheckAdminEmail,
			[]string{"ada@example.com", "ada+blog@mail.example.co.uk"},
			[]string{"", "ada", "Ada <ada@example.com>", "ada@example.com ", "a@b\nc", `"a b"@example.com`, "o'x@example.com", strings.Repeat("a", 90) + "@example.com"},
		},
	} {
		for _, s := range c.good {
			if err := c.check(s); err != nil {
				t.Errorf("%s %q: %v", name, s, err)
			}
		}
		for _, s := range c.bad {
			if c.check(s) == nil {
				t.Errorf("%s %q was taken", name, s)
			}
		}
	}
}
