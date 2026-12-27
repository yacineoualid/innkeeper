// SPDX-License-Identifier: AGPL-3.0-only

package core

import (
	"context"
	"errors"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1/shopv1connect"
	systemv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/system/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/system/v1/systemv1connect"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/version"
)

func discardLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }

func newTestServer(t *testing.T, assets fstest.MapFS) *httptest.Server {
	t.Helper()
	cfg := Config{}
	if assets != nil {
		cfg.WebAssets = assets
	}
	s, err := New(cfg, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts
}

// response is a fully read HTTP response.
type response struct {
	StatusCode int
	Header     http.Header
}

// do sends req and returns the response with its body read and closed.
func do(t *testing.T, req *http.Request) (response, string) {
	t.Helper()
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	return response{res.StatusCode, res.Header}, string(body)
}

func get(t *testing.T, url string) (response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	return do(t, req)
}

func post(t *testing.T, url, contentType, body string) (response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	return do(t, req)
}

func TestHealthz(t *testing.T) {
	ts := newTestServer(t, nil)
	res, body := get(t, ts.URL+"/healthz")
	if res.StatusCode != http.StatusOK || body != "ok\n" {
		t.Fatalf("GET /healthz = %d %q", res.StatusCode, body)
	}
	for _, h := range []string{"Content-Security-Policy", "X-Content-Type-Options", "X-Frame-Options", "Referrer-Policy"} {
		if res.Header.Get(h) == "" {
			t.Errorf("missing %s header", h)
		}
	}
}

func TestGetVersion(t *testing.T) {
	ts := newTestServer(t, nil)
	client := systemv1connect.NewSystemServiceClient(
		connect.NewClient(connecthttp.NewTransport(ts.Client(), ts.URL+RPCPrefix)))

	res, err := client.GetVersion(context.Background(), &systemv1.GetVersionRequest{})
	if err != nil {
		t.Fatal(err)
	}
	want := version.Get()
	if res.GetVersion() != want.Version || res.GetGoVersion() != want.GoVersion || res.GetPlatform() != want.Platform {
		t.Errorf("GetVersion() = %v, want %+v", res, want)
	}
}

func TestGetVersionJSON(t *testing.T) {
	ts := newTestServer(t, nil)
	res, body := post(t, ts.URL+"/rpc/innkeeper.system.v1.SystemService/GetVersion", "application/json", "{}")
	if res.StatusCode != http.StatusOK || !strings.Contains(body, `"goVersion"`) {
		t.Fatalf("POST GetVersion = %d %s", res.StatusCode, body)
	}
}

func TestCrossSiteRPCRejected(t *testing.T) {
	ts := newTestServer(t, nil)
	// A page with the same ending is another site too, such as the previews
	// under a name of the free service that the panel has.
	for from, want := range map[string]int{"cross-site": http.StatusForbidden, "same-site": http.StatusForbidden, "same-origin": http.StatusOK} {
		req, err := http.NewRequest(http.MethodPost, ts.URL+"/rpc/innkeeper.system.v1.SystemService/GetVersion", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Sec-Fetch-Site", from)
		if res, _ := do(t, req); res.StatusCode != want {
			t.Errorf("%s POST = %d, want %d", from, res.StatusCode, want)
		}
	}
}

// TestStrangersSendLittle: only somebody who is signed in may send a large
// request, whether it says how large it is or not. A made-up session does not help.
func TestStrangersSendLittle(t *testing.T) {
	s, err := New(Config{Authenticator: cookieAuth{}}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	// An unknown field of 100 KB, which the API leaves out.
	large := `{"padding": "` + strings.Repeat("x", 100_000) + `"}`
	for _, tt := range []struct {
		name, body, cookie string
		chunked            bool
		want               int
	}{
		{"a stranger's small one", "{}", "", false, http.StatusOK},
		{"a stranger's small one of unknown length", "{}", "", true, http.StatusOK},
		{"a stranger's large one", large, "", false, http.StatusTooManyRequests},
		{"a stranger's large one of unknown length", large, "", true, http.StatusTooManyRequests},
		{"a large one with a made-up session", large, "made-up", false, http.StatusTooManyRequests},
		{"a large one from somebody", large, "ok", false, http.StatusOK},
		{"a large one of unknown length from somebody", large, "ok", true, http.StatusOK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var body io.Reader = strings.NewReader(tt.body)
			if tt.chunked {
				body = struct{ io.Reader }{body}
			}
			req, err := http.NewRequest(http.MethodPost, ts.URL+"/rpc/innkeeper.system.v1.SystemService/GetVersion", body)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/json")
			if tt.cookie != "" {
				req.AddCookie(&http.Cookie{Name: "session", Value: tt.cookie})
			}
			if res, got := do(t, req); res.StatusCode != tt.want {
				t.Errorf("answer = %d %.200s, want %d", res.StatusCode, got, tt.want)
			}
		})
	}
}

func TestUnknownRPCIsNotFound(t *testing.T) {
	ts := newTestServer(t, nil)
	res, _ := get(t, ts.URL+"/rpc/innkeeper.nothing.v1.NoService/Nothing")
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", res.StatusCode)
	}
}

func TestNoWebApp(t *testing.T) {
	ts := newTestServer(t, nil)
	res, body := get(t, ts.URL+"/")
	if res.StatusCode != http.StatusOK || !strings.Contains(body, "built without the web app") {
		t.Fatalf("GET / = %d %q", res.StatusCode, body)
	}
	if res, _ := get(t, ts.URL+"/console"); res.StatusCode != http.StatusNotFound {
		t.Fatalf("GET /console = %d, want 404", res.StatusCode)
	}
}

func TestWebApp(t *testing.T) {
	ts := newTestServer(t, fstest.MapFS{
		"index.html":         {Data: []byte("<!doctype html><title>app</title>")},
		"favicon.svg":        {Data: []byte("<svg/>")},
		"assets/app-1a2b.js": {Data: []byte("console.log(1)")},
	})

	tests := []struct {
		path, wantBody, wantCache string
		wantStatus                int
	}{
		{"/", "<title>app</title>", "no-cache", 200},
		{"/console/servers/42", "<title>app</title>", "no-cache", 200},
		{"/panel", "<title>app</title>", "no-cache", 200},
		{"/assets", "<title>app</title>", "no-cache", 200},
		{"/favicon.svg", "<svg/>", "no-cache", 200},
		{"/assets/app-1a2b.js", "console.log(1)", "public, max-age=31536000, immutable", 200},
		{"/assets/missing.js", "", "", 404},
		{"/../../etc/passwd", "<title>app</title>", "no-cache", 200},
	}
	for _, tt := range tests {
		res, body := get(t, ts.URL+tt.path)
		if res.StatusCode != tt.wantStatus {
			t.Errorf("GET %s: status %d, want %d", tt.path, res.StatusCode, tt.wantStatus)
			continue
		}
		if !strings.Contains(body, tt.wantBody) {
			t.Errorf("GET %s: body %q, want %q", tt.path, body, tt.wantBody)
		}
		if got := res.Header.Get("Cache-Control"); tt.wantCache != "" && got != tt.wantCache {
			t.Errorf("GET %s: Cache-Control %q, want %q", tt.path, got, tt.wantCache)
		}
	}

	if res, _ := post(t, ts.URL+"/console", "text/plain", ""); res.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST /console = %d, want 405", res.StatusCode)
	}
}

