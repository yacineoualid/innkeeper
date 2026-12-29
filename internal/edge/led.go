// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

// An old server, from which a site was switched over, leads its visitors on to here for as
// long as it stands (ADR-0064, decisions 14 and 18). Without more, all of them would have that
// server's address: they would be one visitor for the limits, for the site's rules, and in its
// logs.

// forwardedFor is where a server that passes a request on writes whom it has it from.
const forwardedFor = "X-Forwarded-For"

// leads reports whether an old server passes a request on, for a site that it leads here.
func (h *Handler) leads(r *http.Request) bool {
	_, s := h.app.sh.table.lookup(r.Host)
	if s == nil {
		return false
	}
	_, led := ledBy(r, s.via)
	return led
}

func withoutPort(host string) string {
	if name, _, err := net.SplitHostPort(host); err == nil {
		return name
	}
	return host
}

// ledBy returns the request as its visitor made it, if one of these addresses of an old server
// passed it on; led is false for any other. Only the last entry counts, which the old server
// wrote itself: what stands before it, the visitor may have sent.
func ledBy(r *http.Request, via []netip.Addr) (_ *http.Request, led bool) {
	if len(via) == 0 {
		return r, false
	}
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || !slices.Contains(via, peer.Addr().Unmap().WithZone("")) {
		return r, false
	}
	lines := r.Header.Values(forwardedFor)
	if len(lines) == 0 {
		return r, false // it asks for itself
	}
	last := lines[len(lines)-1]
	from, err := netip.ParseAddr(strings.TrimSpace(last[strings.LastIndexByte(last, ',')+1:]))
	if err != nil {
		return r, true
	}
	// A program on the old server that asks over loopback is not one of this server's: they
	// may do more than visitors.
	if from = from.Unmap().WithZone(""); from.IsLoopback() || from.IsUnspecified() || from.IsMulticast() {
		return r, true
	}
	own := new(http.Request)
	*own = *r
	own.RemoteAddr = netip.AddrPortFrom(from, peer.Port()).String()
	return own, true
}
