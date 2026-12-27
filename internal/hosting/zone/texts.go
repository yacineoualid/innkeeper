// SPDX-License-Identifier: AGPL-3.0-only

package zone

import (
	"context"
	"strings"

	"github.com/miekg/dns"
)

// Texts returns the texts at a name, as the domain's own name servers have them: a resolver would
// say for a while that there is nothing, if somebody asked it before the record was there. If none
// of them answers for the name, or it leads to another one, the resolver says it.
func (l *Lookup) Texts(ctx context.Context, name string) ([]string, error) {
	resolvers, err := l.resolvers()
	if err != nil {
		return nil, err
	}
	for above := name; ; {
		_, rest, ok := strings.Cut(above, ".")
		if !ok {
			break
		}
		above = rest
		r, err := l.ask(ctx, resolvers, above, dns.TypeNS, true)
		if err != nil {
			break
		}
		servers := serversOf(r.Answer, above)
		if len(servers) == 0 {
			continue
		}
		at := l.addresses(ctx, resolvers, servers[:min(len(servers), maxParents)])
		if len(at) == 0 {
			break
		}
		if r, err = l.ask(ctx, at, name, dns.TypeTXT, false); err == nil && r.Authoritative && !hasAlias(r.Answer) {
			return textsOf(r.Answer), nil
		}
		break
	}
	r, err := l.ask(ctx, resolvers, name, dns.TypeTXT, true)
	if err != nil {
		return nil, err
	}
	return textsOf(r.Answer), nil
}

func hasAlias(answer []dns.RR) bool {
	for _, rr := range answer {
		if rr.Header().Rrtype == dns.TypeCNAME {
			return true
		}
	}
	return false
}

func textsOf(answer []dns.RR) []string {
	var out []string
	for _, rr := range answer {
		if t, ok := rr.(*dns.TXT); ok {
			// People copy blanks along, and some providers write all in capitals.
			out = append(out, strings.ToLower(strings.TrimSpace(strings.Join(t.Txt, ""))))
		}
	}
	return out
}
