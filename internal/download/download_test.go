// SPDX-License-Identifier: AGPL-3.0-only

package download

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
)

// tunnel sends messages until it is closed.
type tunnel struct {
	next   func() *agentv1.TunnelRequest
	closed chan struct{}
	once   sync.Once
}

func (t *tunnel) Receive() (*agentv1.TunnelRequest, error) {
	if m := t.next(); m != nil {
		return m, nil
	}
	return nil, errors.New("closed")
}

func (t *tunnel) Close() { t.once.Do(func() { close(t.closed) }) }

func messages(all ...*agentv1.TunnelRequest) func() *agentv1.TunnelRequest {
	return func() *agentv1.TunnelRequest {
		if len(all) == 0 {
			return nil
		}
		m := all[0]
		all = all[1:]
		return m
	}
}

func serve(t *testing.T, size *uint64, next func() *agentv1.TunnelRequest) (url string, tun *tunnel) {
	t.Helper()
	tun = &tunnel{next: next, closed: make(chan struct{})}
	l := New("/x/", time.Now, nil, auth.PermHostingManage, func(string) uuid.UUID { return uuid.Nil }, func(context.Context, string) (Content, error) {
		return Content{Name: "é \"a\"\n.zip", Size: size, Tunnel: tun}, nil
	})
	p := &auth.Principal{UserID: uuid.New(), SessionID: uuid.New(), Role: auth.RoleOwner}
	url, _, err := l.Add(p, "it")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc(l.Pattern(), func(w http.ResponseWriter, r *http.Request) {
		l.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), p)))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL + url, tun
}

func TestDownload(t *testing.T) {
	five, six := uint64(5), uint64(6)
	hello, end := &agentv1.TunnelRequest{Data: []byte("hello")}, &agentv1.TunnelRequest{End: &agentv1.TunnelEnd{}}
	for name, tc := range map[string]struct {
		size *uint64
		next func() *agentv1.TunnelRequest
		ok   bool
	}{
		"whole":                {&five, messages(hello, end), true},
		"of a size not known":  {nil, messages(hello, hello, end), true},
		"one that breaks off":  {nil, messages(hello), false},
		"one that fails":       {nil, messages(hello, &agentv1.TunnelRequest{End: &agentv1.TunnelEnd{ExitCode: 1}}), false},
		"too short":            {&six, messages(hello, end), false},
		"longer than it said":  {&five, messages(hello, hello, end), false},
		"nothing, but it ends": {nil, messages(end), true},
	} {
		url, tun := serve(t, tc.size, tc.next)
		res, err := http.Get(url) //nolint:noctx,gosec // a test's server
		if err != nil {
			t.Fatal(name, err)
		}
		_, err = io.ReadAll(res.Body)
		_ = res.Body.Close()
		if (err == nil) != tc.ok {
			t.Errorf("%s: %v", name, err)
		}
		if got := res.Header.Get("Content-Disposition"); got != "attachment; filename*=utf-8''%C3%A9%20%22a%22%0A.zip" {
			t.Errorf("%s: %s", name, got)
		}
		<-tun.closed
	}
}

// TestDownloadStalls: one that nobody reads ends.
func TestDownloadStalls(t *testing.T) {
	defer func(d time.Duration) { stallLimit = d }(stallLimit)
	stallLimit = 50 * time.Millisecond
	url, tun := serve(t, nil, func() *agentv1.TunnelRequest { return &agentv1.TunnelRequest{Data: make([]byte, 32<<10)} })
	req, err := http.NewRequest(http.MethodGet, url, nil) //nolint:noctx // a test's
	if err != nil {
		t.Fatal(err)
	}
	c, err := net.Dial("tcp", req.URL.Host) //nolint:noctx // a test's
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if err := req.Write(c); err != nil {
		t.Fatal(err)
	}
	if _, err := http.ReadResponse(bufio.NewReader(c), req); err != nil { //nolint:bodyclose // it is never read
		t.Fatal(err)
	}
	select {
	case <-tun.closed:
	case <-time.After(20 * time.Second):
		t.Error("it goes on for ever")
	}
}

