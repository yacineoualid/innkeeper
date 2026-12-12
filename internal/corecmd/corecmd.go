// SPDX-License-Identifier: AGPL-3.0-only

// Package corecmd is the command line of innkeeper-core: it reads the
// configuration, prepares the database and starts the control plane.
package corecmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"connectrpc.com/connect/v2"

	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/core"
	"github.com/yacineoualid/innkeeper/internal/identity"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/logging"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/version"
	"github.com/yacineoualid/innkeeper/web"
)

// DefaultEnvFile holds settings for the packaged service. Its variables
// apply when they are not set in the environment, so `innkeeper-core
// setup-url` sees the same settings as the service.
const DefaultEnvFile = "/etc/innkeeper/core.env"

const usage = `innkeeper-core is the Innkeeper control plane.

Usage:
  innkeeper-core [flags]             Serve the API and the web app
  innkeeper-core setup-url [flags]   Print a new setup URL for the first administrator
  innkeeper-core recovery-url --email ADDRESS [flags]
                                     Print a one-time link that lets the account add a new
                                     passkey, valid for one hour

Settings come from flags, then environment variables, then the file %s.

Flags:
`

// options are the settings shared by every subcommand.
type options struct {
	envFile      string
	databaseURL  string
	publicURL    string
	extraOrigins string
	listen       string
	tlsCert      string
	tlsKey       string
	logLevel     string
	logFormat    string
	showVersion  bool
	email        string // recovery-url only
}

// Run runs innkeeper-core with args and returns the exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	sub := "serve"
	if len(args) > 0 && (args[0] == "setup-url" || args[0] == "recovery-url") {
		sub, args = args[0], args[1:]
	}

	// The environment file may set the defaults of the other flags, so it
	// is read before they are defined.
	envFile := DefaultEnvFile
	for i, a := range args {
		if v, ok := strings.CutPrefix(a, "--env-file="); ok {
			envFile = v
		} else if (a == "--env-file" || a == "-env-file") && i+1 < len(args) {
			envFile = args[i+1]
		}
	}
	env, err := readEnv(envFile)
	if err != nil {
		fmt.Fprintln(stderr, "innkeeper-core:", err)
		return 2
	}

	var o options
	fs := flag.NewFlagSet("innkeeper-core", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintf(stderr, usage, DefaultEnvFile)
		fs.PrintDefaults()
	}
	fs.StringVar(&o.envFile, "env-file", envFile, "file of KEY=value settings; ignored if missing")
	fs.StringVar(&o.databaseURL, "database-url", env.get("INNKEEPER_DATABASE_URL", store.DefaultURL), "PostgreSQL URL (INNKEEPER_DATABASE_URL)")
	fs.StringVar(&o.publicURL, "public-url", env.get("INNKEEPER_PUBLIC_URL", ""),
		"address people use to reach the panel, such as https://panel.example.com; defaults to http://localhost:<port> without TLS (INNKEEPER_PUBLIC_URL)")
	fs.StringVar(&o.extraOrigins, "extra-origins", env.get("INNKEEPER_EXTRA_ORIGINS", ""),
		"comma-separated extra origins allowed to use passkeys, such as a development server (INNKEEPER_EXTRA_ORIGINS)")
	fs.StringVar(&o.listen, "listen", env.get("INNKEEPER_LISTEN", core.DefaultListen), "address of the web UI and API listener (INNKEEPER_LISTEN)")
	fs.StringVar(&o.tlsCert, "tls-cert", env.get("INNKEEPER_TLS_CERT", ""), "TLS certificate file, required off loopback (INNKEEPER_TLS_CERT)")
	fs.StringVar(&o.tlsKey, "tls-key", env.get("INNKEEPER_TLS_KEY", ""), "TLS private key file (INNKEEPER_TLS_KEY)")
	fs.StringVar(&o.logLevel, "log-level", env.get("INNKEEPER_LOG_LEVEL", "info"), "log level: debug, info, warn or error")
	fs.StringVar(&o.logFormat, "log-format", env.get("INNKEEPER_LOG_FORMAT", "text"), "log format: text or json")
	fs.BoolVar(&o.showVersion, "version", false, "print the version and exit")
	if sub == "recovery-url" {
		fs.StringVar(&o.email, "email", "", "recovery-url: email address of the account to recover")
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "innkeeper-core: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	if o.showVersion {
		fmt.Fprintln(stdout, "innkeeper-core", version.Get())
		return 0
	}
	if sub == "recovery-url" && strings.TrimSpace(o.email) == "" {
		fmt.Fprintln(stderr, "innkeeper-core: recovery-url needs --email")
		return 2
	}
	if o.publicURL == "" {
		if o.tlsCert != "" {
			fmt.Fprintln(stderr, "innkeeper-core: set --public-url when TLS is on")
			return 2
		}
		_, port, err := net.SplitHostPort(o.listen)
		if err != nil {
			fmt.Fprintf(stderr, "innkeeper-core: invalid listen address %q\n", o.listen)
			return 2
		}
		o.publicURL = "http://localhost:" + port
	}

	log, err := logging.New(stderr, o.logLevel, o.logFormat)
	if err != nil {
		fmt.Fprintln(stderr, "innkeeper-core:", err)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch sub {
	case "setup-url":
		return setupURL(ctx, o, log, stdout)
	case "recovery-url":
		return recoveryURL(ctx, o, log, stdout)
	}
	return serve(ctx, o, log)
}

