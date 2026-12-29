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
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/caddyserver/caddy/v2"

	"github.com/yacineoualid/innkeeper/internal/attackfilter"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/edge/pagecache"
)

func init() {
	caddy.RegisterModule(new(App))
}

// maxTable is the largest routing table the control API accepts, in bytes.
const maxTable = 64 << 20

// maxSettings is the largest settings document it accepts.
const maxSettings = 1 << 20

// App is the edge's Caddy app. Caddy makes a new one each time it loads a
// configuration; every App with the same control socket shares one
// routing table, one set of counters and one control API, which outlive a
// reload (shared).
type App struct {
	// Control is the path of the control API's Unix socket. Only the
	// socket's owner and root may use it (mode 0600).
	Control string `json:"control,omitempty"`
	// State is the file that keeps the routing table between starts. The
	// table is read from it at start and written to it on every change.
	State string `json:"state,omitempty"`
	// Settings is the file that keeps the settings the control plane gave.
	Settings string `json:"settings,omitempty"`
	// Storage is Caddy's storage directory, where the certificates are.
	Storage string `json:"storage,omitempty"`
	// Accounts is where Caddy keeps its accounts at the CA, if they have no
	// contact address: the first is then made alone (firstAccount).
	Accounts string `json:"accounts,omitempty"`
	// Panel is the host of the panel, PanelSocket where it answers, and
	// PanelWait how long a request waits until it does.
	Panel       string         `json:"panel,omitempty"`
	PanelSocket string         `json:"panel_socket,omitempty"`
	PanelWait   caddy.Duration `json:"panel_wait,omitempty"`

	key string
	sh  *shared
}

// CaddyModule returns the Caddy module information.
func (*App) CaddyModule() caddy.ModuleInfo {
	return caddy.ModuleInfo{ID: "innkeeper", New: func() caddy.Module { return new(App) }}
}

// pool holds the shared state, by control socket. It is Caddy's way to
// keep state across reloads: a new App takes its reference before the old
// one lets go of its own.
var pool = caddy.NewUsagePool()

func poolKey(control, state string) string { return "innkeeper-edge\x00" + control + "\x00" + state }

// loadShared returns the shared state for these files, reading them the
// first time. Release it with pool.Delete(key).
func loadShared(control, state, settings string) (sh *shared, key string, err error) {
	key = poolKey(control, state)
	v, _, err := pool.LoadOrNew(key, func() (caddy.Destructor, error) { return newShared(control, state, settings) })
	if err != nil {
		return nil, "", err
	}
	return v.(*shared), key, nil //nolint:forcetypeassert // the pool holds only *shared under these keys
}

// Provision finds the shared state, or reads it from the files.
func (a *App) Provision(caddy.Context) error {
	var err error
	a.sh, a.key, err = loadShared(a.Control, a.State, a.Settings)
	if err == nil {
		a.sh.storage.Store(&a.Storage)
	}
	return err
}

// Start serves the control API on its socket, unless it already runs.
func (a *App) Start() error { return a.sh.start() }

// Stop leaves the control API running: it belongs to the shared state,
// which closes it when the last App lets go (Cleanup).
func (*App) Stop() error { return nil }

// Cleanup lets go of the shared state.
func (a *App) Cleanup() error {
	if a.key == "" {
		return nil
	}
	_, err := pool.Delete(a.key)
	return err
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

// shared is the edge's state that outlives a reload of Caddy's
// configuration.
type shared struct {
	control, state, settingsFile string
	// storage is Caddy's storage directory, as the latest App has it.
	storage atomic.Pointer[string]

	table   *Table
	allowed atomic.Int64
	denied  atomic.Int64
	held    atomic.Int64
	expired atomic.Int64
	// first lets one certificate be asked for alone.
	first firstAccount
	// filter looks at requests for attacks, and unfilteredAt is when it was last said that
	// it does not run.
	filter       *attackfilter.Client
	unfilteredAt atomic.Int64
	// challenges are the DNS records that are wanted now.
	challenges challenges
	// brought are certificates that came along from other servers.
	brought brought

	// mu serialises changes of settings.
	mu       sync.Mutex
	settings edgeapi.Settings
	// saved reports whether the settings came from the control plane, so
	// that they replace the ones Run started with.
	saved bool
	// panels are the host names of the panel that came with the settings. Every request asks for
	// them.
	panels atomic.Pointer[map[string]bool]
	// apply makes Caddy use new settings; Run sets it. Without it the
	// settings cannot change.
	apply func(edgeapi.Settings) error

	srvMu sync.Mutex
	srv   *http.Server
	// ready is closed once Caddy has started whole: the control API's
	// socket opens with the innkeeper app, which Caddy may start before
	// its HTTP server, and the requests it waits for until then would
	// otherwise reach a server still starting (Run closes it).
	ready     chan struct{}
	readyOnce sync.Once
}

// markReady lets the control API answer.
func (sh *shared) markReady() { sh.readyOnce.Do(func() { close(sh.ready) }) }

// whenReady makes h wait until the edge has started.
func (sh *shared) whenReady(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-sh.ready:
			h.ServeHTTP(w, r)
		case <-r.Context().Done():
		}
	})
}

