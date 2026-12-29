// SPDX-License-Identifier: AGPL-3.0-only

// Package edge is innkeeper-edge (ADR-0006): Caddy, as a library, with
// Innkeeper's modules.
//
//   - the "innkeeper" app: the routing table (host → backend), saved to a
//     file and reloaded at start, and a control API on a Unix socket that
//     replaces the table and holds or releases a site;
//   - http.handlers.innkeeper_route: finds the request's site, waits while
//     the site is held, and picks its backend, by its path where the site
//     has path routes. It compresses text (compressor), and keeps the pages
//     of sites that want it (package pagecache);
//   - http.reverse_proxy.upstreams.innkeeper: hands that backend to Caddy's
//     reverse proxy;
//   - http.reverse_proxy.transport.innkeeper: Caddy's HTTP transport, which
//     uses a new connection to a backend only if the backend's owner
//     accepted it;
//   - tls.permission.innkeeper: allows an on-demand certificate only for a
//     host in the routing table.
//
// The routing table lives outside Caddy's configuration, so changing it
// never reloads Caddy and never touches a connection. The edge spike
// (spikes/edge) measured this design; this package is its product form.
package edge

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"path"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/edge/pagecache"
)

// Route says what the edge does with a host's requests (edgeapi.Route).
type Route = edgeapi.Route

// PathRoute sends a path prefix to a backend (edgeapi.PathRoute).
type PathRoute = edgeapi.PathRoute

// site is one host's entry. Entries are never changed once published: a
// change makes a new entry and publishes a new table.
type site struct {
	backend    string
	owner      *uint32
	home, root string
	redirect   string
	// paths are the path routes, longest prefix first.
	paths []PathRoute
	// lock is the SHA-256 of the key that opens a closed site; nil when the
	// site is open.
	lock []byte
	// suspended says that its project is, and the site not available.
	suspended bool
	// panel is where one can report something then; empty for the edge's own.
	panel string
	// unlisted has search engines told not to list the host.
	unlisted bool
	// freeSignIns leaves out the limit on failed sign-ins to WordPress.
	freeSignIns bool
	// webmail says that people sign in to their mail there.
	webmail bool
	// cache keeps the site's pages; nil if it does not.
	cache *edgeapi.Cache
	// places are the project's places with the backend; nil for no limit.
	places *edgeapi.Places
	// mail are settings that the edge itself answers with; nil for a site.
	mail *edgeapi.Mail
	// rules are the site's own; nil for none.
	rules *rules
	// via are the addresses of an old server that leads visitors on to the host.
	via []netip.Addr
	// hold is closed when the hold ends; nil when the site is not held.
	hold chan struct{}
}

// maxPrefix is the longest path prefix.
const maxPrefix = 256

// pathRoute returns the path route for a request's path, or nil.
func (s *site) pathRoute(p string) *PathRoute {
	if len(s.paths) == 0 {
		return nil
	}
	p = cleanPath(p)
	for i := range s.paths {
		r := &s.paths[i]
		if p == r.Prefix || strings.HasPrefix(p, r.Prefix+"/") {
			return r
		}
	}
	return nil
}

// cleanPath is a request's path with its dot segments and repeated slashes
// resolved, as the backends behind would read it, so that a path such as
// /static/../api cannot pass a prefix by.
func cleanPath(p string) string {
	return path.Clean("/" + p)
}

// checkPrefix says why a path prefix is not valid: it starts with a slash,
// is not the root, is clean, and has printable ASCII only, without ?, #, %
// or a backslash.
func checkPrefix(p string) error {
	if !strings.HasPrefix(p, "/") || p == "/" || len(p) > maxPrefix || path.Clean(p) != p {
		return fmt.Errorf("path prefix %q is not a clean path such as /api", p)
	}
	for _, c := range []byte(p) {
		if c <= ' ' || c >= 0x7f || strings.IndexByte("?#%\\", c) >= 0 {
			return fmt.Errorf("path prefix %q has a character a prefix may not", p)
		}
	}
	return nil
}

// Table is the routing table. Readers never lock; writers copy the map and
// publish it with one atomic store.
type Table struct {
	mu       sync.Mutex // serialises writers
	sites    atomic.Pointer[map[string]*site]
	inflight sync.Map // host → *atomic.Int64, requests being proxied
	traffic  traffic
	signIns  *signIns
	// pages are the kept pages; nil in tests that need none.
	pages     *pagecache.Cache
	places    *places
	passwords *passwords
}

