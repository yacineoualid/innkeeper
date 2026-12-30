// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// odd tries what a real database may have in it, or may do, while it is
// followed: each case in servers of its own.
func odd(ctx context.Context, e engine, dir string, port int) error {
	type try struct {
		what   string
		before []string // on the old server, before the move
		during string   // again and again, from before the first copy until the pause
		middle []string // once, after the first copy
		tables []string // what is compared
	}
	var tries []try
	if e.name() == "MariaDB" {
		tries = []try{
			{"tables of the old kind (MyISAM), written to all the time", []string{
				"CREATE TABLE old (id int NOT NULL AUTO_INCREMENT PRIMARY KEY, what text) ENGINE=MyISAM", "CREATE TABLE old_no_key (what text) ENGINE=MyISAM",
				"INSERT INTO old (what) SELECT content FROM posts", "INSERT INTO old_no_key SELECT content FROM posts",
			}, "INSERT INTO old (what) VALUES ('one'); INSERT INTO old_no_key VALUES ('one')", nil, []string{"old", "old_no_key"}},
			{"tables that change their form after the first copy", nil, "", []string{
				"ALTER TABLE options ADD COLUMN note varchar(10) NOT NULL DEFAULT 'x'", "CREATE TABLE made (id int PRIMARY KEY, what text)", "INSERT INTO made VALUES (1, 'a')", "UPDATE options SET note = 'y' LIMIT 10",
			}, []string{"options", "made"}},
			{"a trigger, a routine and a view", []string{
				"CREATE TABLE seen (what varchar(191))", "CREATE TRIGGER t AFTER INSERT ON visits FOR EACH ROW INSERT INTO seen VALUES (NEW.what)", "CREATE VIEW v AS SELECT count(*) AS n FROM visits",
				"CREATE PROCEDURE p() INSERT INTO seen VALUES ('p')",
			}, "INSERT INTO visits (what) VALUES ('one'); CALL p()", nil, []string{"visits", "seen"}},
		}
	} else {
		tries = []try{
			{"a table without a key, as it is", []string{"CREATE TABLE plain (what text)", "INSERT INTO plain SELECT title FROM posts"}, "", []string{"UPDATE plain SET what = 'x' WHERE what LIKE 'a%'"}, []string{"plain"}},
			{"the same, with REPLICA IDENTITY FULL", []string{"CREATE TABLE plain (what text)", "INSERT INTO plain SELECT title FROM posts", "ALTER TABLE plain REPLICA IDENTITY FULL"}, "", []string{"UPDATE plain SET what = 'x' WHERE what LIKE 'a%'"}, []string{"plain"}},
			{"tables that change their form after the first copy", nil, "", []string{"ALTER TABLE options ADD COLUMN note text", "UPDATE options SET note = 'y' WHERE id < 10"}, []string{"options"}},
			{"a new table after the first copy", nil, "", []string{"CREATE TABLE made (id int PRIMARY KEY)", "INSERT INTO made VALUES (1)"}, []string{"made"}},
			{"large objects", []string{"SELECT lo_from_bytea(0, 'abc')"}, "", nil, []string{"pg_largeobject"}},
			{"a trigger and a view", []string{
				"CREATE TABLE seen (what text)", "ALTER TABLE seen REPLICA IDENTITY FULL",
				"CREATE FUNCTION f() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN INSERT INTO seen VALUES (NEW.what); RETURN NEW; END'", "CREATE TRIGGER t AFTER INSERT ON visits FOR EACH ROW EXECUTE FUNCTION f()",
				"CREATE VIEW v AS SELECT count(*) AS n FROM visits",
			}, "INSERT INTO visits (what) VALUES ('one')", nil, []string{"visits", "seen"}},
		}
	}
	for i, t := range tries {
		err := func() error {
			ctx, stop := context.WithTimeout(ctx, 60*time.Second)
			defer stop()
			w, done, err := pair(ctx, e, fmt.Sprintf("%s/%d", dir, i), port, true, time.Millisecond, 0)
			defer done()
			if err != nil {
				return err
			}
			if err := fill(ctx, e, w.a, 5); err != nil {
				return err
			}
			for _, q := range t.before {
				if _, err := w.a.ExecContext(ctx, q); err != nil {
					return fmt.Errorf("%s: %w", q, err)
				}
			}
			var wrong []string
			enough, ended := make(chan struct{}), make(chan struct{})
			go func() {
				defer close(ended)
				for t.during != "" {
					select {
					case <-enough:
						return
					default:
					}
					time.Sleep(10 * time.Millisecond)
					if _, err := w.a.ExecContext(ctx, t.during); err != nil && len(wrong) == 0 {
						wrong = append(wrong, "the site gets: "+err.Error())
					}
				}
			}()
			if err := e.follow(ctx, w); err != nil {
				wrong = append(wrong, "to follow: "+err.Error())
			}
			for _, q := range t.middle {
				if _, err := w.a.ExecContext(ctx, q); err != nil {
					wrong = append(wrong, "the site gets: "+err.Error())
				}
			}
			close(enough)
			<-ended
			last, end := context.WithTimeout(ctx, 5*time.Second)
			defer end()
			if err := e.catchUp(last, w); err != nil {
				wrong = append(wrong, "to catch up: "+err.Error())
			}
			for _, table := range t.tables {
				x, errX := e.sum(ctx, w.aRoot, table)
				y, errY := e.sum(ctx, w.bRoot, table)
				if x != y || errX != nil || errY != nil {
					wrong = append(wrong, fmt.Sprintf("%s: %s there, %s here %v", table, x, y, errOf(errX, errY)))
				}
			}
			if strings.HasSuffix(t.what, "a view") {
				var x, y int
				if err := errors.Join(w.aRoot.QueryRowContext(ctx, "SELECT n FROM v").Scan(&x), w.bRoot.QueryRowContext(ctx, "SELECT n FROM v").Scan(&y)); err != nil || x != y {
					wrong = append(wrong, fmt.Sprintf("the view says %d there, %d here (%v)", x, y, err))
				}
			}
			if len(wrong) == 0 {
				fmt.Printf("%s | %s | all the same\n", e.name(), t.what)
			} else {
				fmt.Printf("%s | %s | NOT THE SAME\n    %s\n", e.name(), t.what, strings.Join(wrong, "\n    "))
			}
			return nil
		}()
		if err != nil {
			return err
		}
	}
	if m, ok := e.(maria); ok {
		return neighbour(ctx, m, dir, port)
	}
	return nil
}

