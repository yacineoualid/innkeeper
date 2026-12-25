// SPDX-License-Identifier: AGPL-3.0-only

package core

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/user"
	"strconv"
	"strings"
	"sync/atomic"

	"golang.org/x/sys/unix"
)

// EdgeDoor is where the edge hands the panel's requests to the control plane
// (ADR-0030, decision 3): a Unix socket that takes connections from the edge's
// user and root alone. What comes through it says in X-Forwarded-For who the
// visitor is, and nowhere else is that believed: any program on the server can
// reach the other listener.
type EdgeDoor struct {
	// Socket is the socket's path; empty for no door.
	Socket string
	// User is the name of the user that the edge runs as.
	User string
	// Banned reports whether an address may not reach the panel; nil for
	// never. The servers' firewalls cannot keep it out here, as the edge
	// serves the sites on the same port.
	Banned func(netip.Addr) bool
}

func (s *Server) openDoor(ctx context.Context) (net.Listener, error) {
	name := s.cfg.Edge.Socket
	// One that an earlier run left.
	if err := os.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("the edge's socket: %w", err)
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "unix", name)
	if err != nil {
		return nil, fmt.Errorf("the edge's socket: %w", err)
	}
	// Who connects is looked at afterwards (edgeOnly).
	if err := os.Chmod(name, 0o666); err != nil { //nolint:gosec // see above
		_ = ln.Close()
		return nil, fmt.Errorf("the edge's socket: %w", err)
	}
	return &edgeOnly{Listener: ln, name: s.cfg.Edge.User, log: s.log}, nil
}

func (s *Server) serveDoor(ctx context.Context, ln net.Listener) error {
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	srv := s.httpServer(s.fromEdge(s.handler), &protocols)
	s.log.Info("the edge can serve the panel", "socket", s.cfg.Edge.Socket)
	return s.serveUntil(ctx, srv, func() error { return srv.Serve(ln) })
}

// fromEdge gives each request the visitor's address.
func (s *Server) fromEdge(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The edge replaces what the visitor sent. Of several, the last is the
		// edge's own.
		all := strings.Join(r.Header.Values("X-Forwarded-For"), ",")
		addr, err := netip.ParseAddr(strings.TrimSpace(all[strings.LastIndexByte(all, ',')+1:]))
		if err != nil {
			http.Error(w, "the edge does not say whose request this is", http.StatusBadRequest)
			return
		}
		addr = addr.Unmap().WithZone("")
		if s.cfg.Edge.Banned != nil && s.cfg.Edge.Banned(addr) {
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, "Too many sign-ins from your address failed, so it cannot reach this panel for a while.", http.StatusForbidden)
			return
		}
		r.RemoteAddr = netip.AddrPortFrom(addr, 0).String()
		w.Header().Set("Strict-Transport-Security", hsts)
		next.ServeHTTP(w, r)
	})
}

// edgeOnly passes on the connections of one user, and of root.
type edgeOnly struct {
	net.Listener
	name string
	log  *slog.Logger
	// uid is the user's ID plus one, once it is known: the edge may be
	// installed after the control plane has started.
	uid atomic.Int64
}

func (l *edgeOnly) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		uid, err := peerUID(conn)
		if err == nil && (uid == 0 || l.is(uid)) {
			return conn, nil
		}
		l.log.Warn("refused a connection to the edge's socket", "uid", uid, "error", err)
		_ = conn.Close()
	}
}

func (l *edgeOnly) is(uid uint32) bool {
	known := l.uid.Load()
	if known == 0 {
		u, err := user.Lookup(l.name)
		if err != nil {
			return false
		}
		id, err := strconv.ParseUint(u.Uid, 10, 32)
		if err != nil {
			return false
		}
		known = int64(id) + 1 //nolint:gosec // 32 bits
		l.uid.Store(known)
	}
	return int64(uid)+1 == known
}

// peerUID returns the user of the program at the other end.
func peerUID(conn net.Conn) (uint32, error) {
	c, ok := conn.(*net.UnixConn)
	if !ok {
		return 0, errors.New("not a Unix socket")
	}
	raw, err := c.SyscallConn()
	if err != nil {
		return 0, err
	}
	var cred *unix.Ucred
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		cred, credErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) //nolint:gosec // a file descriptor
	}); err != nil {
		return 0, err
	}
	if credErr != nil {
		return 0, credErr
	}
	return cred.Uid, nil
}
