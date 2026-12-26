// SPDX-License-Identifier: AGPL-3.0-only

package post

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"testing"
)

// book is a DNS: "example.com TXT" is a list, and "example.com" an address.
type book map[string][]string

func (b book) get(key string) ([]string, error) {
	if len(b[key]) == 0 {
		return nil, &net.DNSError{IsNotFound: true}
	}
	if b[key][0] == "?" {
		return nil, errors.New("i/o timeout")
	}
	return b[key], nil
}

func (b book) LookupTXT(_ context.Context, name string) ([]string, error) {
	return b.get(name + " TXT")
}

func (b book) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	var out []*net.MX
	list, err := b.get(name + " MX")
	for _, h := range list {
		out = append(out, &net.MX{Host: h + ".", Pref: 10})
	}
	return out, err
}

func (b book) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	var out []netip.Addr
	list, err := b.get(host)
	for _, a := range list {
		out = append(out, netip.MustParseAddr(a))
	}
	return out, err
}

func TestRecords(t *testing.T) {
	var got []string
	for _, r := range Records("example.com", "host1.example.net", nil, "ik202612", "v=DKIM1; k=rsa; p=AAAA", false, true) {
		got = append(got, r.Name+" "+r.Type+" "+r.Data)
	}
	if want := `example.com MX 10 host1.example.net.
example.com TXT v=spf1 a:host1.example.net ~all
ik202612._domainkey.example.com TXT v=DKIM1; k=rsa; p=AAAA
_dmarc.example.com TXT v=DMARC1; p=none; rua=mailto:mail-reports@example.com
_imaps._tcp.example.com SRV 0 1 993 host1.example.net.
_submissions._tcp.example.com SRV 0 1 465 host1.example.net.
_pop3s._tcp.example.com SRV 10 1 995 host1.example.net.
autoconfig.example.com CNAME host1.example.net.
_smtp._tls.example.com TXT v=TLSRPTv1; rua=mailto:mail-reports@example.com
webmail.example.com CNAME host1.example.net.`; strings.Join(got, "\n") != want {
		t.Errorf("records\n%s", strings.Join(got, "\n"))
	}
	for text, want := range map[string]bool{"v=DMARC1; p=reject": true, "v=DMARC1;p=none": true, "v=DMARC10; p=none": false, "p=none": false} {
		if IsDMARC(text) != want {
			t.Errorf("%q is DMARC: %v", text, !want)
		}
	}
	refuse := Records("example.com", "host1.example.net", nil, "ik202612", "", true, false)[3].Data
	if refuse != "v=DMARC1; p=reject; rua=mailto:mail-reports@example.com" {
		t.Errorf("a domain that has fakes refused: %s", refuse)
	}
	for record, want := range map[string][2]bool{
		refuse: {true, true},
		"v=DMARC1; P=Quarantine; rua=mailto:x@far.example, mailto:Mail-Reports@example.com!10m": {true, true},
		"v=DMARC1; p=none; sp=reject":                                {false, false},
		"v=DMARC1; p=none; rua=mailto:mail-reports@example.com.evil": {false, false},
		"v=DMARC1": {false, false},
	} {
		if got := [2]bool{Refuses(record), ReportsHere(record, "example.com")}; got != want {
			t.Errorf("%q refuses and reports here: %v, want %v", record, got, want)
		}
	}
	if !IsTLSReports("v=TLSRPTv1;rua=mailto:x@y.example") || IsTLSReports("v=TLSRPTv10") {
		t.Error("what a record for reports about encryption is")
	}
}

func TestAddSPF(t *testing.T) {
	for in, want := range map[string]string{
		"v=spf1 include:_spf.google.com ~all":     "v=spf1 include:_spf.google.com a:h.example ~all",
		"v=spf1 mx -all":                          "v=spf1 mx a:h.example -all",
		"v=spf1":                                  "v=spf1 a:h.example",
		"v=spf1 mx":                               "v=spf1 mx a:h.example",
		"v=spf1 mx redirect=_spf.example.org":     "v=spf1 mx a:h.example redirect=_spf.example.org",
		"v=spf1 a:h.example ~all":                 "v=spf1 a:h.example ~all",
		"v=spf1  ip4:192.0.2.0/24   +a:h.example": "v=spf1  ip4:192.0.2.0/24   +a:h.example",
	} {
		if got := AddSPF(in, Senders("h.example", nil)); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestSendersOfARelay(t *testing.T) {
	relay := Senders("h.example", []string{"include:relay.example"})
	if got := Records("example.com", "h.example", relay[1:], "ik1", "k", false, false)[1].Data; got != "v=spf1 a:h.example include:relay.example ~all" {
		t.Errorf("the record is %q", got)
	}
	if got := AddSPF("v=spf1 a:h.example -all", relay); got != "v=spf1 a:h.example include:relay.example -all" {
		t.Errorf("with the relay: %q", got)
	}
	if HasSenders("v=spf1 a:h.example -all", relay) || !HasSenders("v=spf1 +include:relay.example a:h.example -all", relay) {
		t.Error("does not see which senders a record has")
	}
}

func TestMaySend(t *testing.T) {
	dns := book{
		"h.example": {"192.0.2.10", "2001:db8::10"}, "mail.old.example": {"198.51.100.1"}, "near.example": {"192.0.2.99"},
		"example.com MX": {"mail.old.example", "h.example"}, "silent.example": {"?"}, "silent.example TXT": {"?"},
		"_spf.good.example TXT": {"v=spf1 ip4:192.0.2.0/24 -all"}, "_spf.bad.example TXT": {"v=spf1 ip4:198.51.100.0/24 -all"},
		"loop.example TXT": {"v=spf1 include:loop.example -all"}, "example.com": {"198.51.100.7"},
	}
	for record, want := range map[string]string{
		"v=spf1 a:h.example ~all": "true", "v=spf1 -all": "false", "v=spf1 ~all": "false", "v=spf1 +all": "true", "v=spf1 all": "true",
		"v=spf1 mx -all": "true", "v=spf1 a -all": "false", "v=spf1 a:near.example/24 -all": "true", "v=spf1 a:near.example/28 -all": "false",
		"v=spf1 ip4:192.0.2.10 -all": "true", "v=spf1 ip4:192.0.2.11 -all": "false", "v=spf1 -ip4:192.0.2.10 +all": "false",
		"v=spf1 include:_spf.good.example -all": "true", "v=spf1 include:_spf.bad.example -all": "false", "v=spf1 include:_spf.bad.example a:h.example -all": "true",
		"v=spf1 redirect=_spf.good.example": "true", "v=spf1 mx:nothing.example redirect=_spf.bad.example": "false",
		"v=spf1 include:nothing.example -all": "error", "v=spf1 a:silent.example -all": "error", "v=spf1 include:silent.example -all": "error",
		"v=spf1 include:loop.example -all": "error", "v=spf1 exists:%{i}.example -all": "false",
	} {
		dns["example.com TXT"] = []string{"google-site-verification=x", record}
		ok, err := MaySend(t.Context(), dns, "example.com", netip.MustParseAddr("192.0.2.10"))
		got := map[bool]string{true: "true", false: "false"}[ok]
		if err != nil {
			got = "error"
		}
		if got != want {
			t.Errorf("%s: %s (%v), want %s", record, got, err, want)
		}
	}
	dns["example.com TXT"] = []string{"v=spf1 +all", "v=spf1 -all"}
	if _, err := MaySend(t.Context(), dns, "example.com", netip.MustParseAddr("192.0.2.10")); err == nil {
		t.Error("two records are taken for one")
	}
}