func errOf(errs ...error) string {
	for _, err := range errs {
		if err != nil {
			return err.Error()
		}
	}
	return ""
}

// neighbour looks whether what another project writes goes to the new server.
func neighbour(ctx context.Context, m maria, dir string, port int) error {
	w, done, err := pair(ctx, m, dir+"/n", port, true, time.Millisecond, 0)
	defer done()
	if err != nil {
		return err
	}
	for _, q := range m.tables() {
		if _, err := w.a.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	if _, err := w.a.ExecContext(ctx, "CREATE DATABASE other; CREATE TABLE other.t (what text); INSERT INTO other.t VALUES ('of-the-neighbour'); INSERT INTO visits (what) VALUES ('of-this-shop')"); err != nil {
		return err
	}
	var file, pos string
	var a, b any
	if err := w.aRoot.QueryRowContext(ctx, "SHOW MASTER STATUS").Scan(&file, &pos, &a, &b); err != nil {
		return err
	}
	args := m.client("mariadb-binlog", w.aPort, "--read-from-remote-server", "--database="+shop, "--verbose", "--stop-position="+pos, file)
	out, err := exec.CommandContext(ctx, args[0], args[1:]...).Output() //nolint:gosec // the spike's own
	if err != nil {
		return err
	}
	fmt.Printf("%s | a neighbour's change, with the old server picking out | this shop's is there: %v, the neighbour's: %v\n", m.name(), bytes.Contains(out, []byte("of-this-shop")), bytes.Contains(out, []byte("of-the-neighbour")))
	return nil
}
