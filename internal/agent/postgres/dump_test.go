// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/agent/dump"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
)

func TestDumpRefuses(t *testing.T) {
	s := &Server{Root: "/", OS: OS{ID: "ubuntu"}}
	r := dump.Request{Create: func(string) (io.WriteCloser, error) { return nil, errors.New("a file was made") }}
	for _, name := range []string{"postgres", "", "host=evil", "alice_shop x=y"} {
		r.Database = name
		if err := s.Dump(bg, r); err == nil || err.Error() == "a file was made" {
			t.Errorf("%q: %v", name, err)
		}
	}
	for _, name := range []string{"postgres", "alice_app"} {
		if err := s.DropTemporaryUser(bg, name); err == nil {
			t.Errorf("%s was dropped", name)
		}
	}
}

// TestLiveDump runs against a sites' cluster on this machine when
// INNKEEPER_TEST_POSTGRES is set.
func TestLiveDump(t *testing.T) {
	if os.Getenv("INNKEEPER_TEST_POSTGRES") == "" {
		t.Skip("INNKEEPER_TEST_POSTGRES is not set")
	}
	s := &Server{Root: "/", OS: OS{ID: "ubuntu"}}
	const db = "iktalice_shop"
	cleanup := func() {
		_, _ = s.DropExpiredTemporaryUsers(bg, time.Now().Add(2*time.Hour))
		_ = s.DropDatabase(bg, db)
	}
	cleanup()
	t.Cleanup(cleanup)
	if err := s.ApplyDatabase(bg, db); err != nil {
		t.Fatal(err)
	}
	user, password, err := s.CreateTemporaryUser(bg, []string{db}, time.Now().Add(time.Hour).Truncate(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(bg, "psql", "-X", "-q", "-v", "ON_ERROR_STOP=1", "-h", SocketDir, "-p", "5433", "-U", user, "-d", db, "-c",
		`CREATE TABLE t (x int PRIMARY KEY, v text); INSERT INTO t VALUES (1, 'é \ '' line
two'), (2, NULL); CREATE TABLE a_child (y int REFERENCES t (x), pad text); INSERT INTO a_child SELECT 1, repeat('x', 1000) FROM generate_series(1, 5000); CREATE VIEW vv AS SELECT v FROM t; CREATE FUNCTION f() RETURNS int LANGUAGE sql SECURITY DEFINER AS 'SELECT 1'; SELECT lo_from_bytea(0, 'large')`)
	cmd.Env = append(os.Environ(), "PGPASSWORD="+password)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	name := filepath.Join(t.TempDir(), db+DumpSuffix)
	r := dump.Request{Database: db, User: user, Password: password, Create: func(string) (io.WriteCloser, error) { return os.Create(name) }} //nolint:gosec // a test's
	if err := s.Dump(bg, r); err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(bg, "pg_restore", "--no-owner", "--file=-", name).CombinedOutput() //nolint:gosec // a test's
	for _, want := range []string{"CREATE TABLE public.t", "CREATE VIEW public.vv", "SECURITY DEFINER", `é \\ ' line\ntwo`, "lo_create"} {
		if err != nil || !strings.Contains(string(out), want) {
			t.Fatalf("no %q (%v) in\n%s", want, err, out)
		}
	}
	if strings.Contains(string(out), "OWNER TO") || strings.Contains(string(out), "ik_tmp_") {
		t.Errorf("the dump names its user:\n%s", out)
	}
	// As SQL, psql loads it into any database.
	var script bytes.Buffer
	if err := s.Script(bg, dump.ScriptRequest{Database: db, Copy: func(_ context.Context, suffix string, w io.Writer) error {
		b, err := os.ReadFile(filepath.Join(filepath.Dir(name), db+suffix)) //nolint:gosec // a test's
		_, _ = w.Write(b)
		return err
	}}, &script); err != nil {
		t.Fatal(err)
	}
	// Newer versions put a random word of their own around it.
	random := regexp.MustCompile(`(?m)^\\(un)?restrict \w+$`)
	if random.ReplaceAllString(script.String(), "") != random.ReplaceAllString(string(out), "") {
		t.Errorf("read from a pipe, the SQL is another: %d bytes, not %d", script.Len(), len(out))
	}
	if err := s.Script(bg, dump.ScriptRequest{Database: db, Copy: func(_ context.Context, _ string, w io.Writer) error {
		_, err := io.WriteString(w, "PGDMP and so on")
		return err
	}}, io.Discard); err == nil {
		t.Error("a file that is no dump became SQL")
	}
	// Emptied and loaded, it is the same, and its owner role's.
	open := func(string) (*os.File, error) { return os.Open(name) } //nolint:gosec // a test's
	verifier, _ := database.Verifier(database.PostgreSQL, "secret")
	reader := database.User{Name: "iktalice_reader", Verifier: verifier, ConnectionLimit: 5, Grants: map[string]string{db: "read_only"}}
	if err := s.ApplyUser(bg, reader); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.DropUser(bg, "iktalice_reader") })
	asReader := func(sql string) (string, error) {
		cmd := exec.CommandContext(bg, "psql", "-X", "-q", "-At", "-v", "ON_ERROR_STOP=1", "-h", "127.0.0.1", "-p", "5433", "-U", "iktalice_reader", "-d", db, "-c", sql)
		cmd.Env = append(os.Environ(), "PGPASSWORD=secret")
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	if err := s.Reset(bg, db); err != nil {
		t.Fatal(err)
	}
	if out, err := asReader("SELECT 1"); err == nil || !strings.Contains(out, "permission denied for database") {
		t.Errorf("a user of an emptied database: %s, %v", out, err)
	}
	if err := s.Load(bg, dump.LoadRequest{Database: db, Open: open}); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyUser(bg, reader); err != nil {
		t.Fatal(err)
	}
	if out, err := asReader("SELECT string_agg(tableowner, ',') FROM pg_tables WHERE tablename = 't'; SELECT count(*), max(v) FROM t; SELECT count(*) FROM vv"); err != nil || out != db+"\n2|é \\ ' line\ntwo\n2" {
		t.Errorf("after loading: %q, %v", out, err)
	}
	// A file that fails leaves nothing: neither a part of it, nor its user.
	if err := s.Load(bg, dump.LoadRequest{Database: db, Open: open}); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("into a database that is not empty: %v", err)
	}
	broken := name + ".broken"
	b, _ := os.ReadFile(name) //nolint:gosec // a test's
	_ = os.WriteFile(broken, b[:len(b)-600], 0o600)
	if err := s.Reset(bg, db); err != nil {
		t.Fatal(err)
	}
	if err := s.Load(bg, dump.LoadRequest{Database: db, Open: func(string) (*os.File, error) { return os.Open(broken) }}); err == nil { //nolint:gosec // a test's
		t.Error("half a file was loaded")
	}
	sess, err := connectPgx(bg, db)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := sess.Query(bg, "SELECT (SELECT count(*) FROM pg_tables WHERE schemaname = 'public')::text, (SELECT count(*) FROM pg_roles WHERE rolname LIKE 'ik\\_tmp\\_%' AND rolname <> $1)::text", user)
	_ = sess.Close(bg)
	if err != nil || rows[0][0] != "0" || rows[0][1] != "0" {
		t.Errorf("tables and temporary users left: %v, %v", rows, err)
	}
	// The user goes at once.
	if err := s.DropTemporaryUser(bg, user); err != nil {
		t.Fatal(err)
	}
	if err := s.Dump(bg, r); err == nil || !strings.Contains(err.Error(), "authentication failed") {
		t.Errorf("after the user: %v", err)
	}
}