func newShared(control, state, settingsFile string) (*shared, error) {
	sh := &shared{control: control, state: state, settingsFile: settingsFile, table: NewTable(), ready: make(chan struct{}), filter: attackfilter.NewClient(attackfilter.Socket)}
	sh.table.pages = pagecache.New(cacheRoom())
	if state != "" {
		routes, err := readState(state)
		if err != nil {
			return nil, err
		}
		sh.table.Replace(routes)
	}
	if settingsFile != "" {
		s, ok, err := readSettings(settingsFile)
		if err != nil {
			return nil, err
		}
		sh.settings, sh.saved = s, ok
		sh.setPanels(s)
	}
	return sh, nil
}

// start serves the control API, once.
func (sh *shared) start() error {
	sh.srvMu.Lock()
	defer sh.srvMu.Unlock()
	if sh.control == "" || sh.srv != nil {
		return nil
	}
	_ = os.Remove(sh.control) // a socket left by an earlier run
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "unix", sh.control)
	if err != nil {
		return fmt.Errorf("edge: control API: %w", err)
	}
	if err := os.Chmod(sh.control, 0o600); err != nil {
		_ = ln.Close()
		return fmt.Errorf("edge: control API: %w", err)
	}
	sh.srv = &http.Server{Handler: sh.whenReady(sh.controlAPI()), ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = sh.srv.Serve(ln) }()
	return nil
}

// Destruct closes the control API once no App uses the shared state.
func (sh *shared) Destruct() error {
	sh.srvMu.Lock()
	defer sh.srvMu.Unlock()
	if sh.srv == nil {
		return nil
	}
	err := sh.srv.Close()
	sh.srv = nil
	return err
}

// current returns the settings in use and whether the control plane gave
// them.
func (sh *shared) current() (edgeapi.Settings, bool) {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	return sh.settings, sh.saved
}

// errFixed means the settings cannot change: no Run is there to apply them.
var errFixed = errors.New("edge: the settings cannot change while the edge runs this way")

// putSettings saves new settings, then has Caddy use them. If Caddy
// refuses them, the old settings are saved again.
func (sh *shared) putSettings(s edgeapi.Settings) error {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if sh.saved && s.Equal(sh.settings) {
		return nil
	}
	if sh.apply == nil {
		return errFixed
	}
	if sh.settingsFile != "" {
		if err := writeJSON(sh.settingsFile, ".settings-*", s); err != nil {
			return err
		}
	}
	// Where the status page is, only our own pages have to know, and the names of the panel are asked
	// for with each request.
	same := sh.settings
	same.StatusURL, same.Panels = s.StatusURL, s.Panels
	if sh.saved && s.Equal(same) {
		sh.settings = s
		sh.setPanels(s)
		return nil
	}
	if err := sh.apply(s); err != nil {
		if sh.settingsFile != "" {
			if sh.saved {
				_ = writeJSON(sh.settingsFile, ".settings-*", sh.settings)
			} else {
				_ = os.Remove(sh.settingsFile)
			}
		}
		return err
	}
	sh.settings, sh.saved = s, true
	sh.setPanels(s)
	return nil
}

