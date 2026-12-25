package main

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	_ "github.com/jackc/pgx/v5/stdlib" // the "pgx" driver, for the role's probe
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// analyzeTables are the tables the import's document and the store's call are pinned on, here by
// their names as the searches' plans read them.
var analyzeTables = []string{"chunks", "concepts", "bundles", "tags", "concept_tags"}

// analyzeStat reads what pg_stat_user_tables holds for a table: when it was analyzed last. The answer
// is read the moment the command answered, so autovacuum's timing is not what is pinned.
func analyzeStat(t *testing.T, db *sql.DB, table string) sql.NullTime {
	t.Helper()
	var last sql.NullTime
	err := db.QueryRowContext(t.Context(),
		`SELECT last_analyze FROM pg_stat_user_tables WHERE relname = $1`, table).Scan(&last)
	require.NoError(t, err, table)
	return last
}

// dropRole takes a role the test made away: what it was granted in the test database first — a
// grant names the role, and the server refuses to drop it while one stands — then the role itself.
// A cleanup reports each refusal and goes on to its next statement.
func dropRole(t *testing.T, db *sql.DB, role string) {
	t.Helper()
	_, err := db.ExecContext(context.Background(), `DROP OWNED BY `+role)
	assert.NoError(t, err, "drop what the role was granted in the test database: %s", role)
	_, err = db.ExecContext(context.Background(), `DROP ROLE `+role)
	assert.NoError(t, err, "drop the role %s", role)
}

// `capsa import` that created a concept ends with the statistics the searches' plans read made
// fresh: the document says `analyzed`, and the tables are fresh the moment it answered. The round
// trip stays byte for byte. The same files again change nothing: no statistics are made, and the
// document says so.
func TestImportMakesTheSearchStatisticsFresh(t *testing.T) {
	clearSettings(t)
	smoke := smokeBundle(t) // before the first runArgs: each call changes the working directory
	_, db, dsn := teststore.StoreOnDB(t, store.VectorDim)
	t.Setenv(envDatabaseURL, dsn)

	code, out := runArgs(t, cmdImport, flagDir, smoke, flagSlug, slugSmoke, "--index=false")
	require.Equal(t, exitOK, code, out.stderr)
	got := oneJSONDocument(t, out)
	assert.EqualValues(t, 3, got["created"])
	assert.Equal(t, true, got["analyzed"], "the import changed concepts: the statistics follow it")
	// last_analyze is pinned here; n_mod_since_analyze is pinned at the store's own test — the
	// counters of a process's other backends reach the collector in no order of the command's,
	// and a lagging delta is the collector's timing, not the import's.
	for _, table := range analyzeTables {
		last := analyzeStat(t, db, table)
		assert.True(t, last.Valid, "last_analyze is set for %s", table)
	}

	// The round trip is byte for byte, as without the statistics: export gives the files back unchanged.
	mirror := filepath.Join(t.TempDir(), "mirror")
	code, out = runArgs(t, cmdExport, flagSlug, slugSmoke, flagDir, mirror)
	require.Equal(t, exitOK, code, out.stderr)
	for _, rel := range []string{"concepts/deploys.md", "concepts/harbor-lighthouse.md", "concepts/telemetry-pipeline.md"} {
		want, err := os.ReadFile(filepath.Join(smoke, filepath.FromSlash(rel)))
		require.NoError(t, err, rel)
		back, err := os.ReadFile(filepath.Join(mirror, filepath.FromSlash(rel)))
		require.NoError(t, err, rel)
		assert.Equal(t, string(want), string(back), rel)
	}

	// The same files again: nothing changed, no ANALYZE runs, and last_analyze stays where it was.
	before := make([]sql.NullTime, len(analyzeTables))
	for i, table := range analyzeTables {
		before[i] = analyzeStat(t, db, table)
	}
	code, out = runArgs(t, cmdImport, flagDir, smoke, flagSlug, slugSmoke, "--index=false")
	require.Equal(t, exitOK, code, out.stderr)
	got = oneJSONDocument(t, out)
	assert.EqualValues(t, 3, got["unchanged"])
	assert.Equal(t, false, got["analyzed"], "nothing changed: no statistics were made")
	for i, table := range analyzeTables {
		after := analyzeStat(t, db, table)
		assert.Equal(t, before[i], after, "last_analyze of %s is where it was", table)
	}
}

