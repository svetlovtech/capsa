package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The lanes of the board, as the service names them.
const (
	laneReady      = "ready"
	laneWaiting    = "waiting"
	laneInProgress = "in_progress"
	laneAttention  = "attention"
	laneClosed     = "closed"
)

// board is one read of the board, decoded: the lanes by their name.
func board(t *testing.T, h http.Handler, admin string) map[string]map[string]any {
	t.Helper()
	r := call(t, h, methodGET, "/api/admin/bundles/ops/tasks/board", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	return lanesOf(t, r.obj()["lanes"])
}

// lanesOf is the board's lanes by name: the count, the cards' paths and
// whether the lane has more.
func lanesOf(t *testing.T, raw any) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	for _, c := range raw.([]any) {
		m := c.(map[string]any)
		shown := m["cards"].([]any)
		paths := make([]string, 0, len(shown))
		for _, card := range shown {
			paths = append(paths, card.(map[string]any)["path"].(string))
		}
		out[m["lane"].(string)] = map[string]any{"count": m["count"], "paths": paths, "more": m["more"], "cards": m["cards"]}
	}
	return out
}

// cardOf is one card of a lane, by its path.
func cardOf(t *testing.T, col map[string]any, path string) map[string]any {
	t.Helper()
	for _, card := range col["cards"].([]any) {
		if card.(map[string]any)["path"] == path {
			return card.(map[string]any)
		}
	}
	require.FailNow(t, "no card", path)
	return nil
}

