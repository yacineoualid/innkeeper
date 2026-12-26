// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"os"
	"path/filepath"
	"testing"
)

// TestTidyAccount: an account without an email address that is not whole goes, so that the
// folder's name is not taken for an address.
func TestTidyAccount(t *testing.T) {
	for _, test := range []struct {
		name  string
		email string
		files map[string]string // nil means no folder
		stays bool
	}{
		{"none yet", "", nil, false},
		{"empty", "", map[string]string{}, false},
		{"no key", "", map[string]string{"default.json": "{}"}, false},
		{"an empty key", "", map[string]string{"default.json": "{}", "default.key": ""}, false},
		{"whole", "", map[string]string{"default.json": "{}", "default.key": "k"}, true},
		{"not in use", "ada@example.com", map[string]string{}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			c := Config{Issuer: IssuerACME, ACMEDirectory: "https://ca.example/dir", Storage: t.TempDir()}
			// Where Caddy itself keeps it.
			dir := filepath.Join(c.accounts(), noEmail)
			c.ACMEEmail = test.email
			if test.files != nil {
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			for name, text := range test.files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := c.tidyAccount(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(dir); (err == nil) != test.stays {
				t.Errorf("the folder stays: %t, want %t", err == nil, test.stays)
			}
		})
	}
}
