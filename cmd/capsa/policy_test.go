package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// `capsa lint --fix --yes` on a stored read-only bundle says the policy and stores nothing: the
// finding it would fix is still there.
func TestLintFixIsRefusedByAReadOnlyBundle(t *testing.T) {
	client := testdb.New(t)
	t.Setenv(envHelixURL, client.URL())
	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", "")
	t.Setenv("ENV_FILE", filepath.Join(t.TempDir(), "none.env"))

	root := t.TempDir()
	files := map[string]string{
		"index.md":      "---\nokf_version: \"0.3\"\nx-capsa-write: read_only\n---\n\n# KB\n\n- [A](concepts/a.md)\n",
		"concepts/a.md": "---\ntype: Note\n---\n# A\n\nText.\n",
	}
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
	}
	_, err := cliRun(t, "import", flagDir, root, flagSlug, "kb", "--index=false")
	require.NoError(t, err)

	out, err := cliRun(t, cmdLint, flagSlug, "kb")
	require.NoError(t, err, out)
	assert.Contains(t, out, "[OKF-I001]")

	out, err = cliRun(t, cmdLint, flagSlug, "kb", "--fix", "--yes")
	assert.Equal(t, 1, exitCode(err))
	assert.ErrorIs(t, err, service.ErrReadOnly)
	assert.ErrorContains(t, err, "bundle kb is read-only (x-capsa-write: read_only in its manifest): only capsa import writes it")
	assert.NotContains(t, out, "fixed:")

	out, err = cliRun(t, cmdLint, flagSlug, "kb")
	require.NoError(t, err, out)
	assert.Contains(t, out, "[OKF-I001]", "the refused fix stored nothing")
}
