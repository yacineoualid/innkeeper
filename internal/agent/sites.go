// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/dbtools"
	"github.com/yacineoualid/innkeeper/internal/agent/webmail"
	"github.com/yacineoualid/innkeeper/internal/agent/webstack"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/edge/visit"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

// SiteEdge is the part of the edge's control API the site reconciler uses;
// *edgeapi.Client is one.
type SiteEdge interface {
	Routes(ctx context.Context) ([]edgeapi.Route, error)
	PutRoutes(ctx context.Context, routes []edgeapi.Route) error
	EmptyCache(ctx context.Context, site string) error
	EmptyAccountCache(ctx context.Context, account uint32) error
	// Bring has it use a certificate from another server, and ForgetBrought
	// forgets those of a project.
	Bring(ctx context.Context, b edgeapi.Brought) error
	ForgetBrought(ctx context.Context, owner string) error
}

// Modes of a site's directories (ADR-0017, ADR-0020): the web servers'
// group may pass through sites/ and sites/<name>/ and read public/, whose
// setgid bit gives new files and directories that group.
const (
	sitesDirMode = 0o710
	publicMode   = 0o2750
)

// sites applies site objects (ADR-0020): it makes each site's document
// root in its account's home, and gives the edge the routing table of every
// site on the node.
type sites struct {
	edge SiteEdge
	// web installs and configures Apache and PHP for PHP sites (ADR-0021).
	web   WebStack
	users Users
	// root is where the file system starts: "/" on a server, a temporary
	// directory in tests.
	root string
	// fchown sets an open file's owner; tests replace it, as only root can
	// give files away.
	fchown func(fd, uid, gid int) error
	// objects returns the node's desired objects of a kind (useDesired).
	objects func(kind string) []*agentv1.DesiredObject
	// systemd runs the PHP-FPM masters; background stops idle ones.
	systemd Systemd
	log     *slog.Logger
	// tools installs the database tools' files (ADR-0023, decision 7),
	// which Apache serves with the sites.
	tools ToolsInstaller
	// webmail installs Roundcube, and what each project's webmail has (ADR-0039).
	webmail WebmailInstaller
	// removed is told of each site that is removed; nil in some tests.
	removed func(ctx context.Context, spec *agentv1.SiteSpec) error

	publishing sync.Mutex
	// syncing is held while Apache is given the sites, which mail asks for as well, and synced is when it last
	// got all of them without a problem.
	syncing sync.Mutex
	synced  time.Time
	// absent are the projects that Apache does not serve, as they were being put back
	// when it was last given the sites.
	absent atomic.Pointer[map[string]bool]

	// systemctl runs it; nil in some tests.
	systemctl func(ctx context.Context, args ...string) error

	mu sync.Mutex
	// filterIs says whether the filter for attacks was last turned on; nil before.
	filterIs *bool
	// applied is the generation of each site that was applied last, by ID.
	applied map[string]int64
}

// ToolsInstaller puts the database tools in place; *dbtools.Installer is
// one.
type ToolsInstaller interface {
	Ensure(ctx context.Context) error
}

// WebmailInstaller puts the projects' webmail in place; *webmail.Installer is one.
type WebmailInstaller interface {
	Ensure(ctx context.Context, projects []webmail.Project) error
}

// WebStack installs and configures Apache and the PHP versions that the
// server's PHP sites use (ADR-0021).
type WebStack interface {
	Ensure(ctx context.Context, phpVersions []string) error
	// Sync makes Apache's virtual hosts and the PHP-FPM pools match the
	// PHP sites and the database tools, if tools is set.
	// and the projects' webmail.
	Sync(ctx context.Context, sites []webstack.Site, tools *webstack.Tools, webmail ...webstack.Webmail) error
	// Relabel has the next Sync give the sites in a home their SELinux labels
	// again.
	Relabel(home string)
	// LabelPrepared gives a folder in an open one the labels that it needs as a
	// site's document root, before it takes that place.
	LabelPrepared(dir int, name string) error
	// StopIdle stops the PHP-FPM masters that have been idle long enough.
	StopIdle(ctx context.Context, now time.Time, work func(unit string) (bool, string, error)) error
	// CloseSockets keeps visitors from starting an account's PHP, until it is needed again.
	CloseSockets(ctx context.Context, account string) error
	// LogFile is where a PHP site's access or error log is.
	LogFile(account, site string, errorLog bool) (string, error)
}

// newSites returns the reconciler for a real server.
func newSites() *sites {
	var o OSRelease
	if b, err := os.ReadFile("/etc/os-release"); err == nil {
		o = parseOSRelease(string(b))
	}
	web := webstack.New(webstack.OS{ID: o.ID, IDLike: o.IDLike, VersionID: o.VersionID, Codename: o.VersionCodename})
	return &sites{
		edge: edgeapi.NewClient(edgeapi.DefaultSocket), web: web, users: shadowUsers{root: "/"}, root: "/", fchown: unix.Fchown,
		systemd: systemdManager{root: "/"}, log: slog.Default(), tools: dbtools.New(), webmail: webmail.New(),
		systemctl: func(ctx context.Context, args ...string) error { return run(ctx, "systemctl", args...) },
	}
}

