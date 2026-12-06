package api

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The map's route answers the service's graph in one read: the bundle, its
// stars and lines; a limit under the count says what it left out. An unknown
// bundle is not found, a foreign one as well — its own is open.
func TestAdminBundleGraph(t *testing.T) {
	svc, h, admin := adminAPI(t)
	writer := &store.Token{Name: nameTest, Scopes: []string{store.ScopeWrite}}
	for _, c := range []struct{ path, links string }{{"notes/b", ""}, {"notes/hub", "- [b](b.md)\n"}} {
		_, _, err := svc.PutConcept(t.Context(), writer, slugOps, c.path, "---\ntype: Note\n---\n# "+c.path+"\n\nThe body of the note.\n\n"+c.links)
		require.NoError(t, err, c.path)
	}

	r := call(t, h, methodGET, "/api/admin/bundles/ops/graph", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, slugOps, r.obj()["bundle"])
	assert.InDelta(t, float64(2), r.obj()["total"], 0)
	assert.Equal(t, false, r.obj()["truncated"])
	assert.Len(t, r.obj()["nodes"].([]any), 2)
	assert.Len(t, r.obj()["links"].([]any), 1)
	assert.NotContains(t, r.raw, "The body of the note", "a star carries no text")

	r = call(t, h, methodGET, "/api/admin/bundles/ops/graph?limit=1", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, true, r.obj()["truncated"])
	assert.InDelta(t, float64(1), r.obj()["left_out"], 0)
	assert.Len(t, r.obj()["nodes"].([]any), 1)

	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/bundles/ghost/graph", admin, "").status)

	restricted, _, err := svc.CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/admin/bundles/ops/graph", restricted, "").status)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"beta"}`).status)
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/bundles/beta/graph", restricted, "").status, "a foreign bundle reads as not found")
}
