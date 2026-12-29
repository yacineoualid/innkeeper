// SPDX-License-Identifier: AGPL-3.0-only

package maild

import (
	"net/netip"
	"regexp"
	"slices"
	"strings"
)

// An old server, from which a domain was switched over, brings its mail here for as long as
// that one's records lead there (ADR-0064, decision 20). It has taken a message by then, and
// can only send it back to whoever is said to have written it. So nothing that it brings is
// refused for being spam. And it is judged by who gave it to the old server.

// Exim writes whom it has a message from in one of these ways, before anything that the other
// side said of itself:
//
//	from [203.0.113.9] (port=4711 helo=x) by old.example with esmtps …
//	from mx.far.example ([203.0.113.9]:4711 helo=x) by old.example with esmtps …
//	from anna by old.example with local …
var (
	gotFrom = regexp.MustCompile(`^from (?:([\w.-]+) \()?\[([0-9A-Fa-f:.]+)\]`)
	gotHelo = regexp.MustCompile(`^[^)]*[ (]helo=([^\s)]+)`)
	gotHow  = regexp.MustCompile(`^from .*? by [^\s]+ with ([\w-]+)`)
)

// led reports whether an old server brings a message for a domain that it leads on to here.
func (m *incoming) led() bool {
	from := m.client.from.Addr().Unmap().WithZone("")
	return slices.ContainsFunc(m.to, func(to string) bool {
		_, domain, _ := split(to)
		d := m.view.domains[domain]
		return d != nil && slices.Contains(d.LedFrom, from)
	})
}

// origin is who gave the old server a message that it brings: itself, for what one of its
// own programs or mailboxes wrote. If it does not say, or says something that is no address
// out there, nothing is known, and the message is judged without.
func (m *incoming) origin() client {
	nobody := client{server: m.client.server}
	i := slices.IndexFunc(m.headers, func(h header) bool { return strings.EqualFold(h.name, "Received") })
	if i < 0 {
		return nobody
	}
	line := strings.Join(strings.Fields(unfold(m.headers[i].value)), " ")
	how := gotHow.FindStringSubmatch(line)
	if how == nil {
		return nobody
	}
	from := gotFrom.FindStringSubmatch(line)
	// Those with an "a" at the end signed in, such as esmtpsa.
	if protocol := strings.TrimPrefix(how[1], "utf8"); from == nil || strings.HasPrefix(protocol, "local") || strings.HasPrefix(protocol, "esmtp") && strings.HasSuffix(protocol, "a") {
		return m.client
	}
	a, err := netip.ParseAddr(from[2])
	if err != nil {
		return nobody
	}
	switch a = a.Unmap(); {
	case a.IsLoopback():
		return m.client
	case a.IsPrivate(), a.IsLinkLocalUnicast(), a.IsUnspecified(), a.IsMulticast():
		return nobody
	}
	out := client{from: netip.AddrPortFrom(a, 0), server: m.client.server, name: from[1], helo: from[1]}
	if helo := gotHelo.FindStringSubmatch(line); helo != nil {
		out.helo = helo[1]
	}
	return out
}

// ip is the client's address in words, or nothing.
func (c client) ip() string {
	if !c.from.IsValid() {
		return ""
	}
	return c.from.Addr().String()
}
