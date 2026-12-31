package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
	"github.com/svetlovtech/capsa/okf"
)

// The names the tests of `capsa import`, `export` and `index` share.
const (
	cmdImport    = "import"
	cmdExport    = "export"
	flagDir      = "--dir"
	slugSmoke    = "smoke"
	keyEmbedding = "embedding"
	keyData      = "data"
	keyIndex     = "index"
	flagSlug     = "--slug"
)

// smokeBundle is the tiny OKF bundle of the end-to-end smoke test.
func smokeBundle(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	return dir
}

func TestImportExportIndexStatsCommands(t *testing.T) {
	clearSettings(t)
	smoke := smokeBundle(t)
	scratch(t)

	// import: the usage error first, then the failures, then the import.
	code, out := runArgs(t, cmdImport, flagDir, smoke)
	assert.Equal(t, exitUsage, code)
	assert.Contains(t, out.stderr, "import needs --dir and --slug")
	tests := []struct {
		name string
		args []string
	}{
		{"a slug that is not one", []string{cmdImport, flagDir, smoke, flagSlug, "Bad Slug"}},
		{"a directory that does not exist", []string{cmdImport, flagDir, filepath.Join(t.TempDir(), "missing"), flagSlug, slugSmoke}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, out := runArgs(t, tt.args...)
			assert.Equal(t, exitFail, code)
			assert.Contains(t, out.stderr, "error: import:")
			assert.Empty(t, out.stdout)
		})
	}

	code, out = runArgs(t, cmdImport, flagDir, smoke, flagSlug, slugSmoke, "--index=false")
	require.Equal(t, exitOK, code, out.stderr)
	got := mustJSON(t, out)
	assert.EqualValues(t, 3, got["concepts"])
	assert.EqualValues(t, 3, got["created"])
	assert.Greater(t, got["pending_chunks"], float64(0), "no embeddings endpoint: every chunk waits")
	assert.Contains(t, out.stderr, "bundle imported")

	code, out = runArgs(t, cmdImport, flagDir, smoke, flagSlug, slugSmoke, "--index=false")
	require.Equal(t, exitOK, code, out.stderr)
	assert.EqualValues(t, 3, mustJSON(t, out)["unchanged"], "the same files are left alone")

	// With --index (the default) and no endpoint the import still succeeds: one JSON document
	// on stdout, the reason nothing was embedded on stderr.
	code, out = runArgs(t, cmdImport, flagDir, smoke, flagSlug, slugSmoke)
	require.Equal(t, exitOK, code, out.stderr)
	got = oneJSONDocument(t, out)
	assert.EqualValues(t, 0, got["embedded"])
	assert.EqualValues(t, 3, got["unchanged"])
	assert.Greater(t, got["pending_chunks"], float64(0), "nothing was embedded: every chunk still waits")
	assert.Contains(t, out.stderr, "no embeddings endpoint configured")
	assert.NotContains(t, out.stdout, "no embeddings endpoint", "a diagnostic never shares stdout with the answer")

	// export writes the files back.
	exported := filepath.Join(t.TempDir(), "exported")
	code, out = runArgs(t, cmdExport, flagSlug, slugSmoke, flagDir, exported)
	require.Equal(t, exitOK, code, out.stderr)
	assert.EqualValues(t, 3, mustJSON(t, out)["concepts"])
	for _, rel := range []string{"index.md", "concepts/deploys.md", "concepts/harbor-lighthouse.md", "concepts/telemetry-pipeline.md"} {
		_, err := os.Stat(filepath.Join(exported, rel))
		require.NoError(t, err, rel)
	}
	// The directory is not empty any more: a second export is refused (exit 1) unless --yes.
	code, out = runArgs(t, cmdExport, flagSlug, slugSmoke, flagDir, exported)
	assert.Equal(t, exitFail, code)
	assert.Empty(t, out.stdout)
	assert.Contains(t, out.stderr, "directory is not empty")
	assert.Contains(t, out.stderr, "rerun with --yes")
	code, out = runArgs(t, cmdExport, flagSlug, slugSmoke, flagDir, exported, "--yes")
	require.Equal(t, exitOK, code, out.stderr)
	assert.EqualValues(t, 3, mustJSON(t, out)["concepts"])
	code, _ = runArgs(t, cmdExport)
	assert.Equal(t, exitUsage, code)
	code, out = runArgs(t, cmdExport, flagSlug, "ghost", flagDir, exported)
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "export:")

	// stats: the bundle with its indexing state.
	code, out = runArgs(t, "stats")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	bundles, _ := got["bundles"].([]any)
	require.Len(t, bundles, 1)
	bundle, _ := bundles[0].(map[string]any)
	assert.Equal(t, slugSmoke, bundle["slug"])
	assert.Greater(t, bundle["pending_chunks"], float64(0))
	assert.EqualValues(t, 0, got["tokens"])

	// `capsa index` is where the absence of an endpoint is an error: exit 1, the reason on stderr,
	// and the document of what was done on stdout.
	code, out = runArgs(t, keyIndex)
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "no embeddings endpoint configured (CAPSA_EMBEDDINGS_BASE_URL)")
	assert.Contains(t, out.stderr, "chunks are pending")
	got = oneJSONDocument(t, out)
	assert.EqualValues(t, 0, got["embedded"])
	assert.NotContains(t, out.stdout, "no embeddings endpoint", "the reason is the error, on stderr")
}

