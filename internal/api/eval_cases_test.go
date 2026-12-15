package api

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// evalCasesAudited counts the rows of the audit log of the reviewed set's kinds: an action and its identifiers.
func evalCasesAudited(t *testing.T, h http.Handler, admin string) map[string]int {
	t.Helper()
	r := call(t, h, methodGET, "/api/admin/audit?limit=100", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	actions := map[string]int{}
	for _, e := range r.obj()["audit"].([]any) {
		m := e.(map[string]any)
		if !strings.HasPrefix(m["action"].(string), "eval.case.") {
			continue
		}
		actions[m["action"].(string)]++
		assert.Contains(t, []string{"admin:admin", "api:admin"}, m["actor"], "the door the keep or the drop came through, the token's name")
		assert.Equal(t, "kettle/care", m["path"], "the row's path is the intended file's")
		detail := m["detail"].(map[string]any)
		assert.NotContains(t, fmt.Sprint(detail), "where is the kettle descaled", "identifiers alone, never a question")
	}
	return actions
}

// The reviewed set through the admin API: a base's cases, a keep from a logged search, a drop — behind the admin
// scope, on /api/v1 never; a base outside a restricted token's reach is 404; a client never sends a question's text
// and one never reaches an answer's error. The question is invented for this test.
func TestEvalCasesRoutes(t *testing.T) {
	st := teststore.Store(t)
	svc, h, admin := adminOver(t, st)
	ctx := t.Context()
	writer, _, err := svc.CreateToken(ctx, nameTest, "writer", []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"kb","title":"KB"}`).status)
	file := "---\ntype: Note\n---\n# Care\n\nRinse it weekly.\n\n## Descaling\n\nVinegar, then a rinse.\n"
	require.Equal(t, http.StatusCreated, call(t, h, methodPut, "/api/admin/bundles/kb/concepts/kettle/care", admin, fmt.Sprintf(`{"content":%q}`, file)).status)
	kb, err := st.GetBundle(ctx, "kb")
	require.NoError(t, err)
	const question = "where is the kettle descaled"
	require.NoError(t, st.QueryLog(ctx, "tok-agent", "memory_search", question, kb.ID, "hybrid", time.Millisecond, 0, nil, nil, nil))
	entries, err := svc.RecentQueries(ctx, 5)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	entry := entries[0].ID
	keep := func(path, body string) resp { return call(t, h, methodPOST, path, admin, body) }

	// The scope is asked first: a writer is 403 on both doors, and no credential is 401.
	for _, c := range []struct{ method, path, body string }{
		{methodGET, "/api/admin/eval/cases?bundle=kb", ""},
		{methodPOST, "/api/admin/eval/cases", fmt.Sprintf(`{"entry":%d,"path":"kettle/care"}`, entry)},
		{http.MethodDelete, "/api/admin/eval/cases/1", ""},
	} {
		assert.Equal(t, http.StatusForbidden, call(t, h, c.method, c.path, writer, c.body).status, c.path)
	}
	assert.Equal(t, http.StatusUnauthorized, call(t, h, methodGET, "/api/admin/eval/cases?bundle=kb", "", "").status)

	// The list is empty until a case is kept; an unknown base is 404.
	list := call(t, h, methodGET, "/api/admin/eval/cases?bundle=kb", admin, "")
	require.Equal(t, http.StatusOK, list.status, list.raw)
	assert.Equal(t, map[string]any{"cases": []any{}}, list.obj())
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/eval/cases?bundle=no-such", admin, "").status)

	// The body's shape is refused before the service is asked — a question sent by a client is not a field.
	assert.Equal(t, http.StatusBadRequest, keep("/api/admin/eval/cases", fmt.Sprintf(`{"entry":%d}`, entry)).status)
	assert.Equal(t, http.StatusBadRequest, keep("/api/admin/eval/cases", fmt.Sprintf(`{"entry":%d,"path":"kettle/care","question":"sent by a client"}`, entry)).status)

	// A keep: 201, and the question, the tool and the mode are the log's.
	first := keep("/api/admin/eval/cases", fmt.Sprintf(`{"entry":%d,"path":"kettle/care","section":"Descaling"}`, entry))
	require.Equal(t, http.StatusCreated, first.status, first.raw)
	one := first.obj()
	assert.Equal(t, question, one["query"])
	assert.Equal(t, "kb", one["bundle"])
	assert.Equal(t, "memory_search", one["tool"])
	assert.Equal(t, "hybrid", one["mode"])
	assert.Equal(t, "kettle/care", one["path"])
	assert.Equal(t, "Descaling", one["section"])
	assert.Equal(t, float64(entry), one["from_entry"])
	assert.Equal(t, "admin:admin", one["kept_by"])
	assert.Equal(t, "", one["result"], "no run has answered it")
	assert.Equal(t, false, one["regressed"])
	assert.Equal(t, map[string]int{store.ActionEvalCaseKeep: 1}, evalCasesAudited(t, h, admin))

	// The same save again, under another spelling of the heading: 200, the same case, no new row.
	again := keep("/api/admin/eval/cases", fmt.Sprintf(`{"entry":%d,"path":"kettle/care","section":"descaling"}`, entry))
	require.Equal(t, http.StatusOK, again.status, again.raw)
	assert.Equal(t, one["id"], again.obj()["id"])
	assert.Equal(t, map[string]int{store.ActionEvalCaseKeep: 1}, evalCasesAudited(t, h, admin), "a repeated save writes no row")
	list = call(t, h, methodGET, "/api/admin/eval/cases?bundle=kb", admin, "")
	require.Equal(t, http.StatusOK, list.status, list.raw)
	cases, ok := list.obj()["cases"].([]any)
	require.True(t, ok, list.raw)
	require.Len(t, cases, 1)

	// The refusals of a keep: a search of every base, an entry no row has, a file and a section the base does not
	// hold — and a question never reaches an answer's error.
	const everyQuestion = "who signs the offboarding form"
	require.NoError(t, st.QueryLog(ctx, "tok-agent", "memory_search", everyQuestion, "", "hybrid", time.Millisecond, 0, nil, nil, nil))
	entries, err = svc.RecentQueries(ctx, 5)
	require.NoError(t, err)
	every := entries[0].ID
	r := keep("/api/admin/eval/cases", fmt.Sprintf(`{"entry":%d,"path":"kettle/care"}`, every))
	assert.Equal(t, http.StatusBadRequest, r.status, r.raw)
	assert.NotContains(t, r.raw, everyQuestion)
	assert.Equal(t, http.StatusNotFound, keep("/api/admin/eval/cases", fmt.Sprintf(`{"entry":%d,"path":"kettle/care"}`, every+100)).status)
	assert.Equal(t, http.StatusNotFound, keep("/api/admin/eval/cases", fmt.Sprintf(`{"entry":%d,"path":"kettle/gone"}`, entry)).status)
	assert.Equal(t, http.StatusNotFound, keep("/api/admin/eval/cases", fmt.Sprintf(`{"entry":%d,"path":"kettle/care","section":"Warranty"}`, entry)).status)
	assert.Equal(t, map[string]int{store.ActionEvalCaseKeep: 1}, evalCasesAudited(t, h, admin), "a refused keep writes no row")

	// A token restricted to another base: the base, the entry and the case are as unknown — and no slug leaks.
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"ops","title":"Ops"}`).status)
	restricted, _, err := svc.CreateToken(ctx, nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{"ops"})
	require.NoError(t, err)
	id := strconv.FormatInt(int64(one["id"].(float64)), 10)
	for _, c := range []struct{ method, path, body string }{
		{methodGET, "/api/admin/eval/cases?bundle=kb", ""},
		{methodPOST, "/api/admin/eval/cases", fmt.Sprintf(`{"entry":%d,"path":"kettle/care"}`, entry)},
		{http.MethodDelete, "/api/admin/eval/cases/" + id, ""},
	} {
		r := call(t, h, c.method, c.path, restricted, c.body)
		assert.Equal(t, http.StatusNotFound, r.status, c.path)
		assert.NotContains(t, r.raw, `"kb"`, c.path)
	}
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/admin/eval/cases?bundle=ops", restricted, "").status, "its own base: an empty list")

	// The drop: the id is the answer; not twice; an id that is no number is 400.
	dropped := call(t, h, http.MethodDelete, "/api/admin/eval/cases/"+id, admin, "")
	require.Equal(t, http.StatusOK, dropped.status, dropped.raw)
	assert.Equal(t, map[string]any{"id": one["id"]}, dropped.obj())
	assert.Equal(t, http.StatusNotFound, call(t, h, http.MethodDelete, "/api/admin/eval/cases/"+id, admin, "").status)
	assert.Equal(t, http.StatusBadRequest, call(t, h, http.MethodDelete, "/api/admin/eval/cases/x", admin, "").status)
	assert.Equal(t, map[string]int{store.ActionEvalCaseKeep: 1, store.ActionEvalCaseDrop: 1}, evalCasesAudited(t, h, admin))
	list = call(t, h, methodGET, "/api/admin/eval/cases?bundle=kb", admin, "")
	require.Equal(t, http.StatusOK, list.status, list.raw)
	assert.Empty(t, list.obj()["cases"])

	// /api/v1 does not have the lines: the reviewed set stays under /api/admin, behind the admin scope.
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/v1/eval/cases?bundle=kb", admin, "").status)
	index := call(t, h, methodGET, "/api/v1", admin, "")
	require.Equal(t, http.StatusOK, index.status, index.raw)
	assert.NotContains(t, index.raw, "eval/cases")
}
