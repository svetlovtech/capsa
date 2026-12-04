// Package testdb gives the tests a scratch database with the two extensions
// capsa requires — pgvector and pg_search — and the migrations applied, the
// way the binary applies them at start.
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
// instance (the paradedb/paradedb image), and with DB_PORT set and PostgreSQL
// not answering the test fails. The word search index is built by the same
// MigrateUp the binary runs: a test that searches finds it there.
func New(tb testing.TB) *pgxpool.Pool {
	tb.Helper()
	dsn := Create(tb)
	if err := database.MigrateUp(tb.Context(), dsn, nil); err != nil {
		tb.Fatalf("migrate: %v", err)
	}
	// The pool is the binary's: the connection settings come with it, the
	// word search's plan mode included, as they do for the server.
	pool, err := database.OpenWithVector(tb.Context(), dsn, database.DefaultVectorEFSearch)
	if err != nil {
		tb.Fatalf("pool: %v", err)
	}
	tb.Cleanup(pool.Close)
	return pool
}

// Create makes a fresh, empty scratch database with the pgvector and pg_search
// extensions for the test and returns its connection string: for a test that
// applies the migrations itself, the way the binary does. The database is
// dropped when the test ends. (On the ParadeDB image both are created in
// template1, so this finds them there already; on a server whose template has
// neither it is what puts them in, as the binary's MigrateUp would.)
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
	// CASCADE brings pgvector where it is not yet; pg_search requires it.
	if _, err := admin.Exec(tb.Context(), `CREATE EXTENSION IF NOT EXISTS pg_search CASCADE`); err != nil {
		tb.Fatalf("the scratch database needs pg_search: %v", err)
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
