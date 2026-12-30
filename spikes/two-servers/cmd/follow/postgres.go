// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // speaks to PostgreSQL
)

const programs = "/usr/lib/postgresql/16/bin/"

type postgres struct{}

func (postgres) name() string { return "PostgreSQL" }

func (postgres) tables() []string {
	return []string{
		"CREATE TABLE posts (id bigserial PRIMARY KEY, title varchar(191) NOT NULL, content text NOT NULL, status varchar(20) NOT NULL)",
		"CREATE INDEX posts_title ON posts (title)", "CREATE INDEX posts_status ON posts (status, id)",
		"CREATE TABLE postmeta (id bigserial PRIMARY KEY, post_id bigint NOT NULL, meta_key varchar(255), meta_value text)",
		"CREATE INDEX postmeta_post ON postmeta (post_id)", "CREATE INDEX postmeta_key ON postmeta (meta_key)",
		"CREATE TABLE options (id bigserial PRIMARY KEY, name varchar(191) NOT NULL UNIQUE, value text NOT NULL)",
		"CREATE TABLE sessions (id bigserial PRIMARY KEY, name varchar(191) NOT NULL UNIQUE, value text NOT NULL)",
		"CREATE TABLE visits (at timestamptz NOT NULL DEFAULT now(), what text NOT NULL)",
	}
}

func (postgres) insert(table, columns string, n, rows int) string {
	var b strings.Builder
	b.WriteString("INSERT INTO " + table + " (" + columns + ") VALUES ")
	for r := range rows {
		if r > 0 {
			b.WriteString(", ")
		}
		b.WriteByte('(')
		for c := range n {
			if c > 0 {
				b.WriteString(", ")
			}
			fmt.Fprintf(&b, "$%d", r*n+c+1)
		}
		b.WriteByte(')')
	}
	return b.String()
}

func (postgres) bind(q string) string {
	for i := 1; strings.Contains(q, "?"); i++ {
		q = strings.Replace(q, "?", fmt.Sprintf("$%d", i), 1)
	}
	return q
}

func (p postgres) insertPost(ctx context.Context, tx *sql.Tx, no string) (id int64, err error) {
	err = tx.QueryRowContext(ctx, p.insert("posts", "title, content, status", 3, 1)+" RETURNING id", no, text(300), "order").Scan(&id)
	return id, err
}

func (postgres) start(ctx context.Context, dir string, port, _ int, follow bool) (*server, error) {
	c, err := as("postgres")
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // a spike's folder
		return nil, err
	}
	if err := os.Chown(dir, int(c.Uid), int(c.Gid)); err != nil {
		return nil, err
	}
	data, secret := filepath.Join(dir, "data"), filepath.Join(dir, "password")
	if err := os.WriteFile(secret, []byte(password), 0o644); err != nil { //nolint:gosec // of a spike
		return nil, err
	}
	if err := run(ctx, c, nil, programs+"initdb", "-D", data, "-U", mover, "--pwfile="+secret, "-A", "scram-sha-256", "-E", "UTF8", "--locale=C.UTF-8"); err != nil {
		return nil, err
	}
	args := []string{"-D", data, "-p", fmt.Sprint(port), "-c", "listen_addresses=127.0.0.1", "-c", "unix_socket_directories=" + dir, "-c", "max_connections=500"}
	if follow {
		args = append(args, "-c", "wal_level=logical", "-c", "max_sync_workers_per_subscription=4", "-c", "max_logical_replication_workers=8", "-c", "max_worker_processes=16")
	}
	log, err := os.Create(filepath.Join(dir, "log")) //nolint:gosec // our own
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, programs+"postgres", args...) //nolint:gosec // the spike's own
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: c}
	cmd.Stderr, cmd.Stdout = log, log
	// It does not wait for those who are signed in.
	return &server{cmd, syscall.SIGINT}, cmd.Start()
}

func (postgres) dsn(port int, db string) string {
	if db == "" {
		db = "postgres"
	}
	return fmt.Sprintf("host=127.0.0.1 port=%d user=%s password=%s dbname=%s sslmode=disable", port, mover, password, db)
}

func (p postgres) open(port int, db string) (*sql.DB, error) { return sql.Open("pgx", p.dsn(port, db)) }

var secretEnv = []string{"PGPASSWORD=" + password}

