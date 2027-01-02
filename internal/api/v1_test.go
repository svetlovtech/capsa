package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// v1Fix is a mounted server with two bundles and four tokens: full (read and
// write), reader (read), writer (write) and other (read and write, restricted
// to ops — else is a foreign bundle to it). A concept stands in each bundle,
// a task in ops.
type v1Fix struct {
	svc                                *service.Service
	h                                  http.Handler
	admin, full, reader, writer, other string
}

func newV1Fix(t *testing.T) v1Fix {
	t.Helper()
	svc, h, admin := adminAPI(t)
	for _, slug := range []string{slugOps, "else"} {
		r := call(t, h, "POST", "/api/admin/bundles", admin, `{"slug":"`+slug+`"}`)
		require.Equal(t, http.StatusCreated, r.status, r.raw)
	}
	mint := func(name string, scopes, bundles []string) string {
		plaintext, _, err := svc.Tokens().CreateToken(t.Context(), "test", name, scopes, bundles)
		require.NoError(t, err)
		return plaintext
	}
	f := v1Fix{svc: svc, h: h, admin: admin,
		full:   mint("full", []string{store.ScopeRead, store.ScopeWrite}, nil),
		reader: mint("reader", []string{store.ScopeRead}, nil),
		writer: mint("writer", []string{store.ScopeWrite}, nil),
		other:  mint("other", []string{store.ScopeRead, store.ScopeWrite}, []string{"ops"}),
	}
	tok, err := svc.Tokens().Authenticate(t.Context(), f.writer)
	require.NoError(t, err)
	for _, slug := range []string{"ops", "else"} {
		_, _, err := svc.PutConcept(t.Context(), tok, slug, "howto/x", "---\ntype: How-to\n---\nДеплой\nШаг один.\n")
		require.NoError(t, err)
	}
	_, err = svc.TaskCreate(t.Context(), tok, slugOps, service.TaskInput{Path: "tasks/first", Title: titleFirst, Body: "1. Do it"})
	require.NoError(t, err)
	return f
}

// v1Body is the body the seeded flow sends a write of /api/v1.
func v1Body(rt route) string { //nolint:gocritic // hugeParam: a route of the table's literal, a value as the table holds it
	switch rt.pattern + " " + rt.method {
	case "/bundles/{slug}/concepts/{path...} PUT":
		return `{"content":"---\ntype: How-to\n---\nДеплой\nШаг один, изменён.\n","expected_version":1}`
	case "/bundles/{slug}/concepts/{path...} PATCH": // the seeded concept has no heading to replace: an append
		return `{"section":"Notes","append":true,"content":"A note from the door."}`
	case "/bundles/{slug}/concepts/{path...} DELETE":
		return ``
	case "/bundles/{slug}/lint/fix POST":
		return `{}`
	case "/bundles/{slug}/tasks POST":
		return bodyTaskSecond
	case "/bundles/{slug}/tasks/claim-next POST":
		return ``
	case "/bundles/{slug}/tasks/notes POST":
		return `{"path":"tasks/first","text":"where a worker stopped"}`
	default: // the claim, the renewal and the transitions: the task's path
		return `{"path":"tasks/first"}`
	}
}

// v1Path fills a pattern with the seeded names; slug else makes it a foreign
// bundle for the token restricted to ops.
func (f *v1Fix) path(pattern, slug string) string {
	path := strings.ReplaceAll(pattern, "{slug}", slug)
	path = strings.ReplaceAll(path, "{path...}", "howto/x")
	path = strings.ReplaceAll(path, "{n}", "1")
	return v1Prefix + path
}

