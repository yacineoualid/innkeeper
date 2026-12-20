// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"time"

	"github.com/caddyserver/caddy/v2"
	// The parts of Caddy the edge uses.
	_ "github.com/caddyserver/caddy/v2/modules/caddyhttp/reverseproxy"
	_ "github.com/caddyserver/caddy/v2/modules/caddyhttp/standard"
	_ "github.com/caddyserver/caddy/v2/modules/caddypki"
	_ "github.com/caddyserver/caddy/v2/modules/caddytls"
	_ "github.com/caddyserver/caddy/v2/modules/filestorage"

	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
)

// LetsEncrypt is the ACME directory the edge uses unless told otherwise.
const LetsEncrypt = "https://acme-v02.api.letsencrypt.org/directory"

// Issuers.
const (
	IssuerACME     = "acme"     // an ACME CA, such as Let's Encrypt
	IssuerInternal = "internal" // Caddy's own CA, for tests and development
)

// Config is how innkeeper-edge runs.
type Config struct {
	// Bind is the address to listen on; empty for every address.
	Bind string
	// HTTPPort serves ACME challenges and redirects to HTTPS; HTTPSPort
	// serves the sites.
	HTTPPort, HTTPSPort int
	// Control is the control API's Unix socket; State is the file that keeps
	// the routing table; Settings keeps the settings from the control plane
	// (edgeapi.Settings), which replace ACMEEmail once there; Storage holds
	// certificates and ACME accounts.
	Control, State, Settings, Storage string
	// Issuer is IssuerACME or IssuerInternal.
	Issuer string
	// ACMEDirectory is the ACME CA's directory URL; ACMEEmail is the
	// account's contact, which the edge spike found it must have: without
	// it the edge issues no certificate (Issuing). ACMERoot
	// is a PEM file of a CA that signs the ACME server's own certificate,
	// for test CAs such as Pebble.
	ACMEDirectory, ACMEEmail, ACMERoot string
	// MaxHold is the longest wait for a held site.
	MaxHold time.Duration
	// LogLevel is Caddy's: DEBUG, INFO, WARN or ERROR.
	LogLevel string
}

// Defaults are the settings of a server's edge.
func Defaults() Config {
	return Config{
		HTTPPort:      80,
		HTTPSPort:     443,
		Control:       "/run/innkeeper-edge/control.sock",
		State:         "/var/lib/innkeeper/edge/routes.json",
		Settings:      "/var/lib/innkeeper/edge/settings.json",
		Storage:       "/var/lib/innkeeper/edge/caddy",
		Issuer:        IssuerACME,
		ACMEDirectory: LetsEncrypt,
		MaxHold:       5 * time.Second,
		LogLevel:      "WARN",
	}
}

func (c Config) check() error {
	switch {
	case c.HTTPPort <= 0 || c.HTTPPort > 65535 || c.HTTPSPort <= 0 || c.HTTPSPort > 65535 || c.HTTPPort == c.HTTPSPort:
		return fmt.Errorf("edge: bad ports %d and %d", c.HTTPPort, c.HTTPSPort)
	case c.Control == "" || c.Storage == "":
		return errors.New("edge: the control socket and the storage directory are required")
	case c.Issuer != IssuerACME && c.Issuer != IssuerInternal:
		return fmt.Errorf("edge: unknown issuer %q", c.Issuer)
	case c.Issuer == IssuerACME && c.ACMEDirectory == "":
		return errors.New("edge: an ACME issuer needs a directory URL")
	case c.MaxHold <= 0:
		return errors.New("edge: the longest hold must be positive")
	}
	return nil
}

// Issuing reports whether the edge gets certificates: always from its
// internal CA, and from an ACME CA only with a contact email. Without one,
// two first issuances at once can register an account that the CA then
// refuses (the edge spike).
func (c Config) Issuing() bool {
	return c.Issuer == IssuerInternal || c.ACMEEmail != ""
}

// with returns the configuration with the control plane's settings.
func (c Config) with(s edgeapi.Settings) Config {
	c.ACMEEmail = s.ACMEEmail
	return c
}

// gracePeriod is how long requests in progress may take to finish when
// Caddy reloads or stops.
const gracePeriod = 10 * time.Second