// copyAll goes by way of files, so that some tables can go at once and the
// indexes are made after the rows.
func (postgres) copyAll(ctx context.Context, w *way, only []string) error {
	dir := filepath.Join(w.dir, "copy")
	defer func() { _ = os.RemoveAll(dir) }()
	conn := func(port int) []string {
		return []string{"-h", "127.0.0.1", "-p", fmt.Sprint(port), "-U", mover, "-d", shop}
	}
	dump := append(conn(w.aPort), "-Fd", "-j4", "-Z0", "-f", dir)
	restore := append(conn(w.bPort), "-Fd", "-j4", "--no-owner")
	if only != nil {
		dump, restore = append(dump, "--data-only"), append(restore, "--data-only")
		for _, t := range only {
			dump = append(dump, "-t", t)
		}
		if _, err := w.b.ExecContext(ctx, "TRUNCATE "+strings.Join(only, ", ")); err != nil {
			return err
		}
	}
	if err := run(ctx, nil, secretEnv, programs+"pg_dump", dump...); err != nil {
		return err
	}
	if err := run(ctx, nil, secretEnv, programs+"pg_restore", append(restore, dir)...); err != nil {
		return err
	}
	return counters(ctx, w)
}

// counters brings the sequences along: they are no part of what follows.
func counters(ctx context.Context, w *way) error {
	at, err := pairs(ctx, w.aRoot, "SELECT quote_ident(schemaname) || '.' || quote_ident(sequencename), last_value::text FROM pg_sequences WHERE last_value IS NOT NULL")
	if err != nil {
		return err
	}
	for s, v := range at {
		if _, err := w.b.ExecContext(ctx, "SELECT setval($1::regclass, $2::bigint)", s, v); err != nil {
			return err
		}
	}
	return nil
}

func (postgres) marks(ctx context.Context, d *sql.DB) (map[string]string, error) {
	return pairs(ctx, d, "SELECT relname, (n_tup_ins + n_tup_upd + n_tup_del)::text FROM pg_stat_user_tables")
}

func (p postgres) follow(ctx context.Context, w *way) error {
	for _, q := range []string{"ALTER TABLE visits REPLICA IDENTITY FULL", "CREATE PUBLICATION move FOR ALL TABLES"} {
		if _, err := w.aRoot.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	args := func(port int, more ...string) []string {
		return append([]string{"-h", "127.0.0.1", "-p", fmt.Sprint(port), "-U", mover, "-d", shop}, more...)
	}
	if err := pipe(ctx, secretEnv, append([]string{programs + "pg_dump"}, args(w.aPort, "--schema-only", "--no-owner", "--no-publications")...),
		append([]string{programs + "psql", "-q", "-v", "ON_ERROR_STOP=1"}, args(w.bPort)...)); err != nil {
		return err
	}
	if _, err := w.b.ExecContext(ctx, "CREATE SUBSCRIPTION move CONNECTION '"+p.dsn(w.aPort, shop)+"' PUBLICATION move"); err != nil {
		return err
	}
	for {
		var open int
		if err := w.b.QueryRowContext(ctx, "SELECT count(*) FROM pg_subscription_rel WHERE srsubstate <> 'r'").Scan(&open); err != nil {
			return err
		}
		if open == 0 {
			return p.catchUp(ctx, w)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (postgres) catchUp(ctx context.Context, w *way) error {
	var at string
	if err := w.aRoot.QueryRowContext(ctx, "SELECT pg_current_wal_lsn()::text").Scan(&at); err != nil {
		return err
	}
	for {
		var there bool
		if err := w.aRoot.QueryRowContext(ctx, "SELECT confirmed_flush_lsn >= $1::pg_lsn FROM pg_replication_slots WHERE slot_name = 'move'", at).Scan(&there); err != nil {
			return err
		}
		if there {
			return counters(ctx, w)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (postgres) dump(ctx context.Context, port int, to string) error {
	return run(ctx, nil, secretEnv, programs+"pg_dump", "-h", "127.0.0.1", "-p", fmt.Sprint(port), "-U", mover, "-Fc", "-Z0", "--no-sync", "-f", to, shop)
}

func (postgres) unfollow(ctx context.Context, w *way) error {
	if _, err := w.b.ExecContext(ctx, "DROP SUBSCRIPTION move"); err != nil {
		return err
	}
	_, err := w.aRoot.ExecContext(ctx, "DROP PUBLICATION move")
	return err
}

func (postgres) sum(ctx context.Context, d *sql.DB, table string) (s string, err error) {
	err = d.QueryRowContext(ctx, "SELECT count(*) || ' ' || COALESCE(sum(hashtextextended(t::text, 0)), 0) FROM "+table+" t").Scan(&s)
	return s, err
}
