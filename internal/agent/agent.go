// SPDX-License-Identifier: AGPL-3.0-only

// Package agent is innkeeperd, the node agent that runs on every server.
//
// The agent dials out to the control plane, receives desired state and
// reports status (ADR-0003, ADR-0004). It joins the installation with a
// join token, then keeps a stream open to the control plane (ADR-0012). On
// that stream it receives the node's desired state, saves it, applies it
// with one reconciler per kind of object, and reports what it did
// (ADR-0013).
package agent

import (
	"context"
	"crypto/ecdsa"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1/agentv1connect"
	"github.com/yacineoualid/innkeeper/internal/agent/mailserver"
	"github.com/yacineoualid/innkeeper/internal/agent/runtimes"
	"github.com/yacineoualid/innkeeper/internal/agent/webstack"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/container"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
	"github.com/yacineoualid/innkeeper/internal/hosting/ftp"
	"github.com/yacineoualid/innkeeper/internal/hosting/installation"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/pki"
	"github.com/yacineoualid/innkeeper/internal/version"
)

// DefaultStateDir is where the agent keeps its state.
const DefaultStateDir = "/var/lib/innkeeper/agent"

const (
	// defaultPollInterval is how often an agent that cannot connect checks
	// its state directory for a new identity.
	defaultPollInterval = 5 * time.Second
	// defaultHeartbeat applies if the control plane names no interval.
	defaultHeartbeat = 30 * time.Second
	// welcomeTimeout is how long the agent waits for the control plane's
	// welcome.
	welcomeTimeout = 30 * time.Second
	// Reconnection delays: one second, doubling up to a minute.
	minBackoff = time.Second
	maxBackoff = time.Minute
)

// Config configures the agent.
type Config struct {
	// StateDir holds the node key, certificates and cached desired state.
	StateDir string
	// Facts collects the node's facts; nil reads them from the root file
	// system.
	Facts func() Facts
	// Now is the clock for certificate renewal; nil means time.Now.
	Now func() time.Time
	// PollInterval is how often the agent checks its state directory while
	// it waits to be joined; zero means five seconds.
	PollInterval time.Duration
	// Reconcilers apply objects, by kind; nil means the real ones.
	Reconcilers map[string]Reconciler
	// ResyncInterval is how often every object is reconciled again; zero
	// means ten minutes.
	ResyncInterval time.Duration
	// RetryInterval is how soon a failed object is tried again; zero means
	// one minute.
	RetryInterval time.Duration
	// background is the default configuration's own work beside that.
	background []func(ctx context.Context)
}

// Agent is the node agent.
type Agent struct {
	cfg Config
	log *slog.Logger
}

