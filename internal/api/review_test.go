package api

import (
	"net/http"
	"net/url"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
)

// reviewFiles is a bundle as a review reads it, the service's own fixture: every reason but a Task's.
// What must never be in an answer is a title, a description or a line of a body.
var reviewFiles = []struct{ path, content string }{
	{"services/joy.md", "---\ntype: Service\ntitle: The joy of the service\ndescription: What it feels like\nstale_after: 2020-01-01\n---\n# joy\n\nSee [bridge](chat.md).\n"},
	{"services/chat.md", "---\ntype: Service\ntitle: The bridge\ndescription: How they talk\n---\n# chat\n\nSee [retired](../old/retired.md) and [joy](joy.md).\n"},
	{"old/retired.md", "---\ntype: Service\ntitle: Retired quietly\ndescription: Was here once\nstatus: deprecated\nsuperseded_by: /services/chat.md\n---\n# retired\n\nSee [gone](gone.md).\n"},
	{"old/first.md", "---\ntype: Note\ntitle: First turn\ndescription: Half a loop\nstatus: deprecated\nsuperseded_by: /old/second.md\n---\n# first\n"},
	{"old/second.md", "---\ntype: Note\ntitle: Second turn\ndescription: The other half\nstatus: deprecated\nsuperseded_by: /old/first.md\n---\n# second\n"},
	{"run/notes.md", "---\ntype: How-to\ntitle: Field notes\ndescription: Taken alone\n---\n# notes\n"},
	{"run/other-notes.md", "---\ntype: How-to\ntitle: field notes\ndescription: Taken alone too\n---\n# other\n"},
	{"run/deploy.md", "---\ntype: How-to\ntitle: Deploy\ndescription: How to\n---\n# deploy\n\nSee [gone](gone.md), [missing](missing.md) and [joy](../services/joy.md).\n"},
	{"notes/orphan.md", "---\ntype: Note\ntitle: An orphan\ndescription: Linked by nobody\n---\n# Orphan\n\nAlone in the dark.\n"},
}

// reviewRanked is the bundle's review as the service ranks it: the rare and the grave first, then by path.
var reviewRanked = []string{
	"services/joy", "run/notes", "run/other-notes", "old/first", "old/second", "services/chat", "notes/orphan", "run/deploy",
}

// reviewByReason counts the bundle's candidates a reason — the bundle's, whatever a page asked for.
var reviewByReason = map[string]any{
	"stale": float64(1), "shared_title": float64(2), "superseded_loop": float64(2), "links_to_deprecated": float64(1), "island": float64(3), "dangling_link": float64(1),
}

// reviewSecrets are the words of a title, a description and a body that no answer carries.
var reviewSecrets = []string{"The joy of the service", "What it feels like", "Taken alone", "Deploy", "Alone in the dark", "# joy", "Half a loop"}

