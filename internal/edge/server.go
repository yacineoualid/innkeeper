// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/caddyserver/caddy/v2"
	// The parts of Caddy the edge uses.
	_ "github.com/caddyserver/caddy/v2/modules/caddyhttp/reverseproxy"
	_ "github.com/caddyserver/caddy/v2/modules/caddyhttp/standard"
	_ "github.com/caddyserver/caddy/v2/modules/caddypki"
	_ "github.com/caddyserver/caddy/v2/modules/caddytls"
	_ "github.com/caddyserver/caddy/v2/modules/filestorage"
	"github.com/caddyserver/certmagic"

	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	names "github.com/yacineoualid/innkeeper/internal/hosting/site"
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
	// account's contact, if there is one. ACMERoot
	// is a PEM file of a CA that signs the ACME server's own certificate,
	// for test CAs such as Pebble.
	ACMEDirectory, ACMEEmail, ACMERoot string
	// Wildcards are the names for all below a domain that the edge gets
	// certificates for (edgeapi.Settings).
	Wildcards []string
	// Names are the server's own, for which it gets one beforehand as well.
	Names []string
	// Panel is the host under which this edge serves the panel (ADR-0030);
	// empty for none. PanelSocket is the control plane's door for the edge,
	// and PanelWait how long a request waits for a control plane that starts,
	// such as after an update.
	Panel, PanelSocket string
	PanelWait          time.Duration
	// MaxHold is the longest wait for a held site.
	MaxHold time.Duration
	// MaxWait is how long a request may wait for a place with Apache.
	MaxWait time.Duration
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
		PanelSocket:   "/run/innkeeper-core/edge.sock",
		PanelWait:     10 * time.Second,
		MaxHold:       5 * time.Second,
		MaxWait:       10 * time.Second,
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
	if c.Panel != "" {
		if h, err := names.CleanHost(c.Panel); err != nil || h != c.Panel {
			return fmt.Errorf("edge: the panel's host %q is not a host name such as panel.example.com", c.Panel)
		}
		if !filepath.IsAbs(c.PanelSocket) {
			return fmt.Errorf("edge: the panel's socket %q is not an absolute path", c.PanelSocket)
		}
	}
	return nil
}

// accounts is where Caddy keeps its accounts at the CA, if the first of them
// is to be made alone (App.Accounts); empty otherwise.
func (c Config) accounts() string {
	if c.Issuer != IssuerACME || c.ACMEEmail != "" {
		return ""
	}
	ca := (&certmagic.ACMEIssuer{CA: c.ACMEDirectory}).IssuerKey()
	return filepath.Join(c.Storage, "acme", certmagic.StorageKeys.Safe(ca), "users")
}

// noEmail is the folder of an account without an email address.
const noEmail = "default"

// tidyAccount removes such an account if it is not whole: the disk may have been full, or the
// CA has forgotten it and Caddy began to make another. Caddy would take the folder's name for
// an email address, which the CA refuses, and no site would get a certificate any more.
func (c Config) tidyAccount() error {
	users := c.accounts()
	if users == "" {
		return nil
	}
	dir := filepath.Join(users, noEmail)
	for _, ext := range []string{".json", ".key"} {
		if i, err := os.Stat(filepath.Join(dir, noEmail+ext)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("edge: look at the account at the CA: %w", err)
		} else if err != nil || i.Size() == 0 {
			if err := os.RemoveAll(dir); err != nil {
				return fmt.Errorf("edge: remove what is left of an account at the CA: %w", err)
			}
			return nil
		}
	}
	return nil
}

// with returns the configuration with the control plane's settings.
func (c Config) with(s edgeapi.Settings) Config {
	c.ACMEEmail, c.Wildcards, c.Names = s.ACMEEmail, s.Wildcards, s.Names
	return c
}

// gracePeriod is how long requests in progress may take to finish when
// Caddy reloads or stops.
const gracePeriod = 10 * time.Second

// dnsTimeout is how long the name servers may take to show a record that the
// certificate authority wants to see. It goes by way of the control plane.
const dnsTimeout = 10 * time.Minute

