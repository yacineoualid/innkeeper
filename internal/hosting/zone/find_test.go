// SPDX-License-Identifier: AGPL-3.0-only

package zone

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/miekg/dns"
)

// provider is a world in which the domain example.com is at a provider whose name
// server answers from a zone file.
func provider(t *testing.T, file string) *Lookup {
	t.Helper()
	above := world{
		"resolver com. NS": "com. 60 IN NS a.gtld.\n", "resolver a.gtld. A": "a.gtld. 60 IN A 192.0.2.2\n",
		"192.0.2.2:53 example.com. NS": "refers: example.com. 60 IN NS ns1.old.example.\nrefers: example.com. 60 IN NS ns2.old.example.\n",
		"resolver ns1.old.example. A":  "ns1.old.example. 60 IN A 198.51.100.1\n", "resolver ns2.old.example. A": "ns2.old.example. 60 IN A 198.51.100.2\n",
	}
	has := map[string][]dns.RR{}
	p := dns.NewZoneParser(strings.NewReader(file), "example.com.", "")
	for rr, ok := p.Next(); ok; rr, ok = p.Next() {
		has[strings.ToLower(rr.Header().Name)] = append(has[strings.ToLower(rr.Header().Name)], rr)
	}
	if err := p.Err(); err != nil {
		t.Fatal(err)
	}
	return &Lookup{
		Resolvers: []string{"resolver"},
		Exchange: func(ctx context.Context, m *dns.Msg, server string) (*dns.Msg, error) {
			if !strings.HasPrefix(server, "198.51.100.") {
				return above.exchange(ctx, m, server)
			}
			if server == "198.51.100.2:53" {
				return nil, fmt.Errorf("i/o timeout")
			}
			q := m.Question[0]
			r := new(dns.Msg)
			r.SetReply(m)
			r.Authoritative = true
			for name := q.Name; name != "example.com."; _, name, _ = strings.Cut(name, ".") {
				for _, rr := range has[name] {
					if rr.Header().Rrtype == dns.TypeNS {
						r.Authoritative = false
						r.Ns = append(r.Ns, rr)
					}
				}
			}
			if !r.Authoritative {
				return r, nil
			}
			there, known := has[q.Name]
			if !known {
				for _, rr := range has["*.example.com."] {
					rr = dns.Copy(rr)
					rr.Header().Name = q.Name
					there = append(there, rr)
				}
			}
			for _, rr := range there {
				if rr.Header().Rrtype == q.Qtype || rr.Header().Rrtype == dns.TypeCNAME {
					r.Answer = append(r.Answer, rr)
				}
			}
			return r, nil
		},
	}
}

func lines(records []Record) string {
	var b strings.Builder
	for _, r := range records {
		fmt.Fprintf(&b, "%s %d %s %s\n", r.Name, r.TTL, r.Type, r.Data)
	}
	return b.String()
}