// NewTable returns an empty table.
func NewTable() *Table {
	t := &Table{traffic: traffic{started: time.Now()}, signIns: newSignIns(), places: newPlaces(), passwords: newPasswords()}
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

// CheckRoutes refuses a table with an empty or repeated host, or a route
// that is not exactly one of a backend (host:port), a document root (an
// absolute, clean home and a relative root that stays in it) or a redirect
// (a host name), or that has a lock which no key could open.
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
		kinds := 0
		if r.Backend != "" {
			kinds++
			if _, _, err := net.SplitHostPort(r.Backend); err != nil {
				return fmt.Errorf("edge: backend %q of %s is not host:port", r.Backend, h)
			}
		}
		if r.Home != "" || r.Root != "" {
			kinds++
			if !path.IsAbs(r.Home) || path.Clean(r.Home) != r.Home || r.Home == "/" {
				return fmt.Errorf("edge: home %q of %s is not an absolute, clean path", r.Home, h)
			}
			if r.Root == "" || path.IsAbs(r.Root) || path.Clean(r.Root) != r.Root || r.Root == ".." || strings.HasPrefix(r.Root, "../") {
				return fmt.Errorf("edge: root %q of %s is not a relative path inside the home", r.Root, h)
			}
		}
		if r.Redirect != "" {
			kinds++
			if n := normalise(r.Redirect); n == "" || n != r.Redirect || strings.ContainsAny(n, "/ \t:") {
				return fmt.Errorf("edge: redirect %q of %s is not a host name", r.Redirect, h)
			}
		}
		if r.Mail != nil {
			kinds++
			if normalise(r.Mail.Domain) != r.Mail.Domain || normalise(r.Mail.Server) != r.Mail.Server || r.Mail.Domain == "" || r.Mail.Server == "" {
				return fmt.Errorf("edge: the settings for mail at %s need a domain and a server", h)
			}
			if r.Lock != "" || len(r.Paths) > 0 {
				return fmt.Errorf("edge: %s has settings for mail, and is no site", h)
			}
		}
		if kinds != 1 {
			return fmt.Errorf("edge: %s needs exactly one of a backend, a document root, a redirect or settings for mail", h)
		}
		if r.Owner != nil && r.Backend == "" {
			return fmt.Errorf("edge: %s has an owner but no backend", h)
		}
		if r.Places != nil && (r.Backend == "" || r.Places.Project == "" || r.Places.Most < 1) {
			return fmt.Errorf("edge: the places of %s need a backend, a project and a number", h)
		}
		if len(r.Paths) > 0 && r.Redirect != "" {
			return fmt.Errorf("edge: %s redirects, so it has no path routes", h)
		}
		if _, err := parseLock(r.Lock); err != nil {
			return fmt.Errorf("edge: %s: %w", h, err)
		}
		if c := r.Cache; c != nil {
			switch {
			case r.Backend == "":
				return fmt.Errorf("edge: %s has no backend whose pages could be kept", h)
			case c.Seconds < 1 || c.Seconds > edgeapi.MaxCacheSeconds:
				return fmt.Errorf("edge: %s keeps pages for %d seconds, not for 1 to %d", h, c.Seconds, edgeapi.MaxCacheSeconds)
			case c.Site == "" || c.Account == 0:
				return fmt.Errorf("edge: %s keeps pages of nobody's", h)
			}
		}
		if r.Lock != "" && r.Redirect != "" {
			return fmt.Errorf("edge: %s redirects, so it has no lock", h)
		}
		if r.Suspended && r.Lock == "" {
			return fmt.Errorf("edge: %s is suspended, and not closed", h)
		}
		if p := r.Panel; p != "" && (!r.Suspended || !strings.Contains(p, ".") || strings.ContainsAny(p, "*/ \t:?#@") || strings.ToLower(p) != p) {
			return fmt.Errorf("edge: %s leads to %q for reports", h, p)
		}
		if r.Rules != nil {
			if r.Redirect != "" || r.Mail != nil {
				return fmt.Errorf("edge: %s is no site, and has rules", h)
			}
			own := r.Rules.Rules
			if err := own.Clean(); err != nil {
				return fmt.Errorf("edge: the rules of %s: %w", h, err)
			}
		}
		if len(r.Via) > edgeapi.MaxVia {
			return fmt.Errorf("edge: %d addresses that lead to %s are more than %d", len(r.Via), h, edgeapi.MaxVia)
		}
		for _, a := range r.Via {
			if !edgeapi.Leads(a) {
				return fmt.Errorf("edge: %s cannot lead visitors to %s", a, h)
			}
		}
		prefixes := map[string]bool{}
		for _, p := range r.Paths {
			if err := checkPrefix(p.Prefix); err != nil {
				return fmt.Errorf("edge: %s: %w", h, err)
			}
			if prefixes[p.Prefix] {
				return fmt.Errorf("edge: %s has the path prefix %s twice", h, p.Prefix)
			}
			prefixes[p.Prefix] = true
			if _, _, err := net.SplitHostPort(p.Backend); err != nil {
				return fmt.Errorf("edge: backend %q of %s%s is not host:port", p.Backend, h, p.Prefix)
			}
		}
		seen[h] = true
	}
	return nil
}

