// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/mailserver"
	"github.com/yacineoualid/innkeeper/internal/mailreport"
)

// book is what a DNS answers; "?" is no answer.
type book map[string]string

func (n book) LookupNetIP(_ context.Context, network, host string) ([]netip.Addr, error) {
	if network != "ip4" {
		return nil, errors.New("not asked for IPv4")
	}
	switch a := n[host]; a {
	case "":
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	case "?":
		return nil, &net.DNSError{Err: "timed out", Name: host, IsTimeout: true}
	default:
		var out []netip.Addr
		for _, f := range strings.Fields(a) {
			out = append(out, netip.MustParseAddr(f))
		}
		return out, nil
	}
}

func TestListings(t *testing.T) {
	dns, changes, now := book{"host1.example.net": "203.0.113.5"}, 0, time.Now()
	l := &listings{
		dns: func(context.Context) finder { return dns },
		addresses: func() []netip.Addr {
			return []netip.Addr{netip.MustParseAddr("10.0.0.1"), netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("100.64.0.3"), netip.MustParseAddr("2001:db8::1"), netip.MustParseAddr("::ffff:203.0.113.5"), netip.MustParseAddr("169.254.1.1")}
		},
		now: func() time.Time { return now }, changed: func() { changes++ },
	}
	const zen, cop, psbl = "5.113.0.203.zen.spamhaus.org.", "5.113.0.203.bl.spamcop.net.", "5.113.0.203.psbl.surriel.com."
	for _, step := range []struct {
		what         string
		zen, cop, by string
		want         string
		all          bool
		changes      int
	}{
		{"on none", "", "", "", "CLEAN CLEAN CLEAN", true, 1},
		{"the same", "", "", "", "CLEAN CLEAN CLEAN", true, 1},
		{"on two", "127.0.0.2 127.0.0.9", "127.0.0.2", "", "LISTED LISTED CLEAN", true, 2},
		{"a home, and worse", "127.0.0.10 127.0.0.4", "", "", "LISTED CLEAN CLEAN", true, 3},
		{"a home", "127.0.0.11", "", "", "NO_SENDER CLEAN CLEAN", true, 4},
		{"it may not ask any longer", "127.255.255.254", "?", "", "NO_SENDER CLEAN CLEAN", false, 4},
		{"and that for days", "127.255.255.254", "?", "", "SILENT SILENT CLEAN", false, 5},
		{"somebody else answers", "198.51.100.1", "127.0.0.2", "198.51.100.1", "SILENT LISTED CLEAN", false, 6},
	} {
		if step.what == "and that for days" {
			now = now.Add(49 * time.Hour)
		}
		dns[zen], dns[cop], dns[psbl] = step.zen, step.cop, step.by
		all := l.look(bg, "host1.example.net")
		var got []string
		for _, r := range l.report() {
			if r.GetAddress() != "203.0.113.5" {
				t.Errorf("%s: asked about %s", step.what, r.GetAddress())
			}
			got = append(got, strings.TrimPrefix(r.GetState().String(), "MAIL_LIST_STATE_"))
		}
		if strings.Join(got, " ") != step.want || all != step.all || changes != step.changes {
			t.Errorf("%s: %q, all %t, after %d changes; want %q, %t, %d", step.what, got, all, changes, step.want, step.all, step.changes)
		}
	}
	if !l.look(bg, "") || len(l.report()) != 0 {
		t.Errorf("by a relay: %v", l.report())
	}
	dns["host1.example.net"] = ""
	l.addresses = func() []netip.Addr { return nil }
	if l.look(bg, "host1.example.net") {
		t.Error("nothing was asked, and that is well")
	}
}

