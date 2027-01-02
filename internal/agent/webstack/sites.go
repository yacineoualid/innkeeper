// SPDX-License-Identifier: AGPL-3.0-only

package webstack

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

// Site is a PHP site, as Apache and its account's PHP-FPM serve it
// (ADR-0021).
type Site struct {
	Account string
	UID     uint32
	Name    string
	// Root is the document root, such as /home/alice/sites/blog/public.
	Root string
	// OldHome is where the account's home was on another server, such as
	// /home2/anna: its programs find it there, too. Empty for nowhere.
	OldHome string
	// Hosts are the names Apache answers for the site: its domains that
	// serve it and its preview. Aliases that redirect stay at the edge.
	Hosts    []string
	PHP      string
	Settings site.PHPSettings
	// MaxChildren bounds the account's PHP workers for this version.
	MaxChildren int
	// NotFoundPage and ForbiddenPage are HTML files of the site, by their paths in it, for
	// Apache's own errors (ADR-0040, decision 6). Empty for Apache's.
	NotFoundPage, ForbiddenPage string
}

// Tools are the database tools (ADR-0023, decision 7): phpMyAdmin and
// Adminer, in their own virtual host on a host name of their own, with
// their own PHP-FPM pool, run by their own user.
type Tools struct {
	// Host is their host name, such as db.203-0-113-10.sslip.io.
	Host string
	PHP  string
}

// ToolsName names the tools' virtual host, pool and logs. No account can
// have it: account names have no hyphen.
const ToolsName = "innkeeper-dbtools"

// ToolsWorkers is how many requests they work on at once.
const ToolsWorkers = 4

// Where the tools live (see package dbtools).
const (
	toolsDir     = "/usr/share/innkeeper/dbtools"
	toolsDataDir = "/var/lib/innkeeper/dbtools"
	toolsRunDir  = "/run/innkeeper/dbtools"
)

// pool is one PHP-FPM master: an account's PHP version, the tools', or an account's
// webmail.
type pool struct {
	// oldHome is where the account's home was elsewhere; empty for nowhere.
	oldHome     string
	account     string
	uid         uint32
	version     string
	maxChildren int
	tools       bool
	webmail     bool
}

// poolName names a pool's files and units, such as alice-84.
func poolName(account, version string) string {
	return account + "-" + strings.ReplaceAll(version, ".", "")
}

// Where pools live.
const (
	poolConfDir = "/etc/innkeeper/php"
	poolSockDir = "/run/innkeeper/php"
	// TempDir has a folder for each account whose PHP runs, with one for the
	// /tmp of each version. Only root writes beside these, so that none can be a
	// link.
	TempDir    = "/home/.innkeeper/tmp"
	unitDir    = "/etc/systemd/system"
	unitPrefix = "innkeeper-php-"
	// IdleAfter is how long a master's workers may have nothing to do before the
	// agent stops it; its socket stays, so the next request starts it.
	IdleAfter = 15 * time.Minute
)

// SocketPath is the socket of an account's pool for a PHP version.
func SocketPath(account, version string) string {
	return poolSockDir + "/" + poolName(account, version) + ".sock"
}

// toolsSocket is the tools' pool's socket.
const toolsSocket = poolSockDir + "/" + ToolsName + ".sock"

func (p pool) socket() string {
	if p.tools {
		return toolsSocket
	}
	if p.webmail {
		return poolSockDir + "/" + WebmailName(p.account) + ".sock"
	}
	return SocketPath(p.account, p.version)
}