// phpSites are the node's PHP sites, as Apache and PHP-FPM serve them.
func (s *sites) phpSites() []webstack.Site {
	var out []webstack.Site
	if s.objects == nil {
		return out
	}
	share := s.phpShare()
	oldHomes := map[string]string{}
	for _, o := range s.objects(account.Kind) {
		if a, bad := accountOf(o); bad == nil {
			oldHomes[a.GetName()] = a.GetOldHome()
		}
	}
	held := restingAccounts(s.objects)
	for _, o := range s.objects(site.Kind) {
		spec, bad := siteOf(o)
		if bad != nil || o.GetDeleted() || spec.GetKind() != site.KindPHP || held[spec.GetAccount()] {
			continue
		}
		php := spec.GetPhp()
		workers, _ := share(spec.GetAccount())
		st := webstack.Site{
			Account: spec.GetAccount(), UID: spec.GetUid(), Name: spec.GetName(), Root: spec.GetDocumentRoot(), OldHome: oldHomes[spec.GetAccount()],
			PHP: php.GetVersion(), MaxChildren: workers,
			Settings: site.PHPSettings{
				MemoryLimitMiB: int(php.GetMemoryLimitMib()), UploadMaxMiB: int(php.GetUploadMaxMib()),
				MaxExecutionSeconds: int(php.GetMaxExecutionSeconds()), DisplayErrors: php.GetDisplayErrors(),
			},
		}
		if r, _ := rulesOf(spec); r != nil {
			st.NotFoundPage, st.ForbiddenPage = r.Pages.NotFound, r.Pages.Forbidden
		}
		for _, d := range spec.GetDomains() {
			if d.GetRedirectTo() == "" {
				st.Hosts = append(st.Hosts, d.GetName())
			}
		}
		out = append(out, st)
	}
	return out
}

// phpShare returns how many PHP requests each account may work on at once, and
// how many places it has with Apache.
func (s *sites) phpShare() func(name string) (workers int, places *edgeapi.Places) {
	limits := map[string]*agentv1.AccountLimits{}
	for _, o := range s.objects(account.Kind) {
		if a := o.GetAccount(); a != nil && !o.GetDeleted() {
			limits[a.GetName()] = a.GetLimits()
		}
	}
	return func(name string) (int, *edgeapi.Places) {
		l := limits[name]
		workers := maxChildren(l.GetMemoryMaxBytes())
		places := atApache(name, workers)
		if most := int(l.GetPhpRequests()); most > 0 {
			workers, places.Most = min(workers, most), min(places.Most, most)
		}
		return workers, places
	}
}

// phpQueue is how many requests of an account may wait in PHP's own queue, so
// that a worker has the next one at once. All others wait in the edge, where
// they take no worker of Apache's, which serves everybody (ADR-0035,
// decision 11).
const phpQueue = 16

// atApache returns the places with Apache that somebody has with this many PHP
// workers.
func atApache(name string, workers int) *edgeapi.Places {
	return &edgeapi.Places{Project: name, Most: workers + phpQueue}
}

// maxChildren is a pool's worker limit, from its account's memory limit:
// a worker for every 64 MiB, between 2 and 32. The account's slice holds
// the real limit; this keeps a busy site from queuing in a pool that the
// memory could never serve.
func maxChildren(memoryBytes uint64) int {
	if memoryBytes == 0 {
		return 8
	}
	return min(max(int(memoryBytes/(64<<20)), 2), 32) //nolint:gosec // bounded above
}

// syncWeb is syncAll for the sites and the tools, which do without webmail if it cannot
// be had.
func (s *sites) syncWeb(ctx context.Context) error {
	noWebmail, err := s.syncAll(ctx)
	if noWebmail != nil && s.log != nil {
		s.log.Warn("there is no webmail", "error", noWebmail)
	}
	return err
}

// syncAll installs what the node's PHP sites, database tools and webmail need and
// makes Apache and the pools match them; with none left, it removes what
// they had. noWebmail says why there is no webmail.
func (s *sites) syncAll(ctx context.Context) (noWebmail, err error) {
	s.syncing.Lock()
	defer s.syncing.Unlock()
	if since := time.Since(s.synced); isOnlyAgain(ctx) && since >= 0 && since < lookedFor {
		return nil, nil
	}
	s.synced = time.Time{}
	held := map[string]bool{}
	if s.objects != nil {
		held = restingAccounts(s.objects)
	}
	if noWebmail, err = s.syncStack(ctx); err == nil {
		s.absent.Store(&held)
	}
	if noWebmail == nil && err == nil {
		s.synced = time.Now()
	}
	return noWebmail, err
}

