// SPDX-License-Identifier: AGPL-3.0-only

// Command innkeeper-core is the Innkeeper control plane. It serves the API
// and the web app.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/yacineoualid/innkeeper/internal/core"
	"github.com/yacineoualid/innkeeper/internal/logging"
	"github.com/yacineoualid/innkeeper/internal/version"
	"github.com/yacineoualid/innkeeper/web"
)

func main() { os.Exit(run(os.Args[1:])) }

func run(args []string) int {
	fs := flag.NewFlagSet("innkeeper-core", flag.ContinueOnError)
	listen := fs.String("listen", core.DefaultListen, "address of the web UI and API listener")
	tlsCert := fs.String("tls-cert", "", "TLS certificate file (required off loopback)")
	tlsKey := fs.String("tls-key", "", "TLS private key file")
	logLevel := fs.String("log-level", "info", "log level: debug, info, warn or error")
	logFormat := fs.String("log-format", "text", "log format: text or json")
	showVersion := fs.Bool("version", false, "print the version and exit")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *showVersion {
		fmt.Println("innkeeper-core", version.Get())
		return 0
	}

	log, err := logging.New(os.Stderr, *logLevel, *logFormat)
	if err != nil {
		fmt.Fprintln(os.Stderr, "innkeeper-core:", err)
		return 2
	}
	assets, _ := web.Assets()
	srv, err := core.New(core.Config{
		Listen:      *listen,
		TLSCertFile: *tlsCert,
		TLSKeyFile:  *tlsKey,
		WebAssets:   assets,
	}, log)
	if err != nil {
		log.Error("invalid configuration", "error", err)
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Info("starting innkeeper-core", "version", version.Get().String())
	if err := srv.Run(ctx); err != nil {
		log.Error("control plane stopped", "error", err)
		return 1
	}
	return 0
}
