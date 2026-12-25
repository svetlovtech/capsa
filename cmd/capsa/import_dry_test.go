package main

import (
	"database/sql"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// plainName is a table's or a sequence's name as the catalog holds it: letters, digits and underscores.
var plainName = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

// storeState is what the database holds: a row count a table, and the last value of every sequence. A run
// that writes nothing leaves it as it was, counter and all.
func storeState(t *testing.T, db *sql.DB) map[string]int64 {
	t.Helper()
	state := map[string]int64{}
	for _, name := range tableNames(t, db) {
		require.True(t, plainName.MatchString(name), name)
		var n int64
		require.NoError(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM `+name).Scan(&n))
		state[name] = n
	}
	for name, last := range sequenceValues(t, db) {
		state["sequence "+name] = last
	}
	return state
}

// tableNames is every table of the public schema, by name.
func tableNames(t *testing.T, db *sql.DB) []string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `SELECT tablename FROM pg_tables WHERE schemaname = 'public' ORDER BY tablename`)
	require.NoError(t, err)
	defer rows.Close()
	var tables []string
	for rows.Next() {
		var name string
		require.NoError(t, rows.Scan(&name))
		tables = append(tables, name)
	}
	require.NoError(t, rows.Err())
	return tables
}

// sequenceValues is the last value of every sequence of the public schema that was read from.
func sequenceValues(t *testing.T, db *sql.DB) map[string]int64 {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `SELECT sequencename, last_value FROM pg_sequences WHERE schemaname = 'public' ORDER BY sequencename`)
	require.NoError(t, err)
	defer rows.Close()
	values := map[string]int64{}
	for rows.Next() {
		var name string
		var last sql.NullInt64
		require.NoError(t, rows.Scan(&name, &last))
		if last.Valid {
			values[name] = last.Int64
		}
	}
	require.NoError(t, rows.Err())
	return values
}

// copyBundle is a bundle directory of the test's own, writable.
func copyBundle(t *testing.T, from string) string {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, filepath.WalkDir(from, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		to := filepath.Join(root, rel)
		if d.IsDir() {
			return os.MkdirAll(to, 0o755)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(to, raw, 0o644)
	}))
	return root
}

func pathsOf(t *testing.T, got map[string]any, list string) []string {
	t.Helper()
	named, ok := got["paths"].(map[string]any)[list].(map[string]any)
	require.True(t, ok, list)
	raw, _ := named["paths"].([]any)
	out := make([]string, 0, len(raw))
	for _, p := range raw {
		s, _ := p.(string)
		out = append(out, s)
	}
	return out
}

// `capsa import --dry-run` is the import read as a plan: every file by what the import does with it,
// and nothing written — no concept, no chunk, no audit row, no prune, no request to the embeddings
// endpoint. It exits 1 when something would change and 0 when nothing would.
func TestImportDryRunListsWhatItWouldChangeAndWritesNothing(t *testing.T) {
	clearSettings(t)
	_, db, dsn := teststore.StoreOnDB(t)
	t.Setenv(envDatabaseURL, dsn)
	// An endpoint nobody may ask: a plan embeds nothing, whatever --index says.
	asks := 0
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asks++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(endpoint.Close)
	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", endpoint.URL+"/v1")
	t.Setenv(envEmbeddingsModel, "bge-m3")
	t.Setenv("CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", "")
	dir := copyBundle(t, smokeBundle(t)) // before the first runArgs: each call changes the working directory
	dry := []string{cmdImport, flagDir, dir, flagSlug, slugSmoke, "--dry-run"}
	note := "a dry run writes nothing: every table and every counter as it was"
	dryRun := func(t *testing.T, more ...string) (int, captured) {
		t.Helper()
		return runArgs(t, append(slices.Clone(dry), more...)...)
	}

	// An empty store: everything would be created.
	before := storeState(t, db)
	code, out := dryRun(t)
	assert.Equal(t, exitFail, code, "something would change; the document is on stdout all the same: %s", out.stderr)
	got := oneJSONDocument(t, out)
	assert.Equal(t, true, got["dry_run"])
	assert.EqualValues(t, 3, got["concepts"])
	assert.EqualValues(t, 3, got["created"])
	assert.EqualValues(t, 0, got["updated"])
	assert.EqualValues(t, 0, got["unchanged"])
	assert.EqualValues(t, 0, got["removed"])
	assert.EqualValues(t, 0, got["claimed_left"])
	assert.EqualValues(t, 0, got["excluded"])
	assert.Equal(t, true, got["complete"])
	lint, _ := got["lint"].(map[string]any)
	assert.EqualValues(t, 0, lint["errors"], "the lint runs as an import's does, and is in the document")
	assert.EqualValues(t, 0, lint["warnings"])
	assert.ElementsMatch(t, []string{"concepts/deploys", "concepts/harbor-lighthouse", "concepts/telemetry-pipeline"}, pathsOf(t, got, "created"))
	assert.Empty(t, pathsOf(t, got, "updated"))
	assert.NotContains(t, got, "record", "a bundle that is not there is created by its first concept: no record of its own is written")
	assert.Contains(t, out.stderr, "nothing was written")
	assert.Contains(t, out.stderr, "3 concept(s) would change")
	assert.Equal(t, before, storeState(t, db), note)
	assert.Zero(t, asks, "no embeddings request")

	// The import, then the same directory again: nothing would change.
	code, out = runArgs(t, cmdImport, flagDir, dir, flagSlug, slugSmoke, "--index=false")
	require.Equal(t, exitOK, code, out.stderr)
	before = storeState(t, db)
	code, out = dryRun(t)
	assert.Equal(t, exitOK, code, "nothing would change: %s", out.stderr)
	got = oneJSONDocument(t, out)
	assert.EqualValues(t, 0, got["created"])
	assert.EqualValues(t, 0, got["updated"])
	assert.EqualValues(t, 3, got["unchanged"])
	assert.Empty(t, pathsOf(t, got, "created"))
	assert.ElementsMatch(t, []string{"concepts/deploys", "concepts/harbor-lighthouse", "concepts/telemetry-pipeline"}, pathsOf(t, got, "unchanged"))
	assert.Equal(t, before, storeState(t, db), note)
	assert.Zero(t, asks)

	// --exclude leaves a file out: counted, as the import counts it.
	code, out = dryRun(t, "--exclude", "concepts/deploys.md")
	assert.Equal(t, exitOK, code, out.stderr)
	got = oneJSONDocument(t, out)
	assert.EqualValues(t, 2, got["concepts"])
	assert.EqualValues(t, 1, got["excluded"])
	assert.EqualValues(t, 2, got["unchanged"])
	assert.Equal(t, before, storeState(t, db), note)

	// The prune rule stands under the flag, as it does beside it.
	code, _ = dryRun(t, "--exclude", "concepts/deploys.md", "--prune")
	assert.Equal(t, exitUsage, code)

	// One file changed: one would be updated.
	deploys := filepath.Join(dir, "concepts", "deploys.md")
	raw, err := os.ReadFile(deploys)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(deploys, append(raw, "\nA line more.\n"...), 0o644))
	code, out = dryRun(t)
	assert.Equal(t, exitFail, code, out.stderr)
	got = oneJSONDocument(t, out)
	assert.EqualValues(t, 0, got["created"])
	assert.EqualValues(t, 1, got["updated"])
	assert.EqualValues(t, 2, got["unchanged"])
	assert.Equal(t, []string{"concepts/deploys"}, pathsOf(t, got, "updated"))
	assert.Equal(t, before, storeState(t, db), note)

	// --prune on a directory that lost a file: the path is listed, and nothing is deleted.
	harbor := filepath.Join(dir, "concepts", "harbor-lighthouse.md")
	require.NoError(t, os.Remove(harbor))
	code, out = dryRun(t, "--prune")
	assert.Equal(t, exitFail, code, out.stderr)
	got = oneJSONDocument(t, out)
	assert.EqualValues(t, 1, got["removed"])
	assert.Equal(t, map[string]any{"of": float64(3), "deleted": float64(1)}, got["prune"])
	assert.Equal(t, []string{"concepts/harbor-lighthouse"}, pathsOf(t, got, "pruned"))
	assert.Empty(t, pathsOf(t, got, "refused"))
	assert.Equal(t, before, storeState(t, db), note)
	// --yes beside the dry run: the same plan, and still nothing written.
	ycode, yout := dryRun(t, "--prune", "--yes")
	assert.Equal(t, exitFail, ycode, yout.stderr)
	assert.Equal(t, got, oneJSONDocument(t, yout))
	assert.Equal(t, before, storeState(t, db), note)

	// Above a tenth the prune would be refused: the plan says so, as the import's document does.
	telemetry := filepath.Join(dir, "concepts", "telemetry-pipeline.md")
	require.NoError(t, os.Remove(telemetry))
	code, out = dryRun(t, "--prune")
	assert.Equal(t, exitFail, code, out.stderr)
	got = oneJSONDocument(t, out)
	assert.EqualValues(t, 0, got["removed"])
	assert.Equal(t, map[string]any{"would_delete": float64(2), "of": float64(3), "deleted": float64(0), "needs_yes": true}, got["prune"])
	assert.ElementsMatch(t, []string{"concepts/harbor-lighthouse", "concepts/telemetry-pipeline"}, pathsOf(t, got, "refused"))
	assert.Empty(t, pathsOf(t, got, "pruned"))
	assert.Contains(t, out.stderr, "prune would delete 2 of 3 concepts")
	assert.Contains(t, out.stderr, "concepts/harbor-lighthouse")
	assert.Equal(t, before, storeState(t, db), note)
	// --yes takes them: two would go.
	code, out = dryRun(t, "--prune", "--yes")
	assert.Equal(t, exitFail, code, out.stderr)
	got = oneJSONDocument(t, out)
	assert.EqualValues(t, 2, got["removed"])
	assert.Equal(t, map[string]any{"of": float64(3), "deleted": float64(2)}, got["prune"])
	assert.ElementsMatch(t, []string{"concepts/harbor-lighthouse", "concepts/telemetry-pipeline"}, pathsOf(t, got, "pruned"))
	assert.Equal(t, before, storeState(t, db), note)
	assert.Zero(t, asks, "no embeddings request in any dry run")

	// The import itself then does what the plan said.
	code, out = runArgs(t, cmdImport, flagDir, dir, flagSlug, slugSmoke, "--prune", "--yes", "--index=false")
	require.Equal(t, exitOK, code, out.stderr)
	done := mustJSON(t, out)
	for _, key := range []string{"created", "updated", "unchanged", "removed"} {
		assert.EqualValues(t, got[key], done[key], key)
	}
}

// A list of the plan names at most pruneNamed paths and counts the rest.
func TestImportDryRunCapsItsLists(t *testing.T) {
	clearSettings(t)
	_, _, dsn := teststore.StoreOnDB(t)
	t.Setenv(envDatabaseURL, dsn)
	root := t.TempDir()
	for i := range 25 {
		require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, "notes", letter(i)+".md"),
			[]byte("---\ntype: Note\ntitle: A note "+letter(i)+"\n---\n# A note\n\nText.\n"), 0o644))
	}
	code, out := runArgs(t, cmdImport, flagDir, root, flagSlug, "many", "--dry-run")
	assert.Equal(t, exitFail, code, out.stderr)
	got := oneJSONDocument(t, out)
	assert.EqualValues(t, 25, got["created"])
	assert.Len(t, pathsOf(t, got, "created"), 20)
	named := got["paths"].(map[string]any)["created"].(map[string]any)
	assert.EqualValues(t, 5, named["more"])
	assert.NotContains(t, got["paths"].(map[string]any)["updated"].(map[string]any), "more", "nothing more: the key is absent")
}

// letter is a one-letter name for a file of a bundle built for a bound.
func letter(i int) string { return string(rune('a' + i)) }

// A claimed task is its holder's: the plan counts what the import would leave alone, a file under a
// live lease when --yes would take it, and a held task a prune may not take back.
func TestImportDryRunCountsAClaimedTask(t *testing.T) {
	clearSettings(t)
	// The home alone: the worker claims the task through a service on the home's store, and the plan is held to the
	// home's tables, where the base lives with the setting off.
	t.Setenv("CAPSA_DATABASE_PER_BASE", "off")
	st, db, dsn := teststore.StoreOnDB(t)
	t.Setenv(envDatabaseURL, dsn)
	root := t.TempDir()
	write := func(rel, content string) {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, filepath.FromSlash(rel))), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, filepath.FromSlash(rel)), []byte(content), 0o644))
	}
	task := "---\ntype: Task\ntitle: Held\nstatus: open\n---\n# Held\n\nDo it.\n"
	write("tasks/held.md", task)
	write("notes/fact.md", "---\ntype: Note\ntitle: Fact\n---\n# Fact\n\nA fact.\n")
	code, _ := runArgs(t, cmdImport, flagDir, root, flagSlug, "kb", "--index=false")
	require.Equal(t, exitOK, code)
	dry := []string{cmdImport, flagDir, root, flagSlug, "kb", "--dry-run"}
	note := "a dry run writes nothing: every table and every counter as it was"
	dryRun := func(t *testing.T, more ...string) (int, captured) {
		t.Helper()
		return runArgs(t, append(slices.Clone(dry), more...)...)
	}

	// A worker claims the task through the service the CLI runs on.
	svc := service.New(st, nil, slog.New(slog.DiscardHandler), service.Config{})
	plain, _, err := svc.Tokens().CreateToken(t.Context(), "test", "worker", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	worker, err := svc.Tokens().Authenticate(t.Context(), plain)
	require.NoError(t, err)
	_, err = svc.ClaimTask(t.Context(), worker, "kb", "tasks/held", "")
	require.NoError(t, err)

	// The claim changed the task in capsa and the file did not: kept.
	before := storeState(t, db)
	code, out := dryRun(t)
	assert.Equal(t, exitOK, code, out.stderr)
	got := oneJSONDocument(t, out)
	assert.EqualValues(t, 1, got["kept"])
	assert.EqualValues(t, 0, got["claimed_left"])
	assert.Equal(t, before, storeState(t, db), note)

	// Both changed: a conflict without --yes, and with it a file the lease keeps the import from.
	write("tasks/held.md", task+"\nChanged in the file too.\n")
	code, out = dryRun(t)
	assert.Equal(t, exitOK, code, out.stderr)
	got = oneJSONDocument(t, out)
	assert.EqualValues(t, 1, got["conflicts"])
	assert.EqualValues(t, 0, got["claimed_left"])
	assert.Equal(t, []string{"tasks/held"}, pathsOf(t, got, "conflicts"))
	before = storeState(t, db)
	code, out = dryRun(t, "--yes")
	assert.Equal(t, exitOK, code, "nothing would be written: the lease refuses the file; %s", out.stderr)
	got = oneJSONDocument(t, out)
	assert.EqualValues(t, 1, got["claimed_left"])
	assert.EqualValues(t, 0, got["updated"])
	assert.Equal(t, []string{"tasks/held"}, pathsOf(t, got, "claimed_left"))
	assert.Equal(t, before, storeState(t, db), note)
	assert.NotContains(t, out.stdout, "Do it.", "a path names no body")

	// The directory loses the task: the prune may not take back a held task.
	require.NoError(t, os.Remove(filepath.Join(root, "tasks", "held.md")))
	code, out = dryRun(t, "--prune")
	assert.Equal(t, exitOK, code, out.stderr)
	got = oneJSONDocument(t, out)
	assert.EqualValues(t, 0, got["removed"])
	assert.EqualValues(t, 0, got["claimed_left"])
	assert.Equal(t, []string{"tasks/held"}, pathsOf(t, got, "kept_native"))
	assert.Equal(t, map[string]any{"of": float64(1), "deleted": float64(0), "kept_native": float64(1)}, got["prune"])
	assert.Equal(t, before, storeState(t, db), note)
}

// The plan's document is the import's shape, with what makes it a plan.
func TestImportDryRunDocumentIsTheImportsShape(t *testing.T) {
	clearSettings(t)
	_, _, dsn := teststore.StoreOnDB(t)
	t.Setenv(envDatabaseURL, dsn)
	smoke := smokeBundle(t) // before the first runArgs: each call changes the working directory
	code, out := runArgs(t, cmdImport, flagDir, smoke, flagSlug, slugSmoke, "--index=false")
	require.Equal(t, exitOK, code, out.stderr)
	imported := mustJSON(t, out)
	code, out = runArgs(t, cmdImport, flagDir, smoke, flagSlug, slugSmoke, "--dry-run")
	require.Equal(t, exitOK, code, out.stderr)
	plan := oneJSONDocument(t, out)
	// The import's keys are the plan's, less the indexing step's, and two more say it is a plan.
	keys := make([]string, 0, len(plan))
	for key := range plan {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	want := []string{"claimed_left", "complete", "concepts", "created", "dry_run", "edges", "excluded", "lint", "paths",
		"pending_chunks", "removed", "unchanged", "updated"}
	for key, value := range imported {
		switch key {
		// The indexing step is not run, and the plan names no endpoint: where the chunks' text would go is the
		// import's to say, at its end.
		case "vectors", "analyzed", "embedded", "embeddings":
			assert.NotContains(t, plan, key, "the indexing step is not run")
			continue
		case "created", "unchanged", "updated":
			continue // the import made the bundle; the plan finds nothing to do
		}
		assert.Contains(t, plan, key, "the import's key is the plan's")
		assert.Equal(t, value, plan[key], "the same bundle, read the same way: %s", key)
	}
	assert.Equal(t, want, keys)
}
