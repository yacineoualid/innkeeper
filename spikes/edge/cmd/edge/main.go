// SPDX-License-Identifier: AGPL-3.0-only

// Command edge is the edge spike's server (see ../../README.md): Caddy, as a
// library, with the Innkeeper modules of package edge, on-demand TLS from an
// ACME server and a reverse proxy to each site's backend.
package main

import (
	"encoding/json"
	"flag"
	"log"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/caddyserver/caddy/v2"
	_ "github.com/caddyserver/caddy/v2/modules/caddyhttp/reverseproxy"
	_ "github.com/caddyserver/caddy/v2/modules/caddyhttp/standard"
	_ "github.com/caddyserver/caddy/v2/modules/caddytls"
	_ "github.com/caddyserver/caddy/v2/modules/filestorage"
	"github.com/caddyserver/certmagic"

	"github.com/yacineoualid/innkeeper/spikes/edge/edge"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:8443", "HTTPS address")
	control := flag.String("control", "127.0.0.1:2020", "control API address")
	acmeDir := flag.String("acme", "https://127.0.0.1:14000/dir", "ACME directory URL")
	acmeEmail := flag.String("acme-email", "", "ACME account email; without one, CertMagic races when it registers the account (see README.md)")
	acmeRoot := flag.String("acme-root", "", "PEM file of the CA that signs the ACME server's own certificate")
	storage := flag.String("storage", "", "directory for certificates and ACME accounts")
	routes := flag.String("routes", "", "JSON file with the initial routes")
	maxHold := flag.Duration("max-hold", 5*time.Second, "longest wait for a held site")
	rate := flag.Int("acme-rate", 0, "ACME orders allowed per 10 seconds (0: CertMagic's default, 10)")
	flag.Parse()

	if *rate > 0 {
		certmagic.RateLimitEvents = *rate
	}
	var initial []edge.Route
	if *routes != "" {
		b, err := os.ReadFile(*routes)
		if err != nil {
			log.Fatal(err)
		}
		if err := json.Unmarshal(b, &initial); err != nil {
			log.Fatal(err)
		}
	}

	issuer := map[string]any{
		"module":     "acme",
		"ca":         *acmeDir,
		"challenges": map[string]any{"http": map[string]any{"disabled": true}},
	}
	if *acmeEmail != "" {
		issuer["email"] = *acmeEmail
	}
	if *acmeRoot != "" {
		issuer["trusted_roots_pem_files"] = []string{*acmeRoot}
	}
	cfg := map[string]any{
		"admin":   map[string]any{"disabled": true},
		"logging": map[string]any{"logs": map[string]any{"default": map[string]any{"level": "WARN"}}},
		"storage": map[string]any{"module": "file_system", "root": *storage},
		"apps": map[string]any{
			"innkeeper": map[string]any{"control": *control, "routes": initial},
			"http": map[string]any{
				"https_port": port(*listen),
				"servers": map[string]any{
					"edge": map[string]any{
						"listen": []string{*listen},
						// HTTP/1.1 and HTTP/2 only: the load tool speaks HTTP/1.1.
						"protocols": []string{"h1", "h2"},
						"routes": []any{map[string]any{
							"handle": []any{
								map[string]any{"handler": "innkeeper_route", "max_hold": maxHold.String()},
								map[string]any{
									"handler":           "reverse_proxy",
									"dynamic_upstreams": map[string]any{"source": "innkeeper"},
								},
							},
						}},
						"tls_connection_policies": []any{map[string]any{}},
						"automatic_https":         map[string]any{"disable_redirects": true},
					},
				},
			},
			"tls": map[string]any{
				"automation": map[string]any{
					"policies":  []any{map[string]any{"issuers": []any{issuer}, "on_demand": true}},
					"on_demand": map[string]any{"permission": map[string]any{"module": "innkeeper"}},
				},
			},
		},
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		log.Fatal(err)
	}
	if err := caddy.Load(b, true); err != nil {
		log.Fatal(err)
	}
	log.Printf("edge: %s, control %s, %d routes", *listen, *control, len(initial))

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	_ = caddy.Stop()
}

func port(addr string) int {
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		log.Fatal(err)
	}
	n, err := strconv.Atoi(p)
	if err != nil {
		log.Fatal(err)
	}
	return n
}
