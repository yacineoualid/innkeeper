// SPDX-License-Identifier: AGPL-3.0-only

// Package edge holds the Caddy modules of the edge spike (ADR-0006):
//
//   - the "innkeeper" app: the routing table (host → backend) and a control
//     API that replaces the table and holds or releases a site;
//   - http.handlers.innkeeper_route: finds the request's site, waits while
//     the site is held, and picks its backend;
//   - http.reverse_proxy.upstreams.innkeeper: hands that backend to Caddy's
//     reverse proxy;
//   - tls.permission.innkeeper: allows an on-demand certificate only for a
//     host in the routing table.
//
// The routing table lives outside Caddy's configuration, so changing it
// never reloads Caddy and never touches a connection.
package edge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp/reverseproxy"
	"github.com/caddyserver/caddy/v2/modules/caddytls"
)

func init() {
	caddy.RegisterModule(new(App))
	caddy.RegisterModule(Handler{})
	caddy.RegisterModule(Upstreams{})
	caddy.RegisterModule(Permission{})
}

// Route sends a host to a backend address (host:port).
type Route struct {
	Host    string `json:"host"`
	Backend string `json:"backend"`
}

// site is one host's entry. Entries are never changed once published: a
// change makes a new entry and publishes a new table.
type site struct {
	backend string
	// hold is closed when the hold ends; nil when the site is not held.
	hold chan struct{}
}

// Table is the routing table. Readers never lock; writers copy the map and
// publish it with one atomic store.
type Table struct {
	mu       sync.Mutex // serialises writers
	sites    atomic.Pointer[map[string]*site]
	inflight sync.Map // host → *atomic.Int64, requests being proxied
}

// NewTable returns an empty table.
func NewTable() *Table {
	t := &Table{}
	m := map[string]*site{}
	t.sites.Store(&m)
	return t
}

func normalise(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.TrimSuffix(strings.ToLower(host), ".")
}

func (t *Table) lookup(host string) *site {
	return (*t.sites.Load())[normalise(host)]
}

// Has reports whether host is in the table.
func (t *Table) Has(host string) bool { return t.lookup(host) != nil }

// Len is the number of hosts.
func (t *Table) Len() int { return len(*t.sites.Load()) }

// Replace installs routes as the whole table. A held host stays held.
func (t *Table) Replace(routes []Route) {
	t.mu.Lock()
	defer t.mu.Unlock()
	old := *t.sites.Load()
	m := make(map[string]*site, len(routes))
	for _, r := range routes {
		h := normalise(r.Host)
		s := &site{backend: r.Backend}
		if o := old[h]; o != nil {
			s.hold = o.hold
		}
		m[h] = s
	}
	// Holds of hosts that are gone end now, so their requests fail fast.
	for h, o := range old {
		if _, ok := m[h]; !ok && o.hold != nil {
			close(o.hold)
		}
	}
	t.sites.Store(&m)
}

// Hold makes new requests for host wait until Release.
func (t *Table) Hold(host string) error {
	return t.update(host, func(s *site) error {
		if s.hold != nil {
			return errors.New("already held")
		}
		s.hold = make(chan struct{})
		return nil
	})
}

// Release ends a hold. A non-empty backend replaces the host's backend in
// the same step, so released requests go to the new backend.
func (t *Table) Release(host, backend string) error {
	var done chan struct{}
	err := t.update(host, func(s *site) error {
		if backend != "" {
			s.backend = backend
		}
		done, s.hold = s.hold, nil
		return nil
	})
	if done != nil {
		close(done)
	}
	return err
}

func (t *Table) update(host string, change func(*site) error) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	h := normalise(host)
	old := *t.sites.Load()
	o, ok := old[h]
	if !ok {
		return fmt.Errorf("unknown host %q", h)
	}
	n := *o
	if err := change(&n); err != nil {
		return err
	}
	m := make(map[string]*site, len(old))
	for k, v := range old {
		m[k] = v
	}
	m[h] = &n
	t.sites.Store(&m)
	return nil
}

