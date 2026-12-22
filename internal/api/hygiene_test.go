package api

import (
	"encoding/base64"
	"io"
	"log/slog"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
	"github.com/svetlovtech/capsa/okf"
)

// The hygiene route on both APIs: where the mess of a stored bundle is,
// behind the read scope — counts and identifiers only. A foreign bundle and
// an unknown one answer 404.
func TestHygieneRoute(t *testing.T) {
	f := newV1Fix(t)
	for _, door := range []struct{ name, path, jwt string }{
		{"the admin API", "/api/admin/bundles/ops/hygiene", f.admin},
		{"/api/v1, a reader", V1Prefix + "/bundles/ops/hygiene", f.reader},
		{"/api/v1, read and write", V1Prefix + "/bundles/ops/hygiene", f.full},
	} {
		r := call(t, f.h, methodGET, door.path, door.jwt, "")
		require.Equal(t, http.StatusOK, r.status, "%s: %s", door.name, r.raw)
		body := r.obj()
		assert.Equal(t, slugOps, body["bundle"], door.name)
		assert.EqualValues(t, 2, body["concepts"], door.name)
		assert.EqualValues(t, 1, body["current"], door.name, "a task is not current knowledge")
		assert.EqualValues(t, 1, body["islands"], door.name, "the how-to; a task never is one")
		assert.EqualValues(t, 2, body["no_description"], door.name, "the how-to and the task")
		assert.Len(t, body["by_folder"].([]any), 2, door.name)
		assert.Len(t, body["by_type"].([]any), 2, door.name)
		assert.Len(t, body["by_writer"].([]any), 1, door.name)
		assert.NotContains(t, r.raw, "Шаг один", door.name, "counts only: no body in the answer")
	}

	// The least scope that fits it is read.
	assert.Equal(t, http.StatusForbidden, call(t, f.h, methodGET, V1Prefix+"/bundles/ops/hygiene", f.writer, "").status, "a token without read")
	// The token's restriction: another bundle's is not found; its own answers.
	assert.Equal(t, http.StatusNotFound, call(t, f.h, methodGET, V1Prefix+"/bundles/else/hygiene", f.other, "").status)
	assert.Equal(t, http.StatusOK, call(t, f.h, methodGET, V1Prefix+"/bundles/ops/hygiene", f.other, "").status)
	assert.Equal(t, http.StatusNotFound, call(t, f.h, methodGET, "/api/admin/bundles/ghost/hygiene", f.admin, "").status)
}

// duplicatesAPI mounts the routes over a service with an embeddings provider and a bundle of three notes whose near
// edges the pass made, and answers the mux, the service and an admin token.
func duplicatesAPI(t *testing.T) (*http.ServeMux, *service.Service, string) {
	t.Helper()
	svc := service.New(teststore.Store(t), embedtest.NewFake(store.VectorDim),
		slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{})
	h := NewHandler(svc)
	mux := http.NewServeMux()
	h.Register(mux)
	admin, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "admin", []string{store.ScopeAdmin}, nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, call(t, mux, methodPOST, "/api/admin/bundles", admin, `{"slug":"ops"}`).status)
	require.Equal(t, http.StatusCreated, call(t, mux, methodPOST, "/api/admin/bundles", admin, `{"slug":"else"}`).status)
	writer := &store.Token{Name: nameTest, Scopes: []string{store.ScopeWrite}}
	for i, p := range []string{"notes/a", "notes/b", "notes/c"} {
		_, _, err := svc.PutConcept(t.Context(), writer, slugOps, p, "---\ntype: Note\n---\n# "+p+"\n\n"+p+" the note number "+string(rune('a'+i))+"\n")
		require.NoError(t, err, p)
	}
	_, err = svc.IndexPass(t.Context(), 256)
	require.NoError(t, err)
	_, err = svc.NearPassAll(t.Context(), 256)
	require.NoError(t, err)
	return mux, svc, admin
}

