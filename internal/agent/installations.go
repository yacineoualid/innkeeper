// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	_ "embed" // for the installers
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/runtimes"
	"github.com/yacineoualid/innkeeper/internal/cage"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
	"github.com/yacineoualid/innkeeper/internal/hosting/installation"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

const (
	// installUnitPrefix starts the names of the installations' units:
	// innkeeper-install-<account>-<site>.service.
	installUnitPrefix = "innkeeper-install-"
	// installDir holds, for each installation, what its service gets, which
	// has the database's password, and later that it is done.
	installDir = "/etc/innkeeper/installations"
	// installFolder is where an app is prepared, beside the site's document
	// root, which it then takes the place of.
	installFolder = ".innkeeper-new"
	// installLimit is how long an installation may take.
	installLimit = 30 * time.Minute
	// installLook is how often the agent looks at those that go on.
	installLook = 2 * time.Second
)

//go:embed wordpress-install.sh
var wordpressInstaller string

// installations puts apps of the catalogue into new sites (ADR-0027,
// decision 5). A service that runs once prepares the app beside the site's
// document root, as the account in its cage. Once it is whole, the agent
// swaps the two folders in one step, so that visitors meet either the page
// of a new site or the app, set up, and never the app's own installer.
// Laravel has more than a document root: see laravel.go.
//
// systemd keeps what an installation reached: one that goes on outlives a
// restart of the agent, and one that a restart of the server cut short
// starts again from nothing.
type installations struct {
	// procs has what services in the cage need, and sites what makes a
	// site's folders.
	procs   *processes
	sites   *sites
	tool    func(ctx context.Context, tool string) error // runtimes.Manager's EnsureTool
	mariadb func(ctx context.Context) error              // mariadb.Server's Ensure
	objects func(kind string) []*agentv1.DesiredObject
	requeue func(kind, id string)
	// wordpress looks after WordPress once it is there, whoever installed it.
	wordpress *wordPress

	mu sync.Mutex
	// seen is each installation's state at the last look.
	seen map[string]string

	prepared preparation
	// left is how many bytes more a project may use, by its user's ID; false if it
	// has no limit. Nil in some tests.
	left func(uid uint32) (uint64, bool)
}

func newInstallations(procs *processes, web *sites, dbs *databases) *installations {
	i := &installations{procs: procs, sites: web, wordpress: newWordPress(procs), mariadb: dbs.engines[database.MariaDB].Ensure}
	web.removed, i.wordpress.copying = i.wordpress.forget, i.copying
	if m, ok := procs.runtimes.(*runtimes.Manager); ok {
		i.tool = m.EnsureTool
	}
	return i
}

func (i *installations) useDesired(objects func(kind string) []*agentv1.DesiredObject) {
	i.objects, i.wordpress.objects = objects, objects
}

func (i *installations) answer(ctx context.Context, req *agentv1.AgentRequest) (*agentv1.AgentResponse, bool) {
	if p := req.GetPrepareForSites(); p != nil {
		return i.prepare(ctx, req, p), true
	}
	return i.wordpress.answer(ctx, req)
}

func (i *installations) useRequeue(requeue func(kind, id string)) { i.requeue = requeue }