// `capsa index` that embedded a chunk ends with the statistics made fresh; a pass that embedded
// nothing runs none. Both documents say which.
func TestIndexMakesTheSearchStatisticsFresh(t *testing.T) {
	clearSettings(t)
	scratch(t)
	dir := longBundle(t) // before the first runArgs: each call changes the working directory
	endpoint := embeddingsServer(t)
	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", endpoint.URL+"/v1")
	t.Setenv(envEmbeddingsModel, "bge-m3")
	t.Setenv("CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", "")

	code, out := runArgs(t, cmdImport, flagDir, dir, flagSlug, "long", "--index=false")
	require.Equal(t, exitOK, code, out.stderr)
	got := oneJSONDocument(t, out)
	assert.EqualValues(t, 1, got["created"])
	assert.Equal(t, true, got["analyzed"])

	// The pass embeds what the import left: it ends with the statistics made fresh, after the
	// embeddings' own writes.
	code, out = runArgs(t, keyIndex)
	require.Equal(t, exitOK, code, out.stderr)
	got = oneJSONDocument(t, out)
	assert.Greater(t, got["embedded"], float64(0))
	assert.Equal(t, true, got["analyzed"], "the pass embedded chunks: the statistics follow it")

	// Nothing pending any more: the pass runs none, and says so.
	code, out = runArgs(t, keyIndex)
	require.Equal(t, exitOK, code, out.stderr)
	got = oneJSONDocument(t, out)
	assert.EqualValues(t, 0, got["embedded"])
	assert.Equal(t, false, got["analyzed"], "nothing changed: no statistics were made")
}

// A role that owns no table and is no member of pg_maintain: the import answers its document with
// `analyzed: false`, says once on stderr what to run as the owner — the server's class of the
// refusal, never a name — and exits 0: the import is done.
func TestImportAnswersDeniedStatisticsAndExitsZero(t *testing.T) {
	clearSettings(t)
	// The home alone: the role's grants are on the home's tables, where the base lives with the setting off.
	t.Setenv("CAPSA_DATABASE_PER_BASE", "off")
	smoke := smokeBundle(t) // before the first runArgs: each call changes the working directory
	// The store is opened at the shipped width first, so the vector index stands: the role's start
	// finds it and builds nothing — the refusal is the ANALYZE's alone.
	_, db, dsn := teststore.StoreOnDB(t, store.VectorDim)
	ctx := t.Context()
	const role = "capsa_no_analyze"
	_, err := db.ExecContext(ctx, `DROP ROLE IF EXISTS `+role)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `CREATE ROLE `+role+` LOGIN`)
	require.NoError(t, err)
	t.Cleanup(func() { dropRole(t, db, role) })
	for _, grant := range []string{
		`GRANT USAGE ON SCHEMA public TO ` + role,
		`GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO ` + role,
		`GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO ` + role,
	} {
		_, err = db.ExecContext(ctx, grant)
		require.NoError(t, err)
	}
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	u.User = url.User(role)
	t.Setenv(envDatabaseURL, u.String())
	// A server adopted by its address may authenticate by a password the role was not given; the
	// spawned and container ones trust. A skip is counted, never a pass.
	probe, err := sql.Open("pgx", u.String())
	require.NoError(t, err)
	if err := probe.PingContext(ctx); err != nil {
		t.Skipf("the server does not admit the role the test made, an adopted server's auth: %v", err)
	}
	require.NoError(t, probe.Close())

	code, out := runArgs(t, cmdImport, flagDir, smoke, flagSlug, slugSmoke, "--index=false")
	require.Equal(t, exitOK, code, "the import is done whatever the statistics' answer")
	got := oneJSONDocument(t, out)
	assert.EqualValues(t, 3, got["created"], "the import stored the bundle")
	assert.Equal(t, false, got["analyzed"])
	assert.Contains(t, out.stderr, "the search statistics were not refreshed")
	assert.Contains(t, out.stderr, "run it as the owner of the store's tables")
	assert.NotContains(t, out.stderr, role, "never a name in the note")
	assert.NotContains(t, out.stdout, "statistics", "the note is stderr's, never the document's")
}

