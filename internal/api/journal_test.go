package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// journalMarked is the text no row of the journal may hold: a concept's path and a search's query carry it.
const journalMarked = "JRN1-MARK-7f3a9c-e5b2"

// TestJournalKeepsACallOfTheAPI: a call of /api/v1 and of /api/admin is a row with the method and the route's
// pattern — never the raw path — the slug, the status and a wall time; the journal's own read is no row; and
// the route is the administrator's alone. The GET of one concept keeps the key of the concept its read found
// on both doors — the one it is stored under, whatever the spelling asked — and a read that found none keeps
// no key: a bundle that is not there (its status says 404), a concept that is not stored, a refused path; a
// slug that is not one and any other route keep none.
func TestJournalKeepsACallOfTheAPI(t *testing.T) {
	svc, h, _ := adminAPI(t)
	// /api/v1 takes each route's least scope: a token of the three scopes walks both doors.
	admin, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "journal-writer", []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}, nil)
	require.NoError(t, err)
	concept := "/concepts/" + journalMarked + ".md"
	require.Equal(t, http.StatusCreated, call(t, h, http.MethodPost, "/api/admin/bundles", admin, `{"slug":"ops","title":"Ops"}`).status)
	require.Equal(t, http.StatusCreated, call(t, h, http.MethodPut, "/api/v1/bundles/ops"+concept, admin, fmt.Sprintf(`{"content":%q}`, "---\ntype: Note\n---\n"+journalMarked+"\n")).status)
	require.Equal(t, http.StatusOK, call(t, h, http.MethodGet, "/api/admin/bundles/ops"+concept, admin, "").status)
	require.Equal(t, http.StatusOK, call(t, h, http.MethodGet, "/api/v1/search?bundle=ops&q="+url.QueryEscape(journalMarked), admin, "").status)
	// The path and the query are the client's: a `bundle` is kept on a route that reads it alone, and a
	// value that is not a slug — in a query or in a {slug} — is never kept.
	client := []struct{ name, path string }{
		{"GET /api/v1/bundles", "/api/v1/bundles?bundle=private%20query"},                              // the route reads no bundle
		{"GET /api/v1/search", "/api/v1/search?bundle=private%20query"},                                // a query that is not a slug
		{"GET /api/v1/bundles/{slug}/concepts/{path...}", "/api/v1/bundles/private%20query" + concept}, // a {slug} that is not a slug
	}
	clientCalls := make([]int, len(client))
	for i, c := range client {
		clientCalls[i] = call(t, h, http.MethodGet, c.path, admin, "").status
	}
	// A write of a path that hides a segment is refused: `a/.md.md` never becomes the key `a/.md`.
	for _, p := range []string{"a/.md.md", "a/.md"} {
		assert.Equal(t, http.StatusBadRequest, call(t, h, http.MethodPut, "/api/v1/bundles/"+slugOps+"/concepts/"+p, admin, `{"content":"---\ntype: Note\n---\nbody\n"}`).status, p)
	}
	// A concept stored under a path ending in `.md`: its file is dir/one.md.md.
	require.Equal(t, http.StatusCreated, call(t, h, http.MethodPut, "/api/v1/bundles/"+slugOps+"/concepts/dir/one.md.md", admin, `{"content":"---\ntype: Note\n---\nbody\n"}`).status)
	// The concept's read on the other door, an unknown bundle's and a refused path; a write keeps no key, as no
	// other route does (the PUT above is a row without one).
	key := slugOps + "/" + journalMarked
	reads := []struct{ path string }{
		{"/api/v1/bundles/" + slugOps + concept},                                  // the other door: the key is kept
		{"/api/v1/bundles/nope" + concept},                                        // a bundle that is not there: 404, and no key
		{"/api/v1/bundles/" + slugOps + "/concepts/..%2Fx"},                       // a path that comes to nothing a concept may have: no key
		{"/api/v1/bundles/" + slugOps + concept + "/versions"},                    // the wildcard takes the rest: a concept is asked for under the concept's path, and is not found: no key
		{"/api/v1/bundles/" + slugOps + "/concepts/" + journalMarked},             // asked without the suffix a file has: the key is the stored one
		{"/api/v1/bundles/" + slugOps + "/concepts/a/.md.md"},                     // a path that hides a segment: not found, and no key
		{"/api/v1/bundles/" + slugOps + "/concepts/dir/one.md/"},                  // a slash at the end names the file whose path carries one: the key ends in .md
		{"/api/v1/bundles/" + slugOps + "/concepts/dir/one.md/versions/999"},      // a concept asked for under another's path: not found, and no key
		{"/api/admin/bundles/" + slugOps + "/concepts/sk-capsa-" + journalMarked}, // a token's value as the path: no concept, and nothing of it kept
	}
	readStatus := make([]int, len(reads))
	readTarget := []string{key, "", "", "", key, "", slugOps + "/dir/one.md", "", ""}
	for i, c := range reads {
		readStatus[i] = call(t, h, http.MethodGet, c.path, admin, "").status
	}

	// The journal's own read writes no row: a console that pages it does not fill it.
	require.Equal(t, http.StatusOK, call(t, h, http.MethodGet, "/api/admin/journal?since=0&limit=100", admin, "").status)
	second := call(t, h, http.MethodGet, "/api/admin/journal?since=0&limit=100", admin, "")
	require.Equal(t, http.StatusOK, second.status)
	var page journalView
	require.NoError(t, json.Unmarshal([]byte(second.raw), &page))
	require.Len(t, page.Journal, 19, "nineteen calls, and the journal's own read among none")
	want := []struct {
		name, bundle, target, status, actor string
	}{
		{"POST /api/admin/bundles", "", "", "201", "admin:journal-writer"},
		{"PUT /api/v1/bundles/{slug}/concepts/{path...}", "ops", "", "201", "api:journal-writer"},
		{"GET /api/admin/bundles/{slug}/concepts/{path...}", "ops", slugOps + "/" + journalMarked, "200", "admin:journal-writer"},
		{"GET /api/v1/search", "ops", "", "200", "api:journal-writer"},
	}
	for i, w := range want {
		row := page.Journal[i]
		assert.Equal(t, w.name, row.Name, "row %d: the pattern as the table names it", i)
		assert.Equal(t, w.bundle, row.Bundle, "row %d: the slug the call names", i)
		assert.Equal(t, w.status, row.Status, "row %d", i)
		assert.Equal(t, w.target, row.Target, "row %d: the key of the concept a read of one alone keeps", i)
		assert.Equal(t, store.JournalAPI, row.Kind, "row %d", i)
		assert.NotEmpty(t, row.TokenID, "row %d: the token of the call", i)
		assert.Equal(t, w.actor, row.Actor, "row %d: the name the audit log gives the token on that door", i)
		assert.GreaterOrEqual(t, row.Ms, 0, "row %d: a wall time", i)
	}
	for i, c := range client {
		row := page.Journal[len(want)+i]
		assert.Equal(t, c.name, row.Name, "row %d", i)
		assert.Equal(t, "", row.Bundle, "row %d: no slug that is not one", i)
		assert.Equal(t, strconv.Itoa(clientCalls[i]), row.Status, "row %d", i)
		assert.Empty(t, row.Target, "row %d: no key of a call that is no read of one concept, or names no slug", i)
	}
	assert.Equal(t, http.StatusOK, readStatus[0])
	assert.Equal(t, http.StatusNotFound, readStatus[1], "a bundle that is not there answers 404")
	// The two refused writes and the stored concept are three rows, the writes without a key.
	for i := 7; i < 10; i++ {
		assert.Empty(t, page.Journal[i].Target, "row %d: a write keeps none", i)
	}
	assert.Equal(t, "GET /api/v1/bundles/{slug}/concepts/{path...}", page.Journal[len(want)+len(client)+3].Name, "the other door's row names its own pattern")
	for i := range reads {
		row := page.Journal[len(want)+len(client)+3+i]
		assert.Equal(t, readTarget[i], row.Target, "read %d: %s", i, reads[i].path)
		assert.Equal(t, strconv.Itoa(readStatus[i]), row.Status, "read %d", i)
	}
	assert.Equal(t, http.StatusOK, readStatus[4], "asked without the suffix: found")
	assert.Equal(t, http.StatusOK, readStatus[6], "a slash at the end: found")
	assert.Equal(t, http.StatusNotFound, readStatus[5], "a path that hides a segment: 404")
	assert.Equal(t, http.StatusNotFound, readStatus[7], "a concept asked for under another's path: 404")
	assert.Equal(t, http.StatusNotFound, readStatus[8], "a token's value as the path: 404")
	// With the keys of the gets taken out — the target and the targets, which answer the same key — a
	// concept's path and a query are in no column.
	for i := range page.Journal {
		page.Journal[i].Target, page.Journal[i].Targets = "", nil
	}
	raw, err := json.Marshal(page)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), journalMarked, "a concept's path and a query are in no column")
	assert.NotContains(t, string(raw), "private", "a value that is not a slug is in no column")
	assert.False(t, page.HasMore)
	head := page.Next
	require.Positive(t, head)

	// since absent is a baseline at the head: no rows, and next the head.
	base := call(t, h, http.MethodGet, "/api/admin/journal", admin, "")
	require.NoError(t, json.Unmarshal([]byte(base.raw), &page))
	assert.Empty(t, page.Journal)
	assert.Equal(t, head, page.Next, "the page is the head alone")

	// A page past its last row is an empty array, as the baseline is — never null.
	past := call(t, h, http.MethodGet, "/api/admin/journal?since="+strconv.FormatInt(head, 10), admin, "")
	assert.Contains(t, past.raw, `"journal":[]`, past.raw)

	// The filters, and a kind that is neither a tool's nor a route's.
	narrow := call(t, h, http.MethodGet, "/api/admin/journal?since=0&kind=api&bundle=ops", admin, "")
	require.NoError(t, json.Unmarshal([]byte(narrow.raw), &page))
	assert.Len(t, page.Journal, 14, "every call that names the bundle, the reads of the concept among them")
	assert.Equal(t, http.StatusBadRequest, call(t, h, http.MethodGet, "/api/admin/journal?kind=other", admin, "").status)

	// 401 without credentials, 403 without the scope and to a restricted token.
	assert.Equal(t, http.StatusUnauthorized, call(t, h, http.MethodGet, "/api/admin/journal", "", "").status)
	reader, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "journal-reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, call(t, h, http.MethodGet, "/api/admin/journal", reader, "").status)
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, call(t, h, http.MethodGet, "/api/admin/journal?since=0", restricted, "").status)
}

