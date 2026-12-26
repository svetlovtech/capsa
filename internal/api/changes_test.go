package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// feedNote is a lint-clean note with the given body.
const feedNote = "---\ntype: Note\ntitle: N\ndescription: d\n---\n# N\n\n%s\n"

// putNote writes a note through the service as the admin token would.
func putNote(t *testing.T, svc *service.Service, tok *store.Token, slug, path, body string) {
	t.Helper()
	_, _, err := svc.PutConcept(t.Context(), tok, slug, path, fmt.Sprintf(feedNote, body))
	require.NoError(t, err)
}

// rowsOf is a page's list as objects.
func rowsOf(t *testing.T, v any) []map[string]any {
	t.Helper()
	list, ok := v.([]any)
	require.True(t, ok, "a list, not %T", v)
	out := make([]map[string]any, len(list))
	for i, row := range list {
		out[i], ok = row.(map[string]any)
		require.True(t, ok)
	}
	return out
}

func num(t *testing.T, v any) int64 {
	t.Helper()
	n, ok := v.(float64)
	require.True(t, ok, "a number, not %T", v)
	return int64(n)
}

// The changes route is the change feed on the admin API, as the service
// answers it: a baseline at the head without a cursor, a page after it with
// identifiers and a version, a limit with has_more, a bundle narrowing the
// page. The token's restriction holds here where the audit log answers 403:
// a restricted admin token reads the feed of its own bundles.
func TestAdminChanges(t *testing.T) {
	svc, h, admin, _ := loggedAPI(t)
	tok, err := svc.Tokens().Authenticate(t.Context(), admin)
	require.NoError(t, err)
	for _, slug := range []string{slugOps, slugBeta} {
		_, err = svc.CreateBundle(t.Context(), "admin", slug, "", "")
		require.NoError(t, err)
	}

	r := call(t, h, methodGET, "/api/admin/changes", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	body := r.obj()
	assert.Empty(t, body["changes"], "the baseline is not a replay of the log")
	assert.Equal(t, false, body["has_more"])
	head := num(t, body["next"])
	assert.Positive(t, head, "the bundles' rows are the log's, and are not changes")

	putNote(t, svc, tok, slugOps, "notes/a", "first")
	putNote(t, svc, tok, slugBeta, "notes/b", "second")

	r = call(t, h, methodGET, fmt.Sprintf("/api/admin/changes?since=%d", head), admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	body = r.obj()
	changes := rowsOf(t, body["changes"])
	require.Len(t, changes, 2, "only what came after the baseline, oldest first")
	first := changes[0]
	assert.Equal(t, "concept.put", first["kind"])
	assert.Equal(t, "notes/a", first["path"])
	assert.Equal(t, slugOps, first["bundle"])
	assert.Equal(t, "admin", first["actor"], "the token's name, an identifier")
	assert.Equal(t, tok.ID, first["token_id"], "the token's id beside its name")
	assert.InDelta(t, float64(1), first["version"], 0)
	assert.Contains(t, first, "cursor")
	assert.Contains(t, first, "at")
	assert.NotContains(t, first, "detail", "a row of the feed opens no body")
	assert.Equal(t, false, body["has_more"])
	assert.Equal(t, changes[1]["cursor"], body["next"], "the page ends at its last change")

	r = call(t, h, methodGET, fmt.Sprintf("/api/admin/changes?since=%d&limit=1", head), admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	body = r.obj()
	changes = rowsOf(t, body["changes"])
	require.Len(t, changes, 1)
	assert.Equal(t, "notes/a", changes[0]["path"])
	assert.Equal(t, true, body["has_more"])
	assert.Equal(t, changes[0]["cursor"], body["next"])

	r = call(t, h, methodGET, "/api/admin/changes?since=0&bundle=beta", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	changes = rowsOf(t, r.obj()["changes"])
	require.Len(t, changes, 1, "the page is the bundle's, from the beginning")
	assert.Equal(t, "notes/b", changes[0]["path"])

	// The first page of a filter is the filter's own newest: newest first,
	// whatever other bundles wrote after it; next is the head of the whole log.
	r = call(t, h, methodGET, "/api/admin/changes?newest&bundle=beta", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	body = r.obj()
	changes = rowsOf(t, body["changes"])
	require.Len(t, changes, 1)
	assert.Equal(t, "notes/b", changes[0]["path"])
	assert.Equal(t, false, body["has_more"])
	assert.GreaterOrEqual(t, num(t, body["next"]), head, "the head of the whole log, where a poll resumes")

	r = call(t, h, methodGET, "/api/admin/changes?newest&limit=1", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	body = r.obj()
	changes = rowsOf(t, body["changes"])
	require.Len(t, changes, 1)
	assert.Equal(t, "notes/b", changes[0]["path"], "the newest first")
	assert.Equal(t, true, body["has_more"])

	reader, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	for name, tc := range map[string]struct {
		path, bearer string
		want         int
	}{
		detailCursorNotANumber:   {"/api/admin/changes?since=x", admin, http.StatusBadRequest},
		"a cursor beside newest": {"/api/admin/changes?newest&since=0", admin, http.StatusBadRequest},
		caseUnknownBundle:        {"/api/admin/changes?bundle=ghost", admin, http.StatusNotFound},
		caseReadToken:            {"/api/admin/changes", reader, http.StatusForbidden},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, call(t, h, methodGET, tc.path, tc.bearer, "").status)
		})
	}

	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "restricted", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	r = call(t, h, methodGET, "/api/admin/changes?since=0", restricted, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	changes = rowsOf(t, r.obj()["changes"])
	require.Len(t, changes, 1, "only its own bundle's change")
	assert.Equal(t, "notes/a", changes[0]["path"])
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/changes?bundle=beta", restricted, "").status)
	changes = rowsOf(t, call(t, h, methodGET, "/api/admin/changes?newest", restricted, "").obj()["changes"])
	require.Len(t, changes, 1, "the newest page holds the token's restriction too")
	assert.Equal(t, "notes/a", changes[0]["path"])
	assert.Equal(t, http.StatusForbidden, call(t, h, methodGET, urlAudit, restricted, "").status,
		"the audit log stays the whole installation's")
}

// The audit log has a cursor: the first page is the newest rows with next,
// the cursor a poll resumes after; the page after a cursor is what came
// since, oldest first — never the newest rows of the whole log again. The
// rows keep their detail; the log stays the whole installation's.
func TestAdminAuditFromCursor(t *testing.T) {
	svc, h, admin, _ := loggedAPI(t)
	tok, err := svc.Tokens().Authenticate(t.Context(), admin)
	require.NoError(t, err)
	_, err = svc.CreateBundle(t.Context(), "admin", slugOps, "", "")
	require.NoError(t, err)

	r := call(t, h, methodGET, "/api/admin/audit?limit=2", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	body := r.obj()
	rows := rowsOf(t, body["audit"])
	require.Len(t, rows, 2, "the token's row and the bundle's")
	assert.Contains(t, rows[0], "detail", "the audit's rows keep their detail")
	assert.Greater(t, rows[0]["id"], rows[1]["id"], "newest first")
	assert.Equal(t, rows[0]["id"], body["next"])
	assert.NotContains(t, body, "has_more", "the first page is the newest rows, cut by the limit")

	putNote(t, svc, tok, slugOps, "notes/a", "first")
	putNote(t, svc, tok, slugOps, "notes/b", "second")

	since := num(t, rows[0]["id"])
	r = call(t, h, methodGET, fmt.Sprintf("/api/admin/audit?since=%d", since), admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	body = r.obj()
	fresh := rowsOf(t, body["audit"])
	require.Len(t, fresh, 2, "only what came after the cursor, oldest first")
	assert.Equal(t, "concept.put", fresh[0]["action"])
	assert.Equal(t, "notes/a", fresh[0]["path"])
	assert.Equal(t, "notes/b", fresh[1]["path"])
	assert.Equal(t, false, body["has_more"])
	assert.Equal(t, fresh[1]["id"], body["next"])

	r = call(t, h, methodGET, fmt.Sprintf("/api/admin/audit?since=%d&limit=1", since), admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	body = r.obj()
	require.Len(t, body["audit"], 1)
	assert.Equal(t, true, body["has_more"])
	assert.Equal(t, fresh[0]["id"], body["next"])

	end := num(t, fresh[1]["id"])
	r = call(t, h, methodGET, fmt.Sprintf("/api/admin/audit?since=%d", end), admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	body = r.obj()
	assert.Empty(t, body["audit"], "nothing after the last row")
	assert.Equal(t, false, body["has_more"])
	assert.InDelta(t, float64(end), body["next"], 0, "an empty page stays at its cursor")

	reader, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "restricted", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	for name, tc := range map[string]struct {
		path, bearer string
		want         int
	}{
		detailCursorNotANumber:      {"/api/admin/audit?since=x", admin, http.StatusBadRequest},
		caseReadToken:               {urlAudit, reader, http.StatusForbidden},
		"a restricted admin token":  {urlAudit, restricted, http.StatusForbidden},
		"a restricted token's page": {"/api/admin/audit?since=0", restricted, http.StatusForbidden},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, call(t, h, methodGET, tc.path, tc.bearer, "").status)
		})
	}
}

// The feed opens no body and the routes write no line: a note's text is on
// neither route's answer of the feed nor in a log line, nor is a token. The
// import's own line proves the capture works.
func TestAdminChangesLogsNoContent(t *testing.T) {
	const secret = "the-feed-keeps-this-to-the-screen-5d2b7e"
	svc, h, admin, logs := loggedAPI(t)
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes.md"), []byte(fmt.Sprintf(feedNote, secret)), 0o644))
	_, err := svc.ImportBundle(t.Context(), "import", root, slugOps, false, false)
	require.NoError(t, err)
	require.Contains(t, logs.String(), "capsa: bundle imported", "the service's lines are captured")

	r := call(t, h, methodGET, "/api/admin/changes?since=0", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	require.NotEmpty(t, rowsOf(t, r.obj()["changes"]))
	assert.NotContains(t, r.raw, secret, "the feed carries no body")
	assert.NotContains(t, r.raw, `"detail"`, "nor a detail: identifiers and a version")
	for name, path := range map[string]string{
		"the feed":        "/api/admin/changes?since=0",
		"the first page":  urlAudit,
		"the audit page":  "/api/admin/audit?since=0",
		"the audit limit": "/api/admin/audit?since=0&limit=1",
	} {
		assert.Equal(t, http.StatusOK, call(t, h, methodGET, path, admin, "").status, name)
	}
	r = call(t, h, methodGET, "/api/admin/audit?since=0", admin, "")
	assert.Equal(t, http.StatusOK, r.status, r.raw)
	assert.NotContains(t, r.raw, secret, "the audit's detail opens no body either")
	assert.NotContains(t, logs.String(), secret)
	assert.NotContains(t, logs.String(), admin, "nor a token")
}

// The feed's two routes take a cursor. Over one log — every base of the token's in the home — a cursor the feed
// issued is read as the home's number, and both doors answer the page since gives; one that does not decode, or
// beside since, is 400 naming the cursor, never read as a position; and the position of a page over several logs
// is written in no answer over one log.
func TestAdminChangesTakesACursor(t *testing.T) {
	svc, h, admin, _ := loggedAPI(t)
	tok, err := svc.Tokens().Authenticate(t.Context(), admin)
	require.NoError(t, err)
	_, err = svc.CreateBundle(t.Context(), "admin", slugOps, "", "")
	require.NoError(t, err)
	for _, p := range []string{"notes/a", "notes/b", "notes/c"} {
		putNote(t, svc, tok, slugOps, p, "body")
	}
	whole := call(t, h, methodGET, "/api/admin/changes?since=0", admin, "")
	require.Equal(t, http.StatusOK, whole.status, whole.raw)
	rows := rowsOf(t, whole.obj()["changes"])
	require.Len(t, rows, 3)
	after := num(t, rows[0]["cursor"])
	cursor := url.QueryEscape(base64.RawURLEncoding.EncodeToString(
		[]byte(fmt.Sprintf(`{"l":"feed","p":[["",%d]]}`, after))))
	reader, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	for name, door := range map[string][2]string{"the admin API": {"/api/admin", admin}, "the HTTP API": {"/api/v1", reader}} {
		t.Run(name, func(t *testing.T) {
			byCursor := call(t, h, methodGET, door[0]+"/changes?cursor="+cursor, door[1], "")
			require.Equal(t, http.StatusOK, byCursor.status, byCursor.raw)
			bySince := call(t, h, methodGET, fmt.Sprintf("%s/changes?since=%d", door[0], after), door[1], "")
			require.Equal(t, http.StatusOK, bySince.status, bySince.raw)
			assert.Equal(t, bySince.raw, byCursor.raw, "the cursor is read as the log's number")
			assert.Contains(t, byCursor.raw, `"next":`)
			assert.NotContains(t, byCursor.raw, `"next_cursor"`, "over one log no position is written")
			assert.Len(t, rowsOf(t, byCursor.obj()["changes"]), 2)
		})
	}
	for name, tc := range map[string]struct {
		path, words, bearer string
	}{
		"a cursor that does not decode": {"/api/admin/changes?cursor=not-a-position", "the cursor is not one this server issued", admin},
		"since beside a cursor":         {"/api/v1/changes?since=1&cursor=" + cursor, "since and cursor are both given", reader},
	} {
		t.Run(name, func(t *testing.T) {
			r := call(t, h, methodGET, tc.path, tc.bearer, "")
			assert.Equal(t, http.StatusBadRequest, r.status, r.raw)
			assert.Contains(t, r.raw, tc.words)
		})
	}
}

// The kept shapes of the audit route's answers over one log: as they were before the route took a cursor.
type keptAuditFirst struct {
	Audit []store.AuditEntry `json:"audit"`
	Next  int64              `json:"next"`
}

type keptAuditPage struct {
	Audit   []store.AuditEntry `json:"audit"`
	Next    int64              `json:"next"`
	HasMore bool               `json:"has_more"`
}

// keptBytes says the route's answer is the kept shape's bytes over the same rows.
func keptBytes(t *testing.T, raw string, shape any) {
	t.Helper()
	require.NoError(t, json.Unmarshal([]byte(raw), shape))
	again, err := json.Marshal(shape)
	require.NoError(t, err)
	assert.Equal(t, string(again), strings.TrimSpace(raw), "byte for byte the kept shape")
}

// Over one log — every base in the home — the audit route answers as it always did, byte for byte: a request
// without cursor is the first page, the newest rows with next and no has_more; one with an integer since is the
// page after it, with next and has_more. No answer carries a position.
func TestAdminAuditAnswersOneLogAsItAlwaysDid(t *testing.T) {
	svc, h, admin, _ := loggedAPI(t)
	tok, err := svc.Tokens().Authenticate(t.Context(), admin)
	require.NoError(t, err)
	_, err = svc.CreateBundle(t.Context(), "admin", slugOps, "", "")
	require.NoError(t, err)
	putNote(t, svc, tok, slugOps, "notes/a", "first")
	putNote(t, svc, tok, slugOps, "notes/b", "second")

	for name, path := range map[string]string{
		"the first page":        urlAudit,
		"the first page, cut":   urlAudit + "?limit=1",
		"from the beginning":    urlAudit + "?since=0",
		"cut by the limit":      urlAudit + "?since=0&limit=2",
		"past the last row":     urlAudit + "?since=999999",
		"a cursor past the log": urlAudit + "?since=" + strconv.FormatInt(1<<40, 10),
	} {
		t.Run(name, func(t *testing.T) {
			r := call(t, h, methodGET, path, admin, "")
			require.Equal(t, http.StatusOK, r.status, r.raw)
			if name == "the first page" || name == "the first page, cut" {
				keptBytes(t, r.raw, &keptAuditFirst{})
			} else {
				keptBytes(t, r.raw, &keptAuditPage{})
			}
			assert.NotContains(t, r.raw, "next_cursor", "no position over one log")
		})
	}
}

// The audit route takes the feed's cursor as the two doors of the feed do: over one log a position the feed
// issued is read as the home's number, and the page since gives answers; one that does not decode, or beside
// since, or beside since_time, is 400 — never read as a position, never one of the two ignored.
func TestAdminAuditTakesTheFeedsCursor(t *testing.T) {
	svc, h, admin, _ := loggedAPI(t)
	tok, err := svc.Tokens().Authenticate(t.Context(), admin)
	require.NoError(t, err)
	_, err = svc.CreateBundle(t.Context(), "admin", slugOps, "", "")
	require.NoError(t, err)
	putNote(t, svc, tok, slugOps, "notes/a", "first")

	// A position at the beginning of every log: over one log the home's 0.
	cursor, err := (&service.FeedPosition{}).Cursor()
	require.NoError(t, err)
	byCursor := call(t, h, methodGET, urlAudit+"?cursor="+cursor, admin, "")
	require.Equal(t, http.StatusOK, byCursor.status, byCursor.raw)
	bySince := call(t, h, methodGET, urlAudit+"?since=0", admin, "")
	assert.Equal(t, bySince.raw, byCursor.raw, "a cursor over one log is the log's number")
	assert.NotContains(t, byCursor.raw, "next_cursor")

	for name, path := range map[string]string{
		"since beside cursor":           urlAudit + "?since=0&cursor=" + cursor,
		"a cursor that does not decode": urlAudit + "?cursor=not-a-position",
		"since_time beside cursor":      urlAudit + "?since_time=2026-12-13T00:00:00Z&cursor=" + cursor,
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, http.StatusBadRequest, call(t, h, methodGET, path, admin, "").status)
		})
	}
}
