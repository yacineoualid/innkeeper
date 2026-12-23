// SPDX-License-Identifier: AGPL-3.0-only

package mariadb

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/agent/dump"
)

func dumpTo(dir string, r dump.Request) dump.Request {
	r.Create = func(suffix string) (io.WriteCloser, error) { return os.Create(filepath.Join(dir, r.Database+suffix)) } //nolint:gosec // a test's
	return r
}

func TestDumpRefuses(t *testing.T) {
	s := &Server{Root: "/", OS: noble}
	for _, name := range []string{"mysql", "", "--all-databases", "alice_shop;x"} {
		if err := s.Dump(bg, dumpTo(t.TempDir(), dump.Request{Database: name})); err == nil {
			t.Errorf("%q was dumped", name)
		}
	}
	for _, name := range []string{"root", "alice_app", "ik_own_alice_shop"} {
		if err := s.DropTemporaryUser(bg, name); err == nil {
			t.Errorf("%s was dropped", name)
		}
	}
}

func TestLost(t *testing.T) {
	for said, goesOn := range map[string]bool{
		"mariadb-dump: Couldn't execute 'show create table `a`': Incorrect file format 'a' (130)":                                          true,
		"mariadb-dump: Got error: 1045: \"Access denied for user 'x'@'localhost' (using password: YES)\" when trying to connect":           false,
		"mariadb-dump: Got error: 1049: \"Unknown database 'x'\" when selecting the database":                                              false,
		"mariadb-dump: Error 2013: Lost connection to server during query when dumping table `zz` at row: 94007":                           false,
		"mariadb-dump: Couldn't execute 'show create table `a`': Incorrect file format (130) mariadb-dump: x: Server has gone away (2006)": false,
	} {
		if got := !lost.MatchString(said); got != goesOn {
			t.Errorf("%s: goes on %v", said, got)
		}
	}
}

