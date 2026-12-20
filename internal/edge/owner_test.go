// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"context"
	"errors"
	"net"
	"os"
	"strings"
	"testing"

	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
)

// TestConnOwner connects to listeners of this process and reads their
// owner through the kernel's socket diagnostics.
func TestConnOwner(t *testing.T) {
	for _, network := range []string{"tcp4", "tcp6"} {
		addr := "127.0.0.1:0"
		if network == "tcp6" {
			addr = "[::1]:0"
		}
		ln, err := net.Listen(network, addr)
		if err != nil {
			t.Logf("%s: %v", network, err)
			continue
		}
		conn, err := net.Dial(network, ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		uid, err := connOwner(conn.LocalAddr().(*net.TCPAddr), conn.RemoteAddr().(*net.TCPAddr))
		if err != nil || uid != uint32(os.Getuid()) { //nolint:gosec // a UID
			t.Errorf("%s: owner %d, %v; want %d", network, uid, err, os.Getuid())
		}
		_ = conn.Close()
		_ = ln.Close()
	}
	// A connection that does not exist.
	a := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1}
	if _, _, err := diagLookup(a, a); !errors.Is(err, errNoSocket) {
		t.Errorf("no socket: %v", err)
	}
}

// TestTransportCheck checks the transport's decision with a stand-in for
// the kernel's answer.
func TestTransportCheck(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	var asked int
	tr := &Transport{owner: func(local, remote *net.TCPAddr) (uint32, error) {
		asked++
		if remote.String() != ln.Addr().String() || local.String() != conn.LocalAddr().String() {
			t.Errorf("asked about %v -> %v", local, remote)
		}
		return 100000, nil
	}}
	withOwner := func(uid uint32) context.Context {
		ctx := context.WithValue(context.Background(), caddyhttp.VarsCtxKey, map[string]any{})
		caddyhttp.SetVar(ctx, VarOwner, uid)
		return ctx
	}
	if err := tr.check(withOwner(100000), conn); err != nil {
		t.Errorf("the owner's: %v", err)
	}
	if err := tr.check(withOwner(100001), conn); err == nil || !strings.Contains(err.Error(), "user 100000's, not the site's user 100001") {
		t.Errorf("another's: %v", err)
	}
	// No owner in the route: no question asked.
	asked = 0
	if err := tr.check(context.WithValue(context.Background(), caddyhttp.VarsCtxKey, map[string]any{}), conn); err != nil || asked != 0 {
		t.Errorf("no owner: %v, asked %d", err, asked)
	}
	tr.owner = func(*net.TCPAddr, *net.TCPAddr) (uint32, error) { return 0, errNoSocket }
	if err := tr.check(withOwner(100000), conn); err == nil {
		t.Error("passed without an answer")
	}
}
