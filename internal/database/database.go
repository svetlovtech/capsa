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
	"os"
	"strconv"
	"strings"
	"time"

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

// VectorEFSearchEnv is the setting that says how many candidates the vector
// index walks per search (hnsw.ef_search): more is a better recall at a
// slower search. Default 100, minimum 1.
const VectorEFSearchEnv = "CAPSA_VECTOR_EF_SEARCH"

// DefaultVectorEFSearch is hnsw.ef_search when the setting is empty.
//
// 100 is the researcher's number: 83.5 % of the exact top-10 at pgvector's
// default of 40, 93.1 % at 100, 99.1 % at 400 (16,384 perturbed copies of
// real bge-m3 vectors, 760 title queries, scratch pgvector 0.8.7 —
// retrieval-cost-and-quality.md §3.B.5). Measured again on this box with a
// harder corpus (64 near-copies of each of 256 real chunk vectors, 40 real
// queries, 2026-12-03): 55.7 % / 80.2 % / 98.0 % at 40 / 100 / 400.
const DefaultVectorEFSearch = 100

// VectorIndexMinRows is the chunk count from which the HNSW index is built.
//
// Below it every search is an exact scan, which is the right default while
// it is fast: 6.2 ms over 4,096 vectors and 23.5 ms over 16,384 on this box
// (bge-m3 vectors, scratch pgvector 0.8.7, 2026-12-03), 100 % exact. The
// planner takes the index as soon as it exists — it did at 4,096 rows in
// that run — and the index answers with a recall below 1 (97 % at ef 100 on
// 4,096, 80 % on 16,384): created unconditionally, it would make every small
// corpus a little worse for a speed-up nobody notices. Past about 10^5
// chunks the exact scan is slower than an agent notices (the same 1.4 µs a
// vector, linear: ≈ 0.14 s at 10^5, ≈ 1.4 s at 10^6 — an estimate from
// those two points) and the trade is worth making. Checked at every start.
const VectorIndexMinRows = 100_000

// Open connects to the database and verifies the connection answers. Every
// pooled connection gets the vector search's settings (setVectorSettings):
// hnsw.ef_search from CAPSA_VECTOR_EF_SEARCH, and the iterative scan on
// pgvector 0.8 or newer. OpenWithVector is the same with the value given;
// the server and the CLI read the setting through the environment here
// until their callers pass the configuration's.
func Open(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	ef, err := vectorEFSearchFromEnv()
	if err != nil {
		return nil, err
	}
	return OpenWithVector(ctx, dsn, ef)
}

// OpenWithVector is Open with hnsw.ef_search set to efSearch on every
// connection.
func OpenWithVector(ctx context.Context, dsn string, efSearch int) (*pgxpool.Pool, error) {
	if efSearch < 1 {
		return nil, fmt.Errorf("hnsw.ef_search must be 1 or more, got %d", efSearch)
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		return setVectorSettings(ctx, conn, efSearch)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("reach database: %w", err)
	}
	return pool, nil
}

// vectorEFSearchFromEnv reads CAPSA_VECTOR_EF_SEARCH the way config.go
// validates it: empty is the default, anything else an integer of 1 or more.
func vectorEFSearchFromEnv() (int, error) {
	raw := strings.TrimSpace(os.Getenv(VectorEFSearchEnv))
	if raw == "" {
		return DefaultVectorEFSearch, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("%s must be an integer of 1 or more, got %q", VectorEFSearchEnv, raw)
	}
	return n, nil
}

// vectorSettings is what one connection needs for the vector search: the
// statements to run, given the server's pgvector version ("" when the
// extension is not created in this database yet — the doctor does that).
//
// hnsw.ef_search is how many candidates the index walks. On pgvector 0.8 or
// newer the iterative scan is on, in strict order: with a filter — a
// token's bundle is a few per cent of a large table — the index would hand
// back the first ef_search candidates and the filter would leave a short or
// empty page (measured: a bundle of 5 % got 1.9 rows of 10 at ef 40, 4.5 at
// ef 100; with the iterative scan 10 every time). Strict order keeps the
// answer in distance order, which `score` descending promises. On 0.7 the
// setting does not exist and is left alone: capsa's floor stays there.
//
// Per connection, never per database: capsa does not own the cluster's
// defaults.
func vectorSettings(pgvectorVersion string, efSearch int) []string {
	statements := []string{"SELECT set_config('hnsw.ef_search', '" + strconv.Itoa(efSearch) + "', false)"}
	if !older(pgvectorVersion, "0.8.0") { // the server is 0.8.0 or newer
		statements = append(statements, "SELECT set_config('hnsw.iterative_scan', 'strict_order', false)")
	}
	return statements
}

