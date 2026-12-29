// SPDX-License-Identifier: AGPL-3.0-only

package inside

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"syscall"
)

// The control plane connects to what somebody entered, such as a webhook or a relay for emails, and it
// stands where outsiders do not. So it looks at each address when it connects, and not at the name, which
// can lead somewhere else a second later.

// Why nothing is sent to an address, as the end of a sentence.
var (
	ErrHere   = errors.New("this is the server itself, where only port 443 can be reached")
	ErrInside = errors.New("this is a machine in a private network: say that it may be one")
	ErrNever  = errors.New("nothing is sent to an address like this one")
)

// reach reports why nothing is sent to an address, or nil. Those of this server are own.
func reach(to netip.AddrPort, private bool, own []netip.Addr) error {
	a := Reached(to.Addr())
	switch {
	case !a.IsValid(), a.IsUnspecified(), a.IsMulticast(), a.IsLinkLocalUnicast(), Nowhere(a), Tells(a):
		return ErrNever
	case a.IsLoopback():
		return ErrHere
	case slices.Contains(own, a) && to.Port() != 443:
		// A site here can take webhooks. All else listens for this server alone, and the firewall
		// does not keep out what comes from it.
		return ErrHere
	case Is(a) && !private:
		return ErrInside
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

// Reach says whether this server may connect to an address for somebody: to a machine in a private
// network only with private, and to itself only where its sites are.
func Reach(to netip.AddrPort, private bool) error {
	own, err := ownAddresses()
	if err != nil {
		return err
	}
	return reach(to, private, own)
}

// Control is a net.Dialer's ControlContext that connects only where Reach allows it, without private.
func Control(_ context.Context, _, address string, _ syscall.RawConn) error {
	to, err := netip.ParseAddrPort(address)
	if err != nil {
		return ErrNever
	}
	return Reach(to, false)
}
