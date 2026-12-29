// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"sync"
	"time"

	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
)

// The panel (ADR-0030): the edge of the main server serves it at a host of its
// own, which comes from the edge's settings file and not from the routing
// table. So it can be reached whatever becomes of the database, the agent or
// the sites. The control plane listens on a Unix socket for the edge alone,
// and believes what the edge says there of a visitor's address.

const (
	// varPanel marks a request to the panel, with how long it waits for a
	// control plane that starts.
	varPanel   = "innkeeper.panel"
	panelRetry = 200 * time.Millisecond
)

// isPanel reports whether host is the panel's: the one in the edge's own settings file, or that of a
// brand (ADR-0067), which the control plane names. An edge without the first one serves none.
func (a *App) isPanel(host string) bool {
	if a.Panel == "" {
		return false
	}
	host = normalise(host)
	if host == a.Panel {
		return true
	}
	all := a.sh.panels.Load()
	return all != nil && (*all)[host]
}

func (a *App) servePanel(w http.ResponseWriter, r *http.Request, next caddyhttp.Handler) error {
	caddyhttp.SetVar(r.Context(), VarBackend, "unix/"+a.PanelSocket)
	caddyhttp.SetVar(r.Context(), varPanel, time.Duration(a.PanelWait))
	err := next.ServeHTTP(w, r)
	// The reverse proxy returns an error only when nothing was answered yet.
	var failed caddyhttp.HandlerError
	if errors.As(err, &failed) && failed.StatusCode >= http.StatusInternalServerError {
		slog.Warn("the panel does not answer", "error", err)
		w.Header().Set("Retry-After", "5")
		s, _ := a.sh.current()
		if u, err := url.Parse(s.StatusURL); err != nil || a.isPanel(u.Host) {
			s.StatusURL = "" // it is away, too
		}
		page := awayPage
		if normalise(r.Host) != a.Panel {
			page = brandAwayPage // whoever comes there does not run the server
		}
		page.withStatus(s.StatusURL).serve(w, r, http.StatusBadGateway)
		return nil
	}
	return err
}

// dialAgain dials the control plane until it listens, for a while. Nothing was
// sent yet, so no request can be done twice.
func dialAgain(ctx context.Context, wait time.Duration, dial func() (net.Conn, error)) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	for {
		conn, err := dial()
		if err == nil {
			return conn, err
		}
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(panelRetry):
		}
	}
}

// firstAccount has the first certificate asked for alone, while there is no
// account at the CA. Caddy keeps an account without a contact address under the
// name "default". A second certificate asked for at the same moment would find
// that folder half made, take its name for an address, and register an account
// that the CA refuses (the edge spike).
type firstAccount struct {
	mu   sync.Mutex
	turn time.Time
}

// turnLasts is how long the others wait for the first one, whose attempt may
// have failed.
const turnLasts = 20 * time.Second

// wait returns when an account is there (its key is written last), or when it is the caller's turn to make
// one. dir is where the accounts are; empty if there is nothing to wait for.
func (f *firstAccount) wait(ctx context.Context, dir string) error {
	if dir == "" {
		return nil
	}
	for {
		if found, _ := filepath.Glob(filepath.Join(dir, "*", "*.key")); len(found) > 0 {
			return nil
		}
		f.mu.Lock()
		mine := time.Since(f.turn) > turnLasts
		if mine {
			f.turn = time.Now()
		}
		f.mu.Unlock()
		if mine {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}
