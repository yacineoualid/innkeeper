// SPDX-License-Identifier: AGPL-3.0-only

package mailreport

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const dmarcReport = `<?xml version="1.0" encoding="windows-1252" ?>
<feedback>
  <report_metadata>
    <org_name>google.com</org_name>
    <report_id>12345</report_id>
    <date_range><begin>1798156800</begin><end>1798243199</end></date_range>
  </report_metadata>
  <policy_published><domain>Example.com</domain><p>none</p></policy_published>
  <record>
    <row><source_ip>203.0.113.5</source_ip><count>7</count>
      <policy_evaluated><disposition>none</disposition><dkim>pass</dkim><spf>fail</spf></policy_evaluated></row>
    <identifiers><header_from>example.com</header_from></identifiers>
  </record>
  <record>
    <row><source_ip>198.51.100.9</source_ip><count>30</count>
      <policy_evaluated><disposition>quarantine</disposition><dkim>fail</dkim><spf>fail</spf></policy_evaluated></row>
  </record>
  <record>
    <row><source_ip>203.0.113.5</source_ip><count>1</count>
      <policy_evaluated><disposition>none</disposition><dkim>fail</dkim><spf>pass</spf></policy_evaluated></row>
  </record>
  <record><row><source_ip>nobody</source_ip><count>1</count></row></record>
</feedback>`

const tlsText = `{"organization-name":"Google Inc.","date-range":{"start-datetime":"2026-12-24T00:00:00Z","end-datetime":"2026-12-24T23:59:59Z"},
"report-id":"2026-12-24T00:00:00Z_example.com","policies":[{"policy":{"policy-type":"no-policy-found","policy-domain":"example.com"},
"summary":{"total-successful-session-count":40,"total-failure-session-count":2},
"failure-details":[{"result-type":"certificate-expired","receiving-mx-hostname":"host1.example.net","failed-session-count":2}]}]}`

func gz(text string) string {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	_, _ = w.Write([]byte(text))
	_ = w.Close()
	return b.String()
}

func zipped(names ...string) string {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for i := 0; i < len(names); i += 2 {
		f, _ := w.Create(names[i])
		_, _ = f.Write([]byte(names[i+1]))
	}
	_ = w.Close()
	return b.String()
}

func attached(kind, data string) string {
	return "From: reports@google.com\r\nContent-Type: multipart/mixed; boundary=\"b\"\r\n\r\n--b\r\nContent-Type: text/plain\r\n\r\n{This is a report\r\n--b\r\n" +
		"Content-Type: " + kind + "\r\nContent-Transfer-Encoding: base64\r\n\r\n" + base64.StdEncoding.EncodeToString([]byte(data)) + "\r\n--b--\r\n"
}

func TestRead(t *testing.T) {
	const both = "example.com 12345 2026-12-25 198.51.100.9:30/0/30 203.0.113.5:8/8/0"
	for name, tc := range map[string]struct{ message, want string }{
		"gzip":                 {attached(`application/gzip; name="google.com!example.com!1!2.xml.gz"`, gz(dmarcReport)), both},
		"zip":                  {attached("application/zip", zipped("readme.txt", "hi", "a.xml", dmarcReport)), both},
		"as it is":             {attached("text/xml", dmarcReport), both},
		"with another name":    {attached("application/octet-stream", gz(dmarcReport)), both},
		"the whole message":    {"Content-Type: application/zip; name=x.zip\r\nContent-Transfer-Encoding: base64\r\n\r\n" + base64.StdEncoding.EncodeToString([]byte(zipped("a.xml", dmarcReport))), both},
		"TLS":                  {attached("application/tlsrpt+gzip", gz(tlsText)), "example.com 2026-12-24T00:00:00Z_example.com 2026-12-24 40+2 certificate-expired at host1.example.net"},
		"TLS as it is":         {attached("application/tlsrpt+json", tlsText), "example.com 2026-12-24T00:00:00Z_example.com 2026-12-24 40+2 certificate-expired at host1.example.net"},
		"a letter":             {"Content-Type: text/plain\r\n\r\n<feedback>", "there is no report"},
		"none":                 {attached("image/png", "\x89PNG"), "there is no report"},
		"nothing":              {"", "EOF"},
		"half of one":          {attached("text/xml", dmarcReport[:500]), "a DMARC report: "},
		"about nobody":         {attached("text/xml", strings.Replace(dmarcReport, "Example.com", "", 1)), "a report about no domain"},
		"about no time":        {attached("text/xml", strings.Replace(dmarcReport, "1798156800", "5", 1)), "a report about no time"},
		"a bomb":               {attached("application/gzip", gz(strings.Repeat("<a>", 1<<23))), "it is too long"},
		"a broken gzip":        {attached("application/gzip", "\x1f\x8bxxxxxxxxxxxxxxxxxxx"), "gzip"},
		"parts without an end": {"Content-Type: multipart/mixed; boundary=b\r\n\r\n" + strings.Repeat("--b\r\nContent-Type: image/png\r\n\r\nx\r\n", 100) + "--b--\r\n", "there is no report"},
	} {
		r, err := Read(strings.NewReader(tc.message))
		got := fmt.Sprint(err)
		if err == nil {
			got = fmt.Sprintf("%s %s %s", r.Domain, r.ID, r.Begin.Format(time.DateOnly))
			for _, row := range r.Rows {
				got += fmt.Sprintf(" %s:%d/%d/%d", row.Address, row.Messages, row.Passed, row.Refused)
			}
			if r.Connections > 0 {
				got += fmt.Sprintf(" %d+%d %s", r.Connections-r.Failed, r.Failed, strings.Join(r.Failures, ", "))
			}
		}
		if err == nil && got != tc.want || err != nil && !strings.Contains(got, tc.want) {
			t.Errorf("%s: %s, want %s", name, got, tc.want)
		}
	}
	if w := word(" a\nb\x00\u202ec\xff" + strings.Repeat("x", 300)); !strings.HasPrefix(w, "a b  c?x") || len(w) > maxWord+3 {
		t.Errorf("a word: %q", w)
	}
}