// installationOf checks an installation's spec again before it is used in
// paths, unit files and commands.
func installationOf(obj *agentv1.DesiredObject) (*agentv1.AppInstallationSpec, *Result) {
	spec := obj.GetAppInstallation()
	bad := func(msg string) (*agentv1.AppInstallationSpec, *Result) {
		r := failed("BadSpec", msg)
		return nil, &r
	}
	switch {
	case spec == nil:
		return bad("the object has no installation spec")
	case account.CheckName(spec.GetAccount()) != nil:
		return bad(fmt.Sprintf("account name %q is not valid", spec.GetAccount()))
	case account.CheckUID(spec.GetUid()) != nil:
		return bad(fmt.Sprintf("UID %d is outside the range for accounts", spec.GetUid()))
	case site.CheckName(spec.GetSite()) != nil:
		return bad(fmt.Sprintf("site name %q is not valid", spec.GetSite()))
	case obj.GetDeleted():
		return spec, nil // the rest is not needed, and the password is gone
	case !knownPHP(spec.GetPhpVersion()):
		return bad(fmt.Sprintf("PHP version %q is not one this agent knows", spec.GetPhpVersion()))
	case database.CheckFullName(spec.GetAccount(), spec.GetDatabase()) != nil || database.CheckFullName(spec.GetAccount(), spec.GetDatabaseUser()) != nil:
		return bad("the database or its user is not the account's")
	case spec.GetDatabasePassword().GetValue() == "":
		return bad("the database's password is missing")
	}
	if u, err := url.Parse(spec.GetUrl()); err != nil || u.Scheme != "https" || u.String() != "https://"+u.Host {
		return bad(fmt.Sprintf("the address %q is not one of a site", spec.GetUrl()))
	} else if h, err := site.CleanHost(u.Host); err != nil || h != u.Host {
		return bad(fmt.Sprintf("the address %q is not one of a site", spec.GetUrl()))
	}
	if spec.GetLaravel() != nil {
		return spec, nil
	}
	if spec.GetWordpressCopy() != nil {
		if why := checkCopy(spec); why != "" {
			return bad(why)
		}
		return spec, nil
	}
	w := spec.GetWordpress()
	if w == nil {
		return bad("this agent does not know the app; update it")
	}
	for _, err := range []error{
		installation.CheckTitle(w.GetTitle()), installation.CheckLanguage(w.GetLanguage()),
		installation.CheckAdminUser(w.GetAdminUser()), installation.CheckAdminEmail(w.GetAdminEmail()),
	} {
		if err != nil {
			return bad(err.Error())
		}
	}
	return spec, nil
}

func installUnit(spec *agentv1.AppInstallationSpec) string {
	return installUnitPrefix + spec.GetAccount() + "-" + spec.GetSite() + ".service"
}

// installFile is where an installation's Service is, and installState what
// the agent keeps of it afterwards.
func installFile(id string) string  { return filepath.Join(installDir, id+".json") }
func installState(id string) string { return filepath.Join(installDir, id+".state") }

// siteFolder is a site's folder in its account's home.
func siteFolder(spec *agentv1.AppInstallationSpec) string {
	return path.Join(account.Home(spec.GetAccount()), "sites", spec.GetSite())
}

func (i *installations) Apply(ctx context.Context, obj *agentv1.DesiredObject) Result {
	spec, bad := installationOf(obj)
	if bad != nil {
		return *bad
	}
	p := i.procs
	why := whyResting(i.objects, spec.GetAccount())
	switch {
	case why != "":
		return whileResting(ready(), why)
	case !p.isRoot():
		return failed("NotRoot", "the agent must run as root to install apps")
	case !p.units.Running():
		return failed("NoSystemd", "apps are installed by systemd services, and systemd is not running on this server")
	}
	id := obj.GetId()
	state, err := i.readState(id)
	if err != nil {
		return failed("SystemError", err.Error())
	}
	if state == stateDone {
		return ready()
	}
	unit := installUnit(spec)
	st, err := p.units.State(ctx, unit)
	if err != nil {
		return failed("SystemError", err.Error())
	}
	if state == stateMoving || st.Active == "active" {
		return i.finish(ctx, id, spec, state == stateMoving)
	}
	if goesOn(st) {
		return i.progress(ctx, unit, st)
	}
	if u, err := p.users.UserByName(spec.GetAccount()); err != nil {
		return failed("SystemError", err.Error())
	} else if u == nil || u.UID != spec.GetUid() {
		return failed("AccountNotReady", "the account's Linux user is not on this server yet")
	}
	service := installService(obj.GetGeneration(), spec)
	if spec.GetWordpressCopy() != nil {
		service = i.copyService(obj.GetGeneration(), spec)
	}
	fileChanged, err := p.writeServiceFile(installFile(id), service)
	if err != nil {
		return failed("SystemError", err.Error())
	}
	unitChanged, err := writeIfChanged(p.path(filepath.Join(unitDir, unit)), []byte(installUnitFile(id, spec, p.selinux())))
	if err != nil {
		return failed("SystemError", err.Error())
	}
	if unitChanged {
		if err := p.units.Systemctl(ctx, "daemon-reload"); err != nil {
			return failed("SystemdReload", err.Error())
		}
	}
	if st.Active == "failed" {
		if !fileChanged && !unitChanged {
			return failed("InstallationFailed", installProblem(spec, st)+p.output(ctx, unit))
		}
		// Asked for again. What follows may fail too, and then this failure
		// must not come back.
		_ = p.units.Systemctl(ctx, "reset-failed", unit)
	}
	return i.start(ctx, spec, unit)
}

