package database

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/migrations"
)

// ---------------------------------------------------------------------------
// Test databases (shared with doctor_test.go)
// ---------------------------------------------------------------------------

// instance is the URL of a scratch database of the test instance, which does
// not exist until the caller runs EnsureDatabase. It follows internal/testdb
// (the same DB_* variables, skipped without DB_PORT), which this package's own
// tests cannot import: testdb imports database.
func instance(t *testing.T) *url.URL {
	t.Helper()
	port := os.Getenv("DB_PORT")
	if port == "" {
		t.Skip("DB_PORT is not set: these tests need the test PostgreSQL instance")
	}
	return &url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(envOr("DB_USER", "postgres"), envOr("DB_PASSWORD", "postgres")),
		Host:     envOr("DB_HOST", "127.0.0.1") + ":" + port,
		Path:     "/capsa_" + time.Now().Format("20060102T150405.000000000"),
		RawQuery: "sslmode=" + envOr("DB_SSLMODE", "disable"),
	}
}

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

// scratch is the DSN of a fresh, empty scratch database — neither extension
// created in it — dropped when the test ends.
func scratch(t *testing.T) string {
	t.Helper()
	u := instance(t)
	require.NoError(t, EnsureDatabase(t.Context(), u.String()))
	t.Cleanup(func() { dropDatabase(t, u) })
	bare(t, u.String())
	return u.String()
}

// bare takes both extensions out of the database of dsn: the state of a new
// database on a server that has the packages and nothing created in it. (The
// ParadeDB image creates both in template1, so every new database has them;
// other servers start with neither.)
func bare(t *testing.T, dsn string) {
	t.Helper()
	conn := connect(t, dsn)
	_, err := conn.Exec(t.Context(), `DROP EXTENSION IF EXISTS pg_search CASCADE`)
	require.NoError(t, err)
	_, err = conn.Exec(t.Context(), `DROP EXTENSION IF EXISTS vector CASCADE`)
	require.NoError(t, err)
	_ = conn.Close(t.Context())
}

// searchExtensionExists reports whether pg_search is created in the database
// of conn.
func searchExtensionExists(t *testing.T, conn *pgx.Conn) bool {
	t.Helper()
	var found bool
	require.NoError(t, conn.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'pg_search')`).Scan(&found))
	return found
}

// connect opens one connection to the database of dsn, closed when the test
// ends.
func connect(t *testing.T, dsn string) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

// maintenanceURL is the DSN of the "postgres" database of the scratch
// database's instance, where databases and roles are made and unmade.
func maintenanceURL(u *url.URL) string {
	m := *u
	m.Path = "/postgres"
	return m.String()
}

// exists reports whether the database of u is on the instance.
func exists(t *testing.T, u *url.URL) bool {
	t.Helper()
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, maintenanceURL(u))
	require.NoError(t, err)
	defer func() { _ = conn.Close(ctx) }()
	var found bool
	require.NoError(t, conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`,
		strings.TrimPrefix(u.Path, "/")).Scan(&found))
	return found
}

// dropDatabase removes the scratch database of u, whatever is connected to it.
func dropDatabase(t *testing.T, u *url.URL) {
	t.Helper()
	execMaintenance(t, u, "DROP DATABASE IF EXISTS "+pgx.Identifier{strings.TrimPrefix(u.Path, "/")}.Sanitize()+" WITH (FORCE)")
}

// dropRole removes the role of the instance.
func dropRole(t *testing.T, u *url.URL, role string) {
	t.Helper()
	execMaintenance(t, u, "DROP ROLE IF EXISTS "+pgx.Identifier{role}.Sanitize())
}

// execMaintenance runs one statement on the maintenance database once the test
// is over: t.Context is closed by then, and a leftover is worth a log line,
// not a failed test.
func execMaintenance(t *testing.T, u *url.URL, statement string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, maintenanceURL(u))
	if err != nil {
		t.Logf("cleanup, connect to the maintenance database: %v", err)
		return
	}
	defer func() { _ = conn.Close(context.Background()) }()
	if _, err := conn.Exec(ctx, statement); err != nil {
		t.Logf("cleanup, %s: %v", statement, err)
	}
}