// lookup finds the entry for a host, and the name that it is under: the host's
// own, or that for all names of its domain, such as *.example.com for
// shop.example.com. A certificate for such a name covers no more than one level.
func (t *Table) lookup(host string) (string, *site) {
	sites, h := *t.sites.Load(), normalise(host)
	if s := sites[h]; s != nil {
		return h, s
	}
	if _, domain, ok := strings.Cut(h, "."); ok {
		if s := sites["*."+domain]; s != nil {
			return "*." + domain, s
		}
	}
	return h, nil
}

// Has reports whether host itself is in the table. A name that is only below one
// for all names has that one's certificate, and gets none of its own: visitors
// could ask for as many as they can think of.
func (t *Table) Has(host string) bool {
	h, s := t.lookup(host)
	return s != nil && !strings.HasPrefix(h, "*.")
}

// Len is the number of hosts.
func (t *Table) Len() int { return len(*t.sites.Load()) }

// Routes returns the table as routes, sorted by host.
func (t *Table) Routes() []Route {
	m := *t.sites.Load()
	out := make([]Route, 0, len(m))
	for h, s := range m {
		out = append(out, s.route(h))
	}
	slices.SortFunc(out, func(a, b Route) int { return strings.Compare(a.Host, b.Host) })
	return out
}

func (s *site) route(host string) Route {
	var own *edgeapi.Rules
	if s.rules != nil {
		own = s.rules.Rules
	}
	return Route{
		Host: host, Backend: s.backend, Owner: s.owner, Home: s.home, Root: s.root, Redirect: s.redirect, Paths: s.paths,
		Lock: hex.EncodeToString(s.lock), Suspended: s.suspended, Panel: s.panel, Unlisted: s.unlisted, FreeSignIns: s.freeSignIns, Webmail: s.webmail, Cache: s.cache, Places: s.places, Mail: s.mail, Rules: own, Via: s.via,
	}
}

// Replace installs routes as the whole table. A held host stays held, and the
// kept pages of one whose route is another now are forgotten.
func (t *Table) Replace(routes []Route) {
	t.mu.Lock()
	defer t.mu.Unlock()
	old := *t.sites.Load()
	m, projects := make(map[string]*site, len(routes)), map[string]bool{}
	for _, r := range routes {
		h := normalise(r.Host)
		s := &site{backend: r.Backend, owner: r.Owner, home: r.Home, root: r.Root, redirect: r.Redirect, suspended: r.Suspended, panel: r.Panel, unlisted: r.Unlisted, freeSignIns: r.FreeSignIns, webmail: r.Webmail, cache: r.Cache, places: r.Places, mail: r.Mail, rules: newRules(r.Rules), via: r.Via}
		if r.Places != nil {
			projects[r.Places.Project] = true
		}
		// CheckRoutes read it already. One that cannot be read must not leave
		// the site open: no key has an empty hash.
		if r.Lock != "" {
			if s.lock, _ = parseLock(r.Lock); s.lock == nil {
				s.lock = []byte{}
			}
		}
		if len(r.Paths) > 0 {
			s.paths = slices.Clone(r.Paths)
			slices.SortStableFunc(s.paths, func(a, b PathRoute) int { return len(b.Prefix) - len(a.Prefix) })
		}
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
	t.traffic.keep(m)
	t.places.keep(projects)
	for h, o := range old {
		if s := m[h]; o.cache != nil && (s == nil || !s.route(h).Equal(o.route(h))) {
			t.pages.Empty(h)
		}
	}
}

// EmptyCache forgets the pages of the hosts whose cache is meant: of the whole
// site, or with paths only those at and below them.
func (t *Table) EmptyCache(meant func(*edgeapi.Cache) bool, paths ...string) {
	for h, s := range *t.sites.Load() {
		if s.cache != nil && meant(s.cache) {
			t.pages.Empty(h, paths...)
		}
	}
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
	if backend != "" {
		t.pages.Empty(normalise(host))
	}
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