func (s *sites) syncStack(ctx context.Context) (noWebmail, err error) {
	if s.web == nil {
		return nil, nil
	}
	sites, tools := s.phpSites(), s.databaseTools()
	versions := make([]string, 0, len(sites)+1)
	for _, st := range sites {
		versions = append(versions, st.PHP)
		if err := s.ensureSessions(st.Account, st.UID); err != nil {
			return nil, err
		}
	}
	if tools != nil {
		versions = append(versions, tools.PHP)
	}
	mail, projects, install, _ := s.webmails()
	for _, w := range mail {
		versions = append(versions, w.PHP)
	}
	if len(versions) > 0 {
		if err := s.web.Ensure(ctx, versions); err != nil {
			return nil, err
		}
	}
	// The sites do without webmail, if it cannot be had.
	if s.webmail != nil && install {
		if noWebmail = s.webmail.Ensure(ctx, projects); noWebmail != nil {
			mail = nil
		}
	}
	if tools != nil && s.tools != nil {
		if err := s.tools.Ensure(ctx); err != nil {
			return nil, fmt.Errorf("install the database tools: %w", err)
		}
	}
	return noWebmail, s.web.Sync(ctx, sites, tools, mail...)
}

// databaseTools is the node's database tools, if its desired state has
// them (ADR-0023, decision 7): on their host, with the default PHP version.
func (s *sites) databaseTools() *webstack.Tools {
	if s.objects == nil {
		return nil
	}
	for _, o := range s.objects(database.ToolsKind) {
		host := o.GetDatabaseTools().GetHost()
		if o.GetDeleted() || host == "" {
			continue
		}
		if h, err := site.CleanHost(host); err != nil || h != host {
			continue
		}
		return &webstack.Tools{Host: host, PHP: site.DefaultPHPVersion}
	}
	return nil
}

// toolsReconciler reconciles the node's database tools object: Apache serves the
// tools on their host, and the edge routes it. The site reconciler does
// the work, as it owns Apache, the pools and the edge's routing table.
type toolsReconciler struct{ s *sites }

func (t toolsReconciler) Apply(ctx context.Context, obj *agentv1.DesiredObject) Result {
	host := obj.GetDatabaseTools().GetHost()
	if h, err := site.CleanHost(host); err != nil || h != host {
		return failed("InvalidSpec", fmt.Sprintf("%q is not a host name", host))
	}
	if err := t.s.syncWeb(ctx); err != nil {
		return failed("DatabaseTools", "installing or configuring the database tools failed: "+err.Error())
	}
	if r := t.s.publish(ctx); r != nil {
		return *r
	}
	return ready()
}

// Delete takes the tools' route off the edge, then their virtual host and
// pool off Apache. Their files stay, for the next database.
func (t toolsReconciler) Delete(ctx context.Context, _ *agentv1.DesiredObject) Result {
	if r := t.s.publish(ctx); r != nil {
		return *r
	}
	if err := t.s.syncWeb(ctx); err != nil {
		return failed("DatabaseTools", "removing the database tools from Apache failed: "+err.Error())
	}
	return deleted()
}

// background stops PHP-FPM masters that have been idle for
// webstack.IdleAfter, checking every minute. Their sockets stay, so the
// next request starts them again.
func (s *sites) background(ctx context.Context) {
	if s.web == nil || s.systemd == nil || !s.systemd.Running() {
		return
	}
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			if err := s.web.StopIdle(ctx, now, webstack.PoolWork(ctx)); err != nil && s.log != nil {
				s.log.Warn("stop idle PHP-FPM masters", "error", err)
			}
			s.ensurePlugins()
			s.lookForWordPress(ctx)
		}
	}
}

// useDesired gives the reconciler every object of the node, to build the
// edge's whole routing table.
func (s *sites) useDesired(objects func(kind string) []*agentv1.DesiredObject) { s.objects = objects }