// The duplicates route on both APIs: one page of a base's pairs of near documents — identifiers and figures alone,
// the heaviest first — behind the read scope. Without a provider the page is empty and says so. A foreign bundle and
// an unknown one answer 404; a cursor of another bundle is 400 before anything is read; no title and no body is in
// an answer.
func TestHygieneDuplicatesRoute(t *testing.T) {
	f := newV1Fix(t)
	r := call(t, f.h, methodGET, "/api/admin/bundles/ops/hygiene/duplicates", f.admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, slugOps, r.obj()["bundle"])
	assert.Equal(t, false, r.obj()["identity"], "no embeddings provider: no edge was ever made")
	assert.Equal(t, []any{}, r.obj()["pairs"], "never null")
	assert.EqualValues(t, 0, r.obj()["total"])
	_, has := r.obj()["next_cursor"]
	assert.False(t, has)
	assert.Equal(t, http.StatusForbidden, call(t, f.h, methodGET, V1Prefix+"/bundles/ops/hygiene/duplicates", f.writer, "").status, "a token without read")

	h, svc, admin := duplicatesAPI(t)
	reader, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	for _, door := range []struct{ name, path, jwt string }{
		{"the admin API", "/api/admin/bundles/ops/hygiene/duplicates?limit=1", admin},
		{"/api/v1, a reader", V1Prefix + "/bundles/ops/hygiene/duplicates?limit=1", reader},
	} {
		r := call(t, h, methodGET, door.path, door.jwt, "")
		require.Equal(t, http.StatusOK, r.status, "%s: %s", door.name, r.raw)
		body := r.obj()
		assert.Equal(t, true, body["identity"], door.name)
		pairs := body["pairs"].([]any)
		require.Len(t, pairs, 1, door.name)
		pair := pairs[0].(map[string]any)
		assert.Equal(t, "notes/a", pair["a"], "the paths in path order")
		assert.Equal(t, "notes/b", pair["b"])
		score, ok := pair["score"].(float64)
		require.True(t, ok, "a figure: the weight")
		assert.GreaterOrEqual(t, score, float64(0))
		assert.LessOrEqual(t, score, float64(1), "a cosine: 1 the nearest")
		assert.Contains(t, pair, "both")
		assert.EqualValues(t, 1, pair["a_version"])
		assert.Equal(t, okf.StatusStable, pair["a_status"])
		assert.Equal(t, okf.StatusStable, pair["b_status"])
		assert.GreaterOrEqual(t, body["total"], float64(1), door.name)
		assert.Contains(t, body, "mutual", door.name)
		assert.NotContains(t, r.raw, "the note number", door.name, "no body in the answer")
		assert.NotContains(t, r.raw, "title", door.name, "no title in the answer")
		cursor, _ := body["next_cursor"].(string)
		require.NotEmpty(t, cursor, "a page of one of three: more follow")
		next := call(t, h, methodGET, door.path+"&cursor="+cursor, door.jwt, "")
		require.Equal(t, http.StatusOK, next.status, next.raw)
		following := next.obj()["pairs"].([]any)
		require.NotEmpty(t, following, door.name)
		assert.NotEqual(t, pair, following[0].(map[string]any), "the page behind the cursor skips nothing and repeats nothing")
	}
	// A limit above a hundred answers a hundred, not an error.
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/admin/bundles/ops/hygiene/duplicates?limit=500", admin, "").status)
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/admin/bundles/ops/hygiene/duplicates?limit=-1", admin, "").status, "a negative limit answers the same page as one above a hundred")

	// The token's restriction: another bundle's is not found; its own answers.
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-reader", []string{store.ScopeRead}, []string{slugOps})
	require.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, V1Prefix+"/bundles/else/hygiene/duplicates", restricted, "").status)
	r = call(t, h, methodGET, V1Prefix+"/bundles/ops/hygiene/duplicates?limit=1", restricted, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	cursor := r.obj()["next_cursor"].(string)
	// The cursor belongs to ops: sent with another bundle it is refused before anything is read — for the admin,
	// and for the restricted token, whose foreign bundle would answer 404 after it.
	bad := call(t, h, methodGET, "/api/admin/bundles/else/hygiene/duplicates?cursor="+cursor, admin, "")
	assert.Equal(t, http.StatusBadRequest, bad.status, bad.raw)
	assert.Equal(t, http.StatusBadRequest, call(t, h, methodGET, V1Prefix+"/bundles/ops/hygiene/duplicates?cursor=bm90LWE", reader, "").status, "not one this route made")
	// Another route's cursor of the same bundle — a review's: the bundle under the same name, no score and no path —
	// was followed as this route's and asked the store for a place that is not one. It is refused before anything is
	// read — a restricted token learns nothing of a base by sending it —, and so is this route's own naming no place.
	encode := func(c string) string { return base64.RawURLEncoding.EncodeToString([]byte(c)) }
	reviews := encode(`{"b":"ops","r":"all","l":"","after":"notes/a","pl":0}`)
	assert.Equal(t, http.StatusBadRequest, call(t, h, methodGET, "/api/admin/bundles/ops/hygiene/duplicates?cursor="+reviews, admin, "").status, "a review's cursor of the same bundle")
	assert.Equal(t, http.StatusBadRequest, call(t, h, methodGET, V1Prefix+"/bundles/else/hygiene/duplicates?cursor="+reviews, restricted, "").status, "refused before the base is looked for")
	for _, bare := range []string{`{"r":"hygiene/duplicates","b":"ops"}`, `{"r":"hygiene/duplicates","b":"ops","s":"0.9","a":"notes/a"}`, `{"r":"hygiene/duplicates","b":"ops","s":"0.9","p":"notes/b"}`} {
		assert.Equal(t, http.StatusBadRequest, call(t, h, methodGET, "/api/admin/bundles/ops/hygiene/duplicates?cursor="+encode(bare), admin, "").status, "%s: no place in the page", bare)
	}
	// A score the store could not cast — a word, a number without end — reached its statement and answered 500; it is
	// a cursor naming no place, refused before the service as the bare ones are.
	for _, score := range []string{"invalid", "0.9.1", "NaN", "Infinity", "1e99"} {
		c := encode(`{"r":"hygiene/duplicates","b":"ops","s":"` + score + `","a":"notes/a","p":"notes/b"}`)
		assert.Equal(t, http.StatusBadRequest, call(t, h, methodGET, "/api/admin/bundles/ops/hygiene/duplicates?cursor="+c, admin, "").status, "score %q: not a place", score)
	}
	// A cursor of this route's, of this bundle, naming a place is followed.
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/admin/bundles/ops/hygiene/duplicates?limit=1&cursor="+encode(`{"r":"hygiene/duplicates","b":"ops","s":"0.5","a":"notes/a","p":"notes/b"}`), admin, "").status)
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/bundles/ghost/hygiene/duplicates", admin, "").status)
	// The cursor is refused before the base is looked for, as the review's is: a restricted token sending its own
	// cursor with another name learns nothing of that base.
	assert.Equal(t, http.StatusBadRequest, call(t, h, methodGET, V1Prefix+"/bundles/else/hygiene/duplicates?cursor="+cursor, restricted, "").status)

	// The line is of the lint group: a token whose groups leave it out is refused on both doors.
	lintless, _, err := svc.Tokens().CreateTokenWithGroups(t.Context(), nameTest, "no-lint", []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}, nil, []string{"memory"})
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, call(t, h, methodGET, "/api/admin/bundles/ops/hygiene/duplicates", lintless, "").status)
	assert.Equal(t, http.StatusForbidden, call(t, h, methodGET, V1Prefix+"/bundles/ops/hygiene/duplicates", lintless, "").status)
}
