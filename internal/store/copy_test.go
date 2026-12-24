// SPDX-License-Identifier: AGPL-3.0-only

package store_test

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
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
	for range 4 {
		got = copies()
	}
	if len(got) != 3 || !strings.Contains(got[0], "T180400-") {
		t.Errorf("kept %q", got)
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
