// SPDX-License-Identifier: AGPL-3.0-only

package mariadb

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/hosting/database"
)

var bg = context.Background()

type fakeRunner struct {
	cmds []string
	fail map[string]error // by a prefix of the command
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

func (f *fakeRunner) index(prefix string) int {
	return slices.IndexFunc(f.cmds, func(c string) bool { return strings.HasPrefix(c, prefix) })
}

// fakeSQL records scripts and answers queries from canned results.
type fakeSQL struct {
	scripts []string
	answers map[string]string // by a prefix of the query
	fail    error
}

func (f *fakeSQL) run(_ context.Context, script string) (string, error) {
	f.scripts = append(f.scripts, script)
	if f.fail != nil {
		return "", f.fail
	}
	for prefix, out := range f.answers {
		if strings.HasPrefix(script, prefix) {
			return out, nil
		}
	}
	return "", nil
}

func read(t *testing.T, root, path string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, path))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

var noble = OS{ID: "ubuntu", IDLike: []string{"debian"}, VersionID: "24.04", Codename: "noble"}

func TestEnsureUbuntu(t *testing.T) {
	root := t.TempDir()
	run, sql := &fakeRunner{}, &fakeSQL{}
	s := &Server{Root: root, OS: noble, Run: run, SQL: sql.run}
	if s.Installed() {
		t.Fatal("installed in an empty root")
	}
	if err := s.Ensure(bg); err != nil {
		t.Fatal(err)
	}
	// MariaDB's repository, signed with the pinned key only.
	src := read(t, root, "etc/apt/sources.list.d/innkeeper-mariadb.sources")
	if !strings.Contains(src, "URIs: https://deb.mariadb.org/11.4/ubuntu\nSuites: noble\n") ||
		!strings.Contains(src, "Signed-By: /etc/apt/keyrings/innkeeper-mariadb.asc\n") ||
		read(t, root, "etc/apt/keyrings/innkeeper-mariadb.asc") != string(signingKey) {
		t.Errorf("sources: %s", src)
	}
	// apt's own user reads the key, and MariaDB's the settings, which it
	// leaves out without a word when it cannot.
	for _, p := range []string{"etc/apt/keyrings/innkeeper-mariadb.asc", "etc/apt/sources.list.d/innkeeper-mariadb.sources", "etc/mysql/mariadb.conf.d/90-innkeeper.cnf"} {
		if fi, err := os.Stat(filepath.Join(root, p)); err != nil || fi.Mode().Perm() != 0o644 {
			t.Errorf("%s: %v %v", p, fi, err)
		}
		if fi, err := os.Stat(filepath.Join(root, filepath.Dir(p))); err != nil || fi.Mode().Perm() != 0o755 {
			t.Errorf("%s: %v %v", filepath.Dir(p), fi, err)
		}
	}
	if !strings.Contains(string(signingKey), "177F4010FE56CA3336300305F1656F24C74CD1D8") {
		t.Error("the key file does not name its fingerprint")
	}
	update, install := run.index("DEBIAN_FRONTEND=noninteractive apt-get update"), run.index("DEBIAN_FRONTEND=noninteractive apt-get install")
	dir, enable := run.index("install -d -o mysql -g mysql -m 0750 /var/lib/mysql-files"), run.index("systemctl enable --now mariadb.service")
	restart := run.index("systemctl restart mariadb.service")
	// MariaDB refuses to start without its secure-file-priv directory, so
	// it comes before the settings take effect.
	if update < 0 || install < update || dir < install || enable < dir || restart < enable {
		t.Errorf("order: update %d, install %d, dir %d, enable %d, restart %d: %q", update, install, dir, enable, restart, run.cmds)
	}
	if c := run.cmds[install]; !strings.HasSuffix(c, " mariadb-server mariadb-client") || !strings.Contains(c, "--force-confold") {
		t.Errorf("install: %s", c)
	}
	conf := read(t, root, "etc/mysql/mariadb.conf.d/90-innkeeper.cnf")
	for _, want := range []string{"bind-address = 127.0.0.1\n", "skip-name-resolve\n", "local-infile = 0\n", "skip-symbolic-links\n", "secure-file-priv = /var/lib/mysql-files\n", "lock-wait-timeout = 300\n"} {
		if !strings.Contains(conf, want) {
			t.Errorf("settings lack %q", want)
		}
	}
	if len(sql.scripts) < 2 || sql.scripts[0] != "SELECT 1;" || !strings.Contains(sql.scripts[1], "DROP DATABASE IF EXISTS test;") {
		t.Errorf("scripts: %q", sql.scripts)
	}

	// Once ready, Ensure does nothing; after a failed statement it checks
	// again, without installing what is there or restarting for settings
	// that did not change.
	n := len(run.cmds)
	if err := s.Ensure(bg); err != nil || len(run.cmds) != n {
		t.Errorf("second Ensure: %v, %q", err, run.cmds[n:])
	}
	sql.fail = errors.New("ERROR 2002: Can't connect")
	if err := s.ApplyDatabase(bg, "alice_shop"); err == nil {
		t.Fatal("a failed statement")
	}
	sql.fail = nil
	if err := os.MkdirAll(filepath.Join(root, "usr/sbin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, binary), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	run.cmds = nil
	if err := s.Ensure(bg); err != nil {
		t.Fatal(err)
	}
	if run.index("DEBIAN_FRONTEND") >= 0 || run.index("systemctl restart") >= 0 || run.index("systemctl enable --now mariadb.service") < 0 {
		t.Errorf("after a failure: %q", run.cmds)
	}
}

func TestEnsureRHEL(t *testing.T) {
	root := t.TempDir()
	run, sql := &fakeRunner{}, &fakeSQL{}
	s := &Server{Root: root, OS: OS{ID: "almalinux", IDLike: []string{"rhel", "centos", "fedora"}, VersionID: "9.9"}, Run: run, SQL: sql.run}
	if err := s.Ensure(bg); err != nil {
		t.Fatal(err)
	}
	repo := read(t, root, "etc/yum.repos.d/innkeeper-mariadb.repo")
	for _, want := range []string{"baseurl=https://rpm.mariadb.org/11.4/rhel/$releasever/$basearch\n", "gpgcheck=1\n", "module_hotfixes=1\n", "gpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-innkeeper-mariadb\n"} {
		if !strings.Contains(repo, want) {
			t.Errorf("repository lacks %q", want)
		}
	}
	if read(t, root, "etc/pki/rpm-gpg/RPM-GPG-KEY-innkeeper-mariadb") != string(signingKey) {
		t.Error("key")
	}
	for _, want := range []string{"dnf install -y -q --setopt=install_weak_deps=False MariaDB-server MariaDB-client", "restorecon -R /var/lib/mysql-files"} {
		if run.index(want) < 0 {
			t.Errorf("no %q in %q", want, run.cmds)
		}
	}
	if conf := read(t, root, "etc/my.cnf.d/innkeeper.cnf"); !strings.Contains(conf, "bind-address = 127.0.0.1\n") || !strings.HasSuffix(conf, "\nsocket = /run/mysqld/mysqld.sock\n") {
		t.Errorf("settings %s", conf)
	}
	// The socket has a folder, which is there before MariaDB starts, and is
	// found where it was.
	if got := read(t, root, "etc/tmpfiles.d/innkeeper-mariadb.conf"); !strings.HasSuffix(got, "\nd /run/mysqld 0755 mysql mysql -\n") {
		t.Errorf("tmpfiles %s", got)
	}
	if folder, start := run.index("systemd-tmpfiles --create innkeeper-mariadb.conf"), run.index("systemctl enable --now mariadb.service"); folder < 0 || start < folder {
		t.Errorf("the folder is made at %d, MariaDB started at %d", folder, start)
	}
	old := filepath.Join(root, "var/lib/mysql/mysql.sock")
	if to, err := os.Readlink(old); err != nil || to != "/run/mysqld/mysqld.sock" {
		t.Errorf("the old place leads to %q, %v", to, err)
	}
	// One that an earlier version left there.
	if err := errors.Join(os.Remove(old), os.WriteFile(old, nil, 0o600), s.linkSocket(), s.linkSocket()); err != nil {
		t.Fatal(err)
	}
	if to, err := os.Readlink(old); err != nil || to != "/run/mysqld/mysqld.sock" {
		t.Errorf("the old place leads to %q, %v", to, err)
	}

	for _, o := range []OS{{ID: "almalinux", VersionID: "8.10"}, {ID: "debian", VersionID: "12"}, {ID: "ubuntu"}} {
		if err := (&Server{Root: root, OS: o, Run: run, SQL: sql.run}).Ensure(bg); err == nil {
			t.Errorf("%v: no error", o)
		}
	}
}

func TestQuoting(t *testing.T) {
	if got := pattern("alice_a_b"); got != `alice\_a\_b` {
		t.Errorf("pattern: %s", got)
	}
	if got := unpattern(`alice\_a\_b`); got != "alice_a_b" {
		t.Errorf("unpattern: %s", got)
	}
	if got := literal(`a'b\c`); got != `'a\'b\\c'` {
		t.Errorf("literal: %s", got)
	}
	if got := ident("a`b"); got != "`a``b`" {
		t.Errorf("ident: %s", got)
	}
	for col, want := range map[string]string{
		"Select_priv": "SELECT", "Create_tmp_table_priv": "CREATE TEMPORARY TABLES", "Grant_priv": "GRANT OPTION",
		"Lock_tables_priv": "LOCK TABLES", "Show_create_routine_priv": "SHOW CREATE ROUTINE", "Delete_history_priv": "DELETE HISTORY",
	} {
		if got := privilege(col); got != want {
			t.Errorf("privilege(%s) = %s", col, got)
		}
	}
}

// row is a mysql.db row with the given privilege columns set.
func row(host, db string, set ...string) map[string]string {
	r := map[string]string{"Host": host, "Db": db, "User": "alice_app"}
	for _, c := range []string{
		"Select_priv", "Insert_priv", "Update_priv", "Delete_priv", "Create_priv", "Drop_priv",
		"Grant_priv", "Create_tmp_table_priv", "Lock_tables_priv", "Execute_priv", "Show_view_priv", "Delete_history_priv",
	} {
		r[c] = "N"
	}
	for _, c := range set {
		r[c] = "Y"
	}
	return r
}

func TestGrantChanges(t *testing.T) {
	all := []string{
		"Select_priv", "Insert_priv", "Update_priv", "Delete_priv", "Create_priv", "Drop_priv",
		"Create_tmp_table_priv", "Lock_tables_priv", "Execute_priv", "Show_view_priv", "Delete_history_priv",
	}
	for _, tc := range []struct {
		name   string
		grants map[string]string
		rows   []map[string]string
		want   string
	}{
		{
			"new grants",
			map[string]string{"alice_shop": "all", "alice_logs": "read_only"},
			nil,
			"GRANT SELECT, SHOW VIEW ON `alice\\_logs`.* TO 'alice_app'@'localhost';\n" +
				"GRANT ALL PRIVILEGES ON `alice\\_shop`.* TO 'alice_app'@'localhost';\n",
		},
		{"as they are", map[string]string{"alice_shop": "all"}, []map[string]string{row("localhost", `alice\_shop`, all...)}, ""},
		{
			"all to read only",
			map[string]string{"alice_shop": "read_only"},
			[]map[string]string{row("localhost", `alice\_shop`, all...)},
			"REVOKE CREATE, CREATE TEMPORARY TABLES, DELETE HISTORY, DELETE, DROP, EXECUTE, INSERT, LOCK TABLES, UPDATE ON `alice\\_shop`.* FROM 'alice_app'@'localhost';\n",
		},
		{
			"read only to read and write",
			map[string]string{"alice_shop": "read_write"},
			[]map[string]string{row("localhost", `alice\_shop`, "Select_priv", "Show_view_priv")},
			"GRANT CREATE TEMPORARY TABLES, DELETE, EXECUTE, INSERT, LOCK TABLES, UPDATE ON `alice\\_shop`.* TO 'alice_app'@'localhost';\n",
		},
		{
			"a grant no longer listed, with GRANT OPTION", nil,
			[]map[string]string{row("localhost", `alice\_old`, "Select_priv", "Grant_priv")},
			"REVOKE ALL PRIVILEGES ON `alice\\_old`.* FROM 'alice_app'@'localhost';\nREVOKE GRANT OPTION ON `alice\\_old`.* FROM 'alice_app'@'localhost';\n",
		},
		{
			"an unescaped grant is replaced",
			map[string]string{"alice_a_b": "read_only"},
			[]map[string]string{row("localhost", "alice_a_b", "Select_priv", "Show_view_priv")},
			"REVOKE ALL PRIVILEGES ON `alice_a_b`.* FROM 'alice_app'@'localhost';\nGRANT SELECT, SHOW VIEW ON `alice\\_a\\_b`.* TO 'alice_app'@'localhost';\n",
		},
		{
			"another host's rows are its own",
			map[string]string{"alice_shop": "all"},
			[]map[string]string{row("127.0.0.1", `alice\_shop`, all...)},
			"GRANT ALL PRIVILEGES ON `alice\\_shop`.* TO 'alice_app'@'localhost';\n",
		},
	} {
		var b strings.Builder
		grantChanges(&b, database.User{Name: "alice_app", Grants: tc.grants}, "localhost", tc.rows)
		if b.String() != tc.want {
			t.Errorf("%s:\n%s\nwant\n%s", tc.name, b.String(), tc.want)
		}
	}
}

func TestChecksNames(t *testing.T) {
	s := &Server{Root: t.TempDir(), OS: noble, Run: &fakeRunner{}, SQL: (&fakeSQL{}).run}
	verifier, _ := database.Verifier(database.MariaDB, "x")
	for _, err := range []error{
		s.ApplyDatabase(bg, "alice_shop`; DROP DATABASE mysql; --"),
		s.ApplyDatabase(bg, "performance_schema"),
		s.DropDatabase(bg, "mysql"),
		s.ApplyUser(bg, database.User{Name: "alice_app", Verifier: "*' OR 1"}),
		s.ApplyUser(bg, database.User{Name: "alice_app", Verifier: verifier, Grants: map[string]string{"bob_shop": "all"}}),
		s.ApplyUser(bg, database.User{Name: "alice_app", Verifier: verifier, Grants: map[string]string{"alice_shop": "superuser"}}),
		s.DropUser(bg, "root"),
	} {
		if err == nil {
			t.Error("a bad name or value was taken")
		}
	}
	_, err := s.Sizes(bg, []string{"alice_shop", "information_schema"})
	if err == nil {
		t.Error("Sizes took information_schema")
	}
}

// TestLiveServer runs against the MariaDB on this machine, as root over its
// socket, when INNKEEPER_TEST_MARIADB is set. It changes only databases and
// users named ikt*.
func TestLiveServer(t *testing.T) {
	if os.Getenv("INNKEEPER_TEST_MARIADB") == "" {
		t.Skip("INNKEEPER_TEST_MARIADB is not set")
	}
	s := &Server{Root: "/", OS: noble}
	verifier, _ := database.Verifier(database.MariaDB, "secret-one")
	cleanup := func() {
		_, _ = clientSQL(bg, "DROP DATABASE IF EXISTS iktalice_a_b; DROP DATABASE IF EXISTS iktalicexa_b; "+
			"DROP USER IF EXISTS 'iktalice_app'@'localhost', 'iktalice_app'@'127.0.0.1', 'iktalice_app'@'%';")
	}
	cleanup()
	t.Cleanup(cleanup)
	for _, db := range []string{"iktalice_a_b", "iktalicexa_b"} {
		if err := s.ApplyDatabase(bg, db); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := clientSQL(bg, "CREATE TABLE iktalicexa_b.secret (s text); INSERT INTO iktalicexa_b.secret VALUES ('the other account''s');"); err != nil {
		t.Fatal(err)
	}
	// A stray host entry, which ApplyUser removes.
	if _, err := clientSQL(bg, "CREATE USER 'iktalice_app'@'%' IDENTIFIED BY 'x';"); err != nil {
		t.Fatal(err)
	}
	u := database.User{Name: "iktalice_app", Verifier: verifier, ConnectionLimit: 20, Grants: map[string]string{"iktalice_a_b": "all"}}
	if err := s.ApplyUser(bg, u); err != nil {
		t.Fatal(err)
	}
	as := func(password, host, sql string) (string, error) {
		args := []string{"--batch", "--skip-column-names", "-u", "iktalice_app", "-p" + password, "-e", sql}
		if host != "" {
			args = append(args, "-h", host, "--protocol=tcp")
		}
		out, err := exec.CommandContext(bg, "mariadb", args...).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	for _, host := range []string{"", "127.0.0.1"} {
		if out, err := as("secret-one", host, "CREATE TABLE iktalice_a_b.t (x int); DROP TABLE iktalice_a_b.t; SELECT CURRENT_USER();"); err != nil {
			t.Errorf("as the user (%q): %s", host, out)
		}
	}
	// The escaped grant does not reach alicexa_b; SHOW DATABASES lists only
	// the user's own.
	if out, err := as("secret-one", "", "SELECT * FROM iktalicexa_b.secret"); err == nil || strings.Contains(out, "other account") {
		t.Errorf("another account's database: %s", out)
	}
	if out, _ := as("secret-one", "", "SHOW DATABASES"); strings.Contains(out, "iktalicexa_b") {
		t.Errorf("SHOW DATABASES: %s", out)
	}
	if out, _ := clientSQL(bg, "SELECT Host FROM mysql.global_priv WHERE User = 'iktalice_app' ORDER BY Host;"); strings.Contains(out, "%") {
		t.Errorf("the stray host stayed: %s", out)
	}

	// Applying again changes nothing.
	var scripts []string
	s.SQL = func(ctx context.Context, script string) (string, error) {
		scripts = append(scripts, script)
		return clientSQL(ctx, script)
	}
	if err := s.ApplyUser(bg, u); err != nil {
		t.Fatal(err)
	}
	if len(scripts) != 2 {
		t.Errorf("a second apply ran %d scripts: %q", len(scripts), scripts)
	}
	s.SQL = nil

	// Read only, then a new password.
	u.Grants["iktalice_a_b"] = "read_only"
	u.Verifier, _ = database.Verifier(database.MariaDB, "secret-two")
	if err := s.ApplyUser(bg, u); err != nil {
		t.Fatal(err)
	}
	if out, err := as("secret-one", "", "SELECT 1"); err == nil {
		t.Errorf("the old password still works: %s", out)
	}
	if out, err := as("secret-two", "", "CREATE TABLE iktalice_a_b.t (x int)"); err == nil {
		t.Errorf("read only made a table: %s", out)
	}
	if out, err := as("secret-two", "", "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = 'iktalice_a_b'"); err != nil {
		t.Errorf("read only: %s", out)
	}
	sizes, err := s.Sizes(bg, []string{"iktalice_a_b", "iktalicexa_b"})
	if err != nil || sizes["iktalicexa_b"] == 0 || sizes["iktalice_a_b"] != 0 {
		t.Errorf("Sizes = %v, %v", sizes, err)
	}
	// One of them has a table that was written to.
	both := []string{"iktalice_a_b", "iktalicexa_b"}
	if got, err := s.Written(bg, both, time.Now().Add(-time.Hour)); err != nil || !slices.Equal(got, both[1:]) {
		t.Errorf("Written = %v, %v", got, err)
	}
	if got, err := s.Written(bg, both, time.Now().Add(time.Hour)); err != nil || len(got) != 0 {
		t.Errorf("Written, from now on = %v, %v", got, err)
	}

	// Dropping the database takes the user's grant with it, so a new
	// database of the name is not the user's.
	if err := s.DropDatabase(bg, "iktalice_a_b"); err != nil {
		t.Fatal(err)
	}
	if out, _ := clientSQL(bg, "SELECT Db FROM mysql.db WHERE User = 'iktalice_app';"); strings.Contains(out, "iktalice") {
		t.Errorf("grants left after the drop: %s", out)
	}
	if err := s.DropUser(bg, u.Name); err != nil {
		t.Fatal(err)
	}
	if out, _ := clientSQL(bg, "SELECT COUNT(*) AS n FROM mysql.global_priv WHERE User = 'iktalice_app';"); !strings.Contains(out, "\n0") {
		t.Errorf("after DropUser: %s", out)
	}
	if err := s.DropUser(bg, u.Name); err != nil {
		t.Errorf("dropping a missing user: %v", err)
	}
}

// TestRightsTogether: whoever has read what users may do changes it before somebody else reads it.
func TestRightsTogether(t *testing.T) {
	const db, name = "alice_shop", "alice_app"
	verifier, _ := database.Verifier(database.MariaDB, "secret")
	var reading atomic.Bool
	s := &Server{SQL: func(_ context.Context, script string) (string, error) {
		switch {
		case strings.HasPrefix(script, "SELECT") && strings.Contains(script, "mysql.db"):
			if !reading.CompareAndSwap(false, true) {
				t.Error("two read the rights, and both would change them")
			}
			time.Sleep(2 * time.Millisecond)
			return "User\tHost\tDb\tGrant_priv\tSelect_priv\n" + name + "\tlocalhost\talice\\\\_shop\tN\tY\n", nil
		case strings.Contains(script, "REVOKE ALL PRIVILEGES"):
			reading.Store(false)
		}
		return "", nil
	}}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if err := s.DropDatabase(bg, db); err != nil {
				t.Error(err)
			}
		})
		wg.Go(func() {
			if err := s.ApplyUser(bg, database.User{Name: name, Verifier: verifier}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
}

// TestLiveRights: while a database is put back, its users are applied without rights on it. Both
// take the same rights away, and neither may trip over the other.
func TestLiveRights(t *testing.T) {
	if os.Getenv("INNKEEPER_TEST_MARIADB") == "" {
		t.Skip("INNKEEPER_TEST_MARIADB is not set: a MariaDB whose root this user is")
	}
	s := &Server{Root: "/", OS: noble}
	const db = "ikrights_shop"
	verifier, _ := database.Verifier(database.MariaDB, "secret")
	user := database.User{Name: "ikrights_app", Verifier: verifier, ConnectionLimit: 5, Grants: map[string]string{db: database.PresetAll}}
	without := user
	without.Grants = nil
	t.Cleanup(func() {
		if err := errors.Join(s.DropUser(bg, user.Name), s.DropDatabase(bg, db)); err != nil {
			t.Error(err)
		}
	})
	for range 40 {
		if err := errors.Join(s.ApplyDatabase(bg, db), s.ApplyUser(bg, user)); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		wg.Go(func() {
			if err := s.DropDatabase(bg, db); err != nil {
				t.Errorf("remove the database: %v", err)
			}
		})
		wg.Go(func() {
			if err := s.ApplyUser(bg, without); err != nil {
				t.Errorf("apply its user: %v", err)
			}
		})
		wg.Wait()
	}
}

// TestLiveTemporaryUsers runs against the MariaDB on this machine when
// INNKEEPER_TEST_MARIADB is set.
func TestLiveTemporaryUsers(t *testing.T) {
	if os.Getenv("INNKEEPER_TEST_MARIADB") == "" {
		t.Skip("INNKEEPER_TEST_MARIADB is not set")
	}
	s := &Server{Root: "/", OS: noble}
	cleanup := func() {
		_, _ = clientSQL(bg, "DROP DATABASE IF EXISTS iktalice_shop; DROP DATABASE IF EXISTS iktbob_shop;")
		_, _ = s.DropExpiredTemporaryUsers(bg, time.Now().Add(2*time.Hour))
	}
	cleanup()
	t.Cleanup(cleanup)
	for _, db := range []string{"iktalice_shop", "iktbob_shop"} {
		if err := s.ApplyDatabase(bg, db); err != nil {
			t.Fatal(err)
		}
	}
	expires := time.Now().Add(time.Hour).Truncate(time.Second)
	name, password, err := s.CreateTemporaryUser(bg, []string{"iktalice_shop"}, expires)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := database.TemporaryExpiry(name); !ok || !got.Equal(expires) {
		t.Errorf("name %s", name)
	}
	as := func(sql string, tcp bool) (string, error) {
		args := []string{"--batch", "--skip-column-names", "-u", name, "-p" + password, "-e", sql}
		if tcp {
			args = append(args, "-h", "127.0.0.1", "--protocol=tcp")
		}
		out, err := exec.CommandContext(bg, "mariadb", args...).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	if out, err := as("CREATE TABLE iktalice_shop.t (x int); DROP TABLE iktalice_shop.t", false); err != nil {
		t.Errorf("the tool's user: %s", out)
	}
	if out, err := as("SELECT 1 FROM iktbob_shop.dual", false); err == nil {
		t.Errorf("another project's database: %s", out)
	}
	// Over the socket only.
	if out, err := as("SELECT 1", true); err == nil {
		t.Errorf("over TCP: %s", out)
	}
	if n, err := s.DropExpiredTemporaryUsers(bg, time.Now()); err != nil || n != 0 {
		t.Errorf("before it expired: %d, %v", n, err)
	}
	if n, err := s.DropExpiredTemporaryUsers(bg, expires); err != nil || n != 1 {
		t.Errorf("once it expired: %d, %v", n, err)
	}
	if out, err := as("SELECT 1", false); err == nil {
		t.Errorf("after the sweep: %s", out)
	}
	if _, _, err := s.CreateTemporaryUser(bg, []string{"bob_shop`"}, expires); err == nil {
		t.Error("a bad name was taken")
	}
}

// TestEnsureAfterAFailure: settings that a try which failed had written are
// taken up by the next one.
func TestEnsureAfterAFailure(t *testing.T) {
	run, sql := &fakeRunner{fail: map[string]error{"systemctl enable": errors.New("it is busy")}}, &fakeSQL{}
	s := &Server{Root: t.TempDir(), OS: noble, Run: run, SQL: sql.run}
	if err := s.Ensure(bg); err == nil {
		t.Fatal("the failure is lost")
	}
	run.fail = nil
	if err := s.Ensure(bg); err != nil || run.index("systemctl restart mariadb.service") < 0 {
		t.Errorf("%v: MariaDB runs with its old settings: %q", err, run.cmds)
	}
}
