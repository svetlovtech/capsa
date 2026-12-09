package api

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
)

// readOnlyRoot is a bundle whose index.md carries the read-only policy: a note beside it.
func readOnlyRoot(t *testing.T) string {
	t.Helper()
	files := map[string]string{
		"index.md":      "---\nokf_version: \"0.3\"\ntitle: \"KB\"\ndescription: \"The knowledge base\"\nx-capsa-write: read_only\n---\n\n# KB\n\n- [Kept](notes/kept.md)\n",
		"notes/kept.md": "---\ntype: Note\ntitle: Kept\ndescription: A kept note.\n---\n# Kept\n\nText.\n",
	}
	root := t.TempDir()
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
	}
	return root
}

// A read-only bundle refuses the console's put with the policy and the way: 403, and the reason
// in the body.
func TestAReadOnlyBundleRefusesTheConsolePut(t *testing.T) {
	svc, h, admin := adminAPI(t)
	_, err := svc.ImportBundleWith(t.Context(), "import", readOnlyRoot(t), slugOps, service.ImportOptions{})
	require.NoError(t, err)

	r := call(t, h, http.MethodPut, "/api/admin/bundles/ops/concepts/notes/kept", admin, `{"content":"---\ntype: Note\ntitle: Kept\ndescription: A kept note.\n---\n# Kept\n\nChanged.\n"}`)
	assert.Equal(t, http.StatusForbidden, r.status, r.raw)
	assert.Contains(t, r.raw, "bundle ops is read-only (x-capsa-write: read_only in its manifest): only capsa import writes it")

	r = call(t, h, http.MethodPut, "/api/admin/bundles/ops/concepts/notes/new", admin, `{"content":"---\ntype: Note\ntitle: New\ndescription: A note.\n---\n# New\n\nText.\n"}`)
	assert.Equal(t, http.StatusForbidden, r.status, r.raw)
	r = call(t, h, methodGET, "/api/admin/bundles/ops/concepts/notes/new", admin, "")
	assert.Equal(t, http.StatusNotFound, r.status, "nothing was stored by the refused put")
}
