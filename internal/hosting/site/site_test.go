// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"strings"
	"testing"
)

func TestCheckName(t *testing.T) {
	for name, ok := range map[string]bool{
		"blog": true, "my-shop": true, "a2b": true, strings.Repeat("a", 32): true,
		"ab": false, "Blog": false, "1blog": false, "blog-": false, "my_shop": false, strings.Repeat("a", 33): false,
	} {
		if err := CheckName(name); (err == nil) != ok {
			t.Errorf("CheckName(%q) = %v, want ok %v", name, err, ok)
		}
	}
}

func TestCleanDomain(t *testing.T) {
	for in, want := range map[string]string{
		"Example.COM": "example.com", " shop.example.com. ": "shop.example.com", "xn--bcher-kva.example": "xn--bcher-kva.example",
		"a-b.example.org": "a-b.example.org",
	} {
		if got, err := CleanDomain(in); err != nil || got != want {
			t.Errorf("CleanDomain(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "localhost", "*.example.com", "203.0.113.10", "::1", "-a.example.com", "a..example.com", "my_shop.example.com", strings.Repeat("a", 64) + ".com", strings.Repeat("a.", 127) + "com", "sslip.io", "Blog-Alice.203-0-113-10.SSLIP.io."} {
		if got, err := CleanDomain(bad); err == nil {
			t.Errorf("CleanDomain(%q) = %q, want an error", bad, got)
		}
	}
}

func TestWWWAndRoot(t *testing.T) {
	if WWW("example.com") != "www.example.com" || WWW("www.example.com") != "" {
		t.Error("WWW")
	}
	if got := DocumentRoot("alice", "blog"); got != "/home/alice/sites/blog/public" {
		t.Errorf("DocumentRoot = %q", got)
	}
}

func TestPreviewDomain(t *testing.T) {
	if got := PreviewDomain("blog", "alice", "203.0.113.10"); got != "blog-alice.203-0-113-10.sslip.io" {
		t.Errorf("PreviewDomain = %q", got)
	}
	for _, ip := range []string{"", "2001:db8::1", "not an address"} {
		if got := PreviewDomain("blog", "alice", ip); got != "" {
			t.Errorf("PreviewDomain(%q) = %q, want none", ip, got)
		}
	}
	if d, err := cleanName(PreviewDomain(strings.Repeat("a", 32), strings.Repeat("b", 16), "203.0.113.10")); err != nil || d == "" {
		t.Errorf("the longest preview domain is not a valid domain: %v", err)
	}
}