// siteOf checks a site spec again before it is used in paths.
func siteOf(obj *agentv1.DesiredObject) (*agentv1.SiteSpec, *Result) {
	spec := obj.GetSite()
	bad := func(msg string) (*agentv1.SiteSpec, *Result) {
		r := failed("BadSpec", msg)
		return nil, &r
	}
	switch {
	case spec == nil:
		return bad("the object has no site spec")
	case account.CheckName(spec.GetAccount()) != nil:
		return bad(fmt.Sprintf("account name %q is not valid", spec.GetAccount()))
	case account.CheckUID(spec.GetUid()) != nil:
		return bad(fmt.Sprintf("UID %d is outside the range for accounts", spec.GetUid()))
	case site.CheckName(spec.GetName()) != nil:
		return bad(fmt.Sprintf("site name %q is not valid", spec.GetName()))
	case spec.GetKind() != site.KindStatic && spec.GetKind() != site.KindPHP && spec.GetKind() != site.KindApp:
		return bad(fmt.Sprintf("this agent does not serve sites of kind %q; update it", spec.GetKind()))
	case spec.GetKind() == site.KindApp && !appPort(spec.GetAppPort()):
		return bad(fmt.Sprintf("an App site's port %d is outside the apps' range", spec.GetAppPort()))
	case spec.GetKind() != site.KindApp && spec.GetAppPort() != 0:
		return bad("only an App site has an app's port")
	case len(spec.GetPathRoutes()) > site.MaxPathRoutes:
		return bad(fmt.Sprintf("a site has at most %d path routes", site.MaxPathRoutes))
	case spec.GetKind() == site.KindPHP && !knownPHP(spec.GetPhp().GetVersion()):
		return bad(fmt.Sprintf("PHP version %q is not one this agent knows", spec.GetPhp().GetVersion()))
	case len(spec.GetLockSha256()) != 0 && len(spec.GetLockSha256()) != sha256.Size:
		return bad("the lock of a closed site is not a SHA-256")
	case spec.GetPageCacheSeconds() > edgeapi.MaxCacheSeconds:
		return bad("the edge keeps pages for at most an hour")
	}
	if _, err := ledFrom(spec.GetLedFrom()); err != nil {
		return bad(err.Error())
	}
	if _, ok := site.FolderOf(spec.GetAccount(), spec.GetDocumentRoot()); !ok {
		return bad(fmt.Sprintf("document root %q is not one that a site can have", spec.GetDocumentRoot()))
	}
	prefixes := map[string]bool{}
	for _, r := range spec.GetPathRoutes() {
		if err := site.CheckPathPrefix(r.GetPrefix()); err != nil || prefixes[r.GetPrefix()] {
			return bad(fmt.Sprintf("path prefix %q is not valid, or appears twice", r.GetPrefix()))
		}
		if !appPort(r.GetPort()) {
			return bad(fmt.Sprintf("the port %d of path prefix %s is outside the apps' range", r.GetPort(), r.GetPrefix()))
		}
		prefixes[r.GetPrefix()] = true
	}
	if _, err := rulesOf(spec); err != nil {
		// A site without them would let in whoever they keep out.
		return bad("the site's rules: " + err.Error())
	}
	for _, d := range spec.GetDomains() {
		// CleanName, not CleanDomain: the site's preview is one of its hosts.
		if n, err := site.CleanName(d.GetName()); err != nil || n != d.GetName() {
			return bad(fmt.Sprintf("domain %q is not valid", d.GetName()))
		}
	}
	return spec, nil
}

// appPort reports whether a port is one that web apps get.
func appPort(p uint32) bool { return p >= process.FirstPort && p <= process.LastPort }

// appBackend is a web app's address, as the edge reaches it.
func appBackend(port uint32) string {
	return net.JoinHostPort("127.0.0.1", strconv.FormatUint(uint64(port), 10))
}

// knownPHP reports whether a PHP version is one that sites can use.
func knownPHP(version string) bool {
	_, ok := site.FindPHPVersion(version)
	return ok
}

func (s *sites) Apply(ctx context.Context, obj *agentv1.DesiredObject) Result {
	spec, bad := siteOf(obj)
	if bad != nil {
		return *bad
	}
	// A held project's files are still to come: a new site's page among them
	// would stay.
	why := whyResting(s.objects, spec.GetAccount())
	held := why != ""
	// An App site has no files: its app answers.
	if spec.GetKind() != site.KindApp && !held {
		if err := s.ensureDocumentRoot(spec); err != nil {
			return failed("DocumentRoot", err.Error())
		}
	}
	if !held {
		// Before visitors can come: without its mark, a copy would send its mail.
		if err := s.ensureCopyMark(spec); err != nil {
			return failed("DocumentRoot", "mark the site as a copy: "+err.Error())
		}
		s.ensurePlugin(spec)
	}
	// Apache and the pools first: the edge routes a PHP site to Apache only
	// once Apache serves it.
	if err := s.syncWeb(ctx); err != nil {
		if spec.GetKind() == site.KindPHP {
			return failed("WebStack", "installing or configuring Apache and PHP failed: "+err.Error())
		}
		// Another site's PHP failed; it reports that itself.
		if s.log != nil {
			s.log.Warn("Apache and PHP for the node's PHP sites", "error", err)
		}
	}
	filterErr := s.ensureFilter(ctx)
	if r := s.publish(ctx); r != nil {
		return *r
	}
	s.changed(ctx, obj)
	if held {
		return whileResting(ready(), why)
	}
	if filterErr != nil && spec.GetRules().GetFilter() != "" {
		return degraded("AttackFilter", "the site works, and nothing looks for attacks: "+filterErr.Error())
	}
	return ready()
}

// labelPrepared labels a folder that is about to be a site's document root.
func (s *sites) labelPrepared(dir int, name string) error {
	if s.web == nil {
		return nil
	}
	return s.web.LabelPrepared(dir, name)
}

