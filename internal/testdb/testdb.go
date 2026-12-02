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

// New creates a scratch database for the test, migrates it and returns a
// pool. Without DB_PORT the test is skipped; CI provides the instance
// (pgvector/pgvector image), and with DB_PORT set and PostgreSQL not
// answering the test fails.
func New(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := DSN(t)
	if err := database.EnsureDatabase(t.Context(), dsn); err != nil {
		t.Fatalf("create the scratch database: %v", err)
	}
	t.Cleanup(func() { dropDatabase(t, dsn) })

	admin, err := pgx.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatalf("connect to the scratch database: %v", err)
	}
	if _, err := admin.Exec(context.Background(), `CREATE EXTENSION IF NOT EXISTS vector`); err != nil {
		t.Fatalf("the scratch database needs pgvector: %v", err)
	}
	_ = admin.Close(context.Background())

	if err := database.MigrateUp(t.Context(), dsn, nil); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// DSN is the connection string of a fresh scratch database (created by the
// caller).
func DSN(t *testing.T) string {
	t.Helper()
	u := instanceURL(t)
	u.Path = "/capsa_" + time.Now().Format("20060102T150405.000000000")
	return u.String()
}

func instanceURL(t *testing.T) *url.URL {
	t.Helper()
	port := os.Getenv("DB_PORT")
	if port == "" {
		t.Skip("DB_PORT is not set: these tests need the test PostgreSQL instance")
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

func dropDatabase(t *testing.T, dsn string) {
	t.Helper()
	u := instanceURL(t)
	u.Path = "/postgres"
	conn, err := pgx.Connect(context.Background(), u.String())
	if err != nil {
		return
	}
	defer func() { _ = conn.Close(context.Background()) }()
	parsed, err := url.Parse(dsn)
	if err != nil {
		return
	}
	name := u.Path[1:]
	if len(parsed.Path) > 1 {
		name = parsed.Path[1:]
	}
	_, _ = conn.Exec(context.Background(), "DROP DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
}
