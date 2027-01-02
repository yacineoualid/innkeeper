// SPDX-License-Identifier: AGPL-3.0-only

// Package hosting manages hosting accounts: Linux users with resource
// limits on web servers (ADR-0013). The console's HostingService writes an
// account and an event; a job then places the account's spec in its
// server's desired state, and the server reports back on its stream.
package hosting

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1/hostingv1connect"
	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/customers"
	downloads "github.com/yacineoualid/innkeeper/internal/download"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/holes"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/catalog"
	"github.com/yacineoualid/innkeeper/internal/hosting/container"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
	"github.com/yacineoualid/innkeeper/internal/hosting/installation"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// EventAccountChanged is published when an account is created, changed or
// removed. Its subject is the account's ID.
const EventAccountChanged = "hosting.account_changed"

// Publisher adds events to a transaction; *jobs.Runner is one.
type Publisher interface {
	Publish(ctx context.Context, tx pgx.Tx, e jobs.Event) error
}

// Config configures the service.
type Config struct {
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// Access knows whose project is whose; nil means that only staff have any.
	Access auth.Access
	// Resolver looks up where sites' domains point; nil means the system's.
	Resolver Resolver
	// MX looks up where domains' mail leads, and their other records for mail; nil
	// means the system's.
	MX MailDNS
	// Domains asks the registries where domains lead; nil means over the network.
	Domains DomainLookup
	// Keyring seals processes' secrets (ADR-0025); without it, secrets
	// cannot be set.
	Keyring *secrets.Keyring
	// Catalog is the apps that projects can install (ADR-0027).
	Catalog catalog.Catalog
	// BackedUp reports whether there is a place for backups, so that a project
	// is backed up before it is removed; nil for never. WakeBackups has that
	// begin at once.
	BackedUp    func(ctx context.Context, q *db.Queries) (bool, error)
	WakeBackups func()
	// BackUpStopped has a project backed up that was just suspended by Innkeeper itself, so that
	// its people can take their data along (ADR-0050); nil for never.
	BackUpStopped func(ctx context.Context, q *db.Queries, project uuid.UUID) error
	// Host is who hosts a customer, for the letters about suspended projects; nil for nobody who
	// said so.
	Host func(ctx context.Context, q *db.Queries, customer uuid.UUID) (suspend.Host, error)
	// Tell has an email sent to a customer's owners, whatever they chose to get, as
	// notices.Service.Tell does, and reports whether there is anybody; nil for
	// never.
	Tell func(ctx context.Context, tx pgx.Tx, q *db.Queries, customer uuid.UUID, subject, text string) (bool, error)
	// News has an email sent to those who look after a customer's sites, or to the staff about the host's own, as notices.Service.Send
	// does for sites, and reports whether there is anybody; nil for never.
	News func(ctx context.Context, tx pgx.Tx, q *db.Queries, customer *uuid.UUID, subject, text string) (bool, error)
	// Holes returns the newest list of known holes in WordPress, or nil if there is none; nil for never.
	Holes func(ctx context.Context) (*holes.List, error)
	// PanelURL is the panel's address, for links in emails.
	PanelURL string
	// Location is where the host's nights are; nil means the server's.
	Location *time.Location
	// PanelHost is the host name of the panel, which no site can have, nor a
	// name below it: a page there could have browsers ask for the panel's
	// passkeys (ADR-0030, decision 4). Empty for a panel without a name. Those
	// of other brands are as good (ADR-0067); the database has them.
	PanelHost string
}

// panelHosts are the host names of the panel, one for each brand.
func (c Config) panelHosts(ctx context.Context, q *db.Queries) ([]string, error) {
	all, err := q.BrandHosts(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the addresses of the brands: %w", err)
	}
	if c.PanelHost != "" {
		all = append([]string{c.PanelHost}, all...)
	}
	return all, nil
}

// panel returns the panel's host name that a domain is, or is below; empty if there is none.
func (c Config) panel(ctx context.Context, q *db.Queries, domain string) (string, error) {
	all, err := c.panelHosts(ctx, q)
	return atOrBelow(all, domain), err
}