// New returns an agent.
func New(cfg Config, log *slog.Logger) *Agent {
	if cfg.StateDir == "" {
		cfg.StateDir = DefaultStateDir
	}
	if cfg.Facts == nil {
		looks := newSystemLooks()
		cfg.Facts = func() Facts {
			f := CollectFacts(os.DirFS("/"))
			f.Updates = looks.last()
			return f
		}
		cfg.background = append(cfg.background, looks.run)
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.PollInterval == 0 {
		cfg.PollInterval = defaultPollInterval
	}
	if cfg.Reconcilers == nil {
		dbs, web := newDatabases(), newSites()
		var php func(context.Context, string) (string, error)
		if st, ok := web.web.(*webstack.Stack); ok {
			php = st.EnsureCLI
		}
		procs, accts := newProcesses(php), newAccounts()
		accts.checks = newFileChecks(accts.files, procs.units)
		apps := newContainerApps(procs.guardPorts, procs.ports)
		procs.pages, apps.pages = web.emptyPages, web.emptyPages
		if m, ok := procs.runtimes.(*runtimes.Manager); ok {
			accts.backups = newBackups(m.EnsureTool, dbs)
			accts.backups.webGroup = web.webGroupID
			for _, f := range []string{nodeFile, keyPairFile, caFile} {
				accts.backups.identity = append(accts.backups.identity, filepath.Join(cfg.StateDir, f))
			}
			accts.restores = newRestores(accts.backups, web, procs, apps)
			accts.restores.settled = accts.isMade
			accts.old = newOldServers(cfg.StateDir)
			accts.moves = newMoves(accts.restores, accts.old, cfg.StateDir)
			accts.compares, accts.oldTasks = newComparisons(accts.old), newOldTasks(accts.old)
			accts.oldTasks.ours = accts.compares.ours
			accts.written = &writtenCount{files: filesInCage(accts.systemd), databases: dbs, live: func(project, id string) bool {
				_, _, ok := accts.restores.liveMailbox(project, id)
				return ok
			}, factsOf: func(project string) (uint32, bool) {
				f, ok := accts.backups.factsOf(project)
				return f.UID, ok
			}}
		}
		fw, disks := newFirewall(), newQuotas()
		installs := newInstallations(procs, web, dbs)
		installs.left = disks.left
		mailer := newMail(cfg.StateDir)
		mailer.publish = web.serveMail
		fw.insideChanged = accts.limitOutbound
		accts.changed, accts.forgetMail, accts.closePHP = disks.changed, mailer.server.Forget, web.web.CloseSockets
		if accts.restores != nil {
			accts.moves.forgetMail = mailer.server.Forget
			if s, ok := mailer.server.(*mailserver.Server); ok {
				accts.restores.mailbox, accts.compares.count, accts.written.messages = s.Return, s.Count, s.CountSince
				accts.moves.image, accts.moves.fetching = mailer.fetches.image, mailer.fetches.goesOn
				mailer.fetches.moving = accts.moves.goesOn
			}
			if w, ok := web.webmail.(boxKeeper); ok {
				accts.restores.webmail = w
			}
			accts.backups.keep = accts.restores.keepWebmail
		}
		cfg.Reconcilers = map[string]Reconciler{
			account.Kind: accts, edgeapi.Kind: newEdge(), site.Kind: web,
			database.Kind: dbs, database.UserKind: dbs, database.ToolsKind: toolsReconciler{web},
			process.Kind:   procs,
			container.Kind: apps,

			installation.Kind: installs,
			FirewallKind:      fw,
			GuardKind:         newGuard(fw.sshPorts),
			QuotasKind:        disks,
			VirusScannerKind:  newVirusScanner(accts.checks),
			zone.Kind:         newZones(),
			post.ServerKind:   mailer,
			post.DomainKind:   mailer,
			ftp.ServerKind:    newFTPServer(accts.systemd, cfg.StateDir),
		}
	}
	if cfg.ResyncInterval == 0 {
		cfg.ResyncInterval = defaultResync
	}
	if cfg.RetryInterval == 0 {
		cfg.RetryInterval = defaultRetry
	}
	return &Agent{cfg: cfg, log: log}
}

// errIdentityChanged ends a stream when the server joined again.
var errIdentityChanged = errors.New("the server joined again")

// Run runs the agent until ctx is cancelled: it waits to be joined, then
// keeps a stream open to the control plane, reconnecting when it breaks.
func (a *Agent) Run(ctx context.Context) error {
	facts := a.cfg.Facts()
	a.log.Info("agent starting",
		"hostname", facts.Hostname,
		"os", facts.OS.PrettyName,
		"kernel", facts.Kernel,
		"cgroup_v2", facts.CgroupV2,
		"supported", facts.Supported,
		"state_dir", a.cfg.StateDir,
	)
	for _, p := range facts.Problems {
		a.log.Warn("node check failed", "problem", p)
	}

	var retry backoff
	var waiting string // the reason last logged, so a wait is logged once
	var nw *nodeWorker
	defer func() {
		if nw != nil {
			nw.stop()
		}
	}()
	for ctx.Err() == nil {
		id, err := LoadIdentity(a.cfg.StateDir)
		if err != nil {
			if msg := err.Error(); msg != waiting {
				waiting = msg
				a.log.Warn("waiting to be joined", "reason", msg)
			}
			sleep(ctx, a.cfg.PollInterval)
			continue
		}
		waiting = ""
		if a.cfg.Now().After(id.Cert.NotAfter) {
			a.log.Error("the node certificate has expired: remove the server in the console, then join it again with innkeeperd join --force",
				"node", id.NodeID, "expired", id.Cert.NotAfter)
			a.waitForNewIdentity(ctx, id.NodeID)
			continue
		}

		if nw == nil || nw.node != id.NodeID {
			if nw != nil {
				nw.stop()
			}
			nw = a.startWorker(ctx, id.NodeID)
		}
		connected, err := a.session(ctx, id, nw.w)
		if connected {
			retry.reset()
		}
		a.afterSession(ctx, id, err, &retry)
	}
	a.log.Info("agent stopped")
	return nil
}

// nodeWorker is the worker that applies one node's desired state.
type nodeWorker struct {
	node uuid.UUID
	w    *worker
	stop func()
}

// startWorker loads the node's desired state and starts applying it, even
// before the control plane answers (ADR-0003 §5).
func (a *Agent) startWorker(ctx context.Context, node uuid.UUID) *nodeWorker {
	d, err := loadDesired(a.cfg.StateDir, node)
	switch {
	case errors.Is(err, errOtherNode):
		a.log.Warn(err.Error())
	case err != nil:
		a.log.Error("cannot read the saved desired state; starting without it", "error", err)
	default:
		a.log.Info("loaded the desired state", "revision", d.revision, "objects", len(d.objects))
	}
	w := newWorker(d, a.cfg.Reconcilers, a.cfg.ResyncInterval, a.cfg.RetryInterval, a.log)
	w.connect()
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() { w.run(ctx) })
	wg.Go(func() { w.metrics.run(ctx) })
	wg.Go(func() { w.signIns.run(ctx) })
	wg.Go(func() { w.updates.background(ctx) })
	for _, run := range a.cfg.background {
		wg.Go(func() { run(ctx) })
	}
	// One that is there for several kinds, such as the mail server's, works once for all.
	var working []backgrounder
	for _, r := range a.cfg.Reconcilers {
		if b, ok := r.(backgrounder); ok && !slices.Contains(working, b) {
			working = append(working, b)
			wg.Go(func() { b.background(ctx) })
		}
	}
	return &nodeWorker{node: node, w: w, stop: func() { cancel(); wg.Wait() }}
}