func TestFind(t *testing.T) {
	const file = `
@ 3600 SOA ns1.old.example. hostmaster.old.example. 1 2 3 4 5
@ 3600 NS ns1.old.example.
@ 300 A 203.0.113.5
@ 300 MX 10 post.example.com.
@ 300 MX 20 mx.elsewhere.example.
@ 300 TXT "v=spf1 mx -all"
@ 300 TXT "quoted \"word\" and \\" " in parts"
@ 20 CAA 0 issue "letsencrypt.org"
post 300 A 203.0.113.6
www 300 CNAME example.com.
rare 300 A 203.0.113.7
special 300 A 203.0.113.8
_dmarc 300 TXT "v=DMARC1; p=none"
selector1._domainkey 300 CNAME selector1-example-com._domainkey.tenant.example.
_imaps._tcp 300 SRV 0 1 993 deep.imap.example.com.
deep.imap 300 AAAA 2001:db8::6
dev 300 NS ns1.dev.example.
cloud 300 A 203.0.113.9
git 300 CNAME git.cloud.example.com.
git.cloud 300 A 203.0.113.9
api 300 CNAME bad_name-.example.
`
	l := provider(t, file)
	// cloud.example.com is a zone of its own at the same servers.
	ask := l.Exchange
	l.Exchange = func(ctx context.Context, m *dns.Msg, server string) (*dns.Msg, error) {
		r, err := ask(ctx, m, server)
		if q := m.Question[0]; err == nil && q.Name == "cloud.example.com." && q.Qtype == dns.TypeNS {
			rr, _ := dns.NewRR("cloud.example.com. 300 IN NS ns1.old.example.")
			r.Answer = []dns.RR{rr}
		}
		return r, err
	}
	got, err := l.Find(t.Context(), "example.com", []string{"special"})
	if err != nil {
		t.Fatal(err)
	}
	const want = `@ 300 A 203.0.113.5
@ 60 CAA 0 issue "letsencrypt.org"
@ 300 MX 10 post.example.com.
@ 300 MX 20 mx.elsewhere.example.
@ 300 TXT quoted "word" and \ in parts
@ 300 TXT v=spf1 mx -all
_dmarc 300 TXT v=DMARC1; p=none
_imaps._tcp 300 SRV 0 1 993 deep.imap.example.com.
cloud 300 NS ns1.old.example.
deep.imap 300 AAAA 2001:db8::6
dev 300 NS ns1.dev.example.
git 300 CNAME git.cloud.example.com.
post 300 A 203.0.113.6
selector1._domainkey 300 CNAME selector1-example-com._domainkey.tenant.example.
special 300 A 203.0.113.8
www 300 CNAME example.com.
`
	if lines(got.Records) != want {
		t.Errorf("found\n%s\nwant\n%s", lines(got.Records), want)
	}
	if !slices.Equal(got.Servers, []string{"ns1.old.example", "ns2.old.example"}) || got.Silent != 0 {
		t.Errorf("servers %v, %d without an answer", got.Servers, got.Silent)
	}
	if len(got.LeftOut) != 1 || !strings.HasPrefix(got.LeftOut[0], "CNAME record of api.example.com: ") {
		t.Errorf("left out: %q", got.LeftOut)
	}
	if _, bad := Check("example.com", got.Records); bad != nil {
		t.Errorf("what was found is not right: %v", bad)
	}
}

func TestFindWildcard(t *testing.T) {
	got, err := provider(t, `
@ 300 A 203.0.113.5
* 300 A 203.0.113.5
* 300 TXT "nothing"
www 300 A 203.0.113.5
shop 300 A 203.0.113.9
`).Find(t.Context(), "example.com", nil)
	const want = `@ 300 A 203.0.113.5
* 300 A 203.0.113.5
* 300 TXT nothing
shop 300 A 203.0.113.9
`
	if err != nil || lines(got.Records) != want {
		t.Errorf("found, %v\n%s\nwant\n%s", err, lines(got.Records), want)
	}
}

func TestFindNobody(t *testing.T) {
	l := provider(t, "@ 300 A 203.0.113.5\n")
	if got, err := l.Find(t.Context(), "other.com", nil); err != nil || got.Servers != nil || got.Records != nil {
		t.Errorf("a domain that nobody has: %+v, %v", got, err)
	}
	// Name servers in the host's own network are not asked.
	for a, want := range map[string]bool{"203.0.113.5": true, "2001:db8::1": true, "10.0.0.1": false, "127.0.0.1": false, "169.254.169.254": false, "100.64.0.1": false, "::1": false, "fd00::1": false, "fe80::1": false, "fec0::5054:ff:fe12:3456": false, "0.0.0.0": false, "224.0.0.1": false} {
		if Public(netip.MustParseAddr(a)) != want {
			t.Errorf("Public(%s) = %v", a, !want)
		}
	}
	l.Allow = func(a netip.Addr) bool { return a != netip.MustParseAddr("198.51.100.1") }
	if _, err := l.Find(t.Context(), "example.com", nil); err == nil || !strings.Contains(err.Error(), "do not answer") {
		t.Errorf("with name servers that do not answer: %v", err)
	}
}