func (t *Table) counter(host string) *atomic.Int64 {
	c, _ := t.inflight.LoadOrStore(normalise(host), new(atomic.Int64))
	return c.(*atomic.Int64)
}

// Inflight is how many requests for host are being proxied.
func (t *Table) Inflight(host string) int64 { return t.counter(host).Load() }

// --- The app ----------------------------------------------------------------

// App owns the routing table and serves the control API.
type App struct {
	// Control is the control API's listen address, such as 127.0.0.1:2020.
	Control string `json:"control,omitempty"`
	// Routes is the initial table.
	Routes []Route `json:"routes,omitempty"`

	table   *Table
	srv     *http.Server
	allowed atomic.Int64
	denied  atomic.Int64
	held    atomic.Int64
	expired atomic.Int64
}

// CaddyModule returns the Caddy module information.
func (*App) CaddyModule() caddy.ModuleInfo {
	return caddy.ModuleInfo{ID: "innkeeper", New: func() caddy.Module { return new(App) }}
}

// Provision builds the table.
func (a *App) Provision(caddy.Context) error {
	a.table = NewTable()
	a.table.Replace(a.Routes)
	return nil
}

// Start serves the control API.
func (a *App) Start() error {
	if a.Control == "" {
		return nil
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", a.Control)
	if err != nil {
		return fmt.Errorf("control API: %w", err)
	}
	a.srv = &http.Server{Handler: a.controlAPI(), ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = a.srv.Serve(ln) }()
	return nil
}

// Stop closes the control API.
func (a *App) Stop() error {
	if a.srv != nil {
		return a.srv.Close()
	}
	return nil
}

func app(ctx caddy.Context) (*App, error) {
	v, err := ctx.App("innkeeper")
	if err != nil {
		return nil, err
	}
	return v.(*App), nil
}

// controlAPI:
//
//	PUT  /routes                  body: [{"host":…,"backend":…}]
//	POST /hold?host=H
//	POST /release?host=H[&backend=B]
//	GET  /inflight?host=H
//	GET  /stats
func (a *App) controlAPI() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /routes", func(w http.ResponseWriter, r *http.Request) {
		var routes []Route
		if err := json.NewDecoder(r.Body).Decode(&routes); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		start := time.Now()
		a.table.Replace(routes)
		w.Header().Set("X-Took", time.Since(start).String())
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /hold", func(w http.ResponseWriter, r *http.Request) {
		if err := a.table.Hold(r.URL.Query().Get("host")); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /release", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if err := a.table.Release(q.Get("host"), q.Get("backend")); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /inflight", func(w http.ResponseWriter, r *http.Request) {
		n := a.table.Inflight(r.URL.Query().Get("host"))
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write(strconv.AppendInt(nil, n, 10)) //nolint:gosec // a number, as plain text
	})
	mux.HandleFunc("GET /stats", func(w http.ResponseWriter, r *http.Request) {
		var ms runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&ms)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"hosts":            a.table.Len(),
			"certs_allowed":    a.allowed.Load(),
			"certs_denied":     a.denied.Load(),
			"requests_held":    a.held.Load(),
			"holds_expired":    a.expired.Load(),
			"heap_alloc_bytes": ms.HeapAlloc,
			"sys_bytes":        ms.Sys,
			"goroutines":       runtime.NumGoroutine(),
			"rss_bytes":        rss(),
		})
	})
	return mux
}

// rss reads the process's resident set size from /proc.
func rss() int64 {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return -1
	}
	for _, line := range strings.Split(string(b), "\n") {
		if rest, ok := strings.CutPrefix(line, "VmRSS:"); ok {
			kib, _ := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(rest), " kB"), 10, 64)
			return kib * 1024
		}
	}
	return -1
}

// --- The route handler --------------------------------------------------------

// VarBackend is the request variable that carries the chosen backend.
const VarBackend = "innkeeper.backend"

