// SPDX-License-Identifier: AGPL-3.0-only

package zone

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/miekg/dns"
)

// Delegation is where a domain leads, as the registry has it.
type Delegation struct {
	// Servers are the names of its name servers, sorted, without a dot at their
	// end. None if the registry does not know the domain.
	Servers []string
	// Signers are the domain's DS records there, as zone files have them: it is
	// signed if there are any.
	Signers []string
}

// Lookup asks other name servers about domains.
type Lookup struct {
	// Resolvers answer all questions, as address:port. None means those of
	// /etc/resolv.conf.
	Resolvers []string
	// Exchange asks a name server; nil means over the network.
	Exchange func(ctx context.Context, m *dns.Msg, server string) (*dns.Msg, error)
	// Allow says whether a name server at an address may be asked; nil means
	// those that the whole internet reaches. Whoever has a domain says where its
	// name servers are, and must not have Innkeeper ask around in its own network.
	Allow func(a netip.Addr) bool
}

// Public reports whether the whole internet reaches an address.
func Public(a netip.Addr) bool {
	return a.IsGlobalUnicast() && !a.IsPrivate() && !shared.Contains(a) && !siteLocal.Contains(a)
}

var (
	// shared is for the networks of providers, behind their translation of addresses.
	shared = netip.MustParsePrefix("100.64.0.0/10")
	// siteLocal is what private addresses of IPv6 were before fc00::/7 (RFC 3879). Virtual machines still get them, and
	// netip does not count them as private.
	siteLocal = netip.MustParsePrefix("fec0::/10")
)

const (
	// lookupTimeout bounds one question to one server, and udpTimeout how long it
	// has to answer over UDP.
	lookupTimeout = 3 * time.Second
	udpTimeout    = 1200 * time.Millisecond
	// maxTries is how many servers are asked the same.
	maxTries = 3
)

// resolvConf is where the system says who resolves names for it.
const resolvConf = "/etc/resolv.conf"

func (l *Lookup) resolvers() ([]string, error) {
	if len(l.Resolvers) > 0 {
		return l.Resolvers, nil
	}
	c, err := dns.ClientConfigFromFile(resolvConf)
	if err != nil {
		return nil, fmt.Errorf("read who resolves names: %w", err)
	}
	out := make([]string, len(c.Servers))
	for i, s := range c.Servers {
		out[i] = net.JoinHostPort(s, c.Port)
	}
	return out, nil
}

// ask asks the servers one after the other, over TCP where an answer is too
// long, until one knows. One that refuses or fails does not.
func (l *Lookup) ask(ctx context.Context, servers []string, name string, typ uint16, recurse bool) (*dns.Msg, error) {
	m := new(dns.Msg)
	m.SetQuestion(dns.Fqdn(name), typ)
	m.RecursionDesired = recurse
	m.SetEdns0(1232, false)
	exchange := l.Exchange
	if exchange == nil {
		exchange = overNetwork
	}
	err := errors.New("there is nobody to ask")
	for _, s := range servers[:min(len(servers), maxTries)] {
		var r *dns.Msg
		if r, err = exchange(ctx, m, s); err != nil {
			continue
		}
		if r.Rcode == dns.RcodeSuccess || r.Rcode == dns.RcodeNameError {
			return r, nil
		}
		err = fmt.Errorf("%s says %s of %s", s, dns.RcodeToString[r.Rcode], name)
	}
	return nil, err
}

func overNetwork(ctx context.Context, m *dns.Msg, server string) (*dns.Msg, error) {
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	// Name servers go silent over UDP if somebody asks a lot, as Innkeeper's own
	// does. Over TCP, they answer.
	quick, done := context.WithTimeout(ctx, udpTimeout)
	defer done()
	r, _, err := (&dns.Client{Net: "udp"}).ExchangeContext(quick, m, server)
	if err != nil || r.Truncated {
		r, _, err = (&dns.Client{Net: "tcp"}).ExchangeContext(ctx, m, server)
	}
	return r, err
}

const (
	// maxParents is how many of a registry's name servers are asked.
	maxParents = 4
	// maxReferrals is how many zones are asked on the way down to a registry.
	maxReferrals = 5
)

