// SPDX-License-Identifier: AGPL-3.0-only

// Command innkeeper-edge is Innkeeper's edge (ADR-0006): it terminates TLS
// for the sites on the server and routes each request to its backend. The
// agent gives it its routing table through a local socket.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/yacineoualid/innkeeper/internal/edge"
	"github.com/yacineoualid/innkeeper/internal/version"
)

func main() {
	c := edge.Defaults()
	flags := flag.NewFlagSet("innkeeper-edge", flag.ExitOnError)
	flags.StringVar(&c.Bind, "bind", c.Bind, "address to listen on; empty for every address")
	flags.IntVar(&c.HTTPPort, "http-port", c.HTTPPort, "port for ACME challenges and redirects to HTTPS")
	flags.IntVar(&c.HTTPSPort, "https-port", c.HTTPSPort, "port for HTTPS")
	flags.StringVar(&c.Control, "control", c.Control, "the control API's Unix socket")
	flags.StringVar(&c.State, "state", c.State, "file that keeps the routing table")
	flags.StringVar(&c.Settings, "settings", c.Settings, "file that keeps the settings from the control plane")
	flags.StringVar(&c.Storage, "storage", c.Storage, "directory for certificates and ACME accounts")
	flags.StringVar(&c.Issuer, "issuer", c.Issuer, `"acme", or "internal" for Caddy's own CA (tests)`)
	flags.StringVar(&c.ACMEDirectory, "acme-directory", envOr("INNKEEPER_EDGE_ACME_DIRECTORY", c.ACMEDirectory), "the ACME CA's directory URL (INNKEEPER_EDGE_ACME_DIRECTORY)")
	flags.StringVar(&c.ACMEEmail, "acme-email", os.Getenv("INNKEEPER_EDGE_ACME_EMAIL"), "the ACME account's contact email, until the control plane gives one (INNKEEPER_EDGE_ACME_EMAIL)")
	flags.StringVar(&c.ACMERoot, "acme-root", os.Getenv("INNKEEPER_EDGE_ACME_ROOT"), "PEM file of the CA that signs the ACME server's certificate, for test CAs (INNKEEPER_EDGE_ACME_ROOT)")
	flags.StringVar(&c.Panel, "panel", os.Getenv("INNKEEPER_EDGE_PANEL"), "host under which this edge serves the panel, such as panel.example.com (INNKEEPER_EDGE_PANEL)")
	flags.StringVar(&c.PanelSocket, "panel-socket", c.PanelSocket, "the control plane's Unix socket for the edge")
	flags.DurationVar(&c.MaxHold, "max-hold", c.MaxHold, "longest wait for a held site")
	flags.StringVar(&c.LogLevel, "log-level", c.LogLevel, "log level: DEBUG, INFO, WARN or ERROR")
	showVersion := flags.Bool("version", false, "print the version and exit")
	_ = flags.Parse(os.Args[1:])
	if *showVersion {
		fmt.Println("innkeeper-edge", version.Version)
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := edge.Run(ctx, c)
	stop()
	if err != nil {
		fmt.Fprintf(os.Stderr, "innkeeper-edge: %v\n", err)
		os.Exit(1)
	}
}

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}