// closedPortDSN is a database url on a local port with nothing listening: a
// connection to it is refused at once.
func closedPortDSN(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	_, port, err := net.SplitHostPort(l.Addr().String())
	require.NoError(t, err)
	require.NoError(t, l.Close())
	return "postgres://nobody:nothing@127.0.0.1:" + port + "/none?sslmode=disable"
}

// ---------------------------------------------------------------------------
// What the migrations left in the database
// ---------------------------------------------------------------------------

// relationExists reports whether the database of conn holds a table of that name.
func relationExists(t *testing.T, conn *pgx.Conn, table string) bool {
	t.Helper()
	var found bool
	require.NoError(t, conn.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM information_schema.tables
		WHERE table_schema = current_schema() AND table_name = $1)`, table).Scan(&found))
	return found
}

// extensionExists reports whether pgvector is created in the database of conn.
func extensionExists(t *testing.T, conn *pgx.Conn) bool {
	t.Helper()
	var found bool
	require.NoError(t, conn.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'vector')`).Scan(&found))
	return found
}

// currentVersion is the version of the last migration the binary carries:
// what a fully migrated ledger must say.
func currentVersion(t *testing.T) int64 {
	t.Helper()
	entries, err := migrations.FS.ReadDir(".")
	require.NoError(t, err)
	var current int64
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".up.sql") {
			continue
		}
		v, err := strconv.ParseInt(strings.SplitN(name, "_", 2)[0], 10, 64)
		require.NoError(t, err, name)
		current = max(current, v)
	}
	require.Positive(t, current, "the binary carries migrations")
	return current
}

// ledgerRow is the migrations ledger: golang-migrate keeps a single row, the
// version the database is at and whether that version is half-applied.
type ledgerRow struct {
	Version int64 `db:"version"`
	Dirty   bool  `db:"dirty"`
}

// ledger reads the migrations ledger of conn.
func ledger(t *testing.T, conn *pgx.Conn) ledgerRow {
	t.Helper()
	rows, err := conn.Query(t.Context(), `SELECT version AS version, dirty AS dirty FROM `+MigrationsTable)
	require.NoError(t, err)
	entries, err := pgx.CollectRows(rows, pgx.RowToStructByName[ledgerRow])
	require.NoError(t, err)
	require.Len(t, entries, 1, "the ledger is one row")
	return entries[0]
}

// ---------------------------------------------------------------------------
// database.go
// ---------------------------------------------------------------------------

func TestOpen(t *testing.T) {
	pool, err := OpenWithVector(t.Context(), scratch(t), DefaultVectorEFSearch)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	var one int
	require.NoError(t, pool.QueryRow(t.Context(), `SELECT 1`).Scan(&one), "the pool Open returns answers")
	assert.Equal(t, 1, one)
}

// A port with nothing listening is refused at once: the server learns that the
// database is unreachable without waiting out a timeout.
func TestOpenRejectsUnreachable(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	begin := time.Now()
	pool, err := OpenWithVector(ctx, closedPortDSN(t), DefaultVectorEFSearch)
	require.Error(t, err)
	assert.Nil(t, pool)
	assert.ErrorContains(t, err, "reach database:", "the url parses; what fails is reaching the database")
	assert.Less(t, time.Since(begin), 5*time.Second, "a refused connection is reported at once")
}

// An url that is not a database url is refused as such, before anything is
// reached: no pool comes back.
func TestOpenRejectsInvalidURL(t *testing.T) {
	pool, err := OpenWithVector(t.Context(), "not a database url", DefaultVectorEFSearch)
	require.Error(t, err)
	assert.Nil(t, pool)
	assert.ErrorContains(t, err, "open database:")
}

// The migrator reports an unreachable database before it touches anything.
func TestMigrateUpRejectsUnreachable(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	err := MigrateUp(ctx, closedPortDSN(t), slog.New(slog.DiscardHandler))
	require.Error(t, err)
	assert.ErrorContains(t, err, "connect for migrations:")
}