// TestLiveDump runs against the MariaDB on this machine when
// INNKEEPER_TEST_MARIADB is set: a dump has all of a database, and the
// database's owner can load it.
func TestLiveDump(t *testing.T) {
	if os.Getenv("INNKEEPER_TEST_MARIADB") == "" {
		t.Skip("INNKEEPER_TEST_MARIADB is not set")
	}
	s := &Server{Root: "/", OS: noble}
	const from, to = "iktalice_shop", "iktalice_copy"
	cleanup := func() {
		_, _ = s.DropExpiredTemporaryUsers(bg, time.Now().Add(2*time.Hour))
		_ = errors.Join(s.DropDatabase(bg, from), s.DropDatabase(bg, to))
	}
	cleanup()
	t.Cleanup(cleanup)
	if err := errors.Join(s.ApplyDatabase(bg, from), s.ApplyDatabase(bg, to)); err != nil {
		t.Fatal(err)
	}
	const made = `CREATE TABLE parent (id INT PRIMARY KEY, v TEXT, b BLOB, f DOUBLE, at DATETIME(6), twice INT AS (id * 2) STORED);
INSERT INTO parent (id, v, b, f, at) VALUES (1, 'é 😀 \\ '' \n\t', x'00ff271a5c0a', 0.1, '2026-01-02 03:04:05.678901'), (2, NULL, NULL, NULL, NULL), (3, 'NULL', '', 1e300, NULL);
CREATE TABLE child (id INT AUTO_INCREMENT PRIMARY KEY, p INT, FOREIGN KEY (p) REFERENCES parent (id)) AUTO_INCREMENT = 77;
INSERT INTO child (p) VALUES (1), (3);
CREATE TABLE ` + "`odd-na``me`" + ` (x INT) ENGINE=Aria;
CREATE SEQUENCE counter START WITH 5;
SELECT NEXTVAL(counter);
CREATE VIEW a_view AS SELECT v FROM parent;
CREATE VIEW broken AS SELECT x FROM ` + "`odd-na``me`" + `;
CREATE FUNCTION many() RETURNS INT READS SQL DATA RETURN (SELECT COUNT(*) FROM parent);
CREATE TRIGGER t1 BEFORE INSERT ON child FOR EACH ROW SET NEW.p = NEW.p + 1;
CREATE TRIGGER t2 BEFORE INSERT ON child FOR EACH ROW SET NEW.p = NEW.p - 1;
CREATE EVENT ee ON SCHEDULE EVERY 1 DAY STARTS '2030-01-02 03:04:05' DISABLE DO DELETE FROM child WHERE id < 0;
ALTER TABLE ` + "`odd-na``me`" + ` RENAME COLUMN x TO y;
`
	if out, err := clientSQL(bg, "USE "+from+";\n"+made); err != nil {
		t.Fatal(out, err)
	}
	// A damaged table is left out, and named.
	if out, err := clientSQL(bg, "USE "+from+"; CREATE TABLE a_bad (x INT) ENGINE=MyISAM; INSERT INTO a_bad VALUES (1); FLUSH TABLES; SELECT @@datadir;"); err != nil {
		t.Fatal(out, err)
	} else if err := os.WriteFile(filepath.Join(strings.Fields(out)[1], from, "a_bad.MYI"), []byte("no index"), 0o600); err != nil {
		t.Fatal(err)
	}
	user, password, err := s.CreateTemporaryUser(bg, []string{from}, time.Now().Add(time.Hour).Truncate(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	r := dumpTo(dir, dump.Request{Database: from, User: user, Password: password})
	// Nor does a view that no longer works stop the rest.
	err = s.Dump(bg, r)
	var partial *dump.PartialError
	if !errors.As(err, &partial) || !strings.Contains(partial.Missing, "a_bad") {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, from+DataSuffix)) //nolint:gosec // a test's
	for _, no := range []string{"DEFINER", "TRIGGER", "a_view", "broken", "FUNCTION", "EVENT", password} {
		if strings.Contains(string(data), no) {
			t.Errorf("the data has %s:\n%s", no, data)
		}
	}
	if !strings.HasSuffix(strings.TrimSpace(string(data)), "-- Dump completed") {
		t.Errorf("the data ends with %q", string(data[max(0, len(data)-100):]))
	}
	b, _ := os.ReadFile(filepath.Join(dir, from+DefinitionsSuffix)) //nolint:gosec // a test's
	var defs Definitions
	if err := json.Unmarshal(b, &defs); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, d := range defs.Definitions {
		names = append(names, d.Kind+" "+d.Name)
		if strings.Contains(d.Statement, "DEFINER=") || d.Kind != "VIEW" && d.Settings["sql_mode"] == "" {
			t.Errorf("definition %+v", d)
		}
	}
	list := strings.Join(names, ", ")
	for _, want := range []string{"VIEW a_view", "FUNCTION many", "TRIGGER t1, TRIGGER t2", "EVENT ee"} {
		if !strings.Contains(list, want) {
			t.Errorf("no %s in %s", want, list)
		}
	}
	if defs.Format != definitionsFormat || defs.Database != from || defs.Charset != "utf8mb4" || defs.Collation == "" {
		t.Errorf("definitions %+v", defs)
	}
	t.Logf("%s; %v", list, partial)

	// Loaded by the owner of another database, it is the same.
	s.owners.Lock()
	err = s.asOwner(bg, to, string(data))
	s.owners.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	const all = "SELECT id, v, HEX(b) AS b, f, at, twice FROM parent; SELECT * FROM child; SELECT NEXTVAL(counter) > 5 AS n; SELECT AUTO_INCREMENT FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'child';"
	a, errA := clientSQL(bg, "USE "+from+"; "+all)
	c, errC := clientSQL(bg, "USE "+to+"; "+all)
	if errA != nil || errC != nil || a != c || !strings.Contains(a, "00FF271A5C0A") {
		t.Errorf("before\n%s%v\nafter\n%s%v", a, errA, c, errC)
	}

	// The user goes at once, and with a wrong password nothing is dumped.
	if err := s.DropTemporaryUser(bg, user); err != nil {
		t.Fatal(err)
	}
	if err := s.Dump(bg, r); err == nil || !strings.Contains(err.Error(), "Access denied") {
		t.Errorf("after the user: %v", err)
	}
}
