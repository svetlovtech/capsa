package api

import (
	"net/http"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The strip's pair and a bundle's row: /status answers the chunks
// with a vector of the configured identity over all of them — two counts, the
// total less the pending ones — and the process's memory as two numbers,
// never a path; `?rows=1` adds a row a bundle, whose counts add up to the
// pair. Without a provider no chunk is indexed: every one is pending.
func TestAdminStatusCountsChunks(t *testing.T) {
	svc, h, admin := adminAPI(t)
	tok, err := svc.Tokens().Authenticate(t.Context(), admin)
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
// A bundle's row carries its edges — the links that leave its concepts, as the import reports them — on both
// doors and among the status's rows; the status's totals add none of them up. A bundle-restricted token reads its
// bundles' rows alone.
func TestBundlesCarryTheirLinksOnBothDoors(t *testing.T) {
	svc, h, admin := adminAPI(t)
	r := call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"empty"}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	writer := &store.Token{Name: nameTest, Scopes: []string{store.ScopeWrite}}
	for _, c := range []struct{ path, links string }{{"notes/b", ""}, {"notes/hub", "- [b](b.md)\n"}, {"notes/second", "- [b](b.md)\n- [hub](hub.md)\n"}} {
		_, _, err := svc.PutConcept(t.Context(), writer, slugOps, c.path, "---\ntype: Note\n---\n# "+c.path+"\n\nThe body of the note.\n\n"+c.links)
		require.NoError(t, err, c.path)
	}
	linksOf := func(raw []any) map[string]float64 {
		out := map[string]float64{}
		for _, item := range raw {
			row := item.(map[string]any)
			links, ok := row["links"].(float64)
			require.True(t, ok, "%v: the row carries links", row["slug"])
			out[row["slug"].(string)] = links
		}
		return out
	}

	// The door of the automations asks `read`; a bearer unrestricted reads every bundle.
	reader, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	for path, tok := range map[string]string{"/api/admin/bundles": admin, "/api/v1/bundles": reader} {
		r := call(t, h, methodGET, path, tok, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		list, ok := r.body.([]any)
		require.True(t, ok, r.raw)
		assert.Equal(t, map[string]float64{"empty": 0, slugOps: 3}, linksOf(list), path)
	}

	r = call(t, h, methodGET, "/api/admin/status?rows=1", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	obj := r.obj()
	rows, ok := obj["bundles"].([]any)
	require.True(t, ok, r.raw)
	assert.Equal(t, map[string]float64{"empty": 0, slugOps: 3}, linksOf(rows), "a row a bundle, among the status's rows")
	for _, key := range []string{"links", "links_total", "edges", "edges_total"} {
		assert.NotContains(t, obj, key, "the status's totals add no edges up")
	}

	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin, store.ScopeRead}, []string{slugOps})
	require.NoError(t, err)
	for _, path := range []string{"/api/admin/bundles", "/api/v1/bundles"} {
		r := call(t, h, methodGET, path, restricted, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		list, ok := r.body.([]any)
		require.True(t, ok, r.raw)
		assert.Equal(t, map[string]float64{slugOps: 3}, linksOf(list), "%s: its bundles alone", path)
	}
}

// reads it: /status stays whole-installation data, refused to that token.
func TestAdminBundlesCarryTheIndexingRow(t *testing.T) {
	svc, h, admin := adminAPI(t)
	r := call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"ops","title":"ops"}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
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