func TestLinks(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	l := New("/x/", func() time.Time { return now }, nil, auth.PermHostingManage, func(int) uuid.UUID { return uuid.Nil }, func(context.Context, int) (Content, error) {
		return Content{}, connect.NewError(connect.CodeUnavailable, "the server is off")
	})
	me := &auth.Principal{UserID: uuid.New(), SessionID: uuid.New(), Role: auth.RoleOwner}
	get := func(p *auth.Principal, url string) int {
		r := httptest.NewRequestWithContext(auth.WithPrincipal(t.Context(), p), http.MethodGet, url, nil)
		r.SetPathValue("ticket", url[len("/x/"):])
		w := httptest.NewRecorder()
		l.ServeHTTP(w, r)
		return w.Code
	}
	url, expires, err := l.Add(me, 1)
	if err != nil || !expires.Equal(now.Add(TTL)) {
		t.Fatal(url, expires, err)
	}
	for name, p := range map[string]*auth.Principal{
		"another session": {UserID: me.UserID, SessionID: uuid.New(), Role: auth.RoleOwner},
		"another person":  {UserID: uuid.New(), SessionID: me.SessionID, Role: auth.RoleOwner},
		"who may not":     {UserID: me.UserID, SessionID: me.SessionID, Role: auth.RoleBilling},
	} {
		if code := get(p, url); code != http.StatusNotFound {
			t.Errorf("%s: %d", name, code)
		}
	}
	if code := get(me, url); code != http.StatusServiceUnavailable {
		t.Errorf("the link: %d", code)
	}
	if code := get(me, url); code != http.StatusNotFound {
		t.Errorf("a second use: %d", code)
	}
	url, _, _ = l.Add(me, 1)
	now = now.Add(TTL)
	if code := get(me, url); code != http.StatusNotFound {
		t.Errorf("an expired one: %d", code)
	}
	for range MaxTickets {
		if _, _, err := l.Add(me, 1); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := l.Add(me, 1); connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Errorf("too many: %v", err)
	}
	now = now.Add(TTL)
	if _, _, err := l.Add(me, 1); err != nil {
		t.Errorf("once those have expired: %v", err)
	}
}

// changing is an auth.Access whose answers change.
type changing struct {
	auth.StaffOnly
	may, still atomic.Bool
	asked      atomic.Value
}

func (c *changing) May(_ context.Context, _ *auth.Principal, in auth.Scope, permission string) (bool, error) {
	c.asked.Store(in.Project.String() + " " + permission)
	return c.may.Load(), nil
}

func (c *changing) Still(context.Context, *auth.Principal, auth.Scope, string) (bool, error) {
	return c.still.Load(), nil
}

// TestAccessEnds: a link is no good once its person may not manage the project
// any longer, and a download that goes on then breaks off (ADR-0034).
func TestAccessEnds(t *testing.T) {
	defer func(d time.Duration) { watchEvery = d }(watchEvery)
	watchEvery = 20 * time.Millisecond
	access, project := &changing{}, uuid.New()
	tun := &tunnel{closed: make(chan struct{})}
	tun.next = func() *agentv1.TunnelRequest {
		select {
		case <-tun.closed:
			return nil
		case <-time.After(time.Millisecond):
			return &agentv1.TunnelRequest{Data: []byte("x")}
		}
	}
	opened := 0
	l := New("/x/", time.Now, access, auth.PermBackupsTake, func(int) uuid.UUID { return project }, func(context.Context, int) (Content, error) {
		opened++
		return Content{Name: "a", Tunnel: tun}, nil
	})
	me := &auth.Principal{UserID: uuid.New(), SessionID: uuid.New()}
	mux := http.NewServeMux()
	mux.HandleFunc(l.Pattern(), func(w http.ResponseWriter, r *http.Request) {
		l.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), me)))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	get := func() *http.Response {
		url, _, err := l.Add(me, 1)
		if err != nil {
			t.Fatal(err)
		}
		res, err := http.Get(srv.URL + url) //nolint:noctx // a test's server
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	res := get()
	_ = res.Body.Close()
	if res.StatusCode != http.StatusNotFound || opened != 0 || access.asked.Load() != project.String()+" "+auth.PermBackupsTake {
		t.Errorf("without access: %d, opened %d times, asked for %v", res.StatusCode, opened, access.asked.Load())
	}
	access.may.Store(true)
	access.still.Store(true)
	res = get()
	defer func() { _ = res.Body.Close() }()
	if _, err := io.ReadFull(res.Body, make([]byte, 100)); err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("with access: %d, %v", res.StatusCode, err)
	}
	access.still.Store(false)
	if _, err := io.Copy(io.Discard, res.Body); err == nil {
		t.Error("the download ended as if it were whole")
	}
}