// After an import that changes one concept and deletes another, --since from the cursor of a
// whole export into the same directory writes the one, removes the other and prints the new cursor.
func TestExportSinceCommand(t *testing.T) {
	clearSettings(t)
	smoke := smokeBundle(t)
	scratch(t)

	// The smoke bundle with one file changed and one gone.
	edited := filepath.Join(t.TempDir(), "edited")
	require.NoError(t, os.MkdirAll(filepath.Join(edited, "concepts"), 0o750))
	entries, err := os.ReadDir(filepath.Join(smoke, "concepts"))
	require.NoError(t, err)
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(smoke, "concepts", e.Name()))
		require.NoError(t, err)
		if e.Name() == "deploys.md" {
			data = bytes.Replace(data, []byte("status: stable"), []byte("status: draft"), 1)
		}
		if e.Name() == "telemetry-pipeline.md" {
			continue // gone from the directory: --prune deletes it
		}
		require.NoError(t, os.WriteFile(filepath.Join(edited, "concepts", e.Name()), data, 0o600))
	}
	data, err := os.ReadFile(filepath.Join(smoke, "index.md"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(edited, "index.md"), data, 0o600))

	code, out := runArgs(t, cmdImport, flagDir, smoke, flagSlug, slugSmoke, "--index=false")
	require.Equal(t, exitOK, code, out.stderr)
	mirror := filepath.Join(t.TempDir(), "mirror")
	code, out = runArgs(t, cmdExport, flagSlug, slugSmoke, flagDir, mirror)
	require.Equal(t, exitOK, code, out.stderr)
	cursor, ok := mustJSON(t, out)["cursor"].(float64)
	require.True(t, ok, "a whole export prints the cursor to continue from")
	since := strconv.FormatInt(int64(cursor), 10)

	// Usage errors, before anything is read.
	for _, tt := range []struct {
		name string
		args []string
	}{
		{"a cursor that is not one", []string{cmdExport, flagSlug, slugSmoke, flagDir, mirror, "--since=yesterday"}},
		{"a negative cursor", []string{cmdExport, flagSlug, slugSmoke, flagDir, mirror, "--since=-1"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			code, out := runArgs(t, tt.args...)
			assert.Equal(t, exitUsage, code)
			assert.Empty(t, out.stdout)
			assert.Contains(t, out.stderr, cmdExport)
		})
	}

	code, out = runArgs(t, cmdImport, flagDir, edited, flagSlug, slugSmoke, "--index=false", "--prune")
	require.Equal(t, exitOK, code, out.stderr)
	// The directory is not empty: --yes is needed, as on a whole export.
	code, out = runArgs(t, cmdExport, flagSlug, slugSmoke, flagDir, mirror, "--since", since)
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "rerun with --yes")
	code, out = runArgs(t, cmdExport, flagSlug, slugSmoke, flagDir, mirror, "--since", since, "--yes")
	require.Equal(t, exitOK, code, out.stderr)
	doc := mustJSON(t, out)
	assert.InDelta(t, cursor, doc["since"], 1e-9)
	assert.EqualValues(t, 1, doc["changed"], "the delete's row alone: an import's writes have no row of their own")
	assert.EqualValues(t, true, doc["whole_bundle"], "so the import's one row names the whole bundle")
	assert.EqualValues(t, 2, doc["written"], "the changed concept, found by the comparison, and index.md")
	assert.EqualValues(t, 1, doc["removed"])
	next, ok := doc["cursor"].(float64)
	require.True(t, ok)
	assert.GreaterOrEqual(t, next, cursor, "the new cursor is not behind the old one")
	_, err = os.Stat(filepath.Join(mirror, "concepts", "telemetry-pipeline.md"))
	require.ErrorIs(t, err, fs.ErrNotExist, "a deleted concept's file is removed")
	deploys, err := os.ReadFile(filepath.Join(mirror, "concepts", "deploys.md"))
	require.NoError(t, err)
	assert.Contains(t, string(deploys), "status: draft", "as it is stored now")

	// From the new cursor: an empty window, one document, nothing written.
	code, out = runArgs(t, cmdExport, flagSlug, slugSmoke, flagDir, mirror, "-c", strconv.FormatInt(int64(next), 10), "-y")
	require.Equal(t, exitOK, code, out.stderr)
	doc = oneJSONDocument(t, out)
	assert.EqualValues(t, 0, doc["changed"])
	assert.EqualValues(t, 0, doc["written"])
	assert.EqualValues(t, 0, doc["removed"])
}

// flaky fails from its failAt-th call on and stays down — unlike one text a model cannot
// take, which the indexer leaves pending and does not fail for.
type flaky struct {
	embed.Provider
	calls  int
	failAt int
}

func (f *flaky) Embed(ctx context.Context, texts []string, kind embed.Kind) ([][]float32, error) {
	f.calls++
	if f.calls >= f.failAt {
		return nil, errors.New("provider down")
	}
	return f.Provider.Embed(ctx, texts, kind)
}

// stderr is os.Stderr as it is when written to, so a logger built before capsys is still captured.
type stderr struct{}

func (stderr) Write(p []byte) (int, error) { return os.Stderr.Write(p) }

// longBundle is a directory of one concept whose body is more chunks than one indexing
// batch of 128.
func longBundle(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	paragraph := strings.Repeat("alpha beta gamma delta ", 45) + "\n"
	body := strings.Repeat(paragraph+"\n", 130)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "long.md"), []byte("---\ntype: Note\n---\n"+body), 0o600))
	return dir
}

// oneJSONDocument decodes stdout as exactly one JSON object: a script reads it whole.
func oneJSONDocument(t *testing.T, out captured) map[string]any {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(out.stdout))
	var m map[string]any
	require.NoError(t, dec.Decode(&m), "stdout: %s\nstderr: %s", out.stdout, out.stderr)
	var extra any
	err := dec.Decode(&extra)
	require.ErrorIs(t, err, io.EOF, "stdout must hold one JSON document, not a second one: %s", out.stdout)
	return m
}