// installProblem says how an installation ended that did not succeed.
func installProblem(spec *agentv1.AppInstallationSpec, st unitState) string {
	if st.Result == "timeout" {
		return fmt.Sprintf("it took longer than %d minutes", int(limitOf(spec).Minutes()))
	}
	return "it stopped (" + st.Result + ")"
}

// limitOf is how long an installation may take.
func limitOf(spec *agentv1.AppInstallationSpec) time.Duration {
	if spec.GetWordpressCopy() != nil {
		return copyLimit
	}
	return installLimit
}

// start begins an installation, once what it needs is there.
func (i *installations) start(ctx context.Context, spec *agentv1.AppInstallationSpec, unit string) Result {
	p := i.procs
	if spec.GetWordpressCopy() != nil {
		if no := i.mayCopy(spec); no != nil {
			return *no
		}
	}
	if err := p.runtimes.Ensure(ctx, installRuntime(spec)); err != nil {
		return failed("RuntimeNotInstalled", fmt.Sprintf("PHP %s could not be installed: %s; the agent tries again in a few minutes",
			spec.GetPhpVersion(), oneLine(err)))
	}
	name, tool := "WP-CLI", runtimes.WPCLI
	if spec.GetLaravel() != nil {
		name, tool = "Composer", runtimes.Composer
	}
	if err := i.tool(ctx, tool); err != nil {
		return failed("ToolNotInstalled", name+" could not be downloaded: "+oneLine(err)+"; the agent tries again in a minute")
	}
	// The cage shows the database's socket only if it is there when the cage
	// starts. On a new server, an installation comes before the first database,
	// and would wait for it in vain.
	if err := i.mariadb(ctx); err != nil {
		return failed("MariaDB", oneLine(err))
	}
	dir, err := i.openSite(spec)
	if err != nil {
		return failed("DocumentRoot", err.Error())
	}
	defer func() { _ = unix.Close(dir) }()
	if ok, err := free(dir, spec); err != nil {
		return failed("DocumentRoot", err.Error())
	} else if !ok {
		return failed("SiteNotEmpty", siteNotEmpty)
	}
	if err := i.ensureFolder(dir, spec); err != nil {
		return failed("DocumentRoot", err.Error())
	}
	if spec.GetWordpressCopy() != nil {
		if no := i.markCopy(spec); no != nil {
			return *no
		}
	}
	// Without --no-block, systemctl waits for the end.
	if err := p.units.Systemctl(ctx, "start", "--no-block", unit); err != nil {
		return failed("StartFailed", oneLine(err))
	}
	return Result{State: agentv1.ObjectState_OBJECT_STATE_PROGRESSING, Reason: "Installing", Message: "The installation starts."}
}

const siteNotEmpty = "the site has files of its own, which the installation would take the place of; remove them, and try again"

func oneLine(err error) string { return strings.ReplaceAll(err.Error(), "\n", " ") }

// progress is what an installation that goes on says of itself last.
func (i *installations) progress(ctx context.Context, unit string, st unitState) Result {
	r := Result{State: agentv1.ObjectState_OBJECT_STATE_PROGRESSING, Reason: "Installing", Message: "The installation starts."}
	if st.Run != "" {
		if lines := i.procs.units.Journal(ctx, unit, st.Run, 1); len(lines) > 0 {
			r.Message = lines[0]
		}
	}
	return r
}

func installRuntime(spec *agentv1.AppInstallationSpec) string { return "php-" + spec.GetPhpVersion() }

