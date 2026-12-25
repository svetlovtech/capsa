package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/teststore"
	"github.com/svetlovtech/capsa/okf"
)

// The bound of the build's memory, as the import and the doctor read a count against it: the measure of the page
// (the engine's notice after 13,933 tuples at 1024 wide) rounded to it; ok under the bound or where the setting
// names a size, warn past the bound with the setting empty — never a failure.
func TestIndexBuildStatus(t *testing.T) {
	const bound = indexBuildMemChunks
	assert.EqualValues(t, 14_000, bound)
	assert.Equal(t, "past about 14,000 chunks the index is built inside the server's maintenance_work_mem — "+
		"64 MB by default — and the build slows past that; CAPSA_INDEX_BUILD_MEM names more", indexBuildMemNotice)
	assert.False(t, indexBuildPast(-1), "a count that could not be read stands nowhere")
	assert.False(t, indexBuildPast(13_926))
	assert.False(t, indexBuildPast(bound), "the bound itself is not past it")
	assert.True(t, indexBuildPast(bound+1))
	for _, tt := range []struct {
		chunks   int64
		buildMem string
		want     capsa.Status
	}{
		{0, "", capsa.StatusOK},
		{bound, "", capsa.StatusOK},
		{bound + 1, "", capsa.StatusWarn},
		{50_000, "", capsa.StatusWarn},
		{bound + 1, "512MB", capsa.StatusOK},
		{50_000, "1GB", capsa.StatusOK},
	} {
		t.Run(fmt.Sprintf("%d chunks, %q", tt.chunks, tt.buildMem), func(t *testing.T) {
			assert.Equal(t, tt.want, indexBuildStatus(tt.chunks, tt.buildMem))
		})
	}
}

// growChunks makes n chunks of the base's first live concept by SQL — rows with no vector, waiting for one, after
// the last it has — as `capsa stats` counts every chunk of a base. A row is as the store writes a pending one: a
// heading, a place in the indexer's page, its words not made yet — a write of the concept reads its chunks back in
// that form, and fails on a row written in another.
func growChunks(t *testing.T, db *sql.DB, bundleID string, n int) {
	t.Helper()
	_, err := db.ExecContext(t.Context(), `INSERT INTO chunks (concept_id, ord, text, embedding, embedding_model, pending, queued, data)
		SELECT c.id, c.top + g, 'chunk ' || g, NULL::vector, NULL::text, true, c.key || ' ' || lpad((c.top + g)::text, 6, '0'),
		       jsonb_build_object('heading', '')
		FROM (SELECT p.id, p.key, COALESCE(MAX(k.ord), 0) AS top FROM concepts p LEFT JOIN chunks k ON k.concept_id = p.id
		      WHERE p.bundle_id = $1 AND p.deleted_at IS NULL GROUP BY p.id, p.key ORDER BY p.id LIMIT 1) c,
		     generate_series(1, $2::int) g`, bundleID, n)
	require.NoError(t, err)
}