func TestNewRequiresTLSOffLoopback(t *testing.T) {
	tests := []struct {
		cfg     Config
		wantErr bool
	}{
		{Config{}, false},
		{Config{Listen: "127.0.0.1:9000"}, false},
		{Config{Listen: "[::1]:9000"}, false},
		{Config{Listen: "localhost:9000"}, false},
		{Config{Listen: ":8443"}, true},
		{Config{Listen: "0.0.0.0:8443"}, true},
		{Config{Listen: "203.0.113.5:8443"}, true},
		{Config{Listen: "0.0.0.0:8443", TLSCertFile: "c.pem", TLSKeyFile: "k.pem"}, false},
		{Config{TLSCertFile: "c.pem"}, true},
	}
	for _, tt := range tests {
		_, err := New(tt.cfg, discardLogger())
		if (err != nil) != tt.wantErr {
			t.Errorf("New(%+v) error = %v, wantErr %v", tt.cfg, err, tt.wantErr)
		}
	}
}

func TestServeShutsDownOnCancel(t *testing.T) {
	s, err := New(Config{}, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, ln) }()

	res, _ := get(t, "http://"+ln.Addr().String()+"/healthz")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET /healthz = %d", res.StatusCode)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve() = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return after cancel")
	}
}

func TestPublicCallsAreRateLimited(t *testing.T) {
	ts := newTestServer(t, nil)
	c := systemv1connect.NewSystemServiceClient(connect.NewClient(connecthttp.NewTransport(ts.Client(), ts.URL+RPCPrefix)))
	for i := range auth.DefaultPublicBurst {
		if _, err := c.GetVersion(context.Background(), &systemv1.GetVersionRequest{}); err != nil {
			t.Fatalf("call %d: %v", i+1, err)
		}
	}
	_, err := c.GetVersion(context.Background(), &systemv1.GetVersionRequest{})
	if code := connect.CodeOf(err); code != connect.CodeResourceExhausted {
		t.Errorf("call over the default limit: %v, want ResourceExhausted", err)
	}
}