// afterSession waits as the way a stream ended calls for.
func (a *Agent) afterSession(ctx context.Context, id *Identity, err error, retry *backoff) {
	if ctx.Err() != nil {
		return
	}
	switch code := connect.CodeOf(err); {
	case errors.Is(err, errIdentityChanged):
		a.log.Info("the server joined again; reconnecting as the new node")
	case code == connect.CodePermissionDenied || code == connect.CodeUnauthenticated:
		a.log.Error("the control plane refused this server; if it was removed, join it again with innkeeperd join --force",
			"node", id.NodeID, "error", err)
		a.waitForNewIdentity(ctx, id.NodeID)
		retry.reset()
	default:
		d := retry.next()
		a.log.Warn("lost the connection to the control plane", "address", id.Address, "error", err, "retry_in", d.Round(time.Millisecond))
		sleep(ctx, d)
	}
}

// waitForNewIdentity waits until the state directory names another node.
func (a *Agent) waitForNewIdentity(ctx context.Context, old uuid.UUID) {
	for ctx.Err() == nil {
		if id, err := readNodeFile(a.cfg.StateDir); err == nil && id.NodeID != old {
			return
		}
		sleep(ctx, a.cfg.PollInterval)
	}
}

// session runs one stream. connected reports whether the control plane
// welcomed the agent.
func (a *Agent) session(ctx context.Context, id *Identity, w *worker) (connected bool, err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	current := &keyPair{}
	current.set(id.Key, id.Cert)
	client := newHTTPClient(nodeTLSConfig(id, current))
	defer client.CloseIdleConnections()
	svc := agentv1connect.NewAgentServiceClient(newClient(client, id.Address))

	stream, err := svc.Connect(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = stream.Close() }()
	// Requests that ask for a tunnel open it on this connection, for as
	// long as the stream lasts (ADR-0022, decision 6).
	tunnels := withTunnels(ctx, tunnelOpener{base: ctx, open: func(ctx context.Context, requestID string) (tunnel, error) {
		t, err := svc.Tunnel(ctx)
		if err != nil {
			return nil, err
		}
		if err := t.Send(&agentv1.TunnelRequest{RequestId: requestID}); err != nil {
			_ = t.Close()
			return nil, err
		}
		return t, nil
	}})
	msgs := make(chan *agentv1.ConnectResponse)
	errc := make(chan error, 1)
	go func() {
		for {
			m, err := stream.Receive()
			if err != nil {
				if errors.Is(err, io.EOF) {
					err = errors.New("the control plane closed the stream")
				}
				errc <- err
				return
			}
			select {
			case msgs <- m:
			case <-ctx.Done():
				return
			}
		}
	}()
	// A failed send says little: the reason arrives on the receive side.
	sendErr := func(err error) error {
		select {
		case rerr := <-errc:
			return rerr
		case <-time.After(5 * time.Second):
			return err
		}
	}

	facts := a.cfg.Facts()
	if err := stream.Send(&agentv1.ConnectRequest{Message: &agentv1.ConnectRequest_Hello{Hello: &agentv1.Hello{
		AgentVersion:    version.Version,
		Facts:           facts.Proto(),
		DesiredRevision: w.desired.Revision(),
	}}}); err != nil {
		return false, sendErr(err)
	}
	var welcome *agentv1.Welcome
	timer := time.NewTimer(welcomeTimeout)
	defer timer.Stop()
	select {
	case m := <-msgs:
		if welcome = m.GetWelcome(); welcome == nil {
			return false, errors.New("the control plane did not start with a welcome")
		}
	case err := <-errc:
		return false, err
	case <-timer.C:
		return false, errors.New("no welcome from the control plane within 30 seconds")
	case <-ctx.Done():
		return false, ctx.Err()
	}
	interval := welcome.GetHeartbeatInterval().AsDuration()
	if interval <= 0 {
		interval = defaultHeartbeat
	}
	a.log.Info("connected to the control plane", "node", id.NodeID, "address", id.Address,
		"control_plane_version", welcome.GetControlPlaneVersion(), "heartbeat", interval)

	if err := noteConnected(a.cfg.StateDir, welcome.GetControlPlaneVersion(), a.cfg.Now()); err != nil {
		a.log.Warn("cannot note that the control plane answered", "error", err)
	}

	a.renewIfDue(ctx, svc, id, current)
	// The control plane may have missed statuses while the stream was down.
	w.resendAll()
	w.metrics.wake()
	w.signIns.wake()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	heartbeat := &agentv1.ConnectRequest{Message: &agentv1.ConnectRequest_Heartbeat{Heartbeat: &agentv1.Heartbeat{}}}
	for {
		select {
		case <-ticker.C:
			if err := stream.Send(heartbeat); err != nil {
				return true, sendErr(err)
			}
			if f := a.cfg.Facts(); !reflect.DeepEqual(f, facts) {
				facts = f
				if err := stream.Send(&agentv1.ConnectRequest{Message: &agentv1.ConnectRequest_FactsChanged{
					FactsChanged: &agentv1.FactsChanged{Facts: f.Proto()},
				}}); err != nil {
					return true, sendErr(err)
				}
				a.log.Info("reported new facts")
			}
			a.renewIfDue(ctx, svc, id, current)
			if n, err := readNodeFile(a.cfg.StateDir); err == nil && n.NodeID != id.NodeID {
				return true, errIdentityChanged
			}
		case m := <-msgs:
			if req := m.GetRequest(); req != nil {
				w.requests.start(tunnels, req)
				continue
			}
			ds := m.GetDesiredState()
			if ds == nil {
				a.log.Debug("ignored a message from the control plane", "message", m)
				continue
			}
			keys, err := w.desired.apply(ds)
			if err != nil {
				// Applied in memory, but not acknowledged: after a restart
				// the control plane sends it again.
				a.log.Error("cannot save the desired state", "error", err)
			} else if err := stream.Send(&agentv1.ConnectRequest{Message: &agentv1.ConnectRequest_DesiredAck{
				DesiredAck: &agentv1.DesiredAck{Revision: ds.GetRevision()},
			}}); err != nil {
				return true, sendErr(err)
			}
			if len(keys) > 0 || ds.GetReplace() {
				a.log.Info("received desired state", "revision", ds.GetRevision(), "objects", len(keys),
					"replace", ds.GetReplace(), "synced", ds.GetSynced())
			}
			if left := w.desired.takeLeft(); len(left) > 0 {
				a.log.Warn("the control plane does not know these, as its database is older than they are: they stay on the server, but are no longer managed", "objects", left)
			}
			w.enqueue(keys...)
		case resp := <-w.requests.answers:
			if err := stream.Send(&agentv1.ConnectRequest{Message: &agentv1.ConnectRequest_Response{Response: resp}}); err != nil {
				return true, sendErr(err)
			}
		case <-w.metrics.ready:
			for r := w.metrics.report(); r != nil; r = w.metrics.report() {
				if err := stream.Send(&agentv1.ConnectRequest{Message: &agentv1.ConnectRequest_Metrics{Metrics: r}}); err != nil {
					return true, sendErr(err)
				}
				w.metrics.sent(r)
			}
		case <-w.signIns.ready:
			for r := w.signIns.take(); r != nil; r = w.signIns.take() {
				if err := stream.Send(&agentv1.ConnectRequest{Message: &agentv1.ConnectRequest_SignIns{SignIns: r}}); err != nil {
					w.signIns.putBack(r)
					return true, sendErr(err)
				}
			}
		case <-w.report:
			for _, st := range w.takeUnsent() {
				if err := stream.Send(&agentv1.ConnectRequest{Message: &agentv1.ConnectRequest_ObjectStatus{ObjectStatus: st}}); err != nil {
					return true, sendErr(err)
				}
			}
		case err := <-errc:
			return true, err
		case <-ctx.Done():
			_ = stream.CloseSend()
			return true, ctx.Err()
		}
	}
}

