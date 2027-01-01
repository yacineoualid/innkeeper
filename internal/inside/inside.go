// SPDX-License-Identifier: AGPL-3.0-only

// Package inside knows the addresses that are inside a network, and not on the internet. What
// stands there, such as a database or a printer, often trusts whoever can reach it. So customers'
// projects do not (ADR-0052, decision 19), but for what somebody opens.
package inside

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

func networks(all ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(all))
	for i, s := range all {
		out[i] = netip.MustParsePrefix(s)
	}
	return out
}

var (
	closed4 = networks("10.0.0.0/8", "100.64.0.0/10", "172.16.0.0/12", "192.168.0.0/16",
		"169.254.0.0/16", "192.0.0.0/24", "168.63.129.16/32", // the last two are cloud providers', too
		"224.0.0.0/4", "255.255.255.255/32") // all machines of a network at once
	closed6 = networks("fc00::/7", "fe80::/10", "fec0::/10", "ff00::/8")

	// telling are the addresses at which cloud providers tell a server about itself, often with
	// keys for the account that it belongs to: AWS and most others, Alibaba, Azure, Oracle, and AWS
	// and Google over IPv6. Nobody opens these.
	telling = networks("169.254.0.0/16", "100.100.100.200/32", "168.63.129.16/32", "192.0.0.0/24", "fe80::/10", "fd00:ec2::/32", "fd20:ce::/32")
)

// Closed returns the networks that are inside, for IPv4 and IPv6. They do not overlap.
func Closed() (four, six []netip.Prefix) { return slices.Clone(closed4), slices.Clone(closed6) }

// Is reports whether an address is inside a network.
func Is(a netip.Addr) bool {
	a = a.Unmap().WithZone("")
	return slices.ContainsFunc(slices.Concat(closed4, closed6), func(p netip.Prefix) bool { return p.Contains(a) })
}

// Tells reports whether cloud providers tell a server about itself at an address.
func Tells(a netip.Addr) bool {
	a = a.Unmap().WithZone("")
	return slices.ContainsFunc(telling, func(p netip.Prefix) bool { return p.Contains(a) })
}

var (
	// nowhere are networks that are not on the internet and in no private network either: for
	// examples, tests, and for later. The last three wrap an IPv4 address that nobody would see.
	nowhere = networks("0.0.0.0/8", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
		"100::/64", "2001:db8::/32", "3fff::/20", "2001::/32", "2002::/16", "64:ff9b:1::/48")
	// translated is how a server that has only IPv6 reaches IPv4.
	translated = netip.MustParsePrefix("64:ff9b::/96")
)

// Nowhere reports whether an address belongs to no network that there is.
func Nowhere(a netip.Addr) bool {
	a = a.Unmap().WithZone("")
	return slices.ContainsFunc(nowhere, func(p netip.Prefix) bool { return p.Contains(a) })
}

// Reached is the address at which a connection to another one ends: a server with IPv6 alone
// reaches those of IPv4 by addresses that have them at their end.
func Reached(a netip.Addr) netip.Addr {
	a = a.Unmap().WithZone("")
	if translated.Contains(a) {
		b := a.As16()
		return netip.AddrFrom4([4]byte(b[12:]))
	}
	return a
}

// Outside reports whether an address is one of the internet, where anybody may connect.
func Outside(a netip.Addr) bool {
	a = Reached(a)
	return a.IsValid() && !a.IsUnspecified() && !a.IsLoopback() && !a.IsMulticast() && !a.IsLinkLocalUnicast() && !Nowhere(a) && !Tells(a) && !Is(a)
}

// Parse reads an address or a network.
func Parse(s string) (netip.Prefix, error) {
	s = strings.TrimSpace(s)
	if a, err := netip.ParseAddr(s); err == nil && a.Zone() == "" {
		a = a.Unmap()
		return netip.PrefixFrom(a, a.BitLen()), nil
	}
	p, err := netip.ParsePrefix(s)
	if err != nil || p.Addr().Is4In6() {
		return netip.Prefix{}, fmt.Errorf("%q is not an address such as 10.0.0.5, or a network such as 10.0.5.0/24", s)
	}
	return p.Masked(), nil
}

// Check reads an address or a network inside that somebody wants to open for customers' projects,
// and writes it as it is kept.
func Check(s string) (string, error) {
	p, err := Parse(s)
	if err != nil {
		return "", err
	}
	in := func(n netip.Prefix) bool { return n.Bits() <= p.Bits() && n.Contains(p.Addr()) }
	switch {
	case p.Addr().IsMulticast() || p.Addr() == netip.AddrFrom4([4]byte{255, 255, 255, 255}):
		return "", errors.New(Text(p) + " is for all machines of a network at once, and stays closed")
	case slices.ContainsFunc(telling, p.Overlaps):
		return "", errors.New("at " + Text(p) + ", cloud providers tell a server about itself, often with keys for its account: that stays closed")
	case !slices.ContainsFunc(slices.Concat(closed4, closed6), in):
		return "", errors.New(Text(p) + " is not in a private network, so projects reach it already")
	}
	return Text(p), nil
}

// Text writes a network, and a single address without its length.
func Text(p netip.Prefix) string {
	if p.IsSingleIP() {
		return p.Addr().String()
	}
	return p.String()
}

// Distinct sorts networks, and leaves out those that are in others.
func Distinct(all []netip.Prefix) []netip.Prefix {
	all = slices.Clone(all)
	slices.SortFunc(all, func(a, b netip.Prefix) int {
		if c := a.Addr().Compare(b.Addr()); c != 0 {
			return c
		}
		return a.Bits() - b.Bits()
	})
	var out []netip.Prefix
	for _, p := range all {
		if n := len(out); n == 0 || !out[n-1].Overlaps(p) {
			out = append(out, p)
		}
	}
	return out
}