// embeddingsServer answers /embeddings as an OpenAI-compatible provider does: one vector per input.
func embeddingsServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req) //nolint:errchkjson // a test double answers whatever it is asked
		vec := make([]float64, store.VectorDim)
		for i := range vec {
			vec[i] = 0.01
		}
		data := make([]map[string]any, 0, len(req.Input))
		for i := range req.Input {
			data = append(data, map[string]any{keyEmbedding: vec, keyIndex: i})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{keyData: data}) //nolint:errchkjson // a map of numbers
	}))
	t.Cleanup(srv.Close)
	return srv
}

// `capsa import` answers with one JSON document that carries the indexing step too.
func TestImportEmbedsIntoOneDocument(t *testing.T) {
	clearSettings(t)
	scratch(t)
	smoke := smokeBundle(t) // before the first runArgs: each call changes the working directory
	endpoint := embeddingsServer(t)
	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", endpoint.URL+"/v1")
	t.Setenv(envEmbeddingsModel, "bge-m3")
	t.Setenv("CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", "")

	code, out := runArgs(t, cmdImport, flagDir, smoke, flagSlug, slugSmoke)
	require.Equal(t, exitOK, code, out.stderr)
	got := oneJSONDocument(t, out)
	assert.EqualValues(t, 3, got["created"])
	assert.Greater(t, got["embedded"], float64(0), "the pending chunks were embedded, and the count is in the document")
	assert.EqualValues(t, 0, got["pending_chunks"], "what the import reported as pending is embedded by now")
	assert.Contains(t, out.stderr, "embedded ", "the progress goes to stderr")
	assert.NotContains(t, out.stdout, "chunks\n", "and only the document goes to stdout")

	code, out = runArgs(t, cmdImport, flagDir, smoke, flagSlug, slugSmoke, "--index=false")
	require.Equal(t, exitOK, code, out.stderr)
	got = oneJSONDocument(t, out)
	assert.EqualValues(t, 0, got["embedded"], "--index=false: the step did not run")
	assert.EqualValues(t, 0, got["pending_chunks"], "and nothing waited")
}

func TestEmbedPending(t *testing.T) {
	client := teststore.Store(t)
	logger := slog.New(slog.DiscardHandler)
	plain := service.New(teststore.Store(t), nil, logger, service.Config{})

	// Without an endpoint an import reports and goes on; the index command fails.
	read := capsys(t)
	step, err := embedPending(t.Context(), plain, false)
	require.NoError(t, err)
	assert.Zero(t, step.Embedded)
	assert.Equal(t, "no embeddings endpoint configured; 0 chunks stay pending until one is set (then `capsa index`)", step.Note)
	assert.Empty(t, read().stdout, "the note is the caller's to print, and never as a document")
	_, err = embedPending(t.Context(), plain, true)
	require.Error(t, err)
	assert.Equal(t, "no embeddings endpoint configured (CAPSA_EMBEDDINGS_BASE_URL): 0 chunks are pending", err.Error())
	assert.Empty(t, read().stdout, "the error is the answer, not JSON")

	// A provider that was down at import time leaves the chunks pending; embedPending embeds them,
	// batch by batch, and says so on stderr as it goes.
	fake := embedtest.NewFake(store.VectorDim)
	svc := service.New(client, fake, slog.New(slog.NewTextHandler(stderr{}, nil)), service.Config{})
	dir := longBundle(t)
	st, err := svc.ImportBundle(t.Context(), "test", dir, "kb", false, false)
	require.NoError(t, err)
	require.Greater(t, st.Pending, 128, "more chunks than one batch")
	assert.Equal(t, st.Pending, pendingOf(t.Context(), svc, "kb"))
	assert.Equal(t, -1, pendingOf(t.Context(), svc, "ghost"))

	read = capsys(t)
	step, err = embedPending(t.Context(), svc, true)
	require.NoError(t, err)
	out := read()
	assert.Equal(t, st.Pending, step.Embedded)
	assert.Contains(t, out.stderr, "capsa: embedded pending chunks", "the progress goes to stderr")
	assert.Contains(t, out.stderr, "count=128", "a batch at a time")
	assert.Empty(t, out.stdout, "nothing goes to stdout: the command that called decides the document")
	assert.Zero(t, pendingOf(t.Context(), svc, "kb"))
	assert.Equal(t, 1, step.Near, "the bundle's one concept got its near edges once its vectors were made")

	// A provider that goes down after the first batch and stays down: the batches that were
	// embedded are reported, the error stands, and no near edge is made on vectors half made.
	_, err = svc.ImportBundle(t.Context(), "test", dir, "again", false, false)
	require.NoError(t, err)
	down := service.New(client, &flaky{Provider: fake, failAt: 2}, logger, service.Config{})
	step, err = embedPending(t.Context(), down, true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "index pending chunks: ")
	assert.Equal(t, 128, step.Embedded, "what was embedded before the failure is in the step")
	assert.Zero(t, step.Near)

	// `capsa index` is where the absence of an endpoint is an error: the document of what was
	// done is printed before the exit. A second server of the test's own: an empty database.
	clearSettings(t)
	anotherServer(t)
	code, out := runArgs(t, keyIndex)
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "no embeddings endpoint configured (CAPSA_EMBEDDINGS_BASE_URL)")
	assert.Contains(t, out.stderr, "chunks are pending")
	assert.EqualValues(t, 0, oneJSONDocument(t, out)["embedded"], "the document is printed before the exit")

	// A server that is gone: nothing to count.
	gone := service.New(closedServer(t), nil, logger, service.Config{})
	assert.Equal(t, -1, pendingOf(t.Context(), gone, "kb"))
}

