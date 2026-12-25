// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// Newest is the version of the database that this program works with: a
// database with a higher one is from a newer Innkeeper.
func Newest() (int64, error) {
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return 0, err
	}
	newest := int64(0)
	for _, f := range files {
		number, _, _ := strings.Cut(filepath.Base(f), "_")
		n, err := strconv.ParseInt(number, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("the migration %s has no number: %w", f, err)
		}
		newest = max(newest, n)
	}
	return newest, nil
}

// CopyBeforeRestore copies the database at url, which s is connected to, into
// dir, and returns the file's name; "" for an empty database, which is not
// copied. The last three copies are kept.
func (s *Store) CopyBeforeRestore(ctx context.Context, url, dir string, now time.Time) (string, error) {
	version, _, _, err := s.pending(ctx)
	if err != nil || version == 0 {
		return "", err
	}
	return s.copyTo(ctx, url, dir, restorePrefix, version, now)
}

// Load puts the database at url into the state of a file of Dump. What it had
// is gone, also if that fails half-way: nothing of the file is there then.
func Load(ctx context.Context, url, name string) error {
	program, err := exec.LookPath("pg_restore")
	if err != nil {
		return errors.New("pg_restore is missing: install PostgreSQL's client programs")
	}
	target, password, err := forLibpq(url)
	if err != nil {
		return err
	}
	run := func(args ...string) error {
		var stderr bytes.Buffer
		cmd := exec.CommandContext(ctx, program, args...) //nolint:gosec // no shell
		cmd.Stderr = &stderr
		cmd.Env = libpqEnv(password)
		if err := cmd.Run(); err != nil {
			return programError("pg_restore", stderr.String(), err)
		}
		return nil
	}
	// It reads the whole file first, which may be of a newer PostgreSQL.
	if err := run("--file="+os.DevNull, name); err != nil {
		return err
	}
	s, err := Open(ctx, url)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, "DROP OWNED BY CURRENT_USER")
	if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) && pgErr.Code == "2BP01" {
		// The user that PostgreSQL was set up with owns the system itself, and
		// may do this instead. It is one transaction.
		_, err = s.pool.Exec(ctx, "DROP SCHEMA public CASCADE; CREATE SCHEMA public AUTHORIZATION pg_database_owner")
	}
	s.Close()
	if err != nil {
		return fmt.Errorf("empty the database: %w", err)
	}
	return run("--no-password", "--no-owner", "--no-privileges", "--exit-on-error", "--single-transaction", "--dbname="+target, name)
}

// Others is how many connections other programs of the control plane have to the
// database, which were there before this one.
func (s *Store) Others(ctx context.Context) (n int, err error) {
	err = s.pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
		WHERE datname = current_database() AND usename = current_user AND application_name = $1
		AND backend_start < (SELECT backend_start FROM pg_stat_activity WHERE pid = pg_backend_pid())`, applicationName).Scan(&n)
	return n, err
}
