// SPDX-License-Identifier: AGPL-3.0-only

package store_test

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

func TestLoad(t *testing.T) {
	ctx, log := context.Background(), slog.New(slog.DiscardHandler)
	open := func(url string) *store.Store {
		t.Helper()
		s, err := store.Open(ctx, url)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Close)
		if err := s.Migrate(ctx, log); err != nil {
			t.Fatal(err)
		}
		return s
	}
	addUser := func(s *store.Store, email string) {
		t.Helper()
		if _, err := s.Pool().Exec(ctx, "INSERT INTO users (email, name, webauthn_handle, created_at) VALUES ($1, 'X', $1::text::bytea, now())", email); err != nil {
			t.Fatal(err)
		}
	}
	users := func(s *store.Store) (out string) {
		t.Helper()
		if err := s.Pool().QueryRow(ctx, "SELECT COALESCE(string_agg(email, ' ' ORDER BY email), '') FROM users").Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	fromURL, toURL := storetest.NewDatabase(t), storetest.NewDatabase(t)
	from := open(fromURL)
	addUser(from, "old@example.com")
	dir := t.TempDir()
	name := filepath.Join(dir, "x.dump")
	if err := store.Dump(ctx, fromURL, name); err != nil {
		t.Fatal(err)
	}

	// An empty database is not copied; one that is in use is.
	empty, err := store.Open(ctx, toURL)
	if err != nil {
		t.Fatal(err)
	}
	if file, err := empty.CopyBeforeRestore(ctx, toURL, dir, time.Now()); err != nil || file != "" {
		t.Errorf("an empty database: %q, %v", file, err)
	}
	empty.Close()
	to := open(toURL)
	addUser(to, "new@example.com")
	if _, err := to.Pool().Exec(ctx, "CREATE TABLE of_a_newer_version (x int)"); err != nil {
		t.Fatal(err)
	}
	file, err := to.CopyBeforeRestore(ctx, toURL, dir, time.Date(2026, 12, 24, 1, 2, 3, 0, time.UTC))
	if err != nil || !strings.HasPrefix(filepath.Base(file), "before-restore-20261224T010203-v") {
		t.Errorf("the copy is %q, %v", file, err)
	}

	// What cannot be read changes nothing.
	bad := filepath.Join(dir, "bad.dump")
	if err := os.WriteFile(bad, []byte("not a dump"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.Load(ctx, toURL, bad); err == nil || !strings.Contains(err.Error(), "pg_restore failed") {
		t.Errorf("no dump: %v", err)
	}
	if got := users(to); got != "new@example.com" {
		t.Errorf("then the users are %q", got)
	}

	if err := store.Load(ctx, toURL, name); err != nil {
		t.Fatal(err)
	}
	to = open(toURL) // and it needs no migration, or takes it
	if got := users(to); got != "old@example.com" {
		t.Errorf("the users are %q", got)
	}
	var left bool
	if err := to.Pool().QueryRow(ctx, "SELECT to_regclass('of_a_newer_version') IS NOT NULL").Scan(&left); err != nil || left {
		t.Errorf("what was there before stayed: %v, %v", left, err)
	}
	// The way back.
	if err := store.Load(ctx, toURL, file); err != nil {
		t.Fatal(err)
	}
	if got := users(open(toURL)); got != "new@example.com" {
		t.Errorf("back again, the users are %q", got)
	}
}

func TestNewest(t *testing.T) {
	s := storetest.New(t)
	var version int64
	if err := s.Pool().QueryRow(context.Background(), "SELECT max(version_id) FROM goose_db_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if got, err := store.Newest(); err != nil || got != version {
		t.Errorf("the newest version is %d, %v; the database has %d", got, err, version)
	}
}
