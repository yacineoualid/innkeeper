// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// copiesKept is how many copies from before updates stay.
const copiesKept = 3

// copyPrefix starts the names of those copies.
const copyPrefix = "before-update-"

// CopyBeforeMigrate copies the database at url, which s is connected to, into
// dir if Migrate is about to change it (ADR-0007, ADR-0028). An empty database
// is not copied. The last three copies are kept.
func (s *Store) CopyBeforeMigrate(ctx context.Context, url, dir string, now time.Time, log *slog.Logger) error {
	version, pending, err := s.pending(ctx)
	if err != nil || !pending || version == 0 {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// The time comes first, so that the names are in order.
	name := filepath.Join(dir, fmt.Sprintf("%s%s-v%d.dump", copyPrefix, now.UTC().Format("20060102T150405"), version))
	if err := Dump(ctx, url, name); err != nil {
		return err
	}
	log.InfoContext(ctx, "copied the database before its update", "file", name)
	old, err := filepath.Glob(filepath.Join(dir, copyPrefix+"*.dump"))
	if err != nil {
		return err
	}
	slices.Sort(old)
	for _, f := range old[:max(len(old)-copiesKept, 0)] {
		if err := os.Remove(f); err != nil {
			return err
		}
	}
	return nil
}

// pending reports whether Migrate has something to do, and the version of the
// database: 0 for an empty one.
func (s *Store) pending(ctx context.Context) (version int64, pending bool, err error) {
	provider, done, err := s.ownMigrations()
	if err != nil {
		return 0, false, err
	}
	defer done()
	version, target, err := provider.GetVersions(ctx)
	if err != nil {
		return 0, false, fmt.Errorf("read the database's version: %w", err)
	}
	if version != target {
		return version, true, nil
	}
	river, err := s.riverMigrations()
	if err != nil {
		return 0, false, err
	}
	res, err := river.Validate(ctx, nil)
	if err != nil {
		return 0, false, fmt.Errorf("read the job queue's version: %w", err)
	}
	return version, !res.OK, nil
}

// Dump writes a copy of the database at dbURL to a new file, in pg_dump's own
// format, which pg_restore reads. Only the file's owner may read it.
func Dump(ctx context.Context, dbURL, name string) error {
	program, err := exec.LookPath("pg_dump")
	if err != nil {
		return errors.New("pg_dump is missing: install PostgreSQL's client programs")
	}
	target, password, err := forLibpq(dbURL)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // the caller's own folder
	if err != nil {
		return err
	}
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, program, "--format=custom", "--no-password", "--dbname="+target) //nolint:gosec // no shell
	cmd.Stdout, cmd.Stderr = f, &stderr
	// Other users see a program's arguments, but not its environment.
	cmd.Env = append(os.Environ(), "LC_ALL=C", "PGAPPNAME=innkeeper-core")
	if password != "" {
		cmd.Env = append(cmd.Env, "PGPASSWORD="+password)
	}
	err = cmd.Run()
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(name)
		said := strings.TrimPrefix(strings.TrimSpace(stderr.String()), "pg_dump: error: ")
		if said == "" {
			said = err.Error()
		}
		if len(said) > 500 {
			said = strings.ToValidUTF8(said[:500], "") + "…"
		}
		return fmt.Errorf("pg_dump failed: %s", said)
	}
	return nil
}

// forLibpq makes a database's URL one for PostgreSQL's own programs: without the
// settings that only our driver knows, and with the password apart.
func forLibpq(dbURL string) (target, password string, err error) {
	u, err := url.Parse(dbURL)
	if err != nil || u.Scheme != "postgres" && u.Scheme != "postgresql" {
		if strings.Contains(dbURL, "password") {
			return "", "", errors.New("the database's address must be a URL, such as postgres://user:password@host/innkeeper, for pg_dump to get it")
		}
		return dbURL, "", nil
	}
	if p, ok := u.User.Password(); ok {
		password = p
		u.User = url.User(u.User.Username())
	}
	q := u.Query()
	if p := q.Get("password"); p != "" {
		password = p
	}
	q.Del("password")
	for k := range q {
		if strings.HasPrefix(k, "pool_") || slices.Contains([]string{"default_query_exec_mode", "statement_cache_capacity", "description_cache_capacity"}, k) {
			q.Del(k)
		}
	}
	u.RawQuery = q.Encode()
	return u.String(), password, nil
}
