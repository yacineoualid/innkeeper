// SPDX-License-Identifier: AGPL-3.0-only

package mariadb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/agent/dump"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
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
// TestTablesIn: what could not be read is named, without the whole statement.
func TestTablesIn(t *testing.T) {
	locked := "`ID`, `post_author` FROM `wp_posts`': Lock wait timeout exceeded; try restarting transaction (1205) " +
		"mariadb-dump: Got error: 1205: \"Lock wait timeout exceeded; try restarting transaction\" when retrieving data from server"
	if lost.MatchString(locked) {
		t.Error("a locked table is taken for a lost connection")
	}
	for said, want := range map[string]string{
		locked: "table wp_posts: somebody kept it locked for more than 5 minutes",
		"mariadb-dump: Couldn't execute 'show create table `a`': Incorrect file format 'a' (130) mariadb-dump: Couldn't execute 'show create table `b``c`': Table is marked as crashed (1194)": "table a: Incorrect file format 'a'; table b`c: Table is marked as crashed",
		"something else": "something else",
	} {
		if got := tablesIn(said); got != want {
			t.Errorf("%q becomes %q", said, got)
		}
	}
}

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
CREATE VIEW a_first AS SELECT v FROM parent;
CREATE VIEW a_view2 AS SELECT v FROM a_view;
CREATE OR REPLACE VIEW a_first AS SELECT v FROM a_view2;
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

	// Put into another database, it is the same. Its views show that one's
	// tables, and one that needs another comes after it.
	load := dump.LoadRequest{Database: to, Open: func(suffix string) (*os.File, error) { return os.Open(filepath.Join(dir, from+suffix)) }} //nolint:gosec // a test's
	if err := s.Load(bg, load); !errors.As(err, &partial) || !strings.Contains(partial.Missing, "view broken") || strings.Contains(partial.Missing, ";") {
		t.Fatalf("what could not be loaded: %v", err)
	}
	if out, err := clientSQL(bg, "INSERT INTO "+to+".parent (id, v) VALUES (9, 'only here'); SELECT COUNT(*) AS n FROM "+to+".a_view2 WHERE v = 'only here'; SELECT "+to+".many() AS m;"); err != nil || out != "n\n1\nm\n4\n" {
		t.Errorf("the views and functions of the copy: %q, %v", out, err)
	}
	if out, err := clientSQL(bg, "DELETE FROM "+to+".parent WHERE id = 9; SELECT DISTINCT DEFINER FROM information_schema.VIEWS WHERE TABLE_SCHEMA = '"+to+"';"); err != nil || out != "DEFINER\nik_own_iktalice_copy@localhost\n" {
		t.Errorf("definers: %q, %v", out, err)
	}
	const all = "SELECT id, v, HEX(b) AS b, f, at, twice FROM parent; SELECT * FROM child; SELECT NEXTVAL(counter) > 5 AS n; SELECT AUTO_INCREMENT FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'child';"
	a, errA := clientSQL(bg, "USE "+from+"; "+all)
	c, errC := clientSQL(bg, "USE "+to+"; "+all)
	if errA != nil || errC != nil || a != c || !strings.Contains(a, "00FF271A5C0A") {
		t.Errorf("before\n%s%v\nafter\n%s%v", a, errA, c, errC)
	}

	// As SQL, the client loads it too: all but the view that does not work.
	var script bytes.Buffer
	if err := s.Script(bg, dump.ScriptRequest{Database: from, Copy: func(_ context.Context, suffix string, w io.Writer) error {
		b, err := os.ReadFile(filepath.Join(dir, from+suffix)) //nolint:gosec // a test's
		_, _ = w.Write(b)
		return err
	}}, &script); err != nil {
		t.Fatal(err)
	}
	if err := s.Reset(bg, to); err != nil {
		t.Fatal(err)
	}
	client := exec.CommandContext(bg, "mariadb", to)
	client.Stdin = &script
	if out, err := client.CombinedOutput(); err == nil || strings.Count(string(out), "ERROR") != 1 || !strings.Contains(string(out), "`x`") && !strings.Contains(string(out), "'x'") {
		t.Errorf("loaded: %s, %v", out, err)
	}
	if c, err := clientSQL(bg, "USE "+to+"; "+all); err != nil || a != c {
		t.Errorf("before\n%s\nfrom SQL\n%s%v", a, c, err)
	}
	if out, err := clientSQL(bg, "INSERT INTO "+to+".parent (id, v) VALUES (9, 'only here'); SELECT COUNT(*) AS n FROM "+to+".a_first WHERE v = 'only here'; SELECT "+to+".many() AS m; SELECT COUNT(*) AS t FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA = '"+to+"'; SELECT COUNT(*) AS e FROM information_schema.EVENTS WHERE EVENT_SCHEMA = '"+to+"';"); err != nil || out != "n\n1\nm\n4\nt\n2\ne\n1\n" {
		t.Errorf("what the SQL made: %q, %v", out, err)
	}

	// Emptied, a database has nobody but its owner, and sessions in it end.
	verifier, _ := database.Verifier(database.MariaDB, "secret")
	app := database.User{Name: "iktalice_app", Verifier: verifier, ConnectionLimit: 20, Grants: map[string]string{to: "all"}}
	if err := s.ApplyUser(bg, app); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.DropUser(bg, "iktalice_app") })
	session := exec.CommandContext(bg, "mariadb", "--unbuffered", "--skip-column-names", "-u", "iktalice_app", "-psecret", to, "-e", "SELECT 'in'; DO SLEEP(20); SELECT 'still in'")
	printed, _ := session.StdoutPipe()
	if err := session.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := printed.Read(make([]byte, 3)); err != nil {
		t.Fatal(err)
	}
	if err := s.Reset(bg, to); err != nil {
		t.Fatal(err)
	}
	if rest, _ := io.ReadAll(printed); session.Wait() == nil || len(rest) != 0 {
		t.Errorf("a session went on: %q", rest)
	}
	if out, err := exec.CommandContext(bg, "mariadb", "-u", "iktalice_app", "-psecret", to, "-e", "SELECT 1").CombinedOutput(); err == nil || !strings.Contains(string(out), "Access denied") {
		t.Errorf("a user of an emptied database: %s, %v", out, err)
	}
	// What a hostile file asks for besides is refused: other databases, users,
	// files, and programs.
	for _, evil := range []string{
		"USE " + from + ";\nDROP TABLE parent;", "CREATE USER iktevil;", "GRANT ALL ON *.* TO iktalice_app@localhost;", "SELECT 1 INTO OUTFILE '/tmp/ikt-evil';",
		"SET GLOBAL general_log = 1;", "\\! touch /tmp/ikt-evil", "SET ROLE 'root';", "DROP DATABASE mysql;",
	} {
		files := t.TempDir()
		_ = os.WriteFile(filepath.Join(files, "x"+DataSuffix), []byte("CREATE TABLE IF NOT EXISTS a (x INT);\n"+evil+"\n"), 0o600)
		_ = os.WriteFile(filepath.Join(files, "x"+DefinitionsSuffix), []byte(`{"format":1,"charset":"x; DROP","definitions":[]}`), 0o600)
		if err := s.Load(bg, dump.LoadRequest{Database: to, Open: func(suffix string) (*os.File, error) { return os.Open(filepath.Join(files, "x"+suffix)) }}); err == nil { //nolint:gosec // a test's
			t.Errorf("%s: it was done", evil)
		}
	}
	if _, err := os.Stat("/tmp/ikt-evil"); err == nil {
		t.Error("a hostile file wrote a file")
	}
	if rows, err := s.query(bg, "SELECT JSON_VALUE(Priv, '$.account_locked') AS locked, JSON_VALUE(Priv, '$.plugin') AS plugin FROM mysql.global_priv WHERE User = 'ik_own_iktalice_copy';"); err != nil || len(rows) != 1 || rows[0]["locked"] == "0" || rows[0]["plugin"] != "unix_socket" {
		t.Errorf("the owner afterwards: %v, %v", rows, err)
	}
	// ApplyUser lets the users in again.
	if err := s.ApplyUser(bg, app); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.CommandContext(bg, "mariadb", "-u", "iktalice_app", "-psecret", to, "-e", "SELECT 1").CombinedOutput(); err != nil {
		t.Errorf("the user afterwards: %s, %v", out, err)
	}

	// The user goes at once, and with a wrong password nothing is dumped.
	if err := s.DropTemporaryUser(bg, user); err != nil {
		t.Fatal(err)
	}
	if err := s.Dump(bg, r); err == nil || !strings.Contains(err.Error(), "Access denied") {
		t.Errorf("after the user: %v", err)
	}
}
