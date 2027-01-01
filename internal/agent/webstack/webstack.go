// SPDX-License-Identifier: AGPL-3.0-only

// Package webstack installs and configures Apache and PHP on a server when
// its first PHP site needs them (ADR-0021): the distribution's Apache,
// behind the edge on a loopback port only the edge may reach, with the
// read-only view of /home that follows no links (ADR-0017), and PHP-FPM
// from Ondřej Surý's packages on Ubuntu or Remi's on AlmaLinux, whose
// signing keys are pinned here.
package webstack

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

// Where Apache listens: on loopback only, behind the edge. 8008 is one of
// the ports SELinux lets Apache (httpd_t) bind on AlmaLinux (http_port_t).
const (
	ApacheHost = "127.0.0.1"
	ApachePort = 8008
)

// ApacheAddr is Apache's address, as the edge's routes name it.
var ApacheAddr = ApacheHost + ":" + strconv.Itoa(ApachePort)

// The read-only view of /home that follows no links, which Apache sees as
// /home (ADR-0017), and the units Innkeeper adds.
const (
	ViewPath     = "/run/innkeeper/webhome"
	ViewUnit     = "run-innkeeper-webhome.mount"
	FirewallUnit = "innkeeper-web-firewall.service"
	firewallFile = "/etc/innkeeper/web-firewall.nft"
	// nftTable holds the rule that lets only the edge reach Apache.
	nftTable = "innkeeper_web"
	// EdgeUser is the edge's system user, the one allowed to connect.
	EdgeUser = "innkeeper-edge"
)

// The pinned signing keys of the PHP repositories (D3 of the P1 plan).
var (
	//go:embed keys/ondrej-php.asc
	ondrejKey []byte
	//go:embed keys/remi-el9.asc
	remiEL9Key []byte
)

// Runner runs a system command, with env added to the agent's own
// environment. Tests use a fake.
type Runner interface {
	Run(ctx context.Context, env []string, name string, args ...string) error
}

// ExecRunner runs commands for real; their output becomes the error.
type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, env []string, name string, args ...string) error {
	if name == "apt-get" || name == "dnf" {
		unlock, err := lockPackages(ctx, packagesLock)
		if err != nil {
			return err
		}
		defer unlock()
	}
	return execute(ctx, env, name, args...)
}

func execute(ctx context.Context, env []string, name string, args ...string) error {
	// The commands and their arguments come from this package: package
	// names from a fixed list and versions checked against site.PHPVersions.
	// They run with the usual umask, 022: the agent's unit sets 077, under
	// which packages' scripts would leave files such as php.ini readable by
	// root only. The shell only sets it; the command and its arguments are
	// passed as its positional parameters, never parsed.
	shArgs := append([]string{"-c", `umask 022 && exec "$0" "$@"`, name}, args...)
	switch name {
	case "apt-get":
		shArgs = append(shArgs, "-o", "DPkg::Lock::Timeout="+strconv.Itoa(int(patience.Seconds())))
	case "dnf":
		// One source that is away does not hold up packages from the others, as
		// with apt. A package that comes from it is then not found, and the
		// agent tries again. A mirror that only trickles is left for the next one
		// after 20 seconds: dnf takes 1 kB a second for enough, and with that the
		// lists of EPEL alone take hours, while all else waits for the lock.
		shArgs = append(shArgs, "--setopt=*.skip_if_unavailable=True", "--setopt=timeout=20", "--setopt=minrate=50k")
	}
	var out bytes.Buffer
	run := func() error {
		out.Reset()
		cmd := exec.CommandContext(ctx, "/bin/sh", shArgs...) //nolint:gosec // see above
		// Some of what the commands say is looked for: it must be in English.
		cmd.Env = append(append(os.Environ(), "LC_MESSAGES=C"), env...)
		cmd.Stdout = &out
		cmd.Stderr = &out
		return cmd.Run()
	}
	err := run()
	// The option above does not go for the lock of apt's lists.
	for end := time.Now().Add(patience); err != nil && othersWork(name, out.String()) && time.Now().Before(end); {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pause):
		}
		err = run()
	}
	if err != nil {
		msg := strings.TrimSpace(out.String())
		if len(msg) > 2000 {
			msg = "…" + msg[len(msg)-2000:]
		}
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("%s %s: %s", name, strings.Join(args, " "), msg)
	}
	return nil
}