func (sh *shared) setPanels(s edgeapi.Settings) {
	all := make(map[string]bool, len(s.Panels))
	for _, h := range s.Panels {
		all[h] = true
	}
	sh.panels.Store(&all)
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

// readSettings reads saved settings; ok is false if there are none.
func readSettings(path string) (s edgeapi.Settings, ok bool, err error) {
	b, err := os.ReadFile(path) //nolint:gosec // the edge's own state file
	if errors.Is(err, fs.ErrNotExist) {
		return s, false, nil
	}
	if err != nil {
		return s, false, fmt.Errorf("edge: read the settings: %w", err)
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return s, false, fmt.Errorf("edge: read the settings %s: %w", path, err)
	}
	if err := s.Check(); err != nil {
		return s, false, fmt.Errorf("edge: the settings %s: %w", path, err)
	}
	return s, true, nil
}

// writeState saves the routing table.
func writeState(path string, routes []Route) error {
	if err := writeJSON(path, ".routes-*", routes); err != nil {
		return fmt.Errorf("edge: save the routing table: %w", err)
	}
	return nil
}

// writeJSON saves v as JSON: a new file, synced, then renamed over the old
// one, so a crash leaves one or the other.
func writeJSON(path, pattern string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), pattern)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// controlAPI serves:
//
//	PUT  /routes                    the whole table: [{"host":…,"backend":…}]
//	GET  /routes                    the table
//	POST /hold?host=H               hold a site's new requests
//	POST /release?host=H[&backend=B] release them, to a new backend if given
//	GET  /inflight?host=H           requests being proxied for a site
//	PUT  /settings                  the settings: {"acme_email":…}
//	GET  /settings                  the settings in use
//	POST /cache/empty?site=S        forget the kept pages of a site
//	POST /cache/empty?account=N     or of all sites of an account
//	GET  /certificates              the certificates, soonest to expire first
//	GET  /challenges                DNS records that the certificate authority wants to see
//	GET  /traffic                   answers to visitors, counted by host
//	GET  /status                    counters
func (sh *shared) controlAPI() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /routes", func(w http.ResponseWriter, r *http.Request) {
		var routes []Route
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxTable))
		// An agent that is newer than this edge may ask for what it cannot do,
		// such as closing a site: refuse, rather than serve it without.
		dec.DisallowUnknownFields()
		if err := dec.Decode(&routes); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := CheckRoutes(routes); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		// Saved first: a table that cannot be saved is not used, so a
		// restart never goes back to an older one unseen.
		if sh.state != "" {
			if err := writeState(sh.state, routes); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
		sh.table.Replace(routes)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /routes", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(sh.table.Routes())
	})
	mux.HandleFunc("POST /hold", func(w http.ResponseWriter, r *http.Request) {
		if err := sh.table.Hold(r.URL.Query().Get("host")); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /release", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if err := sh.table.Release(q.Get("host"), q.Get("backend")); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /inflight", func(w http.ResponseWriter, r *http.Request) {
		n := sh.table.Inflight(r.URL.Query().Get("host"))
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write(strconv.AppendInt(nil, n, 10)) //nolint:gosec // a number, as plain text
	})
	mux.HandleFunc("PUT /settings", func(w http.ResponseWriter, r *http.Request) {
		var s edgeapi.Settings
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxSettings))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&s); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := s.Check(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := sh.putSettings(s); err != nil {
			code := http.StatusInternalServerError
			if errors.Is(err, errFixed) {
				code = http.StatusConflict
			}
			http.Error(w, err.Error(), code)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /settings", func(w http.ResponseWriter, _ *http.Request) {
		s, _ := sh.current()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(s)
	})
	mux.HandleFunc("POST /cache/empty", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		site, account := q.Get("site"), uint64(0)
		if site == "" {
			var err error
			if account, err = strconv.ParseUint(q.Get("account"), 10, 32); err != nil || account == 0 {
				http.Error(w, "a site or an account is needed", http.StatusBadRequest)
				return
			}
		}
		sh.table.EmptyCache(func(c *edgeapi.Cache) bool {
			return site != "" && c.Site == site || site == "" && uint64(c.Account) == account
		})
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /here", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(here(r.URL.Query().Get("host"), r.URL.Query().Get(edgeapi.HereQuestion)))
	})
	mux.HandleFunc("GET /certificates", func(w http.ResponseWriter, _ *http.Request) {
		dir := ""
		if p := sh.storage.Load(); p != nil {
			dir = *p
		}
		certs, err := certificates(dir)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		certs = append(certs, sh.brought.list(dir, sh.table.Has, time.Now())...)
		slices.SortStableFunc(certs, soonest)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(certs)
	})
	mux.HandleFunc("PUT /brought", func(w http.ResponseWriter, r *http.Request) {
		var in edgeapi.Brought
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxSettings)).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		dir := ""
		if p := sh.storage.Load(); p != nil {
			dir = *p
		}
		if err := sh.brought.put(dir, in, time.Now()); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("DELETE /brought", func(w http.ResponseWriter, r *http.Request) {
		dir := ""
		if p := sh.storage.Load(); p != nil {
			dir = *p
		}
		if err := sh.brought.forget(dir, r.URL.Query().Get("owner")); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /challenges", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(sh.challenges.list())
	})
	mux.HandleFunc("GET /traffic", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		report := sh.table.traffic.report()
		report.Busy = sh.table.places.refusedBy()
		_ = json.NewEncoder(w).Encode(report)
	})
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		pages := sh.table.pages.Stats()
		_ = json.NewEncoder(w).Encode(edgeapi.Status{
			Hosts:        sh.table.Len(),
			Issuing:      true,
			CertsAllowed: sh.allowed.Load(),
			CertsDenied:  sh.denied.Load(),
			Held:         sh.held.Load(),
			HoldsExpired: sh.expired.Load(),
			CachedPages:  pages.Pages,
			CacheBytes:   pages.Bytes,
			CacheLimit:   pages.Limit,
			Refused:      sh.table.places.refused.Load(),
		})
	})
	return mux
}

// Interface guards.
var (
	_ caddy.App          = (*App)(nil)
	_ caddy.Provisioner  = (*App)(nil)
	_ caddy.CleanerUpper = (*App)(nil)
	_ caddy.Destructor   = (*shared)(nil)
)