// atOrBelow returns the first of some names that a domain is, or is below.
func atOrBelow(names []string, domain string) string {
	for _, n := range names {
		if domain == n || strings.HasSuffix(domain, "."+n) {
			return n
		}
	}
	return ""
}

// abovePanel reports whether the panel of the first brand has a name below a domain. Those of
// other brands do not count: the domain above may well be that of a customer whose brand it is.
func (c Config) abovePanel(domain string) bool { return strings.HasSuffix(c.PanelHost, "."+domain) }

// Resolver looks up a host's addresses; *net.Resolver is one.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Service manages hosting accounts.
type Service struct {
	store  *store.Store
	nodes  *nodes.Service
	events Publisher
	cfg    Config
	log    *slog.Logger
	// terms are the terminals open through this process (ADR-0024), and
	// tunnels how they reach the servers.
	terms   *terminalSessions
	tunnels tunnelOpener
	// ask asks a server's agent; the file manager uses it, and tests
	// replace it.
	ask askFunc
	// uploads and downloads are the file transfers under way through this
	// process.
	uploads   *uploads
	downloads *downloads.Links[download]
	// plans says what projects may have (ADR-0035).
	plans *plans.Service
	// finds has a place for each domain whose records are looked for.
	finds chan struct{}
	// led is where the domains of new sites lead, as of some minutes ago.
	led ledNames
	// claims bounds how many domains a customer has looked up.
	claims *auth.Limiter
	// looks bounds how many domains somebody looks at before they make a site.
	looks *auth.Limiter
	// askings are the questions to new sites that could not be reached yet.
	askings askings
	// newFetch wakes who follows the mail that is fetched from other servers.
	newFetch chan struct{}
	// triesWake wakes who goes on with trying updates of WordPress.
	triesWake chan struct{}
	// holesWake wakes who compares the sites with the list of known holes, and reportsTaken is until when it has read what servers
	// reported. Nobody else uses that.
	holesWake    chan struct{}
	reportsTaken time.Time
	// newZone wakes who looks where the zones' domains lead.
	newZone chan struct{}
	// nameServers is what the names of the name servers lead to.
	nameServers addressesOf
}

// New returns the service. It tells nodeSvc to delete an account once its
// server confirms the removal. Add Subscribers to the job runner before it
// starts.
func New(st *store.Store, nodeSvc *nodes.Service, events Publisher, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Resolver == nil {
		cfg.Resolver = net.DefaultResolver
	}
	if cfg.MX == nil {
		cfg.MX = net.DefaultResolver
	}
	if cfg.Access == nil {
		cfg.Access = auth.StaffOnly{}
	}
	s := &Service{
		store: st, nodes: nodeSvc, events: events, cfg: cfg, log: log, terms: newTerminalSessions(), tunnels: nodeTunnels(nodeSvc),
		ask: nodeSvc.Ask, uploads: newUploads(), finds: make(chan struct{}, findsAtOnce), newZone: make(chan struct{}, 1), newFetch: make(chan struct{}, 1), triesWake: make(chan struct{}, 1), holesWake: make(chan struct{}, 1),
		claims: auth.NewLimiter(40, time.Minute, cfg.Now),
		looks:  auth.NewLimiter(60, time.Minute, cfg.Now),
	}
	if s.cfg.Domains == nil {
		s.cfg.Domains = &zone.Lookup{Allow: s.mayAskAt}
	}
	s.plans = plans.New(st, plans.Config{Now: cfg.Now, ProjectChanged: s.ProjectChanged}, log)
	s.downloads = downloads.New(DownloadPath, func() time.Time { return s.cfg.Now() }, cfg.Access, auth.PermHostingManage,
		func(d download) uuid.UUID { return d.target.a.ID }, s.openDownload)
	nodeSvc.OnDeleted(nodes.KindAccount, s.accountDeleted)
	nodeSvc.OnDeleted(database.Kind, s.databaseDeleted)
	nodeSvc.OnDeleted(database.UserKind, s.databaseUserDeleted)
	nodeSvc.OnDeleted(process.Kind, s.processDeleted)
	nodeSvc.OnDeleted(container.Kind, s.containerAppDeleted)
	nodeSvc.OnDeleted(zone.Kind, s.zoneDeleted)
	nodeSvc.OnConnect(s.SyncAccounts)
	nodeSvc.OnConnect(s.SyncZones)
	nodeSvc.OnDeleted(post.DomainKind, s.mailDomainDeleted)
	nodeSvc.OnConnect(s.SyncMail)
	nodeSvc.OnConnect(s.SyncFTP)
	nodeSvc.OnReady(installation.Kind, s.installationFinished)
	nodeSvc.OnReady(edgeapi.Kind, s.edgeReported)
	nodeSvc.OnDeleted(installation.Kind, s.installationDeleted)
	return s
}

