// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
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

// fakeSessions records what runs in each database.
type fakeSessions struct{ execs []string }

type fakeSession struct {
	db string
	f  *fakeSessions
}

func (f *fakeSessions) connect(_ context.Context, db string) (Session, error) {
	return fakeSession{db: db, f: f}, nil
}

func (s fakeSession) Exec(_ context.Context, sql string) error {
	s.f.execs = append(s.f.execs, s.db+": "+sql)
	return nil
}

func (s fakeSession) Query(context.Context, string, ...any) ([][]string, error) { return nil, nil }
func (s fakeSession) Close(context.Context) error                               { return nil }

func read(t *testing.T, root, path string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, path))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func touch(t *testing.T, root, path, body string) {
	t.Helper()
	p := filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestEnsureUbuntu(t *testing.T) {
	root := t.TempDir()
	run, sess := &fakeRunner{}, &fakeSessions{}
	s := &Server{Root: root, OS: OS{ID: "ubuntu", VersionID: "24.04", Codename: "noble"}, Run: run, Connect: sess.connect}
	if s.Installed() {
		t.Fatal("installed in an empty root")
	}
	if err := s.Ensure(bg); err != nil {
		t.Fatal(err)
	}
	install := run.index("DEBIAN_FRONTEND=noninteractive apt-get install")
	create := run.index("pg_createcluster 16 sites --port 5433 --locale C.UTF-8 --encoding UTF8 -- --auth-local=peer --auth-host=scram-sha-256")
	enable, restart := run.index("systemctl enable --now postgresql@16-sites.service"), run.index("systemctl restart postgresql@16-sites.service")
	if install < 0 || !strings.HasSuffix(run.cmds[install], " postgresql-16") || create < install || enable < create || restart < enable {
		t.Errorf("install %d, create %d, enable %d, restart %d: %q", install, create, enable, restart, run.cmds)
	}
	conf := read(t, root, "etc/postgresql/16/sites/conf.d/90-innkeeper.conf")
	for _, want := range []string{"port = 5433\n", "listen_addresses = 'localhost'\n", "unix_socket_directories = '/run/postgresql'\n", "password_encryption = 'scram-sha-256'\n"} {
		if !strings.Contains(conf, want) {
			t.Errorf("settings lack %q", want)
		}
	}
	hba := read(t, root, "etc/postgresql/16/sites/pg_hba.conf")
	if !strings.Contains(hba, "local   all  postgres                 peer map=innkeeper\n") || strings.Contains(hba, "trust") ||
		!strings.Contains(read(t, root, "etc/postgresql/16/sites/pg_ident.conf"), "innkeeper  root      postgres\n") {
		t.Errorf("access rules:\n%s", hba)
	}
	if run.index("chown postgres:postgres /etc/postgresql/16/sites/pg_hba.conf") < 0 {
		t.Error("pg_hba.conf left to root")
	}
	if fi, err := os.Stat(filepath.Join(root, "etc/postgresql/16/sites/pg_hba.conf")); err != nil || fi.Mode().Perm() != 0o640 {
		t.Errorf("pg_hba.conf: %v %v", fi, err)
	}
	if !slices.Contains(sess.execs, "postgres: REVOKE ALL ON DATABASE postgres FROM PUBLIC; REVOKE ALL ON DATABASE template1 FROM PUBLIC;") {
		t.Errorf("statements: %q", sess.execs)
	}
	if run.index("semanage") >= 0 {
		t.Error("SELinux on Ubuntu")
	}
	n := len(run.cmds)
	if err := s.Ensure(bg); err != nil || len(run.cmds) != n {
		t.Errorf("second Ensure: %v, %q", err, run.cmds[n:])
	}
}

func TestEnsureRHEL(t *testing.T) {
	root := t.TempDir()
	run, sess := &fakeRunner{}, &fakeSessions{}
	// initdb's postgresql.conf, as the fake initdb does not write it, and
	// SELinux on.
	touch(t, root, "var/lib/pgsql/sites/postgresql.conf", "max_connections = 100\n")
	touch(t, root, "sys/fs/selinux/enforce", "1")
	s := &Server{Root: root, OS: OS{ID: "almalinux", IDLike: []string{"rhel"}, VersionID: "9.9"}, Run: run, Connect: sess.connect}
	if err := s.Ensure(bg); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"dnf -y -q module enable postgresql:16",
		"dnf install -y -q --setopt=install_weak_deps=False postgresql-server",
		"install -d -o postgres -g postgres -m 0700 /var/lib/pgsql/sites",
		"runuser -u postgres -- /usr/bin/initdb -D /var/lib/pgsql/sites --locale=C.UTF-8 --encoding=UTF8 --auth-local=peer --auth-host=scram-sha-256",
		"restorecon -R /var/lib/pgsql/sites",
		"semanage port -a -t postgresql_port_t -p tcp 5433",
		"systemctl daemon-reload",
		"systemctl enable --now postgresql-sites.service",
	} {
		if run.index(want) < 0 {
			t.Errorf("no %q in %q", want, run.cmds)
		}
	}
	unit := read(t, root, "etc/systemd/system/postgresql-sites.service")
	if !strings.Contains(unit, "Environment=PGDATA=/var/lib/pgsql/sites\n") || !strings.Contains(unit, "User=postgres\n") {
		t.Errorf("unit:\n%s", unit)
	}
	conf := read(t, root, "var/lib/pgsql/sites/postgresql.conf")
	if !strings.HasSuffix(conf, "include 'innkeeper.conf'\n") || strings.Count(conf, "include 'innkeeper.conf'") != 1 {
		t.Errorf("postgresql.conf:\n%s", conf)
	}
	if !strings.Contains(read(t, root, "var/lib/pgsql/sites/innkeeper.conf"), "port = 5433\n") {
		t.Error("settings")
	}
	// A second process changes nothing it already wrote.
	run2 := &fakeRunner{}
	s2 := &Server{Root: root, OS: s.OS, Run: run2, Connect: sess.connect}
	if err := s2.Ensure(bg); err != nil {
		t.Fatal(err)
	}
	if strings.Count(read(t, root, "var/lib/pgsql/sites/postgresql.conf"), "include 'innkeeper.conf'") != 1 || run2.index("systemctl restart") >= 0 || run2.index("systemctl daemon-reload") >= 0 {
		t.Errorf("second run: %q", run2.cmds)
	}

	for _, o := range []OS{{ID: "almalinux", VersionID: "8.10"}, {ID: "debian", VersionID: "12"}} {
		if err := (&Server{Root: root, OS: o, Run: run, Connect: sess.connect}).Ensure(bg); err == nil {
			t.Errorf("%v: no error", o)
		}
	}
}

