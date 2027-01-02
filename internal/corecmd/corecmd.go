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
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	catalogfiles "github.com/yacineoualid/innkeeper/catalog"
	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	customerv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/customer/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
	"github.com/yacineoualid/innkeeper/internal/access"
	"github.com/yacineoualid/innkeeper/internal/advice"
	"github.com/yacineoualid/innkeeper/internal/ai"
	"github.com/yacineoualid/innkeeper/internal/answers"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/backups"
	"github.com/yacineoualid/innkeeper/internal/billing"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/core"
	"github.com/yacineoualid/innkeeper/internal/customers"
	"github.com/yacineoualid/innkeeper/internal/domains"
	"github.com/yacineoualid/innkeeper/internal/download"
	"github.com/yacineoualid/innkeeper/internal/edges"
	"github.com/yacineoualid/innkeeper/internal/elsewhere"
	"github.com/yacineoualid/innkeeper/internal/find"
	"github.com/yacineoualid/innkeeper/internal/firewall"
	"github.com/yacineoualid/innkeeper/internal/guard"
	"github.com/yacineoualid/innkeeper/internal/holes/keeper"
	"github.com/yacineoualid/innkeeper/internal/hooks"
	"github.com/yacineoualid/innkeeper/internal/hosting"
	"github.com/yacineoualid/innkeeper/internal/hosting/catalog"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/identity"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/lately"
	"github.com/yacineoualid/innkeeper/internal/leaving"
	"github.com/yacineoualid/innkeeper/internal/logging"
	"github.com/yacineoualid/innkeeper/internal/monitor"
	"github.com/yacineoualid/innkeeper/internal/moves"
	"github.com/yacineoualid/innkeeper/internal/needs"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/notices"
	"github.com/yacineoualid/innkeeper/internal/oldbilling"
	"github.com/yacineoualid/innkeeper/internal/pay"
	"github.com/yacineoualid/innkeeper/internal/pay/stripe"
	"github.com/yacineoualid/innkeeper/internal/programs"
	"github.com/yacineoualid/innkeeper/internal/quota"
	"github.com/yacineoualid/innkeeper/internal/reports"
	"github.com/yacineoualid/innkeeper/internal/resellers"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/shop"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/support"
	"github.com/yacineoualid/innkeeper/internal/tax/ecb"
	"github.com/yacineoualid/innkeeper/internal/tax/vies"
	"github.com/yacineoualid/innkeeper/internal/updater/state"
	"github.com/yacineoualid/innkeeper/internal/updates"
	"github.com/yacineoualid/innkeeper/internal/version"
	"github.com/yacineoualid/innkeeper/internal/viruses"
	"github.com/yacineoualid/innkeeper/web"
)

// DefaultEnvFile holds settings for the packaged service. Its variables
// apply when they are not set in the environment, so `innkeeper-core
// setup-url` sees the same settings as the service.
const DefaultEnvFile = "/etc/innkeeper/core.env"

// DefaultKeyFile is where the packaged service keeps its key-encryption
// key (ADR-0012).
const DefaultKeyFile = "/var/lib/innkeeper/core/kek"

const usage = `innkeeper-core is the Innkeeper control plane.

Usage:
  innkeeper-core [flags]             Serve the API and the web app
  innkeeper-core setup-url [flags]   Print a new setup URL for the first administrator
  innkeeper-core recovery-url --email ADDRESS|--owner [flags]
                                     Print a one-time link that lets the account, or the
                                     installation's first owner, add a new passkey, valid
                                     for one hour
  innkeeper-core join-token --roles ROLE,...|all [flags]
                                     Print a token that adds a server to the installation,
                                     valid for one hour: run "innkeeperd join TOKEN" on it
  innkeeper-core setup-answers --file FILE [--s3-secret-file FILE] [--ai-key-file FILE]
                               [--smtp-password-file FILE] [flags]
                                     Store the setup wizard's answers from a YAML file
                                     ("-" for standard input)
  innkeeper-core recovery-kit [flags]
                                     Print the recovery kit, which opens the backups when the
                                     server is lost: keep it elsewhere
  innkeeper-core backup-access --project NAME [flags]
                                     Print what restic needs to open a project's backups,
                                     with their password
  innkeeper-core guard unban ADDRESS [flags]
                                     Let an address in again that was banned after failed
                                     sign-ins
  innkeeper-core restore --kit FILE [--repository PLACE] [--s3-secret-file FILE] [flags]
                                     Put Innkeeper back from its own backup, as root: on a new
                                     server, with all its projects, or on the same one if its
                                     database is lost
  innkeeper-core load-copy --file FILE [flags]
                                     Put the database back into the state of a copy from before
                                     an update or a restore, while the control plane is stopped

Settings come from flags, then environment variables, then the file %s.

Flags:
`

// options are the settings shared by every subcommand.
type options struct {
	envFile                     string
	databaseURL                 string
	publicURL                   string
	extraOrigins                string
	listen                      string
	tlsCert                     string
	tlsKey                      string
	logLevel                    string
	logFormat                   string
	keyFile                     string
	agentListen                 string
	agentAddress                string
	withoutCopy                 bool
	releasesURL                 string
	viesURL                     string
	ecbURL                      string
	stripeURL                   string
	openproviderURL, opensrsURL string
	showVersion                 bool
	edgeSocket                  string
	email                       string // recovery-url only
	owner                       bool   // recovery-url only
	roles                       string // join-token only
	answersFile                 string // setup-answers only
	s3SecretFile                string // setup-answers only
	aiKeyFile                   string // setup-answers only
	smtpFile                    string // setup-answers only
	project                     string // backup-access only
	copyFile                    string // load-copy only
	restore                     restoreOptions
}