// ProjectChanged has a project's server learn of what it may have, once the transaction
// is done.
func (s *Service) ProjectChanged(ctx context.Context, tx pgx.Tx, project uuid.UUID) error {
	return s.events.Publish(ctx, tx, jobs.Event{Type: EventAccountChanged, Subject: project.String()})
}

// ApplyLimits has projects, and their servers, learn what they may have by now, as plans.Service.ApplyTo
// does: what a reseller can give them may have changed (ADR-0068).
func (s *Service) ApplyLimits(ctx context.Context, tx pgx.Tx, q *db.Queries, projects []uuid.UUID, now time.Time) error {
	return s.plans.ApplyTo(ctx, tx, q, projects, now)
}

// Register adds innkeeper.hosting.v1.HostingService and what belongs to it to
// the web API server.
// The interceptor in package auth checks before every call whether its caller
// may touch the project that it is about (ADR-0034), and step-up.
func (s *Service) Register(server *connect.Server) {
	hostingv1connect.RegisterHostingServiceHandler(server, handler{s})
	hostingv1connect.RegisterSiteServiceHandler(server, siteHandler{s})
	hostingv1connect.RegisterDatabaseServiceHandler(server, databaseHandler{s})
	hostingv1connect.RegisterSshKeyServiceHandler(server, sshKeyHandler{s})
	hostingv1connect.RegisterFtpServiceHandler(server, ftpHandler{s})
	hostingv1connect.RegisterFileCheckServiceHandler(server, fileCheckHandler{s})
	hostingv1connect.RegisterTerminalServiceHandler(server, terminalHandler{s})
	hostingv1connect.RegisterFileServiceHandler(server, fileHandler{s})
	hostingv1connect.RegisterProcessServiceHandler(server, processHandler{s})
	hostingv1connect.RegisterContainerAppServiceHandler(server, containerHandler{s})
	hostingv1connect.RegisterCatalogServiceHandler(server, catalogHandler{s})
	hostingv1connect.RegisterWordPressServiceHandler(server, wordPressHandler{s})
	hostingv1connect.RegisterPlaceServiceHandler(server, placeHandler{s})
	hostingv1connect.RegisterZoneServiceHandler(server, zoneHandler{s})
	hostingv1connect.RegisterNameServerServiceHandler(server, nameServerHandler{s})
	hostingv1connect.RegisterSiteAddressServiceHandler(server, siteAddressHandler{s})
	hostingv1connect.RegisterMailServiceHandler(server, mailHandler{s})
	hostingv1connect.RegisterMailServerServiceHandler(server, mailServerHandler{s})
	s.plans.Register(server)
}