// installService is what an installation runs. Its generation is in it, so
// that a new one runs it again.
func installService(generation int64, spec *agentv1.AppInstallationSpec) cage.Service {
	if spec.GetLaravel() != nil {
		return laravelService(generation, spec)
	}
	w, folder := spec.GetWordpress(), path.Join(siteFolder(spec), installFolder)
	shop := ""
	if w.GetShop() {
		shop = "1"
	}
	return cage.Service{
		Command: wordpressInstaller,
		Folder:  folder,
		Env: map[string]string{
			"PATH":                   runtimes.Bin(installRuntime(spec)) + ":" + cage.DefaultPath,
			"INNKEEPER_INSTALLATION": strconv.FormatInt(generation, 10),
			"WP_CLI":                 runtimes.WPCLI,
			"WP_ROOT":                folder,
			"WP_URL":                 spec.GetUrl(),
			"WP_TITLE":               w.GetTitle(),
			"WP_LANGUAGE":            w.GetLanguage(),
			"WP_ADMIN_USER":          w.GetAdminUser(),
			"WP_ADMIN_EMAIL":         w.GetAdminEmail(),
			"WP_SHOP":                shop,
			"DB_NAME":                spec.GetDatabase(),
			"DB_USER":                spec.GetDatabaseUser(),
			"DB_PASSWORD":            spec.GetDatabasePassword().GetValue(),
		},
	}
}

// installUnitFile is an installation's service. Like a process's, it holds
// no text that people wrote. RemainAfterExit= keeps that it succeeded until
// the agent has put the app in place.
func installUnitFile(id string, spec *agentv1.AppInstallationSpec, selinux bool) string {
	as := &agentv1.ProcessSpec{Account: spec.GetAccount(), Uid: spec.GetUid(), Name: "install-" + spec.GetSite()}
	var b strings.Builder
	b.WriteString("# Written by innkeeper-agent (ADR-0027). Changes here are overwritten.\n[Unit]\n")
	fmt.Fprintf(&b, "Description=Innkeeper: installing an app in the site %s of %s\n", spec.GetSite(), spec.GetAccount())
	b.WriteString("After=network.target\nStartLimitIntervalSec=0\n\n[Service]\nType=oneshot\nRemainAfterExit=yes\n")
	b.WriteString(serviceOptions(as, installFile(id)))
	fmt.Fprintf(&b, "TimeoutStartSec=%d\n", int(limitOf(spec).Seconds()))
	b.WriteString(sandboxOptions(as, selinux))
	return b.String()
}

// What the agent keeps of an installation once its service has succeeded.
const (
	stateMoving = "moving" // the folders are being swapped
	stateDone   = "done"
)

func (i *installations) readState(id string) (string, error) {
	b, err := os.ReadFile(i.procs.path(installState(id)))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return strings.TrimSpace(string(b)), err
}

func (i *installations) writeState(id, state string) error {
	name := i.procs.path(installState(id))
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return err
	}
	return writeFileMode(name, []byte(state+"\n"), 0o600)
}

// finish puts a prepared app in the place of the site's document root. It
// can be cut short anywhere: the next try, with again set, goes on from there.
func (i *installations) finish(ctx context.Context, id string, spec *agentv1.AppInstallationSpec, again bool) Result {
	if err := i.writeState(id, stateMoving); err != nil {
		return failed("SystemError", err.Error())
	}
	dir, err := i.openSite(spec)
	if err != nil {
		return failed("DocumentRoot", err.Error())
	}
	defer func() { _ = unix.Close(dir) }()
	place := i.placeWordPress
	if spec.GetLaravel() != nil {
		place = i.placeLaravel
	}
	switch err := place(dir, spec, again); {
	case errors.Is(err, errSiteNotEmpty):
		return failed("SiteNotEmpty", siteNotEmpty)
	case err != nil:
		return failed("DocumentRoot", "put the app in place: "+err.Error())
	}
	// Its files were made elsewhere: with SELinux, Apache may not read them yet.
	if err := i.sites.relabel(ctx, spec.GetAccount()); err != nil {
		return failed("WebStack", "let Apache read the app: "+err.Error())
	}
	if err := i.forgetService(ctx, id, spec); err != nil {
		return failed("SystemError", err.Error())
	}
	if err := i.writeState(id, stateDone); err != nil {
		return failed("SystemError", err.Error())
	}
	return ready()
}

var errSiteNotEmpty = errors.New(siteNotEmpty)

// placeWordPress swaps the prepared WordPress and the site's document root.
func (i *installations) placeWordPress(dir int, spec *agentv1.AppInstallationSpec, _ bool) error {
	// Swapped already, the folder has the new site's page and no app.
	prepared, err := hasFile(dir, installFolder, "wp-config.php")
	if err != nil {
		return err
	}
	if prepared {
		if ok, err := untouched(dir, spec); err != nil {
			return err
		} else if !ok {
			return errSiteNotEmpty
		}
		if err := i.sites.labelPrepared(dir, installFolder); err != nil {
			return err
		}
		if err := unix.Renameat2(dir, installFolder, dir, "public", unix.RENAME_EXCHANGE); err != nil {
			return err
		}
	}
	removeOldPage(dir, installFolder)
	return nil
}