// TestShopCountsOnItsOwn: whoever orders calls often, and signs in right after that.
func TestShopCountsOnItsOwn(t *testing.T) {
	s, err := New(Config{Register: func(server *connect.Server) {
		shopv1connect.RegisterShopServiceHandler(server, shopv1connect.UnimplementedShopServiceHandler{})
	}}, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewTLSServer(s.Handler())
	t.Cleanup(ts.Close)
	c := connect.NewClient(connecthttp.NewTransport(ts.Client(), ts.URL+RPCPrefix))
	look := func() connect.Code {
		_, err := shopv1connect.NewShopServiceClient(c).FinishOrder(context.Background(), &shopv1.FinishOrderRequest{})
		return connect.CodeOf(err)
	}
	for i := range auth.DefaultShopBurst {
		if code := look(); code != connect.CodeUnimplemented {
			t.Fatalf("call %d: %v", i+1, code)
		}
	}
	if code := look(); code != connect.CodeResourceExhausted {
		t.Errorf("call over the shop's limit: %v, want ResourceExhausted", code)
	}
	if _, err := systemv1connect.NewSystemServiceClient(c).GetVersion(context.Background(), &systemv1.GetVersionRequest{}); err != nil {
		t.Errorf("another service, after that: %v", err)
	}
}

// cookieAuth signs in requests whose cookie is "session=ok", and fails on
// "session=broken".
type cookieAuth struct{}

func (cookieAuth) Authenticate(_ context.Context, h *connect.Header) (*auth.Principal, error) {
	switch h.Get("Cookie") {
	case "session=ok":
		return &auth.Principal{Email: "ada@example.com"}, nil
	case "session=broken":
		return nil, errors.New("database down")
	}
	return nil, nil
}

func TestRoutesGetThePrincipal(t *testing.T) {
	s, err := New(Config{Authenticator: cookieAuth{}, Routes: map[string]http.Handler{
		"GET /files/download/{ticket}": http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			who := "nobody"
			if p, ok := auth.PrincipalFrom(r.Context()); ok {
				who = p.Email
			}
			_, _ = io.WriteString(w, who+" "+r.PathValue("ticket"))
		}),
	}}, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	for cookie, want := range map[string]string{"": "nobody t1", "session=ok": "ada@example.com t1"} {
		req, _ := http.NewRequest(http.MethodGet, ts.URL+"/files/download/t1", nil)
		if cookie != "" {
			req.Header.Set("Cookie", cookie)
		}
		res, body := do(t, req)
		if res.StatusCode != http.StatusOK || body != want {
			t.Errorf("cookie %q: %d %q", cookie, res.StatusCode, body)
		}
		if res.Header.Get("Cache-Control") != "no-store" || res.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("cookie %q: headers %v", cookie, res.Header)
		}
	}
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/files/download/t1", nil)
	req.Header.Set("Cookie", "session=broken")
	if res, _ := do(t, req); res.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("a failed session check: %d", res.StatusCode)
	}
}

// A route that sends its headers, then breaks, must reach the client as a
// broken response, not be asked again: a download's ticket works once.
func TestRouteFlushesThroughTheMiddleware(t *testing.T) {
	var calls atomic.Int32
	s, err := New(Config{Routes: map[string]http.Handler{
		"GET /files/download/{ticket}": http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			w.Header().Set("Content-Length", "100")
			w.WriteHeader(http.StatusOK)
			if err := http.NewResponseController(w).Flush(); err != nil {
				t.Errorf("flush: %v", err)
			}
			_, _ = io.WriteString(w, "partial")
			panic(http.ErrAbortHandler)
		}),
	}}, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(s.Handler())
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.Start()
	t.Cleanup(srv.Close)
	res, err := http.Get(srv.URL + "/files/download/t1")
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.ReadAll(res.Body)
	_ = res.Body.Close()
	if err == nil {
		t.Error("a broken response read as whole")
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("the route ran %d times", n)
	}
}
