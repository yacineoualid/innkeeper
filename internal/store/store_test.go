// SPDX-License-Identifier: AGPL-3.0-only

package store_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

func TestMigrateIsIdempotent(t *testing.T) {
	s := storetest.New(t)
	if err := s.Migrate(context.Background(), slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("second migration run: %v", err)
	}
	var rows int
	if err := s.Pool().QueryRow(context.Background(), "SELECT count(*) FROM installation").Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 1 {
		t.Fatalf("installation has %d rows, want 1", rows)
	}
	// River's job queue tables exist, and its migrations ran once.
	var jobs, versions int
	err := s.Pool().QueryRow(context.Background(),
		"SELECT (SELECT count(*) FROM river_job), (SELECT count(*) FROM river_migration)").Scan(&jobs, &versions)
	if err != nil {
		t.Fatalf("job queue tables: %v", err)
	}
	if jobs != 0 || versions == 0 {
		t.Errorf("river_job has %d rows and river_migration %d, want 0 and some", jobs, versions)
	}
}

func TestMigrateConcurrently(t *testing.T) {
	url := storetest.NewDatabase(t)
	ctx := context.Background()
	errs := make(chan error, 3)
	for range 3 {
		go func() {
			s, err := store.Open(ctx, url)
			if err != nil {
				errs <- err
				return
			}
			defer s.Close()
			errs <- s.Migrate(ctx, slog.New(slog.DiscardHandler))
		}()
	}
	for range 3 {
		if err := <-errs; err != nil {
			t.Errorf("concurrent migration: %v", err)
		}
	}
}

func TestTxRollsBackOnError(t *testing.T) {
	s := storetest.New(t)
	ctx := context.Background()
	boom := errors.New("boom")

	err := s.Tx(ctx, func(q *db.Queries) error {
		if _, err := q.InsertUser(ctx, db.InsertUserParams{
			Email: "someone@example.com", Name: "Someone", WebauthnHandle: []byte("handle"), Now: time.Now(),
		}); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("Tx returned %v, want boom", err)
	}
	n, err := s.Queries().CountUsers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("%d users after rollback, want 0", n)
	}
}
