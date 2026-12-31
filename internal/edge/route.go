// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp/reverseproxy"
	"github.com/caddyserver/caddy/v2/modules/caddytls"

	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/sockowner"
)

func init() {
	caddy.RegisterModule(Handler{})
	caddy.RegisterModule(Upstreams{})
	caddy.RegisterModule(Transport{})
	caddy.RegisterModule(Permission{})
}

// The request variables that carry the chosen backend, and the user who
// must own its socket (a uint32), when the route names one.
const (
	VarBackend = "innkeeper.backend"
	VarOwner   = "innkeeper.owner"
)

// Handler finds the request's site, answers for it while it is closed to
// the browser that asks, waits while it is held, and records its backend for
// the reverse proxy.
type Handler struct {
	// MaxHold is how long a request may wait for a held site (default 5s).
	MaxHold caddy.Duration `json:"max_hold,omitempty"`
	// MaxWait is how long a request may wait for a place with Apache
	// (default 10s).
	MaxWait caddy.Duration `json:"max_wait,omitempty"`
	// Plain is for the port without encryption: it sends everybody to HTTPS, but for
	// visitors whom an old server leads here (ADR-0064). Over there, a site may have no
	// certificate, and they would come to a page that warns them.
	Plain bool `json:"plain,omitempty"`

	app      *App
	compress *compressor
	// owner finds the user of a connection's far end; tests replace it.
	owner func(local, remote *net.TCPAddr) (uint32, error)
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
	if h.MaxWait == 0 {
		h.MaxWait = caddy.Duration(10 * time.Second)
	}
	var err error
	if h.compress, err = newCompressor(ctx); err != nil {
		return err
	}
	if h.owner == nil {
		h.owner = sockowner.Of
	}
	h.app, err = app(ctx)
	return err
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request, next caddyhttp.Handler) (err error) {
	if h.Plain && !h.leads(r) {
		w.Header().Set("Connection", "close")
		w.Header().Set("Location", "https://"+withoutPort(r.Host)+r.URL.RequestURI())
		w.WriteHeader(http.StatusPermanentRedirect)
		return nil
	}
	if h.app.isPanel(r.Host) {
		return h.compress.serve(w, r, func(w http.ResponseWriter, r *http.Request) error { return h.app.servePanel(w, r, next) })
	}
	t := h.app.sh.table
	var timer *time.Timer
	// answer is set once the visitor is let in, and under is the name in the
	// table that the host goes by.
	var (
		answer *tally
		under  string
		led    bool
		// asked is the request of somebody who opens a page, as it came.
		asked *http.Request
	)
	defer func() {
		if answer != nil {
			h := t.traffic.of(under)
			status, first, bytes := answer.end(err)
			h.count(status, first, bytes)
			if asked != nil && isPage(asked, status, answer.kind) {
				h.views.Add(1)
			}
			if answer.kept() {
				h.kept.Add(1)
			}
			if led {
				h.led.Add(1)
			}
		}
	}()
	for {
		name, s := t.lookup(r.Host)
		if under = name; s == nil {
			return caddyhttp.Error(http.StatusMisdirectedRequest, fmt.Errorf("unknown site %q", r.Host))
		}
		if r.URL.Path == edgeapi.HerePath {
			serveHere(w, r)
			return nil
		}
		if !led {
			r, led = ledBy(r, s.via)
		}
		if s.mail != nil {
			return serveMail(w, r, s.mail)
		}
		if s.suspended {
			serveSuspended(w, r, cmp.Or(s.panel, h.app.Panel))
			return nil
		}
		if s.redirect == "" {
			if r.URL.Path == edgeapi.OpenPath {
				return serveOpen(w, r, s.lock)
			}
			if !s.admits(r) && !h.compares(r) {
				serveClosed(w, r)
				return nil
			}
		}
		if s.unlisted {
			// What the site says itself about search engines stays beside it.
			w.Header().Set("X-Robots-Tag", "noindex")
		}
		if answer == nil && visitor(r) {
			answer = newTally(w)
			w = answer
			if s.lock == nil && opensPage(r) {
				asked = r
			}
		}
		if s.hold == nil {
			c := t.counter(under)
			c.Add(1)
			defer c.Add(-1)
			if s.redirect == "" {
				out := newShaped(w, s.rules)
				w = out
				defer func() { err = h.app.sh.failed(out, r, s.rules, err) }()
				if s.rules != nil {
					if done, err := h.follow(w, r, t, s.rules); done || err != nil {
						return err
					}
				}
			}
			if s.redirect == "" && !s.freeSignIns {
				done, wait := t.signIns.begin(r, s.webmail)
				if wait > 0 {
					serveLimited(w, r, wait)
					return nil
				}
				if done != nil {
					note := newTally(w)
					w = note
					defer func() {
						status, _, _ := note.end(err)
						done(status)
					}()
				}
			}
			backend, owner, limit := s.backend, s.owner, s.places
			switch p := s.pathRoute(r.URL.Path); {
			case p != nil:
				backend, owner, limit = p.Backend, p.Owner, nil
			case s.redirect != "":
				w.Header().Set("Location", "https://"+s.redirect+r.URL.RequestURI())
				w.WriteHeader(http.StatusPermanentRedirect)
				return nil
			case s.root != "":
				return h.compress.serve(w, r, func(w http.ResponseWriter, r *http.Request) error { return serveStatic(w, r, s.home, s.root) })
			}
			dropKey(r.Header)
			if r.URL.Path == edgeapi.CachePath {
				return h.emptyCache(w, r, s.cache)
			}
			// What reaches Apache takes a place, and a page that is kept does not.
			placed := caddyhttp.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
				return h.inPlace(t, limit, w, r, next.ServeHTTP)
			})
			send := func(w http.ResponseWriter, r *http.Request) error {
				// One that looks like an attack takes no place, and a page that is kept is
				// not looked at.
				if s.rules != nil && s.rules.Filter.Mode != "" {
					if err := h.filter(r, s.rules); errors.Is(err, errFilterBusy) {
						serveBusy(w, r)
						return nil
					} else if err != nil {
						return err
					}
				}
				caddyhttp.SetVar(r.Context(), VarBackend, backend)
				if owner != nil {
					caddyhttp.SetVar(r.Context(), VarOwner, *owner)
				}
				return h.compress.serve(w, r, func(w http.ResponseWriter, r *http.Request) error {
					if owner == nil {
						// Apache, on this server: the edge compresses for it, at a
						// third of the work. An app may have compressed its files
						// long before, so it is asked as the visitor asks.
						r.Header.Set("Accept-Encoding", "identity")
					}
					return placed.ServeHTTP(w, r)
				})
			}
			// Innkeeper's own checks see how the site is. Pages are kept by their
			// host, and there is no end to those that one for all names has.
			if s.cache == nil || s.lock != nil || t.pages == nil || !visitor(r) || strings.HasPrefix(under, "*.") {
				return send(w, r)
			}
			return t.pages.Serve(w, r, cacheSite(r.Host, s.cache), send, own(placed, c, backend, owner))
		}
		if timer == nil {
			h.app.sh.held.Add(1)
			timer = time.NewTimer(time.Duration(h.MaxHold))
			defer timer.Stop()
		}
		select {
		case <-s.hold:
			// Look again: the site may have a new backend, or be held again.
		case <-timer.C:
			h.app.sh.expired.Add(1)
			w.Header().Set("Retry-After", "1")
			return caddyhttp.Error(http.StatusServiceUnavailable, errors.New("site held too long"))
		case <-r.Context().Done():
			return r.Context().Err()
		}
	}
}

