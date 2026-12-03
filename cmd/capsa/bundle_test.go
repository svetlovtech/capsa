package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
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
	code, out := runArgs(t, "import", "--dir", smoke)
	assert.Equal(t, exitUsage, code)
	assert.Contains(t, out.stderr, "import needs --dir and --slug")
	tests := []struct {
		name string
		args []string
	}{
		{"a slug that is not one", []string{"import", "--dir", smoke, "--slug", "Bad Slug"}},
		{"a directory that does not exist", []string{"import", "--dir", filepath.Join(t.TempDir(), "missing"), "--slug", "smoke"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, out := runArgs(t, tt.args...)
			assert.Equal(t, exitFail, code)
			assert.Contains(t, out.stderr, "error: import:")
			assert.Empty(t, out.stdout)
		})
	}

	code, out = runArgs(t, "import", "--dir", smoke, "--slug", "smoke", "--index=false")
	require.Equal(t, exitOK, code, out.stderr)
	got := mustJSON(t, out)
	assert.EqualValues(t, 3, got["concepts"])
	assert.EqualValues(t, 3, got["created"])
	assert.Greater(t, got["pending_chunks"], float64(0), "no embeddings endpoint: every chunk waits")
	assert.Contains(t, out.stderr, "bundle imported")

	code, out = runArgs(t, "import", "--dir", smoke, "--slug", "smoke", "--index=false")
	require.Equal(t, exitOK, code, out.stderr)
	assert.EqualValues(t, 3, mustJSON(t, out)["unchanged"], "the same files are left alone")

	// With --index (the default) and no endpoint the import still succeeds,
	// and says the chunks are pending.
	code, out = runArgs(t, "import", "--dir", smoke, "--slug", "smoke")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stdout, `"embedded": 0`)
	assert.Contains(t, out.stdout, "no embeddings endpoint configured")
	assert.Contains(t, out.stdout, `"unchanged": 3`)

	// export writes the files back.
	exported := filepath.Join(t.TempDir(), "exported")
	code, out = runArgs(t, "export", "--slug", "smoke", "--dir", exported)
	require.Equal(t, exitOK, code, out.stderr)
	assert.EqualValues(t, 3, mustJSON(t, out)["concepts"])
	for _, rel := range []string{"index.md", "concepts/deploys.md", "concepts/harbor-lighthouse.md", "concepts/telemetry-pipeline.md"} {
		_, err := os.Stat(filepath.Join(exported, rel))
		assert.NoError(t, err, rel)
	}
	code, _ = runArgs(t, "export")
	assert.Equal(t, exitUsage, code)
	code, out = runArgs(t, "export", "--slug", "ghost", "--dir", exported)
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "export:")

	// stats: the bundle with its indexing state.
	code, out = runArgs(t, "stats")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	bundles, _ := got["bundles"].([]any)
	require.Len(t, bundles, 1)
	bundle, _ := bundles[0].(map[string]any)
	assert.Equal(t, "smoke", bundle["slug"])
	assert.Greater(t, bundle["pending_chunks"], float64(0))
	assert.EqualValues(t, 0, got["tokens"])

	// `capsa index` is where the absence of an endpoint is an error.
	code, out = runArgs(t, "index")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "no embeddings endpoint configured (CAPSA_EMBEDDINGS_BASE_URL)")
	assert.Contains(t, out.stderr, "chunks are pending")
	assert.Empty(t, out.stdout)
}

// flaky fails on its failAt-th call: a provider that answers one batch and
// is down for the next.
type flaky struct {
	embed.Provider
	calls  int
	failAt int
}

func (f *flaky) Embed(ctx context.Context, texts []string, kind embed.Kind) ([][]float32, error) {
	f.calls++
	if f.calls == f.failAt {
		return nil, errors.New("provider down")
	}
	return f.Provider.Embed(ctx, texts, kind)
}

// longBundle is a directory of one concept whose body is more chunks than
// one indexing batch of 128: one paragraph of about a kilobyte each, every
// paragraph a chunk of its own.
func longBundle(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	paragraph := strings.Repeat("alpha beta gamma delta ", 45) + "\n"
	body := strings.Repeat(paragraph+"\n", 130)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "long.md"), []byte("---\ntype: Note\n---\n"+body), 0o600))
	return dir
}

func TestIndexAll(t *testing.T) {
	pool := testdb.New(t)
	logger := slog.New(slog.DiscardHandler)
	plain := service.New(store.New(pool), nil, logger, service.Config{})

	// Without an endpoint an import reports and goes on; the index command fails.
	read := capsys(t)
	require.NoError(t, indexAll(t.Context(), plain, false))
	assert.JSONEq(t, `{"embedded": 0, "pending": 0, "note": "no embeddings endpoint configured; chunks stay pending until one is set (then `+"`capsa index`"+`)"}`, read().stdout)
	read = capsys(t)
	err := indexAll(t.Context(), plain, true)
	require.Error(t, err)
	assert.Equal(t, "no embeddings endpoint configured (CAPSA_EMBEDDINGS_BASE_URL): 0 chunks are pending", err.Error())
	assert.Empty(t, read().stdout, "the error is the answer, not JSON")

	// A provider that was down at import time leaves the chunks pending;
	// indexAll embeds them, batch by batch.
	fake := embed.NewFake(1024)
	svc := service.New(store.New(pool), fake, logger, service.Config{})
	dir := longBundle(t)
	st, err := svc.ImportBundle(t.Context(), "test", dir, "kb", false, false)
	require.NoError(t, err)
	require.Greater(t, st.Pending, 128, "more chunks than one batch")
	assert.Equal(t, st.Pending, pendingOf(t.Context(), svc, "kb"))
	assert.Equal(t, -1, pendingOf(t.Context(), svc, "ghost"))

	read = capsys(t)
	require.NoError(t, indexAll(t.Context(), svc, true))
	out := read()
	assert.JSONEq(t, `{"embedded": `+strconv.Itoa(st.Pending)+`}`, out.stdout)
	assert.Contains(t, out.stderr, "embedded 128 chunks\n", "the progress goes to stderr, the result to stdout")
	assert.Zero(t, pendingOf(t.Context(), svc, "kb"))

	// A provider that fails after the first batch: the batches that were
	// embedded are reported, and the error stands.
	_, err = svc.ImportBundle(t.Context(), "test", dir, "again", false, false)
	require.NoError(t, err)
	down := service.New(store.New(pool), &flaky{Provider: fake, failAt: 2}, logger, service.Config{})
	read = capsys(t)
	err = indexAll(t.Context(), down, true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "index pending chunks: ")
	out = read()
	assert.Contains(t, out.stdout, `"embedded": 128`, "what was embedded before the failure")
	assert.Contains(t, out.stdout, `"pending_error": "embed pending chunks: provider down"`)

	// A closed database: nothing to count.
	pool.Close()
	assert.Equal(t, -1, pendingOf(t.Context(), plain, "kb"))
}