// othersWork says that a command failed because another one like it was at work:
// the apt with which a new server updates itself, or a package that changes
// SELinux's policy while it is installed. dnf waits by itself.
func othersWork(name, said string) bool {
	switch name {
	case "apt-get":
		return strings.Contains(said, "Could not get lock")
	case "semanage", "semodule", "setsebool":
		return strings.Contains(said, "Could not get direct transaction lock")
	}
	return false
}

// patience is how long a command waits for others.
const patience = 10 * time.Minute

// pause lies between two tries; tests shorten it.
var pause = 5 * time.Second

// packagesLock is the file whose lock the agent holds while it runs the
// package manager. apt fails at once while another apt works, and the agent
// may install Podman while it installs something else.
const packagesLock = "/run/innkeeper/packages.lock"

// lockPackages waits for the lock and returns what frees it.
func lockPackages(ctx context.Context, name string) (unlock func(), err error) {
	if err := sysfile.MkdirAll(filepath.Dir(name)); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(name, os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // a fixed path
	if err != nil {
		return nil, err
	}
	for {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) //nolint:gosec // a descriptor
		if err == nil {
			return func() { _ = f.Close() }, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EINTR) {
			_ = f.Close()
			return nil, fmt.Errorf("lock %s: %w", name, err)
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// outputOf runs a command and returns its standard output.
func outputOf(ctx context.Context, name string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, name, args...).Output() //nolint:gosec // fixed commands from this package
	if err != nil {
		return "", fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return string(out), nil
}

// OS is what Stack needs to know of the distribution, from /etc/os-release.
type OS struct {
	ID        string
	IDLike    []string
	VersionID string
	Codename  string
}

// family is the kind of distribution: its packages and Apache's layout.
type family int

const (
	ubuntu family = iota + 1
	rhel
)

func familyOf(o OS) (family, error) {
	switch {
	case o.ID == "ubuntu":
		if o.Codename == "" {
			return 0, errors.New("/etc/os-release names no VERSION_CODENAME")
		}
		return ubuntu, nil
	case o.ID == "almalinux" || o.ID == "rocky" || o.ID == "rhel" || slices.Contains(o.IDLike, "rhel"):
		if major, _, _ := strings.Cut(o.VersionID, "."); major != "9" {
			return 0, fmt.Errorf("PHP sites need Enterprise Linux 9, not %s", o.VersionID)
		}
		return rhel, nil
	}
	return 0, fmt.Errorf("PHP sites are not supported on %s %s yet", o.ID, o.VersionID)
}

// Stack installs and configures Apache and PHP.
type Stack struct {
	// Root is where the file system starts: "/" on a server, a temporary
	// directory in tests.
	Root string
	OS   OS
	Run  Runner
	// Check makes sure that Apache answers; nil means an HTTP request to
	// its address.
	Check func(ctx context.Context) error
	// EdgeUID returns the edge's UID, for the firewall rule; nil looks up
	// the user in Root's /etc/passwd.
	EdgeUID func() (uint32, bool)
	// Chown gives a folder to an account; nil means os.Lchown, which only root
	// can use.
	Chown func(name string, uid, gid int) error

	mu sync.Mutex
	// ready holds the PHP versions this process has made sure of, so that
	// each site's apply does not run the whole sequence again.
	ready map[string]bool
	// work is what each pool's workers had done when somebody last looked (StopIdle).
	work map[string]lastWork
}

// New returns the Stack for a real server.
func New(o OS) *Stack { return &Stack{Root: "/", OS: o, Run: ExecRunner{}} }

// layout is where a family keeps Apache and PHP.
type layout struct {
	service  string // Apache's systemd service
	user     string // Apache's user
	binary   string // Apache's program, which shows it is installed
	ctl      string
	confFile string // Innkeeper's Apache configuration
	sitesDir string // the sites' virtual hosts
	// logDir holds a folder of logs per site, inside the distribution's
	// own log directory, whose SELinux label Apache may write.
	logDir string
}

var layouts = map[family]layout{
	ubuntu: {
		service: "apache2.service", user: "www-data", binary: "/usr/sbin/apache2", ctl: "apache2ctl",
		confFile: "/etc/apache2/conf-available/innkeeper.conf", sitesDir: "/etc/apache2/innkeeper/sites",
		logDir: "/var/log/apache2/innkeeper",
	},
	rhel: {
		service: "httpd.service", user: "apache", binary: "/usr/sbin/httpd", ctl: "apachectl",
		confFile: "/etc/httpd/conf.d/innkeeper.conf", sitesDir: "/etc/httpd/innkeeper/sites",
		logDir: "/var/log/httpd/innkeeper",
	},
}

// Services returns the names of Apache's systemd unit on the systems that
// Innkeeper runs on.
func Services() []string { return []string{layouts[ubuntu].service, layouts[rhel].service} }

// Ensure makes sure Apache and the given PHP versions are installed,
// configured and running. It does nothing for versions it already made
// sure of in this process.
func (s *Stack) Ensure(ctx context.Context, versions []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	versions = slices.Clone(versions)
	slices.Sort(versions)
	versions = slices.Compact(versions)
	todo := false
	for _, v := range versions {
		if _, ok := site.FindPHPVersion(v); !ok {
			return fmt.Errorf("PHP %q is not a version sites can use", v)
		}
		todo = todo || !s.ready[v]
	}
	if !todo && s.ready[""] {
		return nil
	}
	fam, err := familyOf(s.OS)
	if err != nil {
		return err
	}
	lay := layouts[fam]
	if err := s.install(ctx, fam, lay, versions); err != nil {
		return err
	}
	if err := s.configure(ctx, fam, lay); err != nil {
		return err
	}
	if s.ready == nil {
		s.ready = map[string]bool{}
	}
	s.ready[""] = true
	for _, v := range versions {
		s.ready[v] = true
	}
	return nil
}

// EnsureCLI makes sure a PHP version's command-line program is installed,
// with the extensions PHP sites get, for a project's processes (ADR-0025,
// decision 5), and returns the program. It leaves Apache and PHP-FPM alone.
func (s *Stack) EnsureCLI(ctx context.Context, version string) (string, error) {
	if _, ok := site.FindPHPVersion(version); !ok {
		return "", fmt.Errorf("PHP %q is not a version sites can use", version)
	}
	fam, err := familyOf(s.OS)
	if err != nil {
		return "", err
	}
	cli := CLIBinary(fam == ubuntu, version)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.exists(cli) {
		return cli, nil
	}
	if err := s.repositories(ctx, fam); err != nil {
		return "", err
	}
	required, optional := cliPackages(fam, version)
	if err := s.packages(ctx, fam, required...); err != nil {
		return "", fmt.Errorf("install %s: %w", strings.Join(required, " "), err)
	}
	for _, p := range optional {
		_ = s.packages(ctx, fam, p)
	}
	if !s.exists(cli) {
		return "", fmt.Errorf("PHP %s's packages are installed, but %s is not there", version, cli)
	}
	return cli, nil
}

// CLIBinary is a PHP version's command-line program: Debian's, or Remi's
// under /opt/remi, which the cage shows.
func CLIBinary(ubuntuFamily bool, version string) string {
	if ubuntuFamily {
		return "/usr/bin/php" + version
	}
	return "/opt/remi/php" + strings.ReplaceAll(version, ".", "") + "/root/usr/bin/php"
}

// cliPackages are phpPackages with the command-line program in place of
// PHP-FPM.
func cliPackages(fam family, version string) (required, optional []string) {
	required, optional = phpPackages(fam, version)
	for i, p := range required {
		if strings.HasSuffix(p, "-fpm") {
			required[i] = strings.TrimSuffix(p, "fpm") + "cli"
		}
	}
	return required, optional
}

// install adds the repositories and installs what is missing.
func (s *Stack) install(ctx context.Context, fam family, lay layout, versions []string) error {
	var required, optional, masks []string
	if !s.exists(lay.binary) {
		required = append(required, apachePackage(fam))
		if fam == ubuntu {
			// Debian starts a service when it is installed: Apache would
			// try port 80, which the edge holds, before it is configured.
			masks = append(masks, lay.service)
		}
	}
	for _, v := range versions {
		if s.exists(fpmBinary(fam, v)) {
			continue
		}
		r, o := phpPackages(fam, v)
		required = append(required, r...)
		optional = append(optional, o...)
		// Only Innkeeper's units run PHP-FPM (ADR-0021).
		masks = append(masks, distroFPMService(fam, v))
	}
	if len(required) == 0 {
		return nil
	}
	if err := s.repositories(ctx, fam); err != nil {
		return err
	}
	for _, u := range masks {
		if err := s.Run.Run(ctx, nil, "systemctl", "mask", u); err != nil {
			return err
		}
	}
	if err := s.packages(ctx, fam, required...); err != nil {
		return fmt.Errorf("install %s: %w", strings.Join(required, " "), err)
	}
	// Extensions that some versions build in or package differently: each
	// is installed if its package exists.
	for _, p := range optional {
		_ = s.packages(ctx, fam, p)
	}
	return nil
}

func (s *Stack) packages(ctx context.Context, fam family, pkgs ...string) error {
	if fam == ubuntu {
		args := append([]string{"install", "-y", "-q", "--no-install-recommends", "-o", "Dpkg::Options::=--force-confold"}, pkgs...)
		return s.Run.Run(ctx, []string{"DEBIAN_FRONTEND=noninteractive"}, "apt-get", args...)
	}
	return s.Run.Run(ctx, nil, "dnf", append([]string{"install", "-y", "-q", "--setopt=install_weak_deps=False"}, pkgs...)...)
}

// repositories adds the PHP repository with its pinned key.
func (s *Stack) repositories(ctx context.Context, fam family) error {
	if fam == ubuntu {
		key, err := s.write("/etc/apt/keyrings/innkeeper-ondrej-php.asc", ondrejKey, 0o644)
		if err != nil {
			return err
		}
		src, err := s.write("/etc/apt/sources.list.d/innkeeper-ondrej-php.sources", []byte(ondrejSources(s.OS.Codename)), 0o644)
		if err != nil {
			return err
		}
		if key || src || !s.ready[""] {
			return s.Run.Run(ctx, []string{"DEBIAN_FRONTEND=noninteractive"}, "apt-get", "update", "-q")
		}
		return nil
	}
	// Remi's packages need EPEL, which needs CodeReady Builder; AlmaLinux
	// ships EPEL's release package in its own signed repository.
	if err := s.Run.Run(ctx, nil, "dnf", "install", "-y", "-q", "epel-release", "dnf-plugins-core"); err != nil {
		return err
	}
	if err := s.Run.Run(ctx, nil, "dnf", "config-manager", "--set-enabled", "crb"); err != nil {
		return err
	}
	if _, err := s.write("/etc/pki/rpm-gpg/RPM-GPG-KEY-innkeeper-remi-el9", remiEL9Key, 0o644); err != nil {
		return err
	}
	_, err := s.write("/etc/yum.repos.d/innkeeper-remi-safe.repo", []byte(remiRepo), 0o644)
	return err
}

func apachePackage(fam family) string {
	if fam == ubuntu {
		return "apache2"
	}
	return "httpd"
}

// phpPackages are a version's PHP-FPM with the extensions WordPress and
// Laravel need (ADR-0021), and those that only some versions package.
func phpPackages(fam family, version string) (required, optional []string) {
	if fam == ubuntu {
		for _, e := range []string{"fpm", "mysql", "pgsql", "sqlite3", "intl", "mbstring", "xml", "curl", "gd", "zip", "bcmath"} {
			required = append(required, "php"+version+"-"+e)
		}
		for _, e := range []string{"opcache", "json"} {
			optional = append(optional, "php"+version+"-"+e)
		}
		return required, optional
	}
	scl := "php" + strings.ReplaceAll(version, ".", "") + "-php-"
	// process is posix and pcntl, which Debian builds into PHP itself; pdo
	// has SQLite's extensions.
	for _, e := range []string{"fpm", "mysqlnd", "pgsql", "pdo", "intl", "mbstring", "xml", "gd", "pecl-zip", "bcmath", "process"} {
		required = append(required, scl+e)
	}
	for _, e := range []string{"opcache", "sodium", "json"} {
		optional = append(optional, scl+e)
	}
	return required, optional
}

// fpmBinary is a version's PHP-FPM program, which shows it is installed.
func fpmBinary(fam family, version string) string {
	if fam == ubuntu {
		return "/usr/sbin/php-fpm" + version
	}
	return "/opt/remi/php" + strings.ReplaceAll(version, ".", "") + "/root/usr/sbin/php-fpm"
}

// distroFPMService is the PHP-FPM service a version's package brings.
func distroFPMService(fam family, version string) string {
	if fam == ubuntu {
		return "php" + version + "-fpm.service"
	}
	return "php" + strings.ReplaceAll(version, ".", "") + "-php-fpm.service"
}

// What is to be done once files were changed: see sysfile.Todo.
const (
	reloadApache    = "reload-apache"
	restartApache   = "restart-apache"
	restartFirewall = "restart-web-firewall"
	reloadPHPUnits  = "reload-php-units"
)

func (s *Stack) todo() sysfile.Todo { return sysfile.Todo(s.path(sysfile.TodoDir)) }

// configure writes Innkeeper's Apache configuration, the view and the
// firewall rule, and starts or reloads Apache.
func (s *Stack) configure(ctx context.Context, fam family, lay layout) error {
	// What changed decides what is reloaded: Apache's configuration needs a
	// graceful reload; its drop-in and the view need a new process; the
	// rule file needs its unit to load it again.
	todo := s.todo()
	write := func(path, body string, whats ...string) error {
		_, err := todo.Change(s.path(path), []byte(body), 0o644, whats...)
		return err
	}
	if err := s.mkdir(lay.sitesDir); err != nil {
		return err
	}
	if err := write(lay.confFile, innkeeperConf(lay.sitesDir), reloadApache); err != nil {
		return err
	}
	// The sites' logs rotate daily and are kept 14 days.
	if err := write("/etc/logrotate.d/innkeeper-sites", logrotateConf(lay)); err != nil {
		return err
	}
	configureFamily := s.configureRHEL
	if fam == ubuntu {
		configureFamily = func() (bool, error) { return s.configureUbuntu(ctx) }
	}
	if c, err := configureFamily(); err != nil {
		return err
	} else if c {
		if err := todo.Add(reloadApache); err != nil {
			return err
		}
	}
	// Apache's user reads the sites through the innkeeper-web group.
	if err := s.Run.Run(ctx, nil, "usermod", "--append", "--groups", account.WebGroup, lay.user); err != nil {
		return err
	}
	uid, ok := s.edgeUID()
	if !ok {
		return fmt.Errorf("the %s user does not exist: install the innkeeper-edge package", EdgeUser)
	}
	if err := write(firewallFile, firewallRules(uid), restartFirewall); err != nil {
		return err
	}
	for path, body := range map[string]string{
		"/etc/systemd/system/" + ViewUnit:                          viewUnit,
		"/etc/systemd/system/" + FirewallUnit:                      firewallUnit(lay.service),
		"/etc/systemd/system/" + lay.service + ".d/innkeeper.conf": apacheDropIn,
	} {
		if err := write(path, body, restartApache, restartFirewall); err != nil {
			return err
		}
	}
	steps := [][]string{{"daemon-reload"}, {"enable", "--now", ViewUnit, FirewallUnit}}
	if todo.Has(restartFirewall) {
		steps = append(steps, []string{"restart", FirewallUnit})
	}
	for _, args := range steps {
		if err := s.Run.Run(ctx, nil, "systemctl", args...); err != nil {
			return err
		}
	}
	if err := todo.Done(restartFirewall); err != nil {
		return err
	}
	if err := s.Run.Run(ctx, nil, lay.ctl, "-t"); err != nil {
		return fmt.Errorf("the Apache configuration does not pass its check: %w", err)
	}
	for _, args := range [][]string{{"unmask", lay.service}, {"enable", lay.service}} {
		if err := s.Run.Run(ctx, nil, "systemctl", args...); err != nil {
			return err
		}
	}
	running := s.Run.Run(ctx, nil, "systemctl", "is-active", "--quiet", lay.service) == nil
	switch {
	case !running || todo.Has(restartApache):
		if err := s.Run.Run(ctx, nil, "systemctl", "restart", lay.service); err != nil {
			return err
		}
	case todo.Has(reloadApache):
		if err := s.reload(ctx, lay); err != nil {
			return err
		}
	}
	if err := todo.Done(restartApache, reloadApache); err != nil {
		return err
	}
	return s.check(ctx)
}

// reload has Apache read its configuration again, once that has passed its check. If it does not run, it starts.
func (s *Stack) reload(ctx context.Context, lay layout) error {
	return s.Run.Run(ctx, nil, "systemctl", "reload-or-restart", lay.service)
}

// configureUbuntu sets the port, the modules and the configurations with
// Debian's tools.
func (s *Stack) configureUbuntu(ctx context.Context) (bool, error) {
	changed, err := s.write("/etc/apache2/ports.conf", []byte(portsConf), 0o644)
	if err != nil {
		return false, err
	}
	enabled, err := s.enabledModules()
	if err != nil {
		return false, err
	}
	for _, m := range enabled {
		if !slices.Contains(apacheModules, m) {
			if err := s.Run.Run(ctx, nil, "a2dismod", "-q", "-f", m); err != nil {
				return false, err
			}
			changed = true
		}
	}
	for _, m := range apacheModules {
		if !slices.Contains(enabled, m) {
			if err := s.Run.Run(ctx, nil, "a2enmod", "-q", m); err != nil {
				return false, err
			}
			changed = true
		}
	}
	// security sets ServerTokens OS, which innkeeper.conf replaces;
	// serve-cgi-bin and the default site have no use behind the edge.
	for _, off := range [][2]string{
		{"a2disconf", "conf-enabled/security.conf"},
		{"a2disconf", "conf-enabled/serve-cgi-bin.conf"},
		{"a2dissite", "sites-enabled/000-default.conf"},
	} {
		if s.exists("/etc/apache2/" + off[1]) {
			name := strings.TrimSuffix(filepath.Base(off[1]), ".conf")
			if err := s.Run.Run(ctx, nil, off[0], "-q", name); err != nil {
				return false, err
			}
			changed = true
		}
	}
	if !s.exists("/etc/apache2/conf-enabled/innkeeper.conf") {
		if err := s.Run.Run(ctx, nil, "a2enconf", "-q", "innkeeper"); err != nil {
			return false, err
		}
		changed = true
	}
	return changed, nil
}

// enabledModules lists the modules Debian's mods-enabled loads.
func (s *Stack) enabledModules() ([]string, error) {
	entries, err := os.ReadDir(s.path("/etc/apache2/mods-enabled"))
	if err != nil {
		return nil, fmt.Errorf("read Apache's enabled modules: %w", err)
	}
	var out []string
	for _, e := range entries {
		if name, ok := strings.CutSuffix(e.Name(), ".load"); ok {
			out = append(out, name)
		}
	}
	return out, nil
}

// configureRHEL sets the port and loads Innkeeper's module list instead
// of the distribution's, in httpd.conf.
func (s *Stack) configureRHEL() (bool, error) {
	for _, m := range rhelModules() {
		if !s.exists("/usr/lib64/httpd/modules/mod_" + m + ".so") {
			return false, fmt.Errorf("the Apache module %s is missing", m)
		}
	}
	modules, err := s.write("/etc/httpd/innkeeper/modules.conf", []byte(rhelModulesConf()), 0o644)
	if err != nil {
		return false, err
	}
	conf := s.path("/etc/httpd/conf/httpd.conf")
	b, err := os.ReadFile(conf) //nolint:gosec // a fixed path under Root
	if err != nil {
		return false, fmt.Errorf("read httpd.conf: %w", err)
	}
	edited, err := editHTTPDConf(string(b))
	if err != nil {
		return false, err
	}
	if edited == string(b) {
		return modules, nil
	}
	if err := os.WriteFile(conf, []byte(edited), 0o644); err != nil { //nolint:gosec // Apache's configuration is world-readable on AlmaLinux
		return false, fmt.Errorf("write httpd.conf: %w", err)
	}
	return true, nil
}

// editHTTPDConf makes httpd.conf listen on Apache's loopback address only
// and load Innkeeper's module list instead of conf.modules.d.
func editHTTPDConf(conf string) (string, error) {
	listen, modules := false, false
	lines := strings.Split(conf, "\n")
	out := lines[:0]
	for _, line := range lines {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "Listen "):
			if !listen {
				out = append(out, "Listen "+ApacheAddr)
				listen = true
			}
			continue
		case t == "Include conf.modules.d/*.conf" || t == "Include innkeeper/modules.conf":
			out = append(out, "Include innkeeper/modules.conf")
			modules = true
			continue
		}
		out = append(out, line)
	}
	if !listen || !modules {
		return "", errors.New("httpd.conf has no Listen line or no Include of conf.modules.d: Innkeeper cannot configure it")
	}
	return strings.Join(out, "\n"), nil
}

// check makes sure Apache answers on its address; the default virtual
// host refuses every request.
func (s *Stack) check(ctx context.Context) error {
	if s.Check != nil {
		return s.Check(ctx)
	}
	client := &http.Client{Timeout: 3 * time.Second}
	var last error
	for range 20 {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+ApacheAddr+"/", nil)
		if err != nil {
			return err
		}
		req.Host = "check.innkeeper.invalid"
		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusForbidden {
				return nil
			}
			last = fmt.Errorf("an unknown host got %s from Apache, not 403 Forbidden", resp.Status)
		} else {
			last = err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	return fmt.Errorf("no answer from Apache on %s: %w", ApacheAddr, last)
}

// edgeUID is the edge user's UID.
func (s *Stack) edgeUID() (uint32, bool) {
	if s.EdgeUID != nil {
		return s.EdgeUID()
	}
	b, err := os.ReadFile(s.path("/etc/passwd"))
	if err != nil {
		return 0, false
	}
	for line := range strings.SplitSeq(string(b), "\n") {
		f := strings.Split(line, ":")
		if len(f) > 2 && f[0] == EdgeUser {
			uid, err := strconv.ParseUint(f[2], 10, 32)
			return uint32(uid), err == nil
		}
	}
	return 0, false
}

// write writes a file under Root if its content differs, and reports
// whether it did.
func (s *Stack) write(path string, body []byte, mode fs.FileMode) (bool, error) {
	p := s.path(path)
	if old, err := os.ReadFile(p); err == nil && bytes.Equal(old, body) { //nolint:gosec // paths come from this package
		return false, nil
	}
	if err := s.mkdir(filepath.Dir(path)); err != nil {
		return false, err
	}
	tmp := p + ".innkeeper-new"
	if err := os.WriteFile(tmp, body, mode); err != nil {
		return false, err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return false, err
	}
	if err := os.Rename(tmp, p); err != nil {
		return false, err
	}
	return true, nil
}

// mkdirMode makes a directory with its missing parents, and gives the
// directory itself the mode.
func (s *Stack) mkdirMode(path string, mode fs.FileMode) error {
	if err := s.mkdir(filepath.Dir(path)); err != nil {
		return err
	}
	p := s.path(path)
	if err := os.Mkdir(p, mode); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return os.Chmod(p, mode)
}

// mkdir makes a directory and its missing parents, 0755 whatever the
// agent's umask.
func (s *Stack) mkdir(path string) error {
	p := s.path(path)
	if fi, err := os.Stat(p); err == nil && fi.IsDir() {
		return nil
	}
	if parent := filepath.Dir(path); parent != path {
		if err := s.mkdir(parent); err != nil {
			return err
		}
	}
	// Configuration directories are world-readable, as the distributions'
	// own are: Apache's children and apt's _apt user read them.
	if err := os.Mkdir(p, 0o755); err != nil && !errors.Is(err, fs.ErrExist) { //nolint:gosec // see above
		return err
	}
	return os.Chmod(p, 0o755) //nolint:gosec // see above
}

func (s *Stack) exists(path string) bool {
	_, err := os.Stat(s.path(path))
	return err == nil
}

func (s *Stack) path(p string) string { return filepath.Join(s.Root, p) }
