// SPDX-License-Identifier: AGPL-3.0-only

package store_test

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

func TestCopyBeforeMigrate(t *testing.T) {
	url, ctx, log := storetest.NewDatabase(t), context.Background(), slog.New(slog.DiscardHandler)
	dir := filepath.Join(t.TempDir(), "copies")
	at := time.Date(2026, 12, 23, 18, 0, 0, 0, time.UTC)
	s, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	copies := func() []string {
		t.Helper()
		if err := s.CopyBeforeMigrate(ctx, url, dir, at, log); err != nil {
			t.Fatal(err)
		}
		at = at.Add(time.Minute)
		files, err := filepath.Glob(filepath.Join(dir, "*"))
		if err != nil {
			t.Fatal(err)
		}
		return files
	}
	if got := copies(); len(got) != 0 {
		t.Errorf("an empty database was copied: %q", got)
	}
	if err := s.Migrate(ctx, log); err != nil {
		t.Fatal(err)
	}
	if got := copies(); len(got) != 0 {
		t.Errorf("copied without an update: %q", got)
	}
	// As a version of Innkeeper without the last migration leaves it.
	if _, err := s.Pool().Exec(ctx, "DELETE FROM goose_db_version WHERE version_id = (SELECT max(version_id) FROM goose_db_version)"); err != nil {
		t.Fatal(err)
	}
	got := copies()
	if len(got) != 1 || !strings.HasPrefix(filepath.Base(got[0]), "before-update-20261223T180200-v") {
		t.Fatalf("copies %q", got)
	}
	fi, err := os.Stat(got[0])
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the copy's mode: %v, %v", fi, err)
	}
	list, err := exec.CommandContext(ctx, "pg_restore", "--list", got[0]).Output() //nolint:gosec // a test's
	if err != nil || !strings.Contains(string(list), "TABLE DATA public installation") || !strings.Contains(string(list), "TABLE DATA public river_job") {
		t.Errorf("the copy has\n%s\n%v", list, err)
	}
	// The numbers of what servers did would make it many times as large.
	if strings.Contains(string(list), "TABLE DATA public server_samples") || !strings.Contains(string(list), "TABLE public server_samples") {
		t.Errorf("the numbers are in the copy, or their table is not:\n%s", list)
	}
	// A new version that starts again and again does not push out the copy of
	// the version before.
	first := got[0]
	if _, err := s.Pool().Exec(ctx, "DELETE FROM goose_db_version WHERE version_id = (SELECT max(version_id) FROM goose_db_version)"); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		got = copies()
	}
	if len(got) != 2 || got[0] != first || !strings.Contains(got[1], "T180600-") {
		t.Errorf("kept %q", got)
	}
	for range 3 {
		if _, err := s.Pool().Exec(ctx, "DELETE FROM goose_db_version WHERE version_id = (SELECT max(version_id) FROM goose_db_version)"); err != nil {
			t.Fatal(err)
		}
		got = copies()
	}
	if len(got) != 3 || !strings.Contains(got[0], "T180700-") {
		t.Errorf("kept of several versions: %q", got)
	}
	// A version of before the database's own: it takes no copies, which would
	// push out the one that it needs, and does not run.
	if _, err := s.Pool().Exec(ctx, "INSERT INTO goose_db_version (version_id, is_applied) VALUES (99999, true)"); err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{s.CopyBeforeMigrate(ctx, url, dir, at, log), s.Migrate(ctx, log)} {
		if !errors.Is(err, store.ErrNewer) || !strings.Contains(err.Error(), "99999") {
			t.Errorf("a newer database: %v", err)
		}
	}
	if after, err := filepath.Glob(filepath.Join(dir, "*")); err != nil || !slices.Equal(after, got) {
		t.Errorf("the copies were %q and are %q, %v", got, after, err)
	}
	if _, err := s.Pool().Exec(ctx, "DELETE FROM goose_db_version WHERE version_id = 99999"); err != nil {
		t.Fatal(err)
	}
	// One that fails leaves nothing behind, and says why.
	name := filepath.Join(dir, "x")
	if err := store.Dump(ctx, strings.Replace(url, "/ik_test_", "/no_test_", 1), name); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("a database that is not there: %v", err)
	}
	if _, err := os.Stat(name); err == nil {
		t.Error("half a copy stayed")
	}
}
