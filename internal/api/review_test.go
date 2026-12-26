package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// reviewChatDigest is store.ReviewDigest of one source, services/chat at version 1 — the candidate services/joy.
var reviewChatDigest = store.ReviewDigest([]store.ReviewSource{{Path: "services/chat", Version: 1}})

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

// reviewAll is the whole review, all: the six's eight, then the seventh's two — the two services, each the
// other's source — by path.
var reviewAll = append(slices.Clone(reviewRanked), "services/chat", "services/joy")

// reviewByReason counts the bundle's candidates a reason — the bundle's, whatever a page asked for.
var reviewByReason = map[string]any{
	"stale": float64(1), "shared_title": float64(2), "superseded_loop": float64(2), "links_to_deprecated": float64(1), "island": float64(3), "dangling_link": float64(1),
	"source_changed": float64(2),
}

// reviewSecrets are the words of a title, a description and a body that no answer carries.
var reviewSecrets = []string{"The joy of the service", "What it feels like", "Taken alone", "Deploy", "Alone in the dark", "# joy", "Half a loop"}

// newReviewFix is the v1 fixture with a bundle of its own, revu, holding reviewFiles: eight candidates.
func newReviewFix(t *testing.T) v1Fix {
	t.Helper()
	f := newV1Fix(t)
	r := call(t, f.h, "POST", "/api/admin/bundles", f.admin, `{"slug":"revu"}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	tok, err := f.svc.Tokens().Authenticate(t.Context(), f.writer)
	require.NoError(t, err)
	for i, file := range reviewFiles {
		// A source is a change when its write stands in a millisecond after the note's — the store's stamp is of
		// that precision — and two writes of one test may land in one: the two services, each the other's source,
		// are written in a row. A wait only delays a test; nothing in it is measured.
		if i > 0 {
			time.Sleep(2 * time.Millisecond)
		}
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

// A page with no candidate answers candidates as an array, never null: a legacy reason on a bundle that
// carries none of it, on both doors.
func TestReviewEmptyPageIsAnArray(t *testing.T) {
	f := newV1Fix(t)
	call(t, f.h, "POST", "/api/admin/bundles", f.admin, `{"slug":"quiet"}`)
	tok, err := f.svc.Tokens().Authenticate(t.Context(), f.writer)
	require.NoError(t, err)
	for at, body := range map[string]string{
		"notes/one": "---\ntype: Note\ntitle: One\ndescription: First\n---\n# One\n\nSee [two](two.md).\n",
		"notes/two": "---\ntype: Note\ntitle: Two\ndescription: Second\n---\n# Two\n\nSee [one](one.md).\n",
	} {
		_, _, err := f.svc.PutConcept(t.Context(), tok, "quiet", at, body)
		require.NoError(t, err, at)
	}
	for _, door := range []struct{ path, jwt string }{{"/api/admin/bundles/quiet/review", f.admin}, {V1Prefix + "/bundles/quiet/review", f.reader}} {
		r := call(t, f.h, methodGET, door.path+"?reason=island", door.jwt, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		assert.Contains(t, r.raw, `"candidates":[]`, "%s: an empty array, not null: %s", door.path, r.raw)
		assert.EqualValues(t, 0, r.obj()["total"], door.path)
	}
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
		assert.EqualValues(t, 10, body["total"], door.name)
		assert.Equal(t, reviewByReason, body["by_reason"], door.name)
		assert.Equal(t, reviewAll, candidatePaths(body), door.name)
		for _, word := range reviewSecrets {
			assert.NotContains(t, r.raw, word, "%s: identifiers and figures alone", door.name)
		}
	}

	r := call(t, f.h, methodGET, V1Prefix+"/bundles/revu/review", f.reader, "")
	rows, _ := r.obj()["candidates"].([]any)
	require.Len(t, rows, 10, r.raw)
	first, _ := rows[0].(map[string]any)
	assert.Equal(t, map[string]any{"path": "services/joy", "type": "Service", "status": "stable", "version": float64(1)}, withoutKey(first, "reasons"), r.raw)
	reasons, _ := first["reasons"].([]any)
	require.Len(t, reasons, 1, r.raw)
	one, _ := reasons[0].(map[string]any)
	figures, _ := one["figures"].(map[string]any)
	assert.Equal(t, "OKF-I005", one["rule"], r.raw)
	assert.Equal(t, "stale", one["name"], "the rule's name beside its id: %s", r.raw)
	assert.Equal(t, []string{"age_days"}, sortedKeys(figures), "a finding said once carries no count: %s", r.raw)
	age, _ := figures["age_days"].(float64)
	assert.GreaterOrEqual(t, age, float64(0), r.raw)
	// Two dangling links on one concept: the count is said from two on.
	last, _ := rows[7].(map[string]any)
	assert.Equal(t, "run/deploy", last["path"], "the six's last, before the seventh's rows")
	two, _ := last["reasons"].([]any)[0].(map[string]any)
	assert.Equal(t, "OKF-I007", two["rule"], r.raw)
	assert.Equal(t, "broken-link", two["name"], r.raw)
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
		"island": float64(1), "dangling_link": float64(0), "source_changed": float64(0)}, body["by_reason"], r.raw)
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
		require.Less(t, page, 5, "ten candidates, three a page: four pages")
		r := call(t, f.h, methodGET, V1Prefix+"/bundles/revu/review?limit=3&cursor="+url.QueryEscape(cursor), f.reader, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		body := r.obj()
		assert.EqualValues(t, 10, body["total"], "the bundle's, whatever the page holds")
		assert.Equal(t, reviewByReason, body["by_reason"])
		seen = append(seen, candidatePaths(body)...)
		cursor, _ = body["next_cursor"].(string)
		if cursor == "" {
			break
		}
	}
	assert.Equal(t, reviewAll, seen, "every candidate once, in the order of the review")

	// A hundred is the most a page holds: ten is a hundred's page, whole, with no cursor.
	r := call(t, f.h, methodGET, V1Prefix+"/bundles/revu/review?limit=100", f.reader, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.NotContains(t, r.obj(), "next_cursor")
	// One is the least.
	r = call(t, f.h, methodGET, V1Prefix+"/bundles/revu/review?limit=1", f.reader, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, []string{"services/joy"}, candidatePaths(r.obj()), r.raw)
	require.NotEmpty(t, r.obj()["next_cursor"], r.raw)

	// The cursor of a page names its list: one of the open candidates, read with the reason it was made for,
	// is refused on the reviewed list — the list alone moves.
	r = call(t, f.h, methodGET, V1Prefix+"/bundles/revu/review?limit=1&reason=source_changed", f.reader, "")
	cursor, _ = r.obj()["next_cursor"].(string)
	require.NotEmpty(t, cursor, r.raw)
	r = call(t, f.h, methodGET, V1Prefix+"/bundles/revu/review?limit=1&reason=source_changed&list=reviewed&cursor="+url.QueryEscape(cursor), f.reader, "")
	assert.Equal(t, http.StatusBadRequest, r.status, "another list: %s", r.raw)
	assert.Contains(t, r.raw, "another review", "another list")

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
	_, err := f.svc.Console().AddUserAs(t.Context(), "cli:test", "reviewer", alicePassword, service.RoleUser, []string{"ops:read"})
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

// The seventh reason on the review route: its page with its figures and its certainty, the reviewed list,
// and the mark left and cleared — the admin API alone, behind the admin scope; the token's restriction holds
// on every one of them.
func TestReviewSourceChangedRoute(t *testing.T) {
	f := newReviewFix(t)
	const v1, admin = V1Prefix + "/bundles/revu/review", "/api/admin/bundles/revu/review"
	page := func(t *testing.T, path, jwt string) map[string]any {
		t.Helper()
		r := call(t, f.h, methodGET, path, jwt, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		return r.obj()
	}

	// The reason's page: the two services, each the other's source, by path — and nothing of the six in it.
	body := page(t, v1+"?reason=source_changed", f.reader)
	assert.Equal(t, []string{"services/chat", "services/joy"}, candidatePaths(body))
	assert.EqualValues(t, 2, body["total"])
	assert.Equal(t, reviewByReason, body["by_reason"], "seven counts of the base")
	joy, _ := body["candidates"].([]any)[1].(map[string]any)
	assert.Equal(t, map[string]any{"path": "services/joy", "type": "Service", "status": "stable", "version": float64(1)}, withoutKey(joy, "reasons"))
	one, _ := joy["reasons"].([]any)[0].(map[string]any)
	assert.Equal(t, "source_changed", one["rule"])
	assert.NotContains(t, one, "name", "the seventh reason is made by no rule of the linter: it carries no name")
	figures, err := json.Marshal(one["figures"])
	require.NoError(t, err)
	assert.JSONEq(t, `{"age_days":0,"sources_changed":1,"certain":false,"sources":[{"path":"services/chat","version":1}],"digest":"`+reviewChatDigest+`"}`, string(figures),
		"a note of one version: link history incomplete; the oldest change is today, and 0 is not said")
	assert.NotContains(t, joy, "mark")
	for _, word := range reviewSecrets {
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		assert.NotContains(t, string(raw), word)
	}

	// The reviewed list stands beside the open one: empty until a mark; of the seventh alone.
	body = page(t, v1+"?reason=source_changed&list=reviewed", f.reader)
	assert.Empty(t, candidatePaths(body))
	assert.EqualValues(t, 0, body["total"])
	assert.EqualValues(t, 2, body["by_reason"].(map[string]any)["source_changed"])
	for _, query := range []string{"?list=reviewed", "?reason=island&list=reviewed", "?reason=source_changed&list=marks"} {
		r := call(t, f.h, methodGET, v1+query, f.reader, "")
		assert.Equal(t, http.StatusBadRequest, r.status, "%s: %s", query, r.raw)
	}

	// The mark: the admin API alone, behind the admin scope; the restriction holds; what is not a mark is 400.
	const seen = admin + "/seen"
	// The digest is the candidate's, from the page's answer: the sources are not sent.
	mark := `{"path":"services/joy","version":1,"digest":"` + reviewChatDigest + `"}`
	const staleDigest = "0000000000000000000000000000000000000000000000000000000000000000"
	assert.Equal(t, http.StatusNotFound, call(t, f.h, methodPOST, v1+"/seen", f.admin, mark).status, "not on /api/v1")
	assert.Equal(t, http.StatusUnauthorized, call(t, f.h, methodPOST, seen, "", mark).status, "no credential")
	assert.Equal(t, http.StatusForbidden, call(t, f.h, methodPOST, seen, f.full, mark).status, "a bearer without the admin scope")
	assert.Equal(t, http.StatusForbidden, call(t, f.h, methodPOST, "/api/admin/bundles/ops/review/seen", f.other, mark).status, "a restricted bearer without the admin scope")
	otherAdmin, _, err := f.svc.Tokens().CreateToken(t.Context(), "test", "other-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, call(t, f.h, methodPOST, "/api/admin/bundles/revu/review/seen", otherAdmin, mark).status, "a base the token is not given")
	assert.Equal(t, http.StatusNotFound, call(t, f.h, "DELETE", seen+"?path=services/joy", otherAdmin, "").status, "a base the token is not given")
	for _, bad := range []string{`{}`, `{"path":"/notes/joy.md","version":1,"digest":"` + reviewChatDigest + `"}`,
		`{"path":"services/joy","version":1,"digest":"abc"}`, `{"path":"services/joy","version":1,"mark":"maybe","digest":"` + reviewChatDigest + `"}`,
		`{"path":"services/joy","version":1,"sources":[{"path":"services/chat","version":1}]}`,
		// One value, and the whole body within the bound: a second value after it, or padding past the bound,
		// is refused though the first stands alone.
		mark + ` {"path":"services/chat","version":1,"digest":"` + reviewChatDigest + `"}`, mark + strings.Repeat(" ", 4100)} {
		r := call(t, f.h, methodPOST, seen, f.admin, bad)
		assert.Equal(t, http.StatusBadRequest, r.status, "%s: %s", bad[:min(len(bad), 120)], r.raw)
	}
	// A digest of another shape of sources — another candidate's, or a source's since written — is 409, and
	// nothing is written.
	assert.Equal(t, http.StatusConflict, call(t, f.h, methodPOST, seen, f.admin, `{"path":"services/joy","version":1,"digest":"`+staleDigest+`"}`).status, "a digest that is not the candidate's")
	assert.Len(t, page(t, v1+"?reason=source_changed", f.reader)["candidates"], 2, "nothing was written")
	// Whitespace after the object, within the bound, is nothing: the body is read to its end.
	r := call(t, f.h, methodPOST, seen, f.admin, mark+"\n  ")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.JSONEq(t, `{"path":"services/joy","version":1}`, r.raw)

	body = page(t, v1+"?reason=source_changed", f.reader)
	assert.Equal(t, []string{"services/chat"}, candidatePaths(body), "the same revisions keep the marked candidate out")
	assert.EqualValues(t, 1, body["total"])
	body = page(t, v1+"?reason=source_changed&list=reviewed", f.reader)
	require.Len(t, body["candidates"], 1)
	reviewed, _ := body["candidates"].([]any)[0].(map[string]any)
	assert.Equal(t, "services/joy", reviewed["path"])
	assert.Equal(t, "confirmed", reviewed["mark"])
	assert.NotEmpty(t, reviewed["marked_by"])
	assert.Contains(t, reviewed, "marked_at")
	assert.EqualValues(t, 1, body["total"])
	body = page(t, v1+"?reason=all", f.reader)
	assert.Equal(t, []string{"services/chat"}, candidatePaths(body)[len(reviewRanked):], "all: the reviewed candidate out of the seventh's rows too")
	assert.EqualValues(t, 9, body["total"])

	// Cleared: with its row; a mark gone meanwhile is 404; the path is the query's.
	assert.Equal(t, http.StatusNotFound, call(t, f.h, "DELETE", v1+"/seen?path=services/joy", f.admin, "").status, "not on /api/v1")
	assert.Equal(t, http.StatusForbidden, call(t, f.h, "DELETE", seen+"?path=services/joy", f.full, "").status, "a bearer without the admin scope")
	assert.Equal(t, http.StatusBadRequest, call(t, f.h, "DELETE", seen, f.admin, "").status, "no path")
	r = call(t, f.h, "DELETE", seen+"?path=services/joy", f.admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.JSONEq(t, `{"path":"services/joy"}`, r.raw)
	assert.Equal(t, http.StatusNotFound, call(t, f.h, "DELETE", seen+"?path=services/joy", f.admin, "").status, "a mark gone meanwhile")
	assert.Len(t, page(t, v1+"?reason=source_changed", f.reader)["candidates"], 2)
	assert.Empty(t, page(t, v1+"?reason=source_changed&list=reviewed", f.reader)["candidates"])
}