// tls is Caddy's configuration for certificates. Sites get theirs at the
// first visit. For all names below a domain, the edge gets one beforehand, with a
// record in the domain's DNS.
func (c Config) tls() map[string]any {
	issuer := func(more map[string]any) map[string]any {
		if c.Issuer != IssuerACME {
			return map[string]any{"module": IssuerInternal}
		}
		m := map[string]any{"module": "acme", "ca": c.ACMEDirectory, "email": c.ACMEEmail}
		if c.ACMERoot != "" {
			m["trusted_roots_pem_files"] = []string{c.ACMERoot}
		}
		maps.Copy(m, more)
		return m
	}
	policies := []any{map[string]any{
		"issuers": []any{issuer(nil)}, "on_demand": true, "get_certificate": []any{map[string]any{"via": "innkeeper"}},
	}}
	out := map[string]any{}
	if len(c.Wildcards) > 0 {
		byDNS := map[string]any{"challenges": map[string]any{"dns": map[string]any{
			"provider": map[string]any{"name": "innkeeper"}, "propagation_timeout": dnsTimeout.String(),
		}}}
		policies = append([]any{map[string]any{"subjects": c.Wildcards, "issuers": []any{issuer(byDNS)}}}, policies...)
	}
	if len(c.Names) > 0 {
		policies = append([]any{map[string]any{"subjects": c.Names, "issuers": []any{issuer(nil)}}}, policies...)
	}
	if early := slices.Concat(c.Wildcards, c.Names); len(early) > 0 {
		out["certificates"] = map[string]any{"automate": early}
	}
	out["automation"] = map[string]any{
		"policies":  policies,
		"on_demand": map[string]any{"permission": map[string]any{"module": "innkeeper"}},
	}
	return out
}

// CaddyConfig returns Caddy's JSON configuration for the edge.
func CaddyConfig(c Config) ([]byte, error) {
	if err := c.check(); err != nil {
		return nil, err
	}
	listen := func(port int) []string { return []string{net.JoinHostPort(c.Bind, strconv.Itoa(port))} }
	routes := func(plain bool) []any {
		return []any{map[string]any{
			"handle": []any{
				map[string]any{"handler": "innkeeper_route", "max_hold": c.MaxHold.String(), "max_wait": c.MaxWait.String(), "plain": plain},
				map[string]any{
					"handler":           "reverse_proxy",
					"dynamic_upstreams": map[string]any{"source": "innkeeper"},
					// A backend that does not compress is close by, and the edge
					// does it (compressor).
					"transport": map[string]any{"protocol": "innkeeper", "compression": false},
				},
			},
		}}
	}
	apps := map[string]any{
		"innkeeper": map[string]any{
			"control": c.Control, "state": c.State, "settings": c.Settings, "storage": c.Storage,
			"accounts": c.accounts(), "panel": c.Panel, "panel_socket": c.PanelSocket, "panel_wait": c.PanelWait.String(),
		},
		"http": map[string]any{
			"http_port":    c.HTTPPort,
			"https_port":   c.HTTPSPort,
			"grace_period": gracePeriod.String(),
			"servers": map[string]any{
				"edge": map[string]any{
					"listen":                  listen(c.HTTPSPort),
					"routes":                  routes(false),
					"tls_connection_policies": []any{map[string]any{}},
					// The other server does that.
					"automatic_https": map[string]any{"disable_redirects": true},
				},
				// It answers challenges for certificates, too, before anything else.
				"plain": map[string]any{"listen": listen(c.HTTPPort), "routes": routes(true)},
			},
		},
		"tls": c.tls(),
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
	if err := c.tidyAccount(); err != nil {
		slog.Warn("certificates may fail", "error", err)
	}
	b, err := CaddyConfig(c)
	if err != nil {
		return err
	}
	if err := caddy.Load(b, true); err != nil {
		return fmt.Errorf("edge: start: %w", err)
	}
	sh.markReady()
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
		slog.Info("edge settings changed")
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
