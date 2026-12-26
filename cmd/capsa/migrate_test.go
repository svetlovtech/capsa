package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// movedBases is the document's list of bases.
func movedBases(t *testing.T, doc map[string]any) []map[string]any {
	t.Helper()
	raw, ok := doc["bases"].([]any)
	require.True(t, ok, "bases: %v", doc["bases"])
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		b, ok := item.(map[string]any)
		require.True(t, ok)
		out = append(out, b)
	}
	return out
}

// capsa migrate-bases over an older installation: the setting off is refused naming it; without --yes it is a dry run
// — the plan on stdout, nothing written, exit 0; with --yes the base of the home moves into a database of its own and
// the export is the same bytes; a second run moves nothing; an unknown slug fails; --yes with --dry-run is a usage
// error.
func TestMigrateBasesCommand(t *testing.T) {
	clearSettings(t)
	home, db, dsn := teststore.StoreOnDB(t)
	dropTemplate(t, db)
	t.Cleanup(func() { dropTemplate(t, db) })
	t.Setenv(envDatabaseURL, dsn)
	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", "")
	smoke, err := filepath.Abs("../../testdata/smoke") // absolute before the first runArgs: each call changes the working directory
	require.NoError(t, err)
	export := func(name string) map[string]string {
		t.Helper()
		dir := filepath.Join(t.TempDir(), name)
		_, err := cliRun(t, "export", flagDir, dir, flagSlug, "older")
		require.NoError(t, err)
		return treeFiles(t, dir)
	}

	// An older installation: its base in the home, the setting off.
	t.Setenv("CAPSA_DATABASE_PER_BASE", "off")
	_, err = cliRun(t, "import", flagDir, smoke, flagSlug, "older", "--index=false")
	require.NoError(t, err)
	before := export("before")

	// The setting off: refused, naming the setting, exit 1 — with no line of the order, for no document answers.
	code, out := runArgs(t, "migrate-bases", "--yes")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "CAPSA_DATABASE_PER_BASE")
	assert.Empty(t, out.stdout, "no document answers a refusal")
	assert.NotContains(t, out.stderr, moveReminder)
	t.Setenv("CAPSA_DATABASE_PER_BASE", "on")

	// The dry run is the default: the plan, exit 0, and nothing written — with one line of the order before it.
	code, out = runArgs(t, "migrate-bases")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, 1, strings.Count(out.stderr+out.stdout, moveReminder), "one line says the order of the move")
	doc := oneJSONDocument(t, out)
	assert.Equal(t, false, doc["apply"])
	assert.EqualValues(t, 0, doc["moved"])
	assert.Equal(t, true, doc["complete"])
	bases := movedBases(t, doc)
	require.Len(t, bases, 1)
	assert.Equal(t, "older", bases[0]["bundle"])
	assert.Equal(t, "would_move", bases[0]["state"])
	assert.NotEmpty(t, bases[0]["database"])
	assert.Positive(t, bases[0]["rows"].(map[string]any)["concepts"])
	b, err := home.GetBundle(t.Context(), "older")
	require.NoError(t, err)
	assert.Empty(t, b.Database, "a dry run writes nothing: the registry names no database")

	// --yes and --dry-run say opposite things.
	code, _ = runArgs(t, "migrate-bases", "--yes", "--dry-run")
	assert.Equal(t, exitUsage, code)

	// A database of the name the base would take, made by no move of it: the run stops at the base — the document
	// names it under stopped, nothing moved — and the error names the database, which stands.
	planned, err := home.GetBundle(t.Context(), "older")
	require.NoError(t, err)
	taken := store.DatabaseName(planned.ID, planned.Slug)
	_, err = db.ExecContext(t.Context(), `CREATE DATABASE "`+taken+`"`)
	require.NoError(t, err)
	code, out = runArgs(t, "migrate-bases", "--yes")
	assert.Equal(t, exitFail, code, out.stderr)
	assert.Contains(t, out.stderr, taken)
	doc = oneJSONDocument(t, out)
	assert.Equal(t, true, doc["complete"], "nothing stands half-way: nothing moved")
	assert.EqualValues(t, 0, doc["moved"])
	assert.Equal(t, "older", doc["stopped"])
	var stands bool
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, taken).Scan(&stands))
	assert.True(t, stands, "the database is not dropped")
	_, err = db.ExecContext(t.Context(), `DROP DATABASE "`+taken+`" WITH (FORCE)`)
	require.NoError(t, err)

	// --yes moves the base, and the export is the same bytes — with the one line of the order again.
	code, out = runArgs(t, "migrate-bases", "--yes")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, 1, strings.Count(out.stderr+out.stdout, moveReminder), "one line says the order of the move")
	doc = oneJSONDocument(t, out)
	assert.Equal(t, true, doc["apply"])
	assert.EqualValues(t, 1, doc["moved"])
	assert.Equal(t, true, doc["complete"])
	bases = movedBases(t, doc)
	require.Len(t, bases, 1)
	assert.Equal(t, "moved", bases[0]["state"])
	assert.Positive(t, bases[0]["head"])
	b, err = home.GetBundle(t.Context(), "older")
	require.NoError(t, err)
	assert.Equal(t, bases[0]["database"], b.Database, "the registry names the database")
	// The base's database is dropped when the test ends, by a context of its own: the test's is cancelled before
	// its cleanups run, and a DROP it sent would never reach the server.
	teststore.DropDatabases(t, db, b.Database)
	assert.Equal(t, before, export("after"), "the export is the same bytes after the move")
	contents, err := home.ListConceptContents(t.Context(), "older")
	require.NoError(t, err)
	assert.Empty(t, contents, "the home holds none of the base's concepts")

	// A second run moves nothing: the base is named and left.
	code, out = runArgs(t, "migrate-bases", "--yes")
	require.Equal(t, exitOK, code, out.stderr)
	doc = oneJSONDocument(t, out)
	assert.EqualValues(t, 0, doc["moved"])
	bases = movedBases(t, doc)
	require.Len(t, bases, 1)
	assert.Equal(t, "has_database", bases[0]["state"])

	// An unknown slug fails, and names it.
	code, out = runArgs(t, "migrate-bases", "--slug", "nowhere", "--yes")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "nowhere")
	assert.Empty(t, out.stdout)
}