// Handler finds the request's site, waits while it is held, and records its
// backend for the reverse proxy.
type Handler struct {
	// MaxHold is how long a request may wait for a held site (default 5s).
	MaxHold caddy.Duration `json:"max_hold,omitempty"`

	app *App
}

// CaddyModule returns the Caddy module information.
func (Handler) CaddyModule() caddy.ModuleInfo {
	return caddy.ModuleInfo{ID: "http.handlers.innkeeper_route", New: func() caddy.Module { return new(Handler) }}
}

// Provision finds the app.
func (h *Handler) Provision(ctx caddy.Context) error {
	if h.MaxHold == 0 {
		h.MaxHold = caddy.Duration(5 * time.Second)
	}
	var err error
	h.app, err = app(ctx)
	return err
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request, next caddyhttp.Handler) error {
	t := h.app.table
	var timer *time.Timer
	for {
		s := t.lookup(r.Host)
		if s == nil {
			return caddyhttp.Error(http.StatusMisdirectedRequest, fmt.Errorf("unknown site %q", r.Host))
		}
		if s.hold == nil {
			c := t.counter(r.Host)
			c.Add(1)
			defer c.Add(-1)
			caddyhttp.SetVar(r.Context(), VarBackend, s.backend)
			return next.ServeHTTP(w, r)
		}
		if timer == nil {
			h.app.held.Add(1)
			timer = time.NewTimer(time.Duration(h.MaxHold))
			defer timer.Stop()
		}
		select {
		case <-s.hold:
			// Look again: the site may have a new backend, or be held again.
		case <-timer.C:
			h.app.expired.Add(1)
			w.Header().Set("Retry-After", "1")
			return caddyhttp.Error(http.StatusServiceUnavailable, errors.New("site held too long"))
		case <-r.Context().Done():
			return r.Context().Err()
		}
	}
}

// --- Upstreams and permission -----------------------------------------------

// Upstreams gives the reverse proxy the backend that Handler chose.
type Upstreams struct{}

// CaddyModule returns the Caddy module information.
func (Upstreams) CaddyModule() caddy.ModuleInfo {
	return caddy.ModuleInfo{ID: "http.reverse_proxy.upstreams.innkeeper", New: func() caddy.Module { return new(Upstreams) }}
}

// GetUpstreams returns the chosen backend.
func (Upstreams) GetUpstreams(r *http.Request) ([]*reverseproxy.Upstream, error) {
	b, _ := caddyhttp.GetVar(r.Context(), VarBackend).(string)
	if b == "" {
		return nil, errors.New("no backend chosen: innkeeper_route must run first")
	}
	return []*reverseproxy.Upstream{{Dial: b}}, nil
}

// Permission allows an on-demand certificate only for a host in the table.
type Permission struct {
	app *App
}

// CaddyModule returns the Caddy module information.
func (Permission) CaddyModule() caddy.ModuleInfo {
	return caddy.ModuleInfo{ID: "tls.permission.innkeeper", New: func() caddy.Module { return new(Permission) }}
}

// Provision finds the app.
func (p *Permission) Provision(ctx caddy.Context) error {
	var err error
	p.app, err = app(ctx)
	return err
}

// CertificateAllowed implements caddytls.OnDemandPermission.
func (p *Permission) CertificateAllowed(_ context.Context, name string) error {
	if p.app.table.Has(name) {
		p.app.allowed.Add(1)
		return nil
	}
	p.app.denied.Add(1)
	return fmt.Errorf("%w: %q is not a site", caddytls.ErrPermissionDenied, name)
}

// Interface guards.
var (
	_ caddy.App                   = (*App)(nil)
	_ caddy.Provisioner           = (*App)(nil)
	_ caddyhttp.MiddlewareHandler = (*Handler)(nil)
	_ caddy.Provisioner           = (*Handler)(nil)
	_ reverseproxy.UpstreamSource = (*Upstreams)(nil)
	_ caddytls.OnDemandPermission = (*Permission)(nil)
	_ caddy.Provisioner           = (*Permission)(nil)
)
