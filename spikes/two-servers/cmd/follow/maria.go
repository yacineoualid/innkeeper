// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	_ "github.com/go-sql-driver/mysql" // speaks to MariaDB
)

type maria struct{}

func (maria) name() string { return "MariaDB" }

func (maria) tables() []string {
	const end = " ENGINE=InnoDB DEFAULT CHARSET=utf8mb4"
	return []string{
		"CREATE TABLE posts (id bigint unsigned NOT NULL AUTO_INCREMENT PRIMARY KEY, title varchar(191) NOT NULL, content longtext NOT NULL, status varchar(20) NOT NULL, KEY title (title), KEY status (status, id))" + end,
		"CREATE TABLE postmeta (id bigint unsigned NOT NULL AUTO_INCREMENT PRIMARY KEY, post_id bigint unsigned NOT NULL, meta_key varchar(255), meta_value longtext, KEY post_id (post_id), KEY meta_key (meta_key(191)))" + end,
		"CREATE TABLE options (id bigint unsigned NOT NULL AUTO_INCREMENT PRIMARY KEY, name varchar(191) NOT NULL, value longtext NOT NULL, UNIQUE KEY name (name))" + end,
		"CREATE TABLE sessions (id bigint unsigned NOT NULL AUTO_INCREMENT PRIMARY KEY, name varchar(191) NOT NULL, value longtext NOT NULL, UNIQUE KEY name (name))" + end,
		"CREATE TABLE visits (at timestamp NOT NULL DEFAULT current_timestamp(), what text NOT NULL)" + end,
	}
}

func (maria) insert(table, columns string, n, rows int) string {
	one := "(" + strings.TrimSuffix(strings.Repeat("?, ", n), ", ") + ")"
	return "INSERT INTO " + table + " (" + columns + ") VALUES " + strings.TrimSuffix(strings.Repeat(one+", ", rows), ", ")
}

func (maria) bind(q string) string { return q }

func (m maria) insertPost(ctx context.Context, tx *sql.Tx, no string) (int64, error) {
	r, err := tx.ExecContext(ctx, m.insert("posts", "title, content, status", 3, 1), no, text(300), "order")
	if err != nil {
		return 0, err
	}
	return r.LastInsertId()
}

func (maria) start(ctx context.Context, dir string, port, id int, follow bool) (*server, error) {
	c, err := as("mysql")
	if err != nil {
		return nil, err
	}
	data := filepath.Join(dir, "data")
	if err := os.MkdirAll(data, 0o755); err != nil { //nolint:gosec // a spike's folder
		return nil, err
	}
	if err := os.Chown(dir, int(c.Uid), int(c.Gid)); err != nil {
		return nil, err
	}
	if err := os.Chown(data, int(c.Uid), int(c.Gid)); err != nil {
		return nil, err
	}
	if err := run(ctx, c, nil, "mariadb-install-db", "--no-defaults", "--datadir="+data, "--auth-root-authentication-method=normal", "--skip-test-db"); err != nil {
		return nil, err
	}
	init := filepath.Join(dir, "init.sql")
	if err := os.WriteFile(init, []byte("CREATE DATABASE IF NOT EXISTS "+shop+" CHARACTER SET utf8mb4;\nGRANT ALL ON *.* TO '"+mover+"'@'%' IDENTIFIED BY '"+password+"' WITH GRANT OPTION;\n"), 0o644); err != nil { //nolint:gosec // nothing secret
		return nil, err
	}
	args := []string{
		"--no-defaults", "--datadir=" + data, "--socket=" + filepath.Join(dir, "sock"), "--pid-file=" + filepath.Join(dir, "pid"), "--log-error=" + filepath.Join(dir, "log"),
		"--bind-address=127.0.0.1", fmt.Sprintf("--port=%d", port), "--skip-name-resolve", fmt.Sprintf("--server-id=%d", id), "--max-connections=1000", "--init-file=" + init,
	}
	if follow {
		args = append(args, "--log-bin=changes", "--binlog-format=ROW", "--sync-binlog=0")
	}
	cmd := exec.CommandContext(ctx, "mariadbd", args...) //nolint:gosec // the spike's own
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: c}
	return &server{cmd, syscall.SIGTERM}, cmd.Start()
}

func (maria) open(port int, db string) (*sql.DB, error) {
	return sql.Open("mysql", fmt.Sprintf("%s:%s@tcp(127.0.0.1:%d)/%s?interpolateParams=true&multiStatements=true&maxAllowedPacket=0", mover, password, port, db))
}