// relabel has SELinux know the files of an account's sites again, after others
// took their places.
func (s *sites) relabel(ctx context.Context, acct string) error {
	if s.web == nil {
		return nil
	}
	s.web.Relabel(account.Home(acct))
	return s.syncWeb(ctx)
}

// Delete takes the site's routes off the edge. Its files stay in the
// account's home, which goes when the account goes; only those of a copy go
// with it (ADR-0087).
func (s *sites) Delete(ctx context.Context, obj *agentv1.DesiredObject) Result {
	// The routes go first, then the virtual host and, if no other site uses
	// it, the pool.
	if r := s.publish(ctx); r != nil {
		return *r
	}
	if err := s.syncWeb(ctx); err != nil {
		return failed("WebStack", "removing the site from Apache failed: "+err.Error())
	}
	if spec, bad := siteOf(obj); bad == nil && s.removed != nil {
		if err := s.removed(ctx, spec); err != nil {
			return failed("SystemError", err.Error())
		}
		if err := s.removeCopyFiles(spec); err != nil {
			return failed("DocumentRoot", "remove the files of the copy: "+err.Error())
		}
	}
	if err := errors.Join(s.ensureFilter(ctx), s.forgetAttacks(obj.GetId())); err != nil && s.log != nil {
		s.log.Warn("a removed site's filter for attacks", "error", err)
	}
	return deleted()
}

// routes builds the routing table of every site on the node that is not
// deleted, sorted by host.
func (s *sites) routes() []edgeapi.Route {
	var out []edgeapi.Route
	if s.objects == nil {
		return out
	}
	resting, suspended, share := restingAccounts(s.objects), suspendedAccounts(s.objects), s.phpShare()
	panels, absent := panelsOf(s.objects), map[string]bool{}
	if a := s.absent.Load(); a != nil {
		absent = *a
	}
	for _, o := range s.objects(site.Kind) {
		spec, bad := siteOf(o)
		if bad != nil || o.GetDeleted() {
			continue
		}
		lock := spec.GetLockSha256()
		if resting[spec.GetAccount()] || absent[spec.GetAccount()] {
			lock = heldLock
		}
		home := account.Home(spec.GetAccount())
		root := strings.TrimPrefix(spec.GetDocumentRoot(), home+"/")
		// The account's web apps answer only if its user listens on their
		// ports (ADR-0025, decision 3).
		owner := spec.GetUid()
		paths := make([]edgeapi.PathRoute, 0, len(spec.GetPathRoutes()))
		for _, p := range spec.GetPathRoutes() {
			paths = append(paths, edgeapi.PathRoute{Prefix: p.GetPrefix(), Backend: appBackend(p.GetPort()), Owner: &owner})
		}
		// As the edge keeps them: longest first, then by prefix.
		slices.SortStableFunc(paths, func(a, b edgeapi.PathRoute) int {
			return cmp.Or(len(b.Prefix)-len(a.Prefix), strings.Compare(a.Prefix, b.Prefix))
		})
		if len(paths) == 0 {
			paths = nil
		}
		rules := s.edgeRules(o.GetId(), spec, home, root)
		via, _ := ledFrom(spec.GetLedFrom()) // siteOf looked at it
		for _, d := range spec.GetDomains() {
			r := edgeapi.Route{Host: d.GetName(), Unlisted: d.GetUnlisted(), Via: via}
			switch {
			case d.GetRedirectTo() != "":
				r.Redirect = d.GetRedirectTo()
			case spec.GetKind() == site.KindPHP:
				// Apache serves PHP sites, static files included (ADR-0021).
				_, places := share(spec.GetAccount())
				r.Backend, r.Places = webstack.ApacheAddr, places
			case spec.GetKind() == site.KindApp:
				r.Backend, r.Owner = appBackend(spec.GetAppPort()), &owner
			default:
				r.Home, r.Root = home, root
			}
			if r.Redirect == "" {
				r.Paths, r.Lock, r.FreeSignIns = paths, hex.EncodeToString(lock), spec.GetUnlimitedSignIns()
				r.Rules, r.Suspended = rules, suspended[spec.GetAccount()]
				if r.Suspended {
					r.Panel = panels[spec.GetAccount()]
				}
			}
			if n := spec.GetPageCacheSeconds(); n > 0 && r.Backend != "" {
				r.Cache = &edgeapi.Cache{Seconds: int(n), Site: o.GetId(), Account: owner}
			}
			out = append(out, r)
		}
	}
	// The database tools, on their own host, served by Apache.
	if t := s.databaseTools(); t != nil {
		out = append(out, edgeapi.Route{
			Host: t.Host, Backend: webstack.ApacheAddr, Places: atApache(webstack.ToolsName, webstack.ToolsWorkers),
		})
	}
	// Webmail, at names that no site has, served by Apache.
	led := map[string][]netip.Addr{}
	for _, o := range s.objects(post.DomainKind) {
		if d, err := mailDomain(o); err == nil && !o.GetDeleted() {
			led[d.Account] = d.LedFrom
		}
	}
	mail, _, _, shut := s.webmails()
	for _, h := range shut {
		out = append(out, edgeapi.Route{Host: h, Backend: webstack.ApacheAddr, Lock: hex.EncodeToString(heldLock), Suspended: true})
	}
	for _, w := range mail {
		if absent[w.Account] {
			continue
		}
		for _, h := range w.Hosts {
			out = append(out, edgeapi.Route{Host: h, Backend: webstack.ApacheAddr, Places: atApache(webstack.WebmailName(w.Account), webstack.WebmailWorkers), Webmail: true, Via: led[w.Account]})
		}
	}
	// The settings for mail programs, at a name that no site has (ADR-0037).
	for _, r := range mailRoutes(s.objects) {
		if !slices.ContainsFunc(out, func(o edgeapi.Route) bool { return o.Host == r.Host }) {
			out = append(out, r)
		}
	}
	// The control plane keeps each host to one site, but while a domain
	// moves between sites the old and the new object can both name it. The
	// edge refuses a table with a host twice, which would stop every site's
	// changes, so the table keeps one route per host, the same one each
	// time, until the old object catches up.
	slices.SortFunc(out, func(a, b edgeapi.Route) int {
		return cmp.Or(strings.Compare(a.Host, b.Host), strings.Compare(a.Redirect, b.Redirect),
			strings.Compare(a.Home, b.Home), strings.Compare(a.Root, b.Root))
	})
	return slices.CompactFunc(out, func(a, b edgeapi.Route) bool { return a.Host == b.Host })
}