// Run runs innkeeper-core with args and returns the exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) >= 2 && args[0] == oldbilling.ReadCommand {
		// The control plane starts this for itself. It has no settings, and no database.
		return oldbilling.ReadHere(args[1], slices.Contains(args[2:], oldbilling.WithBills), stdout, stderr)
	}
	sub := "serve"
	if len(args) > 0 && slices.Contains([]string{"setup-url", "recovery-url", "join-token", "setup-answers", "backup-access", "recovery-kit", "guard", "restore", restoreStep, loadCopyCommand}, args[0]) {
		sub, args = args[0], args[1:]
	}
	var unban string
	if sub == "guard" {
		if len(args) < 2 || args[0] != "unban" || strings.HasPrefix(args[1], "-") {
			fmt.Fprintln(stderr, "innkeeper-core: guard needs unban and an address, such as guard unban 192.0.2.7")
			return 2
		}
		unban, args = args[1], args[2:]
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
	fs.StringVar(&o.edgeSocket, "edge-socket", env.get("INNKEEPER_EDGE_SOCKET", edgeSocket()),
		"Unix socket where the edge hands over the panel's requests; empty for none (INNKEEPER_EDGE_SOCKET)")
	fs.StringVar(&o.keyFile, "key-file", env.get("INNKEEPER_KEY_FILE", DefaultKeyFile),
		"key-encryption key that seals the internal CA's key; made at the first start, back it up (INNKEEPER_KEY_FILE)")
	fs.StringVar(&o.agentListen, "agent-listen", env.get("INNKEEPER_AGENT_LISTEN", nodes.DefaultAgentListen),
		"address of the listener that servers' agents connect to (INNKEEPER_AGENT_LISTEN)")
	fs.StringVar(&o.agentAddress, "agent-address", env.get("INNKEEPER_AGENT_ADDRESS", ""),
		"host:port that servers dial to reach the agent listener; defaults to the public URL's host on port "+
			nodes.DefaultAgentPort+" (INNKEEPER_AGENT_ADDRESS)")
	fs.BoolVar(&o.withoutCopy, "migrate-without-copy", env.get("INNKEEPER_MIGRATE_WITHOUT_COPY", "") == "yes",
		"update the database's tables even if it cannot be copied first (INNKEEPER_MIGRATE_WITHOUT_COPY=yes)")
	fs.StringVar(&o.releasesURL, "releases-url", env.get("INNKEEPER_RELEASES_URL", ""),
		"where to look for newer releases instead of GitHub: a mirror with the list at URL/releases, the files at URL/download/TAG and the list of known holes in URL/lists (INNKEEPER_RELEASES_URL)")
	fs.StringVar(&o.viesURL, "vies-url", env.get("INNKEEPER_VIES_URL", ""),
		"where to ask whether a VAT number is good, instead of the European Commission's VIES (INNKEEPER_VIES_URL)")
	fs.StringVar(&o.ecbURL, "ecb-url", env.get("INNKEEPER_ECB_URL", ""),
		"where the rates of exchange of the last 90 days are, instead of the European Central Bank (INNKEEPER_ECB_URL)")
	fs.StringVar(&o.stripeURL, "stripe-url", env.get("INNKEEPER_STRIPE_URL", ""),
		"where to ask instead of Stripe, for tests; the page for paying loads its script from there, too (INNKEEPER_STRIPE_URL)")
	fs.StringVar(&o.openproviderURL, "openprovider-url", env.get("INNKEEPER_OPENPROVIDER_URL", ""),
		"where to ask instead of the registrar Openprovider, for tests (INNKEEPER_OPENPROVIDER_URL)")
	fs.StringVar(&o.opensrsURL, "opensrs-url", env.get("INNKEEPER_OPENSRS_URL", ""),
		"where to ask instead of the registrar OpenSRS, for tests (INNKEEPER_OPENSRS_URL)")
	fs.StringVar(&o.logLevel, "log-level", env.get("INNKEEPER_LOG_LEVEL", "info"), "log level: debug, info, warn or error")
	fs.StringVar(&o.logFormat, "log-format", env.get("INNKEEPER_LOG_FORMAT", "text"), "log format: text or json")
	fs.BoolVar(&o.showVersion, "version", false, "print the version and exit")
	if sub == "recovery-url" {
		fs.StringVar(&o.email, "email", "", "recovery-url: email address of the account to recover")
		fs.BoolVar(&o.owner, "owner", false, "recovery-url: the account of who has been an owner the longest")
	}
	if sub == "join-token" {
		fs.StringVar(&o.roles, "roles", "", "join-token: comma-separated roles of the new server, or all: "+strings.Join(nodes.RoleIDs(), ", "))
	}
	if sub == "setup-answers" {
		fs.StringVar(&o.answersFile, "file", "", "setup-answers: YAML file of answers, or - for standard input")
		fs.StringVar(&o.s3SecretFile, "s3-secret-file", "", "setup-answers: file holding the S3 secret key")
		fs.StringVar(&o.aiKeyFile, "ai-key-file", "", "setup-answers: file holding the AI provider's key")
		fs.StringVar(&o.smtpFile, "smtp-password-file", "", "setup-answers: file holding the email relay's password")
	}
	if sub == "backup-access" {
		fs.StringVar(&o.project, "project", "", "backup-access: name of the project")
	}
	if sub == loadCopyCommand {
		fs.StringVar(&o.copyFile, "file", "", "load-copy: the copy, such as one in /var/lib/innkeeper/core/copies")
	}
	if sub == "restore" {
		o.restore.flags(fs)
	}
	if sub == restoreStep {
		fs.BoolVar(&o.restore.follow, "follow", false, "say how the projects come back")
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
	if sub == "recovery-url" && (strings.TrimSpace(o.email) == "") != o.owner {
		fmt.Fprintln(stderr, "innkeeper-core: recovery-url needs --email or --owner")
		return 2
	}
	if sub == "join-token" && strings.TrimSpace(o.roles) == "" {
		fmt.Fprintln(stderr, "innkeeper-core: join-token needs --roles, such as --roles web or --roles web,database")
		return 2
	}
	if sub == "setup-answers" && o.answersFile == "" {
		fmt.Fprintln(stderr, "innkeeper-core: setup-answers needs --file, such as --file setup.yaml")
		return 2
	}
	if sub == "backup-access" && strings.TrimSpace(o.project) == "" {
		fmt.Fprintln(stderr, "innkeeper-core: backup-access needs --project, such as --project alice")
		return 2
	}
	if sub == loadCopyCommand && o.copyFile == "" {
		fmt.Fprintln(stderr, "innkeeper-core: load-copy needs --file, such as --file /var/lib/innkeeper/core/copies/before-update-….dump")
		return 2
	}
	// A restore does not serve the panel, whose settings may be what is damaged.
	restores := sub == "restore" || sub == restoreStep || sub == loadCopyCommand
	if o.publicURL == "" {
		if o.tlsCert != "" && !restores {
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
	if o.agentAddress == "" {
		u, err := url.Parse(o.publicURL)
		if err != nil {
			fmt.Fprintf(stderr, "innkeeper-core: invalid public URL %q\n", o.publicURL)
			return 2
		}
		o.agentAddress = nodes.DefaultAgentAddress(u.Hostname())
	}
	if _, _, err := net.SplitHostPort(o.agentAddress); err != nil {
		fmt.Fprintf(stderr, "innkeeper-core: invalid agent address %q: use host:port\n", o.agentAddress)
		return 2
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
	case "join-token":
		return joinToken(ctx, o, log, stdout)
	case "setup-answers":
		return setupAnswers(ctx, o, log, os.Stdin, stdout)
	case "guard":
		return guardUnban(ctx, o, unban, log, stdout)
	case "backup-access":
		return backupAccess(ctx, o, log, stdout)
	case "recovery-kit":
		return recoveryKit(ctx, o, log, stdout)
	case "restore":
		return restore(ctx, o, stdout, stderr)
	case restoreStep:
		return restoreDatabase(ctx, o, log, os.Stdin, stdout)
	case loadCopyCommand:
		return loadCopy(ctx, o, stdout, stderr)
	}
	return serve(ctx, o, log)
}

// edgeUser is the user that the edge's package makes and runs it as.
const edgeUser = "innkeeper-edge"

// edgeSocket is the edge's socket in the folder that systemd makes for it;
// without systemd there is none.
func edgeSocket() string {
	if d := os.Getenv("RUNTIME_DIRECTORY"); d != "" {
		return filepath.Join(d, "edge.sock")
	}
	return ""
}

// panelHost is the host name of the panel's address; empty for localhost and
// for an IP address, which are no names.
func panelHost(publicURL string) string {
	u, err := url.Parse(publicURL)
	if err != nil {
		return ""
	}
	h, err := site.CleanHost(u.Hostname())
	if err != nil {
		return ""
	}
	return h
}

// stateDir is the control plane's own folder: systemd's, or where its key is.
func stateDir(o options) string {
	if d := os.Getenv("STATE_DIRECTORY"); d != "" {
		return d
	}
	return filepath.Dir(o.keyFile)
}

// newerDatabase is what to do about a database of a newer version.
const newerDatabase = "nothing was changed. Install the newer version again, or put back the copy of the database from before its update: " +
	"https://github.com/yacineoualid/innkeeper/blob/main/docs/admin/recovery.md#a-copy-before-each-update"

// openStore connects to the database and applies migrations, after it copied
// what they are about to change.
func openStore(ctx context.Context, o options, log *slog.Logger) (*store.Store, error) {
	connectCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	st, err := store.Open(connectCtx, o.databaseURL)
	if err != nil {
		return nil, err
	}
	if err := st.CopyBeforeMigrate(ctx, o.databaseURL, filepath.Join(stateDir(o), "copies"), time.Now(), log); err != nil {
		if errors.Is(err, store.ErrNewer) {
			st.Close()
			return nil, fmt.Errorf("%w: %s", err, newerDatabase)
		}
		if !o.withoutCopy {
			st.Close()
			return nil, fmt.Errorf("this version changes the database, which could not be copied before that: %w. "+
				"To go on without a copy, start it once with INNKEEPER_MIGRATE_WITHOUT_COPY=yes", err)
		}
		log.Warn("the database is changed without a copy of it", "error", err)
	}
	if err := st.Migrate(ctx, log); err != nil {
		st.Close()
		return nil, err
	}
	return st, nil
}

// openIdentity connects to the database, applies migrations and builds the
// identity service.
func openIdentity(ctx context.Context, o options, log *slog.Logger) (*store.Store, *identity.Service, error) {
	st, err := openStore(ctx, o, log)
	if err != nil {
		return nil, nil, err
	}
	var origins []string
	for origin := range strings.SplitSeq(o.extraOrigins, ",") {
		if origin = strings.TrimSpace(origin); origin != "" {
			origins = append(origins, origin)
		}
	}
	svc, err := identity.New(st, identity.Config{PublicURL: o.publicURL, Brands: brands.NewBook(st, o.publicURL, log), ExtraOrigins: origins}, log)
	if err != nil {
		st.Close()
		return nil, nil, err
	}
	return st, svc, nil
}

// services are the control plane's: serve runs them, and restoreDatabase uses
// what they know of a database that was put back.
type services struct {
	ai      *ai.Service
	inside  *core.Inside
	advice  *advice.Service
	needs   *needs.Service
	lately  *lately.Service
	find    *find.Service
	sales   *sales.Service
	billing *billing.Service
	reports *reports.Service
	support *support.Service
	answers *answers.Service
	domains *domains.Service
	leaving *leaving.Service
	// programs are those of others (ADR-0057).
	programs *programs.Service
	// elsewhere is for those that sell what runs here (ADR-0065).
	elsewhere *elsewhere.Service
	hooks     *hooks.Service
	// oldBilling reads databases of other billing programs (ADR-0070).
	oldBilling *oldbilling.Service
	shop       *shop.Service
	jobs       *jobs.Runner
	nodes      *nodes.Service
	hosting    *hosting.Service
	backups    *backups.Service
	moves      *moves.Service
	setup      *setup.Service
	monitor    *monitor.Service

	firewall  *firewall.Service
	quota     *quota.Service
	updates   *updates.Service
	holes     *keeper.Keeper
	guard     *guard.Service
	access    *access.Service
	customers *customers.Service
	brands    *brands.Service
	resellers *resellers.Service
	backIn    *identity.BackIn
	notices   *notices.Service
}

// register adds the services that are not about signing in to the API's server.
func (s *services) register(server *connect.Server, st *store.Store, log *slog.Logger) {
	audit.NewService(st, log).Register(server)
	jobs.NewService(s.jobs, log).Register(server)
	s.nodes.RegisterConsole(server)
	s.hosting.Register(server)
	s.backups.Register(server)
	s.moves.Register(server)
	s.monitor.Register(server)
	s.firewall.Register(server)
	s.quota.Register(server)
	s.guard.Register(server)
	s.updates.Register(server)
	s.customers.Register(server)
	s.brands.Register(server)
	s.resellers.Register(server)
	s.notices.Register(server)
	s.advice.Register(server)
	s.needs.Register(server)
	s.lately.Register(server)
	s.find.Register(server)
	s.sales.Register(server)
	s.billing.Register(server)
	s.reports.Register(server)
	s.support.Register(server)
	s.answers.Register(server)
	s.domains.Register(server)
	s.leaving.Register(server)
	s.shop.Register(server)
	s.ai.Register(server)
	s.programs.Register(server)
	s.elsewhere.Register(server)
	s.hooks.Register(server)
	s.oldBilling.Register(server)
}

// routes are the services' plain HTTP handlers, such as for downloads.
func (s *services) routes() map[string]http.Handler {
	routes := s.hosting.Routes()
	maps.Copy(routes, s.backups.Routes())
	maps.Copy(routes, s.answers.Routes())
	maps.Copy(routes, s.brands.Routes())
	return routes
}

func newServices(ctx context.Context, o options, st *store.Store, book *brands.Book, keyring *secrets.Keyring, log *slog.Logger) (*services, error) {
	runner, err := jobs.New(st, jobs.Config{}, log)
	if err != nil {
		return nil, err
	}
	nodeSvc, err := nodes.New(ctx, st, keyring, nodes.Config{AgentAddress: o.agentAddress}, log)
	if err != nil {
		return nil, err
	}
	apps, err := catalog.Load(ctx, catalogfiles.Files)
	if err != nil {
		return nil, err
	}
	var backupSvc *backups.Service
	accessSvc := access.New(st, nil)
	noticeSvc := notices.New(st, notices.Config{Keyring: keyring, Events: runner, PublicURL: o.publicURL, Brands: book, Host: reports.HostFor}, log)
	var hostingSvc *hosting.Service
	_, _, lists := releasesAt(o.releasesURL)
	knownHoles := keeper.New(st, keeper.Config{Address: lists, Dir: stateDir(o), Changed: func() { hostingSvc.HolesChanged() }}, log)
	hostingSvc = hosting.New(st, nodeSvc, runner, hosting.Config{
		Holes:   knownHoles.List,
		Access:  accessSvc,
		Keyring: keyring, Catalog: apps, BackedUp: backups.HasPlace, WakeBackups: func() { backupSvc.Wake() },
		BackUpStopped: func(ctx context.Context, q *db.Queries, project uuid.UUID) error {
			return backupSvc.BackUpStopped(ctx, q, project)
		},
		PanelHost: panelHost(o.publicURL), Tell: noticeSvc.TellInTheirs, Host: reports.HostFor, PanelURL: o.publicURL,
		News: func(ctx context.Context, tx pgx.Tx, q *db.Queries, customer *uuid.UUID, subject, text string) (bool, error) {
			return noticeSvc.Send(ctx, tx, q, customer, notices.Sites, subject, text)
		},
	}, log)
	statusURL := func(ctx context.Context, q *db.Queries) (string, error) {
		return answers.StatusURL(ctx, q, o.publicURL)
	}
	edgeSvc := edges.New(st, nodeSvc, statusURL, log)
	edgeSvc.Register(nodeSvc)
	backupSvc = backups.New(st, backups.Config{
		PublicURL: o.publicURL, Projects: hostingSvc, Access: accessSvc, Along: hostingSvc.Along,
		Notify: func(ctx context.Context, tx pgx.Tx, q *db.Queries, customer *uuid.UUID, subject, text string) (bool, error) {
			return noticeSvc.Send(ctx, tx, q, customer, notices.Backups, subject, text)
		},
		DumpDatabase: func(ctx context.Context, file string) error { return store.Dump(ctx, o.databaseURL, file) },
		KeyFile:      o.keyFile, HandoverDir: filepath.Join(stateDir(o), "backup"),
		Keyring: keyring, Ask: nodeSvc.Ask, AddDatabase: hostingSvc.AddDatabaseCopy,
		OpenTunnel: func(ctx context.Context, node uuid.UUID, req *agentv1.AgentRequest, timeout time.Duration) (download.Tunnel, *agentv1.AgentResponse, error) {
			t, resp, err := nodeSvc.OpenTunnel(ctx, node, req, timeout)
			if t == nil {
				return nil, resp, err
			}
			return t, resp, err
		},
	}, log)
	moveSvc := moves.New(st, moves.Config{
		Keyring: keyring, Ask: nodeSvc.Ask, Projects: hostingSvc, Filled: backupSvc.Wake, Emails: noticeSvc.Emails, Tell: noticeSvc.TellInTheirs, Host: reports.HostFor, PublicURL: o.publicURL,
		TellStaff: func(ctx context.Context, tx pgx.Tx, q *db.Queries, user uuid.UUID, subject, text string) (bool, error) {
			return noticeSvc.SendToStaff(ctx, tx, q, user, notices.Servers, subject, text)
		},
	}, log)
	backInSvc := identity.NewBackIn(st, book, identity.Mail{Events: runner, Emails: noticeSvc.Emails, Send: noticeSvc.Deliver}, nil, log)
	customerSvc := customers.New(st, customers.Config{
		Events: runner, Access: accessSvc, InvitationURL: identity.InvitationURL(book), Face: book.FaceFor,
		Emails: noticeSvc.Emails, Send: noticeSvc.Deliver, SendBackIn: backInSvc.Ask, RemoveKeys: hostingSvc.RemoveKeys, ProjectChanged: hostingSvc.ProjectChanged,
	}, log)
	brandSvc := brands.New(book, brands.Config{Goes: sellers.Goes, Events: runner, Domains: hostingSvc, Emails: noticeSvc.Emails, SendBackIn: backInSvc.Ask, Keyring: keyring, SendTest: noticeSvc.SendTestOf})
	setupSvc := setup.New(st, keyring, setup.Config{PublicURL: o.publicURL, Events: runner, TryBackups: backupSvc.TryPlace, SendTestEmail: noticeSvc.SendTest, TryWatchdog: monitor.CallWatchdog}, log)
	var billingSvc *billing.Service
	resellerSvc := resellers.New(st, resellers.Config{
		TakeOver: func(ctx context.Context, tx pgx.Tx, q *db.Queries, org db.Organization, projects []uuid.UUID, brand uuid.UUID, by form.Caller) error {
			return billingSvc.TakeOver(ctx, tx, q, org, projects, brand, by)
		},
		Brand: brandSvc.Give, Apply: hostingSvc.ApplyLimits, Move: customerSvc.Move, Suspend: hostingSvc.Suspend, PublicURL: o.publicURL,
		Tell: func(ctx context.Context, tx pgx.Tx, q *db.Queries, subject, text string) error {
			_, err := noticeSvc.Send(ctx, tx, q, nil, notices.Billing, subject, text)
			return err
		},
	}, log)
	salesSvc := sales.New(st, sales.Config{
		Access: accessSvc, ProjectChanged: hostingSvc.ProjectChanged, Tell: noticeSvc.Tell, PublicURL: o.publicURL, Publish: runner.Publish, VIES: &vies.Client{URL: o.viesURL},
		Renew: func() { billingSvc.Wake() }, Suspend: hostingSvc.Suspend, Resellers: resellerSvc, Brands: book,
	}, log)
	var shopSvc *shop.Service
	billingSvc = billing.New(st, billing.Config{
		Foot: func(ctx context.Context, q *db.Queries, language string) (*salesv1.Foot, error) {
			return shopSvc.Foot(ctx, q, language)
		},
		Ordered:     func(ctx context.Context, payment pay.Payment) (bool, error) { return shopSvc.Ordered(ctx, payment) },
		OrderWarned: func(ctx context.Context, payment pay.Payment) (bool, error) { return shopSvc.Warned(ctx, payment) },
		RefundFailed: func(ctx context.Context, ref uuid.UUID, problem string) error {
			return shopSvc.RefundFailed(ctx, ref, problem)
		},
		Sales: salesSvc, Suspend: hostingSvc.Suspend, Resellers: resellerSvc, HasPlace: backups.HasPlace, Remove: hostingSvc.Leave, TellCustomer: noticeSvc.TellInTheirs,
		Keyring: keyring, StripeURL: o.stripeURL, Rates: &ecb.Client{URL: o.ecbURL}, Emails: noticeSvc.Emails, Send: noticeSvc.Deliver, Publish: runner.Publish, PublicURL: o.publicURL, Brands: book,
		Tell: func(ctx context.Context, tx pgx.Tx, q *db.Queries, subject, text string) (bool, error) {
			return noticeSvc.Send(ctx, tx, q, nil, notices.Billing, subject, text)
		},
		TellReseller: func(ctx context.Context, tx pgx.Tx, q *db.Queries, reseller uuid.UUID, subject, text string) (bool, error) {
			return noticeSvc.SendToReseller(ctx, tx, q, reseller, uuid.Nil, notices.Billing, subject, text)
		},
	}, log)
	domainSvc := domains.New(st, domains.Config{
		Keyring: keyring, OpenproviderURL: o.openproviderURL, OpenSRSURL: o.opensrsURL, PublicURL: o.publicURL, InCurrency: billingSvc.InCurrency,
		Hosting: hostingSvc, TakeBack: billingSvc.TakeBack, SendBack: billingSvc.SendUnmade, EndContract: billingSvc.EndDomain,
		ToCustomer: billingSvc.ToCustomer, LanguageOf: billingSvc.LanguageOf, StartGiven: salesSvc.StartGiven,
		Tell: func(ctx context.Context, tx pgx.Tx, q *db.Queries, subject, text string) (bool, error) {
			return noticeSvc.Send(ctx, tx, q, nil, notices.Billing, subject, text)
		},
	}, log)
	// It is made below, once all that it looks at is there.
	var aiSvc *ai.Service
	shopSvc = shop.New(st, shop.Config{
		Ideas:     ideas{func() *ai.Service { return aiSvc }},
		PublicURL: o.publicURL, Emails: noticeSvc.Emails, HasPlace: backups.HasPlace, Sales: salesSvc, Billing: billingSvc, Customers: customerSvc, Publish: runner.Publish, Send: noticeSvc.Deliver,
		Hosting: hostingSvc, Domains: domainSvc, Brands: book, StatusURL: statusURL, Reports: reports.Offered,
	}, log)
	reportSvc := reports.New(st, reports.Config{
		Hosting: hostingSvc, PublicURL: o.publicURL, Emails: noticeSvc.Emails, Send: noticeSvc.Deliver, Publish: runner.Publish,
		Tell: func(ctx context.Context, tx pgx.Tx, q *db.Queries, subject, text string) (bool, error) {
			return noticeSvc.Send(ctx, tx, q, nil, notices.Reports, subject, text)
		},
	}, log)
	answerSvc, err := answers.New(st, answers.Config{
		Brands: book, PublicURL: o.publicURL, Host: reports.HostFor, Emails: noticeSvc.Emails, Tell: noticeSvc.TellInTheirs, Zone: hostZone, Publish: runner.Publish, Keyring: keyring,
		TellStaff: func(ctx context.Context, tx pgx.Tx, q *db.Queries, subject, text string) (bool, error) {
			return noticeSvc.Send(ctx, tx, q, nil, notices.Servers, subject, text)
		},
	}, log)
	if err != nil {
		return nil, err
	}
	supportSvc := support.New(st, support.Config{
		PublicURL: o.publicURL, Host: reports.HostFor, Emails: noticeSvc.Emails, Send: noticeSvc.Deliver, Publish: runner.Publish, Keyring: keyring,
		LookupTXT: net.DefaultResolver.LookupTXT, Ask: nodeSvc.Ask, Scanner: &viruses.Looker{Ask: nodeSvc.Ask, Every: 3 * time.Second},
		Sender: func(ctx context.Context, q *db.Queries) (string, error) {
			r, _, err := setup.Relay(ctx, q, keyring)
			return r.Sender, err
		},
		Tell: func(ctx context.Context, tx pgx.Tx, q *db.Queries, to uuid.UUID, k notices.Kind, subject, text string) (bool, error) {
			if to != uuid.Nil {
				return noticeSvc.SendToStaff(ctx, tx, q, to, k, subject, text)
			}
			return noticeSvc.Send(ctx, tx, q, nil, k, subject, text)
		},
		TellReseller: noticeSvc.SendToReseller,
		Answered: func(ctx context.Context, q *db.Queries, ticket, user uuid.UUID, text string) error {
			return ai.Answered(ctx, q, ticket, user, text, time.Now())
		},
	}, log)
	leavingSvc := leaving.New(st, leaving.Config{PublicURL: o.publicURL, RemoveKeys: hostingSvc.RemoveKeys, Emails: noticeSvc.Emails, Send: noticeSvc.Deliver, Publish: runner.Publish}, log)
	if err := runner.Subscribe(slices.Concat(supportSvc.Subscribers(), reportSvc.Subscribers(), leavingSvc.Subscribers(), shopSvc.Subscribers(), hostingSvc.Subscribers(), edgeSvc.Subscribers(), noticeSvc.Subscribers(), customerSvc.Subscribers(), backInSvc.Subscribers(), salesSvc.Subscribers(), billingSvc.Subscribers(), book.Subscribers())...); err != nil {
		return nil, err
	}
	monitorSvc := monitor.New(st, monitor.Config{
		PublicURL: o.publicURL,
		StatusURL: statusURL,
		Zone:      hostZone,
		Post:      noticeSvc,
		SiteChanged: func(ctx context.Context, tx pgx.Tx, site uuid.UUID) error {
			return runner.Publish(ctx, tx, jobs.Event{Type: hosting.EventSiteChanged, Subject: site.String()})
		},
		BackupsHere: backups.Beside,
	}, log)
	nodeSvc.OnMetrics(monitorSvc.Record)
	firewallSvc := firewall.New(st, nodeSvc, firewall.Config{PanelPort: publicPort(o.listen), AgentPort: publicPort(o.agentListen)}, log)
	nodeSvc.OnConnect(firewallSvc.Sync)
	quotaSvc := quota.New(st, nodeSvc.Notify, nil, log)
	nodeSvc.OnConnect(quotaSvc.Sync)
	guardSvc := guard.New(st, guard.Config{
		Notify: nodeSvc.Notify, Ports: publicPorts(o),
		SiteChanged: func(ctx context.Context, tx pgx.Tx, site uuid.UUID) error {
			return runner.Publish(ctx, tx, jobs.Event{Type: hosting.EventSiteChanged, Subject: site.String()})
		},
	}, log)
	nodeSvc.OnConnect(guardSvc.Sync)
	nodeSvc.OnSignIns(guardSvc.Record)
	nodeSvc.OnWrongToken(func(ctx context.Context, addr netip.Addr) { guardSvc.Failed(ctx, guard.Servers, addr) })
	api, downloads, _ := releasesAt(o.releasesURL)
	updateSvc := updates.New(st, updates.Config{
		Version: version.Version, API: api, Downloads: downloads, PublicURL: o.publicURL,
		Ask: nodeSvc.Ask, BackedUp: backups.HasPlace, BackUp: backupSvc.BackUpFirst, BackupEnded: backupSvc.Ended, WakeBackups: backupSvc.Wake,
		Changing: state.Changing, Also: knownHoles.Look,
		Notify: func(ctx context.Context, tx pgx.Tx, q *db.Queries, subject, text string) (bool, error) {
			return noticeSvc.Send(ctx, tx, q, nil, notices.Updates, subject, text)
		},
	}, log)
	adviceSvc := advice.New(st, advice.Config{
		Update: updateSvc.Waiting, Emails: noticeSvc.Emails, Watchdog: setup.WatchdogURL,
		Backups: func(ctx context.Context, q *db.Queries) (advice.BackupPlace, error) {
			there, folder, same, err := backups.Where(ctx, q)
			return advice.BackupPlace{There: there, OnServer: folder, SameDisk: same}, err
		},
		TXT: func(ctx context.Context, name string) ([]string, error) {
			texts, err := net.DefaultResolver.LookupTXT(ctx, name)
			if post.NotThere(err) {
				return nil, nil
			}
			return texts, err
		},
	}, log)
	latelySvc := lately.New(st, lately.Config{Zone: hostZone}, log)
	needSvc := needs.New(st, needs.Config{
		Advice: adviceSvc.Pressing, Backups: backupSvc.Unsafe, FillingUp: monitorSvc.FillingUp, LowMoney: domainSvc.LowMoney,
		AdviceIn: adviceSvc.PressingIn, Elsewhere: hostingSvc.LeadElsewhere, OwnDomains: domainSvc.ListOwnDomains, Terms: salesSvc.Asked,
	}, log)
	findSvc := find.New(st, find.Config{FillingUp: monitorSvc.FillingUp, Online: nodes.OnlineWindow, Monthly: billingSvc.Monthly}, log)
	inside := &core.Inside{}
	atTicket := func(ctx context.Context, q *db.Queries, ticket uuid.UUID) (context.Context, error) {
		id, err := q.BrandOfTicket(ctx, ticket)
		if err != nil {
			return ctx, err
		}
		at, err := book.Get(ctx, q, id)
		return brands.With(ctx, at), err
	}
	aiSvc, err = ai.New(st, ai.Config{
		Call: inside.Call,
		Look: customerSvc.LookAt,
		HelpPages: func(ctx context.Context, ticket uuid.UUID, words, language string, customer bool, most int) ([]ai.HelpPage, error) {
			ctx, err := atTicket(ctx, st.Queries(), ticket)
			if err != nil {
				return nil, err
			}
			pages, err := answerSvc.FindPages(ctx, words, language, customer, most)
			out := make([]ai.HelpPage, len(pages))
			for i, p := range pages {
				out[i] = ai.HelpPage(p)
			}
			return out, err
		},
		Addresses: func(ctx context.Context, q *db.Queries, ticket uuid.UUID) ([]string, error) {
			ctx, err := atTicket(ctx, q, ticket)
			if err != nil {
				return nil, err
			}
			status, err := statusURL(ctx, q)
			return []string{brands.Address(ctx, o.publicURL), status}, err
		},
		EndLook: func(ctx context.Context, look string) error {
			_, err := customerSvc.EndLook(ctx, &customerv1.EndLookRequest{Id: look})
			return err
		},
		Answers: func(ctx context.Context, q *db.Queries) (*setupv1.AISettings, string, error) {
			return setup.AI(ctx, q, keyring)
		},
	}, log)
	if err != nil {
		return nil, err
	}
	return &services{
		ai:     aiSvc,
		inside: inside,
		advice: adviceSvc, needs: needSvc, lately: latelySvc, find: findSvc, sales: salesSvc, billing: billingSvc, reports: reportSvc, support: supportSvc, answers: answerSvc, domains: domainSvc, leaving: leavingSvc,
		shop: shopSvc, programs: programs.New(st, programs.Config{PublicURL: o.publicURL, Keyring: keyring, Tell: noticeSvc.TellOwners}, log),
		elsewhere: elsewhere.New(st, elsewhere.Config{Brands: book, Hosting: hostingSvc, Move: customerSvc.Move}, log),
		oldBilling: oldbilling.New(st, oldbilling.Config{
			Dir: filepath.Join(stateDir(o), "arrivals"), Keyring: keyring, Sales: salesSvc, Billing: billingSvc, Move: customerSvc.Move, Suspend: hostingSvc.Suspend, Domains: domainSvc,
			Brands: book, Emails: noticeSvc.Emails, Send: noticeSvc.Deliver, InvitationURL: identity.InvitationURL(book),
		}, log),
		hooks: hooks.New(st, hooks.Config{PublicURL: o.publicURL, Keyring: keyring, Tell: noticeSvc.TellOwners}, log),
		jobs:  runner, nodes: nodeSvc, hosting: hostingSvc, backups: backupSvc, moves: moveSvc, setup: setupSvc, monitor: monitorSvc, firewall: firewallSvc, guard: guardSvc, quota: quotaSvc, updates: updateSvc, holes: knownHoles,
		access: accessSvc, customers: customerSvc, brands: brandSvc, resellers: resellerSvc, backIn: backInSvc, notices: noticeSvc,
	}, nil
}

// ideas is package ai for the shop, which is made before it.
type ideas struct{ ai func() *ai.Service }

func (i ideas) FindsNames(ctx context.Context, q *db.Queries) (bool, error) {
	return i.ai().FindsNames(ctx, q)
}

func (i ideas) Names(ctx context.Context, about, language string, most int) ([]string, error) {
	return i.ai().Names(ctx, about, language, most)
}

// releasesAt returns where releases are listed and where their files are, for
// a place other than GitHub: BASE/releases and BASE/download/TAG/FILE.
func releasesAt(base string) (api, downloads, lists string) {
	if base = strings.TrimRight(base, "/"); base == "" {
		return "", "", ""
	}
	return base + "/releases", base + "/download", base + "/lists"
}

// publicPorts returns the ports of the control plane that others can reach.
func publicPorts(o options) []uint32 {
	var out []uint32
	for _, listen := range []string{o.listen, o.agentListen} {
		if p := publicPort(listen); p != 0 {
			out = append(out, p)
		}
	}
	return out
}

// publicPort returns the port of an address to listen on, or 0 if only
// programs on the server itself reach it.
func publicPort(listen string) uint32 {
	host, port, err := net.SplitHostPort(listen)
	if err != nil || host == "localhost" {
		return 0
	}
	if ip, err := netip.ParseAddr(host); err == nil && ip.IsLoopback() {
		return 0
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return 0
	}
	return uint32(n)
}

func serve(ctx context.Context, o options, log *slog.Logger) int {
	log.Info("starting innkeeper-core", "version", version.Get().String())
	st, svc, err := openIdentity(ctx, o, log)
	if err != nil {
		log.Error("cannot start", "error", err)
		return 1
	}
	defer st.Close()
	keyring, created, err := secrets.LoadOrCreate(o.keyFile)
	if err != nil {
		log.Error("cannot start", "error", err)
		return 1
	}
	if created {
		log.Warn("created the key-encryption key: back it up with the database; without it, a restored database "+
			"cannot sign certificates for servers", "key_file", o.keyFile)
	}
	all, err := newServices(ctx, o, st, svc.Brands(), keyring, log)
	if err != nil {
		log.Error("cannot start", "error", err)
		return 1
	}
	svc.LetBackIn(all.backIn)
	runner, nodeSvc, backupSvc := all.jobs, all.nodes, all.backups
	assets, _ := web.Assets()
	srv, err := core.New(core.Config{
		Listen:        o.listen,
		TLSCertFile:   o.tlsCert,
		TLSKeyFile:    o.tlsKey,
		Edge:          core.EdgeDoor{Socket: o.edgeSocket, User: edgeUser, Banned: all.guard.Banned},
		WebAssets:     assets,
		Pay:           stripe.Sources(o.stripeURL),
		Authenticator: all.programs.Beside(svc),
		Access:        all.access,
		Looks:         all.access.Look,
		At:            svc.Brands().At,
		Page:          svc.Brands().Page,
		Routes:        all.routes(),
		Register: func(server *connect.Server) {
			svc.Register(server, all.setup)
			all.register(server, st, log)
		},
		Inside:       all.inside,
		Formers:      all.oldBilling.ProductOf,
		Once:         all.programs,
		Interceptors: []connect.ServerInterceptor{all.guard.Interceptor(identity.WrongCredential), all.updates.Interceptor()},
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
	// The two listeners stop together: if one fails, the other shuts down.
	serveCtx, stopServing := context.WithCancel(ctx)
	defer stopServing()
	var background sync.WaitGroup
	background.Go(func() { backupSvc.Run(serveCtx) })
	background.Go(func() { all.moves.Run(serveCtx) })
	background.Go(func() { all.moves.Watch(serveCtx) })
	background.Go(func() { all.customers.Run(serveCtx) })
	background.Go(func() { all.brands.Run(serveCtx) })
	background.Go(func() { all.billing.Run(serveCtx) })
	background.Go(func() { all.billing.RunCancellations(serveCtx) })
	background.Go(func() { all.reports.Run(serveCtx) })
	background.Go(func() { all.support.Run(serveCtx) })
	background.Go(func() { all.answers.Run(serveCtx) })
	background.Go(func() { all.answers.RunStatus(serveCtx) })
	background.Go(func() { all.answers.RunStatusPlace(serveCtx) })
	background.Go(func() { all.support.RunMailboxes(serveCtx) })
	background.Go(func() { all.support.RunScans(serveCtx) })
	background.Go(func() { all.domains.Run(serveCtx) })
	background.Go(func() { all.billing.Watch(serveCtx) })
	background.Go(func() { all.shop.Run(serveCtx) })
	background.Go(func() { all.backIn.Run(serveCtx) })
	background.Go(func() { all.hosting.Run(serveCtx) })
	background.Go(func() { all.monitor.Run(serveCtx) })
	background.Go(func() { all.firewall.Run(serveCtx) })
	background.Go(func() { all.guard.Run(serveCtx) })
	background.Go(func() { all.updates.Run(serveCtx) })
	background.Go(func() { all.holes.Run(serveCtx) })
	background.Go(func() { all.ai.Run(serveCtx) })
	background.Go(func() { all.programs.Run(serveCtx) })
	background.Go(func() { all.hooks.Run(serveCtx) })
	background.Go(func() { all.oldBilling.Run(serveCtx) })
	background.Go(func() { all.oldBilling.RunAsking(serveCtx) })
	background.Go(func() { all.oldBilling.RunMoving(serveCtx) })
	background.Go(func() { all.oldBilling.RunWriting(serveCtx) })
	background.Go(func() { all.ai.RunFirstLooks(serveCtx) })
	background.Go(func() { all.updates.RunUpdates(serveCtx) })
	agentErr := make(chan error, 1)
	go func() {
		err := nodeSvc.RunAgentListener(serveCtx, o.agentListen)
		stopServing()
		agentErr <- err
	}()
	code := 0
	if err := srv.Run(serveCtx); err != nil {
		log.Error("control plane stopped", "error", err)
		code = 1
	}
	stopServing()
	background.Wait()
	if err := <-agentErr; err != nil {
		log.Error("agent listener stopped", "error", err)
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
	var u string
	if o.owner {
		u, err = svc.IssueOwnerRecoveryURL(ctx)
	} else {
		u, err = svc.IssueRecoveryURL(ctx, strings.TrimSpace(o.email))
	}
	if err != nil {
		log.Error("cannot create a recovery link", "email", o.email, "error", err)
		return 1
	}
	fmt.Fprintln(stdout, u)
	return 0
}

// guardUnban lets an address in again. The servers get it within half a minute,
// from the control plane that runs.
func guardUnban(ctx context.Context, o options, address string, log *slog.Logger, stdout io.Writer) int {
	p, err := guard.ParseAddress(address)
	if err != nil {
		log.Error("cannot lift a ban", "error", err)
		return 2
	}
	st, err := openStore(ctx, o, log)
	if err != nil {
		log.Error("cannot lift a ban", "error", err)
		return 1
	}
	defer st.Close()
	n, err := guard.New(st, guard.Config{Ports: publicPorts(o)}, log).Unban(ctx, p)
	if err != nil {
		log.Error("cannot lift a ban", "error", err)
		return 1
	}
	if n == 0 {
		fmt.Fprintf(stdout, "%s is not banned.\n", address)
		return 0
	}
	fmt.Fprintf(stdout, "%s is not banned any longer. The servers let it in within a minute.\n", address)
	return 0
}

// backupAccess prints what restic needs to open a project's repositories. It
// runs as root on the control plane's server, so the audit log records no
// user.
func backupAccess(ctx context.Context, o options, log *slog.Logger, stdout io.Writer) int {
	keyring, err := secrets.Load(o.keyFile)
	if err != nil {
		log.Error("cannot open the backups' passwords", "error", err)
		return 1
	}
	st, err := openStore(ctx, o, log)
	if err != nil {
		log.Error("cannot open the backups' passwords", "error", err)
		return 1
	}
	defer st.Close()
	list, err := backups.New(st, backups.Config{Keyring: keyring}, log).Access(ctx, strings.TrimSpace(o.project))
	if err != nil {
		log.Error("cannot open the backups' passwords", "project", o.project, "error", err)
		return 1
	}
	for _, a := range list {
		note := ""
		if a.Removed {
			note = " (a project that was removed)"
		}
		fmt.Fprintf(stdout, "# %s%s, in %s\n", a.Project, note, a.Place)
		if a.AccessKeyID != "" {
			fmt.Fprintf(stdout, "export AWS_ACCESS_KEY_ID=%s  # and its secret in AWS_SECRET_ACCESS_KEY\n", shellQuote(a.AccessKeyID))
		}
		fmt.Fprintf(stdout, "export RESTIC_REPOSITORY=%s\nexport RESTIC_PASSWORD=%s\n", shellQuote(a.Repository), shellQuote(a.Password))
	}
	return 0
}

// recoveryKit prints the recovery kit. As with backupAccess, who runs it is
// root on the control plane's server, so the audit log records no user.
func recoveryKit(ctx context.Context, o options, log *slog.Logger, stdout io.Writer) int {
	keyring, err := secrets.Load(o.keyFile)
	if err != nil {
		log.Error("cannot make the recovery kit", "error", err)
		return 1
	}
	st, err := openStore(ctx, o, log)
	if err != nil {
		log.Error("cannot make the recovery kit", "error", err)
		return 1
	}
	defer st.Close()
	_, kit, err := backups.New(st, backups.Config{Keyring: keyring, PublicURL: o.publicURL}, log).RecoveryKit(ctx, backups.KitFor{})
	if err != nil {
		log.Error("cannot make the recovery kit", "error", err)
		return 1
	}
	fmt.Fprint(stdout, kit)
	return 0
}

// shellQuote quotes a word for a shell, so that what is printed can be used
// there.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// joinToken prints a join token. It runs as root on the control plane's
// server, so the audit log records no user.
func joinToken(ctx context.Context, o options, log *slog.Logger, stdout io.Writer) int {
	st, _, err := openIdentity(ctx, o, log)
	if err != nil {
		log.Error("cannot create a join token", "error", err)
		return 1
	}
	defer st.Close()
	var roles []string
	for r := range strings.SplitSeq(o.roles, ",") {
		if r = strings.TrimSpace(r); r != "" {
			roles = append(roles, r)
		}
	}
	// The installer joins the main server with every role (ADR-0014);
	// setup then keeps the ones chosen in the wizard.
	if len(roles) == 1 && roles[0] == "all" {
		roles = nodes.RoleIDs()
	}
	tok, _, err := nodes.IssueJoinToken(ctx, st, o.agentAddress, roles, nil, nil, time.Now())
	if err != nil {
		log.Error("cannot create a join token", "error", err)
		return 1
	}
	fmt.Fprintln(stdout, tok.String())
	return 0
}

// setupAnswers stores the setup wizard's answers from the unattended file
// (ADR-0014). Secrets come from their own files, so the answers file never
// holds them. It runs on the control plane's server, so the audit log
// records no user.
func setupAnswers(ctx context.Context, o options, log *slog.Logger, stdin io.Reader, stdout io.Writer) int {
	data, err := readInput(o.answersFile, stdin)
	if err != nil {
		log.Error("cannot read the answers", "error", err)
		return 1
	}
	answers, err := setup.ParseFile(data)
	if err != nil {
		log.Error("cannot read the answers", "file", o.answersFile, "error", err)
		return 1
	}
	sec := &setupv1.SetupSecrets{}
	for _, f := range []struct {
		path string
		dst  **string
	}{{o.s3SecretFile, &sec.S3SecretKey}, {o.aiKeyFile, &sec.AiKey}, {o.smtpFile, &sec.SmtpPassword}} {
		if f.path == "" {
			continue
		}
		v, err := readSecret(f.path)
		if err != nil {
			log.Error("cannot read a secret", "file", f.path, "error", err)
			return 1
		}
		*f.dst = &v
	}
	var keyring *secrets.Keyring
	if sec.S3SecretKey != nil || sec.AiKey != nil || sec.SmtpPassword != nil {
		if keyring, err = secrets.Load(o.keyFile); err != nil {
			log.Error("cannot store secrets: start innkeeper-core once first, so that it makes its key", "error", err)
			return 1
		}
	}
	st, err := openStore(ctx, o, log)
	if err != nil {
		log.Error("cannot store the answers", "error", err)
		return 1
	}
	defer st.Close()
	// The running control plane updates what derives from the answers,
	// such as the edges' settings: this command only publishes the event.
	events, err := jobs.New(st, jobs.Config{NoPeriodicJobs: true}, log)
	if err == nil {
		err = events.Subscribe(edges.New(st, nil, nil, log).Subscribers()...)
	}
	if err != nil {
		log.Error("cannot store the answers", "error", err)
		return 1
	}
	svc := setup.New(st, keyring, setup.Config{PublicURL: o.publicURL, Events: events}, log)
	in := setup.Input{Answers: answers, Secrets: sec, MarkComplete: true}
	if err := svc.Save(ctx, setup.Actor{Source: "cli"}, in); err != nil {
		var bad *setup.FieldError
		if errors.As(err, &bad) && bad.Path == "smtp_password" {
			err = fmt.Errorf("%w: give it with --smtp-password-file", err)
		}
		log.Error("cannot store the answers", "file", o.answersFile, "error", err)
		return 1
	}
	summary, err := svc.Summary(ctx)
	if err != nil {
		log.Error("cannot read the answers back", "error", err)
		return 1
	}
	fmt.Fprint(stdout, summary)
	return 0
}

// hostZone is the time zone of the host itself, for what is about its servers: that of its first firm.
func hostZone(ctx context.Context, q *db.Queries) (*time.Location, error) {
	seller, err := sellers.FirstID(ctx, q)
	if err != nil {
		return nil, err
	}
	return sales.Zone(ctx, q, seller)
}

// readInput reads path, or standard input for "-".
func readInput(path string, stdin io.Reader) ([]byte, error) {
	if path == "-" {
		return io.ReadAll(io.LimitReader(stdin, 1<<20))
	}
	return os.ReadFile(path) //nolint:gosec // the path is the admin's own argument
}

// readSecret reads a secret from a file, without its trailing new line.
func readSecret(path string) (string, error) {
	b, err := os.ReadFile(path) //nolint:gosec // the path is the admin's own argument
	if err != nil {
		return "", err
	}
	v := strings.TrimSpace(string(b))
	if v == "" {
		return "", errors.New("the file is empty")
	}
	return v, nil
}
