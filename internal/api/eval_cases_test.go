package api

import (
	"encoding/base64"
	"encoding/json"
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
	writer, _, err := svc.Tokens().CreateToken(ctx, nameTest, "writer", []string{store.ScopeRead, store.ScopeWrite}, nil)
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
	restricted, _, err := svc.Tokens().CreateToken(ctx, nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{"ops"})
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

// evalPage is the eval of a base as the test reads it: the figures and the page's rows.
type evalPage struct {
	Bundle  string `json:"bundle"`
	Result  string `json:"result"`
	Figures struct {
		Cases         int64  `json:"cases"`
		Solved        int64  `json:"solved"`
		NotSolved     int64  `json:"not_solved"`
		TargetMissing int64  `json:"target_missing"`
		Unrun         int64  `json:"unrun"`
		Regressed     int64  `json:"regressed"`
		LastRunAt     string `json:"last_run_at"`
	} `json:"figures"`
	Cases []struct {
		ID        int64  `json:"id"`
		Path      string `json:"path"`
		Section   string `json:"section"`
		Tool      string `json:"tool"`
		Mode      string `json:"mode"`
		KeptBy    string `json:"kept_by"`
		Result    string `json:"result"`
		ResultAt  string `json:"result_at"`
		Regressed bool   `json:"regressed"`
	} `json:"cases"`
	NextCursor string `json:"next_cursor"`
}

// ids are the page's rows by their id, in the page's order.
func (p *evalPage) ids() []int64 {
	out := make([]int64, 0, len(p.Cases))
	for i := range p.Cases {
		out = append(out, p.Cases[i].ID)
	}
	return out
}

// The eval of a base answers the quality of the search as the last run over the reviewed set left it — the base's
// figures and a page of its cases, identifiers alone, in their order — and what is not asked for is refused before
// anything is read; an unknown base is not found, a foreign one as well, and a token without the admin scope is
// refused by the gate. The questions are invented for this test, and none reaches the eval's answer.
func TestAdminBundleEval(t *testing.T) {
	st := teststore.Store(t)
	svc, h, admin := adminOver(t, st)
	ctx := t.Context()
	_, holder, err := svc.Tokens().CreateToken(ctx, nameTest, "eval-runner", []string{store.ScopeAdmin}, nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"kb","title":"KB"}`).status)
	file := "---\ntype: Note\n---\n# Care\n\nRinse it weekly.\n\n## Descaling\n\nVinegar, then a rinse.\n"
	require.Equal(t, http.StatusCreated, call(t, h, methodPut, "/api/admin/bundles/kb/concepts/kettle/care", admin, fmt.Sprintf(`{"content":%q}`, file)).status)
	kb, err := st.GetBundle(ctx, "kb")
	require.NoError(t, err)
	questions := []string{"where is the kettle descaled", "how often is the kettle rinsed", "what descales the kettle", "which kettle needs a rinse", "why descale a kettle", "who descales the kettle"}
	var kept []int64
	keep := func(i int) {
		require.NoError(t, st.QueryLog(ctx, "tok-agent", "memory_search", questions[i], kb.ID, "hybrid", time.Millisecond, 0, nil, nil, nil))
		entries, err := svc.RecentQueries(ctx, 5)
		require.NoError(t, err)
		r := call(t, h, methodPOST, "/api/admin/eval/cases", admin, fmt.Sprintf(`{"entry":%d,"path":"kettle/care","section":"Descaling"}`, entries[0].ID))
		require.Equal(t, http.StatusCreated, r.status, r.raw)
		kept = append(kept, int64(r.obj()["id"].(float64)))
	}
	run := func(results map[int]store.EvalCaseResult, at time.Time) {
		writes := make([]store.EvalCaseResultWrite, 0, len(results))
		for i, kind := range results {
			writes = append(writes, store.EvalCaseResultWrite{ID: kept[i], Result: kind})
		}
		_, err := svc.RecordEvalCases(ctx, holder, "kb", writes, at)
		require.NoError(t, err)
	}
	read := func(query string) resp { return call(t, h, methodGET, "/api/admin/bundles/kb/eval"+query, admin, "") }
	pageOf := func(r resp) *evalPage {
		require.Equal(t, http.StatusOK, r.status, r.raw)
		var p evalPage
		require.NoError(t, json.Unmarshal([]byte(r.raw), &p))
		for _, question := range questions {
			assert.NotContains(t, r.raw, question, "the question's text never reaches the eval's answer")
		}
		assert.NotContains(t, r.raw, "from_entry", "the logged search a case was kept from is not here either")
		return &p
	}

	for i := range 5 {
		keep(i)
	}
	// No run yet: every case unrun, no stamp, the rows by their id; the filter is absent from the answer.
	r := read("")
	p := pageOf(r)
	assert.Equal(t, "kb", p.Bundle)
	_, has := r.obj()["result"]
	assert.False(t, has, "every case: no filter is read back")
	assert.Equal(t, "5 0 0 0 5 0", fmt.Sprint(p.Figures.Cases, p.Figures.Solved, p.Figures.NotSolved, p.Figures.TargetMissing, p.Figures.Unrun, p.Figures.Regressed))
	assert.Empty(t, p.Figures.LastRunAt)
	assert.Equal(t, kept[:5], p.ids())
	assert.Equal(t, "kettle/care", p.Cases[0].Path)
	assert.Equal(t, "Descaling", p.Cases[0].Section)
	assert.Equal(t, "memory_search", p.Cases[0].Tool)
	assert.Equal(t, "hybrid", p.Cases[0].Mode)
	assert.Equal(t, "admin:admin", p.Cases[0].KeptBy)
	assert.Equal(t, "", p.Cases[0].Result)
	assert.Empty(t, p.Cases[0].ResultAt)
	assert.False(t, p.Cases[0].Regressed)

	// The first run solves every case; a case kept since stands unrun; the second run loses one and a target.
	first := time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC)
	run(map[int]store.EvalCaseResult{0: store.EvalCaseSolved, 1: store.EvalCaseSolved, 2: store.EvalCaseSolved, 3: store.EvalCaseSolved, 4: store.EvalCaseSolved}, first)
	keep(5)
	second := first.Add(time.Hour)
	run(map[int]store.EvalCaseResult{0: store.EvalCaseNotSolved, 1: store.EvalCaseSolved, 2: store.EvalCaseTargetMissing, 3: store.EvalCaseSolved, 4: store.EvalCaseSolved}, second)
	r = read("")
	p = pageOf(r)
	assert.Equal(t, "6 3 1 1 1 1", fmt.Sprint(p.Figures.Cases, p.Figures.Solved, p.Figures.NotSolved, p.Figures.TargetMissing, p.Figures.Unrun, p.Figures.Regressed))
	assert.Contains(t, p.Figures.LastRunAt, "2026-12-22T02:00")
	assert.Equal(t, []int64{kept[0], kept[2], kept[5], kept[1], kept[3], kept[4]}, p.ids(), "a case that regressed, a target gone, one no run answered, then the solved — each by its id")
	assert.Equal(t, string(store.EvalCaseNotSolved), p.Cases[0].Result)
	assert.True(t, p.Cases[0].Regressed)
	assert.Contains(t, p.Cases[0].ResultAt, "2026-12-22T02:00")
	assert.Equal(t, "", p.Cases[2].Result)
	assert.Empty(t, p.Cases[2].ResultAt)
	assert.Equal(t, string(store.EvalCaseTargetMissing), p.Cases[1].Result)
	assert.False(t, p.Cases[1].Regressed, "a target gone is no regression")
	assert.Empty(t, p.NextCursor, "a small page is the last")

	// The filter is read back, the figures stay the base's, and the page is the one it names.
	for _, c := range []struct {
		filter string
		want   []int64
	}{{"regressed", kept[:1]}, {"not_solved", kept[:1]}, {"target_missing", kept[2:3]}, {"unrun", kept[5:6]}, {"solved", []int64{kept[1], kept[3], kept[4]}}} {
		p = pageOf(read("?result=" + c.filter))
		assert.Equal(t, c.filter, p.Result, c.filter)
		assert.Equal(t, c.want, p.ids(), c.filter)
		assert.Equal(t, "6 3 1 1 1 1", fmt.Sprint(p.Figures.Cases, p.Figures.Solved, p.Figures.NotSolved, p.Figures.TargetMissing, p.Figures.Unrun, p.Figures.Regressed), c.filter)
	}

	// The cursor: a page cut by its limit says where the next begins; no row twice, none left out.
	two := pageOf(read("?limit=2"))
	assert.Equal(t, []int64{kept[0], kept[2]}, two.ids())
	require.NotEmpty(t, two.NextCursor)
	four := pageOf(read("?limit=2&cursor=" + two.NextCursor))
	assert.Equal(t, []int64{kept[5], kept[1]}, four.ids())
	require.NotEmpty(t, four.NextCursor)
	last := pageOf(read("?limit=2&cursor=" + four.NextCursor))
	assert.Equal(t, []int64{kept[3], kept[4]}, last.ids())
	assert.Empty(t, last.NextCursor, "the last page names no next")
	for _, asked := range []string{"result=fine", "result=Solved", "result=solved&cursor=" + two.NextCursor, "result=regressed&cursor=" + two.NextCursor, "cursor=zzz", "cursor=" + base64.RawURLEncoding.EncodeToString([]byte(`{"rank":9,"id":1}`))} {
		assert.Equal(t, http.StatusBadRequest, call(t, h, methodGET, "/api/admin/bundles/kb/eval?"+asked, admin, "").status, asked)
	}

	// The restriction holds as on every read, and the scope is the administrator's.
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/bundles/ghost/eval", admin, "").status)
	writer, _, err := svc.Tokens().CreateToken(ctx, nameTest, "writer", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, call(t, h, methodGET, "/api/admin/bundles/kb/eval", writer, "").status, "the eval of a base is the administrator's")
	restricted, _, err := svc.Tokens().CreateToken(ctx, nameTest, "kb-admin", []string{store.ScopeAdmin}, []string{"kb"})
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/admin/bundles/kb/eval", restricted, "").status, "its own base")
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"beta"}`).status)
	foreign := call(t, h, methodGET, "/api/admin/bundles/beta/eval", restricted, "")
	require.Equal(t, http.StatusNotFound, foreign.status, foreign.raw)
	assert.NotContains(t, foreign.raw, `"kb"`)
	// A base with no case: zeros, an empty list and no stamp.
	empty := call(t, h, methodGET, "/api/admin/bundles/beta/eval", admin, "")
	require.Equal(t, http.StatusOK, empty.status, empty.raw)
	assert.Equal(t, map[string]any{"bundle": "beta", "figures": map[string]any{"cases": float64(0), "solved": float64(0), "not_solved": float64(0), "target_missing": float64(0), "unrun": float64(0), "regressed": float64(0)}, "cases": []any{}}, empty.obj())

	// /api/v1 does not have the line: the eval of a base stays under /api/admin, behind the admin scope.
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/v1/bundles/kb/eval", admin, "").status)
	index := call(t, h, methodGET, "/api/v1", admin, "")
	require.Equal(t, http.StatusOK, index.status, index.raw)
	assert.NotContains(t, index.raw, "bundles/{slug}/eval")
}