// A ledger left dirty by a run interrupted halfway is reported, never forced:
// neither the migrator nor the doctor writes to the database again.
func TestMigrateUpDirtyLedgerIsReportedNotForced(t *testing.T) {
	ctx := t.Context()
	dsn := scratch(t)
	logger := slog.New(slog.DiscardHandler)
	require.NoError(t, MigrateUp(ctx, dsn, logger))
	conn := connect(t, dsn)
	current := currentVersion(t)
	_, err := conn.Exec(ctx, `UPDATE `+MigrationsTable+` SET dirty = true`)
	require.NoError(t, err)
	dirty := ledgerRow{Version: current, Dirty: true}

	err = MigrateUp(ctx, dsn, logger)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Dirty database version", "the migrator refuses a dirty ledger")

	report, err := Doctor(ctx, dsn, true, nil, "m", nil)
	require.NoError(t, err)
	assert.False(t, report.Ready)
	schema := checkOf(t, report, "schema")
	assert.Equal(t, StatusFailed, schema.Status)
	assert.Contains(t, schema.Detail, "Dirty database version")
	assert.Contains(t, schema.Fix, "dirty")

	assert.Equal(t, dirty, ledger(t, conn), "the ledger is left as it was: someone has to look first")
}

func TestMigrateUpIdempotent(t *testing.T) {
	ctx := t.Context()
	dsn := scratch(t)
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	current := currentVersion(t)
	migrated := ledgerRow{Version: current}

	require.NoError(t, MigrateUp(ctx, dsn, logger))
	conn := connect(t, dsn)
	assert.True(t, relationExists(t, conn, "memory_bundles"), "the first run applies the schema")
	assert.True(t, relationExists(t, conn, MigrationsTable), "the ledger is the table the package names")
	assert.True(t, extensionExists(t, conn), "the first run creates pgvector")
	assert.True(t, searchExtensionExists(t, conn), "and pg_search, the word search's")
	assert.Equal(t, migrated, ledger(t, conn), "the first run takes the ledger to the last version, clean")
	assert.Contains(t, logs.String(), "schema is up to date")

	// Something written against the schema must survive the second run.
	_, err := conn.Exec(ctx, `INSERT INTO memory_bundles (slug, title) VALUES ('kept', 'Written between two runs')`)
	require.NoError(t, err)

	logs.Reset()
	require.NoError(t, MigrateUp(ctx, dsn, logger))
	assert.Equal(t, migrated, ledger(t, conn), "the second run leaves the ledger where it was")
	var kept int
	require.NoError(t, conn.QueryRow(ctx, `SELECT count(*) FROM memory_bundles WHERE slug = 'kept'`).Scan(&kept))
	assert.Equal(t, 1, kept, "the second run does not touch the tables")
	assert.Contains(t, logs.String(), "schema is up to date", "the second run reports the schema up to date")
	assert.Contains(t, logs.String(), fmt.Sprintf("version=%d", current))
	assert.Contains(t, logs.String(), "dirty=false")
}