// revokedKey answers the first two batches of 64 and refuses the third as a key that was revoked —
// a client error, final at once.
func revokedKey(t *testing.T) {
	t.Helper()
	var calls atomic.Int32
	revoked := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) > 2 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"key revoked"}}`))
			return
		}
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req) //nolint:errchkjson // a test double answers whatever it is asked
		vec := make([]float64, store.VectorDim)
		for i := range vec {
			vec[i] = 0.01
		}
		data := make([]map[string]any, 0, len(req.Input))
		for i := range req.Input {
			data = append(data, map[string]any{keyEmbedding: vec, keyIndex: i})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{keyData: data}) //nolint:errchkjson // a map of numbers
	}))
	t.Cleanup(revoked.Close)
	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", revoked.URL+"/v1")
	t.Setenv(envEmbeddingsModel, "bge-m3")
	t.Setenv("CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", "")
}

// A provider that answers the first batches and refuses the next: `capsa index` prints its
// document before it exits 1.
func TestIndexAnswersWhatItDidBeforeItFails(t *testing.T) {
	clearSettings(t)
	scratch(t)
	dir := longBundle(t) // before the first runArgs: each call changes the working directory
	revokedKey(t)

	code, out := runArgs(t, cmdImport, flagDir, dir, flagSlug, "long", "--index=false")
	require.Equal(t, exitOK, code, out.stderr)
	pending := mustJSON(t, out)["pending_chunks"].(float64)
	require.Greater(t, pending, float64(128), "more chunks than one indexing batch")

	code, out = runArgs(t, keyIndex)
	assert.Equal(t, exitFail, code, "the provider refused the second batch: the command fails")
	assert.Contains(t, out.stderr, "status 401")
	got := oneJSONDocument(t, out)
	assert.EqualValues(t, 128, got["embedded"], "the batch that was embedded before the failure is in the document")
	assert.NotContains(t, out.stdout, "key revoked", "the refusal is the error, on stderr")

	code, out = runArgs(t, "stats")
	require.Equal(t, exitOK, code, out.stderr)
	bundles, _ := mustJSON(t, out)["bundles"].([]any)
	require.Len(t, bundles, 1)
	assert.InDelta(t, pending-128, bundles[0].(map[string]any)["pending_chunks"], 1e-9, "the rest still waits")
}

// `capsa index` prints its document before the error of the acronyms' pass: the pairs the pass made stand, their
// count is in the document, and the embedding is not begun.
func TestIndexAnswersTheAcronymsBeforeThePassFails(t *testing.T) {
	clearSettings(t)
	t.Setenv("CAPSA_DATABASE_PER_BASE", "off") // the bundle in the database the refusal is installed in
	_, db, dsn := teststore.StoreOnDB(t, store.VectorDim)
	t.Setenv(envDatabaseURL, dsn)
	dir := t.TempDir()
	for file, body := range map[string]string{
		"a.md": "---\ntype: Note\ntitle: A\n---\n# A\n\nThe Model Context Protocol (MCP) is a standard.\n",
		"b.md": "---\ntype: Note\ntitle: B\n---\n# B\n\nWHO (World Health Organization) is a body.\n",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, file), []byte(body), 0o600))
	}
	code, out := runArgs(t, cmdImport, flagDir, dir, flagSlug, slugSmoke, "--index=false")
	require.Equal(t, exitOK, code, out.stderr)

	// The pass fails on the second concept's pairs: its rows are refused, after the first's were written.
	_, err := db.ExecContext(t.Context(), `CREATE FUNCTION acronyms_refuse() RETURNS trigger LANGUAGE plpgsql AS $$
		DECLARE p text; BEGIN IF TG_OP = 'INSERT' THEN p := NEW.from_path; ELSE p := OLD.from_path; END IF;
		IF p = 'b' THEN RAISE EXCEPTION 'the acronyms are refused'; END IF;
		IF TG_OP = 'INSERT' THEN RETURN NEW; END IF; RETURN OLD; END $$`)
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), `CREATE TRIGGER acronyms_refuse BEFORE INSERT OR DELETE ON acronyms FOR EACH ROW EXECUTE FUNCTION acronyms_refuse()`)
	require.NoError(t, err)

	code, out = runArgs(t, keyIndex)
	assert.Equal(t, exitFail, code, "the pass failed: the command fails")
	assert.Contains(t, out.stderr, "make the table of the acronyms")
	got := oneJSONDocument(t, out)
	assert.EqualValues(t, 1, got["acronyms"], "the pairs the pass made before the failure are counted")
	assert.EqualValues(t, 0, got["embedded"], "the embedding is not begun")
}

// `capsa import` answers one document when its indexing step fails: the files are stored, the
// chunks embedded that were are counted, and so are those that wait still.
func TestImportAnswersOneDocumentWhenItsIndexingStepFails(t *testing.T) {
	clearSettings(t)
	scratch(t)
	dir := longBundle(t) // before the first runArgs: each call changes the working directory
	revokedKey(t)

	code, out := runArgs(t, cmdImport, flagDir, dir, flagSlug, "long", "--index=false")
	require.Equal(t, exitOK, code, out.stderr)
	pending := mustJSON(t, out)["pending_chunks"].(float64)
	require.Greater(t, pending, float64(128), "more chunks than one indexing batch")

	code, out = runArgs(t, cmdImport, flagDir, dir, flagSlug, "long")
	assert.Equal(t, exitFail, code, "the provider refused a batch: the import fails")
	assert.Contains(t, out.stderr, "status 401")
	got := oneJSONDocument(t, out)
	assert.EqualValues(t, 128, got["embedded"], "the batches embedded before the failure are in the document")
	assert.InDelta(t, pending-128, got["pending_chunks"], 1e-9, "the rest still waits")
	assert.NotEmpty(t, got["error"], "the document says the run stopped, and why")
}

// `capsa import` keeps a claimed task as capsa holds it: the document counts it `kept` and nothing
// waits for a lease; a prune that loses the directory's file counts it `kept_native`. Exit 0 all along.
func TestImportCountsAClaimedTaskItLeavesAlone(t *testing.T) {
	clearSettings(t)
	// The home alone: the worker claims the task through a service on the home's store, where the base lives with the
	// setting off.
	t.Setenv("CAPSA_DATABASE_PER_BASE", "off")
	st, _, dsn := teststore.StoreOnDB(t)
	t.Setenv(envDatabaseURL, dsn)
	root := t.TempDir()
	task := "---\ntype: Task\ntitle: Held\nstatus: open\n---\n# Held\n\nDo it.\n"
	write := func(rel, content string) {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, filepath.FromSlash(rel))), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, filepath.FromSlash(rel)), []byte(content), 0o644))
	}
	write("tasks/held.md", task)
	write("notes/fact.md", "---\ntype: Note\ntitle: Fact\n---\n# Fact\n\nA fact.\n")
	code, out := runArgs(t, cmdImport, flagDir, root, flagSlug, "kb", "--index=false")
	require.Equal(t, exitOK, code, out.stderr)
	assert.EqualValues(t, 0, oneJSONDocument(t, out)["claimed_left"], "nothing is claimed yet")

	// A worker claims the task through the service the CLI runs on.
	svc := service.New(st, nil, slog.New(slog.DiscardHandler), service.Config{})
	plain, _, err := svc.Tokens().CreateToken(t.Context(), "test", "worker", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	worker, err := svc.Tokens().Authenticate(t.Context(), plain)
	require.NoError(t, err)
	_, err = svc.ClaimTask(t.Context(), worker, "kb", "tasks/held", "")
	require.NoError(t, err)

	code, out = runArgs(t, cmdImport, flagDir, root, flagSlug, "kb", "--index=false")
	assert.Equal(t, exitOK, code, "the import did what it could, and said what it left")
	got := oneJSONDocument(t, out)
	assert.EqualValues(t, 0, got["claimed_left"])
	assert.EqualValues(t, 1, got["kept"], "the claim changed the task in capsa and the file did not change: what capsa holds stands")
	assert.EqualValues(t, 1, got["unchanged"], "the note")
	assert.NotContains(t, out.stderr, "left claimed tasks", "no lease is waited for: the file is kept until it changes")
	assert.NotContains(t, out.stdout, "tasks/held", "the paths are a diagnostic: stderr, never the document")
	assert.NotContains(t, out.stderr, "Do it.", "identifiers only: not a byte of the file")

	// --prune with the directory losing the claimed task: kept, and counted.
	require.NoError(t, os.Remove(filepath.Join(root, "tasks", "held.md")))
	code, out = runArgs(t, cmdImport, flagDir, root, flagSlug, "kb", "--prune", "--index=false")
	assert.Equal(t, exitOK, code, out.stderr)
	got = oneJSONDocument(t, out)
	assert.EqualValues(t, 0, got["claimed_left"], "no lease is asked: the task is not the import's to take back")
	assert.EqualValues(t, 0, got["removed"], "and nothing else was there to remove")
	assert.Equal(t, map[string]any{"of": float64(1), "deleted": float64(0), "kept_native": float64(1)}, got["prune"], "a held task is left out of the count and named")
	assert.NotContains(t, out.stderr, "left claimed tasks")
	assert.Contains(t, out.stderr, "kept concepts the prune may not take")
	code, out = runArgs(t, "stats")
	require.Equal(t, exitOK, code, out.stderr)
	bundles, _ := mustJSON(t, out)["bundles"].([]any)
	require.Len(t, bundles, 1)
	assert.EqualValues(t, 2, bundles[0].(map[string]any)["concepts"], "the note and the task that was kept")
}

// refusingEndpoint is an endpoint that answers every text but one carrying a marker: a 400
// for a request that holds it — a client error, final — and a vector per text otherwise.
func refusingEndpoint(t *testing.T, marker string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req) //nolint:errchkjson // a test double answers whatever it is asked
		w.Header().Set("Content-Type", "application/json")
		for _, text := range req.Input {
			if strings.Contains(text, marker) {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"input refused"}}`))
				return
			}
		}
		vec := make([]float64, store.VectorDim)
		for i := range vec {
			vec[i] = 0.01
		}
		data := make([]map[string]any, 0, len(req.Input))
		for i := range req.Input {
			data = append(data, map[string]any{keyEmbedding: vec, keyIndex: i})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{keyData: data}) //nolint:errchkjson // a map of numbers
	}))
	t.Cleanup(srv.Close)
	return srv
}

