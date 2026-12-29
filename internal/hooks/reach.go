// SPDX-License-Identifier: AGPL-3.0-only

package hooks

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"syscall"
	"time"

	"github.com/yacineoualid/innkeeper/internal/inside"
)

// The staff choose what the control plane calls, and it stands where outsiders do not: beside
// services that trust whoever reaches them. So it is looked at each address when it connects, and not
// at the name, which can lead somewhere else a second later (ADR-0057, decision 24).

// Reach says whether something can be sent to an address: to a machine in a private network only
// with private. That of the control plane is inside.Reach.
type Reach func(to netip.AddrPort, private bool) error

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
			return inside.ErrNever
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
