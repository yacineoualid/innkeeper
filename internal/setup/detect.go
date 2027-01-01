// SPDX-License-Identifier: AGPL-3.0-only

package setup

import (
	"net"
	"net/netip"
	"strings"

	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
)

// notPublic are ranges that are neither private nor reachable from the
// internet: shared address space (carrier-grade NAT), documentation,
// benchmarking, and the private addresses that IPv6 had at first.
var notPublic = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("fec0::/10"),
}

// isPublic reports whether ip can be reached from the internet.
func isPublic(ip netip.Addr) bool {
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, p := range notPublic {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

// detect describes the control plane's own server.
func (s *Service) detect() *setupv1.DetectedServer {
	d := &setupv1.DetectedServer{PublicUrlHost: s.publicHost}
	if h, err := s.cfg.Hostname(); err == nil {
		d.Hostname = strings.ToLower(strings.TrimSuffix(h, "."))
	}
	addrs, err := s.cfg.InterfaceAddrs()
	if err != nil {
		s.log.Warn("cannot list the server's addresses", "error", err)
	}
	publicV4 := false
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip, ok := netip.AddrFromSlice(n.IP)
		if !ok {
			continue
		}
		ip = ip.Unmap()
		if !ip.IsGlobalUnicast() {
			continue // loopback, link-local, multicast
		}
		public := isPublic(ip)
		publicV4 = publicV4 || (public && ip.Is4())
		d.Addresses = append(d.Addresses, &setupv1.DetectedAddress{Ip: ip.String(), Public: public})
	}
	d.BehindNat = !publicV4
	return d
}

// publicAddresses returns the addresses to check: the answers' public
// addresses, or else the public ones detected.
func publicAddresses(a *setupv1.SetupAnswers, d *setupv1.DetectedServer) []string {
	var out []string
	for _, ip := range []string{a.GetIdentity().GetPublicIpv4(), a.GetIdentity().GetPublicIpv6()} {
		if ip != "" {
			out = append(out, ip)
		}
	}
	if len(out) > 0 {
		return out
	}
	for _, addr := range d.GetAddresses() {
		if addr.GetPublic() {
			out = append(out, addr.GetIp())
		}
	}
	return out
}