// publish gives the edge the node's routing table if it differs from the
// one the edge has. It returns a failed result if the edge does not take
// it.
func (s *sites) publish(ctx context.Context) *Result {
	// Sites and mail are applied beside each other. An older table must not come
	// after a newer one.
	s.publishing.Lock()
	defer s.publishing.Unlock()
	want := s.routes()
	have, err := s.edge.Routes(ctx)
	if err == nil && slices.EqualFunc(have, want, edgeapi.Route.Equal) {
		return nil
	}
	if err == nil {
		err = s.edge.PutRoutes(ctx, want)
	}
	switch {
	case errors.Is(err, edgeapi.ErrNotRunning):
		r := failed("EdgeNotRunning", "innkeeper-edge does not answer on "+edgeapi.DefaultSocket+
			": install the innkeeper-edge package, or see systemctl status innkeeper-edge")
		return &r
	case err != nil:
		r := failed("EdgeRefused", err.Error())
		return &r
	}
	return nil
}

// folderOf is a site's document root as the names of folders from the home, of a
// spec that siteOf took.
func folderOf(spec *agentv1.SiteSpec) []string {
	folder, _ := site.FolderOf(spec.GetAccount(), spec.GetDocumentRoot())
	return strings.Split(folder, "/")
}

// ensureDocumentRoot makes a site's folder in the account's home, with the
// web servers' group, and a placeholder index.html if it is empty. The
// account controls its home, so every step works on open directories and
// never follows a link: a link it planted cannot make root change anything
// outside the home.
func (s *sites) ensureDocumentRoot(spec *agentv1.SiteSpec) error {
	web, err := s.users.GroupByName(account.WebGroup)
	if err != nil {
		return fmt.Errorf("look up the %s group: %w", account.WebGroup, err)
	}
	if web == nil {
		return fmt.Errorf("the %s group does not exist: reinstall the innkeeper-agent package", account.WebGroup)
	}
	uid, gid := int(spec.GetUid()), int(web.GID)
	home := filepath.Join(s.root, account.Home(spec.GetAccount()))
	dir, err := unix.Open(home, unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_RDONLY, 0)
	if err != nil {
		return fmt.Errorf("open the home %s: %w", account.Home(spec.GetAccount()), err)
	}
	folders := folderOf(spec)
	for i, name := range folders {
		var next int
		if i == len(folders)-1 {
			next, err = s.ensureDir(dir, name, publicMode, uid, gid)
		} else {
			next, err = s.ensureWay(dir, name, uid, gid)
		}
		_ = unix.Close(dir)
		if err != nil {
			return err
		}
		dir = next
	}
	defer func() { _ = unix.Close(dir) }()
	return s.ensurePlaceholder(dir, spec, uid)
}

// webGroupID is the ID of the web servers' group, or 0 if there is none.
func (s *sites) webGroupID() uint32 {
	g, err := s.users.GroupByName(account.WebGroup)
	if err != nil || g == nil {
		return 0
	}
	return g.GID
}

