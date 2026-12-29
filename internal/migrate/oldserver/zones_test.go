// SPDX-License-Identifier: AGPL-3.0-only

package oldserver_test

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/yacineoualid/innkeeper/internal/migrate/cpmovetest"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldserver"
)

func shown(changes []oldserver.Change) []string {
	var out []string
	one := func(r *oldserver.Record) string {
		if r == nil {
			return "-"
		}
		return fmt.Sprintf("%s %d %s %s", r.Name, r.TTL, r.Type, strings.Join(r.Data, " "))
	}
	for _, c := range changes {
		out = append(out, one(c.Before)+" => "+one(c.After))
	}
	return out
}

func same(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n%s\nand not\n%s", what, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func target(mail ...string) oldserver.Target {
	t := oldserver.Target{
		Old: oldserver.Names{Addresses: []netip.Addr{netip.MustParseAddr("192.0.2.7"), netip.MustParseAddr("2001:db8::7")}, Hosts: []string{"old.example"}},
		V4:  netip.MustParseAddr("203.0.113.5"), MailHost: "mail.new.example", Mail: map[string]bool{},
	}
	for _, m := range mail {
		t.Mail[m] = true
	}
	return t
}

func TestZones(t *testing.T) {
	a := carla()
	a.Parked = []string{"third.example"}
	p, c := newPacking(t, a), oldserver.CPanel{}
	names, err := c.Names(t.Context(), p.conn)
	if err != nil || fmt.Sprint(names) != "{[192.0.2.7 10.0.0.7] [old.example]}" {
		t.Fatalf("%v %v", names, err)
	}
	// It cannot find out its whole name.
	p.server.Refuse(func(command string) bool {
		return strings.HasSuffix(command, "-f") || strings.HasSuffix(command, "'-f'")
	})
	if names, err := c.Names(t.Context(), p.conn); err != nil || fmt.Sprint(names) != "{[192.0.2.7 10.0.0.7] [old.example]}" {
		t.Errorf("without -f: %v %v", names, err)
	}
	p.server.Refuse(nil)
	zones, err := c.Zones(t.Context(), p.conn, []string{"carla.example", "blog.carla.example", "second.example"})
	if err != nil || len(zones) != 2 || zones[0].Name != "carla.example" || zones[0].Serial != 2026122901 || len(zones[0].Records) != 14 {
		t.Fatalf("%v %+v", err, zones)
	}
	before := p.w.Zone("carla.example")
	to := target("carla.example")
	changes := zones[0].Changes(to)
	same(t, "changes", shown(changes),
		"carla.example 14400 A 192.0.2.7 => carla.example 300 A 203.0.113.5",
		"ftp.carla.example 14400 A 192.0.2.7 => ftp.carla.example 300 A 203.0.113.5",
		"webmail.carla.example 14400 A 192.0.2.7 => webmail.carla.example 300 A 203.0.113.5",
		"autodiscover.carla.example 14400 A 192.0.2.7 => autodiscover.carla.example 300 A 203.0.113.5",
		"carla.example 14400 TXT v=spf1 ip4:192.0.2.7 +a +mx ~all => carla.example 300 TXT v=spf1 ip4:203.0.113.5 ip4:192.0.2.7 +a +mx ~all",
	)
	// The day before, others are to remember them for a short time only.
	short := oldserver.Short(changes)
	if problems, err := c.ChangeZones(t.Context(), p.conn, short); err != nil || len(problems) > 0 {
		t.Fatalf("%v %v", problems, err)
	}
	if z := p.w.Zone("carla.example"); z[2] != "carla.example 300 A 192.0.2.7" || z[3] != "www.carla.example 14400 CNAME carla.example." || len(oldserver.Short(shorter(changes))) != 0 {
		t.Errorf("%s", strings.Join(z, "\n"))
	}
	// Whoever keeps the changes has them as JSON.
	b, err := json.Marshal(shorter(changes))
	if err != nil {
		t.Fatal(err)
	}
	var kept []oldserver.Change
	if err := json.Unmarshal(b, &kept); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second time, all is done already
		if problems, err := c.ChangeZones(t.Context(), p.conn, kept); err != nil || len(problems) > 0 {
			t.Fatalf("%v %v", problems, err)
		}
	}
	same(t, "the zone", p.w.Zone("carla.example"),
		"carla.example 86400 NS ns1.old.example.", "carla.example 86400 NS ns2.old.example.", "carla.example 300 A 203.0.113.5", "www.carla.example 14400 CNAME carla.example.",
		"mail.carla.example 14400 CNAME carla.example.", "carla.example 14400 MX 0 carla.example.", "ftp.carla.example 300 A 203.0.113.5", "cpanel.carla.example 14400 A 192.0.2.7",
		"webmail.carla.example 300 A 203.0.113.5", "autodiscover.carla.example 300 A 203.0.113.5", "carla.example 300 TXT v=spf1 ip4:203.0.113.5 ip4:192.0.2.7 +a +mx ~all",
		"shop.carla.example 14400 A 198.51.100.99", "carla.example 14400 TXT somebody-verification=abc",
	)
	// And back, as it was.
	var back []oldserver.Change
	for _, k := range changes {
		back = append(back, k.Back())
	}
	if problems, err := c.ChangeZones(t.Context(), p.conn, back); err != nil || len(problems) > 0 {
		t.Fatalf("%v %v", problems, err)
	}
	same(t, "the zone, back again", p.w.Zone("carla.example"), before...)

	// What somebody else changed meanwhile stays, and is said. The rest is done.
	other := []oldserver.Change{
		{Zone: "carla.example", Before: &oldserver.Record{Name: "ftp.carla.example", Type: "A", Data: []string{"192.0.2.99"}}, After: &oldserver.Record{Name: "ftp.carla.example", TTL: 300, Type: "A", Data: []string{"203.0.113.5"}}},
		{Zone: "carla.example", After: &oldserver.Record{Name: "new.carla.example", TTL: 300, Type: "TXT", Data: []string{`it's "new"`, "and more"}}},
		{Zone: "carla.example", Before: &oldserver.Record{Name: "shop.carla.example", Type: "A", Data: []string{"198.51.100.99"}}},
	}
	problems, err := c.ChangeZones(t.Context(), p.conn, other)
	if err != nil || len(problems) != 1 || problems[0] != "The record A of ftp.carla.example was not changed: somebody else has changed it" {
		t.Errorf("%q %v", problems, err)
	}
	z := p.w.Zone("carla.example")
	if !slices.Contains(z, `new.carla.example 300 TXT it's "new" and more`) || slices.ContainsFunc(z, func(l string) bool { return strings.HasPrefix(l, "shop.") }) {
		t.Errorf("%s", strings.Join(z, "\n"))
	}
	for _, bad := range []string{"x y", "*.example", "a'b.example", ""} {
		if _, err := c.Zones(t.Context(), p.conn, []string{bad}); err == nil {
			t.Errorf("%q was asked for", bad)
		}
	}
}

