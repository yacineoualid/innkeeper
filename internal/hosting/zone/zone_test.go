// SPDX-License-Identifier: AGPL-3.0-only

package zone

import (
	"slices"
	"strings"
	"testing"

	"github.com/miekg/dns"
)

func TestCheckOne(t *testing.T) {
	hash := strings.Repeat("ab", 32)
	for _, tt := range []struct {
		name, typ, data string
		want            Record // without a TTL; empty Type for an error
		problem         string
	}{
		{"", "a", " 192.0.2.10 ", Record{Name: "@", Type: "A", Data: "192.0.2.10"}, ""},
		{"shop.example.com.", "A", "192.0.2.10", Record{Name: "shop", Type: "A", Data: "192.0.2.10"}, ""},
		{"example.com.", "A", "192.0.2.10", Record{Name: "@", Type: "A", Data: "192.0.2.10"}, ""},
		{"WWW", "AAAA", "2001:DB8:0::10", Record{Name: "www", Type: "AAAA", Data: "2001:db8::10"}, ""},
		{"*.dev", "A", "192.0.2.10", Record{Name: "*.dev", Type: "A", Data: "192.0.2.10"}, ""},
		{"bücher", "A", "192.0.2.10", Record{Name: "xn--bcher-kva", Type: "A", Data: "192.0.2.10"}, ""},
		{"www", "CNAME", "Shop.Example.org", Record{Name: "www", Type: "CNAME", Data: "shop.example.org."}, ""},
		{"@", "MX", "10   mail.example.com", Record{Name: "@", Type: "MX", Data: "10 mail.example.com."}, ""},
		{"@", "MX", "0 .", Record{Name: "@", Type: "MX", Data: "0 ."}, ""},
		{"@", "TXT", `"v=spf1 mx" " -all"`, Record{Name: "@", Type: "TXT", Data: "v=spf1 mx -all"}, ""},
		{"@", "TXT", `say "hello"`, Record{Name: "@", Type: "TXT", Data: `say "hello"`}, ""},
		{"_sip._tcp", "SRV", "0 5 443 sip.example.com", Record{Name: "_sip._tcp", Type: "SRV", Data: "0 5 443 sip.example.com."}, ""},
		{"@", "CAA", `0 issue "letsencrypt.org"`, Record{Name: "@", Type: "CAA", Data: `0 issue "letsencrypt.org"`}, ""},
		{"@", "CAA", `0 issue letsencrypt.org`, Record{Name: "@", Type: "CAA", Data: `0 issue "letsencrypt.org"`}, ""},
		{"@", "CAA", `0 issue ";"`, Record{Name: "@", Type: "CAA", Data: `0 issue ";"`}, ""},
		{"@", "CAA", `0 issue ;`, Record{}, "a number, a word and a value"},
		{"_443._tcp", "TLSA", "3 1 1 " + hash, Record{Name: "_443._tcp", Type: "TLSA", Data: "3 1 1 " + hash}, ""},
		{"host", "SSHFP", "4 2 " + hash, Record{Name: "host", Type: "SSHFP", Data: "4 2 " + strings.ToUpper(hash)}, ""},
		{"@", "HTTPS", `1 . alpn=h2,h3`, Record{Name: "@", Type: "HTTPS", Data: `1 . alpn="h2,h3"`}, ""},
		{"dev", "NS", "ns1.example.net", Record{Name: "dev", Type: "NS", Data: "ns1.example.net."}, ""},

		{"@", "ALIAS", "example.org", Record{}, "is no type"},
		{"@", "SOA", "x", Record{}, "is no type"},
		{"shop.example.org.", "A", "192.0.2.10", Record{}, "is not in example.com"},
		{"a..b", "A", "192.0.2.10", Record{}, "empty"},
		{"-a", "A", "192.0.2.10", Record{}, "hyphen"},
		{"a b", "A", "192.0.2.10", Record{}, "use letters"},
		{"a.*", "A", "192.0.2.10", Record{}, "use letters"},
		{strings.Repeat("a", 64), "A", "192.0.2.10", Record{}, "63"},
		{strings.Repeat("abc.", 62) + "a", "A", "192.0.2.10", Record{}, "too long"},
		{"@", "A", "example.org", Record{}, "an IPv4 address"},
		{"@", "A", "192.0.2.10 192.0.2.11", Record{}, "an IPv4 address"},
		{"@", "A", "192.0.2.10; rm", Record{}, "an IPv4 address"},
		{"@", "A", "", Record{}, "an IPv4 address"},
		{"@", "AAAA", "192.0.2.10", Record{}, "an IPv6 address"},
		{"@", "AAAA", "::ffff:192.0.2.10", Record{}, "an IPv6 address"},
		{"@", "CNAME", "example.org", Record{}, "cannot be a CNAME"},
		{"www", "CNAME", "192.0.2.10", Record{}, "it must lead to a name"},
		{"www", "CNAME", "shop", Record{}, "such as shop.example.com"},
		{"www", "CNAME", ".", Record{}, "not a whole name"},
		{"@", "MX", "mail.example.com", Record{}, "such as 10 mail"},
		{"@", "MX", "10 192.0.2.10", Record{}, "it must lead to a name"},
		{"@", "MX", "70000 mail.example.com", Record{}, "such as 10 mail"},
		{"@", "TXT", "", Record{}, "empty"},
		{"@", "TXT", `"half`, Record{}, "quotation marks"},
		{"@", "TXT", `"a" b`, Record{}, "quotation marks"},
		{"@", "TXT", "a\nb", Record{}, "line breaks"},
		{"@", "TXT", strings.Repeat("a", 4097), Record{}, "longer than"},
		{"@", "CAA", `0 isue "letsencrypt.org"`, Record{}, "word is issue"},
		{"@", "SRV", "0 5 sip.example.com", Record{}, "three numbers"},
		{"_443._tcp", "TLSA", "3 1 1 abcd", Record{}, "64 hexadecimal"},
		{"host", "SSHFP", "4 2 abcd", Record{}, "64 for 2"},
		{"@", "NS", "ns1.example.net", Record{}, "are set here by themselves"},
	} {
		got, bad := Check("example.com", []Record{{Name: tt.name, Type: tt.typ, Data: tt.data}})
		if tt.problem != "" {
			if len(bad) != 1 || bad[0].Index != 0 || !strings.Contains(bad[0].Message, tt.problem) {
				t.Errorf("%s %s %q: %+v, %+v, want a problem with %q", tt.name, tt.typ, tt.data, got, bad, tt.problem)
			}
			continue
		}
		tt.want.TTL = DefaultTTL
		if len(bad) > 0 || !slices.Equal(got, []Record{tt.want}) {
			t.Errorf("%s %s %q: %+v, %+v", tt.name, tt.typ, tt.data, got, bad)
			continue
		}
		// What is kept is right again, and the same.
		if again, bad := Check("example.com", got); len(bad) > 0 || !slices.Equal(again, got) {
			t.Errorf("%+v again: %+v, %+v", got, again, bad)
		}
		// And a name server can read it.
		for _, s := range RRSets("example.com", got, Servers{Names: []string{"ns1.example.net"}}, 7) {
			for _, c := range s.Contents {
				if _, err := dns.NewRR(s.Name + " 60 IN " + s.Type + " " + c); err != nil {
					t.Errorf("%s %s: %v", s.Type, c, err)
				}
			}
		}
	}
}

