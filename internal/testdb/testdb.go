// Package testdb gives the tests a scratch database with the pgvector
// extension and the migrations applied — the way the binary applies them at
// start.
package testdb

import (
	"context"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/svetlovtech/capsa/internal/database"
)

// New creates a scratch database for the test or the benchmark, migrates it
// and returns a pool. Without DB_PORT the test is skipped; CI provides the
// instance (pgvector/pgvector image), and with DB_PORT set and PostgreSQL
// not answering the test fails.
func New(tb testing.TB) *pgxpool.Pool {
	tb.Helper()
	dsn := Create(tb)
	if err := database.MigrateUp(tb.Context(), dsn, nil); err != nil {
		tb.Fatalf("migrate: %v", err)
	}
	pool, err := pgxpool.New(tb.Context(), dsn)
	if err != nil {
		tb.Fatalf("pool: %v", err)
	}
	tb.Cleanup(pool.Close)
	return pool
}

// Create makes a fresh, empty scratch database with the pgvector extension
// for the test and returns its connection string: for a test that applies
// the migrations itself, the way the binary does. The database is dropped
// when the test ends.
func Create(tb testing.TB) string {
	tb.Helper()
	dsn := DSN(tb)
	if err := database.EnsureDatabase(tb.Context(), dsn); err != nil {
		tb.Fatalf("create the scratch database: %v", err)
	}
	// The cleanups run last-registered first: the database goes after every
	// pool and connection the test registered on it is closed.
	tb.Cleanup(func() { dropDatabase(tb, dsn) })

	admin, err := pgx.Connect(tb.Context(), dsn)
	if err != nil {
		tb.Fatalf("connect to the scratch database: %v", err)
	}
	if _, err := admin.Exec(tb.Context(), `CREATE EXTENSION IF NOT EXISTS vector`); err != nil {
		tb.Fatalf("the scratch database needs pgvector: %v", err)
	}
	_ = admin.Close(tb.Context())
	return dsn
}

// DSN is the connection string of a scratch database that does not exist
// yet (Create or the caller makes it).
func DSN(tb testing.TB) string {
	tb.Helper()
	u := instanceURL(tb)
	u.Path = "/capsa_" + time.Now().Format("20060102T150405.000000000")
	return u.String()
}

func instanceURL(tb testing.TB) *url.URL {
	tb.Helper()
	port := os.Getenv("DB_PORT")
	if port == "" {
		tb.Skip("DB_PORT is not set: these tests need the test PostgreSQL instance")
	}
	return &url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(envOr("DB_USER", "postgres"), envOr("DB_PASSWORD", "postgres")),
		Host:     envOr("DB_HOST", "127.0.0.1") + ":" + port,
		Path:     "/" + envOr("DB_NAME", "postgres"),
		RawQuery: "sslmode=" + envOr("DB_SSLMODE", "disable"),
	}
}

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

// dropDatabase removes the scratch database of dsn, whatever is connected to
// it. It runs as a cleanup, after tb.Context is closed, and a leftover is
// worth a log line, not a failed test.
func dropDatabase(tb testing.TB, dsn string) {
	tb.Helper()
	parsed, err := url.Parse(dsn)
	if err != nil || len(parsed.Path) <= 1 {
		tb.Logf("cleanup: %q names no scratch database", dsn)
		return
	}
	u := instanceURL(tb)
	u.Path = "/postgres" // the maintenance database: DROP cannot run on the target
	conn, err := pgx.Connect(context.Background(), u.String())
	if err != nil {
		tb.Logf("cleanup, connect to the maintenance database: %v", err)
		return
	}
	defer func() { _ = conn.Close(context.Background()) }()
	if _, err := conn.Exec(context.Background(), "DROP DATABASE IF EXISTS "+pgx.Identifier{parsed.Path[1:]}.Sanitize()+" WITH (FORCE)"); err != nil {
		tb.Logf("cleanup, drop %s: %v", parsed.Path[1:], err)
	}
}