// newReviewFix is the v1 fixture with a bundle of its own, revu, holding reviewFiles: eight candidates.
func newReviewFix(t *testing.T) v1Fix {
	t.Helper()
	f := newV1Fix(t)
	r := call(t, f.h, "POST", "/api/admin/bundles", f.admin, `{"slug":"revu"}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	tok, err := f.svc.Authenticate(t.Context(), f.writer)
	require.NoError(t, err)
	for _, file := range reviewFiles {
		_, _, err := f.svc.PutConcept(t.Context(), tok, "revu", file.path[:len(file.path)-3], file.content)
		require.NoError(t, err, file.path)
	}
	return f
}

// candidatePaths is the candidates of an answer's page, in their order.
func candidatePaths(body map[string]any) []string {
	rows, _ := body["candidates"].([]any)
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		c, _ := row.(map[string]any)
		p, _ := c["path"].(string)
		out = append(out, p)
	}
	return out
}

// askedBy is what a session's cookie is answered on the admin API.
func askedBy(t *testing.T, h http.Handler, path, cookie string) int {
	t.Helper()
	req := from(t, methodGET, path, "")
	carrying(req, cookie)
	return write(h, req).Code
}

// The review route on both doors, behind the read scope: the bundle's candidates ranked by reason, a
// page of fifty by default — identifiers and figures alone, and age_days a figure.
func TestReviewRoute(t *testing.T) {
	f := newReviewFix(t)
	for _, door := range []struct{ name, path, jwt string }{
		{"the admin API", "/api/admin/bundles/revu/review", f.admin},
		{"/api/v1, a reader", V1Prefix + "/bundles/revu/review", f.reader},
		{"/api/v1, read and write", V1Prefix + "/bundles/revu/review", f.full},
	} {
		r := call(t, f.h, methodGET, door.path, door.jwt, "")
		require.Equal(t, http.StatusOK, r.status, "%s: %s", door.name, r.raw)
		body := r.obj()
		assert.Equal(t, []string{"by_reason", "candidates", "total"}, sortedKeys(body), "%s: the review's object, and no cursor on a page that ends it", door.name)
		assert.EqualValues(t, 8, body["total"], door.name)
		assert.Equal(t, reviewByReason, body["by_reason"], door.name)
		assert.Equal(t, reviewRanked, candidatePaths(body), door.name)
		for _, word := range reviewSecrets {
			assert.NotContains(t, r.raw, word, "%s: identifiers and figures alone", door.name)
		}
	}

	r := call(t, f.h, methodGET, V1Prefix+"/bundles/revu/review", f.reader, "")
	rows, _ := r.obj()["candidates"].([]any)
	require.Len(t, rows, 8, r.raw)
	first, _ := rows[0].(map[string]any)
	assert.Equal(t, map[string]any{"path": "services/joy", "type": "Service", "status": "stable", "version": float64(1)}, withoutKey(first, "reasons"), r.raw)
	reasons, _ := first["reasons"].([]any)
	require.Len(t, reasons, 1, r.raw)
	one, _ := reasons[0].(map[string]any)
	figures, _ := one["figures"].(map[string]any)
	assert.Equal(t, "OKF-I005", one["rule"], r.raw)
	assert.Equal(t, []string{"age_days"}, sortedKeys(figures), "a finding said once carries no count: %s", r.raw)
	age, _ := figures["age_days"].(float64)
	assert.GreaterOrEqual(t, age, float64(0), r.raw)
	// Two dangling links on one concept: the count is said from two on.
	last, _ := rows[7].(map[string]any)
	two, _ := last["reasons"].([]any)[0].(map[string]any)
	assert.Equal(t, "OKF-I007", two["rule"], r.raw)
	figured, _ := two["figures"].(map[string]any)
	assert.EqualValues(t, 2, figured["findings"], r.raw)

	// One reason: the page holds its candidates alone, and the figures stay the bundle's.
	for _, tc := range []struct {
		reason string
		wants  []string
	}{
		{"island", []string{"run/notes", "run/other-notes", "notes/orphan"}},
		{"superseded_loop", []string{"old/first", "old/second"}},
		{"stale", []string{"services/joy"}},
		{"shared_title", []string{"run/notes", "run/other-notes"}},
		{"links_to_deprecated", []string{"services/chat"}},
		{"dangling_link", []string{"run/deploy"}},
	} {
		r := call(t, f.h, methodGET, V1Prefix+"/bundles/revu/review?reason="+tc.reason, f.reader, "")
		require.Equal(t, http.StatusOK, r.status, "%s: %s", tc.reason, r.raw)
		body := r.obj()
		assert.EqualValues(t, len(tc.wants), body["total"], tc.reason)
		assert.Equal(t, tc.wants, candidatePaths(body), tc.reason)
		assert.Equal(t, reviewByReason, body["by_reason"], tc.reason)
	}
	r = call(t, f.h, methodGET, V1Prefix+"/bundles/revu/review?reason=superseded_loop", f.reader, "")
	loop, _ := r.obj()["candidates"].([]any)[0].(map[string]any)
	assert.Equal(t, "deprecated", loop["status"], "a loop's candidates are its deprecated concepts: %s", r.raw)
	// A reason nobody carries is an empty page with the bundle's figures.
	r = call(t, f.h, methodGET, V1Prefix+"/bundles/else/review?reason=superseded_loop", f.full, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	body := r.obj()
	assert.EqualValues(t, 0, body["total"], r.raw)
	assert.Empty(t, candidatePaths(body), r.raw)
	// The fixture's other bundle holds one how-to, an island.
	assert.Equal(t, map[string]any{"stale": float64(0), "shared_title": float64(0), "superseded_loop": float64(0), "links_to_deprecated": float64(0),
		"island": float64(1), "dangling_link": float64(0)}, body["by_reason"], r.raw)
}

// withoutKey is a copy of an answer's object minus one key.
func withoutKey(m map[string]any, drop string) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		if k != drop {
			out[k] = v
		}
	}
	return out
}

// sortedKeys is a JSON object's keys, in order: the keys an answer has are pinned to their set.
func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// A page is cut by the limit, and the cursor behind its last candidate opens the next: every candidate
// comes out once and in its order, to the end of the review. The cursor is bound to its bundle and its
// reason: another's is refused, not followed.
func TestReviewPages(t *testing.T) {
	f := newReviewFix(t)
	seen, cursor := []string{}, ""
	for page := 0; ; page++ {
		require.Less(t, page, 4, "eight candidates, three a page: three pages")
		r := call(t, f.h, methodGET, V1Prefix+"/bundles/revu/review?limit=3&cursor="+url.QueryEscape(cursor), f.reader, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		body := r.obj()
		assert.EqualValues(t, 8, body["total"], "the bundle's, whatever the page holds")
		assert.Equal(t, reviewByReason, body["by_reason"])
		seen = append(seen, candidatePaths(body)...)
		cursor, _ = body["next_cursor"].(string)
		if cursor == "" {
			break
		}
	}
	assert.Equal(t, reviewRanked, seen, "every candidate once, in the order of the review")

	// A hundred is the most a page holds: eight is a hundred's page, whole, with no cursor.
	r := call(t, f.h, methodGET, V1Prefix+"/bundles/revu/review?limit=100", f.reader, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.NotContains(t, r.obj(), "next_cursor")
	// One is the least.
	r = call(t, f.h, methodGET, V1Prefix+"/bundles/revu/review?limit=1", f.reader, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, []string{"services/joy"}, candidatePaths(r.obj()), r.raw)
	require.NotEmpty(t, r.obj()["next_cursor"], r.raw)

	// The cursor of a page names its bundle and its reason.
	r = call(t, f.h, methodGET, V1Prefix+"/bundles/revu/review?limit=3", f.reader, "")
	cursor, _ = r.obj()["next_cursor"].(string)
	require.NotEmpty(t, cursor, r.raw)
	for _, tc := range []struct{ name, path, wants string }{
		{"another reason", V1Prefix + "/bundles/revu/review?limit=3&reason=island&cursor=" + url.QueryEscape(cursor), "another review"},
		{"another bundle", V1Prefix + "/bundles/else/review?limit=3&cursor=" + url.QueryEscape(cursor), "another review"},
		{"a cursor this route did not make", V1Prefix + "/bundles/revu/review?cursor=bm90LWFjdXJzb3I", "not one this route made"},
	} {
		r := call(t, f.h, methodGET, tc.path, f.full, "")
		assert.Equal(t, http.StatusBadRequest, r.status, "%s: %s", tc.name, r.raw)
		assert.Contains(t, r.raw, tc.wants, tc.name)
	}

	// One reason, two a page: the cursor walks that reason's candidates alone.
	r = call(t, f.h, methodGET, V1Prefix+"/bundles/revu/review?reason=island&limit=2", f.reader, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	body := r.obj()
	assert.Equal(t, []string{"run/notes", "run/other-notes"}, candidatePaths(body), r.raw)
	cursor, _ = body["next_cursor"].(string)
	require.NotEmpty(t, cursor, r.raw)
	r = call(t, f.h, methodGET, V1Prefix+"/bundles/revu/review?reason=island&limit=2&cursor="+url.QueryEscape(cursor), f.reader, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	body = r.obj()
	assert.Equal(t, []string{"notes/orphan"}, candidatePaths(body), r.raw)
	assert.NotContains(t, body, "next_cursor", r.raw)
}

// The refusals of the review route: no credential is 401; a token without read is 403; a base a caller
// is not given answers as an unknown one; a reason that is none of the review's, a limit outside
// 1 to 100 and a limit that is not a number are 400.
func TestReviewRefuses(t *testing.T) {
	f := newReviewFix(t)
	const path = V1Prefix + "/bundles/revu/review"
	assert.Equal(t, http.StatusUnauthorized, call(t, f.h, methodGET, path, "", "").status, "no credential")
	assert.Equal(t, http.StatusForbidden, call(t, f.h, methodGET, path, f.writer, "").status, "a token without read")

	// The token's restriction: another bundle's is not found, as an unknown one is; its own answers.
	foreign := call(t, f.h, methodGET, path, f.other, "")
	unknown := call(t, f.h, methodGET, V1Prefix+"/bundles/ghost/review", f.other, "")
	assert.Equal(t, http.StatusNotFound, foreign.status, foreign.raw)
	assert.Equal(t, http.StatusNotFound, unknown.status, unknown.raw)
	assert.Equal(t, unknown.raw, strings.Replace(foreign.raw, "revu", "ghost", 1), "a foreign bundle answers as an unknown one")
	assert.Equal(t, http.StatusOK, call(t, f.h, methodGET, V1Prefix+"/bundles/ops/review", f.other, "").status, "its own bundle answers")
	assert.Equal(t, http.StatusNotFound, call(t, f.h, methodGET, "/api/admin/bundles/ghost/review", f.admin, "").status, "an unknown bundle on the admin API")

	// A session: a member reads the review of a base they are given, at read as at any level; a base the
	// session is not given is an unknown one.
	_, err := f.svc.AddUserAs(t.Context(), "cli:test", "reviewer", alicePassword, service.RoleUser, []string{"ops:read"})
	require.NoError(t, err)
	const admin = "/api/admin/bundles/"
	assert.Equal(t, http.StatusOK, askedBy(t, f.h, admin+"ops/review", signIn(t, f.h, "reviewer", "127.0.0.3:4000")), "a reader's session, on a base they are given")
	assert.Equal(t, http.StatusNotFound, askedBy(t, f.h, admin+"revu/review", signIn(t, f.h, "reviewer", "127.0.0.3:4000")), "a session the base is not given")

	for _, tc := range []struct{ name, query, wants string }{
		{"a reason that is none of the review's", "?reason=near", "unknown review"},
		{"a reason in another case", "?reason=ALL", "unknown review"},
		{"a limit under one", "?limit=-1", "limit must be from 1 to 100"},
		{"a limit over a hundred", "?limit=101", "limit must be from 1 to 100"},
		{"a limit too large for a number", "?limit=999999999999999999999999999999", "limit must be from 1 to 100"},
		{"a limit that is not a number", "?limit=many", "limit must be from 1 to 100"},
	} {
		r := call(t, f.h, methodGET, path+tc.query, f.reader, "")
		assert.Equal(t, http.StatusBadRequest, r.status, "%s: %s", tc.name, r.raw)
		assert.Contains(t, r.raw, tc.wants, tc.name)
	}
	// Zero is the default page, as absent is; a value that is not a number is never read as the default.
	assert.Equal(t, http.StatusOK, call(t, f.h, methodGET, path+"?limit=0", f.reader, "").status, "zero is the default")
	assert.Equal(t, http.StatusOK, call(t, f.h, methodGET, path+"?reason=all", f.reader, "").status, "all is a reason")
}
