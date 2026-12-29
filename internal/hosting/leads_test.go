// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"
)

// Where a domain leads after its account was moved: here, to the old server, or elsewhere.
func TestLookAtDomain(t *testing.T) {
	h := newHarness(t)
	h.withMail()
	reg := h.withNameServers("ns1.host.example", "ns2.host.example")
	dns := h.svc.cfg.MX.(mailRecords) //nolint:forcetypeassert // set in withMail
	h.svc.cfg.Resolver = dns
	ends := Ends{Here: []netip.Addr{netip.MustParseAddr("192.0.2.10")}, MailHost: "host1.host.example", Old: []netip.Addr{netip.MustParseAddr("198.51.100.7")}, OldHosts: []string{"old.example"}}
	dns["ns1.host.example"], dns["ns1.old.example"], dns["ns1.else.example"], dns["mx.google.example"], dns["old.example"] = "192.0.2.10", "198.51.100.7", "203.0.113.53", "203.0.113.25", "198.51.100.7"

	for _, tc := range []struct {
		name                string
		a, mx               string
		servers             []string
		dns, web, mail      Place
		withMail, withFound bool
	}{
		{name: "all here", a: "192.0.2.10", mx: "10 host1.host.example.", servers: []string{"ns1.host.example"}, dns: PlaceHere, web: PlaceHere, mail: PlaceHere, withMail: true},
		{name: "all there", a: "198.51.100.7", mx: "0 a.example.", servers: []string{"ns1.old.example"}, dns: PlaceOld, web: PlaceOld, mail: PlaceOld, withMail: true},
		{name: "mail to the old server's name", a: "192.0.2.10", mx: "0 OLD.example.", servers: []string{"ns1.old.example", "ns1.host.example"}, dns: PlaceOld, web: PlaceHere, mail: PlaceOld, withMail: true},
		{name: "mail with nobody's record", a: "198.51.100.7", servers: []string{"ns1.else.example"}, dns: PlaceElse, web: PlaceOld, mail: PlaceOld, withMail: true, withFound: true},
		{name: "mail at a third", a: "203.0.113.80", mx: "10 mx.google.example.", servers: []string{"ns1.else.example"}, dns: PlaceElse, web: PlaceElse, mail: PlaceElse, withMail: true, withFound: true},
		{name: "no mail here", a: "", servers: nil, dns: PlaceNone, web: PlaceNone, mail: PlaceUnknown},
		{name: "a silent DNS", a: "?", mx: "?", servers: []string{"?"}, dns: PlaceUnknown, web: PlaceUnknown, mail: PlaceUnknown, withMail: true},
	} {
		dns["a.example"], dns["a.example MX"], reg["a.example"] = tc.a, tc.mx, tc.servers
		got := h.svc.LookAtDomain(bg, "a.example", []string{"shop.a.example", "b.example"}, tc.withMail, ends, DomainLook{})
		if got.Servers != tc.dns || got.Web != tc.web || got.Mail != tc.mail || (len(got.Found) > 0) != tc.withFound {
			t.Errorf("%s: %+v", tc.name, got)
		}
		if !tc.withFound {
			continue
		}
		names := map[string]bool{}
		for _, f := range got.Found {
			names[f.Name+" "+f.Type+" "+strings.Join(f.Data, "|")] = true
		}
		for _, want := range []string{"a.example MX 10|mail.old.example.", "a.example A 203.0.113.5", "www.a.example A 203.0.113.5", "shop.a.example A 203.0.113.5"} {
			if !names[want] {
				t.Errorf("%s: %q is not among %v", tc.name, want, names)
			}
		}
		if names["b.example A 203.0.113.5"] {
			t.Errorf("%s: another domain's record", tc.name)
		}
	}

	// The records are not looked for each time.
	dns["a.example"], reg["a.example"] = "198.51.100.7", []string{"ns1.else.example"}
	first := h.svc.LookAtDomain(bg, "a.example", nil, false, ends, DomainLook{})
	h.now = h.now.Add(time.Hour)
	if again := h.svc.LookAtDomain(bg, "a.example", []string{"new.a.example"}, false, ends, first); !again.FoundAt.Equal(first.FoundAt) || len(again.Found) != len(first.Found) {
		t.Errorf("an hour later: %+v", again)
	}
	h.now = h.now.Add(findAgain)
	if again := h.svc.LookAtDomain(bg, "a.example", []string{"new.a.example"}, false, ends, first); !again.FoundAt.Equal(h.now) || !slices.ContainsFunc(again.Found, func(f Found) bool { return f.Name == "new.a.example" }) {
		t.Errorf("half a day later: %+v", again)
	}
}
