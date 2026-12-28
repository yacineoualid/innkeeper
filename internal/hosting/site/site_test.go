// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"slices"
	"strings"
	"testing"
	"time"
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
	if got := DocumentRoot("alice", "blog", "public_html"); got != "/home/alice/public_html" {
		t.Errorf("DocumentRoot of a folder = %q", got)
	}
	if got := DocumentRoot("alice", "blog", ""); got != "/home/alice/sites/blog/public" {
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
	if d, err := CleanHost(PreviewDomain(strings.Repeat("a", 32), strings.Repeat("b", 16), "203.0.113.10")); err != nil || d == "" {
		t.Errorf("the longest preview domain is not a valid domain: %v", err)
	}
}

func TestPHPVersions(t *testing.T) {
	if !slices.IsSortedFunc(PHPVersions, func(a, b PHPVersion) int { return b.SecurityUntil.Compare(a.SecurityUntil) }) {
		t.Error("PHPVersions are not newest first")
	}
	if _, ok := FindPHPVersion(DefaultPHPVersion); !ok {
		t.Errorf("the default %s is not offered", DefaultPHPVersion)
	}
	v82, _ := FindPHPVersion("8.2")
	if !v82.SecuritySupported(time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC)) || v82.SecuritySupported(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Error("8.2's security support should end with 2026")
	}
	if v74, _ := FindPHPVersion("7.4"); v74.SecuritySupported(time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)) {
		t.Error("7.4 has no security support")
	}
	if _, ok := FindPHPVersion("5.6"); ok {
		t.Error("5.6 is offered")
	}
}

func TestPHPSettings(t *testing.T) {
	if err := DefaultPHPSettings.Check(); err != nil {
		t.Errorf("defaults: %v", err)
	}
	for _, bad := range []PHPSettings{
		{MemoryLimitMiB: 16, UploadMaxMiB: 64, MaxExecutionSeconds: 60},
		{MemoryLimitMiB: 256, UploadMaxMiB: 0, MaxExecutionSeconds: 60},
		{MemoryLimitMiB: 256, UploadMaxMiB: 64, MaxExecutionSeconds: 3601},
	} {
		if bad.Check() == nil {
			t.Errorf("%+v passed", bad)
		}
	}
}

func TestCheckPathPrefix(t *testing.T) {
	for _, ok := range []string{"/api", "/api/v1", "/.well-known/x", "/a-b_c~d.e", "/@user"} {
		if err := CheckPathPrefix(ok); err != nil {
			t.Errorf("CheckPathPrefix(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"", "/", "api", "/api/", "/api//v1", "/api/../x", "/./api", "/a b", "/a?b", "/a#b", "/a%2f", "/a\\b", "/caf\u00e9", "/" + strings.Repeat("a", 256)} {
		if err := CheckPathPrefix(bad); err == nil {
			t.Errorf("CheckPathPrefix(%q) passed", bad)
		}
	}
}

func TestCleanName(t *testing.T) {
	for in, want := range map[string]string{
		"Shop.example.com": "shop.example.com", " *.Shop.Example.com. ": "*.shop.example.com", "*.example.com": "*.example.com",
		"*.com": "", "*": "", "*.": "", "a.*.example.com": "", "*.*.example.com": "", "*shop.example.com": "", "*.192.0.2.1": "",
	} {
		if got, err := CleanName(in); got != want || (err == nil) != (want != "") {
			t.Errorf("CleanName(%q) = %q, %v, want %q", in, got, err, want)
		}
	}
	if _, err := CleanDomain("*.example.com"); err == nil {
		t.Error("a zone or a first domain for all names below one")
	}
}
