package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func vectorsOf(t *testing.T, doc map[string]any) map[string]any {
	t.Helper()
	v, ok := doc["vectors"].(map[string]any)
	require.True(t, ok, "the document carries `vectors`: %v", doc)
	return v
}

// `capsa export --vectors` and the import that takes the sidecar: the usage
// error without a model, the two documents' `vectors`, and an import whose
// indexing step embeds nothing because the vectors went in first.
func TestExportVectorsCommand(t *testing.T) {
	clearSettings(t)
	scratch(t)
	smoke := smokeBundle(t) // before the first runArgs: each call changes the working directory

	// Without an embeddings model the flag is a usage error, before
	// anything is written.
	dir := filepath.Join(t.TempDir(), "out")
	code, out := runArgs(t, cmdExport, flagSlug, slugSmoke, flagDir, dir, "--vectors")
	assert.Equal(t, exitUsage, code)
	assert.Contains(t, out.stderr, "CAPSA_EMBEDDINGS_BASE_URL")
	assert.Empty(t, out.stdout)
	_, err := os.Stat(dir)
	assert.ErrorIs(t, err, fs.ErrNotExist, "nothing is written")

	endpoint := embeddingsServer(t)
	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", endpoint.URL+"/v1")
	t.Setenv(envEmbeddingsModel, "bge-m3")
	t.Setenv("CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", "")

	// Nothing indexed yet: no file is written, and the document says so.
	code, out = runArgs(t, cmdImport, flagDir, smoke, flagSlug, slugSmoke, "--index=false")
	require.Equal(t, exitOK, code, out.stderr)
	plain := filepath.Join(t.TempDir(), "plain")
	code, out = runArgs(t, cmdExport, flagSlug, slugSmoke, flagDir, plain, "-v")
	require.Equal(t, exitOK, code, out.stderr)
	assert.EqualValues(t, 0, vectorsOf(t, mustJSON(t, out))["written"])
	_, err = os.Stat(filepath.Join(plain, ".capsa"))
	assert.ErrorIs(t, err, fs.ErrNotExist)

	// Indexed: the sidecar is written beside the files, and the document
	// names it. An export with --since writes it whole.
	code, out = runArgs(t, keyIndex)
	require.Equal(t, exitOK, code, out.stderr)
	with := filepath.Join(t.TempDir(), "with")
	code, out = runArgs(t, cmdExport, flagSlug, slugSmoke, flagDir, with, "-v")
	require.Equal(t, exitOK, code, out.stderr)
	doc := mustJSON(t, out)
	vectors := vectorsOf(t, doc)
	written, ok := vectors["written"].(float64)
	require.True(t, ok)
	assert.Greater(t, written, float64(0))
	assert.Equal(t, ".capsa/vectors.jsonl.gz", vectors["file"])
	_, err = os.Stat(filepath.Join(with, ".capsa", "vectors.jsonl.gz"))
	require.NoError(t, err)
	cursor, ok := doc[cursorKey].(float64)
	require.True(t, ok)
	code, out = runArgs(t, cmdExport, flagSlug, slugSmoke, flagDir, with, "--since", strconv.FormatInt(int64(cursor), 10), "--yes", "-v")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, written, vectorsOf(t, mustJSON(t, out))["written"], "an export with --since writes the sidecar whole")

	// The import takes it before its indexing step: with --index=false the
	// vectors are stored and nothing is embedded; with the step there is
	// nothing left to embed.
	code, out = runArgs(t, cmdImport, flagDir, with, flagSlug, "copy", "--index=false")
	require.Equal(t, exitOK, code, out.stderr)
	doc = oneJSONDocument(t, out)
	assert.EqualValues(t, written, vectorsOf(t, doc)["taken"])
	assert.EqualValues(t, 0, doc["pending_chunks"])
	assert.EqualValues(t, 0, doc["embedded"])
	assert.NotContains(t, out.stderr, "vectors:")
	code, out = runArgs(t, cmdImport, flagDir, with, flagSlug, "copy")
	require.Equal(t, exitOK, code, out.stderr)
	doc = oneJSONDocument(t, out)
	assert.EqualValues(t, written, vectorsOf(t, doc)["kept"], "a chunk that carries the identity's vector keeps it")
	assert.EqualValues(t, 0, doc["embedded"])

	// A directory without a sidecar is the import of today: the document
	// says so, and nothing is printed.
	code, out = runArgs(t, cmdImport, flagDir, smoke, flagSlug, "bare", "--index=false")
	require.Equal(t, exitOK, code, out.stderr)
	doc = oneJSONDocument(t, out)
	assert.Contains(t, vectorsOf(t, doc)["skipped"], "no such file")
	assert.Greater(t, doc["pending_chunks"], float64(0))
	assert.NotContains(t, out.stderr, "vectors:")
}