func TestListingsAfterAStart(t *testing.T) {
	now := time.Now()
	start := func(file string) *listings {
		l := &listings{
			dns: func(context.Context) finder {
				return book{"host1.example.net": "203.0.113.5", "5.113.0.203.zen.spamhaus.org.": "127.0.0.2"}
			},
			addresses: func() []netip.Addr { return nil }, now: func() time.Time { return now }, changed: func() {}, file: file,
		}
		l.load()
		return l
	}
	says := func(l *listings) (out string) {
		for _, r := range l.report() {
			out += " " + strings.TrimPrefix(r.GetState().String(), "MAIL_LIST_STATE_")
		}
		return strings.TrimSpace(out)
	}
	file := filepath.Join(t.TempDir(), listsFile)
	const listed = "LISTED CLEAN CLEAN"
	known := func() (string, bool) { return "host1.example.net", true }
	l := start(file)
	if says(l) != "" || l.turn(bg, known) != listsEvery || says(l) != listed {
		t.Fatalf("at first: %q", says(l))
	}
	// Started again, it says the same before it has asked, or heard what it should do.
	l = start(file)
	if says(l) != listed {
		t.Errorf("after a start: %q", says(l))
	}
	if wait := l.turn(bg, func() (string, bool) { return "", false }); wait != listsFirst || says(l) != listed {
		t.Errorf("without settings: %q, and asks again in %v", says(l), wait)
	}
	// By a relay, the server's address does not matter.
	if l.turn(bg, func() (string, bool) { return "", true }); says(l) != "" || says(start(file)) != "" {
		t.Errorf("by a relay: %q", says(l))
	}
	l.turn(bg, known)
	now = now.Add(listsBelieved)
	if got := says(start(file)); got != "" {
		t.Errorf("after two days: %q", got)
	}
}

func TestReadMailReports(t *testing.T) {
	dir, now := t.TempDir(), time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	m := &mail{
		now: func() time.Time { return now }, reportsDir: dir, uses: map[string]*agentv1.MailDomainReport{}, server: &fakeMailServer{},
		names: func(_ context.Context, a string) ([]string, error) {
			if a == "198.51.100.9" {
				return []string{"mail.far.example."}, nil
			}
			return nil, &net.DNSError{IsNotFound: true}
		},
		lists: &listings{dns: func(context.Context) finder { return book{"host1.example.net": "203.0.113.5"} }, addresses: func() []netip.Addr { return nil }},
	}
	node, one := mailServerObj("host1.example.net"), mailDomainObj("d1", "example.com", "shop")
	node.GetMailServer().Relay = nil
	desired := []*agentv1.DesiredObject{node, one}
	m.useDesired(func(kind string) (out []*agentv1.DesiredObject) {
		for _, o := range desired {
			if o.GetKind() == kind {
				out = append(out, o)
			}
		}
		return out
	})
	if err := mailreport.Save(dir, &mailreport.Report{Domain: "example.com", From: "big.example", ID: "1", Begin: now.Add(-48 * time.Hour), End: now.Add(-24 * time.Hour), Rows: []mailreport.Row{
		{Address: netip.MustParseAddr("203.0.113.5"), Messages: 9, Passed: 9}, {Address: netip.MustParseAddr("198.51.100.9"), Messages: 4, Refused: 1},
	}, Connections: 3, Failed: 1, Failures: []string{"why"}}, now); err != nil {
		t.Fatal(err)
	}
	ask := func(domain string) *agentv1.AgentResponse {
		resp, _ := m.answer(bg, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadMailReports{ReadMailReports: &agentv1.ReadMailReportsRequest{Domain: domain}}})
		return resp
	}
	r := ask("example.com").GetReadMailReports()
	if s := r.GetSources(); len(s) != 2 || !s[0].GetOwn() || s[0].GetPassed() != 9 || s[0].GetName() != "" || s[1].GetOwn() || s[1].GetName() != "mail.far.example" || s[1].GetRefused() != 1 ||
		r.GetReporters()[0] != "big.example" || r.GetConnections() != 3 || r.GetConnectionsFailed() != 1 || r.GetFailures()[0] != "why" || r.GetSince().AsTime() != now.Add(-48*time.Hour) {
		t.Errorf("reports: %v", r)
	}
	for _, d := range []string{"", "other.example", "../example.com"} {
		if e := ask(d).GetError(); e.GetCode() != agentv1.AgentError_CODE_NOT_FOUND {
			t.Errorf("%q: %v", d, e)
		}
	}
	// They go with their domain, unless another project has it now.
	there := func() bool {
		_, err := os.Stat(filepath.Join(dir, "example.com"))
		return err == nil
	}
	if err := m.forgetReports("example.com", mailserver.Settings{Domains: []mailserver.Domain{{Name: "example.com"}}}); err != nil || !there() {
		t.Errorf("the reports of a domain that is still here are gone: %v", err)
	}
	one.Deleted = true
	if r := m.Delete(bg, one); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED || there() {
		t.Errorf("the domain is gone, and its reports are there: %+v", r)
	}
}