// Replicas that start together all run the migrations: the advisory lock takes
// the turns, so the ledger ends at the last version, clean, and no starter
// reports a conflict.
func TestMigrateUpConcurrent(t *testing.T) {
	ctx := t.Context()
	dsn := scratch(t)
	logger := slog.New(slog.DiscardHandler)

	const starters = 4
	start := make(chan struct{})
	errs := make(chan error, starters)
	var wg sync.WaitGroup
	for range starters {
		wg.Go(func() {
			<-start
			errs <- MigrateUp(ctx, dsn, logger)
		})
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	conn := connect(t, dsn)
	assert.True(t, relationExists(t, conn, "memory_bundles"))
	assert.Equal(t, ledgerRow{Version: currentVersion(t)}, ledger(t, conn), "one ledger, at the last version, however many starters")
	assert.Equal(t, "v", indexValidity(t, conn, SearchIndexName), "and one valid word search index: built under the lock, once")
}

func TestEnsureDatabase(t *testing.T) {
	ctx := t.Context()
	u := instance(t)
	t.Cleanup(func() { dropDatabase(t, u) })
	name := strings.TrimPrefix(u.Path, "/")
	assert.False(t, exists(t, u), "the scratch database is fresh")

	require.NoError(t, EnsureDatabase(ctx, u.String()))
	assert.True(t, exists(t, u), "created")

	require.NoError(t, EnsureDatabase(ctx, u.String()), "a database that exists is left alone")
	assert.True(t, exists(t, u))

	var current string
	require.NoError(t, connect(t, u.String()).QueryRow(ctx, `SELECT current_database()`).Scan(&current))
	assert.Equal(t, name, current, "the new database answers")

	unnamed := *u
	unnamed.Path = ""
	err := EnsureDatabase(ctx, unnamed.String())
	require.Error(t, err)
	assert.ErrorContains(t, err, "no database name")

	// The maintenance database needs the same credentials as the rest.
	wrongPassword := *u
	wrongPassword.User = url.UserPassword(u.User.Username(), "wrong-"+u.Path)
	err = EnsureDatabase(ctx, wrongPassword.String())
	require.Error(t, err)
	assert.ErrorContains(t, err, "connect to maintenance database:")

	// An url that does not parse is refused before anything is reached.
	err = EnsureDatabase(ctx, "postgres://user@localhost/capsa%zz")
	require.Error(t, err)
	assert.ErrorContains(t, err, "parse database url:")
}

func TestMigratorDSN(t *testing.T) {
	tests := []struct {
		name      string
		dsn       string
		wantUser  string
		wantHost  string
		wantPath  string
		wantQuery url.Values
	}{
		{
			name:      "postgres url without a query",
			dsn:       "postgres://user:secret@localhost:5432/capsa",
			wantUser:  "user:secret",
			wantHost:  "localhost:5432",
			wantPath:  "/capsa",
			wantQuery: url.Values{"x-migrations-table": {MigrationsTable}},
		},
		{
			name:      "postgresql url, its parameters kept",
			dsn:       "postgresql://user:secret@localhost:5432/capsa?sslmode=disable&application_name=capsa",
			wantUser:  "user:secret",
			wantHost:  "localhost:5432",
			wantPath:  "/capsa",
			wantQuery: url.Values{"sslmode": {"disable"}, "application_name": {"capsa"}, "x-migrations-table": {MigrationsTable}},
		},
		{
			name:      "a ledger table of the url's own is replaced",
			dsn:       "postgres://user@localhost/capsa?x-migrations-table=other",
			wantUser:  "user",
			wantHost:  "localhost",
			wantPath:  "/capsa",
			wantQuery: url.Values{"x-migrations-table": {MigrationsTable}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := url.Parse(migratorDSN(tt.dsn))
			require.NoError(t, err)
			assert.Equal(t, "pgx5", got.Scheme, "the migrator's driver scheme")
			assert.Equal(t, tt.wantUser, got.User.String())
			assert.Equal(t, tt.wantHost, got.Host)
			assert.Equal(t, tt.wantPath, got.Path)
			assert.Equal(t, tt.wantQuery, got.Query())
		})
	}

	t.Run("a url that does not parse", func(t *testing.T) {
		got := migratorDSN("postgres://user:secret@localhost/capsa%zz")
		assert.True(t, strings.HasPrefix(got, "pgx5://"), got)
		assert.Contains(t, got, "x-migrations-table="+MigrationsTable)
	})
}

func TestOlder(t *testing.T) {
	tests := []struct {
		name string
		a, b string
		want bool
	}{
		{"0.6.2 is below 0.7.0", "0.6.2", "0.7.0", true},
		{"0.7.0 is not below itself", "0.7.0", "0.7.0", false},
		{"0.7.2 is below 0.7.11, as numbers and not as text", "0.7.2", "0.7.11", true},
		{"0.7.11 is not below 0.7.2", "0.7.11", "0.7.2", false},
		{"0.7.0 is below 0.8.0", "0.7.0", "0.8.0", true},
		{"0.8.0 is not below 0.7.0", "0.8.0", "0.7.0", false},
		{"0.9.9 is below 1.0", "0.9.9", "1.0", true},
		{"1.0 is not below 0.9.9", "1.0", "0.9.9", false},
		{"a missing component is zero: 0.7 is not below 0.7.0", "0.7", "0.7.0", false},
		{"a missing component is zero: 0.7.0 is not below 0.7", "0.7.0", "0.7", false},
		{"the minimum version meets itself", MinVectorVersion, MinVectorVersion, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, older(tt.a, tt.b))
		})
	}
}
