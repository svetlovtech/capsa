package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// consoleAsk is a line of the console alone and a request that reaches its handler on a base the caller is
// given: the query a read takes, the body a write takes.
type consoleAsk struct {
	method, pattern, query, body string
}

// consoleAsks is every line of the console alone, as the table has it (consoleOnly).
var consoleAsks = []consoleAsk{
	{http.MethodGet, "/search", "q=zephyr", ""},
	{http.MethodGet, "/pulse", "", ""},
	{http.MethodGet, "/pulse/freshness", "", ""},
	{http.MethodGet, "/pulse/growth", "", ""},
	{http.MethodGet, "/bundles/{slug}/graph", "", ""},
	{http.MethodGet, "/bundles/{slug}/lease/{path...}", "", ""},
	{http.MethodGet, "/bundles/{slug}/tasks/board", "", ""},
	{http.MethodGet, "/bundles/{slug}/tasks/edit", "path=tasks/one", ""},
	{http.MethodPost, "/bundles/{slug}/tasks/edit", "", `{"path":"tasks/one","title":"Renamed"}`},
	{http.MethodPost, "/bundles/{slug}/tasks/move", "", `{"path":"tasks/one","to":"in_progress"}`},
	{http.MethodPost, "/bundles/{slug}/tasks/reorder", "", `{"path":"tasks/one","rank":1}`},
}

// ownersAsks is every line of the console alone that is not behind a level (consoleAsk): an owner's six lines
// and the journal, which a session reads within what it may. Their answers are TestAnOwnersLines's.
var ownersAsks = []consoleAsk{
	{http.MethodDelete, "/bundles/{slug}", "confirm={slug}", ""},
	{http.MethodPatch, "/bundles/{slug}", "", `{"title":"The base"}`},
	{http.MethodGet, "/bundles/{slug}/members", "", ""},
	{http.MethodPut, "/bundles/{slug}/members/{login}", "", `{"level":"read"}`},
	{http.MethodDelete, "/bundles/{slug}/members/{login}", "", ""},
	{http.MethodGet, "/bundles/{slug}/tokens", "", ""},
	{http.MethodGet, "/journal", "", ""},
}

// consolePath is a line's path under the admin API for a base, as the caller's request has it: a task stands
// where a {path...} is.
func consolePath(a consoleAsk, slug string) string {
	path := strings.ReplaceAll(a.pattern, "{path...}", "tasks/one")
	path = Prefix + strings.ReplaceAll(path, "{slug}", slug)
	if a.query != "" {
		path += "?" + a.query
	}
	return path
}