// journalTokenShaped is a concept's name with a token's shape — the prefix and the 32 URL-safe characters of
// a value — and is no token.
const journalTokenShaped = "sk-capsa-" + "aB3-aB3-aB3-aB3-aB3-aB3-aB3-aB3"

// TestAConceptStoredUnderANameThatSpellsATokenKeepsThatKey: no rule of a key judges a name by what it spells,
// so a concept can be stored under a name with a token's shape, and the GET of its file on either door keeps
// that key as it keeps any found concept's — the concept's own name, as the store holds it. The journal reads
// no token but its id and name: the value that made the call is in no column, and a token's value sent as
// the path of a concept that is not stored is kept nowhere (above).
func TestAConceptStoredUnderANameThatSpellsATokenKeepsThatKey(t *testing.T) {
	svc, h, _ := adminAPI(t)
	admin, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "journal-writer", []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}, nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusCreated, call(t, h, http.MethodPost, "/api/admin/bundles", admin, `{"slug":"ops","title":"Ops"}`).status)
	file := "/concepts/" + journalTokenShaped + ".md"
	assert.Equal(t, http.StatusCreated, call(t, h, http.MethodPut, "/api/v1/bundles/"+slugOps+file, admin, `{"content":"---\ntype: Note\n---\nbody\n"}`).status)
	for _, door := range []string{"/api/v1", "/api/admin"} {
		assert.Equal(t, http.StatusOK, call(t, h, http.MethodGet, door+"/bundles/"+slugOps+file, admin, "").status, door)
	}
	var page journalView
	rows := call(t, h, http.MethodGet, "/api/admin/journal?since=0&limit=100", admin, "")
	require.NoError(t, json.Unmarshal([]byte(rows.raw), &page))
	require.Len(t, page.Journal, 4, "the bundle, the write and the two reads; the journal's own read is no row")
	for i := range 2 {
		assert.Empty(t, page.Journal[i].Target, "row %d: a write keeps no key", i)
	}
	for i := 2; i < 4; i++ {
		assert.Equal(t, "200", page.Journal[i].Status)
		assert.Equal(t, slugOps+"/"+journalTokenShaped, page.Journal[i].Target, "read %d: the key is the concept's own name, as the store holds it", i)
	}
}