// A step after the import's writes fails — the sidecar cannot be opened: what the import committed
// has its statistics made fresh all the same, for a retry that finds nothing changed runs none. The
// step's error is the command's, and the document says it beside `analyzed`.
func TestImportRefreshesTheStatisticsWhenAVectorsStepFails(t *testing.T) {
	clearSettings(t)
	_, db, dsn := teststore.StoreOnDB(t, store.VectorDim)
	t.Setenv(envDatabaseURL, dsn)
	// An endpoint is named, so the object carries the counts; the indexing step is left out and the sidecar's
	// fails before a text is read: nothing is sent.
	endpoint, _ := countingProvider(t)
	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", endpoint.URL+"/v1")
	t.Setenv(envEmbeddingsModel, "bge-m3")
	t.Setenv("CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", "")

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "note.md"), []byte("---\ntype: Note\n---\n\nA body of a few words.\n"), 0o600))
	require.NoError(t, os.Mkdir(filepath.Join(dir, ".capsa"), 0o700))
	// A link to itself: no open resolves it.
	if err := os.Symlink(filepath.Base(service.VectorsFile), filepath.Join(dir, service.VectorsFile)); err != nil {
		t.Skipf("a symbolic link is not made here: %v", err)
	}

	code, out := runArgs(t, cmdImport, flagDir, dir, flagSlug, "loop", "--index=false")
	require.Equal(t, exitFail, code, out.stderr)
	got := oneJSONDocument(t, out)
	assert.EqualValues(t, 1, got["created"])
	assert.Equal(t, true, got["analyzed"], "the import's writes are made fresh whatever the later step did")
	assert.NotEmpty(t, got["error"], "the step's error is in the document")
	// The step that failed stored pages of the sidecar before it stopped, maybe: the document's two pending
	// counts are read after it, and say one thing.
	emb, ok := got["embeddings"].(map[string]any)
	require.True(t, ok, "the document carries the object: %v", got)
	assert.Contains(t, emb, "pending")
	assert.Equal(t, got["pending_chunks"], emb["pending"], "pending_chunks and embeddings.pending are counted alike")
	for _, table := range analyzeTables {
		assert.True(t, analyzeStat(t, db, table).Valid, "last_analyze is set for %s", table)
	}

	// The same file again, the sidecar gone: nothing changed, no statistics are made — those of the
	// first run stand.
	require.NoError(t, os.Remove(filepath.Join(dir, service.VectorsFile)))
	before := make([]sql.NullTime, len(analyzeTables))
	for i, table := range analyzeTables {
		before[i] = analyzeStat(t, db, table)
	}
	code, out = runArgs(t, cmdImport, flagDir, dir, flagSlug, "loop", "--index=false")
	require.Equal(t, exitOK, code, out.stderr)
	got = oneJSONDocument(t, out)
	assert.EqualValues(t, 1, got["unchanged"])
	assert.Equal(t, false, got["analyzed"], "nothing changed: no statistics were made")
	for i, table := range analyzeTables {
		assert.Equal(t, before[i], analyzeStat(t, db, table), "last_analyze of %s is where it was", table)
	}
}

// `capsa index` that normalised chunks and then ended in an error — no embeddings endpoint — has
// its writes made fresh all the same, for a retry finds nothing pending and would run none. The
// pass's error is the command's.
func TestIndexRefreshesTheStatisticsWhenThePassEndsInAnError(t *testing.T) {
	clearSettings(t)
	_, db, dsn := teststore.StoreOnDB(t, store.VectorDim)
	t.Setenv(envDatabaseURL, dsn)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "note.md"), []byte("---\ntype: Note\n---\n\nA body of a few words.\n"), 0o600))

	// The normalisation off: the import leaves its chunks waiting for it. On again, the pass makes
	// them before it ends in the error.
	t.Setenv("CAPSA_FTS_NORM", "0")
	code, out := runArgs(t, cmdImport, flagDir, dir, flagSlug, "norm", "--index=false")
	require.Equal(t, exitOK, code, out.stderr)
	require.NoError(t, os.Unsetenv("CAPSA_FTS_NORM"))
	before := make([]sql.NullTime, len(analyzeTables))
	for i, table := range analyzeTables {
		before[i] = analyzeStat(t, db, table)
	}

	code, out = runArgs(t, keyIndex)
	require.Equal(t, exitFail, code, out.stderr)
	got := oneJSONDocument(t, out)
	assert.Greater(t, got["normalised_words"], float64(0))
	assert.Equal(t, true, got["analyzed"], "the pass's writes are made fresh whatever its end was")
	for i, table := range analyzeTables {
		after := analyzeStat(t, db, table)
		require.True(t, before[i].Valid && after.Valid, "last_analyze of %s is set before and after", table)
		assert.True(t, after.Time.After(before[i].Time), "last_analyze of %s is later than the import's", table)
	}
}
