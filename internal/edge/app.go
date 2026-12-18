// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/caddyserver/caddy/v2"
)

func init() {
	caddy.RegisterModule(new(App))
}

// maxTable is the largest routing table the control API accepts, in bytes.
const maxTable = 64 << 20

// App owns the routing table and serves the control API.
type App struct {
	// Control is the path of the control API's Unix socket. Only the
	// socket's owner and root may use it (mode 0600).
	Control string `json:"control,omitempty"`
	// State is the file that keeps the routing table between starts. The
	// table is read from it at start and written to it on every change.
	State string `json:"state,omitempty"`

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

// Provision builds the table from the state file, if there is one.
func (a *App) Provision(caddy.Context) error {
	a.table = NewTable()
	if a.State == "" {
		return nil
	}
	routes, err := readState(a.State)
	if err != nil {
		return err
	}
	a.table.Replace(routes)
	return nil
}

// readState reads a saved routing table. A missing file is an empty table.
func readState(path string) ([]Route, error) {
	b, err := os.ReadFile(path) //nolint:gosec // the edge's own state file
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("edge: read the routing table: %w", err)
	}
	var routes []Route
	if err := json.Unmarshal(b, &routes); err != nil {
		return nil, fmt.Errorf("edge: read the routing table %s: %w", path, err)
	}
	if err := CheckRoutes(routes); err != nil {
		return nil, fmt.Errorf("edge: the routing table %s: %w", path, err)
	}
	return routes, nil
}

// writeState saves the routing table: a new file, synced, then renamed
// over the old one, so a crash leaves one or the other.
func writeState(path string, routes []Route) error {
	b, err := json.Marshal(routes)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".routes-*")
	if err != nil {
		return fmt.Errorf("edge: save the routing table: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("edge: save the routing table: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("edge: save the routing table: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("edge: save the routing table: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("edge: save the routing table: %w", err)
	}
	return nil
}

// Start serves the control API on its socket.
func (a *App) Start() error {
	if a.Control == "" {
		return nil
	}
	_ = os.Remove(a.Control) // a socket left by an earlier run
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "unix", a.Control)
	if err != nil {
		return fmt.Errorf("edge: control API: %w", err)
	}
	if err := os.Chmod(a.Control, 0o600); err != nil {
		_ = ln.Close()
		return fmt.Errorf("edge: control API: %w", err)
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
	a, ok := v.(*App)
	if !ok {
		return nil, errors.New("edge: the innkeeper app is not loaded")
	}
	return a, nil
}

// Status is what GET /status reports.
type Status struct {
	Hosts        int   `json:"hosts"`
	CertsAllowed int64 `json:"certs_allowed"`
	CertsDenied  int64 `json:"certs_denied"`
	Held         int64 `json:"requests_held"`
	HoldsExpired int64 `json:"holds_expired"`
}

// controlAPI serves:
//
//	PUT  /routes                    the whole table: [{"host":…,"backend":…}]
//	GET  /routes                    the table
//	POST /hold?host=H               hold a site's new requests
//	POST /release?host=H[&backend=B] release them, to a new backend if given
//	GET  /inflight?host=H           requests being proxied for a site
//	GET  /status                    counters
func (a *App) controlAPI() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /routes", func(w http.ResponseWriter, r *http.Request) {
		var routes []Route
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxTable)).Decode(&routes); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := CheckRoutes(routes); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		// Saved first: a table that cannot be saved is not used, so a
		// restart never goes back to an older one unseen.
		if a.State != "" {
			if err := writeState(a.State, routes); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
		a.table.Replace(routes)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /routes", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(a.table.Routes())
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
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(Status{
			Hosts:        a.table.Len(),
			CertsAllowed: a.allowed.Load(),
			CertsDenied:  a.denied.Load(),
			Held:         a.held.Load(),
			HoldsExpired: a.expired.Load(),
		})
	})
	return mux
}

// Interface guards.
var (
	_ caddy.App         = (*App)(nil)
	_ caddy.Provisioner = (*App)(nil)
)