// Sync makes Apache's virtual hosts and the accounts' PHP-FPM pools match
// the server's PHP sites, and the database tools if tools is set: it writes
// what is missing or changed, removes what nothing needs, and reloads
// Apache once if anything changed. Ensure must have installed Apache and
// the PHP versions, package dbtools the tools, and package webmail the projects'
// webmail.
func (s *Stack) Sync(ctx context.Context, sites []Site, tools *Tools, webmail ...Webmail) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	fam, err := familyOf(s.OS)
	if err != nil {
		return err
	}
	lay := layouts[fam]
	if !s.exists(lay.binary) {
		if len(sites) == 0 && tools == nil && len(webmail) == 0 {
			return nil // Apache was never installed; nothing to remove.
		}
		return errors.New("apache is not installed")
	}
	pools := map[string]pool{}
	vhosts := map[string]string{}
	for _, st := range sites {
		if _, ok := site.FindPHPVersion(st.PHP); !ok {
			return fmt.Errorf("PHP %q is not a version sites can use", st.PHP)
		}
		name := poolName(st.Account, st.PHP)
		p := pools[name]
		p.account, p.uid, p.version, p.oldHome = st.Account, st.UID, st.PHP, st.OldHome
		p.maxChildren = max(p.maxChildren, st.MaxChildren)
		pools[name] = p
		for file, conf := range vhostConfs(st, lay.logDir) {
			vhosts[file] = conf
		}
		// Logs stay out of homes: Apache opens them as root, so a link in a
		// home would let it write anywhere (ADR-0021).
		if err := s.mkdirMode(lay.logDir+"/"+st.Account+"-"+st.Name, 0o750); err != nil {
			return err
		}
	}

	if tools != nil {
		if _, ok := site.FindPHPVersion(tools.PHP); !ok {
			return fmt.Errorf("PHP %q is not a version the tools can use", tools.PHP)
		}
		if h, err := site.CleanHost(tools.Host); err != nil || h != tools.Host {
			return fmt.Errorf("the tools' host %q is not a host name", tools.Host)
		}
		pools[ToolsName] = pool{version: tools.PHP, maxChildren: ToolsWorkers, tools: true}
		vhosts[ToolsName+".conf"] = toolsVhostConf(*tools, lay.logDir)
		if err := s.mkdirMode(lay.logDir+"/"+ToolsName, 0o750); err != nil {
			return err
		}
	}

	for _, w := range webmail {
		if err := w.check(); err != nil {
			return err
		}
		name := WebmailName(w.Account)
		pools[name] = pool{account: w.Account, uid: w.UID, version: w.PHP, maxChildren: WebmailWorkers, webmail: true}
		vhosts[name+".conf"] = webmailVhostConf(w, lay.logDir)
		if err := s.mkdirMode(lay.logDir+"/"+name, 0o750); err != nil {
			return err
		}
	}

	if len(sites) > 0 {
		if _, err := s.write(LoginPage, loginPage, 0o644); err != nil {
			return err
		}
		for name, body := range wordPressFiles() {
			if _, err := s.write(WordPressFolder+"/"+name, body, 0o644); err != nil {
				return err
			}
		}
		if err := s.mkdirMode(closedDir, 0o755); err != nil {
			return err
		}
	}

	// Before anything of Apache's is written: it needs what is there already.
	if err := s.labelSites(ctx, sites, tools != nil); err != nil {
		return err
	}

	todo := s.todo()
	write := func(path, body string, whats ...string) (bool, error) {
		return todo.Change(s.path(path), []byte(body), 0o644, whats...)
	}
	var restart, start []string
	for name, p := range pools {
		if !p.tools && !p.webmail {
			if err := s.makeTemp(p); err != nil {
				return err
			}
		}
		socket, service := unitPrefix+name+".socket", unitPrefix+name+".service"
		if _, err := write(poolConfDir+"/"+name+".conf", poolConf(p), "restart-"+service); err != nil {
			return err
		}
		if _, err := write(unitDir+"/"+socket, socketUnit(p, lay.user), reloadPHPUnits, "start-"+socket); err != nil {
			return err
		}
		if _, err := write(unitDir+"/"+service, serviceUnit(p, fam, s.selinux()), reloadPHPUnits, "restart-"+service); err != nil {
			return err
		}
		if todo.Has("start-"+socket) || !s.exists(unitDir+"/sockets.target.wants/"+socket) {
			start = append(start, socket)
		}
		if todo.Has("restart-" + service) {
			restart = append(restart, service)
		}
	}
	// What the virtual hosts were before, so that a configuration Apache
	// refuses is undone: left on disk, it would stop Apache at its next
	// start, every site with it.
	previous := map[string][]byte{}
	for name, body := range vhosts {
		path := lay.sitesDir + "/" + name
		old, err := os.ReadFile(s.path(path)) //nolint:gosec // a path from this package
		if err != nil {
			old = nil
		}
		changed, err := write(path, body, reloadApache)
		if err != nil {
			return err
		}
		if changed {
			previous[path] = old
		}
	}

	// What no site needs any more goes, its pool stopped first.
	if err := s.removeExtra(ctx, lay, pools, vhosts); err != nil {
		return err
	}

	if todo.Has(reloadPHPUnits) {
		if err := s.Run.Run(ctx, nil, "systemctl", "daemon-reload"); err != nil {
			return err
		}
		if err := todo.Done(reloadPHPUnits); err != nil {
			return err
		}
	}
	slices.Sort(start)
	slices.Sort(restart)
	if len(start) > 0 {
		if err := s.Run.Run(ctx, nil, "systemctl", append([]string{"enable", "--now"}, start...)...); err != nil {
			return err
		}
		for _, u := range start {
			if err := todo.Done("start-" + u); err != nil {
				return err
			}
		}
	}
	if len(restart) > 0 {
		// A running master takes its new configuration; a stopped one
		// starts with it at its next request.
		if err := s.Run.Run(ctx, nil, "systemctl", append([]string{"try-restart"}, restart...)...); err != nil {
			return err
		}
		for _, u := range restart {
			if err := todo.Done("restart-" + u); err != nil {
				return err
			}
		}
	}
	if todo.Has(reloadApache) {
		if err := s.Run.Run(ctx, nil, lay.ctl, "-t"); err != nil {
			for path, old := range previous {
				if old == nil {
					_ = os.Remove(s.path(path))
				} else {
					_, _ = s.write(path, old, 0o644)
				}
			}
			return fmt.Errorf("the Apache configuration does not pass its check, so the sites' changes were undone: %w", err)
		}
		if err := s.reload(ctx, lay); err != nil {
			return err
		}
		return todo.Done(reloadApache)
	}
	return nil
}

