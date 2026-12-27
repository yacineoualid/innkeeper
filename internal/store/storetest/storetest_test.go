// SPDX-License-Identifier: AGPL-3.0-only

package storetest

import (
	"context"
	"crypto/rand"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/yacineoualid/innkeeper/internal/store"
)

// columns are all columns of a database, with their types.
func columns(t *testing.T, s *store.Store) []string {
	t.Helper()
	rows, err := s.Pool().Query(t.Context(), `SELECT table_name || '.' || column_name || ' ' || data_type FROM information_schema.columns WHERE table_schema = 'public' ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	all, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return all
}

// TestNew: a copy is what the migrations make of an empty database, and each test has its own.
func TestNew(t *testing.T) {
	one, other := New(t), New(t)
	plain, err := store.Open(t.Context(), NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Close()
	if n := len(columns(t, plain)); n != 0 {
		t.Errorf("an empty database has %d columns", n)
	}
	if err := plain.Migrate(t.Context(), slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	if want, got := columns(t, plain), columns(t, one); len(want) < 100 || !slices.Equal(want, got) {
		t.Errorf("a copy has %d columns, and a new one %d", len(got), len(want))
	}
	if err := one.Migrate(t.Context(), slog.New(slog.DiscardHandler)); err != nil {
		t.Errorf("migrate a copy: %v", err)
	}
	if _, err := one.Pool().Exec(t.Context(), "INSERT INTO notices (topic) VALUES ('mine')"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := other.Pool().QueryRow(t.Context(), "SELECT count(*) FROM notices WHERE topic = 'mine'").Scan(&n); err != nil || n != 0 {
		t.Errorf("another test has what this one wrote: %d, %v", n, err)
	}
	var fresh bool
	if err := one.Pool().QueryRow(t.Context(), "SELECT now() - created_at < interval '1 minute' FROM installation").Scan(&fresh); err != nil || !fresh {
		t.Errorf("the installation is old: %v", err)
	}
}

// TestReady: several programs at once make one database, and what was left behind goes.
func TestReady(t *testing.T) {
	adminURL := os.Getenv(EnvURL)
	NewDatabase(t) // skips the test, or fails, if there is no server
	admin, err := pgx.Connect(t.Context(), adminURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = admin.Close(context.Background()) }()
	prefix := "ik_try" + strings.ToLower(rand.Text()[:8]) + "_"
	there := func() (out []string) {
		rows, err := admin.Query(context.Background(), "SELECT substr(datname, length($1) + 1) FROM pg_database WHERE starts_with(datname, $1) ORDER BY 1", prefix)
		if err == nil {
			out, err = pgx.CollectRows(rows, pgx.RowTo[string])
		}
		if err != nil {
			t.Error(err)
		}
		return out
	}
	defer func() {
		for _, name := range there() {
			if err := drop(context.Background(), admin, prefix+name); err != nil {
				t.Error(err)
			}
		}
	}()
	for _, name := range []string{"making_x", "ready_20270101_x", "ready_20270102_x"} {
		if _, err := admin.Exec(t.Context(), "CREATE DATABASE "+prefix+name); err != nil {
			t.Fatal(err)
		}
	}
	names := make([]string, 4)
	var all sync.WaitGroup
	for i := range names {
		all.Go(func() {
			name, err := ready(t.Context(), adminURL, prefix, time.Date(2027, 1, 3, 0, 0, 1, 0, time.UTC))
			if err != nil {
				t.Error(err)
			}
			names[i] = strings.TrimPrefix(name, prefix)
		})
	}
	all.Wait()
	if len(slices.Compact(slices.Clone(names))) != 1 || !strings.HasPrefix(names[0], "ready_20270103_") {
		t.Errorf("they got %q", names)
	}
	// That of yesterday may still be in use.
	if got := there(); !slices.Equal(got, []string{"ready_20270102_x", names[0]}) {
		t.Errorf("there are %q", got)
	}
}
