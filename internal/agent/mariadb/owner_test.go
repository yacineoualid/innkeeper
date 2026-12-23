// SPDX-License-Identifier: AGPL-3.0-only

package mariadb

import (
	"context"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/hosting/database"
)

func TestWithoutDefiner(t *testing.T) {
	for in, want := range map[string]string{
		"CREATE ALGORITHM=UNDEFINED DEFINER=`ik_tmp_1`@`localhost` SQL SECURITY DEFINER VIEW `v` AS select 'DEFINER=`a`@`b` '": "CREATE OR REPLACE ALGORITHM=UNDEFINED SQL SECURITY DEFINER VIEW `v` AS select 'DEFINER=`a`@`b` '",
		"CREATE DEFINER=`a``@``b`@`localhost` PROCEDURE `p`()\nSELECT 1":                                                       "CREATE OR REPLACE PROCEDURE `p`()\nSELECT 1",
		"CREATE OR REPLACE DEFINER=`a`@`%` TRIGGER t BEFORE INSERT ON x FOR EACH ROW SET NEW.a = 1":                            "CREATE OR REPLACE TRIGGER t BEFORE INSERT ON x FOR EACH ROW SET NEW.a = 1",
		"CREATE DEFINER=\"a\"\"\"@\"localhost\" FUNCTION \"f\"() RETURNS int(11)\nRETURN 1":                                    "CREATE OR REPLACE FUNCTION \"f\"() RETURNS int(11)\nRETURN 1",
	} {
		if got, err := withoutDefiner(in); err != nil || got != want {
			t.Errorf("%s:\n%s, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "DROP DATABASE x", "CREATE VIEW v AS select 1", "CREATE DEFINER=root@localhost VIEW v AS select 1"} {
		if got, err := withoutDefiner(in); err == nil {
			t.Errorf("%q passed: %s", in, got)
		}
	}
}

func TestPrintedValues(t *testing.T) {
	s := &Server{SQL: func(context.Context, string) (string, error) {
		return "a\tb\nalice\\\\_shop\tone\\ntwo\\tthree\\\\n\n", nil
	}}
	rows, err := s.query(bg, "SELECT")
	if err != nil || len(rows) != 1 || rows[0]["a"] != `alice\_shop` || rows[0]["b"] != "one\ntwo\tthree\\n" {
		t.Errorf("rows %q, %v", rows, err)
	}
}

// TestOwnerIsLockedAgain checks that an owner cannot sign in after the agent
// worked as it, even when that failed or was cut short.
func TestOwnerIsLockedAgain(t *testing.T) {
	var scripts []string
	ctx, cancel := context.WithCancel(bg)
	s := &Server{
		SQL: func(ctx context.Context, script string) (string, error) {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			scripts = append(scripts, script)
			return "", nil
		},
		UserSQL: func(_ context.Context, u UserScript) error {
			if script, _ := io.ReadAll(u.Script); u.User != "ik_own_alice_shop" || len(u.Password) < 20 || u.Database != "alice_shop" || string(script) != "SELECT 1;" {
				t.Errorf("as %q in %q: %q", u.User, u.Database, script)
			}
			cancel()
			return context.Canceled
		},
	}
	if err := s.asOwner(ctx, "alice_shop", "SELECT 1;"); err == nil {
		t.Error("no error")
	}
	if len(scripts) != 2 || !strings.HasSuffix(scripts[0], " ACCOUNT UNLOCK;\n") ||
		scripts[1] != "ALTER USER 'ik_own_alice_shop'@'localhost' IDENTIFIED VIA unix_socket ACCOUNT LOCK;\n" {
		t.Errorf("scripts %q", scripts)
	}
}

// TestLiveOwners runs against the MariaDB on this machine when
// INNKEEPER_TEST_MARIADB is set: what is made in a database tool keeps
// working once the tool's user is gone.
func TestLiveOwners(t *testing.T) {
	if os.Getenv("INNKEEPER_TEST_MARIADB") == "" {
		t.Skip("INNKEEPER_TEST_MARIADB is not set")
	}
	s := &Server{Root: "/", OS: noble}
	dbs := []string{"iktalice_shop", "iktalice_logs"}
	cleanup := func() {
		_, _ = s.DropExpiredTemporaryUsers(bg, time.Now().Add(2*time.Hour))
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
	expires := time.Now().Add(time.Hour).Truncate(time.Second)
	name, password, err := s.CreateTemporaryUser(bg, dbs, expires)
	if err != nil {
		t.Fatal(err)
	}
	const made = `CREATE TABLE it (id INT AUTO_INCREMENT PRIMARY KEY, v VARCHAR(80));
INSERT INTO it (v) VALUES ('one');
CREATE VIEW vv AS SELECT v, 'DEFINER=` + "`a`@`b`" + ` \\ "x"' AS lit FROM it;
CREATE SQL SECURITY INVOKER VIEW ` + "`odd\nna``\tme`" + ` AS SELECT v FROM vv;
CREATE FUNCTION many() RETURNS INT READS SQL DATA RETURN (SELECT COUNT(*) FROM it);
CREATE TRIGGER t1 BEFORE INSERT ON it FOR EACH ROW SET NEW.v = CONCAT(NEW.v, '-1');
CREATE TRIGGER t2 BEFORE INSERT ON it FOR EACH ROW SET NEW.v = CONCAT(NEW.v, '-2');
CREATE EVENT ee ON SCHEDULE EVERY 1 DAY STARTS '2030-01-02 03:04:05' DISABLE COMMENT 'a; b' DO DELETE FROM it WHERE id < 0;
SET sql_mode = 'ANSI_QUOTES,PIPES_AS_CONCAT';
DELIMITER //
CREATE PROCEDURE loopy(IN n INT) COMMENT 'a; b'
BEGIN
  -- a comment that stays
  DECLARE i INT DEFAULT 0;
  WHILE i < n DO INSERT INTO "it" (v) VALUES ('l;' || i || '	é'); SET i = i + 1; END WHILE;
END//
`
	if err := clientUserSQL(bg, UserScript{User: name, Password: password, Database: "iktalice_shop", Script: strings.NewReader(made)}); err != nil {
		t.Fatal(err)
	}
	const all = `SELECT CONCAT_WS(' ', 'view', HEX(TABLE_NAME), DEFINER, SECURITY_TYPE, MD5(VIEW_DEFINITION)) AS d FROM information_schema.VIEWS WHERE TABLE_SCHEMA = 'iktalice_shop'
UNION ALL SELECT CONCAT_WS(' ', ROUTINE_TYPE, ROUTINE_NAME, DEFINER, SQL_MODE, ROUTINE_COMMENT, MD5(ROUTINE_DEFINITION)) FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA = 'iktalice_shop'
UNION ALL SELECT CONCAT_WS(' ', 'trigger', TRIGGER_NAME, DEFINER, ACTION_ORDER, SQL_MODE, MD5(ACTION_STATEMENT)) FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA = 'iktalice_shop'
UNION ALL SELECT CONCAT_WS(' ', 'event', EVENT_NAME, DEFINER, STARTS, STATUS, EVENT_COMMENT, MD5(EVENT_DEFINITION)) FROM information_schema.EVENTS WHERE EVENT_SCHEMA = 'iktalice_shop' ORDER BY d;`
	before, err := clientSQL(bg, all)
	if err != nil || strings.Count(before, name) != 7 {
		t.Fatalf("made %s, %v", before, err)
	}
	s.adopted = true // only the user's own databases
	if n, err := s.DropExpiredTemporaryUsers(bg, expires); err != nil || n != 1 {
		t.Fatalf("the user expired: %d, %v", n, err)
	}
	after, err := clientSQL(bg, all)
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.ReplaceAll(before, name, "ik_own_iktalice_shop"); after != want {
		t.Errorf("afterwards\n%s\nwant\n%s", after, want)
	}
	// All of it works, for a user of the project's.
	verifier, _ := database.Verifier(database.MariaDB, "secret")
	if err := s.ApplyUser(bg, database.User{Name: "iktalice_app", Verifier: verifier, ConnectionLimit: 20, Grants: map[string]string{"iktalice_shop": "read_write"}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.DropUser(bg, "iktalice_app") })
	out, err := exec.CommandContext(bg, "mariadb", "--batch", "--skip-column-names", "--default-character-set=utf8mb4", "-u", "iktalice_app", "-psecret", "iktalice_shop", "-e",
		"CALL loopy(2); SELECT many(), (SELECT COUNT(*) FROM vv), (SELECT COUNT(*) FROM `odd\nna``\tme`), (SELECT v FROM it ORDER BY id DESC LIMIT 1);").CombinedOutput()
	if got := strings.TrimSpace(string(out)); err != nil || got != `3	3	3	l;1\té-1-2` {
		t.Errorf("used: %q, %v", got, err)
	}
	// Nobody signs in as the owner, and it has its own database only.
	for _, args := range [][]string{{}, {"-psecret"}, {"-h", "127.0.0.1", "--protocol=tcp"}} {
		if out, err := exec.CommandContext(bg, "mariadb", append([]string{"-u", "ik_own_iktalice_shop", "-e", "SELECT 1"}, args...)...).CombinedOutput(); err == nil {
			t.Errorf("the owner signed in with %q: %s", args, out)
		}
	}
	grants, err := s.query(bg, "SELECT Db, Grant_priv FROM mysql.db WHERE User = 'ik_own_iktalice_shop';")
	if err != nil || len(grants) != 1 || grants[0]["Db"] != `iktalice\_shop` || grants[0]["Grant_priv"] != "N" {
		t.Errorf("the owner's grants %v, %v", grants, err)
	}

	// Applying the database again changes nothing.
	var scripts []string
	s.SQL = func(ctx context.Context, script string) (string, error) {
		scripts = append(scripts, script)
		return clientSQL(ctx, script)
	}
	if err := s.ApplyDatabase(bg, "iktalice_shop"); err != nil || len(scripts) != 3 {
		t.Errorf("a second apply: %q, %v", scripts, err)
	}
	s.SQL = nil

	// What an earlier agent left behind is found at the first sweep, with an
	// owner that was left open.
	if _, err := clientSQL(bg, "CREATE DEFINER='ik_tmp_1700000000_0123456789abcdef'@'localhost' VIEW iktalice_shop.gone AS SELECT v FROM iktalice_shop.it; "+
		"ALTER USER 'ik_own_iktalice_shop'@'localhost' IDENTIFIED BY 'open' ACCOUNT UNLOCK;"); err != nil {
		t.Fatal(err)
	}
	s.adopted = false
	if _, err := s.DropExpiredTemporaryUsers(bg, time.Now()); err != nil {
		t.Fatal(err)
	}
	if out, err := clientSQL(bg, "SELECT COUNT(*) AS n FROM iktalice_shop.gone;"); err != nil || !strings.Contains(out, "\n3") {
		t.Errorf("an old view: %q, %v", out, err)
	}
	if left, err := s.temporaryDefinitions(bg, nil); err != nil || len(left) != 0 {
		t.Errorf("left %v, %v", left, err)
	}
	if err := s.ApplyDatabase(bg, "iktalice_shop"); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.CommandContext(bg, "mariadb", "-u", "ik_own_iktalice_shop", "-popen", "-e", "SELECT 1").CombinedOutput(); err == nil {
		t.Errorf("the owner stayed open: %s", out)
	}

	// A body that ends the statement runs as the owner, not as root.
	users := func() []string {
		rows, err := s.query(bg, "SELECT User FROM mysql.global_priv WHERE User LIKE 'ikt%' ORDER BY User;")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range rows {
			out = append(out, r["User"])
		}
		return slices.Compact(out)
	}
	was := users()
	err = s.asOwner(bg, "iktalice_shop", "SELECT 1;\nCREATE USER 'iktevil'@'localhost';\n")
	if err == nil || !slices.Equal(users(), was) {
		t.Errorf("the owner made a user: %v, %v", users(), err)
	}
	if err := clientUserSQL(bg, UserScript{User: "ik_own_iktalice_shop", Password: "x", Database: "iktalice_shop", Script: strings.NewReader("\\! touch /tmp/ikt-ran")}); err == nil {
		t.Error("the owner is open")
	}

	// Dropping the database takes its owner with it.
	if err := s.DropDatabase(bg, "iktalice_shop"); err != nil {
		t.Fatal(err)
	}
	if rows, err := s.query(bg, "SELECT User FROM mysql.global_priv WHERE User = 'ik_own_iktalice_shop';"); err != nil || len(rows) != 0 {
		t.Errorf("the owner stayed: %v, %v", rows, err)
	}
}
