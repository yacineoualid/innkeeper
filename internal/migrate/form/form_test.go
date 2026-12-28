// SPDX-License-Identifier: AGPL-3.0-only

package form

import (
	"strings"
	"testing"
)

func TestShape(t *testing.T) {
	d := NewData()
	d.Owner("anna", "/home/anna")
	for in, want := range map[string]string{
		"":                                 "empty",
		"0":                                "0",
		"10240":                            "number of 5 digits",
		"-3.50":                            "number with 2 decimals",
		"unlimited":                        "unlimited",
		"anna":                             "(user)",
		"anna_shop":                        "(user)_...",
		"Shop.Example.com":                 "domain",
		"abcdefghi.com":                    "domain", // thirteen letters, as an old hash has
		"quota.json":                       "word of up to 16 letters",
		"_wildcard_.example.com":           "domain",
		"a.example.com b.example.com":      "domains, up to 2",
		"anna@example.com":                 "address",
		"192.0.2.1":                        "IPv4 address",
		"2001:db8::1":                      "IPv6 address",
		"/home/anna/public_html":           "path in the home",
		"/home/annabel/public_html":        "path in /home",
		"/usr/local/bin/x":                 "path in /usr",
		"/bin/bash":                        "/bin/bash",
		"/srv/x":                           "path elsewhere",
		"ea-php82":                         "ea-php82",
		"application/x-httpd-ea-php74":     "application/x-httpd-ea-php74",
		"$6$salt$hash":                     "hash, sha512-crypt",
		"!!$6$salt$hash":                   "hash, sha512-crypt, locked",
		"2026-12-28":                       "date",
		"2026-12-28 10:11:12":              "date and time",
		"https://example.com/anna?x=1":     "URL",
		"a:1:{i:0;s:4:\"anna\";}":          "written by serialize()",
		`{"name": "Anna"}`:                 "JSON",
		"0123456789abcdef0123456789":       "code, hexadecimal, up to 32 letters",
		"QW5uYSBpcyBub3QgaGVyZSB0b2RheQ==": "code, base64, up to 32 letters",
		"Anna":                             "word of up to 4 letters",
		"Anna is not here":                 "text, up to 4 words",
		"\xff\xfe":                         "bytes that are no text",
	} {
		if got := d.Shape(in); got != want {
			t.Errorf("Shape(%q) = %q, not %q", in, got, want)
		}
	}
	if got := Hash("Sunday-Morning"); got != "not a hash that we know" {
		t.Errorf("a password is described as %q", got)
	}
	if got := d.Version("11.130.0.5"); got != "version 11.130.0.5" {
		t.Errorf("a version is %q", got)
	}
}

func TestKey(t *testing.T) {
	d := NewData()
	d.Owner("anna", "/home/anna")
	for in, want := range map[string]string{
		"DNS": "DNS", "DNS12": "DNS(number)", "anna": "(user)", "anna_shop": "(user)_(name)", "example.com.db": "(domain).db",
		"example.com_SSL": "(domain)_SSL", "42": "(number)", "a@example.com": "(address)", "anna_shop.sql": "(user)_(name).sql",
		"a\x1b[31m": "(not a word)", "": "(empty)", strings.Repeat("ab ", 40): "(a long word)",
	} {
		if got := d.Key(in); got != want {
			t.Errorf("Key(%q) = %q, not %q", in, got, want)
		}
	}
	if len(d.unknown) != 0 {
		t.Errorf("words that need no rule are kept: %v", d.unknown)
	}
	if got := d.Key("NEW_FIELD"); got != unknownFrom+"NEW_FIELD"+unknownTo || !d.unknown["NEW_FIELD"] {
		t.Errorf("an unknown word is %q", got)
	}
}

func TestOrdinaryNamesHideNothing(t *testing.T) {
	r := NewReport()
	for range Least {
		d := NewData()
		d.Name("mailbox@example.com") // a mailbox that is called so
		d.Saw(Place("cp", d.Key("NEW_MAILBOX_KIND")), "yes")
		r.Add(d)
	}
	var b strings.Builder
	if err := r.Write(&b); err != nil {
		t.Fatal(err)
	}
	// "example" is ordinary, too.
	if !strings.Contains(b.String(), `cp > "NEW_MAILBOX_KIND" [all]: yes`) {
		t.Errorf("a mailbox called mailbox hides a field:\n%s", b.String())
	}
}

func TestRough(t *testing.T) {
	for n, want := range map[int]string{0: "none", 3: "few", 11: "some", 51: "most", 100: "all"} {
		if got := share(n, 100); got != want {
			t.Errorf("%d of 100 is %q", n, got)
		}
	}
	for n, want := range map[int64]string{0: "0", 1: "1", 2: "1 to 10", 10: "1 to 10", 11: "10 to 100", 4321: "1,000 to 10,000", 1e6: "100,000 to 1,000,000"} {
		if got := Steps(n); got != want {
			t.Errorf("Steps(%d) = %q, not %q", n, got, want)
		}
	}
}

// TestWordsAreNoNames keeps the list to what software is called.
func TestWordsAreNoNames(t *testing.T) {
	for _, w := range Words() {
		if strings.Contains(w, "@") && !strings.HasPrefix(w, "@") {
			t.Errorf("%q looks like somebody's address", w)
		}
		for _, end := range []string{".com", ".net", ".org", ".de", ".uk", ".eu", ".io"} {
			if strings.HasSuffix(w, end) {
				t.Errorf("%q looks like somebody's domain", w)
			}
		}
	}
}