func TestFile(t *testing.T) {
	const theirs = `; Exported from another provider
$ORIGIN example.com.
$TTL 1h
@	IN	SOA	ns1.old.example. hostmaster.old.example. (2026010101 3600 600 604800 60)
	IN	NS	ns1.old.example.
	IN	A	203.0.113.5
	IN	A	203.0.113.5
www	300	IN	CNAME	@
key._domainkey	IN	TXT	( "v=DKIM1; k=rsa; p=AAAA"
		"BBBB" )
umlaut	IN	TXT	"gr\195\188n"
quotes	IN	TXT	"\"gr\195\188n\" \\ "
dev	IN	NS	ns1.dev.example.
@	IN	DNSKEY	257 3 13 aGVsbG8=
other.example.	IN	A	203.0.113.5
info	IN	HINFO	"PC" "Linux"
host$	IN	A	203.0.113.6
`
	got, left, err := ReadFile("example.com", theirs)
	const want = `@ 3600 A 203.0.113.5
dev 3600 NS ns1.dev.example.
key._domainkey 3600 TXT v=DKIM1; k=rsa; p=AAAABBBB
umlaut 3600 TXT grün
www 300 CNAME example.com.
`
	if err != nil || lines(got) != want {
		t.Errorf("read, %v\n%s\nwant\n%s", err, lines(got), want)
	}
	if len(left) != 4 || !strings.HasPrefix(left[3], "A record of host$") || !strings.HasPrefix(left[0], "TXT record of quotes.example.com: its text begins with a quotation mark") {
		t.Errorf("left out %q", left)
	}
	left = left[1:]
	if !strings.HasPrefix(left[0], "A record of other.example: it is not in example.com") || !strings.HasPrefix(left[1], `HINFO record of info.example.com: "HINFO" is no type`) || !strings.HasPrefix(left[2], "A record of host$.example.com: ") {
		t.Errorf("left out %q", left)
	}

	// Ours reads the same again.
	records, bad := Check("example.com", append(got, Record{Name: "odd", Type: "TXT", Data: `a "b" \ c`}, Record{Name: "", Type: "HTTPS", Data: `1 . alpn="h2"`}))
	if bad != nil {
		t.Fatal(bad)
	}
	file := WriteFile("example.com", records, Servers{Names: []string{"ns1.host.example"}}, 7)
	if !strings.HasPrefix(file, "$ORIGIN example.com.\n@\t3600\tIN\tSOA\tns1.host.example. hostmaster.example.com. 7 ") || !strings.Contains(file, "\nwww\t300\tIN\tCNAME\texample.com.\n") {
		t.Errorf("wrote\n%s", file)
	}
	if again, left, err := ReadFile("example.com", file); err != nil || left != nil || !slices.Equal(again, records) {
		t.Errorf("our own: %v, %q\n%s\nwant\n%s", err, left, lines(again), lines(records))
	}

	for name, text := range map[string]string{
		"not a zone file": "<html>", "nothing": "; empty\n", "a file from the server": "$INCLUDE /etc/passwd\n",
		"too many": "$GENERATE 1-5000 a$ A 203.0.113.5\n", "too large": strings.Repeat(";\n", MaxFile),
	} {
		if got, _, err := ReadFile("example.com", text); err == nil {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// TestFileBomb: a small file that makes a lot of records stops early, also if none
// of them counts.
func TestFileBomb(t *testing.T) {
	for what, line := range map[string]string{
		"records":                          "$GENERATE 1-65535 h$ 60 A 192.0.2.1\n",
		"records that are left out":        "$GENERATE 1-65535 h$ 60 HINFO a b\n",
		"records that are the zone's own":  "$GENERATE 1-65535 @ 60 NS n$.example.\n",
		"records of the zone's signatures": "$GENERATE 1-65535 @ 60 DNSKEY 256 3 13 AAAA\n",
	} {
		start := time.Now()
		if _, _, err := ReadFile("example.com", strings.Repeat(line, 20_000)); err == nil {
			t.Errorf("%s: read", what)
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("%s: it took %v", what, d)
		}
	}
	if _, _, err := ReadFile("example.com", "$INCLUDE /etc/passwd\n"); err == nil || strings.Contains(err.Error(), "root") {
		t.Errorf("another file: %v", err)
	}
}