// cutResponse is a response whose client went away while the answer was being written: every write fails.
type cutResponse struct {
	header http.Header
}

func (w *cutResponse) Header() http.Header { return w.header }

func (w *cutResponse) WriteHeader(int) {}

func (w *cutResponse) Write([]byte) (int, error) {
	return 0, errors.New("the client is gone")
}

// TestJournalKeepsACallThatAborted: an export whose client went away ends in the panic that cuts the answer —
// and the call is one row all the same, with the status that went out, and its token's use is noted. The
// recorder leaves the panic alone: the one that reaches the server is the handler's own.
func TestJournalKeepsACallThatAborted(t *testing.T) {
	svc, h, admin := adminAPI(t)
	writer, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "journal-writer", []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}, nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, call(t, h, http.MethodPost, "/api/admin/bundles", writer, `{"slug":"ops","title":"Ops"}`).status)
	// A token no call has used: its first authenticated call is the export, so the write of its use is due.
	exporter, tok, err := svc.Tokens().CreateToken(t.Context(), nameTest, "journal-exporter", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	lastUsed := func() bool {
		listed := call(t, h, http.MethodGet, "/api/admin/tokens", admin, "")
		require.Equal(t, http.StatusOK, listed.status)
		for _, v := range listed.obj()["tokens"].([]any) {
			if m := v.(map[string]any); m["id"] == tok.ID {
				_, used := m["last_used_at"]
				return used
			}
		}
		t.Fatalf("the token is not in the list")
		return false
	}
	require.False(t, lastUsed(), "a token no call has used")
	rows := func() journalView {
		page := call(t, h, http.MethodGet, "/api/admin/journal?since=0&limit=100", admin, "")
		require.Equal(t, http.StatusOK, page.status)
		var v journalView
		require.NoError(t, json.Unmarshal([]byte(page.raw), &v))
		return v
	}
	before := rows().Journal

	req := httptest.NewRequest(http.MethodGet, "/api/v1/bundles/ops/export", http.NoBody)
	req.Header.Set("Authorization", "Bearer "+exporter)
	panicked := func() (recovered any) {
		defer func() { recovered = recover() }()
		h.ServeHTTP(&cutResponse{header: http.Header{}}, req)
		return nil
	}()
	require.Equal(t, http.ErrAbortHandler, panicked, "the panic that cuts the answer goes on to the server")

	after := rows().Journal
	require.Len(t, after, len(before)+1, "the aborted call is one row, and one alone")
	row := after[len(after)-1]
	assert.Equal(t, "GET /api/v1/bundles/{slug}/export", row.Name)
	assert.Equal(t, "ops", row.Bundle)
	assert.Equal(t, "200", row.Status, "the status that went out before the answer was cut")
	assert.Equal(t, tok.ID, row.TokenID)
	assert.Equal(t, "api:journal-exporter", row.Actor)
	assert.Equal(t, store.JournalAPI, row.Kind)
	assert.True(t, lastUsed(), "the call's token had its use noted")
}

