// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/agent/dump"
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
two'), (2, NULL); CREATE VIEW vv AS SELECT v FROM t; CREATE FUNCTION f() RETURNS int LANGUAGE sql SECURITY DEFINER AS 'SELECT 1'; SELECT lo_from_bytea(0, 'large')`)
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
	// The user goes at once.
	if err := s.DropTemporaryUser(bg, user); err != nil {
		t.Fatal(err)
	}
	if err := s.Dump(bg, r); err == nil || !strings.Contains(err.Error(), "authentication failed") {
		t.Errorf("after the user: %v", err)
	}
}