// TestV1Routes walks every line of /api/v1: with a token that has its scope the answer's status is
// the documented one and its body validates against the document's schema; without the scope it is
// 403.
func TestV1Routes(t *testing.T) {
	f := newV1Fix(t)
	// The upload stores into a file store: one is set for the walk — unset, the door answers 503 by name
	// (TestPostFileIsAnAsset holds that).
	f.svc.SetFileDir(t.TempDir())
	// The seeded flow's statuses where the task's state decides: the claim
	// takes the task, the renewal and the completion follow; a fail, a
	// release and a cancel of what is done answer 409, and the reopen 200.
	want := map[string]int{
		"POST /bundles/{slug}/tasks/fail": http.StatusConflict, "POST /bundles/{slug}/tasks/release": http.StatusConflict,
		"POST /bundles/{slug}/tasks/reopen": http.StatusOK,
		// the seeded concept exists: the put stores over it
		"PUT /bundles/{slug}/concepts/{path...}": http.StatusOK,
		// the walk's path is no hash: a stored file is asked for by 64 hex characters
		"GET /bundles/{slug}/files/{sha256}": http.StatusBadRequest,
		// the seeded concept is no asset: a path that is not one answers the not-found of a concept
		"GET /bundles/{slug}/assets/{path...}": http.StatusNotFound,
		// a task that is done is neither open nor in progress: an invalid request
		"POST /bundles/{slug}/tasks/cancel": http.StatusBadRequest,
		// the walk's body carries no receipt: an invalid request
		"POST /bundles/{slug}/tasks/receipt": http.StatusBadRequest,
		// the seeded concept is live: a restore is the write's conflict
		"POST /bundles/{slug}/restore/{path...}": http.StatusConflict,
		// without superseded_by the delete puts the seeded concept in the trash: no body
		"DELETE /bundles/{slug}/concepts/{path...}": http.StatusNoContent,
		// the walk's body carries no signature: the provider's notification is refused, and nothing changed
		"POST /hooks/dropbox": http.StatusForbidden,
	}
	for _, rt := range (&Handler{}).routes() {
		if !rt.v1 {
			continue
		}
		status := rt.doc.status
		if status == 0 {
			status = http.StatusOK
		}
		if w, ok := want[rt.method+" "+rt.pattern]; ok {
			status = w
		}
		// A file is stored under its own name: howto/x would be the seeded concept, and the put below stores over it.
		path := f.path(rt.pattern, "ops")
		if rt.doc.bytesDoc != "" && rt.method == http.MethodPut {
			path = strings.ReplaceAll(path, "howto/x", "spec.txt")
		}
		if rt.method == http.MethodGet {
			path += v1Query(rt.pattern)
		}
		r := call(t, f.h, rt.method, path, f.full, v1Body(rt))
		if rt.doc.multipartDoc != "" {
			r = multipartCall(t, f.h, path, f.full)
		}
		if rt.doc.archive {
			r = archiveCall(t, &f, rt, path)
		}
		require.Equal(t, status, r.status, "%s %s: %s", rt.method, rt.pattern, r.raw)
		if rt.doc.archive && rt.method == http.MethodGet {
			// An export's archive was read as one; it has no schema to check against.
			assert.Equal(t, http.StatusForbidden, call(t, f.h, rt.method, path, f.writer, "").status, "GET %s without the scope", rt.pattern)
			continue
		}
		if rt.doc.answer == nil {
			continue // a file by its hash answers bytes; there is no schema to check against
		}
		if status == http.StatusNoContent {
			// The trash answers no body; the scope alone is asked.
			assert.Equal(t, http.StatusForbidden, call(t, f.h, rt.method, path, f.reader, v1Body(rt)).status, "%s %s without the scope", rt.method, rt.pattern)
			continue
		}
		derived, err := schemaType(rt.doc.answer)
		require.NoError(t, err)
		validator, err := derived.Resolve(nil)
		require.NoError(t, err)
		if status >= 300 {
			continue // an error answers the error schema; its status is checked above
		}
		var answer any // the numbers as float64, as a client's library reads them
		require.NoError(t, json.Unmarshal([]byte(r.raw), &answer), "%s %s: the answer is JSON", rt.method, rt.pattern)
		require.NoError(t, validator.Validate(answer), "%s %s: the answer against the document's schema", rt.method, rt.pattern)
		if strings.Contains(r.raw, " \"detail\"") && status < 300 {
			t.Fatalf("%s %s: an error body on a success: %s", rt.method, rt.pattern, r.raw)
		}

		// The version check: 0 creates only, n must match, absent is no check. Each file is a concept, and
		// another one than the stored: the service judges the file before the write asks the version, so
		// the version is what refuses here.
		if rt.pattern == "/bundles/{slug}/concepts/{path...}" && rt.method == http.MethodPut {
			fresh := v1Prefix + "/bundles/ops/concepts/howto/new"
			assert.Equal(t, http.StatusCreated, call(t, f.h, "PUT", fresh, f.full, `{"content":"---\ntype: How-to\n---\nНовый\n"}`).status)
			assert.Equal(t, http.StatusConflict, call(t, f.h, "PUT", fresh, f.full, `{"content":"---\ntype: How-to\n---\nДругой\n","expected_version":0}`).status, "0 creates only")
			assert.Equal(t, http.StatusConflict, call(t, f.h, "PUT", fresh, f.full, `{"content":"---\ntype: How-to\n---\nДругой\n","expected_version":7}`).status, "n must match")
			assert.Equal(t, http.StatusOK, call(t, f.h, "PUT", fresh, f.full, `{"content":"---\ntype: How-to\n---\nНовый\n"}`).status, "unchanged content is a success")
			assert.Equal(t, http.StatusNotFound, call(t, f.h, "PUT", v1Prefix+"/bundles/ghost/concepts/a", f.full, `{"content":"x"}`).status, "the admin API's rule: no bundle is created here")
		}

		if rt.open {
			continue // a line a provider calls asks no scope: its credential is the signature (TestDropboxWebhook)
		}
		// Without the scope: a read needs read, a write needs write.
		without := f.writer
		if rt.method != http.MethodGet {
			without = f.reader
		}
		denied := call(t, f.h, rt.method, path, without, v1Body(rt))
		if rt.doc.multipartDoc != "" {
			denied = multipartCall(t, f.h, path, without)
		}
		assert.Equal(t, http.StatusForbidden, denied.status, "%s %s without the scope", rt.method, rt.pattern)
	}
}

