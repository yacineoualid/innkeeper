// SPDX-License-Identifier: AGPL-3.0-only

package webstack

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

func phpSite(acct string, uid uint32, name, version string, hosts ...string) Site {
	return Site{
		Account: acct, UID: uid, Name: name, Root: "/home/" + acct + "/sites/" + name + "/public",
		Hosts: hosts, PHP: version, Settings: site.DefaultPHPSettings, MaxChildren: 8,
	}
}

func TestSyncUbuntu(t *testing.T) {
	s, run, root := newStack(t, noble)
	touch(t, root, "usr/sbin/apache2")
	sites := []Site{
		phpSite("alice", 100000, "blog", "8.4", "example.com", "blog-alice.203-0-113-10.sslip.io"),
		phpSite("alice", 100000, "shop", "8.4", "shop.example"),
		phpSite("bob", 100001, "app", "8.3"),
	}
	if err := s.Sync(context.Background(), sites, nil); err != nil {
		t.Fatal(err)
	}
	// One pool per account and version.
	for _, f := range []string{
		"etc/innkeeper/php/alice-84.conf", "etc/innkeeper/php/bob-83.conf",
		"etc/systemd/system/innkeeper-php-alice-84.socket", "etc/systemd/system/innkeeper-php-alice-84.service",
		"etc/apache2/innkeeper/sites/alice-blog.conf", "etc/apache2/innkeeper/sites/alice-shop.conf",
		"etc/apache2/innkeeper/sites/bob-app.conf",
	} {
		if _, err := os.Stat(filepath.Join(root, f)); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
	svc := read(t, root, "etc/systemd/system/innkeeper-php-alice-84.service")
	for _, want := range []string{
		"User=alice\n", "Slice=user-100000.slice\n", "Environment=FPM_SOCKETS=/run/innkeeper/php/alice-84.sock=3\n",
		"ExecStart=/usr/sbin/php-fpm8.4 --nodaemonize --fpm-config /etc/innkeeper/php/alice-84.conf\n",
		"ProtectHome=tmpfs\nBindPaths=/home/alice\n",
		// Neither the processes of its containers nor Podman's files.
		"PrivateUsers=yes\nProtectProc=invisible\n", "TemporaryFileSystem=/run/innkeeper:ro\nBindReadOnlyPaths=/run/innkeeper/php\n",
		"SystemCallFilter=~mknod mknodat\nSystemCallErrorNumber=EPERM\n",
	} {
		if !strings.Contains(svc, want) {
			t.Errorf("the service lacks %q", want)
		}
	}
	if strings.Contains(svc, "SELinuxContext") {
		t.Error("a SELinux context on Ubuntu")
	}
	if strings.Contains(svc, "RestrictSUIDSGID") {
		t.Error("WordPress could not make its uploads folder")
	}
	if sock := read(t, root, "etc/systemd/system/innkeeper-php-alice-84.socket"); !strings.Contains(sock, "SocketGroup=www-data\nSocketMode=0660\n") {
		t.Errorf("socket: %s", sock)
	}
	if conf := read(t, root, "etc/innkeeper/php/alice-84.conf"); !strings.Contains(conf, "listen = /run/innkeeper/php/alice-84.sock\n") ||
		!strings.Contains(conf, "php_admin_value[session.save_path] = /home/alice/.php/sessions\n") {
		t.Errorf("pool: %s", conf)
	}
	vhost := read(t, root, "etc/apache2/innkeeper/sites/alice-blog.conf")
	for _, want := range []string{
		"ServerName https://example.com:443\n", "ServerAlias blog-alice.203-0-113-10.sslip.io\n",
		"DocumentRoot /home/alice/sites/blog/public\n",
		`SetHandler "proxy:unix:/run/innkeeper/php/alice-84.sock|fcgi://php-alice-84/"`,
		`ProxyFCGISetEnvIf "true" SCRIPT_FILENAME "%{DOCUMENT_ROOT}%{reqenv:SCRIPT_NAME}"`,
		`ProxyFCGISetEnvIf "true" PHP_VALUE "memory_limit=256M\nupload_max_filesize=64M\npost_max_size=64M\nmax_execution_time=60\ndisplay_errors=Off"`,
		"AllowOverride AuthConfig Indexes Limit Options=ExecCGI,FollowSymLinks,Includes,IncludesNOEXEC,Indexes,MultiViews,SymLinksIfOwnerMatch Nonfatal=All\n",
		"ErrorLog /var/log/apache2/innkeeper/alice-blog/error.log\n",
		"CustomLog /var/log/apache2/innkeeper/alice-blog/access.log innkeeper\n",
		// Signing in to WordPress, and closing the site (ADR-0027).
		`AliasMatch "^/\.innkeeper/login$" "/usr/share/innkeeper/wordpress/login.php"`,
		`ProxyFCGISetEnvIf "true" SCRIPT_FILENAME "/usr/share/innkeeper/wordpress/login.php"`,
		`RewriteCond "/etc/innkeeper/closed-sites/alice-blog" -f` + "\n" + `    RewriteRule "^" "-" [R=503,L]` + "\n",
		`RewriteCond "/home/alice/sites/blog/public/storage/$1" !-f` + "\n" + `    RewriteCond "/home/alice/sites/blog/storage/app/public/$1" -f` + "\n" +
			`    RewriteRule "^/storage/(.+)$" "/home/alice/sites/blog/storage/app/public/$1" [L]` + "\n",
	} {
		if !strings.Contains(vhost, want) {
			t.Errorf("the virtual host lacks %q", want)
		}
	}
	// Apache and the sites' users read the page; only root changes it, or
	// closes a site.
	if fi, err := os.Stat(filepath.Join(root, LoginPage)); err != nil || fi.Mode().Perm() != 0o644 {
		t.Errorf("the sign-in page: %v, %v", fi, err)
	}
	if fi, err := os.Stat(filepath.Join(root, "etc/innkeeper/closed-sites")); err != nil || fi.Mode().Perm() != 0o755 {
		t.Errorf("the closed sites: %v, %v", fi, err)
	}
	// Logs out of homes, readable by root only.
	if fi, err := os.Stat(filepath.Join(root, "var/log/apache2/innkeeper/alice-blog")); err != nil || fi.Mode().Perm() != 0o750 {
		t.Errorf("the site's log directory: %v, %v", fi, err)
	}
	// .htaccess files may not set FastCGI parameters (ADR-0021).
	list := vhost[strings.Index(vhost, "AllowOverrideList"):]
	list = list[:strings.Index(list, "\n")]
	if strings.Contains(list, "ProxyFCGI") || !strings.Contains(list, " RewriteRule ") {
		t.Errorf("AllowOverrideList: %s", list)
	}
	for _, want := range []string{
		"systemctl daemon-reload",
		"systemctl enable --now innkeeper-php-alice-84.socket innkeeper-php-bob-83.socket",
		"systemctl try-restart innkeeper-php-alice-84.service innkeeper-php-bob-83.service",
		"apache2ctl -t", "systemctl reload-or-restart apache2.service",
	} {
		if run.index(want) < 0 {
			t.Errorf("no %q in %q", want, run.cmds)
		}
	}

	// The same sites again: nothing to do. (The sockets' wants links are
	// systemd's; make them as enable would.)
	touch(t, root, "etc/systemd/system/sockets.target.wants/innkeeper-php-alice-84.socket",
		"etc/systemd/system/sockets.target.wants/innkeeper-php-bob-83.socket")
	n := len(run.cmds)
	if err := s.Sync(context.Background(), sites, nil); err != nil || len(run.cmds) != n {
		t.Errorf("again: %v, %q", err, run.cmds[n:])
	}

	// Alice's sites go: her pool stops and its files go; bob's stays.
	n = len(run.cmds)
	if err := s.Sync(context.Background(), sites[2:], nil); err != nil {
		t.Fatal(err)
	}
	more := run.cmds[n:]
	if !slices.Contains(more, "systemctl disable --now innkeeper-php-alice-84.socket innkeeper-php-alice-84.service") ||
		!slices.Contains(more, "systemctl reload-or-restart apache2.service") {
		t.Errorf("removal: %q", more)
	}
	for _, f := range []string{
		"etc/innkeeper/php/alice-84.conf", "etc/systemd/system/innkeeper-php-alice-84.service",
		"etc/apache2/innkeeper/sites/alice-blog.conf", "var/log/apache2/innkeeper/alice-blog",
	} {
		if _, err := os.Stat(filepath.Join(root, f)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is still there: %v", f, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "etc/innkeeper/php/bob-83.conf")); err != nil {
		t.Error("bob's pool went too")
	}

	// A configuration Apache refuses is not loaded, and is undone: a new
	// virtual host goes, a changed one gets its old content back.
	run.fail["apache2ctl -t"] = errors.New("Syntax error on line 3")
	before := read(t, root, "etc/apache2/innkeeper/sites/bob-app.conf")
	changed := sites[2]
	changed.Hosts = []string{"app.example"}
	n = len(run.cmds)
	if err := s.Sync(context.Background(), []Site{sites[0], changed}, nil); err == nil || !strings.Contains(err.Error(), "Syntax error") {
		t.Errorf("a failed check: %v", err)
	}
	if got := read(t, root, "etc/apache2/innkeeper/sites/bob-app.conf"); got != before {
		t.Errorf("bob's virtual host was not restored: %s", got)
	}
	if _, err := os.Stat(filepath.Join(root, "etc/apache2/innkeeper/sites/alice-blog.conf")); !errors.Is(err, os.ErrNotExist) {
		t.Error("the new virtual host was left")
	}
	if slices.Contains(run.cmds[n:], "systemctl reload-or-restart apache2.service") {
		t.Error("Apache was reloaded with the refused configuration")
	}
}

func TestSyncWithoutApache(t *testing.T) {
	s, run, _ := newStack(t, noble)
	if err := s.Sync(context.Background(), nil, nil); err != nil || len(run.cmds) != 0 {
		t.Errorf("no Apache, no sites: %v, %q", err, run.cmds)
	}
	if err := s.Sync(context.Background(), []Site{phpSite("alice", 100000, "blog", "8.4")}, nil); err == nil {
		t.Error("a site without Apache")
	}
}

func TestSyncRHELSELinux(t *testing.T) {
	s, run, root := newStack(t, OS{ID: "almalinux", IDLike: []string{"rhel"}, VersionID: "9.5"})
	touch(t, root, "usr/sbin/httpd", "sys/fs/selinux/enforce", "home/alice/sites/blog/public/index.php")
	// As AlmaLinux 9 says it.
	run.fail["semanage fcontext -a -t httpd_var_run_t /run/"] = errors.New("ValueError: File spec /run/innkeeper/php(/.*)? conflicts with equivalency rule '/run /var/run'; Try adding '/var/run/innkeeper/php(/.*)?' instead")
	run.fail["semanage fcontext -a -t httpd_var_run_t /var/run/"] = errors.New("ValueError: File context for /var/run/innkeeper/php(/.*)? already defined")
	if err := s.Sync(context.Background(), []Site{phpSite("alice", 100000, "blog", "8.4", "example.com")}, nil); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"semodule -i /etc/innkeeper/selinux/innkeeper-php.cil",
		"semanage fcontext -m -t httpd_var_run_t /var/run/innkeeper/php(/.*)?",
		"setsebool -P httpd_enable_homedirs on",
		"semanage fcontext -a -t httpd_user_content_t /home/alice/sites/blog/public(/.*)?",
		"restorecon -R /home/alice/sites/blog/public",
		"semanage fcontext -a -t httpd_user_content_t /home/alice/sites/blog/storage/app/public(/.*)?",
		"apachectl -t", "systemctl reload-or-restart httpd.service",
	} {
		if run.index(want) < 0 {
			t.Errorf("no %q in %q", want, run.cmds)
		}
	}
	// A Laravel app may come later: what it publishes gets its label then,
	// once.
	const storage = "restorecon -R /home/alice/sites/blog/storage/app/public"
	if run.index(storage) >= 0 {
		t.Error("a folder that is not there got a label")
	}
	touch(t, root, "home/alice/sites/blog/storage/app/public/x.txt")
	for range 2 {
		if err := s.Sync(context.Background(), []Site{phpSite("alice", 100000, "blog", "8.4", "example.com")}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if n := strings.Count(strings.Join(run.cmds, "\n")+"\n", storage+"\n"); n != 1 {
		t.Errorf("Laravel's published files were labelled %d times", n)
	}
	if !strings.Contains(read(t, root, "etc/innkeeper/selinux/innkeeper-php.cil"), "(allow unconfined_service_t httpd_exec_t (file (entrypoint)))") {
		t.Error("the policy module")
	}
	svc := read(t, root, "etc/systemd/system/innkeeper-php-alice-84.service")
	if !strings.Contains(svc, "SELinuxContext=system_u:system_r:unconfined_service_t:s0\n") ||
		!strings.Contains(svc, "ExecStart=/opt/remi/php84/root/usr/sbin/php-fpm ") {
		t.Errorf("service: %s", svc)
	}
	if !strings.Contains(read(t, root, "etc/systemd/system/innkeeper-php-alice-84.socket"), "SocketGroup=apache\n") {
		t.Error("the socket's group")
	}
	// Labels are set once per process.
	n := len(run.cmds)
	if err := s.Sync(context.Background(), []Site{phpSite("alice", 100000, "blog", "8.4", "example.com")}, nil); err != nil || slices.ContainsFunc(run.cmds[n:], func(c string) bool { return strings.HasPrefix(c, "semanage") }) {
		t.Errorf("again: %v, %q", err, run.cmds[n:])
	}
}

func TestStopIdle(t *testing.T) {
	s, run, root := newStack(t, noble)
	const alice, bob = "innkeeper-php-alice-84.service", "innkeeper-php-bob-83.service"
	touch(t, root, "etc/systemd/system/"+alice, "etc/systemd/system/"+bob,
		"etc/systemd/system/innkeeper-php-carol-84.service", "etc/systemd/system/innkeeper-php-alice-84.socket")
	done := map[string]string{alice: "11:3+1:20", bob: "21:3+1:20"}
	work := func(unit string) (bool, string, error) {
		d, ok := done[unit]
		return ok, d, nil
	}
	t0 := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	look := func(after time.Duration, want ...string) {
		t.Helper()
		run.cmds = nil
		if err := s.StopIdle(context.Background(), t0.Add(after), work); err != nil || !slices.Equal(run.cmds, want) {
			t.Errorf("after %s: %v, %q, want %q", after, err, run.cmds, want)
		}
	}
	look(0)
	look(IdleAfter - time.Minute)
	// Bob had a visitor since. Alice's workers waited all the time; carol's master
	// does not run.
	done[bob] = "21:3+1:22"
	look(IdleAfter, "systemctl stop "+alice)
	delete(done, alice)
	// Another worker took the place of bob's: the clock starts again.
	done[bob] = "22:0+0:1"
	look(IdleAfter + 5*time.Minute)
	look(2*IdleAfter + 4*time.Minute)
	look(2*IdleAfter+5*time.Minute, "systemctl stop "+bob)
}

func TestWorkDone(t *testing.T) {
	root := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		name = filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(name), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const group = "/user.slice/user-100000.slice/innkeeper-php-alice-84.service"
	write("sys/fs/cgroup"+group+"/cgroup.procs", "10\n12\n11\n13\n") // 13 has just ended
	for id, name := range map[string]string{"10": "php-fpm: master", "11": "php-fpm: pool) 1 2", "12": "php-fpm: pool"} {
		write("proc/"+id+"/stat", id+" ("+name+") S 10 1 1 0 -1 4 500 0 0 0 7 "+id+" 0 0 20 0 1 0 100 1000 50\n")
		write("proc/"+id+"/status", "Name:\tphp-fpm\nvoluntary_ctxt_switches:\t4"+id+"\nnonvoluntary_ctxt_switches:\t9\n")
	}
	got, err := workDone(root, group, "10")
	if want := "11:7+11:411 12:7+12:412"; err != nil || got != want {
		t.Errorf("%q, %v, want %q", got, err, want)
	}
	if _, err := workDone(root, "/no.slice", "10"); err == nil {
		t.Error("a control group that is not there")
	}
}

// A pool always has a worker that waits for a visitor, whatever its limit.
func TestPoolProcesses(t *testing.T) {
	for most, spare := range map[int]string{1: "1", 2: "2", 32: "2"} {
		conf := poolConf(pool{account: "alice", version: "8.4", maxChildren: most})
		for _, line := range []string{"pm = dynamic", "pm.max_children = " + strconv.Itoa(most), "pm.start_servers = 1", "pm.min_spare_servers = 1", "pm.max_spare_servers = " + spare, "clear_env = yes"} {
			if !strings.Contains(conf, "\n"+line+"\n") {
				t.Errorf("%d: the pool has no %q:\n%s", most, line, conf)
			}
		}
	}
	if !strings.Contains(toolsPoolConf(), "\npm.max_children = 4\n") {
		t.Error(toolsPoolConf())
	}
}

// The database tools get a virtual host and a pool of their own (ADR-0023,
// decision 7), and lose them when the server has no database left.
func TestSyncTools(t *testing.T) {
	s, run, root := newStack(t, noble)
	touch(t, root, "usr/sbin/apache2")
	tools := &Tools{Host: "db.192-0-2-10.sslip.io", PHP: "8.4"}
	if err := s.Sync(context.Background(), []Site{phpSite("alice", 100000, "blog", "8.4", "example.com")}, tools); err != nil {
		t.Fatal(err)
	}
	vhost := read(t, root, "etc/apache2/innkeeper/sites/innkeeper-dbtools.conf")
	for _, want := range []string{
		"ServerName https://db.192-0-2-10.sslip.io:443\n", "DocumentRoot /usr/share/innkeeper/dbtools/root\n",
		"Alias /phpmyadmin /usr/share/innkeeper/dbtools/phpmyadmin\n", "Alias /adminer /usr/share/innkeeper/dbtools/adminer\n",
		"AllowOverride None\n", "proxy:unix:/run/innkeeper/php/innkeeper-dbtools.sock|fcgi://innkeeper-dbtools/",
		`^(adminer|innkeeper|config\.inc|ticket)\.php$`, "(libraries|templates|vendor|sql|examples|doc|locale)",
		"ErrorLog /var/log/apache2/innkeeper/innkeeper-dbtools/error.log\n",
	} {
		if !strings.Contains(vhost, want) {
			t.Errorf("virtual host lacks %q", want)
		}
	}
	pool := read(t, root, "etc/innkeeper/php/innkeeper-dbtools.conf")
	for _, want := range []string{
		"listen = /run/innkeeper/php/innkeeper-dbtools.sock\n", "php_admin_value[open_basedir] = /usr/share/innkeeper/dbtools/:/var/lib/innkeeper/dbtools/:/run/innkeeper/dbtools/\n",
		"php_admin_value[disable_functions] = exec,passthru,shell_exec,system,proc_open,popen,pcntl_exec\n",
		"php_admin_value[session.save_path] = /var/lib/innkeeper/dbtools/sessions\n",
	} {
		if !strings.Contains(pool, want) {
			t.Errorf("pool lacks %q", want)
		}
	}
	unit := read(t, root, "etc/systemd/system/innkeeper-php-innkeeper-dbtools.service")
	for _, want := range []string{"User=innkeeper-dbtools\n", "ProtectHome=yes\n", "ReadWritePaths=/var/lib/innkeeper/dbtools /run/innkeeper/dbtools\n", "SystemCallFilter=~mknod mknodat\n"} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit lacks %q", want)
		}
	}
	// No account's slice or home for the tools.
	if strings.Contains(unit, "Slice=") || strings.Contains(unit, "BindPaths=/home") {
		t.Errorf("unit:\n%s", unit)
	}
	if run.index("systemctl enable --now innkeeper-php-alice-84.socket innkeeper-php-innkeeper-dbtools.socket") < 0 {
		t.Errorf("sockets: %q", run.cmds)
	}

	// Without databases, the tools' virtual host and pool go; the site's
	// stay.
	if err := s.Sync(context.Background(), []Site{phpSite("alice", 100000, "blog", "8.4", "example.com")}, nil); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"etc/apache2/innkeeper/sites/innkeeper-dbtools.conf", "etc/innkeeper/php/innkeeper-dbtools.conf", "etc/systemd/system/innkeeper-php-innkeeper-dbtools.service"} {
		if _, err := os.Stat(filepath.Join(root, f)); err == nil {
			t.Errorf("%s stayed", f)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "etc/apache2/innkeeper/sites/alice-blog.conf")); err != nil {
		t.Error("the site's virtual host went")
	}

	// Tools alone need Apache, and a host name.
	if err := s.Sync(context.Background(), nil, &Tools{Host: "db.example.com\nInclude /etc/shadow", PHP: "8.4"}); err == nil {
		t.Error("a bad host was taken")
	}
	s2, _, _ := newStack(t, noble)
	if err := s2.Sync(context.Background(), nil, tools); err == nil {
		t.Error("tools without Apache")
	}
}