// TestJournalRouteNameIsThePattern: a row names a route by its method and the table's pattern under the door's
// prefix — the raw path, which holds a slug or a concept's path, never.
func TestJournalRouteNameIsThePattern(t *testing.T) {
	rt := adminOnly(http.MethodGet, "/bundles/{slug}/concepts/{path...}", nil)
	assert.Equal(t, "GET /api/admin/bundles/{slug}/concepts/{path...}", routeName(Prefix, &rt))
	assert.Equal(t, "GET /api/v1/bundles/{slug}/concepts/{path...}", routeName(V1Prefix, &rt))
}

// The facts under the reader — a concept's chunks, a next page of them, its versions and one of its
// versions — take inspect on both HTTP doors as the concept's GET does: with inspect=true the journal
// keeps no row and the answer is the one a read of to-day gives; with the parameter absent a row is
// written, as before, and inspect=false is the same; another value is a 400. Nothing else changes:
// no opening and no show is counted either way.
func TestAdminInspectedFactsLeaveNoJournalRow(t *testing.T) {
	svc, h, _ := adminAPI(t)
	// /api/v1 takes each route's least scope: a token of the three scopes walks both doors.
	admin, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "facts-reader", []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}, nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, call(t, h, http.MethodPost, "/api/admin/bundles", admin, `{"slug":"ops","title":"Ops"}`).status)
	tok, err := svc.Tokens().Authenticate(t.Context(), admin)
	require.NoError(t, err)
	// Stored twice: two versions for the versions' page, and a chunk for the chunks'.
	for _, body := range []string{"One.", "One, written again."} {
		_, _, err = svc.PutConcept(t.Context(), tok, slugOps, "notes/a", "---\ntype: Note\n---\n"+body+"\n")
		require.NoError(t, err)
	}
	// pattern is a route of the chunks or of the versions on a door; one version names its number.
	const pattern = "GET %s/bundles/{slug}/%s/{path...}"
	names := []string{
		fmt.Sprintf(pattern, "/api/admin", "chunks"), fmt.Sprintf(pattern, "/api/v1", "chunks"),
		fmt.Sprintf(pattern, "/api/admin", "versions"), fmt.Sprintf(pattern, "/api/v1", "versions"),
		"GET /api/admin/bundles/{slug}/version/{n}/{path...}", "GET /api/v1/bundles/{slug}/version/{n}/{path...}",
	}
	// rows is the journal's length, and factRows the rows of the six routes' patterns on the two doors.
	counts := func() (rows, factRows int) {
		page, err := svc.JournalPage(t.Context(), &[]int64{0}[0], "", "", "", 1000)
		require.NoError(t, err)
		for _, row := range page.Journal {
			if slices.Contains(names, row.Name) {
				factRows++
			}
		}
		return len(page.Journal), factRows
	}
	facts := []struct{ name, path, query string }{
		{"the chunks' first page", "/bundles/ops/chunks/notes/a", ""},
		{"a next page of the chunks", "/bundles/ops/chunks/notes/a", "?after=0"},
		{"the versions' page", "/bundles/ops/versions/notes/a", ""},
		{"one version", "/bundles/ops/version/1/notes/a", ""},
	}
	for _, door := range []string{"/api/admin", "/api/v1"} {
		hadRows, hadFacts := counts()
		for _, f := range facts {
			sep := "&"
			if f.query == "" {
				sep = "?"
			}
			plain := call(t, h, http.MethodGet, door+f.path+f.query, admin, "")
			require.Equal(t, http.StatusOK, plain.status, plain.raw)
			inspected := call(t, h, http.MethodGet, door+f.path+f.query+sep+"inspect=true", admin, "")
			require.Equal(t, http.StatusOK, inspected.status, inspected.raw)
			assert.JSONEq(t, plain.raw, inspected.raw, "%s: inspected, the answer is the read's: %s%s", f.name, door, f.path)
		}
		rows, factRows := counts()
		assert.Equal(t, hadRows+4, rows, "%s: a read of to-day is a row, an inspected one is none", door)
		assert.Equal(t, hadFacts+4, factRows, "%s: the rows are the facts' own", door)
		// inspect=false is a read of to-day, and another value is a 400.
		for _, f := range facts {
			sep := "&"
			if f.query == "" {
				sep = "?"
			}
			r := call(t, h, http.MethodGet, door+f.path+f.query+sep+"inspect=false", admin, "")
			require.Equal(t, http.StatusOK, r.status, r.raw)
			refused := call(t, h, http.MethodGet, door+f.path+f.query+sep+"inspect=maybe", admin, "")
			assert.Equal(t, http.StatusBadRequest, refused.status, "%s%s%s: inspect=maybe", door, f.path, f.query)
		}
	}
}
