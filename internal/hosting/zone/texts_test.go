// SPDX-License-Identifier: AGPL-3.0-only

package zone

import (
	"net/netip"
	"strings"
	"testing"
)

// TestTexts: a domain's own name servers say what is at a name now, and the resolver only if they
// do not.
func TestTexts(t *testing.T) {
	w := world{
		"resolver example.com. NS":                 "example.com. 60 IN NS ns1.host.example.\n",
		"resolver ns1.host.example. A":             "ns1.host.example. 60 IN A 192.0.2.4\n",
		"192.0.2.4:53 _innkeeper.example.com. TXT": "_innkeeper.example.com. 60 IN TXT \" ABC\" \"DEF \"\n_innkeeper.example.com. 60 IN TXT \"more\"\n",
		// The resolver heard before that there is nothing.
		"resolver _innkeeper.example.com. TXT": "",
		// A name below, in the same zone.
		"resolver shop.example.com. NS":                 "",
		"192.0.2.4:53 _innkeeper.shop.example.com. TXT": "_innkeeper.shop.example.com. 60 IN TXT \"shop\"\n",
		// Name servers that say nothing, or that nobody may ask.
		"resolver silent.example. NS":                 "silent.example. 60 IN NS ns.silent.example.\n",
		"resolver ns.silent.example. A":               "ns.silent.example. 60 IN A 192.0.2.5\n",
		"192.0.2.5:53 _innkeeper.silent.example. TXT": "down",
		"resolver _innkeeper.silent.example. TXT":     "_innkeeper.silent.example. 60 IN TXT \"resolved\"\n",
		"resolver inside.example. NS":                 "inside.example. 60 IN NS ns.inside.example.\n",
		"resolver ns.inside.example. A":               "ns.inside.example. 60 IN A 127.0.0.1\n",
		"127.0.0.1:53 _innkeeper.inside.example. TXT": "_innkeeper.inside.example. 60 IN TXT \"asked inside\"\n",
		"resolver _innkeeper.inside.example. TXT":     "",
		// The resolver does not say that there is a zone, and the one above only refers to it.
		"resolver example. NS":                       "example. 60 IN NS ns.registry.example.\n",
		"resolver ns.registry.example. A":            "ns.registry.example. 60 IN A 192.0.2.6\n",
		"resolver quiet.example. NS":                 "",
		"192.0.2.6:53 _innkeeper.quiet.example. TXT": "refers: quiet.example. 60 IN NS ns1.host.example.\n",
		"resolver _innkeeper.quiet.example. TXT":     "_innkeeper.quiet.example. 60 IN TXT \"referred\"\n",
		// The record is somewhere else.
		"resolver alias.example. NS":                 "alias.example. 60 IN NS ns1.host.example.\n",
		"192.0.2.4:53 _innkeeper.alias.example. TXT": "_innkeeper.alias.example. 60 IN CNAME proofs.example.\n",
		"resolver _innkeeper.alias.example. TXT":     "_innkeeper.alias.example. 60 IN CNAME proofs.example.\nproofs.example. 60 IN TXT \"far away\"\n",
		"resolver _innkeeper.nobody.invalid. TXT":    "refused",
	}
	l := &Lookup{Resolvers: []string{"resolver"}, Exchange: w.exchange, Allow: func(a netip.Addr) bool { return !a.IsLoopback() }}
	for name, want := range map[string]string{
		"_innkeeper.example.com": "abcdef more", "_innkeeper.shop.example.com": "shop", "_innkeeper.silent.example": "resolved", "_innkeeper.inside.example": "", "_innkeeper.alias.example": "far away", "_innkeeper.quiet.example": "referred",
	} {
		got, err := l.Texts(t.Context(), name)
		if err != nil || strings.Join(got, " ") != want {
			t.Errorf("%s: %q, %v, want %q", name, got, err, want)
		}
	}
	if got, err := l.Texts(t.Context(), "_innkeeper.nobody.invalid"); err == nil {
		t.Errorf("nobody answers: %q", got)
	}
}
