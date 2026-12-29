// SPDX-License-Identifier: AGPL-3.0-only

package ftpd

import (
	"net"
	"net/netip"

	ftpserver "github.com/fclairamb/ftpserverlib"
)

// fakeContext is a connection of which only the addresses count.
type fakeContext struct {
	ftpserver.ClientContext
	local, remote net.Addr
}

func (f fakeContext) LocalAddr() net.Addr  { return f.local }
func (f fakeContext) RemoteAddr() net.Addr { return f.remote }

func mustPort(s string) netip.AddrPort { return netip.MustParseAddrPort(s) }