func TestQuoting(t *testing.T) {
	if got := ident(`a"b`); got != `"a""b"` {
		t.Errorf("ident: %s", got)
	}
	if got := literal(`a'b\c`); got != `'a''b\c'` {
		t.Errorf("literal: %s", got)
	}
}

func TestChecksNames(t *testing.T) {
	sess := &fakeSessions{}
	s := &Server{Root: t.TempDir(), OS: OS{ID: "ubuntu"}, Run: &fakeRunner{}, Connect: sess.connect}
	verifier, _ := database.Verifier(database.PostgreSQL, "x")
	for _, err := range []error{
		s.ApplyDatabase(bg, `alice_shop"; DROP ROLE postgres; --`),
		s.ApplyDatabase(bg, "postgres"),
		s.DropDatabase(bg, "template1"),
		s.ApplyUser(bg, database.User{Name: "alice_app", Verifier: "*2470C0C06DEE42FD1618BB99005ADCA2EC9D1E19"}),
		s.ApplyUser(bg, database.User{Name: "alice_app", Verifier: verifier, ConnectionLimit: 1, Grants: map[string]string{"bob_shop": "all"}}),
		s.ApplyUser(bg, database.User{Name: "alice_app", Verifier: verifier, ConnectionLimit: 1, Grants: map[string]string{"alice_shop": "owner"}}),
		s.DropUser(bg, "postgres"),
	} {
		if err == nil {
			t.Error("a bad name or value was taken")
		}
	}
	if _, err := s.Sizes(bg, []string{"alice_shop", "pg_catalog"}); err == nil {
		t.Error("Sizes took a name that is not a project's")
	}
	if len(sess.execs) != 0 {
		t.Errorf("statements ran: %q", sess.execs)
	}
}