// archiveCall is the call of a line that carries an archive, for TestV1Routes: an import takes one in
// its body under application/gzip — the seeded concept's file, stored over itself: nothing changes — and
// answers its stats, which the walk checks as any JSON; an export answers an archive, read as one.
func archiveCall(t *testing.T, f *v1Fix, rt route, path string) resp { //nolint:gocritic // hugeParam: a route of the table's literal, a value as the table holds it
	t.Helper()
	if rt.method == http.MethodGet {
		out := callBytes(t, f.h, rt.method, path, f.full, "", nil)
		require.Equal(t, mimeGzip, out.contentType, string(out.body))
		_, entries := exportHead(t, out.body)
		require.Contains(t, archiveNames(entries), "index.md")
		return resp{status: out.status, raw: "<an archive>"}
	}
	in := callBytes(t, f.h, rt.method, path, f.full, mimeGzip, archiveOf(t, file("howto/x.md", seededX)))
	var body any
	_ = json.Unmarshal(in.body, &body)
	return resp{status: in.status, raw: string(in.body), body: body}
}

// multipartCall is the call of the upload's line for TestV1Routes: a Markdown note as one part under its
// name and type — a name no Document of the walk holds, else the asset's concept stands over it.
func multipartCall(t *testing.T, h http.Handler, path, jwt string) resp {
	t.Helper()
	contentType, body := uploadBody(t, "harbour.md", "text/markdown", []byte("# The harbour\n\nThe harbour lights are on from the first of November.\n"))
	out := callReader(t, h, http.MethodPost, path, jwt, contentType, body)
	return resp{status: out.status, raw: string(out.body)}
}