// inPlace serves a request once it has its place with Apache, or tells the
// visitor that the site is busy. Without a limit it needs none.
func (h *Handler) inPlace(t *Table, limit *edgeapi.Places, w http.ResponseWriter, r *http.Request, serve func(http.ResponseWriter, *http.Request) error) error {
	if limit == nil {
		return serve(w, r)
	}
	p := t.places.take(r.Context(), limit, time.Duration(h.MaxWait))
	if p == nil {
		if err := r.Context().Err(); err != nil {
			return caddyhttp.Error(statusGone, err)
		}
		serveBusy(w, r)
		return nil
	}
	caddyhttp.SetVar(r.Context(), varPlace, p)
	defer func() {
		if !p.used.Load() {
			p.free()
		}
	}()
	return serve(w, r)
}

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

// Transport is Caddy's HTTP transport with one more step: a new connection
// to a backend whose route names an owner is used only if that user's
// listener accepted it, so that a process of another account that took
// the port of an app that is down gets no visitor (ADR-0025, decision 3).
// The check runs once the connection exists, which leaves no moment for
// another process to come between the check and its use. A refused
// connection makes the reverse proxy answer 502.
//
// Connections are kept for reuse apart for each owner: a connection checked
// for one owner never serves a request whose route names another, such as
// after an app's port passed to another account's app.
type Transport struct {
	reverseproxy.HTTPTransport

	// owner finds the user of a connection's far end; tests replace it.
	owner func(local, remote *net.TCPAddr) (uint32, error)
	// pools holds a clone of Caddy's http.Transport for each owner.
	pools *sync.Map // uint32 → *http.Transport
}