// The lines of the console alone answer a member at their level and a token at its scope — over the real
// handlers, so the bundle restriction is the handlers' own: a base the caller is not given is 404, as an unknown
// one. Every route of the whole installation stays an admin's; a bearer with read alone reaches the lines behind
// read and no other line of the admin API.
func TestTheConsolesRoutesAnswerTheLevels(t *testing.T) {
	svc, h, admin := adminAPI(t)
	add(t, svc, userAlice)
	tok, err := svc.Tokens().Authenticate(t.Context(), admin)
	require.NoError(t, err)
	for _, slug := range []string{"own", "out"} {
		require.Equal(t, http.StatusCreated, get(t, h, from(t, http.MethodPost, "/api/admin/bundles", `{"slug":"`+slug+`"}`,
			"Authorization", "Bearer "+admin)).status)
		_, _, err := svc.PutConcept(t.Context(), tok, slug, "howto/x", "---\ntype: How-to\n---\nzephyr\n")
		require.NoError(t, err)
	}
	for _, base := range []string{"own", "out"} {
		require.Equal(t, http.StatusCreated, call(t, h, http.MethodPost, "/api/admin/bundles/"+base+"/tasks", admin, `{"path":"tasks/one","title":"One"}`).status)
	}
	// Every line of the console is asked here, and nothing else is asked.
	var lines []string
	for _, rt := range (&Handler{}).routes() {
		if rt.console {
			lines = append(lines, rt.method+" "+rt.pattern)
		}
	}
	asked := map[string]bool{}
	for _, a := range append(slices.Clip(consoleAsks), ownersAsks...) {
		asked[a.method+" "+a.pattern] = true
	}
	for _, line := range lines {
		assert.True(t, asked[line], "%s is a line of the console and is not asked", line)
	}
	assert.Len(t, asked, len(lines), "every line of the console is asked, and no line that is not the console's")

	const peer = "127.0.0.2:4000"
	give := func(login string, grants ...string) string {
		_, err := svc.Console().AddUserAs(t.Context(), "cli", login, alicePassword, service.RoleUser, grants)
		require.NoError(t, err)
		return signIn(t, h, login, peer)
	}
	as := func(cookie, method, path, body string) resp {
		return get(t, h, carrying(from(t, method, path, body), cookie))
	}
	named := func(slug string) bool { return strings.Contains(slug, "{slug}") }

	// A member at write: every line answers on the base they are given — a read 200, a write 200 — and a base
	// they are not given, or an unknown one, is 404 on every line that names a base. The search and the pulse
	// name none: they answer over the bases given, and the search finds in them alone.
	writer := give("writer", "own:write")
	for _, a := range consoleAsks {
		r := as(writer, a.method, consolePath(a, "own"), a.body)
		assert.Equal(t, http.StatusOK, r.status, "the writer's session on %s %s: %s", a.method, a.pattern, r.raw)
		if named(a.pattern) {
			for _, slug := range []string{"out", "ghost"} {
				assert.Equal(t, http.StatusNotFound, as(writer, a.method, consolePath(a, slug), a.body).status, "the writer's session on %s of %s", a.pattern, slug)
			}
		}
	}
	r := as(writer, http.MethodGet, "/api/admin/search?q=zephyr", "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	for _, path := range hitPaths(r.obj()["hits"]) {
		assert.True(t, strings.HasPrefix(path, "own/"), "the member's search finds in the bases given: %s", path)
	}

	// A member at read: the lines behind read answer, and a line behind write is 403 naming the scope.
	reader := give("reader", "out:read")
	for _, a := range consoleAsks {
		want, detail := http.StatusOK, ""
		if a.method != http.MethodGet {
			want, detail = http.StatusForbidden, `"write"`
		}
		r := as(reader, a.method, consolePath(a, "out"), a.body)
		assert.Equal(t, want, r.status, "the reader's session on %s %s: %s", a.method, a.pattern, r.raw)
		if detail != "" {
			assert.Contains(t, r.obj()["detail"], `"write"`, "the reader's session on %s", a.pattern)
		}
	}

	// The routes of the whole installation — every line of the admin API whose session's scope is the admin's —
	// are closed to both: 403 naming the scope.
	for _, c := range []struct{ cookie, base string }{{writer, "own"}, {reader, "out"}} {
		for _, rt := range (&Handler{}).routes() {
			if !rt.admin || rt.sessionScope() != store.ScopeAdmin {
				continue
			}
			r := as(c.cookie, rt.method, Prefix+matrixPath(rt.pattern, c.base), "")
			require.Equal(t, http.StatusForbidden, r.status, "a member's session on %s %s: %s", rt.method, rt.pattern, r.raw)
			assert.Contains(t, r.obj()["detail"], `"admin"`, "a member's session on %s %s", rt.method, rt.pattern)
		}
	}

	// A bearer with read alone, restricted to one base: answered by every line behind read on its base, 404 on
	// another and on an unknown one; by no line behind write, naming the scope; and by no other line of the
	// admin API, which stands behind the admin scope.
	readonly, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-read", []string{store.ScopeRead}, []string{"own"})
	require.NoError(t, err)
	for _, a := range consoleAsks {
		r := call(t, h, a.method, consolePath(a, "own"), readonly, a.body)
		if a.method == http.MethodGet {
			assert.Equal(t, http.StatusOK, r.status, "the read token on %s %s: %s", a.method, a.pattern, r.raw)
			if named(a.pattern) {
				for _, slug := range []string{"out", "ghost"} {
					assert.Equal(t, http.StatusNotFound, call(t, h, a.method, consolePath(a, slug), readonly, a.body).status, "the read token on %s of %s", a.pattern, slug)
				}
			}
		} else {
			assert.Equal(t, http.StatusForbidden, r.status, "the read token on %s %s: %s", a.method, a.pattern, r.raw)
			assert.Contains(t, r.obj()["detail"], `"write"`, "the read token on %s", a.pattern)
		}
	}
	for _, rt := range (&Handler{}).routes() {
		if !rt.admin || rt.console {
			continue
		}
		r := call(t, h, rt.method, Prefix+matrixPath(rt.pattern, "own"), readonly, "")
		assert.Equal(t, http.StatusForbidden, r.status, "the read token on %s %s: answered by no line but the console's", rt.method, rt.pattern)
		if !rt.anySession {
			assert.Contains(t, r.obj()["detail"], `"admin"`, "the read token on %s %s", rt.method, rt.pattern)
		}
	}

	// A bearer with write alone reaches the lines behind write on its base — a foreign one is 404 — and no
	// line behind read: write is not read. Its base is one no session has touched: the task is free for its writes.
	require.Equal(t, http.StatusCreated, call(t, h, http.MethodPost, "/api/admin/bundles", admin, `{"slug":"two"}`).status)
	require.Equal(t, http.StatusCreated, call(t, h, http.MethodPost, "/api/admin/bundles/two/tasks", admin, `{"path":"tasks/one","title":"One"}`).status)
	writerToken, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "two-write", []string{store.ScopeWrite}, []string{"two"})
	require.NoError(t, err)
	for _, a := range consoleAsks {
		r := call(t, h, a.method, consolePath(a, "two"), writerToken, a.body)
		if a.method == http.MethodGet {
			assert.Equal(t, http.StatusForbidden, r.status, "the write token on %s %s: %s", a.method, a.pattern, r.raw)
			assert.Contains(t, r.obj()["detail"], `"read"`, "the write token on %s", a.pattern)
			continue
		}
		assert.Equal(t, http.StatusOK, r.status, "the write token on %s %s: %s", a.method, a.pattern, r.raw)
		assert.Equal(t, http.StatusNotFound, call(t, h, a.method, consolePath(a, "out"), writerToken, a.body).status, "the write token on %s of another base", a.pattern)
	}
}
