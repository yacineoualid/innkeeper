// SPDX-License-Identifier: AGPL-3.0-only

package sockowner

import (
	"errors"
	"net"
	"os"
	"testing"
)

// TestOf connects to listeners of this process and reads their
// owner through the kernel's socket diagnostics.
func TestOf(t *testing.T) {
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
		uid, err := Of(conn.LocalAddr().(*net.TCPAddr), conn.RemoteAddr().(*net.TCPAddr))
		if err != nil || uid != uint32(os.Getuid()) { //nolint:gosec // a UID
			t.Errorf("%s: owner %d, %v; want %d", network, uid, err, os.Getuid())
		}
		// It was never accepted: the kernel gives it no inode, and its
		// listener is found instead.
		local, remote := conn.LocalAddr().(*net.TCPAddr), conn.RemoteAddr().(*net.TCPAddr)
		if far, err := diagLookup(local, remote); err != nil || far.state != tcpEstablished || far.inode != 0 {
			t.Errorf("%s: a connection that waits: %+v, %v", network, far, err)
		}
		l, err := diagLookup(&net.TCPAddr{IP: make(net.IP, len(remote.IP))}, remote)
		if err != nil || l.state != tcpListen || l.uid != uint32(os.Getuid()) || l.inode == 0 { //nolint:gosec // a UID
			t.Errorf("%s: its listener: %+v, %v", network, l, err)
		}
		accepted, err := ln.Accept()
		if err != nil {
			t.Fatal(err)
		}
		if far, err := diagLookup(local, remote); err != nil || far.inode == 0 {
			t.Errorf("%s: accepted: %+v, %v", network, far, err)
		}
		_ = accepted.Close()
		_ = conn.Close()
		_ = ln.Close()
	}
	// A connection that does not exist.
	a := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1}
	if _, err := diagLookup(a, a); !errors.Is(err, ErrNoSocket) {
		t.Errorf("no socket: %v", err)
	}
}

// TestOfUnaccepted: before Linux 6.17, a connection that is not
// accepted yet is root's, as Ubuntu 24.04 and AlmaLinux 9 have it. Its
// listener tells whose it is.
func TestOfUnaccepted(t *testing.T) {
	const app, squatter = 100000, 100001
	waits := tcpSocket{state: tcpEstablished}
	accepted := func(uid uint32) tcpSocket { return tcpSocket{state: tcpEstablished, uid: uid, inode: 7} }
	listens := func(uid uint32) tcpSocket { return tcpSocket{state: tcpListen, uid: uid, inode: 8} }
	local, remote := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 40000}, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 21000}
	for name, tc := range map[string]struct {
		far, listener []tcpSocket // the answers in turn; the last one stays
		want          uint32
		fails         bool
	}{
		"accepted":                         {far: []tcpSocket{accepted(app)}, want: app},
		"waits":                            {far: []tcpSocket{waits}, listener: []tcpSocket{listens(app)}, want: app},
		"waits at another's":               {far: []tcpSocket{waits}, listener: []tcpSocket{listens(squatter)}, want: squatter},
		"accepted meanwhile":               {far: []tcpSocket{waits, accepted(squatter)}, listener: []tcpSocket{listens(app)}, want: squatter},
		"its listener left, another came":  {far: []tcpSocket{waits, {}}, listener: []tcpSocket{listens(app)}, fails: true},
		"no listener any more":             {far: []tcpSocket{waits}, listener: []tcpSocket{{}}, fails: true},
		"a request socket, then it waits":  {far: []tcpSocket{{state: 3}, waits}, listener: []tcpSocket{listens(app)}, want: app},
		"root's own, as accepted by root":  {far: []tcpSocket{accepted(0)}, want: 0},
		"a connection the app closed soon": {far: []tcpSocket{{state: 6}}, fails: true},
	} {
		next := func(answers *[]tcpSocket) (tcpSocket, error) {
			a := (*answers)[0]
			if len(*answers) > 1 {
				*answers = (*answers)[1:]
			}
			if a == (tcpSocket{}) {
				return a, ErrNoSocket
			}
			return a, nil
		}
		uid, err := ofFrom(func(l, r *net.TCPAddr) (tcpSocket, error) {
			if r != remote {
				t.Errorf("%s: asked about %v", name, r)
			}
			if l == local {
				return next(&tc.far)
			}
			return next(&tc.listener)
		}, local, remote)
		if (err != nil) != tc.fails || uid != tc.want {
			t.Errorf("%s: owner %d, %v; want %d", name, uid, err, tc.want)
		}
	}
}