// TestSyncAfterAFailure: what a try that failed had written already is made up
// for by the next one, which finds the files as they should be.
func TestSyncAfterAFailure(t *testing.T) {
	alma := OS{ID: "almalinux", IDLike: []string{"rhel"}, VersionID: "9.9"}
	const socket, service = "innkeeper-php-alice-84.socket", "innkeeper-php-alice-84.service"
	// Each step after the first file, on both systems.
	for _, failing := range []string{"systemctl daemon-reload", "systemctl enable --now", "systemctl try-restart", "apachectl -t", "systemctl reload-or-restart"} {
		s, run, root := newStack(t, alma)
		touch(t, root, "usr/sbin/httpd", "sys/fs/selinux/enforce", "home/alice/sites/blog/public/index.php")
		sites := []Site{phpSite("alice", 100000, "blog", "8.4", "example.com")}
		run.fail[failing] = errors.New("it is busy")
		if err := s.Sync(t.Context(), sites, nil); err == nil || !strings.Contains(err.Error(), "it is busy") {
			t.Fatalf("%s: %v", failing, err)
		}
		delete(run.fail, failing)
		n := len(run.cmds)
		// Another process of the agent's: an update came in between.
		s.ready = nil
		if err := s.Sync(t.Context(), sites, nil); err != nil {
			t.Fatalf("%s, again: %v", failing, err)
		}
		if again := run.cmds[n:]; !slices.Contains(again, "systemctl reload-or-restart httpd.service") {
			t.Errorf("%s failed: Apache never heard of the site: %q", failing, again)
		}
		all := strings.Join(run.cmds, "\n")
		for _, want := range []string{"systemctl daemon-reload", "systemctl enable --now " + socket, "systemctl try-restart " + service} {
			if !strings.Contains(all, want) {
				t.Errorf("%s failed: no %q in %q", failing, want, run.cmds)
			}
		}
		// And then nothing is left to do.
		touch(t, root, "etc/systemd/system/sockets.target.wants/"+socket) // as systemctl enable does
		n = len(run.cmds)
		if err := s.Sync(t.Context(), sites, nil); err != nil || len(run.cmds) != n {
			t.Errorf("%s, a third time: %v, %q", failing, err, run.cmds[n:])
		}
	}
}

// TestSyncSiteToCome: the database tools do not wait for the folder of a site
// that is still to be made, and it gets its label once it is there.
func TestSyncSiteToCome(t *testing.T) {
	s, run, root := newStack(t, OS{ID: "almalinux", IDLike: []string{"rhel"}, VersionID: "9.9"})
	touch(t, root, "usr/sbin/httpd", "sys/fs/selinux/enforce")
	sites := []Site{phpSite("alice", 100000, "blog", "8.4", "example.com")}
	const label = "restorecon -R /home/alice/sites/blog/public"
	run.fail[label] = errors.New("Could not get canonical path for /home/alice/sites/blog/public")
	if err := s.Sync(t.Context(), sites, &Tools{Host: "db.203-0-113-10.sslip.io", PHP: "8.4"}); err != nil {
		t.Fatal(err)
	}
	delete(run.fail, label)
	touch(t, root, "home/alice/sites/blog/public/index.php")
	if err := s.Sync(t.Context(), sites, nil); err != nil || run.index(label) < 0 {
		t.Errorf("%v: no label in %q", err, run.cmds)
	}
}
