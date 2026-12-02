// Package database opens the PostgreSQL pool and applies the embedded
// migrations. capsa owns its schema: the binary is the only thing that
// creates or changes tables, at every start.
package database

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5" // the migrator's pgx driver

	"github.com/svetlovtech/capsa/migrations"
)

// MigrationsTable is the ledger of applied migrations in the database.
const MigrationsTable = "schema_migrations"

// Open connects to the database and verifies the connection answers.
func Open(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("reach database: %w", err)
	}
	return pool, nil
}

// MigrateUp applies the embedded migrations and makes sure the pgvector
// extension is in place. A dirty ledger (a migration interrupted halfway) is
// reported, never forced: someone has to look at the database first.
func MigrateUp(ctx context.Context, dsn string, logger *slog.Logger) error {
	if logger == nil {
		logger = slog.Default()
	}
	// One migration run at a time, however many replicas start together: a
	// session advisory lock, held until this connection closes.
	lock, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return fmt.Errorf("connect for migrations: %w", err)
	}
	defer func() { _ = lock.Close(context.WithoutCancel(ctx)) }()
	if _, err := lock.Exec(ctx, `SELECT pg_advisory_lock(hashtextextended('capsa:migrations', 0))`); err != nil {
		return fmt.Errorf("lock migrations: %w", err)
	}
	if _, err := lock.Exec(ctx, `CREATE EXTENSION IF NOT EXISTS vector`); err != nil {
		return fmt.Errorf("the pgvector extension is missing and could not be created (%w): install it in the database once, as a superuser", err)
	}

	src, err := iofs.New(migrations.FS, ".")
	if err != nil {
		return fmt.Errorf("embedded migrations: %w", err)
	}
	m, err := migrate.NewWithSourceInstance("iofs", src, migratorDSN(dsn))
	if err != nil {
		return fmt.Errorf("create migrator: %w", err)
	}
	defer func() { _, _ = m.Close() }()
	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("migrate up: %w", err)
	}
	version, dirty, verr := m.Version()
	if verr != nil {
		logger.Info("capsa: schema is empty")
		return nil
	}
	logger.Info("capsa: schema is up to date", "version", uint64(version), "dirty", dirty)
	return nil
}

// EnsureDatabase creates the database of the DSN when it does not exist yet.
// Tests use it for their scratch databases; the server does not: its database
// is the operator's.
func EnsureDatabase(ctx context.Context, dsn string) error {
	u, err := url.Parse(dsn)
	if err != nil {
		return fmt.Errorf("parse database url: %w", err)
	}
	target := strings.TrimPrefix(u.Path, "/")
	if target == "" {
		return errors.New("database url has no database name")
	}
	u.Path = "/postgres" // the maintenance database of the same instance
	conn, err := pgx.Connect(ctx, u.String())
	if err != nil {
		return fmt.Errorf("connect to maintenance database: %w", err)
	}
	defer func() { _ = conn.Close(ctx) }()

	// Check-then-create is not atomic: an advisory lock, one per name, takes
	// the turns; closing the connection releases it.
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(hashtextextended($1, 0))`, "ensure-database:"+target); err != nil {
		return fmt.Errorf("lock database %s: %w", target, err)
	}
	var exists bool
	if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, target).Scan(&exists); err != nil {
		return fmt.Errorf("check database %s: %w", target, err)
	}
	if exists {
		return nil
	}
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{target}.Sanitize()+" ENCODING 'UTF8'"); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "42P04" { // duplicate_database: created meanwhile
			return nil
		}
		return fmt.Errorf("create database %s: %w", target, err)
	}
	return nil
}

// migratorDSN turns a postgres URL into the migrator's pgx5 scheme and names
// the ledger table.
func migratorDSN(dsn string) string {
	if i := strings.Index(dsn, "://"); i > 0 && (strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://")) {
		dsn = "pgx5" + dsn[i:]
	}
	u, err := url.Parse(dsn)
	if err != nil {
		return dsn + "?x-migrations-table=" + MigrationsTable
	}
	q := u.Query()
	q.Set("x-migrations-table", MigrationsTable)
	u.RawQuery = q.Encode()
	return u.String()
}