func TestCheckTogether(t *testing.T) {
	r := func(name, typ, data string) Record { return Record{Name: name, Type: typ, Data: data, TTL: 300} }
	a := r("@", "A", "192.0.2.10")
	for _, tt := range []struct {
		in    []Record
		index int // of the only problem; -1 for none
		want  string
	}{
		{[]Record{a, r("@", "MX", "10 mail.example.com"), r("www", "CNAME", "example.com")}, -1, ""},
		{[]Record{r("www", "CNAME", "example.com"), r("www", "TXT", "x")}, 0, "cannot have other records"},
		{[]Record{r("www", "CNAME", "example.com"), r("www", "CNAME", "example.org")}, 0, "one name only"},
		{[]Record{a, r("mail", "CNAME", "example.com"), r("@", "MX", "10 mail.example.com")}, 2, "which is a CNAME"},
		{[]Record{r("@", "TXT", "v=spf1 -all"), r("@", "TXT", "other"), r("@", "TXT", "v=spf1 mx -all")}, 2, "only one SPF"},
		{[]Record{r("dev", "NS", "ns1.example.net"), r("dev", "NS", "ns2.example.net")}, -1, ""},
		{[]Record{r("dev", "NS", "ns1.example.net"), r("dev", "TXT", "x")}, 0, "belong there"},
	} {
		_, bad := Check("example.com", tt.in)
		if tt.index < 0 && len(bad) == 0 {
			continue
		}
		if len(bad) == 0 || bad[0].Index != tt.index || !strings.Contains(bad[0].Message, tt.want) {
			t.Errorf("%+v: %+v, want %d %q", tt.in, bad, tt.index, tt.want)
		}
	}
	if _, bad := Check("example.com", make([]Record, MaxRecords+1)); len(bad) != 1 || bad[0].Index != MaxRecords {
		t.Errorf("too many: %v", bad)
	}
	// Twice the same is once, and one name and type has one TTL.
	b := r("@", "A", "192.0.2.11")
	b.TTL = 60
	got, bad := Check("example.com", []Record{b, a, a})
	if len(bad) > 0 || len(got) != 2 || got[0].TTL != 60 || got[1].TTL != 60 {
		t.Errorf("%+v %+v", got, bad)
	}
}

