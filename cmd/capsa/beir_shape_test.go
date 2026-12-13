package main

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// preparedShape is three documents written as OKF concepts by scripts/public_benchmark.py prepare, with the
// bundle's root index.md.
const (
	preparedShape = "../../testdata/beir-shape/corpus"
	slugShape     = "beir-shape"
)

// TestAPreparedPublicCorpusImportsWhole: the product's own import stores every document of a prepared set —
// no wrap, no conversion — and the stored bundle lints to the counts of the directory.
func TestAPreparedPublicCorpusImportsWhole(t *testing.T) {
	clearSettings(t)
	t.Setenv(envDatabaseURL, scratch(t))
	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", "")
	t.Setenv("ENV_FILE", filepath.Join(t.TempDir(), "none.env"))
	dir, err := filepath.Abs(preparedShape) // absolute before the first runArgs: each call changes the working directory
	require.NoError(t, err)

	code, out := runArgs(t, cmdImport, flagDir, dir, flagSlug, slugShape, "--index=false")
	require.Equal(t, exitOK, code, out.stderr)
	got := mustJSON(t, out)
	assert.EqualValues(t, 3, got["concepts"])
	assert.EqualValues(t, 3, got["created"])
	assert.Greater(t, got["pending_chunks"], float64(0), "no embeddings endpoint: every chunk waits")

	ofDir, err := cliRun(t, cmdLint, flagDir, dir)
	require.NoError(t, err)
	ofStore, err := cliRun(t, cmdLint, flagSlug, slugShape)
	require.NoError(t, err)
	// The root index.md is not stored, so the directory counts one file more; the findings are the same
	// eight infos: three islands, three concepts nobody generated, one without a title, one without a heading.
	assert.Contains(t, ofDir, "4 files checked: 0 errors, 0 warnings, 8 info. The bundle is conformant.")
	assert.Contains(t, ofStore, "3 files checked: 0 errors, 0 warnings, 8 info. The bundle is conformant.")
}
