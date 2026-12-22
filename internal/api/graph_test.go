package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// graphToday is the map's answer as it stands without near=1: the keys the
// route answers, in their order and none beside them.
type graphToday struct {
	Bundle    string              `json:"bundle"`
	Nodes     []service.GraphNode `json:"nodes"`
	Links     []service.GraphLink `json:"links"`
	Total     int                 `json:"total"`
	LeftOut   int                 `json:"left_out"`
	Truncated bool                `json:"truncated"`
	Islands   int                 `json:"islands"`
	Tasks     int                 `json:"tasks"`
}

// todayAgain is an answer read through graphToday and written again: equal to
// the route's bytes while the route answers nothing beside today's keys.
func todayAgain(t *testing.T, raw string) string {
	t.Helper()
	var today graphToday
	require.NoError(t, json.Unmarshal([]byte(raw), &today))
	again, err := json.Marshal(today)
	require.NoError(t, err)
	return string(again)
}

// The map's route answers the link graph in one read: the bundle, its
// stars and lines; a limit under the count says what it left out. An unknown
// bundle is not found, a foreign one as well — its own is open. Without
// near=1 the answer is what it always was, byte for byte.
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
	assert.Equal(t, todayAgain(t, r.raw), strings.TrimSpace(r.raw), "the answer is what it was before the near edges")

	r = call(t, h, methodGET, "/api/admin/bundles/ops/graph?limit=1", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, true, r.obj()["truncated"])
	assert.InDelta(t, float64(1), r.obj()["left_out"], 0)
	assert.Len(t, r.obj()["nodes"].([]any), 1)

	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/bundles/ghost/graph", admin, "").status)

	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/admin/bundles/ops/graph", restricted, "").status)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"beta"}`).status)
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/bundles/beta/graph", restricted, "").status, "a foreign bundle reads as not found")
}

// nearAPI mounts the admin routes over a service with an embeddings provider,
// on a bundle of three notes whose vectors and near edges are made, and
// answers the mux, an admin token and the notes' paths.
func nearAPI(t *testing.T) (mux *http.ServeMux, admin string, paths []string) {
	t.Helper()
	svc := service.New(teststore.Store(t), embedtest.NewFake(store.VectorDim),
		slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{})
	h := NewHandler(svc)
	mux = http.NewServeMux()
	h.Register(mux)
	var err error
	admin, _, err = svc.Tokens().CreateToken(t.Context(), nameTest, "admin", []string{store.ScopeAdmin}, nil)
	require.NoError(t, err)
	paths = []string{"notes/a", "notes/b", "notes/c"}
	writer := &store.Token{Name: nameTest, Scopes: []string{store.ScopeWrite}}
	for i, p := range paths {
		_, _, err := svc.PutConcept(t.Context(), writer, slugOps, p, "---\ntype: Note\n---\n# "+p+"\n\n"+p+" the note number "+string(rune('a'+i))+"\n")
		require.NoError(t, err, p)
	}
	_, err = svc.IndexPass(t.Context(), 256)
	require.NoError(t, err)
	_, err = svc.NearPassAll(t.Context(), 256)
	require.NoError(t, err)
	return mux, admin, paths
}

// Asked with near=1, the map's route answers in its one read the near edges
// the configured identity made between two of its stars, each with its score,
// and says how many stars wait for the pass; without the parameter, and with
// any other value, the answer carries neither.
func TestAdminBundleGraphAnswersTheNearEdges(t *testing.T) {
	h, admin, paths := nearAPI(t)
	stars := map[string]bool{"notes/a": true, "notes/b": true, "notes/c": true}

	r := call(t, h, methodGET, "/api/admin/bundles/ops/graph?near=1", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	near, ok := r.obj()["near"].([]any)
	require.True(t, ok, "the edges are asked for and made: %s", r.raw)
	assert.NotEmpty(t, near)
	assert.NotContains(t, r.obj(), "near_pending", "no star waits: the pass ran")
	ends := make([]string, 0, len(near))
	for _, e := range near {
		edge := e.(map[string]any)
		assert.True(t, stars[edge["from"].(string)] && stars[edge["to"].(string)], "an edge joins two stars the map draws: %s", r.raw)
		assert.NotEqual(t, edge["from"], edge["to"])
		score := edge["score"].(float64)
		assert.GreaterOrEqual(t, score, float64(-1), "a cosine")
		assert.LessOrEqual(t, score, float64(1))
		ends = append(ends, edge["from"].(string)+" "+edge["to"].(string))
	}
	assert.LessOrEqual(t, len(near), 3*len(paths), "a concept keeps three edges at most")
	assert.True(t, slices.IsSorted(ends), "the edges are in path order, by their ends: %v", ends)

	plain := call(t, h, methodGET, "/api/admin/bundles/ops/graph", admin, "")
	require.Equal(t, http.StatusOK, plain.status, plain.raw)
	assert.Equal(t, todayAgain(t, plain.raw), strings.TrimSpace(plain.raw))
	assert.NotContains(t, plain.raw, `"near`)
	for _, asked := range []string{"?near=0", "?near=true", "?near="} {
		other := call(t, h, methodGET, "/api/admin/bundles/ops/graph"+asked, admin, "")
		require.Equal(t, http.StatusOK, other.status, other.raw)
		assert.Equal(t, strings.TrimSpace(plain.raw), strings.TrimSpace(other.raw), "%s is not the question", asked)
	}
}

// Without an embeddings provider no near edge is the configured identity's
// and every star waits: asked with near=1, the route says how many, and
// answers no edge; a foreign bundle is still not found.
func TestAdminBundleGraphNearWithoutAProvider(t *testing.T) {
	svc, h, admin := adminAPI(t)
	writer := &store.Token{Name: nameTest, Scopes: []string{store.ScopeWrite}}
	for _, p := range []string{"notes/b", "notes/hub"} {
		_, _, err := svc.PutConcept(t.Context(), writer, slugOps, p, "---\ntype: Note\n---\n# "+p+"\n\nThe body of the note.\n")
		require.NoError(t, err, p)
	}

	r := call(t, h, methodGET, "/api/admin/bundles/ops/graph?near=1", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.InDelta(t, float64(2), r.obj()["near_pending"], 0, "both stars wait for the pass")
	assert.NotContains(t, r.obj(), "near", "no edge is made")

	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"beta"}`).status)
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/bundles/beta/graph?near=1", restricted, "").status, "a foreign bundle reads as not found")
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/admin/bundles/ops/graph?near=1", restricted, "").status)
}