// A chunk the provider cannot take is left pending and reported: `capsa import` carries
// `failed`, names the concept on stderr and exits 0; `capsa index` exits 1.
func TestIndexLeavesAChunkTheProviderRefuses(t *testing.T) {
	clearSettings(t)
	scratch(t)
	const marker = "PICKY-CHUNK-5e1"
	endpoint := refusingEndpoint(t, marker)
	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", endpoint.URL+"/v1")
	t.Setenv(envEmbeddingsModel, "bge-m3")
	t.Setenv("CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", "")
	dir := t.TempDir()
	for rel, body := range map[string]string{"a.md": "alpha beta\n", "b.md": marker + " is a chunk the model cannot take.\n"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, rel), []byte("---\ntype: Note\n---\n"+body), 0o600))
	}

	code, out := runArgs(t, cmdImport, flagDir, dir, flagSlug, "kb")
	require.Equal(t, exitOK, code, "the bundle is stored, and the chunk waits for the worker: not a failure")
	got := oneJSONDocument(t, out)
	assert.EqualValues(t, 2, got["created"])
	assert.EqualValues(t, 1, got["embedded"], "a")
	assert.EqualValues(t, 1, got["failed"], "b's chunk, tried alone and refused")
	assert.EqualValues(t, 1, got["pending_chunks"], "and it still waits")
	assert.Contains(t, out.stderr, "1 chunk(s) the provider refused, each tried alone, stay pending, in b")
	assert.NotContains(t, out.stdout, marker, "not a byte of the chunk in the document")

	// `capsa index` finds that one chunk pending, alone: tried once, refused once, nothing stored — counted
	// refused, it ends no pass: the command exits 1 on the count, names the concept, and counts it in the
	// document. The provider's status is no longer on stderr: no error of the pass carries it.
	code, out = runArgs(t, keyIndex)
	assert.Equal(t, exitFail, code, "asked to embed every pending chunk, and one could not be")
	assert.Contains(t, out.stderr, "1 chunk(s) the provider refused, each tried alone, stay pending, in b")
	assert.Contains(t, out.stderr, "error: 1 chunk(s) stay pending", "the error is the count")
	assert.NotContains(t, out.stderr, "embed pending chunks", "a chunk refused alone is no error of the pass")
	got = oneJSONDocument(t, out)
	assert.EqualValues(t, 0, got["embedded"])
	assert.EqualValues(t, 1, got["failed"])
	assert.NotContains(t, out.stdout, marker)
}

