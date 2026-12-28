// SPDX-License-Identifier: AGPL-3.0-only

package hooks

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"syscall"
	"time"

	"github.com/yacineoualid/innkeeper/internal/inside"
)

// The staff choose what the control plane calls, and it stands where outsiders do not: beside
// services that trust whoever reaches them. So it is looked at each address when it connects, and not
// at the name, which can lead somewhere else a second later (ADR-0057, decision 24).

var (
	errHere   = errors.New("this is the server itself, where only port 443 can be reached")
	errInside = errors.New("this is a machine in a private network: say that it may be one")
	errNever  = errors.New("nothing is sent to an address like this one")
)

func prefixes(all ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(all))
	for i, s := range all {
		out[i] = netip.MustParsePrefix(s)
	}
	return out
}

var (
	// nowhere are networks that are not on the internet and in no private network either: for
	// examples, tests, and for later. The last three wrap an IPv4 address that nobody would see.
	nowhere = prefixes("0.0.0.0/8", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
		"100::/64", "2001:db8::/32", "3fff::/20", "2001::/32", "2002::/16", "64:ff9b:1::/48")
	// translated is how a server that has only IPv6 reaches IPv4.
	translated = netip.MustParsePrefix("64:ff9b::/96")
)

// reach reports why nothing is sent to an address, or nil. Those of this server are own.
func reach(to netip.AddrPort, private bool, own []netip.Addr) error {
	a := to.Addr().Unmap().WithZone("")
	if translated.Contains(a) {
		b := a.As16()
		a = netip.AddrFrom4([4]byte(b[12:]))
	}
	in := func(p netip.Prefix) bool { return p.Contains(a) }
	switch {
	case !a.IsValid(), a.IsUnspecified(), a.IsMulticast(), a.IsLinkLocalUnicast(), slices.ContainsFunc(nowhere, in), inside.Tells(a):
		return errNever
	case a.IsLoopback():
		return errHere
	case slices.Contains(own, a) && to.Port() != 443:
		// A site here can take webhooks. All else listens for this server alone, and the firewall
		// does not keep out what comes from it.
		return errHere
	case inside.Is(a) && !private:
		return errInside
	}
	return nil
}

// ownAddresses returns those that this server has now.
func ownAddresses() ([]netip.Addr, error) {
	all, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	var out []netip.Addr
	for _, a := range all {
		if n, ok := a.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(n.IP); ok {
				out = append(out, ip.Unmap())
			}
		}
	}
	return out, nil
}

// Reach says whether something can be sent to an address: to a machine in a private network only
// with private.
type Reach func(to netip.AddrPort, private bool) error

// outside is the Reach of the control plane.
func outside(to netip.AddrPort, private bool) error {
	own, err := ownAddresses()
	if err != nil {
		return err
	}
	return reach(to, private, own)
}

const (
	// longestTry is for all of it: finding, connecting, sending, and the answer.
	longestTry = 15 * time.Second
	// longestAnswer is how much of an answer is kept, for people to look at.
	longestAnswer = 1 << 10
)

// client returns what sends to one address, for as long as there is something to send.
func client(cfg Config, private bool) (*http.Client, func()) {
	dialer := &net.Dialer{Timeout: 5 * time.Second, ControlContext: func(_ context.Context, _, address string, _ syscall.RawConn) error {
		to, err := netip.ParseAddrPort(address)
		if err != nil {
			return errNever
		}
		return cfg.Reach(to, private)
	}}
	// No proxy: it would connect somewhere without being looked at.
	t := &http.Transport{DialContext: dialer.DialContext, TLSClientConfig: cfg.Trust.Clone(), TLSHandshakeTimeout: 5 * time.Second, ForceAttemptHTTP2: true, MaxIdleConnsPerHost: 1, MaxResponseHeaderBytes: 64 << 10, DisableCompression: true}
	return &http.Client{
		Transport: t, Timeout: cfg.Patience,
		// Where an answer sends it, nobody has said that it may go.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, t.CloseIdleConnections
}
