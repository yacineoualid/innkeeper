// SPDX-License-Identifier: AGPL-3.0-only

package core

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestEdgeDoor serves the panel through the edge's socket: with the address
// that the edge gives, to the edge's user alone, and not to who is banned.
func TestEdgeDoor(t *testing.T) {
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	socket := filepath.Join(dir, "edge.sock")
	if err := os.WriteFile(socket, nil, 0o600); err != nil { // left by an earlier run
		t.Fatal(err)
	}
	tell := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, r.RemoteAddr) })
	s, err := New(Config{
		Listen: "127.0.0.1:0",
		Edge: EdgeDoor{Socket: socket, User: me.Username, Banned: func(a netip.Addr) bool {
			return a == netip.MustParseAddr("192.0.2.66")
		}},
		Routes: map[string]http.Handler{"GET /who": tell},
	}, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()

	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", socket)
	}}}
	ask := func(from ...string) (int, string, http.Header) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://panel.test/who", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header["X-Forwarded-For"] = from
		var resp *http.Response
		for range 50 {
			if resp, err = client.Do(req); err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, string(b), resp.Header
	}
	for _, tc := range []struct {
		from []string
		code int
		want string
	}{
		{[]string{"192.0.2.7"}, http.StatusOK, "192.0.2.7:0"},
		{[]string{"2001:db8::7"}, http.StatusOK, "[2001:db8::7]:0"},
		{[]string{"::ffff:192.0.2.7"}, http.StatusOK, "192.0.2.7:0"},
		// What a visitor put before the edge's own.
		{[]string{"9.9.9.9, 192.0.2.7"}, http.StatusOK, "192.0.2.7:0"},
		{[]string{"9.9.9.9", "192.0.2.7"}, http.StatusOK, "192.0.2.7:0"},
		{[]string{"9.9.9.9, 192.0.2.66"}, http.StatusForbidden, "for a while"},
		{[]string{"::ffff:192.0.2.66"}, http.StatusForbidden, "for a while"},
		{nil, http.StatusBadRequest, "whose request"},
		{[]string{"somebody"}, http.StatusBadRequest, "whose request"},
		{[]string{"192.0.2.7,"}, http.StatusBadRequest, "whose request"},
	} {
		code, body, header := ask(tc.from...)
		if code != tc.code || !strings.Contains(body, tc.want) {
			t.Errorf("from %q: %d %q, want %d %q", tc.from, code, body, tc.code, tc.want)
		}
		if code == http.StatusOK && header.Get("Strict-Transport-Security") == "" {
			t.Error("browsers are not told to use HTTPS only")
		}
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("it did not stop")
	}
}

// TestEdgeDoorRefuses keeps out every user but the edge's and root.
func TestEdgeDoorRefuses(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "edge.sock")
	s, err := New(Config{Edge: EdgeDoor{Socket: socket, User: "nobody-by-that-name"}}, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	ln, err := s.openDoor(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	came := make(chan struct{}, 1)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
			came <- struct{}{}
		}
	}()

	// Another user connects: this test itself, or, if root runs it, a program
	// as nobody.
	if os.Geteuid() == 0 {
		for dir := filepath.Dir(socket); dir != os.TempDir() && dir != "/"; dir = filepath.Dir(dir) {
			if err := os.Chmod(dir, 0o755); err != nil { //nolint:gosec // for nobody
				t.Fatal(err)
			}
		}
		cmd := exec.CommandContext(t.Context(), "python3", "-c", "import socket,sys\ns=socket.socket(socket.AF_UNIX); s.connect(sys.argv[1]); s.settimeout(3); sys.exit(0 if s.recv(1)==b'' else 1)", socket)
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 65534, Gid: 65534, NoSetGroups: true}}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Skipf("cannot connect as nobody: %v %s", err, out)
		}
	} else {
		var d net.Dialer
		conn, err := d.DialContext(t.Context(), "unix", socket)
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		if n, err := conn.Read(make([]byte, 1)); n != 0 || err == nil {
			t.Error("the connection stayed open")
		}
		_ = conn.Close()
	}
	select {
	case <-came:
		t.Error("another user came in")
	case <-time.After(100 * time.Millisecond):
	}
}
