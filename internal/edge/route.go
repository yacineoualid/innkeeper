// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp/reverseproxy"
	"github.com/caddyserver/caddy/v2/modules/caddytls"
)

func init() {
	caddy.RegisterModule(Handler{})
	caddy.RegisterModule(Upstreams{})
	caddy.RegisterModule(Permission{})
}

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
	t := h.app.sh.table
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
			switch {
			case s.redirect != "":
				w.Header().Set("Location", "https://"+s.redirect+r.URL.RequestURI())
				w.WriteHeader(http.StatusPermanentRedirect)
				return nil
			case s.root != "":
				return serveStatic(w, r, s.home, s.root)
			}
			caddyhttp.SetVar(r.Context(), VarBackend, s.backend)
			return next.ServeHTTP(w, r)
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
	if p.app.sh.table.Has(name) {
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
	_ caddytls.OnDemandPermission = (*Permission)(nil)
	_ caddy.Provisioner           = (*Permission)(nil)
)
