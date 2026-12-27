// SPDX-License-Identifier: AGPL-3.0-only

// Package storetest gives each test its own, freshly migrated database.
//
// All migrations together take about a second, and there are hundreds of such tests. So they are
// applied once, to a database of which each test gets a copy. It stays on the test server for the
// next runs, until the day after or until there is another migration.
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
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/yacineoualid/innkeeper/internal/store"
)

// EnvURL is the environment variable that points to the test server.
const EnvURL = "INNKEEPER_TEST_DATABASE_URL"

// New creates a database with all migrations and returns a store for it. The
// database is dropped when the test ends.
func New(t testing.TB) *store.Store {
	t.Helper()
	ctx := context.Background()
	s, err := store.Open(ctx, newDatabase(t, true))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	// As if the migrations had been applied just now.
	if _, err := s.Pool().Exec(ctx, "UPDATE installation SET created_at = now(), updated_at = now()"); err != nil {
		t.Fatal(err)
	}
	return s
}

// NewDatabase creates an empty database without migrations and returns its
// URL. The database is dropped when the test ends.
func NewDatabase(t testing.TB) string {
	t.Helper()
	return newDatabase(t, false)
}

func newDatabase(t testing.TB, migrated bool) string {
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

	like := ""
	if migrated {
		ready, err := readyOnce(adminURL)
		if err != nil {
			t.Fatalf("make the database with all migrations: %v", err)
		}
		like = " TEMPLATE " + ready
	}
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	name := "ik_test_" + hex.EncodeToString(b)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name+like); err != nil {
		t.Fatalf("create test database: %v", err)
	}
	t.Cleanup(func() {
		if err := drop(context.Background(), admin, name); err != nil {
			t.Errorf("drop test database: %v", err)
		}
	})

	u, err := at(adminURL, name)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// at is the URL of another database on the test server.
func at(adminURL, name string) (string, error) {
	u, err := url.Parse(adminURL)
	if err != nil {
		return "", fmt.Errorf("%s must be a URL: %w", EnvURL, err)
	}
	u.Path = "/" + name
	return u.String(), nil
}

const (
	// usual begins the names of the databases that are made here. After it comes "ready_" for one
	// with all migrations, and "making_" for one to which they are being applied.
	usual = "ik_"
	// makingLock is held by whoever makes one: the tests of several packages run at once.
	makingLock = 7_116_953_042
)

var (
	readyMu   sync.Mutex
	readyName string
)

// readyOnce returns the database with all migrations, of which tests get copies. Only the first test
// of a program looks for it. One that failed leaves the next to try again.
func readyOnce(adminURL string) (string, error) {
	readyMu.Lock()
	defer readyMu.Unlock()
	if readyName != "" {
		return readyName, nil
	}
	name, err := ready(context.Background(), adminURL, usual, time.Now().UTC())
	if err == nil {
		readyName = name
	}
	return name, err
}

// ready finds or makes the database with all migrations of today, and drops those of days that are
// over. That of yesterday stays, as tests that began before midnight may still need it.
func ready(ctx context.Context, adminURL, prefix string, now time.Time) (string, error) {
	readyLike, makingLike := prefix+"ready_", prefix+"making_"
	sum, err := store.MigrationsSum()
	if err != nil {
		return "", err
	}
	const day = "20060102"
	name := readyLike + now.Format(day) + "_" + sum[:16]
	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		return "", err
	}
	defer func() { _ = admin.Close(ctx) }() // and lets go of the lock
	if _, err := admin.Exec(ctx, "SELECT pg_advisory_lock($1)", int64(makingLock)); err != nil {
		return "", err
	}
	rows, err := admin.Query(ctx, "SELECT datname FROM pg_database WHERE starts_with(datname, $1) OR starts_with(datname, $2)", readyLike, makingLike)
	if err != nil {
		return "", err
	}
	all, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", err
	}
	if slices.Contains(all, name) {
		return name, nil
	}
	oldest := readyLike + now.AddDate(0, 0, -1).Format(day)
	for _, old := range all {
		// Whoever began to make one is gone, as nobody else has the lock.
		if strings.HasPrefix(old, makingLike) || old < oldest {
			if err := drop(ctx, admin, old); err != nil {
				return "", fmt.Errorf("drop %s: %w", old, err)
			}
		}
	}
	making := makingLike + sum[:16]
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+making); err != nil {
		return "", err
	}
	if err := migrate(ctx, adminURL, making); err != nil {
		return "", err
	}
	// It has its name only once it is complete, and nobody changes it afterwards.
	if _, err := admin.Exec(ctx, "ALTER DATABASE "+making+" WITH ALLOW_CONNECTIONS false"); err != nil {
		return "", err
	}
	_, err = admin.Exec(ctx, "ALTER DATABASE "+making+" RENAME TO "+name)
	return name, err
}

func migrate(ctx context.Context, adminURL, name string) error {
	u, err := at(adminURL, name)
	if err != nil {
		return err
	}
	s, err := store.Open(ctx, u)
	if err != nil {
		return err
	}
	defer s.Close()
	return s.Migrate(ctx, slog.New(slog.DiscardHandler))
}

// drop drops a test database, whoever is connected to it. PostgreSQL's own
// autovacuum may be, once a minute, and only a superuser may end that: it is
// done in a moment.
func drop(ctx context.Context, admin *pgx.Conn, name string) error {
	const insufficientPrivilege = "42501"
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		_, err := admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)")
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != insufficientPrivilege || time.Now().After(deadline) {
			return err
		}
	}
}