// CaddyModule returns the Caddy module information.
func (Transport) CaddyModule() caddy.ModuleInfo {
	return caddy.ModuleInfo{ID: "http.reverse_proxy.transport.innkeeper", New: func() caddy.Module { return new(Transport) }}
}

// Provision sets up Caddy's transport, then wraps its dialer.
func (t *Transport) Provision(ctx caddy.Context) error {
	if err := t.HTTPTransport.Provision(ctx); err != nil {
		return err
	}
	if t.owner == nil {
		t.owner = sockowner.Of
	}
	t.pools = new(sync.Map)
	dial := t.Transport.DialContext
	t.Transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if wait, panel := caddyhttp.GetVar(ctx, varPanel).(time.Duration); err != nil && panel {
			conn, err = dialAgain(ctx, wait, func() (net.Conn, error) { return dial(ctx, network, addr) })
		}
		if err != nil {
			return nil, err
		}
		if err := t.check(ctx, conn); err != nil {
			_ = conn.Close()
			return nil, err
		}
		return conn, nil
	}
	return nil
}

// RoundTrip sends a request whose route names an owner through that
// owner's connections.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	owner, ok := caddyhttp.GetVar(req.Context(), VarOwner).(uint32)
	if !ok {
		if p, ok := caddyhttp.GetVar(req.Context(), varPlace).(*place); ok && !p.used.Load() {
			return p.roundTrip(req, t.HTTPTransport.RoundTrip)
		}
		return t.HTTPTransport.RoundTrip(req)
	}
	t.SetScheme(req)
	p, ok := t.pools.Load(owner)
	if !ok {
		p, _ = t.pools.LoadOrStore(owner, t.Transport.Clone())
	}
	return p.(*http.Transport).RoundTrip(req) //nolint:forcetypeassert // only *http.Transport is stored
}

// Cleanup closes the owners' idle connections, then Caddy's transport.
func (t *Transport) Cleanup() error {
	if t.pools == nil {
		return t.HTTPTransport.Cleanup()
	}
	t.pools.Range(func(_, p any) bool {
		p.(*http.Transport).CloseIdleConnections() //nolint:forcetypeassert // as above
		return true
	})
	return t.HTTPTransport.Cleanup()
}

// check refuses a connection whose far end is not the route's owner's.
func (t *Transport) check(ctx context.Context, conn net.Conn) error {
	want, ok := caddyhttp.GetVar(ctx, VarOwner).(uint32)
	if !ok {
		return nil
	}
	local, lok := conn.LocalAddr().(*net.TCPAddr)
	remote, rok := conn.RemoteAddr().(*net.TCPAddr)
	if !lok || !rok {
		return fmt.Errorf("the connection to %s is not TCP, so its owner cannot be checked", conn.RemoteAddr())
	}
	got, err := t.owner(local, remote)
	if err != nil {
		return fmt.Errorf("cannot tell who accepted the connection to %s: %w", remote, err)
	}
	if got != want {
		return fmt.Errorf("the process listening on %s is user %d's, not the site's user %d", remote, got, want)
	}
	return nil
}

// Permission allows an on-demand certificate only for a host in the table, and
// for the panel's.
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
func (p *Permission) CertificateAllowed(ctx context.Context, name string) error {
	if p.app.isPanel(name) || p.app.sh.table.Has(name) {
		if err := p.app.sh.first.wait(ctx, p.app.Accounts); err != nil {
			return err
		}
		p.app.sh.allowed.Add(1)
		return nil
	}
	p.app.sh.denied.Add(1)
	return fmt.Errorf("%w: %q is not a site", caddytls.ErrPermissionDenied, name)
}

// Interface guards.
var (
	_ caddyhttp.MiddlewareHandler = (*Handler)(nil)
	_ caddy.Provisioner           = (*Handler)(nil)
	_ reverseproxy.UpstreamSource = (*Upstreams)(nil)
	_ http.RoundTripper           = (*Transport)(nil)
	_ caddy.Provisioner           = (*Transport)(nil)
	_ caddy.CleanerUpper          = (*Transport)(nil)
	_ caddytls.OnDemandPermission = (*Permission)(nil)
	_ caddy.Provisioner           = (*Permission)(nil)
)