// Subscribers returns the job that places changed accounts on their
// servers.
func (s *Service) Subscribers() []jobs.Subscriber {
	return []jobs.Subscriber{
		{Name: "hosting-sync", Types: []string{EventAccountChanged}, Handle: s.syncAccount},
		{Name: "suspended-of-brand", Types: []string{brands.EventChanged, brands.EventCustomer}, Handle: s.syncSuspended},
		{Name: "sites-sync", Types: []string{EventSiteChanged}, Handle: s.syncSite},
		{Name: "databases-sync", Types: []string{EventDatabaseChanged}, Handle: s.syncDatabase},
		{Name: "database-users-sync", Types: []string{EventDatabaseUserChanged}, Handle: s.syncDatabaseUser},
		{Name: "processes-sync", Types: []string{EventProcessChanged}, Handle: s.syncProcess},
		{Name: "app-installations-sync", Types: []string{EventInstallationChanged}, Handle: s.syncInstallation},
		{Name: "laravel-processes", Types: []string{EventInstallationChanged}, Handle: s.makeLaravelProcesses},
		{Name: "zone-sites", Types: []string{EventSiteChanged, EventAccountChanged, customers.EventProjectMoved}, Handle: s.syncZoneSites},
		{Name: "zones-sync", Types: []string{EventZoneChanged}, Handle: s.syncZone},
		{Name: "name-servers", Types: []string{setup.EventChanged, brands.EventChanged, brands.EventCustomer, customers.EventProjectMoved}, Handle: s.syncNameServers},
		{Name: "mail-sync", Types: []string{EventMailChanged}, Handle: s.syncMail},
		{Name: "mail-zones", Types: []string{EventMailChanged, setup.EventChanged}, Handle: s.syncMailZones},
		// Who may send, and what the server is called.
		{Name: "mail-servers-sync", Types: []string{EventAccountChanged, setup.EventChanged}, Handle: s.syncMailServers},
		{Name: "ftp-servers-sync", Types: []string{setup.EventChanged}, Handle: s.syncAllFTP},
		{Name: "container-apps-sync", Types: []string{EventContainerAppChanged}, Handle: s.syncContainerApp},
		// The server's public address names the database tools' host.
		{Name: "database-tools-sync", Types: []string{setup.EventChanged}, Handle: s.syncAllDatabaseTools},
		// The server's public address names the sites' previews.
		{Name: "sites-preview-sync", Types: []string{setup.EventChanged}, Handle: s.syncAllSites},
	}
}

// syncAccount writes an account's spec into its server's desired state, or
// a tombstone once it is removed, and wakes the server's stream. It reads
// the account as it is now, under the server's lock, so a repeated or late
// event changes nothing (ADR-0013).
func (s *Service) syncAccount(ctx context.Context, e jobs.Event) error {
	id, ok := parseID(e.Subject)
	if !ok {
		s.log.WarnContext(ctx, "ignored an account event without an account ID", "subject", e.Subject)
		return nil
	}
	a, err := s.store.Queries().GetHostingAccount(ctx, id)
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	changed := false
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		removed, err := nodes.LockNode(ctx, q, a.NodeID)
		if err != nil {
			return err
		}
		if a, err = q.GetHostingAccount(ctx, id); err != nil || a.DeletedAt != nil {
			return err
		}
		if a.RemovedAt != nil {
			placed, err := nodes.Placed(ctx, q, a.NodeID, nodes.KindAccount, a.ID)
			if err != nil {
				return err
			}
			if removed || !placed {
				// Nothing on a server to remove.
				_, err := q.MarkHostingAccountDeleted(ctx, db.MarkHostingAccountDeletedParams{ID: a.ID, Now: s.cfg.Now()})
				return err
			}
		} else if removed {
			// The console shows that the account's server was removed.
			return nil
		}
		spec, err := accountSpec(ctx, q, a)
		if err != nil {
			return err
		}
		changed, err = nodes.Put(ctx, q, a.NodeID, nodes.Object{
			Kind:       nodes.KindAccount,
			ID:         a.ID,
			Generation: a.Generation,
			Deleted:    a.RemovedAt != nil,
			Spec:       spec,
		})
		return err
	})
	if err != nil {
		return err
	}
	if changed {
		s.nodes.Notify(a.NodeID)
	}
	return nil
}

// syncSuspended has the sites of suspended projects lead to the panel that their customers know, once a
// brand or a customer has another. The event's subject is the one or the other.
func (s *Service) syncSuspended(ctx context.Context, e jobs.Event) error {
	id, ok := parseID(e.Subject)
	if !ok {
		return nil
	}
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		ids, err := q.TouchSuspendedOfBrand(ctx, db.TouchSuspendedOfBrandParams{Of: id, Now: s.cfg.Now()})
		if err != nil {
			return err
		}
		return publishAll(ctx, s.events, tx, changed(EventAccountChanged, ids))
	})
}