// seededX is the concept newV1Fix stores in each bundle.
const seededX = "---\ntype: How-to\n---\nДеплой\nШаг один.\n"

// v1Query is what a read of the seeded flow asks beside its path.
func v1Query(pattern string) string {
	switch pattern {
	case "/search":
		return "?q=деплой"
	case "/changes":
		return "?since=0"
	case "/bundles/{slug}/tasks/notes":
		return "?path=tasks/first"
	case "/bundles/{slug}/tasks/edit":
		return "?path=tasks/first"
	}
	return ""
}

// TestV1BundleRestriction: a token restricted to ops. Every route of /api/v1
// that takes a bundle's slug answers its foreign bundle with the 404 an
// unknown slug gets (the list of the routes is pinned), and its own bundle
// takes its writes; a search and the change feed that name the foreign bundle
// answer 404, and naming none, the token's view; GET /bundles lists ops alone.
func TestV1BundleRestriction(t *testing.T) {
	f := newV1Fix(t)
	walked := map[string]bool{}
	for _, rt := range (&Handler{}).routes() {
		if !rt.v1 || !strings.Contains(rt.pattern, "{slug}") {
			continue // below: the reads that name no bundle
		}
		name := rt.method + " " + rt.pattern
		walked[name] = true
		path := f.path(rt.pattern, "else")
		r := call(t, f.h, rt.method, path+v1Query(rt.pattern), f.other, v1Body(rt))
		assert.Equal(t, http.StatusNotFound, r.status, "%s of a foreign bundle: %s", name, r.raw)
		unknown := call(t, f.h, rt.method, f.path(rt.pattern, "ghost")+v1Query(rt.pattern), f.other, v1Body(rt))
		assert.Equal(t, http.StatusNotFound, unknown.status, "%s of an unknown bundle", name)
		assert.Equal(t, unknown.raw, strings.Replace(r.raw, "else", "ghost", 1), "%s: a foreign bundle answers as an unknown one", name)
		assert.NotContains(t, r.raw, "may not access", name)
	}
	for _, name := range []string{
		"GET /bundles/{slug}/concepts", "GET /bundles/{slug}/concepts/{path...}", "PUT /bundles/{slug}/concepts/{path...}",
		"PATCH /bundles/{slug}/concepts/{path...}", "DELETE /bundles/{slug}/concepts/{path...}",
		"GET /bundles/{slug}/versions/{path...}", "GET /bundles/{slug}/version/{n}/{path...}", "GET /bundles/{slug}/chunks/{path...}",
		"GET /bundles/{slug}/succession/{path...}",
		"POST /bundles/{slug}/restore/{path...}", "GET /bundles/{slug}/trash",
		"GET /bundles/{slug}/export", "POST /bundles/{slug}/import",
		"PUT /bundles/{slug}/files/{path...}", "GET /bundles/{slug}/files/{sha256}", "POST /bundles/{slug}/files",
		"GET /bundles/{slug}/assets/{path...}",
		"GET /bundles/{slug}/lint", "POST /bundles/{slug}/lint/fix", "GET /bundles/{slug}/hygiene", "GET /bundles/{slug}/hygiene/duplicates",
		"GET /bundles/{slug}/review",
		"GET /bundles/{slug}/tasks", "POST /bundles/{slug}/tasks", "POST /bundles/{slug}/tasks/claim",
		"POST /bundles/{slug}/tasks/claim-next", "POST /bundles/{slug}/tasks/renew", "POST /bundles/{slug}/tasks/complete",
		"POST /bundles/{slug}/tasks/fail", "POST /bundles/{slug}/tasks/receipt", "POST /bundles/{slug}/tasks/release", "POST /bundles/{slug}/tasks/cancel",
		"POST /bundles/{slug}/tasks/reopen", "GET /bundles/{slug}/tasks/notes", "POST /bundles/{slug}/tasks/notes",
	} {
		assert.True(t, walked[name], "%s was walked", name)
	}
	assert.Len(t, walked, 35, "every route of /api/v1 that takes a slug is in the list above")
	// Its own bundle is written as before; the seeded concept stays for the search below.
	assert.Equal(t, http.StatusCreated, call(t, f.h, "PUT", v1Prefix+"/bundles/ops/concepts/howto/kept", f.other,
		`{"content":"---\ntype: How-to\n---\nWritten by a token of the bundle.\n"}`).status, "a put into its own bundle")
	assert.Equal(t, http.StatusCreated, call(t, f.h, "POST", f.path("/bundles/{slug}/tasks/notes", "ops"), f.other, `{"path":"tasks/first","text":"kept"}`).status, "a note into its own bundle")
	// A read that names a foreign bundle answers 404, named in the query as
	// in the path; one that names no bundle answers the token's own view.
	r := call(t, f.h, "GET", v1Prefix+"/search?q=деплой&bundle=else", f.other, "")
	assert.Equal(t, http.StatusNotFound, r.status, "a search of a foreign bundle: %s", r.raw)
	r = call(t, f.h, "GET", v1Prefix+"/search?q=деплой", f.other, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Len(t, r.obj()["hits"], 1, "the search of what the token may see")
	assert.Equal(t, http.StatusNotFound, call(t, f.h, "GET", v1Prefix+"/changes?bundle=else&since=0", f.other, "").status, "the change feed of a foreign bundle")
	assert.Equal(t, http.StatusOK, call(t, f.h, "GET", v1Prefix+"/changes?since=0", f.other, "").status, "the change feed of what the token may see")

	r = call(t, f.h, "GET", "/api/v1/bundles", f.other, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	list, _ := r.body.([]any)
	require.Len(t, list, 1, "the restriction holds on the listing")
	assert.Equal(t, "ops", list[0].(map[string]any)["slug"])
}

// TestV1Index: the index answers every active token — whatever its scopes —
// the routes it may call, and no planned ones: every line is built; no
// token is 401. A line a provider calls carries no scope and is named to
// every token alike: its credential is the signature, not a scope.
func TestV1Index(t *testing.T) {
	f := newV1Fix(t)
	// The tree's index of /api/v1: 20 reads and 19 writes of a scope, and two
	// of none — the webhook's lines, GET and POST /hooks/dropbox. The trash's
	// listing, GET /bundles/{slug}/trash, an asset's read, GET
	// /bundles/{slug}/assets/{path}, and the page of duplicates, GET
	// /bundles/{slug}/hygiene/duplicates, are among the reads; the upload of a
	// file as an asset, POST /bundles/{slug}/files, among the writes; a task's
	// receipt, POST /bundles/{slug}/tasks/receipt, too.
	for _, tok := range []struct {
		name, plaintext string
		reads, writes   int
	}{{"full", f.full, 20, 19}, {"reader", f.reader, 20, 0}, {"writer", f.writer, 0, 19}, {"other", f.other, 20, 19}} {
		r := call(t, f.h, "GET", "/api/v1", tok.plaintext, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		require.Equal(t, aPIVersion, r.obj()["version"], tok.name)
		routes, _ := r.obj()["routes"].([]any)
		reads, writes, open := 0, 0, []string{}
		for _, line := range routes {
			m := line.(map[string]any)
			require.True(t, strings.HasPrefix(m["path"].(string), "/api/v1/"), tok.name)
			if _, scoped := m["scope"]; !scoped {
				open = append(open, m["method"].(string)+" "+strings.TrimPrefix(m["path"].(string), v1Prefix))
				continue
			}
			if m["method"] == http.MethodGet {
				reads++
				assert.Equal(t, store.ScopeRead, m["scope"], tok.name)
			} else {
				writes++
				assert.Equal(t, store.ScopeWrite, m["scope"], tok.name)
			}
		}
		assert.Equal(t, tok.reads, reads, "%s: the reads it may call", tok.name)
		assert.Equal(t, tok.writes, writes, "%s: the writes it may call", tok.name)
		assert.ElementsMatch(t, []string{"GET /hooks/dropbox", "POST /hooks/dropbox"}, open, "%s: the open lines, named to every token whatever its scopes", tok.name)
		_, planned := r.obj()["planned"]
		assert.False(t, planned, "%s: nothing is planned; the two writes are among the routes", tok.name)
	}
	assert.Equal(t, http.StatusUnauthorized, call(t, f.h, "GET", v1Prefix+"/bundles", "", "").status, "no token")
	assert.Equal(t, http.StatusForbidden, call(t, f.h, "GET", v1Prefix+"/bundles", "not-a-token", "").status, "an unknown token")
	// A session cookie is nobody's on /api/v1: a browser is not an automation.
	req := httptest.NewRequest(http.MethodGet, v1Prefix+"/bundles", http.NoBody)
	req.AddCookie(&http.Cookie{Name: "capsa_session", Value: "whatever"})
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

// TestV1Actor: a write through /api/v1 is audited under the API's name, api:<token>, and a claim is
// held from http-api; through the admin API the same write is admin:<token>.
func TestV1Actor(t *testing.T) {
	f := newV1Fix(t)
	r := call(t, f.h, "PUT", f.path("/bundles/{slug}/concepts/{path...}", "ops"), f.full, `{"content":"---\ntype: How-to\n---\nДеплой\nШаг два.\n"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	tok, err := f.svc.Tokens().Authenticate(t.Context(), f.full)
	require.NoError(t, err)
	page, err := f.svc.ConceptVersions(t.Context(), tok, "ops", "howto/x", 0, 0)
	require.NoError(t, err)
	require.NotEmpty(t, page.Versions)
	assert.Equal(t, "api:full", page.Versions[0].Actor)

	r = call(t, f.h, "POST", f.path("/bundles/{slug}/tasks/claim-next", "ops"), f.full, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	task := r.obj()["task"].(map[string]any)
	assert.Equal(t, "http-api", task["harness"])
}

// TestV1SearchIsTheAgentsAnswer: /api/v1/search answers the service's Result — what memory_search
// answers — and none of the playground's explanation.
func TestV1SearchIsTheAgentsAnswer(t *testing.T) {
	f := newV1Fix(t)
	v1 := call(t, f.h, "GET", v1Prefix+"/search?q=деплой&bundle=ops", f.reader, "")
	require.Equal(t, http.StatusOK, v1.status, v1.raw)
	require.Len(t, v1.obj()["hits"], 1)
	assert.NotContains(t, v1.raw, "agent_answer")
	assert.NotContains(t, v1.raw, "latency_ms")
	admin := call(t, f.h, "GET", prefix+"/search?q=деплой&bundle=ops", f.admin, "")
	require.Equal(t, http.StatusOK, admin.status, admin.raw)
	assert.Contains(t, admin.raw, "agent_answer")
	// An argument the schema could not refuse.
	for _, query := range []string{"&rerank=maybe", "&stale=maybe", "&created_before=2026-13-40", "&created_after=2999-01-01T00:00:00"} {
		assert.Equal(t, http.StatusBadRequest, call(t, f.h, "GET", v1Prefix+"/search?q=x"+query, f.reader, "").status, query)
	}
	// What narrows the tool narrows the route: a path no concept has, a first write in the future.
	for _, query := range []string{"&path_prefix=none/", "&created_after=2999-01-01", "&created_before=2000-01-01", "&stale=only"} {
		r := call(t, f.h, "GET", v1Prefix+"/search?q=деплой&bundle=ops"+query, f.reader, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		assert.Empty(t, r.obj()["hits"], query)
	}
}
