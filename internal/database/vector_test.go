package database

import (
	"bytes"
	"context"
	"log/slog"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Every pooled connection carries the vector search's settings: hnsw.ef_search
// as configured, and the iterative scan where the server's pgvector has it.
// Seen on two connections of one pool, against the server's own version.
func TestVectorSettingsOnEveryPooledConnection(t *testing.T) {
	dsn := scratch(t)
	require.NoError(t, MigrateUp(t.Context(), dsn, nil))
	conn := connect(t, dsn)
	var version string
	require.NoError(t, conn.QueryRow(t.Context(), `SELECT extversion FROM pg_extension WHERE extname = 'vector'`).Scan(&version))
	older75 := older(version, "0.8.0")
	if older75 {
		t.Logf("pgvector %s here: the iterative scan is not set on it", version)
	}

	pool, err := OpenWithVector(t.Context(), dsn, 77)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	// load is a vector expression: pgvector's settings exist in a session
	// only once its library is loaded, and until then set_config on the name
	// keeps a placeholder. The placeholder's value must become the setting's.
	load := func(c *pgx.Conn) {
		var d float32
		require.NoError(t, c.QueryRow(t.Context(), `SELECT '[1,0,0]'::halfvec <=> '[0,1,0]'::halfvec`).Scan(&d))
	}
	for range 2 {
		c, err := pool.Acquire(t.Context())
		require.NoError(t, err)
		load(c.Conn())
		var ef, scan, plans string
		require.NoError(t, c.QueryRow(t.Context(), `SHOW hnsw.ef_search`).Scan(&ef))
		require.NoError(t, c.QueryRow(t.Context(), `SHOW hnsw.iterative_scan`).Scan(&scan))
		require.NoError(t, c.QueryRow(t.Context(), `SHOW plan_cache_mode`).Scan(&plans))
		assert.Equal(t, "77", ef, "the configured width, on every connection")
		assert.Equal(t, searchPlanMode, plans, "the plan mode the word search needs, on every connection")
		if older75 {
			assert.Equal(t, "off", scan, "the server predates the setting: its default stands")
		} else {
			assert.Equal(t, "strict_order", scan, "the iterative scan, in distance order")
		}
		c.Release()
	}

	// The database's own defaults are not touched: a fresh connection
	// outside the pool still sees them.
	fresh, err := pgx.Connect(t.Context(), dsn)
	require.NoError(t, err)
	defer func() { _ = fresh.Close(context.Background()) }()
	load(fresh)
	var ef, plans string
	require.NoError(t, fresh.QueryRow(t.Context(), `SHOW hnsw.ef_search`).Scan(&ef))
	assert.Equal(t, "40", ef, "pgvector's own default stands outside the pool: per connection, never per database")
	require.NoError(t, fresh.QueryRow(t.Context(), `SHOW plan_cache_mode`).Scan(&plans))
	assert.Equal(t, "auto", plans, "and the plan mode is capsa's connections', not the database's")
}

// The iterative scan is set on pgvector 0.8.0 and newer and left alone
// before that: the setting does not exist there, and setting it would fail
// the connection.
func TestVectorSettingsAreVersionGuarded(t *testing.T) {
	for version, want := range map[string][]string{
		"0.7.0": {"SELECT set_config('hnsw.ef_search', '100', false)"},
		"0.7.4": {"SELECT set_config('hnsw.ef_search', '100', false)"},
		"":      {"SELECT set_config('hnsw.ef_search', '100', false)"}, // no extension in this database yet
		"0.8.0": {"SELECT set_config('hnsw.ef_search', '100', false)", "SELECT set_config('hnsw.iterative_scan', 'strict_order', false)"},
		"0.8.7": {"SELECT set_config('hnsw.ef_search', '100', false)", "SELECT set_config('hnsw.iterative_scan', 'strict_order', false)"},
	} {
		assert.Equal(t, want, vectorSettings(version, 100), "pgvector %q", version)
	}
	assert.Equal(t, "SELECT set_config('hnsw.ef_search', '400', false)", vectorSettings("0.7.0", 400)[0])
}

// indexValidity is pg_index's word on the vector index: "v" valid, "i"
// invalid, "" absent.
func indexValidity(t *testing.T, conn *pgx.Conn, name string) string {
	t.Helper()
	var validity *string
	err := conn.QueryRow(t.Context(), `SELECT i.indisvalid::text FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid
		WHERE c.relname = $1`, name).Scan(&validity)
	if err != nil {
		require.ErrorIs(t, err, pgx.ErrNoRows)
		return ""
	}
	return map[string]string{"true": "v", "false": "i"}[*validity]
}

// The vector index is built only when the table has grown past the
// threshold, concurrently, once; a valid index is left alone, an invalid
// one — a build that did not finish — is dropped and built again. A
// migration leaves a small table without it: exact is the right search
// there, and the planner would take the index as soon as it exists.
func TestEnsureVectorIndex(t *testing.T) {
	dsn := scratch(t)
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	require.NoError(t, MigrateUp(t.Context(), dsn, logger))
	conn := connect(t, dsn)
	assert.Equal(t, "", indexValidity(t, conn, VectorIndexName), "an empty table gets no index: exact is the right search there")
	assert.Contains(t, logs.String(), "schema is up to date")
	assert.NotContains(t, logs.String(), "building the vector index")

	// Past the threshold: built, valid, and announced.
	require.NoError(t, ensureVectorIndex(t.Context(), dsn, 0, logger))
	assert.Equal(t, "v", indexValidity(t, conn, VectorIndexName))
	assert.Contains(t, logs.String(), "building the vector index")
	assert.Contains(t, logs.String(), "vector index ready")
	logs.Reset()
	require.NoError(t, ensureVectorIndex(t.Context(), dsn, 0, logger), "a valid index is left alone")
	assert.NotContains(t, logs.String(), "building the vector index")

	// The threshold counts rows: a table below it is left as it is, even
	// with the threshold asked for after the index exists.
	require.NoError(t, ensureVectorIndex(t.Context(), dsn, 5, logger))
	assert.Equal(t, "v", indexValidity(t, conn, VectorIndexName), "an index that exists is never dropped")

	// An invalid index is a build that did not finish: made again.
	_, err := conn.Exec(t.Context(), `UPDATE pg_index SET indisvalid = false WHERE indexrelid = $1::regclass`, VectorIndexName)
	require.NoError(t, err)
	assert.Equal(t, "i", indexValidity(t, conn, VectorIndexName))
	logs.Reset()
	require.NoError(t, ensureVectorIndex(t.Context(), dsn, 0, logger))
	assert.Equal(t, "v", indexValidity(t, conn, VectorIndexName))
	assert.Contains(t, logs.String(), "vector index ready")

	// The statement is the concurrent one, over the cosine operator on the
	// half vectors, and it is the only index of that column.
	var def string
	require.NoError(t, conn.QueryRow(t.Context(), `SELECT indexdef FROM pg_indexes WHERE indexname = $1`, VectorIndexName).Scan(&def))
	assert.Equal(t, "CREATE INDEX "+VectorIndexName+" ON public.memory_chunks USING hnsw (embedding halfvec_cosine_ops)", def)
}

// The width comes from the argument, never from the environment: the
// configuration is read once, in config.go, and handed down. Zero is the
// default, as in every Config built by hand; a zero *setting* is refused
// where the setting is read (LoadConfig), not here.
func TestOpenWithVectorTakesTheWidthFromTheArgument(t *testing.T) {
	dsn := scratch(t)
	require.NoError(t, MigrateUp(t.Context(), dsn, nil))
	// efOf loads pgvector on one pooled connection and reads the width back.
	efOf := func(pool *pgxpool.Pool) string {
		c, err := pool.Acquire(t.Context())
		require.NoError(t, err)
		defer c.Release()
		var d float32
		require.NoError(t, c.QueryRow(t.Context(), `SELECT '[1,0,0]'::halfvec <=> '[0,1,0]'::halfvec`).Scan(&d))
		var ef string
		require.NoError(t, c.QueryRow(t.Context(), `SHOW hnsw.ef_search`).Scan(&ef))
		return ef
	}
	t.Setenv("CAPSA_VECTOR_EF_SEARCH", "999") // nothing reads it here
	pool, err := OpenWithVector(t.Context(), dsn, 400)
	require.NoError(t, err)
	assert.Equal(t, "400", efOf(pool))
	pool.Close()

	pool, err = OpenWithVector(t.Context(), dsn, DefaultVectorEFSearch)
	require.NoError(t, err)
	assert.Equal(t, "100", efOf(pool), "the default, when that is what the configuration says")
	pool.Close()

	pool, err = OpenWithVector(t.Context(), dsn, 0)
	require.NoError(t, err)
	assert.Equal(t, "100", efOf(pool), "zero: the default")
	pool.Close()
}

// The word search index is built at every start, whatever the table holds —
// unlike the vector index, it has no threshold, because the word search's
// operator is an error without it; concurrently, once; a valid index is left
// alone, an invalid one — a build that did not finish — is dropped and made
// again. An empty table is indexed in milliseconds.
func TestEnsureSearchIndex(t *testing.T) {
	dsn := scratch(t)
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	require.NoError(t, MigrateUp(t.Context(), dsn, logger))
	conn := connect(t, dsn)
	assert.Equal(t, "v", indexValidity(t, conn, SearchIndexName), "built by the first start, over an empty table")
	assert.Contains(t, logs.String(), "building the word search index")
	assert.Contains(t, logs.String(), "word search index ready")

	logs.Reset()
	require.NoError(t, ensureSearchIndex(t.Context(), dsn, logger), "a valid index is left alone")
	assert.NotContains(t, logs.String(), "building the word search index")
	require.NoError(t, MigrateUp(t.Context(), dsn, logger), "at the next start too")
	assert.NotContains(t, logs.String(), "building the word search index")

	// An invalid index is a build that did not finish: made again.
	_, err := conn.Exec(t.Context(), `UPDATE pg_index SET indisvalid = false WHERE indexrelid = $1::regclass`, SearchIndexName)
	require.NoError(t, err)
	assert.Equal(t, "i", indexValidity(t, conn, SearchIndexName))
	logs.Reset()
	require.NoError(t, ensureSearchIndex(t.Context(), dsn, logger))
	assert.Equal(t, "v", indexValidity(t, conn, SearchIndexName))
	assert.Contains(t, logs.String(), "word search index ready")

	// Dropped by hand: the next start builds it again, before any search.
	_, err = conn.Exec(t.Context(), `DROP INDEX `+SearchIndexName)
	require.NoError(t, err)
	assert.Equal(t, "", indexValidity(t, conn, SearchIndexName))
	require.NoError(t, ensureSearchIndex(t.Context(), dsn, logger))
	assert.Equal(t, "v", indexValidity(t, conn, SearchIndexName))

	// The statement is the concurrent one, over the columns the word search
	// reads: id for pdb.score, the join, the heading, the text it matches.
	var def string
	require.NoError(t, conn.QueryRow(t.Context(), `SELECT indexdef FROM pg_indexes WHERE indexname = $1`, SearchIndexName).Scan(&def))
	assert.Equal(t, "CREATE INDEX "+SearchIndexName+" ON public.memory_chunks USING paradedb (id, concept_id, heading, text)", def)
	var concurrent bool
	require.NoError(t, conn.QueryRow(t.Context(), `SELECT indisvalid AND NOT indisready FROM pg_index WHERE indexrelid = $1::regclass`, SearchIndexName).Scan(&concurrent))
	assert.False(t, concurrent, "valid and ready: a finished build")
}