// SyncAccounts has a server learn what it was not told about its accounts, as after an update that
// tells servers more than the one before. It is a nodes.ConnectFunc.
func (s *Service) SyncAccounts(ctx context.Context, node uuid.UUID) error {
	accounts, err := s.store.Queries().ProjectsOnNode(ctx, node)
	if err != nil {
		return err
	}
	for _, a := range accounts {
		if err := s.tellMore(ctx, node, a.ID); err != nil {
			return fmt.Errorf("bring the account %s up to date: %w", a.Name, err)
		}
	}
	return nil
}

func (s *Service) tellMore(ctx context.Context, node, id uuid.UUID) error {
	return s.store.Tx(ctx, func(q *db.Queries) error {
		if removed, err := nodes.LockNode(ctx, q, node); err != nil || removed {
			return err
		}
		a, err := q.GetHostingAccount(ctx, id)
		if err != nil || a.RemovedAt != nil || a.NodeID != node {
			return err
		}
		told, err := q.GetNodeObject(ctx, db.GetNodeObjectParams{NodeID: node, Kind: nodes.KindAccount, ObjectID: id})
		if store.IsNotFound(err) || err == nil && (told.Deleted || told.Generation < a.Generation) {
			return nil // an event says it soon
		}
		if err != nil {
			return err
		}
		have := &agentv1.DesiredObject{}
		if err := proto.Unmarshal(told.Spec, have); err != nil {
			return err
		}
		spec, err := accountSpec(ctx, q, a)
		if err != nil || proto.Equal(have, spec) {
			return err
		}
		generation, err := q.TouchHostingAccount(ctx, db.TouchHostingAccountParams{ID: id, Now: s.cfg.Now()})
		if err != nil {
			return err
		}
		// The stream that is opening reads it afterwards.
		_, err = nodes.Put(ctx, q, node, nodes.Object{Kind: nodes.KindAccount, ID: id, Generation: generation, Spec: spec})
		return err
	})
}

func parseID(s string) (uuid.UUID, bool) {
	id, err := uuid.Parse(s)
	return id, err == nil
}

// accountDeleted runs when the account's server confirms that it removed
// the account.
func (s *Service) accountDeleted(ctx context.Context, q *db.Queries, id uuid.UUID, now time.Time) error {
	_, err := q.MarkHostingAccountDeleted(ctx, db.MarkHostingAccountDeletedParams{ID: id, Now: now})
	return err
}