// forgetService stops an installation's service and removes its files, with
// the password in them.
func (i *installations) forgetService(ctx context.Context, id string, spec *agentv1.AppInstallationSpec) error {
	p, unit := i.procs, installUnit(spec)
	if err := p.stopUnit(ctx, unit); err != nil {
		return err
	}
	_ = p.units.Systemctl(ctx, "reset-failed", unit) // a failed unit stays listed until then
	gone, err := removeDropIn(p.path(filepath.Join(unitDir, unit)))
	if err != nil {
		return err
	}
	if _, err := removeDropIn(p.path(installFile(id))); err != nil {
		return err
	}
	if !gone {
		return nil
	}
	return p.units.Systemctl(ctx, "daemon-reload")
}

// Delete ends an installation that goes on and removes what it prepared.
// An app that is in place stays: it is the site's own by then.
func (i *installations) Delete(ctx context.Context, obj *agentv1.DesiredObject) Result {
	spec, bad := installationOf(obj)
	if bad != nil {
		return *bad
	}
	id := obj.GetId()
	if i.procs.units.Running() {
		if err := i.forgetService(ctx, id, spec); err != nil {
			return failed("SystemError", err.Error())
		}
	}
	if err := i.removeFolder(spec); err != nil {
		return failed("DocumentRoot", err.Error())
	}
	if _, err := removeDropIn(i.procs.path(installState(id))); err != nil {
		return failed("SystemError", err.Error())
	}
	i.mu.Lock()
	delete(i.seen, id)
	i.mu.Unlock()
	return deleted()
}

// removeFolder removes the folder that an app is prepared in. The account can
// put links in its home at any moment, so nothing outside the home may be
// reached: os.Root follows none that lead out of it.
func (i *installations) removeFolder(spec *agentv1.AppInstallationSpec) error {
	home, err := os.OpenRoot(i.procs.path(account.Home(spec.GetAccount())))
	if errors.Is(err, fs.ErrNotExist) {
		return nil // the account went first
	}
	if err != nil {
		return err
	}
	defer func() { _ = home.Close() }()
	err = home.RemoveAll(path.Join("sites", spec.GetSite(), installFolder))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// openSite opens the site's folder, sites/<name>, with its document root in
// it, making both as the site's own object does.
func (i *installations) openSite(spec *agentv1.AppInstallationSpec) (int, error) {
	if err := i.sites.ensureDocumentRoot(&agentv1.SiteSpec{
		Account: spec.GetAccount(), Uid: spec.GetUid(), Name: spec.GetSite(), DocumentRoot: site.DocumentRoot(spec.GetAccount(), spec.GetSite(), ""),
	}); err != nil {
		return -1, err
	}
	dir, err := unix.Open(i.procs.path(account.Home(spec.GetAccount())), unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_RDONLY, 0)
	if err != nil {
		return -1, fmt.Errorf("open the home: %w", err)
	}
	for _, name := range []string{"sites", spec.GetSite()} {
		next, err := unix.Openat(dir, name, unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_RDONLY, 0)
		_ = unix.Close(dir)
		if err != nil {
			return -1, fmt.Errorf("open %s (it must be a directory, not a link): %w", name, err)
		}
		dir = next
	}
	return dir, nil
}

// ensureFolder makes the folder where the app is prepared, as a document
// root is: what is made in it gets the web servers' group.
func (i *installations) ensureFolder(dir int, spec *agentv1.AppInstallationSpec) error {
	web, err := i.webGroup()
	if err != nil {
		return err
	}
	if spec.GetLaravel() != nil {
		return i.ensureLaravelFolder(dir, int(spec.GetUid()), web)
	}
	fd, err := i.sites.ensureDir(dir, installFolder, publicMode, int(spec.GetUid()), web)
	if err != nil {
		return err
	}
	return unix.Close(fd)
}

// webGroup is the ID of the web servers' group.
func (i *installations) webGroup() (int, error) {
	g, err := i.sites.users.GroupByName(account.WebGroup)
	if err == nil && g == nil {
		err = errors.New("it does not exist")
	}
	if err != nil {
		return 0, fmt.Errorf("look up the %s group: %w", account.WebGroup, err)
	}
	return int(g.GID), nil
}

// hasFile reports whether a folder in dir has a file.
func hasFile(dir int, folder, name string) (bool, error) {
	fd, err := unix.Openat(dir, folder, unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_RDONLY, 0)
	if errors.Is(err, unix.ENOENT) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("open %s: %w", folder, err)
	}
	defer func() { _ = unix.Close(fd) }()
	var st unix.Stat_t
	err = unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		return false, nil
	}
	return err == nil, err
}

