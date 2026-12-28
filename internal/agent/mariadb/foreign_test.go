// SPDX-License-Identifier: AGPL-3.0-only

package mariadb

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestWithoutData(t *testing.T) {
	for in, want := range map[string]string{
		"ERROR 1062 (23000) at line 4: Duplicate entry 'bob@example.com' for key 'PRIMARY'":                       "Error 1062 at line 4: Duplicate entry '…'",
		"ERROR 1366 (22007) at line 4: Incorrect integer value: 'it's \\xE2' for column `a`.`b`.`c` at row 1":     "Error 1366 at line 4: Incorrect integer value: '…' for column `a`.`b`.`c` at row 1",
		"ERROR 1273 (HY000) at line 25: Unknown collation: 'utf8mb4_x'":                                           "Error 1273 at line 25: Unknown collation: 'utf8mb4_x'",
		"ERROR 1064 (42000) at line 6: You have an error in your SQL syntax; use near 'selec 'x' from' at line 1": "Error 1064 at line 6: You have an error in your SQL syntax; use",
		"insert into a values ('x')":              "MariaDB's client did not take something, and said no number of an error",
		`ERROR at line 26: Unknown command '\!'.`: "Error at line 26: a command for the client, and not for the database",
	} {
		if got, _ := withoutData(in); got != want {
			t.Errorf("%q became %q", in, got)
		}
	}
}

// TestLiveForeign loads a dump of MySQL 8 into the MariaDB on this machine, when
// INNKEEPER_TEST_MARIADB is set.
func TestLiveForeign(t *testing.T) {
	if os.Getenv("INNKEEPER_TEST_MARIADB") == "" {
		t.Skip("INNKEEPER_TEST_MARIADB is not set")
	}
	s := &Server{Root: "/", OS: noble}
	dbs := []string{"iktalice_shop", "iktalice_other"}
	cleanup := func() {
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
	f, err := os.Open("../../migrate/sqldump/testdata/mysql8.sql")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	got, err := s.LoadForeign(bg, dbs[0], f, nil)
	if err != nil || got.Failed != 0 || got.Tables != 1 || got.Expected != 1 || got.Cut {
		t.Fatalf("%+v, %v", got, err)
	}
	const look = `SELECT CONCAT_WS('|', id, definer, note, extra, total) AS r FROM iktalice_shop.orders; SELECT COUNT(*) FROM iktalice_shop.paid;
SELECT CONCAT_WS(' ', 'trigger', TRIGGER_NAME, DEFINER) FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA = 'iktalice_shop';
SELECT CONCAT_WS(' ', ROUTINE_TYPE, ROUTINE_NAME, DEFINER) FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA = 'iktalice_shop';`
	rows, err := clientSQL(bg, look)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`1|it's; COLLATE utf8mb4_0900_ai_ci|a'b\\|{"a": "x;y"}|1.50`, "3|USE `x`;|\\\\|0.00", "\n1\n",
		"trigger stamp ik_own_iktalice_shop@localhost", "PROCEDURE clean ik_own_iktalice_shop@localhost", "FUNCTION one ik_own_iktalice_shop@localhost",
	} {
		if !strings.Contains(rows, want) {
			t.Errorf("no %q in\n%s", want, rows)
		}
	}

	// What is hostile, or broken, or too large for MariaDB's usual limit.
	if err := s.Reset(bg, dbs[0]); err != nil {
		t.Fatal(err)
	}
	big := strings.Repeat("a", 20<<20)
	hostile := "-- MySQL dump 10.13\n\\! touch /tmp/ikt-ran\n;\nCREATE TABLE a (b LONGTEXT, c INT UNIQUE);\n" +
		"INSERT INTO a VALUES ('" + big + "',1);\nINSERT INTO a VALUES ('bob@example.com',1);\n" +
		"CREATE TABLE iktalice_other.x (y INT);\nSELECT * FROM mysql.global_priv;\nCREATE USER x@y;\nSET GLOBAL general_log = 1;\n" +
		"CREATE DEFINER=root@localhost PROCEDURE p() SQL SECURITY DEFINER SELECT * FROM mysql.global_priv;\nCALL p();\n" +
		"SELECT 'x' INTO OUTFILE '/tmp/ikt-ran';\nLOAD DATA LOCAL INFILE '/etc/passwd' INTO TABLE a;\nCREATE TABLE z (b INT);\n"
	got, err = s.LoadForeign(bg, dbs[0], strings.NewReader(hostile), nil)
	if err != nil || got.Tables != 2 || got.Expected != 3 || !got.Cut {
		t.Errorf("tables %d of %d, cut %v, %v", got.Tables, got.Expected, got.Cut, err)
	}
	if got.Failed < 8 || !slices.Contains(got.Errors, "Error 1062 at line 6: Duplicate entry '…'") {
		t.Errorf("%d failed: %q", got.Failed, got.Errors)
	}
	for _, e := range got.Errors {
		if strings.Contains(e, "bob") {
			t.Errorf("a customer's data is in %q", e)
		}
	}
	if _, err := os.Stat("/tmp/ikt-ran"); err == nil {
		t.Error("a dump ran a program, or wrote a file")
	}
	if rows, err := clientSQL(bg, "SELECT LENGTH(b) AS n FROM iktalice_shop.a; SELECT @@GLOBAL.max_allowed_packet AS m, @@GLOBAL.general_log AS g;"); err != nil || rows != "n\n20971520\nm\tg\n16777216\t0\n" {
		t.Errorf("rows %q, %v", rows, err)
	}
	if rows, err := s.query(bg, "SELECT JSON_VALUE(Priv, '$.account_locked') AS l FROM mysql.global_priv WHERE User = 'ik_own_iktalice_shop';\n"); err != nil || len(rows) != 1 || rows[0]["l"] != "1" && rows[0]["l"] != "true" {
		t.Errorf("the owner is not locked: %v, %v", rows, err)
	}
}
