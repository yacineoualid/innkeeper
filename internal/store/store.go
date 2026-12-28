// SPDX-License-Identifier: AGPL-3.0-only

// Package store is the control plane's PostgreSQL database (ADR-0007): the
// connection pool, the schema migrations and the typed queries in package db,
// which sqlc generates from queries/*.sql.
package store

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"

	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// DefaultURL connects to a local PostgreSQL over its Unix socket as the
// operating-system user that runs the control plane (peer authentication).
const DefaultURL = "postgres:///innkeeper?host=/run/postgresql"

//go:embed migrations/*.sql
var migrations embed.FS

// riverMigrationLock is the advisory lock key held while River's tables are
// migrated, so that several processes starting at once take turns.
const riverMigrationLock = 0x696b_7276 // "ikrv"

// applicationName is what the control plane calls itself at the database.
const applicationName = "innkeeper-core"

// Store is a pool of database connections.
type Store struct {
	pool *pgxpool.Pool
}

// Open connects to the database at url and checks that it answers.
func Open(ctx context.Context, url string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("invalid database URL: %w", err)
	}
	cfg.ConnConfig.RuntimeParams["application_name"] = applicationName
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect to the database: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect to the database: %w", err)
	}
	return &Store{pool: pool}, nil
}

// Close closes every connection.
func (s *Store) Close() { s.pool.Close() }

// Pool returns the connection pool.
func (s *Store) Pool() *pgxpool.Pool { return s.pool }

// Queries returns the typed queries, run outside a transaction.
func (s *Store) Queries() *db.Queries { return db.New(s.pool) }

// ErrNewer is the error for a database that a newer version of Innkeeper has
// changed. This one does not know what is in it, and leaves it alone.
var ErrNewer = errors.New("the database is of a newer version of Innkeeper")

// fits returns ErrNewer if a database's version is higher than the one that
// this program works with.
func fits(version, target int64) error {
	if version > target {
		return fmt.Errorf("%w: its version is %d, and this one knows %d", ErrNewer, version, target)
	}
	return nil
}

// Migrate applies every pending migration: ours, then River's (ADR-0011).
// PostgreSQL advisory locks make concurrent calls from several processes
// safe. It returns ErrNewer for a database that is ahead of this program.
func (s *Store) Migrate(ctx context.Context, log *slog.Logger) error {
	if err := s.migrateOwn(ctx, log); err != nil {
		return err
	}
	return s.migrateRiver(ctx, log)
}

// ownMigrations returns what applies our migrations. Close it once done.
func (s *Store) ownMigrations() (provider *goose.Provider, done func(), err error) {
	fsys, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return nil, nil, err
	}
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return nil, nil, err
	}
	// Closing this handle leaves the pool open; it holds no connection of its own.
	sqlDB := stdlib.OpenDBFromPool(s.pool)
	provider, err = goose.NewProvider(goose.DialectPostgres, sqlDB, fsys, goose.WithSessionLocker(locker))
	if err != nil {
		_ = sqlDB.Close()
		return nil, nil, fmt.Errorf("prepare migrations: %w", err)
	}
	return provider, func() { _ = sqlDB.Close() }, nil
}

// MigrationsSum is a checksum of all that Migrate applies to an empty database. Two programs with
// the same one make the same tables.
func MigrationsSum() (string, error) {
	sum := sha256.New()
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return "", err
	}
	for _, name := range files {
		body, err := fs.ReadFile(migrations, name)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(sum, "%s %d\n%s", name, len(body), body)
	}
	river, err := riverMigrations(nil)
	if err != nil {
		return "", err
	}
	for _, m := range river.AllVersions() {
		fmt.Fprintf(sum, "river %d %d\n%s", m.Version, len(m.SQLUp), m.SQLUp)
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

func riverMigrations(pool *pgxpool.Pool) (*rivermigrate.Migrator[pgx.Tx], error) {
	migrator, err := rivermigrate.New(riverpgxv5.New(pool), &rivermigrate.Config{
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		return nil, fmt.Errorf("prepare job queue migrations: %w", err)
	}
	return migrator, nil
}

func (s *Store) migrateOwn(ctx context.Context, log *slog.Logger) error {
	provider, done, err := s.ownMigrations()
	if err != nil {
		return err
	}
	defer done()
	version, target, err := provider.GetVersions(ctx)
	if err != nil {
		return fmt.Errorf("read the database's version: %w", err)
	}
	if err := fits(version, target); err != nil {
		return err
	}
	results, err := provider.Up(ctx)
	for _, r := range results {
		log.Info("applied database migration", "version", r.Source.Version, "file", r.Source.Path, "duration", r.Duration)
	}
	if err != nil {
		return fmt.Errorf("migrate the database: %w", err)
	}
	return nil
}

// migrateRiver creates and updates the job queue's tables with River's own
// migrator, which always matches the River version in go.mod.
func (s *Store) migrateRiver(ctx context.Context, log *slog.Logger) error {
	migrator, err := riverMigrations(s.pool)
	if err != nil {
		return err
	}
	// Some of River's migrations must commit before the next one runs (a
	// new enum value cannot be used in the transaction that adds it), so the
	// migrator commits each one, and a session lock on a connection of its
	// own makes other processes wait.
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("lock job queue migrations: %w", err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", riverMigrationLock); err != nil {
		return fmt.Errorf("lock job queue migrations: %w", err)
	}
	defer func() {
		if _, err := conn.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", riverMigrationLock); err != nil {
			// Closing the connection releases the lock anyway.
			_ = conn.Conn().Close(context.WithoutCancel(ctx))
		}
	}()
	res, err := migrator.Migrate(ctx, rivermigrate.DirectionUp, nil)
	if err != nil {
		return fmt.Errorf("migrate the job queue: %w", err)
	}
	for _, v := range res.Versions {
		log.Info("applied job queue migration", "version", v.Version, "name", v.Name, "duration", v.Duration)
	}
	return nil
}

// Tx runs fn in a transaction. The transaction commits if fn returns nil and
// rolls back otherwise.
func (s *Store) Tx(ctx context.Context, fn func(q *db.Queries) error) error {
	return s.TxPgx(ctx, func(_ pgx.Tx, q *db.Queries) error { return fn(q) })
}

// TxPgx is Tx for code that also needs the pgx transaction itself, such as
// River adding a job in the same transaction as a change (ADR-0011).
func (s *Store) TxPgx(ctx context.Context, fn func(tx pgx.Tx, q *db.Queries) error) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	came := false
	defer func() {
		if !came {
			// fn has panicked. The server goes on after that, and the connection must not stay
			// with a transaction that nobody ends.
			_ = rollback(ctx, tx)
		}
	}()
	err = fn(tx, db.New(tx))
	came = true
	if err != nil {
		return errors.Join(err, rollback(ctx, tx))
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

func rollback(ctx context.Context, tx pgx.Tx) error {
	if err := tx.Rollback(context.WithoutCancel(ctx)); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
		return fmt.Errorf("roll back transaction: %w", err)
	}
	return nil
}

// IsNotFound reports whether err means that a query returned no row.
func IsNotFound(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

// IsUnknownToSchema reports whether err means that the database has no such table or column,
// as one that an earlier version left.
func IsUnknownToSchema(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && (pgErr.Code == "42P01" || pgErr.Code == "42703")
}

// IsUniqueViolation reports whether err is a unique constraint violation.
func IsUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