func TestStore(t *testing.T) {
	dir, now := t.TempDir(), time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC)
	save := func(from, text string, at time.Time) error {
		t.Helper()
		r, err := Read(strings.NewReader(attached("text/xml", text)))
		if err != nil {
			t.Fatal(err)
		}
		r.From = from
		return Save(dir, r, at)
	}
	for _, from := range []string{"google.com", "google.com", "yahoo.com"} { // twice the same
		if err := save(from, dmarcReport, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := save("google.com", tlsText, now); err != nil {
		t.Fatal(err)
	}
	// What nobody wrote there but somebody else.
	own := filepath.Join(dir, "example.com")
	for name, text := range map[string]string{"a.json": "{", "b.json": `{"domain":"other.example","rows":[{"address":"192.0.2.1","messages":5}],"end":"2026-12-25T00:00:00Z"}`, "c.txt": "x"} {
		if err := os.WriteFile(filepath.Join(own, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(own, "d.json")); err != nil {
		t.Fatal(err)
	}
	s, err := Load(dir, "example.com", now)
	if err != nil || strings.Join(s.Reporters, " ") != "google.com yahoo.com" || len(s.Rows) != 2 || s.Rows[0].Messages != 60 || s.Rows[0].Refused != 60 || s.Rows[1].Messages != 16 || s.Rows[1].Passed != 16 ||
		s.Connections != 42 || s.Failed != 2 || len(s.Failures) != 1 || s.Since.Format(time.DateOnly) != "2026-12-24" || s.Until.Format(time.DateOnly) != "2026-12-25" {
		t.Errorf("%+v, %v", s, err)
	}
	if s, err := Load(dir, "empty.example", now); err != nil || len(s.Reporters) != 0 {
		t.Errorf("of nobody: %+v, %v", s, err)
	}
	if s, err := Load(dir, "example.com", now.Add(40*24*time.Hour)); err != nil || len(s.Rows) != 0 {
		t.Errorf("after 40 days: %+v, %v", s, err)
	}
	if err := save("late.example", dmarcReport, now.Add(40*24*time.Hour)); err == nil {
		t.Error("one of long ago is kept")
	}
	if err := Save(dir, &Report{Domain: "../x", Begin: now, End: now}, now); err == nil {
		t.Error("a domain that is a path")
	}
	// As many as there may be; one that is there can come again.
	for i := range maxReports {
		if err := os.WriteFile(filepath.Join(own, fmt.Sprintf("n%d.json", i)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := save("new.example", dmarcReport, now); !errors.Is(err, ErrFull) {
		t.Errorf("one more: %v", err)
	}
	if err := save("google.com", dmarcReport, now); err != nil {
		t.Errorf("the same again: %v", err)
	}
	// Old ones make room.
	old := time.Now().Add(-31 * 24 * time.Hour)
	for i := range maxReports {
		if err := os.Chtimes(filepath.Join(own, fmt.Sprintf("n%d.json", i)), old, old); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := clean(own, time.Now()); err != nil || n > 10 {
		t.Errorf("%d are left, %v", n, err)
	}
	if err := Forget(dir, "example.com"); err != nil || exists(own) {
		t.Errorf("forgotten: %v", err)
	}
	if err := Forget(dir, ".."); err == nil {
		t.Error("everything can be forgotten")
	}
}