// shorter are changes as they are after Short.
func shorter(changes []oldserver.Change) []oldserver.Change {
	out := make([]oldserver.Change, len(changes))
	for i, c := range changes {
		before, after := *c.Before, *c.After
		before.TTL, after.TTL = oldserver.ShortTTL, oldserver.ShortTTL
		out[i] = oldserver.Change{Zone: c.Zone, Before: &before, After: &after}
	}
	return out
}

// with gives a target something that an SPF record needs, and records to add.
func with(t oldserver.Target, sender string, add ...oldserver.Record) oldserver.Target {
	if t.Add = add; sender != "" {
		t.Senders = []string{sender}
	}
	return t
}

func TestChanges(t *testing.T) {
	r := func(name, kind string, data ...string) oldserver.Record {
		return oldserver.Record{Name: name, TTL: 3600, Type: kind, Data: data}
	}
	spf := "v=spf1 " + strings.Repeat("ip4:198.51.100.10 ", 14) + "-all"
	for _, c := range []struct {
		name    string
		records []oldserver.Record
		to      oldserver.Target
		want    []string
	}{
		{
			name: "nothing leads there", to: target("a.example"),
			records: []oldserver.Record{r("a.example", "A", "198.51.100.1"), r("a.example", "MX", "10", "mx.google.example.")},
		},
		{
			name: "mail to the server's own name", to: target("a.example"),
			records: []oldserver.Record{r("a.example", "MX", "5", "OLD.example."), r("a.example", "MX", "50", "backup.example.")},
			want:    []string{"a.example 3600 MX 5 OLD.example. => a.example 300 MX 5 mail.new.example."},
		},
		{
			name: "mail elsewhere, whose names stay as they are", to: target(),
			records: []oldserver.Record{r("a.example", "A", "192.0.2.7"), r("mail.a.example", "A", "192.0.2.7"), r("a.example", "MX", "10", "mx.google.example."), r("a.example", "TXT", "v=spf1 include:_spf.google.example ~all")},
			want:    []string{"a.example 3600 A 192.0.2.7 => a.example 300 A 203.0.113.5"},
		},
		{
			name: "mail that stays on the old server gets a name that still leads there", to: target(),
			records: []oldserver.Record{r("a.example", "A", "192.0.2.7"), r("a.example", "MX", "0", "a.example.")},
			want: []string{
				"a.example 3600 A 192.0.2.7 => a.example 300 A 203.0.113.5", "a.example 3600 MX 0 a.example. => a.example 300 MX 0 mail.a.example.",
				"- => mail.a.example 300 A 192.0.2.7",
			},
		},
		{
			name: "and one that followed the domain no longer does", to: target(),
			records: []oldserver.Record{r("a.example", "A", "192.0.2.7"), r("mail.a.example", "CNAME", "a.example."), r("www.a.example", "CNAME", "a.example."), r("a.example", "MX", "0", "mail.a.example.")},
			want:    []string{"a.example 3600 A 192.0.2.7 => a.example 300 A 203.0.113.5", "mail.a.example 3600 CNAME a.example. => mail.a.example 300 A 192.0.2.7"},
		},
		{
			name: "IPv6, which we do not have", to: target("a.example"),
			records: []oldserver.Record{r("a.example", "AAAA", "2001:db8:0::7"), r("b.a.example", "AAAA", "2001:db8::8")},
			want:    []string{"a.example 3600 AAAA 2001:db8:0::7 => -"},
		},
		{
			name: "a long SPF record", to: target("a.example"),
			records: []oldserver.Record{r("a.example", "TXT", spf), r("sub.a.example", "TXT", "v=spf1 -all"), r("a.example", "TXT", "v=spf10 x")},
			want:    []string{"a.example 3600 TXT " + spf + " => a.example 300 TXT " + long("v=spf1 ip4:203.0.113.5 "+spf[7:])},
		},
		{
			name: "mail elsewhere, and the sites send mail, too", to: with(target(), "include:relay.example"),
			records: []oldserver.Record{r("a.example", "TXT", "v=spf1 +a ip4:192.0.2.0/24 ip4:192.0.2.7 include:_spf.google.example ~all")},
			want:    []string{"a.example 3600 TXT v=spf1 +a ip4:192.0.2.0/24 ip4:192.0.2.7 include:_spf.google.example ~all => a.example 300 TXT v=spf1 ip4:203.0.113.5 include:relay.example +a ip4:192.0.2.0/24 ip4:192.0.2.7 include:_spf.google.example ~all"},
		},
		{
			name: "the key that signs its mail here", to: with(target("a.example"), "", r("ik1._domainkey.a.example", "TXT", "k1"), r("ik2._domainkey.a.example", "TXT", "k2"), r("ik1._domainkey.b.example", "TXT", "k3")),
			records: []oldserver.Record{r("ik2._domainkey.a.example", "TXT", "another")},
			want:    []string{"- => ik1._domainkey.a.example 3600 TXT k1"},
		},
		{
			name: "it is allowed already", to: target("a.example"), records: []oldserver.Record{r("a.example", "TXT", "v=spf1 +ip4:203.0.113.5 -all")},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			same(t, c.name, shown(oldserver.Zone{Name: "a.example", Records: c.records}.Changes(c.to)), c.want...)
		})
	}
}

func long(s string) string { return s[:255] + " " + s[255:] }

// Whoever has the old server decides what a zone says.
func TestHostileZones(t *testing.T) {
	p := newPacking(t, cpmovetest.Account{User: "anna", Domain: "anna.example", Owner: "root", PHP: "ea-php82", Contact: "x@else.example"})
	for name, answer := range map[string]string{
		"no serial": `[]`, "no base64": `[{"type":"record","record_type":"A","line_index":3,"dname_b64":"%%","data_b64":["YQ=="],"ttl":1}]`,
		"no line": `[{"type":"record","record_type":"A","line_index":"x","dname_b64":"YQ==","data_b64":["YQ=="],"ttl":1}]`, "no list": `{"type":"record"}`,
		"another form": `[{"type":"record","record_type":"SOA","line_index":3,"dname_b64":"YQ==","data_b64":"x"}]`,
	} {
		p.w.Answer(t, "parse_dns_zone", `{"metadata":{"result":1},"data":{"payload":`+answer+`}}`)
		if z, err := (oldserver.CPanel{}).Zones(t.Context(), p.conn, []string{"anna.example"}); err == nil {
			t.Errorf("%s: %+v", name, z)
		}
	}
}