// The doctor's `index_build` check, over the chunks of every base as `capsa stats` counts them: ok under the bound,
// warn past it with the setting empty — ready stands, the fix names the setting — and ok where the setting stands.
func TestDoctorNamesTheIndexBuildMemory(t *testing.T) {
	clearSettings(t)
	st, udb, dsn := teststore.StoreOnDB(t)
	t.Setenv(envDatabaseURL, dsn)

	run := func() (captured, map[string]any) {
		t.Helper()
		code, out := runArgs(t, "doctor")
		require.Equal(t, exitOK, code, out.stderr)
		got := mustJSON(t, out)
		assert.Equal(t, true, got["ready"], "the check is never a failure")
		return out, check(t, got, "index_build")
	}

	out, c := run()
	assert.Equal(t, "ok", c["status"])
	assert.Contains(t, c["detail"], "under about 14,000 chunks")
	assert.Contains(t, c["detail"], "docs/postgresql.md")
	assert.Empty(t, c["fix"])
	assert.NotContains(t, out.stderr, "index_build:")

	b, err := st.UpsertBundle(t.Context(), "kb", "kb", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	_, err = st.UpsertConceptIn(t.Context(), &store.Concept{BundleID: b.ID, Path: "notes/one", Type: okf.DocumentType,
		Title: "one", Status: "stable", Body: "a text", Content: "---\ntype: Document\n---\na text",
		ContentHash: fmt.Sprintf("%064x", 1)}, b, "seeder", store.WriteOptions{})
	require.NoError(t, err)
	growChunks(t, udb, b.ID, indexBuildMemChunks)
	_, c = run()
	assert.Equal(t, "ok", c["status"], "at the bound")
	growChunks(t, udb, b.ID, 1)
	out, c = run()
	assert.Equal(t, "warn", c["status"])
	assert.Contains(t, c["detail"], fmt.Sprintf("%d chunks stand past about 14,000 chunks", indexBuildMemChunks+1))
	assert.Contains(t, c["detail"], "CAPSA_INDEX_BUILD_MEM is empty")
	assert.Contains(t, c["detail"], "docs/postgresql.md")
	assert.Equal(t, "set CAPSA_INDEX_BUILD_MEM before the next start builds the index — a size with its unit, 512MB or 1GB; "+
		"with Docker the container's shared memory at least that size (--shm-size) — see docs/postgresql.md, "+
		"«The index of the vector search: its build's memory»", c["fix"])
	assert.Contains(t, out.stderr, "index_build: ", "a check that is not ok warns with its fix")

	t.Setenv("CAPSA_INDEX_BUILD_MEM", "512MB")
	_, c = run()
	assert.Equal(t, "ok", c["status"], "where the setting stands")
	assert.Contains(t, c["detail"], "CAPSA_INDEX_BUILD_MEM names 512MB")
	assert.Empty(t, c["fix"])
}

// The import's document names the memory of the vector index's build where the base's chunks stand past the bound —
// one object, one line on stderr, the setting's value or null — and says nothing under it, before the base has grown
// and once its chunks are gone, the setting standing or not.
func TestImportNamesTheIndexBuildMemory(t *testing.T) {
	clearSettings(t)
	st, _, dsn := teststore.StoreOnDB(t)
	t.Setenv(envDatabaseURL, dsn)
	smoke := smokeBundle(t)
	// The bundle as it stands, imported once more: the document on stdout and what went to stderr.
	importSmoke := func() (map[string]any, captured) {
		t.Helper()
		code, out := runArgs(t, cmdImport, flagDir, smoke, flagSlug, slugSmoke, "--index=false")
		require.Equal(t, exitOK, code, out.stderr)
		return mustJSON(t, out), out
	}
	silent := func(got map[string]any, out captured, when string) {
		t.Helper()
		assert.NotContains(t, got, "index_build", when)
		assert.NotContains(t, out.stderr, "index_build:", when)
	}

	got, out := importSmoke()
	silent(got, out, "a few chunks: nothing is said")

	b, err := st.GetBundle(t.Context(), slugSmoke)
	require.NoError(t, err)
	require.NotEmpty(t, b.Database, "the base lives in a database of its own")
	// The base's database is opened for a statement and closed again: no handle of the test stands on it while a
	// command runs.
	onBase := func(f func(db *sql.DB)) {
		t.Helper()
		db, err := postgres.Open(databaseOf(t, dsn, b.Database))
		require.NoError(t, err)
		defer func() { _ = db.Close() }()
		f(db)
	}
	chunks := func() (n int64) {
		onBase(func(db *sql.DB) {
			require.NoError(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM chunks`).Scan(&n))
		})
		return n
	}

	// Past the bound with the setting empty: the object and the line, the setting's value null.
	onBase(func(db *sql.DB) { growChunks(t, db, b.ID, indexBuildMemChunks) })
	n := chunks()
	require.Greater(t, n, int64(indexBuildMemChunks))
	got, out = importSmoke()
	obj, ok := got["index_build"].(map[string]any)
	require.True(t, ok, "past the bound the document names the memory")
	assert.EqualValues(t, n, obj["chunks"], "every chunk of the base, as `capsa stats` counts them")
	assert.Contains(t, obj, "build_mem")
	assert.Nil(t, obj["build_mem"], "the setting is empty: null")
	assert.Equal(t, indexBuildMemNotice, obj["notice"])
	assert.Contains(t, out.stderr, fmt.Sprintf("index_build: %d chunks; %s", n, indexBuildMemNotice))

	// The setting stands: its value is the object's, as the build sends it.
	t.Setenv("CAPSA_INDEX_BUILD_MEM", "512mb")
	got, _ = importSmoke()
	obj, ok = got["index_build"].(map[string]any)
	require.True(t, ok)
	assert.EqualValues(t, n, obj["chunks"])
	assert.Equal(t, "512MB", obj["build_mem"])

	// Under the bound again — the chunks gone — nothing is said, the setting standing or not.
	onBase(func(db *sql.DB) {
		_, err := db.ExecContext(t.Context(), `DELETE FROM chunks`)
		require.NoError(t, err)
	})
	got, out = importSmoke()
	silent(got, out, "under the bound: nothing is said")
}
