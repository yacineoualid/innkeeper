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

// copiesKept is how many copies stay of each kind.
const copiesKept = 3

// What starts the names of those copies, and of those from before restores.
const (
	copyPrefix    = "before-update-"
	restorePrefix = "before-restore-"
)

// CopyBeforeMigrate copies the database at url, which s is connected to, into
// dir if Migrate is about to change it (ADR-0007, ADR-0028). An empty database
// is not copied, and neither is one of a newer Innkeeper, for which it returns
// ErrNewer: such copies would push out the one with which one goes back. The
// copies of the last three versions are kept.
func (s *Store) CopyBeforeMigrate(ctx context.Context, url, dir string, now time.Time, log *slog.Logger) error {
	version, target, pending, err := s.pending(ctx)
	if err != nil {
		return err
	}
	if err := fits(version, target); err != nil {
		return err
	}
	if !pending || version == 0 {
		return nil
	}
	name, err := s.copyTo(ctx, url, dir, copyPrefix, version, now)
	if err == nil {
		log.InfoContext(ctx, "copied the database before its update", "file", name)
	}
	return err
}

// copyTo makes one of the copies whose names begin with a prefix, and removes
// the oldest of them.
func (s *Store) copyTo(ctx context.Context, url, dir, prefix string, version int64, now time.Time) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	// The time comes first, so that the names are in order.
	name := filepath.Join(dir, fmt.Sprintf("%s%s-v%d.dump", prefix, now.UTC().Format("20060102T150405"), version))
	if err := Dump(ctx, url, name); err != nil {
		return "", err
	}
	old, err := filepath.Glob(filepath.Join(dir, prefix+"*.dump"))
	if err != nil {
		return "", err
	}
	for _, f := range outdated(old, prefix == copyPrefix) {
		if err := os.Remove(f); err != nil {
			return "", err
		}
	}
	return name, nil
}

// outdated returns the copies that are not to stay: all but the last three, of
// which each is of another version of the database if they are from updates. One
// that fails half-way through changing the database starts again every few
// seconds, and copies what it left. That must not push out the copy from before.
func outdated(copies []string, versions bool) []string {
	slices.Sort(copies)
	slices.Reverse(copies)
	stay := map[string]bool{}
	return slices.DeleteFunc(copies, func(f string) bool {
		what := f
		if _, v, ok := strings.Cut(filepath.Base(f), "-v"); versions && ok {
			what = v
		}
		if stay[what] || len(stay) == copiesKept {
			return false
		}
		stay[what] = true
		return true
	})
}

// pending reports whether Migrate has something to do, the version of the
// database (0 for an empty one), and the one that this program works with.
func (s *Store) pending(ctx context.Context) (version, target int64, pending bool, err error) {
	provider, done, err := s.ownMigrations()
	if err != nil {
		return 0, 0, false, err
	}
	defer done()
	version, target, err = provider.GetVersions(ctx)
	if err != nil {
		return 0, 0, false, fmt.Errorf("read the database's version: %w", err)
	}
	if version != target {
		return version, target, version < target, nil
	}
	river, err := riverMigrations(s.pool)
	if err != nil {
		return 0, 0, false, err
	}
	res, err := river.Validate(ctx, nil)
	if err != nil {
		return 0, 0, false, fmt.Errorf("read the job queue's version: %w", err)
	}
	return version, target, !res.OK, nil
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
	// The numbers of what servers did are much larger than all the rest, and
	// the only thing that nobody misses (ADR-0029, decision 1).
	cmd := exec.CommandContext(ctx, program, "--format=custom", "--no-password", //nolint:gosec // no shell
		"--exclude-table-data=public.*_samples", "--dbname="+target)
	cmd.Stdout, cmd.Stderr = f, &stderr
	cmd.Env = libpqEnv(password)
	err = cmd.Run()
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(name)
		return programError("pg_dump", stderr.String(), err)
	}
	return nil
}

// libpqEnv is the environment of PostgreSQL's own programs. Other users see a
// program's arguments, but not that.
func libpqEnv(password string) []string {
	env := append(os.Environ(), "LC_ALL=C", "PGAPPNAME="+applicationName)
	if password != "" {
		env = append(env, "PGPASSWORD="+password)
	}
	return env
}

// programError is what one of these programs said when it failed.
func programError(program, stderr string, err error) error {
	said := strings.TrimPrefix(strings.TrimSpace(stderr), program+": error: ")
	if said == "" {
		said = err.Error()
	}
	if len(said) > 500 {
		said = strings.ToValidUTF8(said[:500], "") + "…"
	}
	return fmt.Errorf("%s failed: %s", program, said)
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
