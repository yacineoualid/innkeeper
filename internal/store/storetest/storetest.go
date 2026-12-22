// SPDX-License-Identifier: AGPL-3.0-only

// Package storetest gives each test its own, freshly migrated database.
//
// Set INNKEEPER_TEST_DATABASE_URL to a PostgreSQL URL whose user may create
// databases, for example
// postgres://innkeeper_dev:innkeeper_dev@localhost:5432/innkeeper_dev.
// Without it, database tests are skipped, except in CI (CI is set), where
// they fail.
package storetest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/yacineoualid/innkeeper/internal/store"
)

// EnvURL is the environment variable that points to the test server.
const EnvURL = "INNKEEPER_TEST_DATABASE_URL"

// New creates an empty database, applies the migrations and returns a store
// for it. The database is dropped when the test ends.
func New(t testing.TB) *store.Store {
	t.Helper()
	ctx := context.Background()
	s, err := store.Open(ctx, NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if err := s.Migrate(ctx, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	return s
}

// NewDatabase creates an empty database without migrations and returns its
// URL. The database is dropped when the test ends.
func NewDatabase(t testing.TB) string {
	t.Helper()
	adminURL := os.Getenv(EnvURL)
	if adminURL == "" {
		if os.Getenv("CI") != "" {
			t.Fatalf("%s is not set: database tests cannot run", EnvURL)
		}
		t.Skipf("set %s to run database tests", EnvURL)
	}
	ctx := context.Background()

	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatalf("connect to the test server: %v", err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })

	b := make([]byte, 8)
	_, _ = rand.Read(b)
	name := "ik_test_" + hex.EncodeToString(b)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatalf("create test database: %v", err)
	}
	t.Cleanup(func() {
		if err := drop(admin, name); err != nil {
			t.Errorf("drop test database: %v", err)
		}
	})

	u, err := url.Parse(adminURL)
	if err != nil {
		t.Fatalf("%s must be a URL: %v", EnvURL, err)
	}
	u.Path = "/" + name
	return u.String()
}

// drop drops a test database, whoever is connected to it. PostgreSQL's own
// autovacuum may be, once a minute, and only a superuser may end that: it is
// done in a moment.
func drop(admin *pgx.Conn, name string) error {
	const insufficientPrivilege = "42501"
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		_, err := admin.Exec(context.Background(), "DROP DATABASE "+name+" WITH (FORCE)")
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != insufficientPrivilege || time.Now().After(deadline) {
			return err
		}
	}
}