// `capsa import --exclude`: what the patterns name is never linted nor stored, and is counted;
// with --prune the flag needs --yes. The lint's findings are one line on stderr.
func TestImportExclude(t *testing.T) {
	clearSettings(t)
	root := hygieneRoot(t)
	server := scratch(t)

	// The whole directory: four concepts, the key of the count always there.
	code, out := runArgs(t, cmdImport, flagDir, root, flagSlug, "kb", "--index=false")
	require.Equal(t, exitOK, code, out.stderr)
	got := mustJSON(t, out)
	assert.EqualValues(t, 4, got["concepts"])
	assert.EqualValues(t, 0, got["excluded"], "no pattern: the key is in the document all the same")
	lint, ok := got["lint"].(map[string]any)
	require.True(t, ok)
	assert.EqualValues(t, 3, lint["warnings"])
	// The line is the document's own: the counts, then its top rules, `id × count`.
	top := lint["top_rules"].([]any)
	rules := make([]string, 0, len(top))
	for _, r := range top {
		m, ok := r.(map[string]any)
		require.True(t, ok)
		rules = append(rules, m["id"].(string)+" × "+strconv.Itoa(int(m["count"].(float64))))
	}
	assert.Contains(t, out.stderr, "lint: 0 errors, 3 warnings — they do not block the import; the five rules with the most: "+
		strings.Join(rules, ", ")+"; capsa lint --dir prints them all\n")
	assert.NotContains(t, out.stdout, "lint: ", "stdout stays the document")

	// A name at any depth: joy.md is neither linted nor stored, and it is counted.
	code, out = runArgs(t, cmdImport, flagDir, root, flagSlug, "kb", "--index=false", "--exclude", "joy.md")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.EqualValues(t, 3, got["concepts"])
	assert.EqualValues(t, 1, got["excluded"])

	// A directory, by its trailing slash: the folder and its tree.
	code, out = runArgs(t, cmdImport, flagDir, root, flagSlug, "kb", "--index=false", "-e", "services/")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.EqualValues(t, 2, got["concepts"])
	assert.EqualValues(t, 2, got["excluded"])

	// --exclude with --prune is a usage error without --yes, before any configuration is read.
	t.Setenv("ENV_FILE", filepath.Join(t.TempDir(), "none.env"))
	t.Setenv(envDatabaseURL, "postgres://nobody@127.0.0.1:1/capsa")
	code, out = runArgs(t, cmdImport, flagDir, root, flagSlug, "kb", "--index=false", "--prune", "--exclude", "joy.md")
	assert.Equal(t, exitUsage, code)
	assert.Empty(t, out.stdout)
	assert.Contains(t, out.stderr, "--exclude with --prune needs --yes")
	assert.Contains(t, out.stderr, "prune would delete its concepts")

	// With --yes the concepts of the excluded paths are pruned.
	t.Setenv("ENV_FILE", "")
	t.Setenv(envDatabaseURL, server)
	code, out = runArgs(t, cmdImport, flagDir, root, flagSlug, "kb", "--index=false", "--prune", "--exclude", "joy.md", "--yes")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.EqualValues(t, 3, got["concepts"])
	assert.EqualValues(t, 1, got["excluded"])
	assert.EqualValues(t, 1, got["removed"], "joy.md went with the prune")
	mirror := filepath.Join(t.TempDir(), "mirror")
	code, out = runArgs(t, cmdExport, flagSlug, "kb", flagDir, mirror)
	require.Equal(t, exitOK, code, out.stderr)
	assert.NoFileExists(t, filepath.Join(mirror, "services", "joy.md"))
	assert.FileExists(t, filepath.Join(mirror, "services", "chat.md"))
}

// noteLint prints nothing without a finding and one line with one: the counts by severity,
// the rules `id × count`, and that they do not block the import.
func TestNoteLint(t *testing.T) {
	var b bytes.Buffer
	noteLint(&b, service.ImportLint{})
	assert.Empty(t, b.String(), "no finding: nothing")
	noteLint(&b, service.ImportLint{Warnings: 8236, TopRules: []service.RuleCount{
		{ID: "CAPSA-W003", Severity: okf.SeverityWarning, Count: 8000},
		{ID: "OKF-I014", Severity: okf.SeverityInfo, Count: 236},
	}})
	assert.Equal(t, "lint: 0 errors, 8236 warnings — they do not block the import; the five rules with the most: "+
		"CAPSA-W003 × 8000, OKF-I014 × 236; capsa lint --dir prints them all\n", b.String())
}