// CaddyConfig returns Caddy's JSON configuration for the edge.
func CaddyConfig(c Config) ([]byte, error) {
	if err := c.check(); err != nil {
		return nil, err
	}
	issuer := map[string]any{"module": IssuerInternal}
	if c.Issuer == IssuerACME {
		issuer = map[string]any{"module": "acme", "ca": c.ACMEDirectory, "email": c.ACMEEmail}
		if c.ACMERoot != "" {
			issuer["trusted_roots_pem_files"] = []string{c.ACMERoot}
		}
	}
	apps := map[string]any{
		"innkeeper": map[string]any{"control": c.Control, "state": c.State, "settings": c.Settings, "storage": c.Storage},
		"http": map[string]any{
			"http_port":    c.HTTPPort,
			"https_port":   c.HTTPSPort,
			"grace_period": gracePeriod.String(),
			"servers": map[string]any{
				"edge": map[string]any{
					"listen": []string{net.JoinHostPort(c.Bind, strconv.Itoa(c.HTTPSPort))},
					"routes": []any{map[string]any{
						"handle": []any{
							map[string]any{"handler": "innkeeper_route", "max_hold": c.MaxHold.String()},
							map[string]any{
								"handler":           "reverse_proxy",
								"dynamic_upstreams": map[string]any{"source": "innkeeper"},
								"transport":         map[string]any{"protocol": "innkeeper"},
							},
						},
					}},
					"tls_connection_policies": []any{map[string]any{}},
				},
			},
		},
		"tls": map[string]any{
			"automation": map[string]any{
				"policies":  []any{map[string]any{"issuers": []any{issuer}, "on_demand": c.Issuing()}},
				"on_demand": map[string]any{"permission": map[string]any{"module": "innkeeper"}},
			},
		},
	}
	if c.Issuer == IssuerInternal {
		// Never into the system's trust store.
		apps["pki"] = map[string]any{"certificate_authorities": map[string]any{"local": map[string]any{"install_trust": false}}}
	}
	cfg := map[string]any{
		// No admin API, and no copy of the configuration on disk: the
		// edge builds it at every start.
		"admin":   map[string]any{"disabled": true, "config": map[string]any{"persist": false}},
		"logging": map[string]any{"logs": map[string]any{"default": map[string]any{"level": c.LogLevel}}},
		"storage": map[string]any{"module": "file_system", "root": c.Storage},
		"apps":    apps,
	}
	return json.Marshal(cfg)
}

// Run serves until ctx ends. Settings the control plane gave, saved
// earlier, replace c's; new ones reload Caddy's configuration, which keeps
// connections, the routing table and the certificates.
func Run(ctx context.Context, c Config) error {
	if err := c.check(); err != nil {
		return err
	}
	sh, key, err := loadShared(c.Control, c.State, c.Settings)
	if err != nil {
		return err
	}
	defer func() { _, _ = pool.Delete(key) }()
	if s, saved := sh.current(); saved {
		c = c.with(s)
	} else {
		sh.mu.Lock()
		sh.settings = edgeapi.Settings{ACMEEmail: c.ACMEEmail}
		sh.mu.Unlock()
	}
	b, err := CaddyConfig(c)
	if err != nil {
		return err
	}
	warnIfNotIssuing(c)
	if err := caddy.Load(b, true); err != nil {
		return fmt.Errorf("edge: start: %w", err)
	}
	sh.markReady()
	sh.issuing.Store(c.Issuing())
	sh.mu.Lock()
	sh.apply = func(s edgeapi.Settings) error {
		nc := c.with(s)
		b, err := CaddyConfig(nc)
		if err != nil {
			return err
		}
		if err := caddy.Load(b, false); err != nil {
			return fmt.Errorf("edge: use the new settings: %w", err)
		}
		sh.issuing.Store(nc.Issuing())
		slog.Info("edge settings changed", "issuing", nc.Issuing())
		warnIfNotIssuing(nc)
		return nil
	}
	sh.mu.Unlock()
	<-ctx.Done()
	sh.mu.Lock()
	sh.apply = nil
	sh.mu.Unlock()
	if err := caddy.Stop(); err != nil {
		return fmt.Errorf("edge: stop: %w", err)
	}
	return nil
}

func warnIfNotIssuing(c Config) {
	if !c.Issuing() {
		slog.Warn("no ACME contact email: the edge gets no certificates until setup gives one")
	}
}