func (maria) client(program string, port int, more ...string) []string {
	return append([]string{program, "--no-defaults", "--host=127.0.0.1", fmt.Sprintf("--port=%d", port), "--user=" + mover, "--password=" + password}, more...)
}

func (m maria) copyAll(ctx context.Context, w *way, only []string) error {
	if only == nil {
		only = allTables
	}
	return each(only, func(t string) error {
		return pipe(ctx, nil, m.client("mariadb-dump", w.aPort, "--single-transaction", "--quick", "--skip-lock-tables", shop, t), m.client("mariadb", w.bPort, shop))
	})
}

// each does something with some at once.
func each(what []string, do func(string) error) error {
	var wg sync.WaitGroup
	errs := make(chan error, len(what))
	room := make(chan struct{}, 4)
	for _, t := range what {
		wg.Go(func() {
			room <- struct{}{}
			defer func() { <-room }()
			errs <- do(t)
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func (maria) marks(ctx context.Context, d *sql.DB) (map[string]string, error) {
	return pairs(ctx, d, "SELECT table_name, COALESCE(update_time, '') FROM information_schema.tables WHERE table_schema = '"+shop+"'")
}

func pairs(ctx context.Context, d *sql.DB, q string) (map[string]string, error) {
	rows, err := d.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

var position = regexp.MustCompile(`MASTER_LOG_FILE='([^']+)', MASTER_LOG_POS=(\d+)`)

// follow copies the database, and then what the old server's log says of it, a
// piece at a time, until a piece is small. The old server picks out what is of
// this database: a server that follows by MariaDB's own means gets the changes
// of all projects, and leaves out itself what it is not to have.
func (m maria) follow(ctx context.Context, w *way) error {
	file := filepath.Join(w.dir, "copy.sql")
	args := m.client("mariadb-dump", w.aPort, "--single-transaction", "--quick", "--skip-lock-tables", "--master-data=2", "--routines", "--triggers", "--events", "--result-file="+file, shop)
	if err := run(ctx, nil, nil, args[0], args[1:]...); err != nil {
		return err
	}
	f, err := os.Open(file) //nolint:gosec // our own
	if err != nil {
		return err
	}
	defer func() { _ = f.Close(); _ = os.Remove(file) }()
	// The first lines of the copy say from where on to follow.
	var from []string
	for s := bufio.NewScanner(f); s.Scan() && from == nil; {
		from = position.FindStringSubmatch(s.Text())
	}
	if from == nil {
		return errors.New("the copy does not say when it was made")
	}
	w.at = [2]string{from[1], from[2]}
	if err := run(ctx, nil, nil, "sh", "-c", `exec mariadb --no-defaults --host=127.0.0.1 --port="$1" --user="$2" --password="$3" "$4" < "$5"`, "sh", fmt.Sprint(w.bPort), mover, password, shop, file); err != nil {
		return err
	}
	for {
		began := time.Now()
		if err := m.catchUp(ctx, w); err != nil {
			return err
		}
		if time.Since(began) < 300*time.Millisecond {
			return nil
		}
	}
}

// catchUp brings what the log says since the last time, up to now.
func (m maria) catchUp(ctx context.Context, w *way) error {
	var file, pos string
	var a, b any
	if err := w.aRoot.QueryRowContext(ctx, "SHOW MASTER STATUS").Scan(&file, &pos, &a, &b); err != nil {
		return err
	}
	if w.at == [2]string{file, pos} {
		return nil
	}
	args := []string{"--read-from-remote-server", "--database=" + shop, "--start-position=" + w.at[1], "--stop-position=" + pos, w.at[0]}
	if w.at[0] != file { // the log goes on in another file
		args = []string{"--read-from-remote-server", "--database=" + shop, "--start-position=" + w.at[1], "--to-last-log", w.at[0]}
	}
	if err := pipe(ctx, nil, m.client("mariadb-binlog", w.aPort, args...), m.client("mariadb", w.bPort, shop)); err != nil {
		return err
	}
	w.at = [2]string{file, pos}
	return nil
}

func (m maria) dump(ctx context.Context, port int, to string) error {
	args := m.client("mariadb-dump", port, "--single-transaction", "--quick", "--skip-lock-tables", "--result-file="+to, shop)
	return run(ctx, nil, nil, args[0], args[1:]...)
}

func (maria) unfollow(context.Context, *way) error { return nil }

func (maria) sum(ctx context.Context, d *sql.DB, table string) (string, error) {
	var t, s string
	err := d.QueryRowContext(ctx, "CHECKSUM TABLE "+table+" EXTENDED").Scan(&t, &s)
	return s, err
}