// setVectorSettings applies vectorSettings on one pooled connection.
func setVectorSettings(ctx context.Context, conn *pgx.Conn, efSearch int) error {
	var version *string
	if err := conn.QueryRow(ctx, `SELECT extversion FROM pg_extension WHERE extname = 'vector'`).Scan(&version); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("pgvector version: %w", err)
	}
	current := ""
	if version != nil {
		current = *version
	}
	for _, stmt := range vectorSettings(current, efSearch) {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("vector search settings: %w", err)
		}
	}
	return nil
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
	version, dirty, err := m.Version()
	if err != nil {
		logger.Info("capsa: schema is empty")
		return nil
	}
	logger.Info("capsa: schema is up to date", "version", uint64(version), "dirty", dirty)
	// The vector index is not in the ledger: CREATE INDEX CONCURRENTLY
	// cannot run inside the transaction a migration file is, and a build
	// that is interrupted must not leave the ledger dirty with the column
	// already committed. It is idempotent instead: at every start it is
	// built when the table is large enough and is not there, and left
	// alone otherwise.
	return ensureVectorIndex(ctx, dsn, VectorIndexMinRows, logger)
}

// VectorIndexName is the HNSW index over the chunk vectors, built once the
// table has grown past VectorIndexMinRows.
const VectorIndexName = "memory_chunks_embedding_hnsw"

// ensureVectorIndex builds the HNSW index over memory_chunks.embedding when
// the table holds minRows chunks or more and no valid index is there. The
// build is CONCURRENTLY: reads and writes go on under it (other replicas
// keep serving, with exact searches until it is done), and this start waits
// for it once — 0.54 ms a vector on this box (8.7 s for 16,384 plain, 9.4 s
// concurrently; 2.2 s and 1.7 s for 4,096; bge-m3 vectors, scratch pgvector
// 0.8.7, 2026-12-03), so about a minute at 10^5 and nine minutes at 10^6
// (estimates, linear). An index that is not valid is a build that was
// cancelled: dropped and built again. Nothing is built on a replica.
func ensureVectorIndex(ctx context.Context, dsn string, minRows int, logger *slog.Logger) error {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return fmt.Errorf("connect for the vector index: %w", err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	var inRecovery bool
	if err := conn.QueryRow(ctx, `SELECT pg_is_in_recovery()`).Scan(&inRecovery); err != nil {
		return fmt.Errorf("vector index: %w", err)
	}
	if inRecovery {
		return nil
	}
	state, err := vectorIndexState(ctx, conn)
	if err != nil {
		return err
	}
	if state == indexValid {
		return nil
	}
	if state == indexInvalid {
		if _, err := conn.Exec(ctx, `DROP INDEX CONCURRENTLY IF EXISTS `+VectorIndexName); err != nil {
			return fmt.Errorf("drop the invalid vector index: %w", err)
		}
	}
	// reltuples is the planner's estimate (free); a table never analysed
	// has none, and is then counted.
	rows, err := tableRows(ctx, conn, "memory_chunks")
	if err != nil {
		return err
	}
	if rows < int64(minRows) {
		return nil
	}
	started := time.Now()
	logger.Info("capsa: building the vector index; searches are exact meanwhile", "index", VectorIndexName, "chunks", rows)
	if _, err := conn.Exec(ctx, `CREATE INDEX CONCURRENTLY IF NOT EXISTS `+VectorIndexName+`
		ON memory_chunks USING hnsw (embedding halfvec_cosine_ops)`); err != nil {
		return fmt.Errorf("build the vector index: %w", err)
	}
	logger.Info("capsa: vector index ready", "index", VectorIndexName, "chunks", rows, "elapsed", time.Since(started).Round(time.Millisecond))
	return nil
}

// indexState is what pg_index says of the vector index.
type indexState int

const (
	indexAbsent  indexState = iota
	indexValid              // built, and usable
	indexInvalid            // left by a build that did not finish
)

func vectorIndexState(ctx context.Context, conn *pgx.Conn) (indexState, error) {
	var valid *bool
	err := conn.QueryRow(ctx, `SELECT i.indisvalid FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid
		WHERE c.relname = $1`, VectorIndexName).Scan(&valid)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return indexAbsent, nil
	case err != nil:
		return indexAbsent, fmt.Errorf("vector index state: %w", err)
	case *valid:
		return indexValid, nil
	}
	return indexInvalid, nil
}

// tableRows is how many rows a table holds by the planner's estimate, counted
// when there is none yet.
func tableRows(ctx context.Context, conn *pgx.Conn, table string) (int64, error) {
	var estimate float64
	if err := conn.QueryRow(ctx, `SELECT reltuples::float8 FROM pg_class WHERE relname = $1`, table).Scan(&estimate); err != nil {
		return 0, fmt.Errorf("size of %s: %w", table, err)
	}
	if estimate > 0 {
		return int64(estimate), nil
	}
	var n int64
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM `+pgx.Identifier{table}.Sanitize()).Scan(&n); err != nil {
		return 0, fmt.Errorf("count %s: %w", table, err)
	}
	return n, nil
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
		if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "42P04" { // duplicate_database: created meanwhile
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