// The board is one read with every lane: the counts, the cards in the
// board's order (by rank, the reordered task first), what a card waits for
// by the tasks' names, and the first card of Ready as what task_claim next
// takes. A page of a lane says it has more.
func TestAdminTaskBoard(t *testing.T) {
	_, h, admin := adminAPI(t)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"ops"}`).status)
	for _, body := range []string{bodyTaskA, `{"title":"Second","path":"tasks/b","depends_on":["tasks/a"]}`, `{"title":"Third","path":"tasks/c"}`} {
		require.Equal(t, http.StatusCreated, call(t, h, methodPOST, urlTasks, admin, body).status, body)
	}
	// The board's order is the rank's: c goes to the front.
	require.Equal(t, http.StatusOK, call(t, h, methodPOST, urlTasksReorder, admin, `{"path":"tasks/c","rank":1}`).status)

	r := call(t, h, methodGET, "/api/admin/bundles/ops/tasks/board", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	lanes := lanesOf(t, r.obj()["lanes"])
	listed := r.obj()["lanes"].([]any)
	names := make([]string, 0, len(listed))
	for _, c := range listed {
		names = append(names, c.(map[string]any)["lane"].(string))
	}
	assert.Equal(t, []string{laneReady, laneWaiting, laneInProgress, laneAttention, laneClosed}, names, "the five lanes, in order")
	assert.InDelta(t, float64(3), r.obj()["total"], 0)
	assert.Equal(t, pathTaskC, r.obj()["next"], "the first card of Ready in the board's order")
	ready, waiting := lanes[laneReady], lanes[laneWaiting]
	assert.InDelta(t, float64(2), ready["count"], 0)
	assert.Equal(t, []string{pathTaskC, pathTaskA}, ready["paths"], "by rank, not by path")
	assert.Equal(t, false, ready["more"])
	assert.Equal(t, []string{pathTaskB}, waiting["paths"], "a task that waits is not among the ready ones")
	for _, ln := range []string{laneInProgress, laneAttention, laneClosed} {
		assert.InDelta(t, float64(0), lanes[ln]["count"], 0, ln)
		assert.Empty(t, lanes[ln]["paths"], "%s answers an empty list, not null", ln)
	}
	b := cardOf(t, waiting, pathTaskB)
	assert.Equal(t, laneWaiting, b["lane"])
	assert.Equal(t, false, b["ready"])
	assert.Equal(t, []any{map[string]any{"path": pathTaskA, "title": titleFirst}}, b["waits_for"], "what it waits for, by the name")
	assert.InDelta(t, float64(0), b["notes"], 0)
	assert.InDelta(t, float64(1), cardOf(t, ready, pathTaskC)["rank"], 0)
	assert.Equal(t, true, cardOf(t, ready, pathTaskC)["ready"])
	_, hasLease := b["lease"]
	assert.False(t, hasLease, "a card nobody holds carries no lease")
	_, hasHealth := b["health"]
	assert.False(t, hasHealth, "a card nobody holds carries no health")
	_, hasReason := b["reason"]
	assert.False(t, hasReason, "a card outside the attention lane carries no reason")
	assert.NotContains(t, r.raw, "content", "the board carries no body")

	// The journal on the card: the count and the newest note, as it is stored — the older ones are the
	// journal's page, not the card's.
	var newest map[string]any
	for _, text := range []string{"first note", "the newest note"} {
		n := call(t, h, methodPOST, urlTasksNotes, admin, fmt.Sprintf(`{"path":"tasks/b","text":%q}`, text))
		require.Equal(t, http.StatusCreated, n.status, n.raw)
		newest = n.obj()["note"].(map[string]any)
	}
	r = call(t, h, methodGET, "/api/admin/bundles/ops/tasks/board", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	lanes = lanesOf(t, r.obj()["lanes"])
	b = cardOf(t, lanes[laneWaiting], pathTaskB)
	assert.InDelta(t, float64(2), b["notes"], 0)
	note := b["last_note"].(map[string]any)
	assert.Equal(t, "the newest note", note["text"])
	assert.Equal(t, newest["id"], note["id"], "the newest, not the first")
	assert.Equal(t, newest["at"], note["at"])
	assert.Equal(t, newest["actor"], note["actor"])
	_, hasNote := cardOf(t, lanes[laneReady], pathTaskC)["last_note"]
	assert.False(t, hasNote, "a card without a note carries none")
	assert.NotContains(t, r.raw, "first note", "the older notes are the journal's page")
	assert.NotContains(t, r.raw, "content", "the board carries no body")

	// A page: one card a lane, and Ready says it has more.
	r = call(t, h, methodGET, "/api/admin/bundles/ops/tasks/board?limit=1", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	lanes = lanesOf(t, r.obj()["lanes"])
	assert.Equal(t, []string{pathTaskC}, lanes[laneReady]["paths"])
	assert.Equal(t, true, lanes[laneReady]["more"])
	assert.InDelta(t, float64(2), lanes[laneReady]["count"], 0, "the count is the lane's, not the page's")
	assert.Equal(t, false, lanes[laneWaiting]["more"])
}

// A move is the transition its arrow means. The claim is the session's; a card an agent claimed
// does not move — it comes back with the holder named; a completed task makes the blocked one
// ready; cancel, reopen, fail and the double move of a closed card are each a version through the
// service.
func TestAdminTaskMove(t *testing.T) {
	svc, h, admin := adminAPI(t)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"ops"}`).status)
	for _, body := range []string{bodyTaskA, `{"title":"Second","path":"tasks/b","depends_on":["tasks/a"]}`, `{"title":"Third","path":"tasks/c"}`} {
		require.Equal(t, http.StatusCreated, call(t, h, methodPOST, urlTasks, admin, body).status, body)
	}
	move := func(body string) resp { return call(t, h, methodPOST, urlTasksMove, admin, body) }

	// A blocked card does not move: refused, and the card says why.
	r := move(`{"path":"tasks/b","to":"in_progress"}`)
	require.Equal(t, http.StatusBadRequest, r.status, r.raw)
	assert.Contains(t, r.obj()["detail"], "waits for tasks/a")
	assert.Equal(t, statusOpen, r.obj()["task"].(map[string]any)["status"])

	// Open → in progress: a claim by the session's token.
	r = move(`{"path":"tasks/a","to":"in_progress"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, statusInProgress, r.obj()["status"])
	cols := board(t, h, admin)
	assert.Equal(t, []string{pathTaskC}, cols[laneReady]["paths"], "the blocked one is not ready")
	assert.Equal(t, []string{pathTaskB}, cols[laneWaiting]["paths"])
	assert.Equal(t, pathTaskC, nextOf(t, h, admin, slugOps))
	a := cardOf(t, cols[statusInProgress], pathTaskA)
	lease := a["lease"].(map[string]any)
	assert.True(t, strings.HasPrefix(lease["holder"].(string), "admin:"), "the session's token holds it: %v", lease["holder"])
	assert.Equal(t, "admin-api", lease["harness"], "the route names the entry")
	assert.NotEmpty(t, lease["expires_at"])
	r = call(t, h, methodGET, "/api/admin/audit?limit=100", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	claims := 0
	for _, e := range r.obj()["audit"].([]any) {
		m := e.(map[string]any)
		if m["action"] == "task.claim" && m["path"] == pathTaskA {
			claims++
			assert.True(t, strings.HasPrefix(m["actor"].(string), "admin:"), "the audit row names the caller: %v", m["actor"])
		}
	}
	assert.Equal(t, 1, claims)

	// An agent claims the third through its own token while the page is
	// open: its card does not move for the session — it comes back.
	_, agent, err := svc.Tokens().CreateToken(t.Context(), nameTest, "worker", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	_, err = svc.ClaimTask(t.Context(), agent, slugOps, pathTaskC, "")
	require.NoError(t, err)
	cols = board(t, h, admin)
	assert.Equal(t, []string{pathTaskA, pathTaskC}, cols[statusInProgress]["paths"])
	assert.Equal(t, "worker", cardOf(t, cols[statusInProgress], pathTaskC)["lease"].(map[string]any)["holder"])
	r = move(`{"path":"tasks/c","to":"done"}`)
	require.Equal(t, http.StatusForbidden, r.status, r.raw)
	assert.Contains(t, r.obj()["detail"], "held by another token (worker)")
	back := r.obj()["task"].(map[string]any)
	assert.Equal(t, statusInProgress, back["status"], "the card as it is, not as it was dropped")
	assert.Equal(t, "worker", back["lease"].(map[string]any)["holder"])
	r = move(`{"path":"tasks/c","to":"cancelled"}`)
	assert.Equal(t, http.StatusForbidden, r.status, r.raw)

	// The session's own card completes; the blocked one becomes ready.
	r = move(`{"path":"tasks/a","to":"done"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	cols = board(t, h, admin)
	assert.Equal(t, []string{pathTaskB}, cols[laneReady]["paths"])
	assert.Equal(t, true, cardOf(t, cols[laneReady], pathTaskB)["ready"])
	assert.Empty(t, cols[laneWaiting]["paths"], "nothing waits any more")
	assert.Equal(t, pathTaskB, nextOf(t, h, admin, slugOps))
	assert.Equal(t, []any{}, cardOf(t, cols[laneReady], pathTaskB)["waits_for"], "nothing to wait for now")

	// Cancel, reopen, a claim, a fail, a reopen again: a version each.
	for i, step := range []struct{ body, status string }{
		{`{"path":"tasks/b","to":"cancelled"}`, statusCancelled},
		{`{"path":"tasks/b","to":"open"}`, statusOpen},
		{`{"path":"tasks/b","to":"in_progress"}`, statusInProgress},
		{`{"path":"tasks/b","to":"failed","reason":"gave up"}`, statusFailed},
		{`{"path":"tasks/b","to":"open"}`, statusOpen},
	} {
		r = move(step.body)
		require.Equal(t, http.StatusOK, r.status, step.body+" "+r.raw)
		assert.Equal(t, step.status, r.obj()["status"], "step %d", i)
		assert.InDelta(t, float64(i+2), r.obj()["version"], 0, "a version a move", i)
	}

	// A closed card dragged to in progress is reopened and claimed: the
	// card lands where it was dropped, and the session holds it.
	r = move(`{"path":"tasks/a","to":"in_progress"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, statusInProgress, r.obj()["status"])
	cols = board(t, h, admin)
	assert.Equal(t, []string{pathTaskA, pathTaskC}, cols[statusInProgress]["paths"])
	assert.True(t, strings.HasPrefix(cardOf(t, cols[statusInProgress], pathTaskA)["lease"].(map[string]any)["holder"].(string), "admin:"), "the session holds it again")
	assert.Empty(t, cols[laneClosed]["paths"])
}

// nextOf is the board's first ready card of Open.
func nextOf(t *testing.T, h http.Handler, admin, slug string) string {
	t.Helper()
	r := call(t, h, methodGET, "/api/admin/bundles/"+slug+"/tasks/board", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	return r.obj()["next"].(string)
}

// The refusals of a move: the column must be one of the five and not the
// card's own; an unknown task is not found and answers no card.
func TestAdminTaskMoveRefusals(t *testing.T) {
	_, h, admin := adminAPI(t)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"ops"}`).status)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, urlTasks, admin, bodyTaskA).status)
	for name, c := range map[string]struct{ path, body, detail string }{
		caseNoPath:          {urlTasksMove, `{"to":"done"}`, detailPathRequired},
		detailUnknownColumn: {urlTasksMove, `{"path":"tasks/a","to":"later"}`, detailUnknownColumn},
		"no column":         {urlTasksMove, `{"path":"tasks/a"}`, detailUnknownColumn},
		"the card's own":    {urlTasksMove, `{"path":"tasks/a","to":"open"}`, "is already open"},
		detailUnknownTask:   {urlTasksMove, `{"path":"tasks/ghost","to":"done"}`, detailNotFound},
		detailUnknownBundle: {"/api/admin/bundles/ghost/tasks/move", `{"path":"tasks/a","to":"done"}`, detailNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			want := http.StatusBadRequest
			if c.detail == detailNotFound {
				want = http.StatusNotFound
			}
			r := call(t, h, methodPOST, c.path, admin, c.body)
			assert.Equal(t, want, r.status, r.raw)
			assert.Contains(t, r.obj()["detail"], c.detail)
			if c.detail == detailNotFound {
				assert.Nil(t, r.obj()["task"], "no card is guessed")
			}
		})
	}
	// The task is untouched: one version, still open.
	r := call(t, h, methodGET, "/api/admin/bundles/ops/tasks?status=all", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.InDelta(t, float64(1), r.obj()["tasks"].([]any)[0].(map[string]any)["version"], 0)
}