// TestLiveCluster runs against a sites' cluster on this machine (port 5433,
// the innkeeper peer map) when INNKEEPER_TEST_POSTGRES is set. It changes
// only databases and roles named ikt*.
func TestLiveCluster(t *testing.T) {
	if os.Getenv("INNKEEPER_TEST_POSTGRES") == "" {
		t.Skip("INNKEEPER_TEST_POSTGRES is not set")
	}
	s := &Server{Root: "/", OS: OS{ID: "ubuntu"}}
	if err := s.harden(bg); err != nil {
		t.Fatal(err)
	}
	names := []string{"iktalice_shop", "iktalicexa_db"}
	users := []string{"iktalice_app", "iktalice_deploy", "iktalice_report", "iktalice_writer"}
	cleanup := func() {
		for _, n := range append(slices.Clone(users), names...) {
			_ = s.DropDatabase(bg, n)
			_ = s.DropUser(bg, n)
		}
	}
	cleanup()
	t.Cleanup(cleanup)
	for _, n := range names {
		if err := s.ApplyDatabase(bg, n); err != nil {
			t.Fatal(err)
		}
	}
	passwords, verifiers := map[string]string{}, map[string]string{}
	setPassword := func(name, pw string) {
		t.Helper()
		v, err := database.Verifier(database.PostgreSQL, pw)
		if err != nil {
			t.Fatal(err)
		}
		passwords[name], verifiers[name] = pw, v
	}
	apply := func(name, preset string) {
		t.Helper()
		if verifiers[name] == "" {
			setPassword(name, name+"-secret")
		}
		u := database.User{Name: name, Verifier: verifiers[name], ConnectionLimit: 3, Grants: map[string]string{}}
		if preset != "" {
			u.Grants["iktalice_shop"] = preset
		}
		if err := s.ApplyUser(bg, u); err != nil {
			t.Fatalf("ApplyUser(%s, %s): %v", name, preset, err)
		}
	}
	apply("iktalice_app", "all")
	apply("iktalice_deploy", "all")
	apply("iktalice_report", "read_only")
	apply("iktalice_writer", "read_write")
	as := func(user, db, host, sql string) (string, error) {
		args := []string{"-X", "-q", "-At", "-v", "ON_ERROR_STOP=1", "-h", host, "-p", "5433", "-U", user, "-d", db, "-c", sql}
		cmd := exec.CommandContext(bg, "psql", args...)
		cmd.Env = append(os.Environ(), "PGPASSWORD="+passwords[user])
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	must := func(user, sql string) string {
		t.Helper()
		out, err := as(user, "iktalice_shop", "/run/postgresql", sql)
		if err != nil {
			t.Fatalf("%s: %s: %s", user, sql, out)
		}
		return out
	}
	refused := func(user, db, sql string) {
		t.Helper()
		if out, err := as(user, db, "/run/postgresql", sql); err == nil {
			t.Errorf("%s in %s: %s ran: %s", user, db, sql, out)
		}
	}
	// A migration by one full user, a change by the other; tables belong to
	// the database's owner.
	must("iktalice_app", "CREATE TABLE orders (id serial PRIMARY KEY, total int); INSERT INTO orders (total) VALUES (42)")
	must("iktalice_deploy", "ALTER TABLE orders ADD COLUMN note text; INSERT INTO orders (total) VALUES (7)")
	if out := must("iktalice_app", "SELECT tableowner FROM pg_tables WHERE tablename = 'orders'"); out != "iktalice_shop" {
		t.Errorf("owner: %s", out)
	}
	if out, err := as("iktalice_app", "iktalice_shop", "127.0.0.1", "SELECT count(*) FROM orders"); err != nil || out != "2" {
		t.Errorf("over TCP: %s", out)
	}
	if out := must("iktalice_report", "SELECT sum(total) FROM orders"); out != "49" {
		t.Errorf("read only: %s", out)
	}
	refused("iktalice_report", "iktalice_shop", "INSERT INTO orders (total) VALUES (1)")
	must("iktalice_writer", "INSERT INTO orders (total) VALUES (1)")
	refused("iktalice_writer", "iktalice_shop", "CREATE TABLE more (x int)")
	refused("iktalice_app", "iktalicexa_db", "SELECT 1")
	refused("iktalice_app", "postgres", "SELECT 1")
	refused("iktalice_app", "iktalice_shop", "SET ROLE postgres")
	refused("iktalice_app", "iktalice_shop", "COPY orders TO '/tmp/ikt-copy'")

	// Applying again changes nothing.
	var execs []string
	s.Connect = func(ctx context.Context, db string) (Session, error) {
		sess, err := connectPgx(ctx, db)
		return countingSession{Session: sess, execs: &execs}, err
	}
	apply("iktalice_writer", "read_write")
	apply("iktalice_app", "all")
	if len(execs) != 0 {
		t.Errorf("a second apply ran %q", execs)
	}
	s.Connect = nil

	// Read and write to read only; all to none, keeping what it made after
	// RESET ROLE; a new password.
	apply("iktalice_writer", "read_only")
	refused("iktalice_writer", "iktalice_shop", "INSERT INTO orders (total) VALUES (1)")
	must("iktalice_writer", "SELECT count(*) FROM orders")
	must("iktalice_deploy", "RESET ROLE; CREATE TABLE mine (x int)")
	apply("iktalice_deploy", "")
	refused("iktalice_deploy", "iktalice_shop", "SELECT 1")
	if out := must("iktalice_app", "SELECT tableowner FROM pg_tables WHERE tablename = 'mine'"); out != "iktalice_shop" {
		t.Errorf("what the user made, after its access went: owner %s", out)
	}
	old := passwords["iktalice_report"]
	setPassword("iktalice_report", "a-new-secret")
	apply("iktalice_report", "read_only")
	must("iktalice_report", "SELECT 1")
	passwords["iktalice_report"] = old
	refused("iktalice_report", "iktalice_shop", "SELECT 1")

	sizes, err := s.Sizes(bg, names)
	if err != nil || sizes["iktalice_shop"] == 0 {
		t.Errorf("Sizes = %v, %v", sizes, err)
	}
	// Dropping a user with privileges, and a database with members.
	if err := s.DropUser(bg, "iktalice_writer"); err != nil {
		t.Fatal(err)
	}
	if err := s.DropDatabase(bg, "iktalice_shop"); err != nil {
		t.Fatal(err)
	}
	if err := s.DropDatabase(bg, "iktalice_shop"); err != nil {
		t.Errorf("dropping twice: %v", err)
	}
	if err := s.DropUser(bg, "iktalice_app"); err != nil {
		t.Errorf("a user whose database went: %v", err)
	}
}

type countingSession struct {
	Session
	execs *[]string
}

func (c countingSession) Exec(ctx context.Context, sql string) error {
	*c.execs = append(*c.execs, sql)
	return c.Session.Exec(ctx, sql)
}

// TestLiveTemporaryUsers runs against a sites' cluster on this machine when
// INNKEEPER_TEST_POSTGRES is set.
func TestLiveTemporaryUsers(t *testing.T) {
	if os.Getenv("INNKEEPER_TEST_POSTGRES") == "" {
		t.Skip("INNKEEPER_TEST_POSTGRES is not set")
	}
	s := &Server{Root: "/", OS: OS{ID: "ubuntu"}}
	cleanup := func() {
		_, _ = s.DropExpiredTemporaryUsers(bg, time.Now().Add(2*time.Hour))
		for _, n := range []string{"iktalice_shop", "iktbob_shop"} {
			_ = s.DropDatabase(bg, n)
		}
	}
	cleanup()
	t.Cleanup(cleanup)
	for _, n := range []string{"iktalice_shop", "iktbob_shop"} {
		if err := s.ApplyDatabase(bg, n); err != nil {
			t.Fatal(err)
		}
	}
	expires := time.Now().Add(time.Hour).Truncate(time.Second)
	name, password, err := s.CreateTemporaryUser(bg, []string{"iktalice_shop"}, expires)
	if err != nil {
		t.Fatal(err)
	}
	as := func(db, sql string) (string, error) {
		cmd := exec.CommandContext(bg, "psql", "-X", "-q", "-At", "-v", "ON_ERROR_STOP=1", "-h", "/run/postgresql", "-p", "5433", "-U", name, "-d", db, "-c", sql)
		cmd.Env = append(os.Environ(), "PGPASSWORD="+password)
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	// The tool works as the database's owner.
	if out, err := as("iktalice_shop", "CREATE TABLE t (x int); SELECT current_user"); err != nil || out != "iktalice_shop" {
		t.Errorf("the tool's user: %s, %v", out, err)
	}
	if out, err := as("iktbob_shop", "SELECT 1"); err == nil {
		t.Errorf("another project's database: %s", out)
	}
	if n, err := s.DropExpiredTemporaryUsers(bg, time.Now()); err != nil || n != 0 {
		t.Errorf("before it expired: %d, %v", n, err)
	}
	// A session left open ends with the sweep; what it made as itself stays
	// the database's.
	if out, err := as("iktalice_shop", "RESET ROLE; CREATE TABLE own (x int)"); err != nil {
		t.Fatalf("made as itself: %s", out)
	}
	if n, err := s.DropExpiredTemporaryUsers(bg, expires); err != nil || n != 1 {
		t.Errorf("once it expired: %d, %v", n, err)
	}
	if out, err := as("iktalice_shop", "SELECT 1"); err == nil {
		t.Errorf("after the sweep: %s", out)
	}
	sess, err := connectPgx(bg, "iktalice_shop")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sess.Close(bg) }()
	if rows, err := sess.Query(bg, "SELECT tableowner FROM pg_tables WHERE tablename IN ('t', 'own') ORDER BY tablename"); err != nil ||
		len(rows) != 2 || rows[0][0] != "iktalice_shop" || rows[1][0] != "iktalice_shop" {
		t.Errorf("owners: %v, %v", rows, err)
	}
}

// TestEnsureAfterAFailure: settings that a try which failed had written are
// taken up by the next one.
func TestEnsureAfterAFailure(t *testing.T) {
	run, sess := &fakeRunner{fail: map[string]error{"systemctl enable": errors.New("it is busy")}}, &fakeSessions{}
	s := &Server{Root: t.TempDir(), OS: OS{ID: "ubuntu", VersionID: "24.04", Codename: "noble"}, Run: run, Connect: sess.connect}
	if err := s.Ensure(bg); err == nil {
		t.Fatal("the failure is lost")
	}
	run.fail = nil
	if err := s.Ensure(bg); err != nil || run.index("systemctl restart postgresql@16-sites.service") < 0 {
		t.Errorf("%v: PostgreSQL runs with its old settings: %q", err, run.cmds)
	}
}