// `capsa import` refuses a directory in which CAPSA-W007 finds something: exit 1 before the
// first write, each finding on stderr as path:line (the kind) — never a value. With
// --allow-secrets the import goes on; `capsa lint --dir` exits 0 on the same directory.
// The fixture is invented: a pattern's shape and nothing more.
func TestImportRefusesASecret(t *testing.T) {
	clearSettings(t)
	scratch(t)
	root := t.TempDir()
	line := "ghp_" + "A1b2A1b2A1b2A1b2A1b2A1b2A1b2"
	generated := "generated: { by: human:a, at: \"2026-06-20T00:00:00Z\" }\n"
	write := func(name, body string) {
		require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte(body), 0o600))
	}
	write("clean.md", "---\ntype: Note\ntitle: Clean note\ndescription: A kept note.\n"+generated+"---\n# Clean\n\nText.\n")
	write("leaky.md", "---\ntype: Note\ntitle: The leaky note\ndescription: Holds a line.\n"+generated+"---\n# Leaky\n\nThe key is "+line+".\n")

	code, out := runArgs(t, cmdImport, flagDir, root, flagSlug, "kb", "--index=false")
	require.Equal(t, exitFail, code, out.stderr)
	assert.Empty(t, out.stdout, "no document: nothing was stored")
	assert.Contains(t, out.stderr, "leaky.md:9 (an API key)")
	assert.NotContains(t, out.stderr, "A1b2", "the value never reaches stderr")
	assert.Contains(t, out.stderr, "--allow-secrets")
	assert.Contains(t, out.stderr, "--exclude")
	_, err := cliRun(t, cmdLint, flagSlug, "kb")
	require.ErrorIs(t, err, service.ErrNoBundle, "nothing was written: the bundle is not there")

	// The linter alone is not a gate: the same directory, a warning among the others.
	_, err = cliRun(t, cmdLint, flagDir, root)
	require.NoError(t, err)

	code, out = runArgs(t, cmdImport, flagDir, root, flagSlug, "kb", "--index=false", "--allow-secrets")
	require.Equal(t, exitOK, code, out.stderr)
	got := mustJSON(t, out)
	assert.EqualValues(t, 2, got["created"])
	assert.EqualValues(t, 1, got["secrets_allowed"], "the document says what it let through")

	// A clean directory carries no count at all.
	code, out = runArgs(t, cmdImport, flagDir, root, flagSlug, "clean", "--index=false", "--exclude", "leaky.md")
	require.Equal(t, exitOK, code, out.stderr)
	assert.NotContains(t, out.stdout, "secrets_allowed")
}

// A file whose frontmatter block never closes is stored by --wrap as it is, and a key in it
// refuses the import: the line is scanned before the file is parsed. The fixture is
// invented: a pattern's shape and nothing more.
func TestImportRefusesASecretInAFileWhoseBlockNeverCloses(t *testing.T) {
	clearSettings(t)
	scratch(t)
	root := t.TempDir()
	line := "ghp_" + "A1b2A1b2A1b2A1b2A1b2A1b2A1b2"
	require.NoError(t, os.WriteFile(filepath.Join(root, "unclosed.md"),
		[]byte("---\ntitle: Never closes\n\nThe key is "+line+".\n"), 0o600))

	code, out := runArgs(t, cmdImport, flagDir, root, flagSlug, "kb", "--index=false", "--wrap")
	require.Equal(t, exitFail, code, out.stderr)
	assert.Empty(t, out.stdout, "no document: nothing was stored")
	assert.Contains(t, out.stderr, "unclosed.md:4 (an API key)")
	assert.NotContains(t, out.stderr, "A1b2", "the value never reaches stderr")

	code, out = runArgs(t, cmdImport, flagDir, root, flagSlug, "kb", "--index=false", "--wrap", "--allow-secrets")
	require.Equal(t, exitOK, code, out.stderr)
	got := mustJSON(t, out)
	assert.EqualValues(t, 1, got["created"])
	assert.EqualValues(t, 1, got["secrets_allowed"], "counted once: the lint's finding and the bytes' are the same line")
}

// noteFiles is a directory of n notes, notes/n000.md onward: a concept each, in number order.
func noteFiles(t *testing.T, n int) string {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o750))
	for i := range n {
		note := fmt.Sprintf("---\ntype: Note\ntitle: Note %03d\ndescription: A note of the bundle.\n---\n# Note %03d\n\nText %03d.\n", i, i, i)
		require.NoError(t, os.WriteFile(filepath.Join(root, "notes", fmt.Sprintf("n%03d.md", i)), []byte(note), 0o600))
	}
	return root
}

// noteGone removes the notes from first up to, but not including, last from the directory.
func noteGone(t *testing.T, root string, first, last int) {
	t.Helper()
	for i := first; i < last; i++ {
		require.NoError(t, os.Remove(filepath.Join(root, "notes", fmt.Sprintf("n%03d.md", i))))
	}
}

