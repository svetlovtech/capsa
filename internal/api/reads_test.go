package api

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The GET of one concept counts its opening on both HTTP doors and answers its reads; a listing asked by
// reads answers each row's, pages by its own cursor and refuses a cursor of another listing; the default
// listing's rows carry none; a foreign bundle is unknown, reads or not.
func TestAdminConceptReads(t *testing.T) {
	svc, _, _ := adminAPI(t)
	// The fixture's admin token holds the admin scope alone, and write does not imply read: both doors are read
	// with a token that holds both.
	admin, _, err := svc.CreateToken(t.Context(), nameTest, "reads-admin", []string{store.ScopeAdmin, store.ScopeRead}, nil)
	require.NoError(t, err)
	mux := http.NewServeMux()
	NewHandler(svc).Register(mux)
	h := http.Handler(mux)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, fmt.Sprintf(`{"slug":%q,"title":"ops"}`, slugOps)).status)
	for _, p := range []string{"a", "b"} {
		require.Equal(t, http.StatusCreated, call(t, h, "PUT", "/api/admin/bundles/ops/concepts/notes/"+p, admin,
			fmt.Sprintf(`{"content":"---\ntype: Note\n---\nNote %s.\n"}`, p)).status)
	}
	opened := func(door string) map[string]any {
		r := call(t, h, methodGET, "/api/"+door+"/bundles/ops/concepts/notes/a", admin, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		reads, ok := r.obj()["reads"].(map[string]any)
		require.True(t, ok, "the concept's view answers reads: %s", r.raw)
		return reads
	}
	first := opened("v1")
	assert.Contains(t, first, "last_opened_at")
	delete(first, "last_opened_at")
	assert.Equal(t, map[string]any{"shown_vector": float64(0), "shown_word": float64(0), "shown_w": float64(0), "opened": float64(1),
		"rank_weight": float64(0), "use": float64(1)}, first, "the first opening, on /api/v1")
	assert.Contains(t, opened("admin"), "last_opened_at")
	assert.Equal(t, float64(3), opened("admin")["opened"], "each GET on either door is one opening: this is the third")
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/v1/bundles/ops/concepts/notes/ghost", admin, "").status)

	// The default listing is what it was: its rows carry no reads.
	plain := call(t, h, methodGET, "/api/admin/bundles/ops/concepts", admin, "")
	require.Equal(t, http.StatusOK, plain.status, plain.raw)
	rows := plain.obj()["concepts"].([]any)
	require.Len(t, rows, 2)
	for _, row := range rows {
		assert.NotContains(t, row, "reads")
	}
	assert.NotContains(t, plain.obj(), "next_cursor")

	bySort := func(door, query string) resp {
		r := call(t, h, methodGET, "/api/"+door+"/bundles/ops/concepts?"+query, admin, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		return r
	}
	use := bySort("v1", "sort=use")
	rows = use.obj()["concepts"].([]any)
	require.Len(t, rows, 2)
	assert.Equal(t, "notes/a", rows[0].(map[string]any)["path"], "the most used first, by default")
	reads, ok := rows[0].(map[string]any)["reads"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, float64(3), reads["opened"], "both doors' openings are counted in one row")
	assert.Equal(t, float64(3), reads["use"])
	never, ok := rows[1].(map[string]any)["reads"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, map[string]any{"shown_vector": float64(0), "shown_word": float64(0), "shown_w": float64(0), "opened": float64(0),
		"rank_weight": float64(0), "use": float64(0)}, never, "a concept never read answers zeros and no stamp")
	assert.NotContains(t, bySort("admin", "sort=opened").obj(), "next_cursor", "a whole page has no cursor")

	// A page of one row is followed by its cursor; the cursor of another listing is refused.
	page := bySort("admin", url.Values{"sort": {"use"}, "limit": {"1"}}.Encode())
	assert.Len(t, page.obj()["concepts"], 1)
	next, ok := page.obj()["next_cursor"].(string)
	require.True(t, ok, "a cut page names where the next starts: %s", page.raw)
	rest := bySort("admin", url.Values{"sort": {"use"}, "limit": {"1"}, "cursor": {next}}.Encode())
	assert.Equal(t, "notes/b", rest.obj()["concepts"].([]any)[0].(map[string]any)["path"], "no row twice, none left out")
	for _, query := range []string{"sort=bogus", "sort=use&order=sideways", "sort=opened&cursor=" + next, "sort=use&order=asc&cursor=" + next,
		"sort=use&unopened=true&cursor=" + next, "sort=use&cursor=bm90LWEtY3Vyc29y"} {
		assert.Equal(t, http.StatusBadRequest, call(t, h, methodGET, "/api/v1/bundles/ops/concepts?"+query, admin, "").status, query)
	}
	assert.Equal(t, []string{"notes/b"}, pathsOf(bySort("v1", "sort=use&unopened=true").obj()["concepts"]), "never opened directly")

	// The bundle restriction holds on the listing by reads, as on every read.
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, fmt.Sprintf(`{"slug":%q,"title":"beta"}`, slugBeta)).status)
	restricted, _, err := svc.CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin, store.ScopeRead}, []string{slugBeta})
	require.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/v1/bundles/ops/concepts?sort=use", restricted, "").status, "a foreign bundle is unknown, reads or not")
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/v1/bundles/ops/concepts/notes/a", restricted, "").status)
}

// pathsOf is the paths of a listing's rows, in order.
func pathsOf(rows any) []string {
	list, ok := rows.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, row := range list {
		out = append(out, row.(map[string]any)["path"].(string))
	}
	return out
}