// ensureDir makes name in the open directory parent, owned by uid and gid
// with mode, and returns it open. A name that is not a directory, a link
// included, is refused.
func (s *sites) ensureDir(parent int, name string, mode uint32, uid, gid int) (int, error) {
	err := unix.Mkdirat(parent, name, 0o700)
	if err != nil && !errors.Is(err, unix.EEXIST) {
		return -1, fmt.Errorf("create %s: %w", name, err)
	}
	fd, err := unix.Openat(parent, name, unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_RDONLY, 0)
	if err != nil {
		return -1, fmt.Errorf("open %s (it must be a directory, not a link): %w", name, err)
	}
	if err := s.fchown(fd, uid, gid); err != nil {
		_ = unix.Close(fd)
		return -1, fmt.Errorf("set the owner of %s: %w", name, err)
	}
	if err := unix.Fchmod(fd, mode); err != nil {
		_ = unix.Close(fd)
		return -1, fmt.Errorf("set the mode of %s: %w", name, err)
	}
	return fd, nil
}

// ensureWay is ensureDir for a folder on the way to a document root. It may be
// that of another site, or have files that are not for visitors. So one that is
// there keeps its mode, but for the web servers' right to pass through it.
func (s *sites) ensureWay(parent int, name string, uid, gid int) (int, error) {
	err := unix.Mkdirat(parent, name, 0o700)
	if err == nil {
		return s.ensureDir(parent, name, sitesDirMode, uid, gid)
	}
	if !errors.Is(err, unix.EEXIST) {
		return -1, fmt.Errorf("create %s: %w", name, err)
	}
	fd, err := unix.Openat(parent, name, unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_RDONLY, 0)
	if err != nil {
		return -1, fmt.Errorf("open %s (it must be a directory, not a link): %w", name, err)
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		_ = unix.Close(fd)
		return -1, fmt.Errorf("read the mode of %s: %w", name, err)
	}
	if int(st.Gid) == gid && st.Mode&0o010 != 0 {
		return fd, nil
	}
	mode := st.Mode & 0o7777
	if int(st.Gid) != gid {
		// Its own group could do what others now need not.
		mode &^= 0o070
	}
	if err := errors.Join(s.fchown(fd, uid, gid), unix.Fchmod(fd, mode|0o010)); err != nil {
		_ = unix.Close(fd)
		return -1, fmt.Errorf("let the web servers through %s: %w", name, err)
	}
	return fd, nil
}

// ensureSessions makes ~/.php/sessions, where the account's PHP keeps
// sessions: not in /tmp, which is private to each PHP-FPM master and goes
// when an idle master stops (ADR-0021). Like the document root, it is made
// without following any link the account planted.
func (s *sites) ensureSessions(acct string, uid uint32) error {
	home := filepath.Join(s.root, account.Home(acct))
	dir, err := unix.Open(home, unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_RDONLY, 0)
	if err != nil {
		return fmt.Errorf("open the home %s: %w", account.Home(acct), err)
	}
	id := int(uid)
	for _, name := range []string{".php", "sessions"} {
		next, err := s.ensureDir(dir, name, 0o700, id, id)
		_ = unix.Close(dir)
		if err != nil {
			return fmt.Errorf("make ~/.php/sessions: %w", err)
		}
		dir = next
	}
	return unix.Close(dir)
}

// ensurePlaceholder writes index.html into an empty document root, so a new
// site answers with a page that says it works.
func (s *sites) ensurePlaceholder(dir int, spec *agentv1.SiteSpec, uid int) error {
	f := os.NewFile(uintptr(dupFD(dir)), "public")
	if f == nil {
		return errors.New("read the document root")
	}
	defer func() { _ = f.Close() }()
	names, err := f.Readdirnames(1)
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("read the document root: %w", err)
	}
	if len(names) > 0 {
		return nil
	}
	fd, err := unix.Openat(dir, "index.html", unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o644)
	if errors.Is(err, unix.EEXIST) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("write index.html: %w", err)
	}
	page := os.NewFile(uintptr(fd), "index.html")
	defer func() { _ = page.Close() }()
	if _, err := page.WriteString(placeholder(spec)); err != nil {
		return fmt.Errorf("write index.html: %w", err)
	}
	// The agent's umask took the web servers' right to read it.
	if err := page.Chmod(0o644); err != nil {
		return fmt.Errorf("set the mode of index.html: %w", err)
	}
	if err := s.fchown(fd, uid, uid); err != nil {
		return fmt.Errorf("set the owner of index.html: %w", err)
	}
	return nil
}

// dupFD duplicates a descriptor, or returns -1.
func dupFD(fd int) int {
	d, err := unix.FcntlInt(uintptr(fd), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return -1
	}
	return d
}

// placeholder is a new site's first page.
func placeholder(spec *agentv1.SiteSpec) string {
	name := spec.GetName()
	return "<!doctype html>\n<html lang=\"en\"><head><meta charset=\"utf-8\"><title>" + name +
		"</title></head><body><h1>" + name + "</h1><p>This site is ready. Upload its files to " +
		path.Join(folderOf(spec)...) + " in the project's home.</p></body></html>\n"
}

