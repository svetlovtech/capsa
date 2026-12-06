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

// board is one read of the board, decoded: the columns by their status.
func board(t *testing.T, h http.Handler, admin string) map[string]map[string]any {
	t.Helper()
	r := call(t, h, "GET", "/api/admin/bundles/ops/tasks/board", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	return columnsOf(t, r.obj()["columns"])
}

// columnsOf is the board's columns by status: the count, the cards' paths
// and whether the column has more.
func columnsOf(t *testing.T, raw any) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	for _, c := range raw.([]any) {
		m := c.(map[string]any)
		shown := m["cards"].([]any)
		paths := make([]string, 0, len(shown))
		for _, card := range shown {
			paths = append(paths, card.(map[string]any)["path"].(string))
		}
		out[m["status"].(string)] = map[string]any{"count": m["count"], "paths": paths, "more": m["more"], "cards": m["cards"]}
	}
	return out
}

// cardOf is one card of a column, by its path.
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

// The board is one read with every column: the counts, the cards in the
// board's order (by rank, the reordered task first), what a card waits for
// by the tasks' names, and the first ready card of Open marked as what
// task_claim next takes. A page of a column says it has more.
func TestAdminTaskBoard(t *testing.T) {
	_, h, admin := adminAPI(t)
	require.Equal(t, http.StatusCreated, call(t, h, "POST", "/api/admin/bundles", admin, `{"slug":"ops"}`).status)
	for _, body := range []string{`{"title":"First","path":"tasks/a"}`, `{"title":"Second","path":"tasks/b","depends_on":["tasks/a"]}`, `{"title":"Third","path":"tasks/c"}`} {
		require.Equal(t, http.StatusCreated, call(t, h, "POST", "/api/admin/bundles/ops/tasks", admin, body).status, body)
	}
	// The board's order is the rank's: c goes to the front.
	require.Equal(t, http.StatusOK, call(t, h, "POST", "/api/admin/bundles/ops/tasks/reorder", admin, `{"path":"tasks/c","rank":1}`).status)

	r := call(t, h, "GET", "/api/admin/bundles/ops/tasks/board", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	cols := columnsOf(t, r.obj()["columns"])
	listed := r.obj()["columns"].([]any)
	statuses := make([]string, 0, len(listed))
	for _, c := range listed {
		statuses = append(statuses, c.(map[string]any)["status"].(string))
	}
	assert.Equal(t, []string{"open", "in_progress", "done", "failed", "cancelled"}, statuses, "the five columns, in order")
	assert.Equal(t, float64(3), r.obj()["total"])
	assert.Equal(t, "tasks/c", r.obj()["next"], "the first ready card of Open in the board's order")
	open := cols["open"]
	assert.Equal(t, float64(3), open["count"])
	assert.Equal(t, []string{"tasks/c", "tasks/a", "tasks/b"}, open["paths"], "by rank, not by path")
	assert.Equal(t, false, open["more"])
	for _, st := range []string{"in_progress", "done", "failed", "cancelled"} {
		assert.Equal(t, float64(0), cols[st]["count"], st)
		assert.Empty(t, cols[st]["paths"], "%s answers an empty list, not null", st)
	}
	b := cardOf(t, open, "tasks/b")
	assert.Equal(t, false, b["ready"])
	assert.Equal(t, []any{map[string]any{"path": "tasks/a", "title": "First"}}, b["waits_for"], "what it waits for, by the name")
	assert.Equal(t, float64(0), b["notes"])
	assert.Equal(t, float64(1), cardOf(t, open, "tasks/c")["rank"])
	assert.Equal(t, true, cardOf(t, open, "tasks/c")["ready"])
	_, hasLease := b["lease"]
	assert.False(t, hasLease, "a card nobody holds carries no lease")
	assert.NotContains(t, r.raw, "content", "the board carries no body")

	// The journal on the card: the count and the newest note, as it is
	// stored — the older ones are the journal's page, not the card's; a
	// card without a note carries none.
	var newest map[string]any
	for _, text := range []string{"first note", "the newest note"} {
		n := call(t, h, "POST", "/api/admin/bundles/ops/tasks/notes", admin, fmt.Sprintf(`{"path":"tasks/b","text":%q}`, text))
		require.Equal(t, http.StatusCreated, n.status, n.raw)
		newest = n.obj()["note"].(map[string]any)
	}
	r = call(t, h, "GET", "/api/admin/bundles/ops/tasks/board", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	open = columnsOf(t, r.obj()["columns"])["open"]
	b = cardOf(t, open, "tasks/b")
	assert.Equal(t, float64(2), b["notes"])
	note := b["last_note"].(map[string]any)
	assert.Equal(t, "the newest note", note["text"])
	assert.Equal(t, newest["id"], note["id"], "the newest, not the first")
	assert.Equal(t, newest["at"], note["at"])
	assert.Equal(t, newest["actor"], note["actor"])
	_, hasNote := cardOf(t, open, "tasks/c")["last_note"]
	assert.False(t, hasNote, "a card without a note carries none")
	assert.NotContains(t, r.raw, "first note", "the older notes are the journal's page")
	assert.NotContains(t, r.raw, "content", "the board carries no body")

	// A page: one card a column, and Open says it has more.
	r = call(t, h, "GET", "/api/admin/bundles/ops/tasks/board?limit=1", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	cols = columnsOf(t, r.obj()["columns"])
	assert.Equal(t, []string{"tasks/c"}, cols["open"]["paths"])
	assert.Equal(t, true, cols["open"]["more"])
	assert.Equal(t, float64(3), cols["open"]["count"], "the count is the column's, not the page's")
}

// A move is the transition its arrow means. The claim is the session's
// (the audit row names the actor); a card an agent claimed does not move —
// it comes back with the holder named; a completed task makes the blocked
// one ready; cancel, reopen, fail and the double move of a closed card are
// each a version through the service.
func TestAdminTaskMove(t *testing.T) {
	svc, h, admin := adminAPI(t)
	require.Equal(t, http.StatusCreated, call(t, h, "POST", "/api/admin/bundles", admin, `{"slug":"ops"}`).status)
	for _, body := range []string{`{"title":"First","path":"tasks/a"}`, `{"title":"Second","path":"tasks/b","depends_on":["tasks/a"]}`, `{"title":"Third","path":"tasks/c"}`} {
		require.Equal(t, http.StatusCreated, call(t, h, "POST", "/api/admin/bundles/ops/tasks", admin, body).status, body)
	}
	move := func(body string) resp { return call(t, h, "POST", "/api/admin/bundles/ops/tasks/move", admin, body) }

	// A blocked card does not move: refused, and the card says why.
	r := move(`{"path":"tasks/b","to":"in_progress"}`)
	require.Equal(t, http.StatusBadRequest, r.status, r.raw)
	assert.Contains(t, r.obj()["detail"], "waits for tasks/a")
	assert.Equal(t, "open", r.obj()["task"].(map[string]any)["status"])

	// Open → in progress: a claim by the session's token.
	r = move(`{"path":"tasks/a","to":"in_progress"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, "in_progress", r.obj()["status"])
	cols := board(t, h, admin)
	assert.Equal(t, []string{"tasks/b", "tasks/c"}, cols["open"]["paths"])
	assert.Equal(t, "tasks/c", nextOf(t, h, admin, "ops"))
	a := cardOf(t, cols["in_progress"], "tasks/a")
	lease := a["lease"].(map[string]any)
	assert.True(t, strings.HasPrefix(lease["holder"].(string), "admin:"), "the session's token holds it: %v", lease["holder"])
	assert.Equal(t, "admin-api", lease["harness"], "the route names the entry (P3c)")
	assert.NotEmpty(t, lease["expires_at"])
	r = call(t, h, "GET", "/api/admin/audit?limit=100", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	claims := 0
	for _, e := range r.obj()["audit"].([]any) {
		m := e.(map[string]any)
		if m["action"] == "task.claim" && m["path"] == "tasks/a" {
			claims++
			assert.True(t, strings.HasPrefix(m["actor"].(string), "admin:"), "the audit row names the caller: %v", m["actor"])
		}
	}
	assert.Equal(t, 1, claims)

	// An agent claims the third through its own token while the page is
	// open: its card does not move for the session — it comes back.
	_, agent, err := svc.CreateToken(t.Context(), "test", "worker", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	_, err = svc.ClaimTask(t.Context(), agent, "ops", "tasks/c", "")
	require.NoError(t, err)
	cols = board(t, h, admin)
	assert.Equal(t, []string{"tasks/a", "tasks/c"}, cols["in_progress"]["paths"])
	assert.Equal(t, "worker", cardOf(t, cols["in_progress"], "tasks/c")["lease"].(map[string]any)["holder"])
	r = move(`{"path":"tasks/c","to":"done"}`)
	require.Equal(t, http.StatusForbidden, r.status, r.raw)
	assert.Contains(t, r.obj()["detail"], "held by another token (worker)")
	back := r.obj()["task"].(map[string]any)
	assert.Equal(t, "in_progress", back["status"], "the card as it is, not as it was dropped")
	assert.Equal(t, "worker", back["lease"].(map[string]any)["holder"])
	r = move(`{"path":"tasks/c","to":"cancelled"}`)
	assert.Equal(t, http.StatusForbidden, r.status, r.raw)

	// The session's own card completes; the blocked one becomes ready.
	r = move(`{"path":"tasks/a","to":"done"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	cols = board(t, h, admin)
	assert.Equal(t, []string{"tasks/b"}, cols["open"]["paths"])
	assert.Equal(t, true, cardOf(t, cols["open"], "tasks/b")["ready"])
	assert.Equal(t, "tasks/b", nextOf(t, h, admin, "ops"))
	assert.Equal(t, []any{}, cardOf(t, cols["open"], "tasks/b")["waits_for"], "nothing to wait for now")

	// Cancel, reopen, a claim, a fail, a reopen again: a version each.
	for i, step := range []struct{ body, status string }{
		{`{"path":"tasks/b","to":"cancelled"}`, "cancelled"},
		{`{"path":"tasks/b","to":"open"}`, "open"},
		{`{"path":"tasks/b","to":"in_progress"}`, "in_progress"},
		{`{"path":"tasks/b","to":"failed","reason":"gave up"}`, "failed"},
		{`{"path":"tasks/b","to":"open"}`, "open"},
	} {
		r = move(step.body)
		require.Equal(t, http.StatusOK, r.status, step.body+" "+r.raw)
		assert.Equal(t, step.status, r.obj()["status"], "step %d", i)
		assert.Equal(t, float64(i+2), r.obj()["version"], "a version a move", i)
	}

	// A closed card dragged to in progress is reopened and claimed: the
	// card lands where it was dropped, and the session holds it.
	r = move(`{"path":"tasks/a","to":"in_progress"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, "in_progress", r.obj()["status"])
	cols = board(t, h, admin)
	assert.Equal(t, []string{"tasks/a", "tasks/c"}, cols["in_progress"]["paths"])
	assert.True(t, strings.HasPrefix(cardOf(t, cols["in_progress"], "tasks/a")["lease"].(map[string]any)["holder"].(string), "admin:"), "the session holds it again")
	assert.Empty(t, cols["done"]["paths"])
}

// nextOf is the board's first ready card of Open.
func nextOf(t *testing.T, h http.Handler, admin, slug string) string {
	t.Helper()
	r := call(t, h, "GET", "/api/admin/bundles/"+slug+"/tasks/board", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	return r.obj()["next"].(string)
}

// The refusals of a move: the column must be one of the five and not the
// card's own; an unknown task is not found and answers no card.
func TestAdminTaskMoveRefusals(t *testing.T) {
	_, h, admin := adminAPI(t)
	require.Equal(t, http.StatusCreated, call(t, h, "POST", "/api/admin/bundles", admin, `{"slug":"ops"}`).status)
	require.Equal(t, http.StatusCreated, call(t, h, "POST", "/api/admin/bundles/ops/tasks", admin, `{"title":"First","path":"tasks/a"}`).status)
	for name, c := range map[string]struct{ path, body, detail string }{
		"no path in the body": {"/api/admin/bundles/ops/tasks/move", `{"to":"done"}`, "the body needs the task's path"},
		"unknown column":      {"/api/admin/bundles/ops/tasks/move", `{"path":"tasks/a","to":"later"}`, "unknown column"},
		"no column":           {"/api/admin/bundles/ops/tasks/move", `{"path":"tasks/a"}`, "unknown column"},
		"the card's own":      {"/api/admin/bundles/ops/tasks/move", `{"path":"tasks/a","to":"open"}`, "is already open"},
		"unknown task":        {"/api/admin/bundles/ops/tasks/move", `{"path":"tasks/ghost","to":"done"}`, "not found"},
		"unknown bundle":      {"/api/admin/bundles/ghost/tasks/move", `{"path":"tasks/a","to":"done"}`, "not found"},
	} {
		t.Run(name, func(t *testing.T) {
			want := http.StatusBadRequest
			if c.detail == "not found" {
				want = http.StatusNotFound
			}
			r := call(t, h, "POST", c.path, admin, c.body)
			assert.Equal(t, want, r.status, r.raw)
			assert.Contains(t, r.obj()["detail"], c.detail)
			if c.detail == "not found" {
				assert.Nil(t, r.obj()["task"], "no card is guessed")
			}
		})
	}
	// The task is untouched: one version, still open.
	r := call(t, h, "GET", "/api/admin/bundles/ops/tasks?status=all", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, float64(1), r.obj()["tasks"].([]any)[0].(map[string]any)["version"])
}

// The bundle restriction holds as on every read: a foreign bundle is not
// found, like an unknown one; a move into it is forbidden.
func TestAdminTaskBoardBundleRestriction(t *testing.T) {
	svc, h, admin := adminAPI(t)
	for _, slug := range []string{"ops", "beta"} {
		require.Equal(t, http.StatusCreated, call(t, h, "POST", "/api/admin/bundles", admin, fmt.Sprintf(`{"slug":%q}`, slug)).status)
	}
	require.Equal(t, http.StatusCreated, call(t, h, "POST", "/api/admin/bundles/beta/tasks", admin, `{"title":"First","path":"tasks/a"}`).status)
	restricted, _, err := svc.CreateToken(t.Context(), "test", "ops-admin", []string{store.ScopeAdmin}, []string{"ops"})
	require.NoError(t, err)

	assert.Equal(t, http.StatusNotFound, call(t, h, "GET", "/api/admin/bundles/beta/tasks/board", restricted, "").status)
	assert.Equal(t, http.StatusForbidden, call(t, h, "POST", "/api/admin/bundles/beta/tasks/move", restricted, `{"path":"tasks/a","to":"done"}`).status)
	assert.Equal(t, http.StatusNotFound, call(t, h, "GET", "/api/admin/bundles/beta/tasks/edit?path=tasks/a", restricted, "").status)
	assert.Equal(t, http.StatusForbidden, call(t, h, "POST", "/api/admin/bundles/beta/tasks/edit", restricted, `{"path":"tasks/a","title":"X"}`).status)
	r := call(t, h, "GET", "/api/admin/bundles/ops/tasks/board", restricted, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, "ops", r.obj()["bundle"])
	assert.Equal(t, float64(0), r.obj()["total"])
}

// The card's editor: the form reads the task's fields and the version it read
// them at; the save changes the fields given — an absent one stays — and the
// type, the status and the rank stay as written. One audit row, concept.edit,
// names the fields and never their text. A card another token holds is
// refused with the holder (journal 021), and a version that moved is a
// conflict, never an overwrite.
func TestAdminTaskEdit(t *testing.T) {
	svc, h, admin := adminAPI(t)
	require.Equal(t, http.StatusCreated, call(t, h, "POST", "/api/admin/bundles", admin, `{"slug":"ops"}`).status)
	for _, body := range []string{
		`{"title":"First","path":"tasks/a"}`,
		`{"title":"Second","path":"tasks/b","description":"second","body":"Do it","depends_on":["tasks/a"]}`,
	} {
		require.Equal(t, http.StatusCreated, call(t, h, "POST", "/api/admin/bundles/ops/tasks", admin, body).status, body)
	}
	form := func() map[string]any {
		r := call(t, h, "GET", "/api/admin/bundles/ops/tasks/edit?path=tasks/b", admin, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		return r.obj()
	}
	edit := func(body string) resp {
		return call(t, h, "POST", "/api/admin/bundles/ops/tasks/edit", admin, body)
	}

	// The form: the fields as stored and the version the save sends back.
	f := form()
	assert.Equal(t, "tasks/b", f["path"])
	assert.Equal(t, "Second", f["title"])
	assert.Equal(t, "second", f["description"])
	assert.Equal(t, "Do it", f["body"])
	assert.Equal(t, []any{"tasks/a"}, f["depends_on"])
	assert.Equal(t, "open", f["status"])
	assert.Equal(t, float64(1), f["version"])

	// The whole form: a title with a colon, the dependencies removed, a body.
	r := edit(`{"path":"tasks/b","title":"Second: revised","description":"the second","depends_on":[],"body":"Do it again","expected_version":1}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, "Second: revised", r.obj()["title"])
	assert.Equal(t, "tasks/b", r.obj()["path"], "the path is the task's id: it does not follow the title")
	assert.Equal(t, "open", r.obj()["status"])
	assert.Equal(t, float64(2), r.obj()["version"])
	assert.Equal(t, true, r.obj()["changed"])
	f = form()
	assert.Equal(t, "the second", f["description"])
	assert.Equal(t, "Do it again", f["body"])
	assert.Equal(t, []any{}, f["depends_on"], "no dependency: an empty list, not null")
	cols := board(t, h, admin)
	assert.Equal(t, true, cardOf(t, cols["open"], "tasks/b")["ready"], "nothing to wait for any more")
	r = call(t, h, "GET", "/api/admin/bundles/ops/concepts/tasks/b", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	content := r.obj()["content"].(string)
	assert.Contains(t, content, "type: Task\n")
	assert.Contains(t, content, "status: open\n", "the status stays as written")
	assert.NotContains(t, content, "x-capsa-depends-on", "the dependency block is gone, its items with it")

	// The row names the fields and the task, never the text.
	r = call(t, h, "GET", "/api/admin/audit?limit=5", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	rows := r.obj()["audit"].([]any)
	require.NotEmpty(t, rows)
	last := rows[0].(map[string]any)
	assert.Equal(t, "concept.edit", last["action"])
	assert.Equal(t, "tasks/b", last["path"])
	assert.NotContains(t, r.raw, "Do it again")
	assert.NotContains(t, r.raw, "revised")

	// The session claims the card on the board and puts it first: an edit of
	// its title leaves the status and the rank as they are, and the body.
	require.Equal(t, http.StatusOK, call(t, h, "POST", "/api/admin/bundles/ops/tasks/move", admin, `{"path":"tasks/b","to":"in_progress"}`).status)
	require.Equal(t, http.StatusOK, call(t, h, "POST", "/api/admin/bundles/ops/tasks/reorder", admin, `{"path":"tasks/b","rank":7}`).status)
	r = edit(`{"path":"tasks/b","title":"Third time"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, "in_progress", r.obj()["status"], "a claimed task stays claimed by a session that holds it")
	f = form()
	assert.Equal(t, "Third time", f["title"])
	assert.Equal(t, "Do it again", f["body"], "an absent field stays as it is")
	assert.Equal(t, "the second", f["description"])
	cols = board(t, h, admin)
	assert.Equal(t, float64(7), cardOf(t, cols["in_progress"], "tasks/b")["rank"])
	assert.Equal(t, "in_progress", cardOf(t, cols["in_progress"], "tasks/b")["status"])

	// The same text again: a success that changes nothing.
	r = edit(`{"path":"tasks/b","title":"Third time"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, false, r.obj()["changed"])
	assert.Equal(t, float64(4), r.obj()["version"])

	// A version that moved: a conflict, and the task is as it was.
	r = edit(`{"path":"tasks/b","body":"over someone","expected_version":2}`)
	assert.Equal(t, http.StatusConflict, r.status, r.raw)
	assert.Equal(t, "Do it again", form()["body"])

	// An agent holds the first task: the session's edit is refused, the holder
	// named, and nothing is written.
	_, agent, err := svc.CreateToken(t.Context(), "test", "worker", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	_, err = svc.ClaimTask(t.Context(), agent, "ops", "tasks/a", "")
	require.NoError(t, err)
	r = edit(`{"path":"tasks/a","title":"Not mine to write"}`)
	assert.Equal(t, http.StatusForbidden, r.status, r.raw)
	assert.Contains(t, r.obj()["detail"], "held by another token (worker)")
	r = call(t, h, "GET", "/api/admin/bundles/ops/tasks/edit?path=tasks/a", admin, "")
	assert.Equal(t, "First", r.obj()["title"])

	for name, c := range map[string]struct {
		path, body, detail string
		want               int
	}{
		"no path":               {"/api/admin/bundles/ops/tasks/edit", `{"title":"X"}`, "the body needs the task's path", http.StatusBadRequest},
		"no field":              {"/api/admin/bundles/ops/tasks/edit", `{"path":"tasks/a"}`, "names no field", http.StatusBadRequest},
		"an empty title":        {"/api/admin/bundles/ops/tasks/edit", `{"path":"tasks/a","title":"  "}`, "a task needs a title", http.StatusBadRequest},
		"unknown task":          {"/api/admin/bundles/ops/tasks/edit", `{"path":"tasks/ghost","title":"X"}`, "not found", http.StatusNotFound},
		"unknown bundle":        {"/api/admin/bundles/ghost/tasks/edit", `{"path":"tasks/a","title":"X"}`, "not found", http.StatusNotFound},
		"an unknown dependency": {"/api/admin/bundles/ops/tasks/edit", `{"path":"tasks/a","depends_on":["tasks/ghost"]}`, "is not a task of the bundle", http.StatusNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			r := call(t, h, "POST", c.path, admin, c.body)
			assert.Equal(t, c.want, r.status, r.raw)
			assert.Contains(t, r.obj()["detail"], c.detail)
		})
	}
	// A dependency again: written as taskFile writes it, at the key's column.
	r = edit(`{"path":"tasks/b","depends_on":["tasks/a"]}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	r = call(t, h, "GET", "/api/admin/bundles/ops/concepts/tasks/b", admin, "")
	assert.Contains(t, r.obj()["content"], "x-capsa-depends-on:\n- tasks/a\n")

	assert.Equal(t, http.StatusBadRequest, call(t, h, "GET", "/api/admin/bundles/ops/tasks/edit", admin, "").status, "the form needs the path")
	assert.Equal(t, http.StatusNotFound, call(t, h, "GET", "/api/admin/bundles/ops/tasks/edit?path=tasks/ghost", admin, "").status)
}
