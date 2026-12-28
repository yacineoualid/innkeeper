// SPDX-License-Identifier: AGPL-3.0-only

package sqldump

import (
	"bytes"
	"math/rand/v2"
	"os"
	"strings"
	"testing"
	"testing/iotest"
)

func change(t *testing.T, in string) (string, Report) {
	t.Helper()
	var out bytes.Buffer
	r, err := Change(strings.NewReader(in), &out)
	if err != nil {
		t.Fatal(err)
	}
	return out.String(), r
}

// TestMySQL8 changes a dump as MySQL 8 writes it.
func TestMySQL8(t *testing.T) {
	b, err := os.ReadFile("testdata/mysql8.sql")
	if err != nil {
		t.Fatal(err)
	}
	in := string(b)
	out, r := change(t, in)
	if want := (Report{Tables: 1, Definers: 4, Collations: 7, Dropped: 6}); r != want {
		t.Errorf("report %+v, not %+v", r, want)
	}
	if strings.Count(out, "\n") != strings.Count(in, "\n") {
		t.Errorf("%d lines became %d", strings.Count(in, "\n"), strings.Count(out, "\n"))
	}
	for _, bad := range []string{"GTID_PURGED=", "SQL_LOG_BIN=", "TEMP_LOG_BIN", "CREATE DATABASE", "\nUSE ", "anna_app", "CURRENT_USER"} {
		if strings.Contains(out, bad) {
			t.Errorf("%q is still there", bad)
		}
	}
	for _, want := range []string{
		"'it''s; COLLATE utf8mb4_0900_ai_ci','a\\'b\\\\'", // rows stay as they are
		"(2,'CREATE DEFINER=`root`@`localhost` VIEW','-- no comment\\n/* nor this */ # nor this',NULL",
		"(3,'USE `x`;','\\\\',NULL",
		"COLLATE utf8mb4_uca1400_nopad_as_cs NOT NULL", "`note` text COLLATE utf8mb4_uca1400_nopad_ai_ci,",
		"COLLATE=utf8mb4_uca1400_nopad_ai_ci /*!80016",
		"/*!50003 CREATE*/ /*!50017 */ /*!50003 TRIGGER `stamp`", "IF NEW.definer = 'x;y' THEN", "END */;;\nDELIMITER ;\n",
		"CREATE  PROCEDURE `clean`(IN days INT)\n    SQL SECURITY DEFINER\n", "WHERE definer = CONCAT(days, '') COLLATE utf8mb4_uca1400_nopad_ai_ci;",
		"CREATE  FUNCTION `one`()", "/*!50013  SQL SECURITY DEFINER */", "collate utf8mb4_uca1400_nopad_ai_ci) AS `n`",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	again, r := change(t, out)
	if again != out || r.Definers+r.Collations+r.Dropped != 0 {
		t.Errorf("changed again: %+v", r)
	}

	// However it arrives.
	var slow bytes.Buffer
	if _, err := Change(iotest.OneByteReader(strings.NewReader(in)), &slow); err != nil || slow.String() != out {
		t.Errorf("a byte at a time it is another: %v", err)
	}
}

// TestEnds says of a dump whether its end is there.
func TestEnds(t *testing.T) {
	const head, foot = "-- MariaDB dump 10.19\nCREATE TABLE a (b int);\n", "-- Dump completed\n"
	for in, cut := range map[string]bool{
		head + foot: false, head: true, "CREATE TABLE a (b int);\n": false, "": false,
		head + "INSERT INTO a VALUES ('\n-- Dump completed\n": true,
	} {
		if out, r := change(t, in); r.Cut != cut || out != in {
			t.Errorf("%q: cut %v, %q", in, r.Cut, out)
		}
	}
}

func TestStatements(t *testing.T) {
	for in, want := range map[string]string{
		"use other;select 1;": "select 1;",
		"Use":                 "Use",
		"USER;":               "USER;",
		"create definer=root@localhost view v as select 1;": "create  view v as select 1;",
		"create definer = 'a b'@\"h;\" view v as select 1;": "create  view v as select 1;",
		"create table definer (definer int);":               "create table definer (definer int);",
		"create definer":                                    "create definer",
		"create definer=`a":                                 "create ",
		"alter definer=`a`@`b` view v as select 1;":         "alter definer=`a`@`b` view v as select 1;",
		"set sql_log_bin=0;x;":                              "x;",
		"set global gtid_purged='a;b';x;":                   "x;",
		"select 1--1;":                                      "select 1--1;",
		"select 1 -- it's\n;use x;":                         "select 1 -- it's\n;",
		"/* use x; */ use y;":                               "/* use x; */ ",
		"delimiter //\nuse a;b//\ncreate x;y//\n":           "delimiter //\n\ncreate x;y//\n",
		"/*!80000 use x */;y;":                              "y;",
		"/*M!100100 set x=utf8mb4_0900_bin */;":             "/*M!100100 set x=utf8mb4_nopad_bin */;",
		"select 'utf8mb4_0900_bin', `utf8mb4_0900_bin`;":    "select 'utf8mb4_0900_bin', `utf8mb4_0900_bin`;",
		"x utf8mb4_ja_0900_as_cs_ks utf8mb4_sv_0900_as_cs utf8mb4_0900_as_ci utf8mb4_0900_xx utf8_0900_bin;": "x utf8mb4_uca1400_nopad_as_cs utf8mb4_uca1400_nopad_as_cs utf8mb4_uca1400_nopad_as_ci utf8mb4_0900_xx utf8_0900_bin;",
		strings.Repeat("é", 400) + ";": strings.Repeat("é", 400) + ";",
	} {
		if out, _ := change(t, in); out != want {
			t.Errorf("%q became %q, not %q", in, out, want)
		}
	}
	if _, err := Change(strings.NewReader("DELIMITER "+strings.Repeat("x", 5000)), &bytes.Buffer{}); err == nil {
		t.Error("an endless line was taken")
	}
}

// TestStrings leaves whatever is in rows as it is.
func TestStrings(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	parts := []string{"'", "''", "\\'", "\\\\", ";", "\n", "/*", "*/", "/*!", "-- ", "#", "`", "\"", "DEFINER=a", " utf8mb4_0900_bin", "USE x;", "é", "\x00", "DELIMITER ;;\n", ","}
	for range 3000 {
		var s strings.Builder
		for range r.IntN(12) {
			s.WriteString(parts[r.IntN(len(parts))])
		}
		esc := strings.NewReplacer("\\", "\\\\", "'", "\\'").Replace(s.String())
		in := "INSERT INTO `a` VALUES (1,'" + esc + "',NULL),(2,'" + esc + "',-1);\nuse x;\ny;"
		if out, _ := change(t, in); out != strings.Replace(in, "use x;\ny;", "\ny;", 1) && !strings.Contains(esc, "use x;") {
			t.Fatalf("%q became %q", in, out)
		}
	}
}

func FuzzChange(f *testing.F) {
	b, err := os.ReadFile("testdata/mysql8.sql")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(string(b))
	f.Add("create definer=`a`@`b` view")
	f.Fuzz(func(t *testing.T, in string) {
		var out bytes.Buffer
		if _, err := Change(strings.NewReader(in), &out); err == nil && strings.Count(out.String(), "\n") > strings.Count(in, "\n") {
			t.Errorf("more lines than before")
		}
	})
}

func BenchmarkChange(b *testing.B) {
	in := []byte(strings.Repeat("INSERT INTO `a` VALUES (1,'"+strings.Repeat("some text with \\'quotes\\' ", 40)+"',NULL);\n", 1000))
	b.SetBytes(int64(len(in)))
	for b.Loop() {
		if _, err := Change(bytes.NewReader(in), &bytes.Buffer{}); err != nil {
			b.Fatal(err)
		}
	}
}
