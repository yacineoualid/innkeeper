// SPDX-License-Identifier: AGPL-3.0-only

package maild

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/mailreport"
)

func TestReports(t *testing.T) {
	w := world("")
	w.Look = true
	f := filterOf(t, w)
	r, j := startRspamd(t)
	dir := filepath.Join(t.TempDir(), "reports")
	now := time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC)
	f.judge, f.reports = j, &reports{dir: dir, taken: &limits{within: 24 * time.Hour}, now: func() time.Time { return now }}
	p := connect(t, f)
	const (
		client = "203.0.113.5:4000"
		to     = "Mail-Reports@shop.example"
		proven = `{"score":0,"symbols":{"DMARC_POLICY_ALLOW":{"score":-0.5}}}`
		nobody = `{"score":0,"symbols":{}}`
	)
	report := func(says, domain string) string {
		return "From: noreply@big.example\nX-Test: " + says + "\nContent-Type: text/xml\n\n" +
			`<feedback><report_metadata><report_id>7</report_id><date_range><begin>1798156800</begin><end>1798243199</end></date_range></report_metadata><policy_published><domain>` + domain +
			`</domain></policy_published><record><row><source_ip>203.0.113.9</source_ip><count>3</count></row></record></feedback>` + "\n"
	}
	for _, tc := range []struct{ name, text, want string }{
		{"a report", report(proven, "shop.example"), "thrown away"},
		{"one that proves nothing", report(nobody, "shop.example"), "y550 5.7.1 Reports are taken only from"},
		{"one about another domain", report(proven, "far.example"), "y550 5.7.1 This address takes reports about shop.example only"},
		{"a letter", "From: x@far.example\nX-Test: " + proven + "\n\nhello\n", "y550 5.7.1 This address takes reports about shop.example only"},
	} {
		if got := p.send(sent{client, "", "x@big.example", []string{to}, tc.text}); !strings.HasPrefix(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	s, err := mailreport.Load(dir, "shop.example", now)
	if err != nil || len(s.Rows) != 1 || s.Rows[0].Messages != 3 || strings.Join(s.Reporters, " ") != "big.example" {
		t.Errorf("kept: %+v, %v", s, err)
	}
	if list, err := os.ReadDir(dir); err != nil || len(list) != 1 {
		t.Errorf("there are reports about %v, %v", list, err)
	}
	for _, m := range []sent{
		{client, "", "x@big.example", []string{"anna@shop.example", to}, report(proven, "shop.example")},
		{client, "", "x@big.example", []string{to, "anna@shop.example"}, report(proven, "shop.example")},
	} {
		if got := p.send(m); !strings.HasPrefix(got, "y452 4.5.3 Please send this in a message of its own") {
			t.Errorf("with others: %q", got)
		}
	}
	if got := p.send(sent{client, "anna@shop.example", "anna@shop.example", []string{to}, "From: anna@shop.example\n\nhi\n"}); !strings.HasPrefix(got, "y550 5.7.1 This address takes other providers' reports only") {
		t.Errorf("from here: %q", got)
	}
	// Postfix hears that there is such an address, and nobody else has one.
	v := mustView(t, w)
	if v.leads(to) == nil || v.report("mail-reports@far.example") || v.report("anna@shop.example") || v.box(to) {
		t.Error("the address is not told of")
	}
	r.stop()
	if got := p.send(sent{client, "", "x@big.example", []string{to}, report(proven, "shop.example")}); got != "t" {
		t.Errorf("without Rspamd: %q", got)
	}
	f.reports = nil
	if got := p.send(sent{client, "", "x@big.example", []string{to}, report(proven, "shop.example")}); !strings.HasPrefix(got, "y550 5.7.1 Reports are not read here now") {
		t.Errorf("turned off: %q", got)
	}
}
