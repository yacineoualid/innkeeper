// SPDX-License-Identifier: AGPL-3.0-only

package webstack

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeRunner records commands; fail makes the commands that start with a
// prefix fail.
type fakeRunner struct {
	cmds []string
	fail map[string]error
}

func (f *fakeRunner) Run(_ context.Context, env []string, name string, args ...string) error {
	cmd := strings.Join(append([]string{name}, args...), " ")
	if len(env) > 0 {
		cmd = strings.Join(env, " ") + " " + cmd
	}
	f.cmds = append(f.cmds, cmd)
	for prefix, err := range f.fail {
		if strings.HasPrefix(cmd, prefix) {
			return err
		}
	}
	return nil
}

// has reports whether a command was run, and the index of the first that
// starts with prefix.
func (f *fakeRunner) index(prefix string) int {
	return slices.IndexFunc(f.cmds, func(c string) bool { return strings.HasPrefix(c, prefix) })
}

func touch(t *testing.T, root string, paths ...string) {
	t.Helper()
	for _, p := range paths {
		p = filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func read(t *testing.T, root, path string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, path))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func newStack(t *testing.T, o OS) (*Stack, *fakeRunner, string) {
	t.Helper()
	root := t.TempDir()
	run := &fakeRunner{fail: map[string]error{"systemctl is-active": errors.New("inactive")}}
	s := &Stack{
		Root: root, OS: o, Run: run,
		Check:   func(context.Context) error { return nil },
		EdgeUID: func() (uint32, bool) { return 998, true },
		Chown:   func(string, int, int) error { return nil },
	}
	return s, run, root
}

var noble = OS{ID: "ubuntu", IDLike: []string{"debian"}, VersionID: "24.04", Codename: "noble"}

func TestEnsureUbuntu(t *testing.T) {
	s, run, root := newStack(t, noble)
	touch(t, root,
		"etc/apache2/mods-enabled/mpm_event.load", "etc/apache2/mods-enabled/dir.load",
		"etc/apache2/mods-enabled/status.load", "etc/apache2/mods-enabled/cgid.load",
		"etc/apache2/conf-enabled/security.conf", "etc/apache2/sites-enabled/000-default.conf")
	if err := s.Ensure(context.Background(), []string{"8.4"}); err != nil {
		t.Fatal(err)
	}

	// The repository, signed with the pinned key only.
	if !strings.Contains(read(t, root, "etc/apt/sources.list.d/innkeeper-ondrej-php.sources"), "Suites: noble\n") ||
		read(t, root, "etc/apt/keyrings/innkeeper-ondrej-php.asc") != string(ondrejKey) {
		t.Error("the PPA's sources or key")
	}
	// Apache and PHP-FPM are masked before they are installed, so that
	// neither starts before Innkeeper configures it.
	update, mask, install := run.index("DEBIAN_FRONTEND=noninteractive apt-get update"), run.index("systemctl mask apache2.service"), run.index("DEBIAN_FRONTEND=noninteractive apt-get install")
	if update < 0 || mask < update || install < mask || run.index("systemctl mask php8.4-fpm.service") < 0 {
		t.Errorf("update %d, mask %d, install %d: %q", update, mask, install, run.cmds)
	}
	if c := run.cmds[install]; !strings.Contains(c, " apache2 php8.4-fpm php8.4-mysql ") || !strings.Contains(c, "--force-confold") {
		t.Errorf("install: %s", c)
	}
	if run.index("DEBIAN_FRONTEND=noninteractive apt-get install -y -q --no-install-recommends -o Dpkg::Options::=--force-confold php8.4-opcache") < 0 {
		t.Error("the optional opcache was not tried")
	}

	// Only the listed modules: status and cgid off, the others on.
	for _, want := range []string{"a2dismod -q -f status", "a2dismod -q -f cgid", "a2enmod -q proxy_fcgi", "a2enmod -q rewrite"} {
		if run.index(want) < 0 {
			t.Errorf("no %q", want)
		}
	}
	if run.index("a2dismod -q -f dir") >= 0 || run.index("a2enmod -q dir") >= 0 {
		t.Error("dir was touched, though it was enabled and listed")
	}
	for _, want := range []string{"a2disconf -q security", "a2dissite -q 000-default", "a2enconf -q innkeeper", "usermod --append --groups innkeeper-web www-data"} {
		if run.index(want) < 0 {
			t.Errorf("no %q", want)
		}
	}
	if got := read(t, root, "etc/apache2/ports.conf"); !strings.HasSuffix(got, "Listen 127.0.0.1:8008\n") {
		t.Errorf("ports.conf = %q", got)
	}
	conf := read(t, root, "etc/apache2/conf-available/innkeeper.conf")
	for _, want := range []string{"<VirtualHost 127.0.0.1:8008>", "RemoteIPInternalProxy 127.0.0.1", "IncludeOptional /etc/apache2/innkeeper/sites/*.conf"} {
		if !strings.Contains(conf, want) {
			t.Errorf("innkeeper.conf lacks %q", want)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "etc/apache2/innkeeper/sites")); err != nil {
		t.Errorf("no sites directory: %v", err)
	}
	if got := read(t, root, "etc/logrotate.d/innkeeper-sites"); !strings.Contains(got, "/var/log/apache2/innkeeper/*/*.log {") ||
		!strings.Contains(got, "rotate 14\n") || !strings.Contains(got, "systemctl reload apache2.service") {
		t.Errorf("logrotate: %s", got)
	}

	// The view, the firewall and the drop-in, then Apache, checked first.
	if !strings.Contains(read(t, root, "etc/systemd/system/"+ViewUnit), "Options=bind,ro,nosymfollow") {
		t.Error("the view is not read-only without links")
	}
	if !strings.Contains(read(t, root, "etc/innkeeper/web-firewall.nft"), "tcp dport 8008 ip daddr 127.0.0.0/8 meta skuid != { 0, 998 } reject") {
		t.Error("the firewall rule")
	}
	// Without room for its files, or somebody who starts it again, all sites with PHP end with one reload.
	dropIn := read(t, root, "etc/systemd/system/apache2.service.d/innkeeper.conf")
	for _, want := range []string{"BindReadOnlyPaths=/run/innkeeper/webhome:/home\n", "LimitNOFILE=65536\n", "Environment=\"APACHE_ULIMIT_MAX_FILES=ulimit -n 65536\"\n", "Restart=on-failure\n", "StartLimitIntervalSec=0\n"} {
		if !strings.Contains(dropIn, want) {
			t.Errorf("the drop-in has no %q: %s", want, dropIn)
		}
	}
	order := []string{
		"systemctl daemon-reload", "systemctl enable --now " + ViewUnit + " " + FirewallUnit, "systemctl restart " + FirewallUnit,
		"apache2ctl -t", "systemctl unmask apache2.service", "systemctl enable apache2.service", "systemctl restart apache2.service",
	}
	last := -1
	for _, c := range order {
		i := run.index(c)
		if i <= last {
			t.Fatalf("%q at %d, after %d: %q", c, i, last, run.cmds)
		}
		last = i
	}

	// Again, with nothing new: nothing runs.
	n := len(run.cmds)
	if err := s.Ensure(context.Background(), []string{"8.4", "8.4"}); err != nil || len(run.cmds) != n {
		t.Errorf("again: %v, commands %q", err, run.cmds[n:])
	}

	// Another version, once Apache and 8.4 are installed: only 7.4's
	// packages; Apache keeps running and is not masked again.
	touch(t, root, "usr/sbin/apache2", "usr/sbin/php-fpm8.4", "etc/apache2/conf-enabled/innkeeper.conf")
	run.fail = nil
	n = len(run.cmds)
	if err := s.Ensure(context.Background(), []string{"8.4", "7.4"}); err != nil {
		t.Fatal(err)
	}
	more := run.cmds[n:]
	inst := slices.IndexFunc(more, func(c string) bool { return strings.Contains(c, "apt-get install") })
	if inst < 0 || !strings.Contains(more[inst], "php7.4-fpm") || strings.Contains(more[inst], "apache2 ") || strings.Contains(more[inst], "php8.4") {
		t.Errorf("7.4: %q", more)
	}
	if slices.Contains(more, "systemctl mask apache2.service") || slices.Contains(more, "systemctl restart apache2.service") {
		t.Errorf("Apache was masked or restarted: %q", more)
	}
}

func TestEnsureRHEL(t *testing.T) {
	s, run, root := newStack(t, OS{ID: "almalinux", IDLike: []string{"rhel", "centos", "fedora"}, VersionID: "9.5"})
	touch(t, root)
	for _, m := range rhelModules() {
		touch(t, root, "usr/lib64/httpd/modules/mod_"+m+".so")
	}
	httpd := "ServerRoot \"/etc/httpd\"\nListen 80\nInclude conf.modules.d/*.conf\nUser apache\nIncludeOptional conf.d/*.conf\n"
	if err := os.MkdirAll(filepath.Join(root, "etc/httpd/conf"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "etc/httpd/conf/httpd.conf"), []byte(httpd), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(context.Background(), []string{"8.4"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"dnf install -y -q epel-release dnf-plugins-core", "dnf config-manager --set-enabled crb",
		"systemctl mask php84-php-fpm.service", "dnf install -y -q --setopt=install_weak_deps=False httpd php84-php-fpm php84-php-mysqlnd",
		"usermod --append --groups innkeeper-web apache", "apachectl -t", "systemctl restart httpd.service",
	} {
		if run.index(want) < 0 {
			t.Errorf("no %q in %q", want, run.cmds)
		}
	}
	if run.index("systemctl mask httpd.service") >= 0 {
		t.Error("httpd was masked; AlmaLinux does not start it when it is installed")
	}
	if !strings.Contains(read(t, root, "etc/yum.repos.d/innkeeper-remi-safe.repo"), "gpgcheck=1\ngpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-innkeeper-remi-el9") ||
		read(t, root, "etc/pki/rpm-gpg/RPM-GPG-KEY-innkeeper-remi-el9") != string(remiEL9Key) {
		t.Error("Remi's repository or key")
	}
	if got := read(t, root, "etc/httpd/conf/httpd.conf"); got != "ServerRoot \"/etc/httpd\"\nListen 127.0.0.1:8008\nInclude innkeeper/modules.conf\nUser apache\nIncludeOptional conf.d/*.conf\n" {
		t.Errorf("httpd.conf = %q", got)
	}
	mods := read(t, root, "etc/httpd/innkeeper/modules.conf")
	for _, want := range []string{"LoadModule systemd_module modules/mod_systemd.so\n", "LoadModule proxy_fcgi_module modules/mod_proxy_fcgi.so\n"} {
		if !strings.Contains(mods, want) {
			t.Errorf("modules.conf lacks %q", want)
		}
	}
	for _, off := range []string{"lua", "cgid", "include", "status"} {
		if strings.Contains(mods, "mod_"+off+".so") {
			t.Errorf("modules.conf loads %s", off)
		}
	}
	if !strings.Contains(read(t, root, "etc/httpd/conf.d/innkeeper.conf"), "IncludeOptional /etc/httpd/innkeeper/sites/*.conf") {
		t.Error("innkeeper.conf")
	}
}

func TestEditHTTPDConf(t *testing.T) {
	got, err := editHTTPDConf("Listen 80\nListen [::]:80\n#Listen 12.34.56.78:80\nInclude conf.modules.d/*.conf\n")
	if err != nil || got != "Listen 127.0.0.1:8008\n#Listen 12.34.56.78:80\nInclude innkeeper/modules.conf\n" {
		t.Errorf("edit = %q, %v", got, err)
	}
	if again, err := editHTTPDConf(got); err != nil || again != got {
		t.Errorf("not idempotent: %q, %v", again, err)
	}
	if _, err := editHTTPDConf("Listen 80\n"); err == nil {
		t.Error("an httpd.conf without the modules' Include was edited")
	}
}

func TestEnsureRefuses(t *testing.T) {
	for name, tc := range map[string]struct {
		os       OS
		versions []string
		edge     bool
		fail     map[string]error
		want     string
	}{
		"unknown version": {noble, []string{"5.6"}, true, nil, `PHP "5.6"`},
		"Debian":          {OS{ID: "debian", VersionID: "12", Codename: "bookworm"}, []string{"8.4"}, true, nil, "not supported on debian"},
		"EL 8":            {OS{ID: "almalinux", VersionID: "8.10"}, []string{"8.4"}, true, nil, "Enterprise Linux 9"},
		"no edge user":    {noble, []string{"8.4"}, false, nil, "innkeeper-edge user does not exist"},
		"install fails":   {noble, []string{"8.4"}, true, map[string]error{"DEBIAN_FRONTEND=noninteractive apt-get install -y -q --no-install-recommends -o Dpkg::Options::=--force-confold apache2": errors.New("E: no network")}, "E: no network"},
		"bad config":      {noble, []string{"8.4"}, true, map[string]error{"apache2ctl -t": errors.New("Syntax error")}, "does not pass its check: Syntax error"},
	} {
		t.Run(name, func(t *testing.T) {
			s, run, root := newStack(t, tc.os)
			touch(t, root, "etc/apache2/mods-enabled/mpm_event.load")
			for k, v := range tc.fail {
				run.fail[k] = v
			}
			if !tc.edge {
				s.EdgeUID = func() (uint32, bool) { return 0, false }
			}
			err := s.Ensure(context.Background(), tc.versions)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Ensure = %v, want %q", err, tc.want)
			}
			// A failed Ensure is tried in full again.
			if s.ready[""] {
				t.Error("a failed Ensure counts as done")
			}
		})
	}
}

func TestEdgeUIDFromPasswd(t *testing.T) {
	root := t.TempDir()
	touch(t, root)
	if err := os.MkdirAll(filepath.Join(root, "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	passwd := "root:x:0:0:root:/root:/bin/bash\ninnkeeper-edge:x:997:997::/:/usr/sbin/nologin\n"
	if err := os.WriteFile(filepath.Join(root, "etc/passwd"), []byte(passwd), 0o644); err != nil {
		t.Fatal(err)
	}
	if uid, ok := (&Stack{Root: root}).edgeUID(); !ok || uid != 997 {
		t.Errorf("edgeUID = %d, %v", uid, ok)
	}
}

// Commands run with umask 022, whatever the agent's: packages' scripts
// would otherwise leave files readable by root only.
func TestExecRunnerUmask(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "made")
	if err := (ExecRunner{}).Run(context.Background(), nil, "touch", f); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(f)
	if err != nil || fi.Mode().Perm() != 0o644 {
		t.Errorf("touch made %v (%v), want 0644", fi.Mode().Perm(), err)
	}
	// Arguments reach the command as they are: no shell parsing.
	if err := (ExecRunner{}).Run(context.Background(), nil, "test", "-e", f+"; false"); err == nil {
		t.Error(`"; false" was parsed by a shell`)
	}
	if err := (ExecRunner{}).Run(context.Background(), nil, "false"); err == nil || !strings.Contains(err.Error(), "false") {
		t.Errorf("a failing command: %v", err)
	}
}

// A new server updates itself in its first minutes: apt waits, also for the
// lock that its own option does not go for, and gives up on anything else.
func TestAptWaits(t *testing.T) {
	dir := t.TempDir()
	defer func(was time.Duration) { pause = was }(pause)
	pause = 10 * time.Millisecond
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("LANG", "de_DE.UTF-8")
	fake := func(says string) {
		if err := os.WriteFile(filepath.Join(dir, "apt-get"), []byte(`#!/bin/sh
echo "$LC_MESSAGES $*" >>"$0.calls"
[ "$(wc -l <"$0.calls")" -gt 2 ] || { echo "`+says+`"; exit 100; }
`), 0o700); err != nil { //nolint:gosec // a fake command must be executable
			t.Fatal(err)
		}
	}
	fake("E: Could not get lock /var/lib/apt/lists/lock. It is held by process 7 (apt-get)")
	if err := execute(context.Background(), nil, "apt-get", "update", "-q"); err != nil {
		t.Error(err)
	}
	const call = "C update -q -o DPkg::Lock::Timeout=600\n"
	if calls, _ := os.ReadFile(filepath.Join(dir, "apt-get.calls")); string(calls) != strings.Repeat(call, 3) {
		t.Errorf("it called %q", calls)
	}
	if err := os.Remove(filepath.Join(dir, "apt-get.calls")); err != nil {
		t.Fatal(err)
	}
	fake("E: Unable to locate package x")
	if err := execute(context.Background(), nil, "apt-get", "install", "x"); err == nil || err.Error() != "apt-get install x: E: Unable to locate package x" {
		t.Errorf("another error: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := execute(ctx, nil, "apt-get", "update"); err == nil {
		t.Error("it went on after the end")
	}
}

// One source of packages that is away does not hold up those of the others.
func TestDnfSkipsSourcesThatAreAway(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(dir, "dnf"), []byte("#!/bin/sh\necho \"$*\" >\"$0.call\"\n"), 0o755); err != nil { //nolint:gosec // a test's program
		t.Fatal(err)
	}
	if err := execute(t.Context(), nil, "dnf", "install", "-y", "x"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "dnf.call")); err != nil || string(b) != "install -y x --setopt=*.skip_if_unavailable=True --setopt=timeout=20 --setopt=minrate=50k\n" { //nolint:gosec // a test path
		t.Errorf("it called dnf %s, %v", b, err)
	}
}

// SELinux's own tools do not wait for each other for longer than a few seconds.
func TestOthersWork(t *testing.T) {
	const held = "libsemanage.semanage_get_lock: Could not get direct transaction lock at /var/lib/selinux/targeted/semanage.trans.LOCK. (Resource temporarily unavailable)."
	for name, want := range map[string]bool{"semodule": true, "semanage": true, "setsebool": true, "restorecon": false, "apt-get": false} {
		if othersWork(name, held) != want {
			t.Errorf("%s: not %v", name, want)
		}
	}
	if othersWork("semodule", "Failed to resolve allow statement") || !othersWork("apt-get", "E: Could not get lock /var/lib/dpkg/lock") {
		t.Error("it takes one failure for another")
	}
}

func TestLockPackages(t *testing.T) {
	name := filepath.Join(t.TempDir(), "run", "packages.lock")
	unlock, err := lockPackages(context.Background(), name)
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Dir(name)); err != nil || fi.Mode().Perm() != 0o755 {
		t.Errorf("its folder: %v, %v", fi.Mode(), err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := lockPackages(ctx, name); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a second one: %v", err)
	}
	time.AfterFunc(100*time.Millisecond, unlock)
	again, err := lockPackages(context.Background(), name)
	if err != nil {
		t.Fatalf("once it is free: %v", err)
	}
	again()
}

func TestDirectoriesAre0755(t *testing.T) {
	s := &Stack{Root: t.TempDir()}
	if _, err := s.write("/etc/apache2/innkeeper/sites/x.conf", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"etc/apache2", "etc/apache2/innkeeper", "etc/apache2/innkeeper/sites"} {
		if fi, err := os.Stat(filepath.Join(s.Root, d)); err != nil || fi.Mode().Perm() != 0o755 {
			t.Errorf("%s: %v %v", d, fi.Mode().Perm(), err)
		}
	}
}

// TestEnsureCLI installs a PHP version's command-line program, with the
// sites' extensions and without Apache or PHP-FPM, for processes.
func TestEnsureCLI(t *testing.T) {
	for _, tc := range []struct {
		os      OS
		install string
		cli     string
	}{
		{OS{ID: "ubuntu", VersionID: "24.04", Codename: "noble"}, "DEBIAN_FRONTEND=noninteractive apt-get install -y -q --no-install-recommends -o Dpkg::Options::=--force-confold php8.4-cli php8.4-mysql", "/usr/bin/php8.4"},
		{OS{ID: "almalinux", IDLike: []string{"rhel"}, VersionID: "9.5"}, "dnf install -y -q --setopt=install_weak_deps=False php84-php-cli php84-php-mysqlnd", "/opt/remi/php84/root/usr/bin/php"},
	} {
		s, run, root := newStack(t, tc.os)
		run.fail = map[string]error{}
		got, err := s.EnsureCLI(context.Background(), "8.4")
		if err == nil || !strings.Contains(err.Error(), "is not there") {
			t.Errorf("%s: without the program after installing: %q, %v", tc.os.ID, got, err)
		}
		if run.index(tc.install) < 0 || run.index("systemctl") >= 0 || slices.ContainsFunc(run.cmds, func(c string) bool { return strings.Contains(c, "fpm") }) {
			t.Errorf("%s: commands %q", tc.os.ID, run.cmds)
		}
		touch(t, root, tc.cli)
		run.cmds = nil
		if got, err := s.EnsureCLI(context.Background(), "8.4"); err != nil || got != tc.cli || len(run.cmds) != 0 {
			t.Errorf("%s: installed: %q, %v, %q", tc.os.ID, got, err, run.cmds)
		}
	}
	s, _, _ := newStack(t, OS{ID: "ubuntu", VersionID: "24.04", Codename: "noble"})
	if _, err := s.EnsureCLI(context.Background(), "5.6"); err == nil {
		t.Error("installed PHP 5.6")
	}
}

// TestEnsureAfterAFailure: as TestSyncAfterAFailure, for Apache's own
// settings: it is started again with them.
func TestEnsureAfterAFailure(t *testing.T) {
	s, run, root := newStack(t, noble)
	touch(t, root, "etc/apache2/mods-enabled/mpm_event.load")
	delete(run.fail, "systemctl is-active") // it runs already
	run.fail["apache2ctl -t"] = errors.New("it is busy")
	if err := s.Ensure(t.Context(), []string{"8.4"}); err == nil {
		t.Fatal("the failure is lost")
	}
	delete(run.fail, "apache2ctl -t")
	n := len(run.cmds)
	if err := s.Ensure(t.Context(), []string{"8.4"}); err != nil || !slices.Contains(run.cmds[n:], "systemctl restart apache2.service") {
		t.Errorf("%v: Apache runs with its old settings: %q", err, run.cmds[n:])
	}
}