func TestRRSets(t *testing.T) {
	long := strings.Repeat("a", 254) + `"é` + strings.Repeat("b", 10)
	records, bad := Check("example.com", []Record{
		{Name: "www", Type: "CNAME", Data: "example.com"},
		{Name: "@", Type: "TXT", Data: long},
		{Name: "@", Type: "A", Data: "192.0.2.11"},
		{Name: "@", Type: "A", Data: "192.0.2.10"},
		{Name: "a", Type: "A", Data: "192.0.2.10", TTL: 60},
	})
	if len(bad) > 0 {
		t.Fatal(bad)
	}
	got := RRSets("example.com", records, Servers{Names: []string{"ns1.host.example", "ns2.host.example"}, Contact: "dns.admin@host.example"}, 42)
	want := []RRSet{
		{"example.com.", "SOA", 3600, []string{`ns1.host.example. dns\.admin.host.example. 42 10800 3600 1209600 3600`}},
		{"example.com.", "NS", 86400, []string{"ns1.host.example.", "ns2.host.example."}},
		{"example.com.", "A", 3600, []string{"192.0.2.10", "192.0.2.11"}},
		{"example.com.", "TXT", 3600, []string{`"` + strings.Repeat("a", 254) + `\"" "\195\169` + strings.Repeat("b", 10) + `"`}},
		{"a.example.com.", "A", 60, []string{"192.0.2.10"}},
		{"www.example.com.", "CNAME", 3600, []string{"example.com."}},
	}
	if !slices.EqualFunc(got, want, func(a, b RRSet) bool {
		return a.Name == b.Name && a.Type == b.Type && a.TTL == b.TTL && slices.Equal(a.Contents, b.Contents)
	}) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	// Without names of one's own yet, the domain stands for them.
	if got := RRSets("example.com", nil, Servers{}, 1); len(got) != 1 || !strings.HasPrefix(got[0].Contents[0], "example.com. hostmaster.example.com. 1 ") {
		t.Errorf("%+v", got)
	}
}
