// SPDX-License-Identifier: AGPL-3.0-only

package post

import (
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func TestCheckName(t *testing.T) {
	for in, want := range map[string]string{
		"anna": "anna", " Anna.Smith ": "anna.smith", "o'neil": "o'neil", "a-b_c": "a-b_c", "a--b": "a--b", "7": "7",
		"": "", "anna@example.com": "", "anna+news": "", ".anna": "", "anna.": "", "an na": "", "zoë": "", "a\"b": "", "srs0=a": "", strings.Repeat("x", 65): "", "a/b": "",
	} {
		if got, err := CheckName(in); got != want || (err != nil) != (want == "") {
			t.Errorf("%q: %q, %v", in, got, err)
		}
	}
}

func TestCheckAddress(t *testing.T) {
	for in, want := range map[string]string{
		"Anna@Example.COM": "Anna@example.com", " a+b=c@news.example.org ": "a+b=c@news.example.org", "x@xn--bcher-kva.example": "x@xn--bcher-kva.example",
		"anna": "", "anna@": "", "@example.com": "", "a b@example.com": "", "a,b@example.com": "", "a@example": "", "a@192.0.2.1": "", "a..b@example.com": "", "<a@example.com>": "",
		"a@example.com\nx": "", "|cmd@example.com": "|cmd@example.com", "\"a\"@example.com": "", strings.Repeat("x", 65) + "@example.com": "",
	} {
		if got, err := CheckAddress(in); got != want || (err != nil) != (want == "") {
			t.Errorf("%q: %q, %v", in, got, err)
		}
	}
}

func TestPasswords(t *testing.T) {
	seen := map[string]bool{}
	for range 200 {
		p := NewPassword()
		if len(p) != 23 || strings.Count(p, "-") != 3 || seen[p] || CheckPassword(p, "anna@example.com") != nil {
			t.Fatalf("made %q", p)
		}
		seen[p] = true
	}
	for p, ok := range map[string]bool{
		"correct horse battery": true, "zwölf Zeichen": true, "short": false, "aaaaaaaaaaaaaaaa": false, "121212121212": false, strings.Repeat("abcdefgh", 10): false,
		"anna@example.com": false, "example.com1!": false, "my anna likes cheese": true, "tab\tinside it all": false,
	} {
		if err := CheckPassword(p, "anna@example.com"); (err == nil) != ok {
			t.Errorf("%q: %v", p, err)
		}
	}
	h, err := HashPassword("correct horse battery")
	if err != nil || !strings.HasPrefix(h, "{BLF-CRYPT}$2a$10$") || bcrypt.CompareHashAndPassword([]byte(strings.TrimPrefix(h, "{BLF-CRYPT}")), []byte("correct horse battery")) != nil {
		t.Errorf("hash %q, %v", h, err)
	}
}

func TestNewKey(t *testing.T) {
	k, err := NewKey(time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC))
	if err != nil || k.Selector != "ik202612" || !strings.HasPrefix(k.Record, "v=DKIM1; k=rsa; p=MIIB") || !strings.HasPrefix(k.Private, "-----BEGIN PRIVATE KEY-----\n") {
		t.Errorf("made %+v, %v", k, err)
	}
}

func TestUserID(t *testing.T) {
	if id, err := UserID(100007); err != nil || id != 900000007 {
		t.Errorf("%d, %v", id, err)
	}
	for _, bad := range []uint32{0, 1000, 99999, 200000} {
		if _, err := UserID(bad); err == nil {
			t.Errorf("%d has a user for mail", bad)
		}
	}
}