// Delegation asks the registry where a domain leads. A resolver cannot say that
// of a domain whose name servers do not know it, which is what matters most
// (ADR-0036, decision 12), so the registry's own name servers are asked.
func (l *Lookup) Delegation(ctx context.Context, domain string) (Delegation, error) {
	resolvers, err := l.resolvers()
	if err != nil {
		return Delegation{}, err
	}
	// The registry is the nearest name above that has name servers of its own.
	var parents []string
	for above := domain; len(parents) == 0; {
		if above == "." {
			return Delegation{}, errors.New("nobody says which name servers the top of all names has")
		}
		_, rest, ok := strings.Cut(above, ".")
		if above = rest; !ok || above == "" {
			above = "."
		}
		r, err := l.ask(ctx, resolvers, above, dns.TypeNS, true)
		if err != nil {
			return Delegation{}, fmt.Errorf("ask for the name servers of %q: %w", above, err)
		}
		parents = serversOf(r.Answer, above)
	}
	addresses := l.addresses(ctx, resolvers, parents[:min(len(parents), maxParents)])
	if len(addresses) == 0 {
		return Delegation{}, errors.New("the registry's name servers have no addresses")
	}
	var out Delegation
	for range maxReferrals {
		r, err := l.ask(ctx, addresses, domain, dns.TypeNS, false)
		if err != nil {
			return Delegation{}, fmt.Errorf("ask the registry: %w", err)
		}
		// It answers itself where it has both, and refers to others where not.
		if out.Servers = serversOf(slices.Concat(r.Answer, r.Ns), domain); len(out.Servers) > 0 {
			break
		}
		// Some resolvers do not say which name servers an ending has. Then it was
		// one further up that was asked, and it refers to the registry.
		next := between(r.Ns, domain)
		if len(next) == 0 {
			return out, nil
		}
		if addresses = l.addresses(ctx, resolvers, next[:min(len(next), maxParents)]); len(addresses) == 0 {
			return Delegation{}, errors.New("the registry's name servers have no addresses")
		}
	}
	if len(out.Servers) == 0 {
		return out, errors.New("the registries refer to each other")
	}
	r, err := l.ask(ctx, addresses, domain, dns.TypeDS, false)
	if err != nil {
		return Delegation{}, fmt.Errorf("ask the registry: %w", err)
	}
	for _, rr := range r.Answer {
		if ds, ok := rr.(*dns.DS); ok && strings.EqualFold(ds.Hdr.Name, dns.Fqdn(domain)) {
			out.Signers = append(out.Signers, strings.TrimPrefix(ds.String(), ds.Hdr.String()))
		}
	}
	slices.Sort(out.Signers)
	return out, nil
}

// between returns the name servers of a zone above a domain that somebody further up
// refers to.
func between(records []dns.RR, domain string) []string {
	for _, rr := range records {
		if ns, ok := rr.(*dns.NS); ok && ns.Hdr.Name != "." && dns.IsSubDomain(ns.Hdr.Name, dns.Fqdn(domain)) {
			return serversOf(records, ns.Hdr.Name)
		}
	}
	return nil
}

// serversOf returns the name servers that records name for a domain.
func serversOf(records []dns.RR, domain string) []string {
	var out []string
	for _, rr := range records {
		if ns, ok := rr.(*dns.NS); ok && strings.EqualFold(ns.Hdr.Name, dns.Fqdn(domain)) {
			out = append(out, strings.ToLower(strings.TrimSuffix(ns.Ns, ".")))
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// addresses returns where to ask name servers, IPv4 first.
func (l *Lookup) addresses(ctx context.Context, resolvers, names []string) []string {
	allow := l.Allow
	if allow == nil {
		allow = Public
	}
	var out []string
	for _, typ := range []uint16{dns.TypeA, dns.TypeAAAA} {
		for _, n := range names {
			r, err := l.ask(ctx, resolvers, n, typ, true)
			if err != nil {
				continue
			}
			for _, rr := range r.Answer {
				var ip net.IP
				switch v := rr.(type) {
				case *dns.A:
					ip = v.A
				case *dns.AAAA:
					ip = v.AAAA
				}
				if a, ok := netip.AddrFromSlice(ip); ok && allow(a.Unmap()) {
					out = append(out, netip.AddrPortFrom(a.Unmap(), 53).String())
				}
			}
		}
	}
	return out
}