// CloseSockets keeps visitors from starting an account's PHP, until Sync finds that it is needed.
func (s *Stack) CloseSockets(ctx context.Context, account string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	open, err := os.ReadDir(s.path(unitDir + "/sockets.target.wants"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var units []string
	for _, e := range open {
		if version, ok := strings.CutPrefix(e.Name(), unitPrefix+account+"-"); ok && !strings.Contains(version, "-") && strings.HasSuffix(version, ".socket") {
			units = append(units, e.Name())
		}
	}
	if len(units) == 0 {
		return nil
	}
	// Sync starts those that are not enabled.
	return s.Run.Run(ctx, nil, "systemctl", append([]string{"disable", "--now"}, units...)...)
}

// removeExtra removes the virtual hosts and pools that no site needs.
func (s *Stack) removeExtra(ctx context.Context, lay layout, pools map[string]pool, vhosts map[string]string) error {
	todo := s.todo()
	entries, err := os.ReadDir(s.path(lay.sitesDir))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, e := range entries {
		if _, ok := vhosts[e.Name()]; ok || !strings.HasSuffix(e.Name(), ".conf") {
			continue
		}
		if err := todo.Add(reloadApache); err != nil {
			return err
		}
		if err := os.Remove(s.path(lay.sitesDir + "/" + e.Name())); err != nil {
			return err
		}
		// The site's logs go with it.
		if err := os.RemoveAll(s.path(lay.logDir + "/" + strings.TrimSuffix(e.Name(), ".conf"))); err != nil {
			return err
		}
	}
	units, err := os.ReadDir(s.path(unitDir))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, e := range units {
		name, ok := strings.CutSuffix(strings.TrimPrefix(e.Name(), unitPrefix), ".socket")
		if !ok || !strings.HasPrefix(e.Name(), unitPrefix) {
			continue
		}
		if _, keep := pools[name]; keep {
			continue
		}
		unit := unitPrefix + name
		if err := todo.Add(reloadPHPUnits); err != nil {
			return err
		}
		if err := s.Run.Run(ctx, nil, "systemctl", "disable", "--now", unit+".socket", unit+".service"); err != nil {
			return err
		}
		for _, f := range []string{unitDir + "/" + unit + ".socket", unitDir + "/" + unit + ".service", poolConfDir + "/" + name + ".conf"} {
			if err := os.Remove(s.path(f)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
		// Nothing of it is to be started again.
		if err := todo.Done("start-"+unit+".socket", "restart-"+unit+".service"); err != nil {
			return err
		}
	}
	return nil
}

// temp is the folder that a pool has as its /tmp. Each pool empties its own.
func (p pool) temp() string { return TempDir + "/" + p.account + "/" + p.version }

// makeTemp makes that folder. systemd mounts it before it runs anything of the
// pool's service, so the service cannot.
func (s *Stack) makeTemp(p pool) error {
	dir := p.temp()
	for _, d := range []string{path.Dir(TempDir), TempDir, path.Dir(dir)} {
		if err := s.mkdirMode(d, 0o711); err != nil {
			return err
		}
	}
	if err := s.mkdirMode(dir, 0o700); err != nil {
		return err
	}
	chown := s.Chown
	if chown == nil {
		chown = os.Lchown
	}
	return chown(s.path(dir), int(p.uid), int(p.uid))
}

// selinux reports whether SELinux is on, so that pools need their context
// and sites their labels (ADR-0005, decisions 4 and 5).
func (s *Stack) selinux() bool {
	fam, _ := familyOf(s.OS)
	return fam == rhel && s.exists("/sys/fs/selinux/enforce")
}

// selinuxModule lets systemd start the version's PHP-FPM in
// unconfined_service_t, and Apache (httpd_t) connect to the pools'
// sockets, which that domain owns.
const selinuxModule = `; Written by innkeeper-agent (ADR-0005, ADR-0021).
(allow unconfined_service_t httpd_exec_t (file (entrypoint)))
(allow httpd_t unconfined_service_t (unix_stream_socket (connectto)))
`

// labelSites labels the PHP sites' document roots for Apache, on
// AlmaLinux with SELinux on: httpd_user_content_t, with the
// httpd_enable_homedirs boolean, so Apache reads the sites and nothing
// else in homes. It also loads Innkeeper's policy module and labels the
// pools' sockets.
func (s *Stack) labelSites(ctx context.Context, sites []Site, tools bool) error {
	// A site that goes, and comes back with other files, is labelled again.
	there := map[string]bool{"label tools": true}
	for _, st := range sites {
		there["label "+st.Root], there["label "+publishedStorage(st)] = true, true
	}
	maps.DeleteFunc(s.ready, func(key string, _ bool) bool { return strings.HasPrefix(key, "label ") && !there[key] })
	if !s.selinux() || (len(sites) == 0 && !tools) {
		return nil
	}
	if !s.ready["selinux"] {
		mod, err := s.write("/etc/innkeeper/selinux/innkeeper-php.cil", []byte(selinuxModule), 0o644)
		if err != nil {
			return err
		}
		if mod || !s.ready["selinux"] {
			if err := s.Run.Run(ctx, nil, "semodule", "-i", "/etc/innkeeper/selinux/innkeeper-php.cil"); err != nil {
				return err
			}
		}
		if err := s.fcontext(ctx, "httpd_var_run_t", poolSockDir+"(/.*)?"); err != nil {
			return err
		}
		if err := s.Run.Run(ctx, nil, "setsebool", "-P", "httpd_enable_homedirs", "on"); err != nil {
			return err
		}
		if s.ready == nil {
			s.ready = map[string]bool{}
		}
		s.ready["selinux"] = true
	}
	for _, st := range sites {
		// The folder of a site that is still to be made is labelled once it is
		// there: other sites, and the database tools, do not wait for it.
		if s.ready["label "+st.Root] || !s.exists(st.Root) {
			continue
		}
		if err := s.fcontext(ctx, siteType, regexp.QuoteMeta(st.Root)+"(/.*)?"); err != nil {
			return err
		}
		if err := s.fcontext(ctx, siteType, regexp.QuoteMeta(publishedStorage(st))+"(/.*)?"); err != nil {
			return err
		}
		if err := s.Run.Run(ctx, nil, "restorecon", "-R", st.Root); err != nil {
			return err
		}
		s.ready["label "+st.Root] = true
	}
	// A Laravel app's folder comes later than its site.
	for _, st := range sites {
		dir := publishedStorage(st)
		if s.ready["label "+dir] || !s.exists(dir) {
			continue
		}
		if err := s.Run.Run(ctx, nil, "restorecon", "-R", dir); err != nil {
			return err
		}
		s.ready["label "+dir] = true
	}
	// The database tools' files, which Apache serves the static parts of.
	if tools && !s.ready["label tools"] {
		if err := s.fcontext(ctx, "httpd_sys_content_t", toolsDir+"(/.*)?"); err != nil {
			return err
		}
		if err := s.Run.Run(ctx, nil, "restorecon", "-R", toolsDir); err != nil {
			return err
		}
		s.ready["label tools"] = true
	}
	return nil
}

// Relabel has the next Sync give the files of the sites in a home their labels
// again: others took their places.
func (s *Stack) Relabel(home string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.ready, func(key string, _ bool) bool { return strings.HasPrefix(key, "label "+home+"/") })
}

// fcontext adds a file context rule, or changes the one that exists.
func (s *Stack) fcontext(ctx context.Context, typ, spec string) error {
	err := s.Run.Run(ctx, nil, "semanage", "fcontext", "-a", "-t", typ, spec)
	if err != nil && strings.HasPrefix(spec, "/run/") && strings.Contains(err.Error(), "equivalency rule") {
		// Where the policy knows /run as /var/run, as on AlmaLinux 9, a rule has
		// to be for that name. It goes for both.
		return s.fcontext(ctx, typ, "/var"+spec)
	}
	if err != nil && strings.Contains(err.Error(), "already defined") {
		err = s.Run.Run(ctx, nil, "semanage", "fcontext", "-m", "-t", typ, spec)
	}
	return err
}

// lastWork is what a master's workers had done when somebody last looked, and
// since when that is all.
type lastWork struct {
	done  string
	since time.Time
}

// StopIdle stops the PHP-FPM masters whose workers have done nothing for
// IdleAfter. work says whether a unit runs, and what its workers have done: a
// text that changes whenever one of them works.
func (s *Stack) StopIdle(ctx context.Context, now time.Time, work func(unit string) (active bool, done string, err error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	units, err := os.ReadDir(s.path(unitDir))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if s.work == nil {
		s.work = map[string]lastWork{}
	}
	var errs []error
	for _, e := range units {
		if !strings.HasPrefix(e.Name(), unitPrefix) || !strings.HasSuffix(e.Name(), ".service") {
			continue
		}
		active, done, err := work(e.Name())
		last, seen := s.work[e.Name()]
		switch {
		case err != nil:
			errs = append(errs, err)
		case !active:
			delete(s.work, e.Name())
		case !seen || last.done != done:
			s.work[e.Name()] = lastWork{done: done, since: now}
		case now.Sub(last.since) >= IdleAfter:
			if err := s.Run.Run(ctx, nil, "systemctl", "stop", e.Name()); err != nil {
				errs = append(errs, err)
			}
			delete(s.work, e.Name())
		}
	}
	return errors.Join(errs...)
}

// PoolWork is what StopIdle asks: systemd for the master and its control group,
// and the kernel for the workers in it.
func PoolWork(ctx context.Context) func(unit string) (bool, string, error) {
	return func(unit string) (bool, string, error) {
		out, err := outputOf(ctx, "systemctl", "show", "-p", "ActiveState", "-p", "MainPID", "-p", "ControlGroup", unit)
		if err != nil {
			return false, "", err
		}
		about := map[string]string{}
		for line := range strings.SplitSeq(out, "\n") {
			k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
			about[k] = v
		}
		if about["ActiveState"] != "active" {
			return false, "", nil
		}
		done, err := workDone("/", about["ControlGroup"], about["MainPID"])
		return true, done, err
	}
}

// workDone tells what the workers in a master's control group have done, each as
// its ID, the processor time that it used, and how often it waited for
// something. A worker without a visitor waits for the next one, and nothing of it
// changes. The master looks after its workers every second, so it does not count.
func workDone(root, group, master string) (string, error) {
	ids, err := os.ReadFile(filepath.Join(root, "sys/fs/cgroup", group, "cgroup.procs")) //nolint:gosec // the kernel's
	if err != nil {
		return "", fmt.Errorf("read the processes of %s: %w", group, err)
	}
	var out []string
	for _, id := range strings.Fields(string(ids)) {
		if id == master {
			continue
		}
		// It may be gone by now.
		stat, err := os.ReadFile(filepath.Join(root, "proc", id, "stat")) //nolint:gosec // the kernel's
		if err != nil {
			continue
		}
		status, err := os.ReadFile(filepath.Join(root, "proc", id, "status")) //nolint:gosec // the kernel's
		if err != nil {
			continue
		}
		// The name in brackets may hold anything, so the fields count from its end:
		// the 14th and 15th are the time in the program and in the kernel.
		fields := strings.Fields(string(stat[bytes.LastIndexByte(stat, ')')+1:]))
		if len(fields) < 13 {
			continue
		}
		waited := ""
		for line := range strings.Lines(string(status)) {
			if v, ok := strings.CutPrefix(line, "voluntary_ctxt_switches:"); ok {
				waited = strings.TrimSpace(v)
			}
		}
		out = append(out, id+":"+fields[11]+"+"+fields[12]+":"+waited)
	}
	slices.Sort(out)
	return strings.Join(out, " "), nil
}

// LogFile is where Apache writes a PHP site's access or error log.
func (s *Stack) LogFile(account, siteName string, errorLog bool) (string, error) {
	fam, err := familyOf(s.OS)
	if err != nil {
		return "", err
	}
	name := "access.log"
	if errorLog {
		name = "error.log"
	}
	return s.path(layouts[fam].logDir + "/" + account + "-" + siteName + "/" + name), nil
}
