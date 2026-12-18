// SPDX-License-Identifier: AGPL-3.0-only

// Package edge is innkeeper-edge (ADR-0006): Caddy, as a library, with
// Innkeeper's modules.
//
//   - the "innkeeper" app: the routing table (host → backend), saved to a
//     file and reloaded at start, and a control API on a Unix socket that
//     replaces the table and holds or releases a site;
//   - http.handlers.innkeeper_route: finds the request's site, waits while
//     the site is held, and picks its backend;
//   - http.reverse_proxy.upstreams.innkeeper: hands that backend to Caddy's
//     reverse proxy;
//   - tls.permission.innkeeper: allows an on-demand certificate only for a
//     host in the routing table.
//
// The routing table lives outside Caddy's configuration, so changing it
// never reloads Caddy and never touches a connection. The edge spike
// (spikes/edge) measured this design; this package is its product form.
package edge

import (
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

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

// normalise gives a host's key: lower case, without a port or a final dot.
func normalise(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.TrimSuffix(strings.ToLower(host), ".")
}

// CheckRoutes refuses a table with an empty or repeated host, or a backend
// that is not host:port.
func CheckRoutes(routes []Route) error {
	seen := make(map[string]bool, len(routes))
	for _, r := range routes {
		h := normalise(r.Host)
		switch {
		case h == "" || strings.ContainsAny(h, "/ \t"):
			return fmt.Errorf("edge: bad host %q", r.Host)
		case seen[h]:
			return fmt.Errorf("edge: host %q appears twice", h)
		}
		if _, _, err := net.SplitHostPort(r.Backend); err != nil {
			return fmt.Errorf("edge: backend %q of %s is not host:port", r.Backend, h)
		}
		seen[h] = true
	}
	return nil
}

func (t *Table) lookup(host string) *site {
	return (*t.sites.Load())[normalise(host)]
}

// Has reports whether host is in the table.
func (t *Table) Has(host string) bool { return t.lookup(host) != nil }

// Len is the number of hosts.
func (t *Table) Len() int { return len(*t.sites.Load()) }

// Routes returns the table as routes, sorted by host.
func (t *Table) Routes() []Route {
	m := *t.sites.Load()
	out := make([]Route, 0, len(m))
	for h, s := range m {
		out = append(out, Route{Host: h, Backend: s.backend})
	}
	slices.SortFunc(out, func(a, b Route) int { return strings.Compare(a.Host, b.Host) })
	return out
}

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
	return c.(*atomic.Int64) //nolint:forcetypeassert // only *atomic.Int64 is stored
}

// Inflight is how many requests for host are being proxied.
func (t *Table) Inflight(host string) int64 { return t.counter(host).Load() }