// maxLogRead is how much of the end of a log the agent reads to answer a
// request: the answer stays well under 1 MiB (ADR-0022).
const maxLogRead = 256 << 10

// answer answers ReadSiteLog requests (ADR-0022).
func (s *sites) answer(ctx context.Context, req *agentv1.AgentRequest) (*agentv1.AgentResponse, bool) {
	if a := req.GetReadSiteAttacks(); a != nil {
		return s.readAttacks(a), true
	}
	if e := req.GetEmptyPageCache(); e != nil {
		return s.emptyCache(ctx, e), true
	}
	if v := req.GetVisitSite(); v != nil {
		return visitSite(ctx, visit.Address, req, v), true
	}
	rl := req.GetReadSiteLog()
	if rl == nil {
		return nil, false
	}
	return s.readSiteLog(rl), true
}

// readSiteLog reads the end of a PHP site's log. It reads only a site of
// this node's desired state, from the place the agent itself configured.
func (s *sites) readSiteLog(rl *agentv1.ReadSiteLogRequest) *agentv1.AgentResponse {
	refuse := func(code agentv1.AgentError_Code, msg string) *agentv1.AgentResponse {
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_Error{Error: &agentv1.AgentError{Code: code, Message: msg}}}
	}
	log := rl.GetLog()
	switch {
	case account.CheckName(rl.GetAccount()) != nil || site.CheckName(rl.GetSite()) != nil:
		return refuse(agentv1.AgentError_CODE_INVALID, "the account or site name is not valid")
	case rl.GetLines() < 1 || rl.GetLines() > 1000:
		return refuse(agentv1.AgentError_CODE_INVALID, "ask for 1 to 1000 lines")
	case log != agentv1.SiteLog_SITE_LOG_ACCESS && log != agentv1.SiteLog_SITE_LOG_ERROR:
		return refuse(agentv1.AgentError_CODE_INVALID, "choose the access log or the error log")
	case s.web == nil || s.objects == nil:
		return refuse(agentv1.AgentError_CODE_FAILED, "this agent runs no PHP sites")
	}
	found := false
	for _, o := range s.objects(site.Kind) {
		spec, bad := siteOf(o)
		if bad != nil || o.GetDeleted() || spec.GetAccount() != rl.GetAccount() || spec.GetName() != rl.GetSite() {
			continue
		}
		if spec.GetKind() != site.KindPHP {
			return refuse(agentv1.AgentError_CODE_NOT_FOUND, "static sites have no logs yet")
		}
		found = true
	}
	if !found {
		return refuse(agentv1.AgentError_CODE_NOT_FOUND, "this server has no such site")
	}
	path, err := s.web.LogFile(rl.GetAccount(), rl.GetSite(), log == agentv1.SiteLog_SITE_LOG_ERROR)
	if err != nil {
		return refuse(agentv1.AgentError_CODE_FAILED, err.Error())
	}
	lines, size, truncated, err := tailFile(path, int(rl.GetLines()), maxLogRead)
	if err != nil {
		return refuse(agentv1.AgentError_CODE_FAILED, err.Error())
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadSiteLog{ReadSiteLog: &agentv1.ReadSiteLogResponse{
		Lines: lines, Size: size, Truncated: truncated,
	}}}
}

// tailFile returns the last n lines of a file, read from at most its last
// limit bytes, oldest first, and the file's size. It follows no link and
// reads only a regular file; a missing file has no lines yet. Lines are
// made valid UTF-8, as a log holds whatever visitors sent.
func tailFile(path string, n int, limit int64) (lines []string, size uint64, truncated bool, err error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil, 0, false, nil
	}
	if err != nil {
		return nil, 0, false, fmt.Errorf("open the log: %w", err)
	}
	f := os.NewFile(uintptr(fd), path)
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, 0, false, fmt.Errorf("read the log: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return nil, 0, false, errors.New("the log is not a regular file")
	}
	start := max(fi.Size()-limit, 0)
	buf := make([]byte, fi.Size()-start)
	got, err := f.ReadAt(buf, start)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, 0, false, fmt.Errorf("read the log: %w", err)
	}
	text := string(buf[:got])
	if start > 0 {
		// The first line read is cut: drop it.
		_, text, _ = strings.Cut(text, "\n")
	}
	text = strings.TrimSuffix(text, "\n")
	if text == "" {
		return nil, uint64(fi.Size()), start > 0, nil //nolint:gosec // a file size is not negative
	}
	lines = strings.Split(text, "\n")
	truncated = start > 0 || len(lines) > n
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	for i, l := range lines {
		lines[i] = strings.ToValidUTF8(l, "\uFFFD")
	}
	return lines, uint64(fi.Size()), truncated, nil //nolint:gosec // a file size is not negative
}