// free reports whether an app would take the place of nothing: neither of
// the page of a new site, nor, for Laravel, of what is beside it.
func free(dir int, spec *agentv1.AppInstallationSpec) (bool, error) {
	if spec.GetLaravel() != nil {
		if ok, err := alone(dir); err != nil || !ok {
			return ok, err
		}
	}
	return untouched(dir, spec)
}

// untouched reports whether the site's document root, in dir, has nothing but
// the page that the agent puts into a new one.
func untouched(dir int, spec *agentv1.AppInstallationSpec) (bool, error) {
	fd, err := unix.Openat(dir, "public", unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_RDONLY, 0)
	if err != nil {
		return false, fmt.Errorf("open the document root: %w", err)
	}
	public := os.NewFile(uintptr(fd), "public")
	defer func() { _ = public.Close() }()
	names, err := public.Readdirnames(2)
	if err != nil && !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("read the document root: %w", err)
	}
	if len(names) == 0 {
		return true, nil
	}
	if len(names) > 1 || names[0] != "index.html" {
		return false, nil
	}
	// The account may put anything there, such as a FIFO.
	pfd, err := unix.Openat(fd, "index.html", unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return false, nil //nolint:nilerr // a link, or gone: not the page
	}
	page := os.NewFile(uintptr(pfd), "index.html")
	defer func() { _ = page.Close() }()
	if fi, err := page.Stat(); err != nil || !fi.Mode().IsRegular() {
		return false, nil //nolint:nilerr // as above
	}
	want := placeholder(&agentv1.SiteSpec{Account: spec.GetAccount(), Name: spec.GetSite(), DocumentRoot: site.DocumentRoot(spec.GetAccount(), spec.GetSite(), "")})
	got, err := io.ReadAll(io.LimitReader(page, int64(len(want))+1))
	return err == nil && string(got) == want, nil
}

// removeOldPage removes the document root that an app took the place of, now
// folder in dir. If the account put something into it at the last moment, it
// stays.
func removeOldPage(dir int, folder string) {
	fd, err := unix.Openat(dir, folder, unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_RDONLY, 0)
	if err != nil {
		return
	}
	_ = unix.Unlinkat(fd, "index.html", 0)
	_ = unix.Close(fd)
	_ = unix.Unlinkat(dir, folder, unix.AT_REMOVEDIR)
}

// background has each installation applied again when it says something new
// or ends, so that the panel shows how far it is.
func (i *installations) background(ctx context.Context) {
	if !i.procs.isRoot() || !i.procs.units.Running() {
		return
	}
	var wg sync.WaitGroup
	wg.Go(func() { i.wordpress.background(ctx) })
	defer wg.Wait()
	t := time.NewTicker(installLook)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			i.look(ctx)
		}
	}
}

func (i *installations) look(ctx context.Context) {
	if i.objects == nil || i.requeue == nil {
		return
	}
	var units, ids []string
	for _, o := range i.objects(installation.Kind) {
		if spec, bad := installationOf(o); bad == nil && !o.GetDeleted() {
			if state, err := i.readState(o.GetId()); err == nil && state != stateDone {
				units, ids = append(units, installUnit(spec)), append(ids, o.GetId())
			}
		}
	}
	states, err := i.procs.units.States(ctx, units)
	if err != nil {
		return
	}
	for n, unit := range units {
		st := states[unit]
		now := st.Active + "/" + st.Run
		if goesOn(st) {
			now += "/" + i.progress(ctx, unit, st).Message
		}
		i.mu.Lock()
		news := i.seen[ids[n]] != now
		if i.seen == nil {
			i.seen = map[string]string{}
		}
		i.seen[ids[n]] = now
		i.mu.Unlock()
		if news {
			i.requeue(installation.Kind, ids[n])
		}
	}
}
