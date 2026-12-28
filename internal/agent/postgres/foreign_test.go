// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

func TestWithoutData(t *testing.T) {
	for in, want := range map[string]string{
		`could not execute query: ERROR:  relation "a" already exists`:                              `ERROR:  relation "a" already exists`,
		`could not execute query: ERROR:  must be owner of extension plpgsql`:                       `ERROR:  must be owner of extension plpgsql`,
		`COPY failed for table "a": ERROR:  invalid input syntax for type integer: "it's "secret""`: `COPY failed for table "…"`,
	} {
		if got := withoutData(in); got != want {
			t.Errorf("%q became %q", in, got)
		}
	}
}

// TestLiveForeign loads what pg_dump writes as cPanel has it write, from a pipe,
// when INNKEEPER_TEST_POSTGRES is set.
func TestLiveForeign(t *testing.T) {
	if os.Getenv("INNKEEPER_TEST_POSTGRES") == "" {
		t.Skip("INNKEEPER_TEST_POSTGRES is not set")
	}
	s := &Server{Root: "/", OS: OS{ID: "ubuntu"}}
	dbs := []string{"iktalice_old", "iktalice_new"}
	cleanup := func() {
		_, _ = s.DropExpiredTemporaryUsers(bg, time.Now().Add(24*time.Hour))
		for _, db := range dbs {
			_ = s.DropDatabase(bg, db)
		}
	}
	cleanup()
	t.Cleanup(cleanup)
	for _, db := range dbs {
		if err := s.ApplyDatabase(bg, db); err != nil {
			t.Fatal(err)
		}
	}
	user, password, err := s.CreateTemporaryUser(bg, dbs, time.Now().Add(time.Hour).Truncate(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	run := func(db, program string, args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(bg, program, append([]string{"-h", SocketDir, "-p", "5433", "-U", user, "-d", db}, args...)...) //nolint:gosec // a test's
		cmd.Env = append(os.Environ(), "PGPASSWORD="+password)
		var out, bad bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &bad
		if err := cmd.Run(); err != nil {
			t.Fatalf("%s: %s: %v", program, bad.String(), err)
		}
		return out.Bytes()
	}
	run(dbs[0], "psql", "-X", "-q", "-v", "ON_ERROR_STOP=1", "-c", `CREATE TABLE t (x int PRIMARY KEY, v text); INSERT INTO t SELECT i, repeat('y', 500) FROM generate_series(1, 5000) i;
CREATE TABLE a (y int REFERENCES t (x)); INSERT INTO a VALUES (7); CREATE VIEW vv AS SELECT v FROM t; CREATE FUNCTION f() RETURNS int LANGUAGE plpgsql AS 'begin return 1; end'`)
	archive := run(dbs[0], "pg_dump", "--format=tar")
	got, err := s.LoadForeign(bg, dbs[1], iotest.HalfReader(bytes.NewReader(archive)), nil)
	if err != nil || got.Tables != 2 || got.Failed != 0 {
		t.Fatalf("%+v, %v", got, err)
	}
	if n := strings.TrimSpace(string(run(dbs[1], "psql", "-X", "-At", "-c", "SELECT (SELECT count(*) FROM vv) + (SELECT y FROM a) + f()"))); n != "5008" {
		t.Errorf("there are %s", n)
	}
	// Over what is there, nothing can be made, and that is said.
	got, err = s.LoadForeign(bg, dbs[1], bytes.NewReader(archive), nil)
	if err != nil || got.Tables != 2 || got.Failed < 4 || len(got.Errors) == 0 || !strings.Contains(got.Errors[0], "already exists") {
		t.Errorf("%+v, %v", got, err)
	}
	for _, bad := range [][]byte{nil, []byte("SELECT 1;"), archive[:1024]} {
		if got, err := s.LoadForeign(bg, dbs[1], bytes.NewReader(bad), nil); err == nil {
			t.Errorf("%.20q was loaded: %+v", bad, got)
		}
	}
}