// openIdentity connects to the database, applies migrations and builds the
// identity service.
func openIdentity(ctx context.Context, o options, log *slog.Logger) (*store.Store, *identity.Service, error) {
	connectCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	st, err := store.Open(connectCtx, o.databaseURL)
	if err != nil {
		return nil, nil, err
	}
	if err := st.Migrate(ctx, log); err != nil {
		st.Close()
		return nil, nil, err
	}
	var origins []string
	for origin := range strings.SplitSeq(o.extraOrigins, ",") {
		if origin = strings.TrimSpace(origin); origin != "" {
			origins = append(origins, origin)
		}
	}
	svc, err := identity.New(st, identity.Config{PublicURL: o.publicURL, ExtraOrigins: origins}, log)
	if err != nil {
		st.Close()
		return nil, nil, err
	}
	return st, svc, nil
}

func serve(ctx context.Context, o options, log *slog.Logger) int {
	log.Info("starting innkeeper-core", "version", version.Get().String())
	st, svc, err := openIdentity(ctx, o, log)
	if err != nil {
		log.Error("cannot start", "error", err)
		return 1
	}
	defer st.Close()

	runner, err := jobs.New(st, jobs.Config{}, log)
	if err != nil {
		log.Error("cannot start", "error", err)
		return 1
	}

	assets, _ := web.Assets()
	srv, err := core.New(core.Config{
		Listen:        o.listen,
		TLSCertFile:   o.tlsCert,
		TLSKeyFile:    o.tlsKey,
		WebAssets:     assets,
		Authenticator: svc,
		Register: func(server *connect.Server) {
			svc.Register(server)
			audit.NewService(st, log).Register(server)
			jobs.NewService(runner, log).Register(server)
		},
	}, log)
	if err != nil {
		log.Error("invalid configuration", "error", err)
		return 2
	}

	switch u, err := svc.IssueSetupToken(ctx); {
	case errors.Is(err, identity.ErrSetupComplete):
	case err != nil:
		log.Error("cannot create a setup token", "error", err)
		return 1
	default:
		log.Warn("no administrator yet: open the setup URL to create one; it is valid for 24 hours, and "+
			"`innkeeper-core setup-url` prints a new one", "setup_url", u)
	}

	if err := runner.Start(ctx); err != nil {
		log.Error("cannot start", "error", err)
		return 1
	}
	code := 0
	if err := srv.Run(ctx); err != nil {
		log.Error("control plane stopped", "error", err)
		code = 1
	}
	if err := runner.Stop(ctx); err != nil {
		log.Error("job runner stopped", "error", err)
		code = 1
	}
	return code
}

func setupURL(ctx context.Context, o options, log *slog.Logger, stdout io.Writer) int {
	st, svc, err := openIdentity(ctx, o, log)
	if err != nil {
		log.Error("cannot create a setup URL", "error", err)
		return 1
	}
	defer st.Close()
	u, err := svc.IssueSetupToken(ctx)
	if err != nil {
		log.Error("cannot create a setup URL", "error", err)
		return 1
	}
	fmt.Fprintln(stdout, u)
	return 0
}

func recoveryURL(ctx context.Context, o options, log *slog.Logger, stdout io.Writer) int {
	st, svc, err := openIdentity(ctx, o, log)
	if err != nil {
		log.Error("cannot create a recovery link", "error", err)
		return 1
	}
	defer st.Close()
	u, err := svc.IssueRecoveryURL(ctx, strings.TrimSpace(o.email))
	if err != nil {
		log.Error("cannot create a recovery link", "email", o.email, "error", err)
		return 1
	}
	fmt.Fprintln(stdout, u)
	return 0
}