// The bundle restriction holds as on every read: a foreign bundle is not
// found, like an unknown one, and a move into it answers the same.
func TestAdminTaskBoardBundleRestriction(t *testing.T) {
	svc, h, admin := adminAPI(t)
	for _, slug := range []string{slugOps, slugBeta} {
		require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, fmt.Sprintf(`{"slug":%q}`, slug)).status)
	}
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles/beta/tasks", admin, bodyTaskA).status)
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)

	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/bundles/beta/tasks/board", restricted, "").status)
	assert.Equal(t, http.StatusNotFound, call(t, h, methodPOST, "/api/admin/bundles/beta/tasks/move", restricted, `{"path":"tasks/a","to":"done"}`).status)
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/bundles/beta/tasks/edit?path=tasks/a", restricted, "").status)
	assert.Equal(t, http.StatusNotFound, call(t, h, methodPOST, "/api/admin/bundles/beta/tasks/edit", restricted, `{"path":"tasks/a","title":"X"}`).status)
	r := call(t, h, methodGET, "/api/admin/bundles/ops/tasks/board", restricted, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, slugOps, r.obj()["bundle"])
	assert.InDelta(t, float64(0), r.obj()["total"], 0)
}

// The card's editor: the form reads the task's fields and the version it read them at; the save
// changes the fields given — an absent one stays — and the type, the status and the rank stay as
// written. One audit row, concept.edit, names the fields and never their text. A card another
// token holds is refused with the holder, and a version that moved is a conflict, never an overwrite.
func TestAdminTaskEdit(t *testing.T) {
	svc, h, admin := adminAPI(t)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"ops"}`).status)
	for _, body := range []string{
		bodyTaskA,
		`{"title":"Second","path":"tasks/b","description":"second","body":"Do it","depends_on":["tasks/a"]}`,
	} {
		require.Equal(t, http.StatusCreated, call(t, h, methodPOST, urlTasks, admin, body).status, body)
	}
	form := func() map[string]any {
		r := call(t, h, methodGET, "/api/admin/bundles/ops/tasks/edit?path=tasks/b", admin, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		return r.obj()
	}
	edit := func(body string) resp {
		return call(t, h, methodPOST, urlTasksEdit, admin, body)
	}

	// The form: the fields as stored and the version the save sends back.
	f := form()
	assert.Equal(t, pathTaskB, f["path"])
	assert.Equal(t, "Second", f["title"])
	assert.Equal(t, "second", f["description"])
	assert.Equal(t, "Do it", f["body"])
	assert.Equal(t, []any{pathTaskA}, f["depends_on"])
	assert.Equal(t, statusOpen, f["status"])
	assert.InDelta(t, float64(1), f["version"], 0)

	// The whole form: a title with a colon, the dependencies removed, a body.
	r := edit(`{"path":"tasks/b","title":"Second: revised","description":"the second","depends_on":[],"body":"Do it again","expected_version":1}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, "Second: revised", r.obj()["title"])
	assert.Equal(t, pathTaskB, r.obj()["path"], "the path is the task's id: it does not follow the title")
	assert.Equal(t, statusOpen, r.obj()["status"])
	assert.InDelta(t, float64(2), r.obj()["version"], 0)
	assert.Equal(t, true, r.obj()["changed"])
	f = form()
	assert.Equal(t, "the second", f["description"])
	assert.Equal(t, "Do it again", f["body"])
	assert.Equal(t, []any{}, f["depends_on"], "no dependency: an empty list, not null")
	cols := board(t, h, admin)
	assert.Equal(t, true, cardOf(t, cols[laneReady], pathTaskB)["ready"], "nothing to wait for any more")
	r = call(t, h, methodGET, "/api/admin/bundles/ops/concepts/tasks/b", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	content := r.obj()["content"].(string)
	assert.Contains(t, content, "type: Task\n")
	assert.Contains(t, content, "status: open\n", "the status stays as written")
	assert.NotContains(t, content, "x-capsa-depends-on", "the dependency block is gone, its items with it")

	// The row names the fields and the task, never the text.
	r = call(t, h, methodGET, "/api/admin/audit?limit=5", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	rows := r.obj()["audit"].([]any)
	require.NotEmpty(t, rows)
	last := rows[0].(map[string]any)
	assert.Equal(t, "concept.edit", last["action"])
	assert.Equal(t, pathTaskB, last["path"])
	assert.NotContains(t, r.raw, "Do it again")
	assert.NotContains(t, r.raw, "revised")

	// The session claims the card on the board and puts it first: an edit of
	// its title leaves the status and the rank as they are, and the body.
	require.Equal(t, http.StatusOK, call(t, h, methodPOST, urlTasksMove, admin, `{"path":"tasks/b","to":"in_progress"}`).status)
	require.Equal(t, http.StatusOK, call(t, h, methodPOST, urlTasksReorder, admin, `{"path":"tasks/b","rank":7}`).status)
	r = edit(`{"path":"tasks/b","title":"Third time"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, statusInProgress, r.obj()["status"], "a claimed task stays claimed by a session that holds it")
	f = form()
	assert.Equal(t, "Third time", f["title"])
	assert.Equal(t, "Do it again", f["body"], "an absent field stays as it is")
	assert.Equal(t, "the second", f["description"])
	cols = board(t, h, admin)
	assert.InDelta(t, float64(7), cardOf(t, cols[statusInProgress], pathTaskB)["rank"], 0)
	assert.Equal(t, statusInProgress, cardOf(t, cols[statusInProgress], pathTaskB)["status"])

	// The same text again: a success that changes nothing.
	r = edit(`{"path":"tasks/b","title":"Third time"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, false, r.obj()["changed"])
	assert.InDelta(t, float64(4), r.obj()["version"], 0)

	// A version that moved: a conflict, and the task is as it was.
	r = edit(`{"path":"tasks/b","body":"over someone","expected_version":2}`)
	assert.Equal(t, http.StatusConflict, r.status, r.raw)
	assert.Equal(t, "Do it again", form()["body"])

	// An agent holds the first task: the session's edit is refused, the holder
	// named, and nothing is written.
	_, agent, err := svc.Tokens().CreateToken(t.Context(), nameTest, "worker", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	_, err = svc.ClaimTask(t.Context(), agent, slugOps, pathTaskA, "")
	require.NoError(t, err)
	r = edit(`{"path":"tasks/a","title":"Not mine to write"}`)
	assert.Equal(t, http.StatusForbidden, r.status, r.raw)
	assert.Contains(t, r.obj()["detail"], "held by another token (worker)")
	r = call(t, h, methodGET, "/api/admin/bundles/ops/tasks/edit?path=tasks/a", admin, "")
	assert.Equal(t, titleFirst, r.obj()["title"])

	for name, c := range map[string]struct {
		path, body, detail string
		want               int
	}{
		"no path":               {urlTasksEdit, `{"title":"X"}`, detailPathRequired, http.StatusBadRequest},
		"no field":              {urlTasksEdit, `{"path":"tasks/a"}`, "names no field", http.StatusBadRequest},
		"an empty title":        {urlTasksEdit, `{"path":"tasks/a","title":"  "}`, "a task needs a title", http.StatusBadRequest},
		detailUnknownTask:       {urlTasksEdit, `{"path":"tasks/ghost","title":"X"}`, detailNotFound, http.StatusNotFound},
		detailUnknownBundle:     {"/api/admin/bundles/ghost/tasks/edit", `{"path":"tasks/a","title":"X"}`, detailNotFound, http.StatusNotFound},
		"an unknown dependency": {urlTasksEdit, `{"path":"tasks/a","depends_on":["tasks/ghost"]}`, "is not a task of the bundle", http.StatusNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			r := call(t, h, methodPOST, c.path, admin, c.body)
			assert.Equal(t, c.want, r.status, r.raw)
			assert.Contains(t, r.obj()["detail"], c.detail)
		})
	}
	// A dependency again: written as taskFile writes it, at the key's column.
	r = edit(`{"path":"tasks/b","depends_on":["tasks/a"]}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	r = call(t, h, methodGET, "/api/admin/bundles/ops/concepts/tasks/b", admin, "")
	assert.Contains(t, r.obj()["content"], "x-capsa-depends-on:\n- tasks/a\n")

	assert.Equal(t, http.StatusBadRequest, call(t, h, methodGET, urlTasksEdit, admin, "").status, "the form needs the path")
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/bundles/ops/tasks/edit?path=tasks/ghost", admin, "").status)
}