// accountSpec is what the account's server needs: its user, its limits,
// its SSH keys and its FTP accounts.
func accountSpec(ctx context.Context, q *db.Queries, a db.HostingAccount) (*agentv1.DesiredObject, error) {
	keys, err := q.ListAccountSshKeys(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	ftps, err := q.ListFtpAccounts(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	may, err := plans.OfProject(ctx, q, a.ID)
	if err != nil {
		return nil, err
	}
	if !may.Allows(plans.SSH) {
		keys = nil // they stay in the panel, for when it may again
	}
	isNew, err := plans.Newcomer(ctx, q, a.ID)
	if err != nil {
		return nil, err
	}
	panel := ""
	if a.SuspendedAt != nil {
		if panel, err = q.PanelOfProject(ctx, a.ID); err != nil {
			return nil, err
		}
	}
	// Kinds without a column of their own, 0 for no limit.
	n := func(k plans.Kind) uint64 { most, _ := may.Most(k); return most }
	return &agentv1.DesiredObject{Spec: &agentv1.DesiredObject_Account{Account: &agentv1.AccountSpec{
		SshKeys: accountSSHKeys(keys), FtpAccounts: accountFTP(ftps), OldHome: a.OldHome,
		Held: a.Held, Arriving: a.Arriving, Suspended: a.SuspendedAt != nil, Panel: panel, Closely: isNew, OfCustomer: a.CustomerID != nil,
		Name: a.Name,
		Uid:  uint32(a.Uid), //nolint:gosec // from the reserved range, checked by the database sequence
		Limits: &agentv1.AccountLimits{
			CpuPercent:     uint32(a.CpuPercent),  //nolint:gosec // checked against the limit ranges
			MemoryMaxBytes: uint64(a.MemoryBytes), //nolint:gosec // checked against the limit ranges
			TasksMax:       uint32(a.Processes),   //nolint:gosec // checked against the limit ranges
			DiskMaxBytes:   uint64(a.DiskBytes),   //nolint:gosec // never negative

			DiskBytesPerSecond:      n(plans.DiskSpeed),
			DiskOperationsPerSecond: uint32(n(plans.DiskOperations)), //nolint:gosec // checked against its range
			NetworkBitsPerSecond:    n(plans.NetworkSpeed),
			PhpRequests:             uint32(n(plans.PHPRequests)),         //nolint:gosec // as above
			DatabaseConnections:     uint32(n(plans.DatabaseConnections)), //nolint:gosec // as above
			NoDirectMail:            !may.Allows(plans.DirectMail),
			// What goes with every plan: nobody attacks others from here, or fills
			// the kernel's table of connections, which all share.
			FewNewConnections: a.PlanID != nil,
		},
	}}}, nil
}

// limits are an account's resource limits.
type limits struct {
	cpuPercent  int32
	memoryBytes int64
	processes   int32
	// diskBytes is 0 for no limit.
	diskBytes int64
}

var defaultLimits = limits{
	cpuPercent:  account.DefaultCPUPercent,
	memoryBytes: account.DefaultMemoryBytes,
	processes:   account.DefaultProcesses,
}

// factsOf reads what a server said of itself; nothing where that cannot be
// read, which counts as a server of unknown size.
func factsOf(b []byte) *nodev1.NodeFacts {
	f := &nodev1.NodeFacts{}
	if (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(b, f) != nil {
		f.Reset()
	}
	return f
}

// wholeServer is the limits of an account that may use the whole server:
// every CPU, all the memory, the most processes. ok is false if the server
// has not reported its size.
func wholeServer(f *nodev1.NodeFacts) (l limits, ok bool) {
	if f.GetCpus() <= 0 || f.GetMemoryBytes() == 0 {
		return defaultLimits, false
	}
	cpu := min(int64(f.GetCpus())*100, account.MaxCPUPercent)
	mem := min(max(f.GetMemoryBytes(), account.MinMemoryBytes), account.MaxMemoryBytes)
	return limits{
		cpuPercent:  int32(max(cpu, account.MinCPUPercent)), //nolint:gosec // within the limit ranges
		memoryBytes: int64(mem),                             //nolint:gosec // within the limit ranges
		processes:   account.MaxProcesses,
	}, true
}

// defaultsFor returns the default limits of a new account on node. On a
// personal server, each account is a project of the owner, so it may use
// the whole server (P1 plan, decision D1); elsewhere accounts share their
// server and get the standard limits.
func defaultsFor(ctx context.Context, q *db.Queries, servers []server, node uuid.UUID) (limits, error) {
	inst, err := q.GetInstallation(ctx)
	if err != nil {
		return defaultLimits, fmt.Errorf("read the setup profile: %w", err)
	}
	if inst.Profile != setup.ProfilePersonalServer {
		return defaultLimits, nil
	}
	for _, sv := range servers {
		if sv.ID != node {
			continue
		}
		l, _ := wholeServer(factsOf(sv.Facts))
		return l, nil
	}
	return defaultLimits, nil
}

// limitsFrom checks the limits in a request. A field left at zero takes
// its value from base.
func limitsFrom(m *hostingv1.Limits, base limits) (limits, error) {
	l := base
	if v := m.GetCpuPercent(); v != 0 {
		if v < account.MinCPUPercent || v > account.MaxCPUPercent {
			return l, errors.New("CPU must be between 10% and 6400% of one core")
		}
		l.cpuPercent = int32(v)
	}
	if v := m.GetMemoryBytes(); v != 0 {
		if v < account.MinMemoryBytes || v > account.MaxMemoryBytes {
			return l, errors.New("memory must be between 128 MiB and 256 GiB")
		}
		l.memoryBytes = int64(v)
	}
	if v := m.GetProcesses(); v != 0 {
		if v < account.MinProcesses || v > account.MaxProcesses {
			return l, errors.New("processes must be between 10 and 10,000")
		}
		l.processes = int32(v)
	}
	if m != nil && m.DiskBytes != nil {
		v := m.GetDiskBytes()
		if v != 0 && (v < account.MinDiskBytes || v > account.MaxDiskBytes) {
			return l, errors.New("disk space must be between 256 MiB and 1 PiB, or 0 for no limit")
		}
		l.diskBytes = int64(v)
	}
	return l, nil
}

func (l limits) message() *hostingv1.Limits {
	return &hostingv1.Limits{
		CpuPercent:  uint32(l.cpuPercent),     //nolint:gosec // checked against the limit ranges
		MemoryBytes: uint64(l.memoryBytes),    //nolint:gosec // checked against the limit ranges
		Processes:   uint32(l.processes),      //nolint:gosec // checked against the limit ranges
		DiskBytes:   new(uint64(l.diskBytes)), //nolint:gosec // never negative
	}
}

func (l limits) details() map[string]string {
	return map[string]string{
		"cpu_percent":  strconv.Itoa(int(l.cpuPercent)),
		"memory_bytes": strconv.FormatInt(l.memoryBytes, 10),
		"processes":    strconv.Itoa(int(l.processes)),
		"disk_bytes":   strconv.FormatInt(l.diskBytes, 10),
	}
}

// accountState works out what the console shows for an account.
func accountState(r db.ListHostingAccountsRow) (state hostingv1.AccountState, reason, message string) {
	switch {
	case r.RemovedAt != nil:
		return hostingv1.AccountState_ACCOUNT_STATE_REMOVING, "", ""
	case r.NodeRemovedAt != nil:
		return hostingv1.AccountState_ACCOUNT_STATE_SERVER_REMOVED, "", ""
	case r.LeavingSince != nil:
		return hostingv1.AccountState_ACCOUNT_STATE_LAST_BACKUP, "", ""
	case r.Held && (r.State != "failed" || r.ObservedGeneration < r.Generation):
		if r.Restoring {
			return hostingv1.AccountState_ACCOUNT_STATE_RESTORING, "", ""
		}
		return hostingv1.AccountState_ACCOUNT_STATE_DATA_MISSING, "", ""
	case !r.Placed:
		return hostingv1.AccountState_ACCOUNT_STATE_WAITING, "", ""
	case r.ObservedGeneration < r.Generation:
		return hostingv1.AccountState_ACCOUNT_STATE_APPLYING, "", ""
	}
	if r.SuspendedAt != nil && r.State != "failed" {
		return hostingv1.AccountState_ACCOUNT_STATE_SUSPENDED, "", ""
	}
	switch r.State {
	case "ready":
		return hostingv1.AccountState_ACCOUNT_STATE_READY, "", ""
	case "degraded":
		return hostingv1.AccountState_ACCOUNT_STATE_DEGRADED, r.Reason, r.Message
	case "failed":
		return hostingv1.AccountState_ACCOUNT_STATE_FAILED, r.Reason, r.Message
	default:
		return hostingv1.AccountState_ACCOUNT_STATE_APPLYING, "", ""
	}
}

func accountMessage(r db.ListHostingAccountsRow, p *auth.Principal, why []db.ListSuspensionsRow) *hostingv1.Account {
	state, reason, msg := accountState(r)
	limited := disksLimited(r.QuotasReport)
	var disk *hostingv1.AccountDisk
	if limited && r.DiskUsed >= 0 {
		disk = &hostingv1.AccountDisk{
			UsedBytes: uint64(r.DiskUsed), Files: uint64(r.Files), FilesLimit: uint64(r.FilesLimit), //nolint:gosec // never negative
			At: timestamppb.New(r.MeasuredAt),
		}
		if r.DiskBytes == 0 {
			disk.FilesLimit = 0 // what the disk has left
		}
	}
	return &hostingv1.Account{
		SoldIn:     r.SoldIn,
		Suspension: suspensionOf(why),

		Id:       r.ID.String(),
		Name:     r.Name,
		Uid:      uint32(r.Uid), //nolint:gosec // from the reserved range
		Home:     account.Home(r.Name),
		NodeId:   r.NodeID.String(),
		NodeName: r.NodeName,
		Limits: limits{
			cpuPercent:  r.CpuPercent,
			memoryBytes: r.MemoryBytes,
			processes:   r.Processes,
			diskBytes:   r.DiskBytes,
		}.message(),
		State:     state,
		Reason:    reason,
		Message:   msg,
		CreatedAt: timestamppb.New(r.CreatedAt),
		UpdatedAt: timestamppb.New(r.UpdatedAt),

		RemovalProblem: r.RemovalProblem,
		Disk:           disk,
		DiskLimited:    limited,

		CustomerId: idText(r.CustomerID), CustomerName: stringOf(r.CustomerName), Permissions: permissionsIn(r, p),
		PlanId: idText(r.PlanID), PlanName: stringOf(r.PlanName),
		ResellerId: idText(r.ResellerID), ResellerName: r.ResellerName,
	}
}

func idText(id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	return id.String()
}

func stringOf(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// permissionsIn returns what somebody may do in a project, from their roles on
// the staff, in the customer that has it, and in the project itself.
func permissionsIn(r db.ListHostingAccountsRow, p *auth.Principal) []string {
	var out []string
	for _, perm := range []string{
		auth.PermHostingRead, auth.PermHostingManage, auth.PermBackupsTake, auth.PermProjectsMake, auth.PermProjectsManage, auth.PermPeopleRead, auth.PermPeopleManage, auth.PermBillingRead, auth.PermBillingManage, auth.PermTermsAgree, auth.PermProgramsManage,
	} {
		theirs := p.CanThere(perm) || auth.CustomerCan(r.CustomerRole, perm) || auth.GuestCan(r.GuestRole, perm)
		if p.Can(perm) || theirs && (r.SuspendedAt == nil || auth.WhileSuspended(perm, r.SuspendedByStaff)) ||
			auth.ResellerCan(r.ResellerRole, perm) && (!r.SuspendedByOthers || auth.ResellerWhileSuspended(perm, r.SuspendedByHost)) {
			out = append(out, perm)
		}
	}
	return out
}

// disksLimited says whether a server holds its projects to their disk space,
// from what it said of its quotas.
func disksLimited(report []byte) bool {
	r := &agentv1.QuotasReport{}
	return proto.Unmarshal(report, r) == nil && r.GetOn()
}

// server is a web server that can take new accounts.
type server struct {
	db.WebServersRow
	online bool
}

// webServers returns the servers that can take new accounts, in the order
// Innkeeper chooses them: online first, then the fewest accounts, then the
// first to join (ADR-0013).
func (s *Service) webServers(ctx context.Context, q *db.Queries) ([]server, error) {
	rows, err := q.WebServers(ctx)
	if err != nil {
		return nil, err
	}
	now := s.cfg.Now()
	out := make([]server, len(rows))
	for i, r := range rows {
		out[i] = server{WebServersRow: r, online: r.LastSeenAt != nil && now.Sub(*r.LastSeenAt) < nodes.OnlineWindow}
	}
	slices.SortStableFunc(out, func(a, b server) int {
		if a.online != b.online {
			if a.online {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(a.Accounts, b.Accounts); c != 0 {
			return c
		}
		return a.EnrolledAt.Compare(b.EnrolledAt)
	})
	return out, nil
}

func (s *Service) fail(ctx context.Context, what string, err error) error {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce
	}
	s.log.ErrorContext(ctx, what, "error", err)
	return connect.NewError(connect.CodeInternal, "internal error")
}