// `capsa import --prune` deletes at most a tenth of a bundle without --yes, and says nothing of it. Above
// it the files are imported, nothing is deleted, the document says what it would have taken, the first
// paths are on stderr and the command exits 1; with --yes they go.
func TestImportPruneAsksYesAboveATenth(t *testing.T) {
	clearSettings(t)
	scratch(t)

	// Ten of a hundred: a tenth, deleted without --yes.
	ten := noteFiles(t, 100)
	code, out := runArgs(t, cmdImport, flagDir, ten, flagSlug, "ten", "--index=false")
	require.Equal(t, exitOK, code, out.stderr)
	assert.NotContains(t, out.stdout, `"prune"`, "no prune asked for: no prune in the document")
	noteGone(t, ten, 0, 10)
	code, out = runArgs(t, cmdImport, flagDir, ten, flagSlug, "ten", "--index=false", "--prune")
	require.Equal(t, exitOK, code, out.stderr)
	got := oneJSONDocument(t, out)
	assert.Equal(t, map[string]any{"of": float64(100), "deleted": float64(10)}, got["prune"])
	assert.EqualValues(t, 10, got["removed"])
	assert.NotContains(t, out.stderr, "prune would delete", "a tenth is an edit: no line")

	// Nothing to prune: the document says so, and no line.
	code, out = runArgs(t, cmdImport, flagDir, ten, flagSlug, "ten", "--index=false", "--prune")
	require.Equal(t, exitOK, code, out.stderr)
	got = oneJSONDocument(t, out)
	assert.Equal(t, map[string]any{"of": float64(90), "deleted": float64(0)}, got["prune"])
	assert.NotContains(t, out.stderr, "prune")

	// Eleven of a hundred, and one of the rest changed: refused, the files imported.
	eleven := noteFiles(t, 100)
	code, out = runArgs(t, cmdImport, flagDir, eleven, flagSlug, "eleven", "--index=false")
	require.Equal(t, exitOK, code, out.stderr)
	noteGone(t, eleven, 0, 11)
	require.NoError(t, os.WriteFile(filepath.Join(eleven, "notes", "n050.md"),
		[]byte("---\ntype: Note\ntitle: Note 050\n---\n# Note 050\n\nChanged.\n"), 0o600))
	code, out = runArgs(t, cmdImport, flagDir, eleven, flagSlug, "eleven", "--index=false", "--prune")
	assert.Equal(t, exitFail, code, "above a tenth nothing is deleted without --yes")
	got = oneJSONDocument(t, out)
	assert.Equal(t, map[string]any{"would_delete": float64(11), "of": float64(100), "deleted": float64(0), "needs_yes": true}, got["prune"])
	assert.EqualValues(t, 1, got["updated"], "the changed file is stored")
	assert.EqualValues(t, 0, got["removed"])
	assert.NotContains(t, got, "error", "the import did not fail: the prune was not allowed")
	assert.Contains(t, out.stderr, "prune would delete 11 of 100 concepts (more than a tenth): rerun with --yes to delete them\n")
	assert.Contains(t, out.stderr, "\n  notes/n000\n", "the paths are named on stderr")
	assert.NotContains(t, out.stdout, "notes/n000", "and never in the document")
	code, out = runArgs(t, cmdExport, flagSlug, "eleven", flagDir, filepath.Join(t.TempDir(), "mirror"))
	require.Equal(t, exitOK, code, out.stderr)
	assert.EqualValues(t, 100, mustJSON(t, out)["concepts"], "every concept stands")

	// With --yes they go.
	code, out = runArgs(t, cmdImport, flagDir, eleven, flagSlug, "eleven", "--index=false", "--prune", "--yes")
	require.Equal(t, exitOK, code, out.stderr)
	got = oneJSONDocument(t, out)
	assert.Equal(t, map[string]any{"of": float64(100), "deleted": float64(11)}, got["prune"])
	assert.EqualValues(t, 11, got["removed"])
	assert.NotContains(t, out.stderr, "prune would delete")

	// A directory without a concept against that bundle of 89: every concept, refused without --yes.
	empty := t.TempDir()
	code, out = runArgs(t, cmdImport, flagDir, empty, flagSlug, "eleven", "--index=false", "--prune")
	assert.Equal(t, exitFail, code, out.stderr)
	assert.Contains(t, out.stderr, "prune would delete 89 of 89 concepts (more than a tenth): rerun with --yes to delete them\n")
	assert.Contains(t, out.stderr, "  … and 69 more\n", "twenty paths are named, and how many more there are")
	code, out = runArgs(t, cmdImport, flagDir, empty, flagSlug, "eleven", "--index=false", "--prune", "--yes")
	require.Equal(t, exitOK, code, out.stderr)
	got = oneJSONDocument(t, out)
	assert.Equal(t, map[string]any{"of": float64(89), "deleted": float64(89)}, got["prune"])
}

// `capsa stats` carries the two counts of the assets over every database: an asset at read with no chunk — a
// format no reader took — is counted unread, and one whose chunk is a picture's, of an empty text, unembedded;
// a text with its chunks is in neither.
func TestStatsCountsTheAssets(t *testing.T) {
	clearSettings(t)
	st, _, dsn := teststore.StoreOnDB(t)
	t.Setenv(envDatabaseURL, dsn)
	ctx := t.Context()
	b, err := st.UpsertBundle(ctx, "kb", "kb", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	none, text, picture := []store.ChunkInput{}, []store.ChunkInput{{Text: "a text"}}, []store.ChunkInput{{Text: ""}}
	const body = "a text"
	asset := func(path string) *store.Concept {
		return &store.Concept{BundleID: b.ID, Path: path, Type: okf.AssetType, Title: path, Status: "stable",
			Body: body, Content: "---\ntype: Asset\n---\n" + body, ContentHash: fmt.Sprintf("%064x", 9)}
	}
	for i, c := range []struct {
		*store.Concept
		chunks []store.ChunkInput
	}{{asset("files/none"), none}, {asset("shots/one"), picture}, {asset("notes/text"), text}} {
		row := &store.AssetInput{Kind: store.AssetUpload, ExternalID: c.Path, Name: c.Path, Path: c.Path, MediaType: "text/plain",
			Size: 1, SHA256: fmt.Sprintf("%064x", i+1), State: store.AssetRead}
		_, err := st.UpsertConceptIn(ctx, c.Concept, b, "seeder", store.WriteOptions{Chunks: c.chunks, Asset: row})
		require.NoError(t, err)
	}

	code, out := runArgs(t, "stats")
	require.Equal(t, exitOK, code, out.stderr)
	got := mustJSON(t, out)
	assert.EqualValues(t, 1, got["assets_unread"], "the format no reader took alone")
	assert.EqualValues(t, 1, got["image_unembedded"], "the picture alone")
}
