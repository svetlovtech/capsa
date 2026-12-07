package api

import (
	"net/http"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The strip's pair and a bundle's row (step U1g): /status answers the chunks
// with a vector of the configured identity over all of them — two counts, the
// total less the pending ones — and the process's memory as two numbers,
// never a path; `?rows=1` adds a row a bundle, whose counts add up to the
// pair. Without a provider no chunk is indexed: every one is pending.
func TestAdminStatusCountsChunks(t *testing.T) {
	svc, h, admin := adminAPI(t)
	tok, err := svc.Authenticate(t.Context(), admin)
	require.NoError(t, err)
	for _, slug := range []string{slugOps, "empty"} {
		r := call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"`+slug+`","title":"`+slug+`"}`)
		require.Equal(t, http.StatusCreated, r.status, r.raw)
	}
	for _, path := range []string{pathDeploy, "howto/rollback"} {
		_, _, err := svc.PutConcept(t.Context(), tok, slugOps, path, "---\ntype: How-to\n---\nDeploy\n\n"+path+"\n\n## Steps\n\nOne step.\n")
		require.NoError(t, err)
	}

	r := call(t, h, methodGET, "/api/admin/status", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	obj := r.obj()
	total, _ := obj["chunks_total"].(float64)
	indexed, _ := obj["chunks_indexed"].(float64)
	assert.Greater(t, total, float64(0), "the concepts' chunks are counted")
	assert.InDelta(t, float64(0), indexed, 0, "no provider: nothing is indexed")
	assert.Equal(t, false, obj["embeddings"])
	assert.NotContains(t, obj, "bundles", "the poll's answer carries no row: the listing is asked apart")

	// `?rows=1` is the same answer with a row a bundle.
	r = call(t, h, methodGET, "/api/admin/status?rows=1", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	obj = r.obj()
	withRows, _ := obj["chunks_total"].(float64)
	assert.InDelta(t, total, withRows, 0, "the same total with and without the rows")
	withRows, _ = obj["chunks_indexed"].(float64)
	assert.InDelta(t, indexed, withRows, 0)

	rows, _ := obj["bundles"].([]any)
	require.Len(t, rows, 2, "a row a bundle, by slug")
	var sum float64
	for _, item := range rows {
		row := item.(map[string]any)
		chunks, _ := row["chunks"].(float64)
		idx, _ := row["indexed"].(float64)
		pending, _ := row["pending"].(float64)
		assert.InDelta(t, chunks, idx+pending, 0, "%v: indexed and pending are all of a bundle's chunks", row["slug"])
		sum += chunks
	}
	assert.InDelta(t, total, sum, 0, "the rows add up to the total")
	assert.Equal(t, "empty", rows[0].(map[string]any)["slug"])
	assert.InDelta(t, float64(0), rows[0].(map[string]any)["chunks"], 0, "a bundle nothing hangs under has no object: zero")

	mem, _ := obj["memory"].(map[string]any)
	assert.Greater(t, mem["heap_in_use_bytes"], float64(0), "the heap in use is read")
	if runtime.GOOS == "linux" {
		assert.Greater(t, mem["resident_bytes"], float64(0), "VmRSS is read")
	}
	assert.NotContains(t, r.raw, "/proc", "the memory is a number, never a path")
	assert.NotContains(t, r.raw, "embedding_model", "an identity is not in the answer: the strip says none or some")
}

// The pair is on a bundle's own listing too, where a bundle-restricted token
// reads it: /status stays whole-installation data, refused to that token.
func TestAdminBundlesCarryTheIndexingRow(t *testing.T) {
	svc, h, admin := adminAPI(t)
	r := call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"ops","title":"ops"}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	restricted, _, err := svc.CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)

	r = call(t, h, methodGET, "/api/admin/bundles", restricted, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	list, _ := r.body.([]any)
	require.Len(t, list, 1, "its bundles alone")
	row := list[0].(map[string]any)
	for _, key := range []string{"concepts", "chunks", "indexed", "pending_chunks"} {
		assert.Contains(t, row, key)
	}
	assert.Equal(t, http.StatusForbidden, call(t, h, methodGET, "/api/admin/status", restricted, "").status, "the whole installation's figures stay refused")
}