// renewIfDue renews the node certificate once two thirds of its lifetime
// has passed (ADR-0012). A failure is retried at the next heartbeat.
func (a *Agent) renewIfDue(ctx context.Context, svc agentv1connect.AgentServiceClient, id *Identity, current *keyPair) {
	if !renewalDue(id.Cert, a.cfg.Now()) {
		return
	}
	key, err := pki.NewKey()
	if err != nil {
		a.log.Error("cannot make a key", "error", err)
		return
	}
	csr, err := pki.CertificateRequest(key, id.NodeID.String())
	if err != nil {
		a.log.Error("cannot make a certificate request", "error", err)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := svc.RenewCertificate(ctx, &agentv1.RenewCertificateRequest{CertificateRequest: csr})
	if err != nil {
		a.log.Warn("cannot renew the node certificate; will try again", "expires", id.Cert.NotAfter, "error", err)
		return
	}
	cert, err := checkCertificate(res.GetCertificate(), id.CA, key, id.NodeID)
	if err != nil {
		a.log.Error("refused the renewed certificate", "error", err)
		return
	}
	// The control plane now expects the new certificate, so use it even if
	// it cannot be saved.
	id.Key, id.Cert = key, cert
	current.set(key, cert)
	if err := saveKeyPair(a.cfg.StateDir, key, cert); err != nil {
		a.log.Error("cannot save the renewed certificate; after a restart this server must be joined again "+
			"once the old certificate expires", "expires", cert.NotAfter, "error", err)
		return
	}
	a.log.Info("renewed the node certificate", "until", cert.NotAfter)
}

// renewalDue reports whether two thirds of cert's lifetime has passed.
func renewalDue(cert *x509.Certificate, now time.Time) bool {
	lifetime := cert.NotAfter.Sub(cert.NotBefore)
	return !now.Before(cert.NotBefore.Add(lifetime * 2 / 3))
}

// keyPair is the certificate that new connections present, replaced on
// renewal.
type keyPair struct {
	mu   sync.Mutex
	cert *tls.Certificate
}

func (k *keyPair) set(key *ecdsa.PrivateKey, cert *x509.Certificate) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.cert = &tls.Certificate{Certificate: [][]byte{cert.Raw}, PrivateKey: key, Leaf: cert}
}

func (k *keyPair) get() *tls.Certificate {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.cert
}

// nodeTLSConfig trusts only the installation's CA and presents the node's
// certificate.
func nodeTLSConfig(id *Identity, current *keyPair) *tls.Config {
	roots := x509.NewCertPool()
	roots.AddCert(id.CA)
	host, _, _ := net.SplitHostPort(id.Address)
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		RootCAs:    roots,
		ServerName: host,
		GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			return current.get(), nil
		},
	}
}

// backoff is the reconnection delay: it doubles from minBackoff to
// maxBackoff, and each delay is cut by up to half at random so that nodes
// do not reconnect all at once.
type backoff struct{ attempts int }

func (b *backoff) next() time.Duration {
	d := maxBackoff
	if b.attempts < 6 {
		d = min(minBackoff<<b.attempts, maxBackoff)
	}
	b.attempts++
	return d/2 + rand.N(d/2+1) //nolint:gosec // jitter needs no secure randomness
}

func (b *backoff) reset() { b.attempts = 0 }

// sleep waits for d or until ctx is cancelled.
func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
	case <-ctx.Done():
	}
}
