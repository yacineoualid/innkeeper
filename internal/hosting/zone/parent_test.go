// SPDX-License-Identifier: AGPL-3.0-only

package zone

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/miekg/dns"
)

// world answers as a resolver at "resolver" and as the name servers of registries
// by address. The keys are "server name type".
type world map[string]string

func (w world) exchange(_ context.Context, m *dns.Msg, server string) (*dns.Msg, error) {
	q := m.Question[0]
	r := new(dns.Msg)
	r.SetReply(m)
	r.Authoritative = server != "resolver"
	text, ok := w[server+" "+q.Name+" "+dns.TypeToString[q.Qtype]]
	switch {
	case !ok:
		r.Rcode = dns.RcodeNameError
		return r, nil
	case text == "down":
		return nil, errors.New("i/o timeout")
	case text == "refused":
		r.Rcode = dns.RcodeRefused
		return r, nil
	}
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		into := &r.Answer
		if rest, ok := strings.CutPrefix(line, "refers: "); ok {
			line, into, r.Authoritative = rest, &r.Ns, false
		}
		if line == "" {
			continue
		}
		rr, err := dns.NewRR(line)
		if err != nil {
			return nil, err
		}
		*into = append(*into, rr)
	}
	return r, nil
}

func TestDelegation(t *testing.T) {
	w := world{
		"resolver . NS":   ". 60 IN NS a.root.\n",
		"resolver uk. NS": "uk. 60 IN NS ns.nic.uk.\n",
		// A name below a registry's that has no name servers of its own.
		"resolver co.uk. NS":               "",
		"resolver ns.nic.uk. A":            "ns.nic.uk. 60 IN A 192.0.2.1\n",
		"resolver com. NS":                 "com. 60 IN NS b.gtld.\ncom. 60 IN NS a.gtld.\n",
		"resolver a.gtld. A":               "a.gtld. 60 IN A 192.0.2.2\n",
		"resolver b.gtld. A":               "b.gtld. 60 IN A 192.0.2.3\n",
		"192.0.2.2:53 example.com. NS":     "down",
		"192.0.2.3:53 example.com. NS":     "refers: example.com. 60 IN NS NS2.Host.example.\nrefers: example.com. 60 IN NS ns1.host.example.\n",
		"192.0.2.2:53 example.com. DS":     "refused",
		"192.0.2.3:53 example.com. DS":     "example.com. 60 IN DS 4711 13 2 " + strings.Repeat("ab", 32) + "\n",
		"192.0.2.1:53 shop.co.uk. NS":      "refers: shop.co.uk. 60 IN NS ns1.host.example.\n",
		"192.0.2.1:53 shop.co.uk. DS":      "",
		"resolver example.com. NS":         "example.com. 60 IN NS ns1.host.example.\n",
		"resolver ns1.host.example. A":     "ns1.host.example. 60 IN A 192.0.2.4\n",
		"192.0.2.4:53 dev.example.com. NS": "",
		"resolver a.root. A":               "a.root. 60 IN A 192.0.2.5\n",
		// A resolver that does not say who has an ending.
		"resolver net. NS":             "",
		"192.0.2.5:53 example.net. NS": "refers: net. 60 IN NS a.gtld.\n",
		"192.0.2.2:53 example.net. NS": "refers: example.net. 60 IN NS ns1.host.example.\n",
		"192.0.2.2:53 example.net. DS": "",
		"192.0.2.5:53 nowhere.net. NS": "refers: net. 60 IN NS nobody.gtld.\n",
		"resolver org. NS":             "",
		"192.0.2.5:53 circle.org. NS":  "refers: org. 60 IN NS a.root.\n",
	}
	l := &Lookup{Resolvers: []string{"resolver"}, Exchange: w.exchange}
	for domain, want := range map[string]Delegation{
		"example.com":     {Servers: []string{"ns1.host.example", "ns2.host.example"}, Signers: []string{"4711 13 2 " + strings.ToUpper(strings.Repeat("ab", 32))}},
		"shop.co.uk":      {Servers: []string{"ns1.host.example"}},
		"dev.example.com": {}, // its records are in the zone above
		"free.com":        {}, // nobody has it
		"example.net":     {Servers: []string{"ns1.host.example"}},
		"shop.test":       {}, // there is no such ending
	} {
		got, err := l.Delegation(t.Context(), domain)
		if err != nil || !slices.Equal(got.Servers, want.Servers) || !slices.Equal(got.Signers, want.Signers) {
			t.Errorf("%s: %+v, %v, want %+v", domain, got, err, want)
		}
	}
	for domain, want := range map[string]string{"nowhere.net": "have no addresses", "circle.org": "refer to each other"} {
		if got, err := l.Delegation(t.Context(), domain); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %+v, %v", domain, got, err)
		}
	}
	w["192.0.2.3:53 example.com. NS"] = "refused"
	if got, err := l.Delegation(t.Context(), "example.com"); err == nil || !strings.Contains(err.Error(), "REFUSED") {
		t.Errorf("with nobody who answers: %+v, %v", got, err)
	}
	w["resolver com. NS"] = "down"
	if got, err := l.Delegation(t.Context(), "example.com"); err == nil {
		t.Errorf("without a resolver: %+v", got)
	}
}
