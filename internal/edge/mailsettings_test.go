// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
)

func TestServeMail(t *testing.T) {
	m := &edgeapi.Mail{Domain: "example.com", Server: "host1.example.net"}
	// status and headers of an answer, without its body, which comes beside it.
	type answer struct {
		StatusCode int
		Header     http.Header
	}
	get := func(method, target string) (answer, string) {
		t.Helper()
		w := httptest.NewRecorder()
		if err := serveMail(w, httptest.NewRequest(method, "https://autoconfig.example.com"+target, nil), m); err != nil {
			t.Fatal(err)
		}
		return answer{w.Code, w.Header()}, w.Body.String()
	}
	wellFormed := func(body string) {
		t.Helper()
		d := xml.NewDecoder(strings.NewReader(body))
		for {
			if _, err := d.Token(); errors.Is(err, io.EOF) {
				return
			} else if err != nil {
				t.Fatalf("%v in\n%s", err, body)
			}
		}
	}
	for _, p := range []string{"/mail/config-v1.1.xml?emailaddress=anna%40example.com", "/.well-known/autoconfig/mail/config-v1.1.xml"} {
		res, body := get("GET", p)
		wellFormed(body)
		if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "text/xml; charset=utf-8" || strings.Count(body, "<hostname>host1.example.net</hostname>") != 3 ||
			!strings.Contains(body, "<port>993</port>") || !strings.Contains(body, "<port>465</port>") || !strings.Contains(body, "<username>%EMAILADDRESS%</username>") || !strings.Contains(body, `id="example.com"`) {
			t.Errorf("%s: %d\n%s", p, res.StatusCode, body)
		}
	}

	res, body := get("GET", "/")
	if res.StatusCode != http.StatusOK || !strings.Contains(body, "Your mailbox at example.com") || !strings.Contains(body, "host1.example.net, port 993, SSL/TLS") || strings.Contains(body, "{{") || strings.Contains(body, `role="alert"`+">") ||
		!strings.Contains(res.Header.Get("Content-Security-Policy"), "default-src 'none'; style-src 'sha256-") || !strings.Contains(res.Header.Get("Content-Security-Policy"), "form-action 'self'") {
		t.Errorf("the page: %d %v\n%s", res.StatusCode, res.Header, body)
	}

	// The code for a phone leads to it with the address filled in: one of this domain, and nothing else.
	if _, body := get("GET", "/?address=Lea%40Example.com"); !strings.Contains(body, `value="lea@example.com"`) {
		t.Errorf("the page with an address:\n%s", body)
	}
	for _, bad := range []string{"lea@far.example", `"><script>@example.com`, "Lea <lea@example.com>"} {
		if res, other := get("GET", "/?address="+url.QueryEscape(bad)); res.StatusCode != http.StatusOK || other != body {
			t.Errorf("%q changes the page: %d\n%s", bad, res.StatusCode, other)
		}
	}

	res, body = get("GET", "/profile?address="+url.QueryEscape("Anna.O'Neil@Example.com"))
	wellFormed(body)
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "application/x-apple-aspen-config" || res.Header.Get("Content-Disposition") != `attachment; filename="example.com.mobileconfig"` ||
		strings.Count(body, "anna.o&#39;neil@example.com") != 7 || strings.Count(body, "<string>host1.example.net</string>") != 2 || strings.Contains(body, "{{") {
		t.Errorf("a profile: %d %v\n%s", res.StatusCode, res.Header, body)
	}
	if _, again := get("GET", "/profile?address="+url.QueryEscape("anna.o'neil@example.com")); again != body {
		t.Error("the same address has another profile")
	}
	if _, other := get("GET", "/profile?address=bert%40example.com"); strings.Contains(other, stableUUID("mail", "anna.o'neil@example.com")) {
		t.Error("two addresses have the same profile")
	}
	for _, bad := range []string{"", "anna", "anna@far.example", "<script>@example.com", "Anna <anna@example.com>", "a@b@example.com", "anna@sub.example.com", strings.Repeat("a", 250) + "@example.com", "anna@example.com\n<x>"} {
		res, body := get("GET", "/profile?address="+url.QueryEscape(bad))
		if res.StatusCode != http.StatusBadRequest || !strings.Contains(body, `<p role="alert">Enter your whole address, such as anna@example.com.</p>`) || strings.Contains(body, "<script>") {
			t.Errorf("%q: %d\n%s", bad, res.StatusCode, body)
		}
	}
	if res, _ := get("GET", "/nothing"); res.StatusCode != http.StatusNotFound {
		t.Errorf("no such page: %d", res.StatusCode)
	}
	if res, body := get("HEAD", "/"); res.StatusCode != http.StatusOK || body != "" {
		t.Errorf("HEAD: %d %q", res.StatusCode, body)
	}
	if res, _ := get("POST", "/profile"); res.StatusCode != http.StatusMethodNotAllowed || res.Header.Get("Allow") != "GET, HEAD" {
		t.Errorf("POST: %d", res.StatusCode)
	}
}

func TestMailRoutes(t *testing.T) {
	good := Route{Host: "autoconfig.example.com", Mail: &edgeapi.Mail{Domain: "example.com", Server: "host1.example.net"}}
	if err := CheckRoutes([]Route{good}); err != nil {
		t.Error(err)
	}
	for what, bad := range map[string]Route{
		"without a server":   {Host: "a.example.com", Mail: &edgeapi.Mail{Domain: "example.com"}},
		"with a backend too": {Host: "a.example.com", Mail: good.Mail, Backend: "127.0.0.1:80"},
		"with a lock":        {Host: "a.example.com", Mail: good.Mail, Lock: strings.Repeat("a", 64)},
		"in capitals":        {Host: "a.example.com", Mail: &edgeapi.Mail{Domain: "Example.com", Server: "host1.example.net"}},
	} {
		if CheckRoutes([]Route{bad}) == nil {
			t.Errorf("a route %s is let in", what)
		}
	}
	table := NewTable()
	table.Replace([]Route{good})
	if got := table.Routes(); len(got) != 1 || !got[0].Equal(good) || got[0].Equal(Route{Host: good.Host, Mail: &edgeapi.Mail{Domain: "example.com", Server: "x"}}) {
		t.Errorf("the table has %+v", got)
	}
	if !table.Has("autoconfig.example.com") {
		t.Error("the name gets no certificate")
	}
}
