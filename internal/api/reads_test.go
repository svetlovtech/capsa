package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The GET of one concept counts its opening on both HTTP doors and answers its reads; a listing asked by
// reads answers each row's, pages by its own cursor and refuses a cursor of another listing; the default
// listing's rows carry none; a foreign bundle is unknown, reads or not.
func TestAdminConceptReads(t *testing.T) {
	svc, _, _ := adminAPI(t)
	// The fixture's admin token holds the admin scope alone, and write does not imply read: both doors are read
	// with a token that holds both.
	admin, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "reads-admin", []string{store.ScopeAdmin, store.ScopeRead}, nil)
	require.NoError(t, err)
	mux := http.NewServeMux()
	NewHandler(svc).Register(mux)
	h := http.Handler(mux)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, fmt.Sprintf(`{"slug":%q,"title":"ops"}`, slugOps)).status)
	for _, p := range []string{"a", "b"} {
		require.Equal(t, http.StatusCreated, call(t, h, "PUT", "/api/admin/bundles/ops/concepts/notes/"+p, admin,
			fmt.Sprintf(`{"content":"---\ntype: Note\n---\nNote %s.\n"}`, p)).status)
	}
	opened := func(door string) map[string]any {
		r := call(t, h, methodGET, "/api/"+door+"/bundles/ops/concepts/notes/a", admin, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		reads, ok := r.obj()["reads"].(map[string]any)
		require.True(t, ok, "the concept's view answers reads: %s", r.raw)
		return reads
	}
	first := opened("v1")
	assert.Contains(t, first, "last_opened_at")
	delete(first, "last_opened_at")
	assert.Equal(t, map[string]any{"shown_vector": float64(0), "shown_word": float64(0), "shown_w": float64(0), "opened": float64(1),
		"rank_weight": float64(0), "use": float64(1)}, first, "the first opening, on /api/v1")
	assert.Contains(t, opened("admin"), "last_opened_at")
	assert.Equal(t, float64(3), opened("admin")["opened"], "each GET on either door is one opening: this is the third")
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/v1/bundles/ops/concepts/notes/ghost", admin, "").status)

	// The default listing is what it was: its rows carry no reads.
	plain := call(t, h, methodGET, "/api/admin/bundles/ops/concepts", admin, "")
	require.Equal(t, http.StatusOK, plain.status, plain.raw)
	rows := plain.obj()["concepts"].([]any)
	require.Len(t, rows, 2)
	for _, row := range rows {
		assert.NotContains(t, row, "reads")
	}
	assert.NotContains(t, plain.obj(), "next_cursor")

	bySort := func(door, query string) resp {
		r := call(t, h, methodGET, "/api/"+door+"/bundles/ops/concepts?"+query, admin, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		return r
	}
	use := bySort("v1", "sort=use")
	rows = use.obj()["concepts"].([]any)
	require.Len(t, rows, 2)
	assert.Equal(t, "notes/a", rows[0].(map[string]any)["path"], "the most used first, by default")
	reads, ok := rows[0].(map[string]any)["reads"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, float64(3), reads["opened"], "both doors' openings are counted in one row")
	assert.Equal(t, float64(3), reads["use"])
	never, ok := rows[1].(map[string]any)["reads"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, map[string]any{"shown_vector": float64(0), "shown_word": float64(0), "shown_w": float64(0), "opened": float64(0),
		"rank_weight": float64(0), "use": float64(0)}, never, "a concept never read answers zeros and no stamp")
	assert.NotContains(t, bySort("admin", "sort=opened").obj(), "next_cursor", "a whole page has no cursor")

	// A page of one row is followed by its cursor; the cursor of another listing is refused.
	page := bySort("admin", url.Values{"sort": {"use"}, "limit": {"1"}}.Encode())
	assert.Len(t, page.obj()["concepts"], 1)
	next, ok := page.obj()["next_cursor"].(string)
	require.True(t, ok, "a cut page names where the next starts: %s", page.raw)
	rest := bySort("admin", url.Values{"sort": {"use"}, "limit": {"1"}, "cursor": {next}}.Encode())
	assert.Equal(t, "notes/b", rest.obj()["concepts"].([]any)[0].(map[string]any)["path"], "no row twice, none left out")
	for _, query := range []string{"sort=bogus", "sort=use&order=sideways", "sort=opened&cursor=" + next, "sort=use&order=asc&cursor=" + next,
		"sort=use&unopened=true&cursor=" + next, "sort=use&cursor=bm90LWEtY3Vyc29y"} {
		assert.Equal(t, http.StatusBadRequest, call(t, h, methodGET, "/api/v1/bundles/ops/concepts?"+query, admin, "").status, query)
	}
	assert.Equal(t, []string{"notes/b"}, pathsOf(bySort("v1", "sort=use&unopened=true").obj()["concepts"]), "never opened directly")

	// The bundle restriction holds on the listing by reads, as on every read.
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, fmt.Sprintf(`{"slug":%q,"title":"beta"}`, slugBeta)).status)
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin, store.ScopeRead}, []string{slugBeta})
	require.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/v1/bundles/ops/concepts?sort=use", restricted, "").status, "a foreign bundle is unknown, reads or not")
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/v1/bundles/ops/concepts/notes/a", restricted, "").status)
}

// pathsOf is the paths of a listing's rows, in order.
func pathsOf(rows any) []string {
	list, ok := rows.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, row := range list {
		out = append(out, row.(map[string]any)["path"].(string))
	}
	return out
}

// readsRows is the page of a base's reads as the test reads it: one side's rows alone — a caller's, with the
// documents it read, or a document's, with its path — and each row's reads; the page of the listing answers the
// concept's row with its readers.
type readsRows struct {
	Bundle  string `json:"bundle"`
	By      string `json:"by"`
	Readers []struct {
		TokenID    string  `json:"token_id"`
		Actor      string  `json:"actor"`
		Path       string  `json:"path"`
		Documents  int64   `json:"documents"`
		Readers    int64   `json:"readers"`
		Reads      int64   `json:"reads"`
		LastReadAt *string `json:"last_read_at"`
	} `json:"readers"`
	Documents []struct {
		Path    string `json:"path"`
		Readers int64  `json:"readers"`
	} `json:"documents"`
	NextCursor string `json:"next_cursor"`
}

// shape is the rows as "who:what:reads", one a row — a caller's name with its documents, a document's path with
// its readers or nothing.
func (r *readsRows) shape() []string {
	out := make([]string, 0, len(r.Readers)+len(r.Documents))
	for _, c := range r.Readers {
		what := c.Path
		if what == "" {
			what = strconv.FormatInt(c.Documents, 10)
		}
		out = append(out, c.Actor+":"+what+":"+strconv.FormatInt(c.Reads, 10))
	}
	for _, d := range r.Documents {
		out = append(out, d.Path+":"+strconv.FormatInt(d.Readers, 10))
	}
	return out
}

// The reads of a base answer who read what from the journal — the callers with the documents they read and the
// latest, the most reads first; the listing by reads with each document's readers; the two narrowed pages — and
// identifiers alone. What is not asked for is refused before anything is read; an unknown bundle is not found, a
// foreign one as well, and a token without the admin scope is refused by the gate.
func TestAdminBundleReads(t *testing.T) {
	svc, h, admin := adminAPI(t)
	writer := &store.Token{Name: nameTest, Scopes: []string{store.ScopeWrite}}
	for _, c := range []struct{ path, body string }{{"notes/a", "one"}, {"notes/b", "twotwo"}, {"notes/c", "threethree"}} {
		_, _, err := svc.PutConcept(t.Context(), writer, slugOps, c.path, "---\ntype: Note\n---\n# "+c.path+"\n\n"+c.body+"\n")
		require.NoError(t, err, c.path)
	}
	readerPlain, reader, err := svc.Tokens().CreateToken(t.Context(), nameTest, "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	_, other, err := svc.Tokens().CreateToken(t.Context(), nameTest, "other", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	at := time.Date(2026, 12, 21, 19, 0, 0, 0, time.UTC)
	for i, e := range []store.JournalEntry{
		{TokenID: reader.ID, Actor: "reader", Kind: store.JournalTool, Name: "memory_get", Bundle: slugOps, Target: "ops/notes/a", Status: store.JournalAnswered},
		{TokenID: reader.ID, Actor: "api:reader", Kind: store.JournalAPI, Name: "GET /api/v1/bundles/{slug}/concepts/{path...}", Bundle: slugOps, Target: "ops/notes/b", Status: "200"},
		{TokenID: other.ID, Actor: "other", Kind: store.JournalTool, Name: "memory_get", Bundle: slugOps, Target: "ops/notes/a", Status: store.JournalAnswered},
		{TokenID: other.ID, Actor: "other", Kind: store.JournalTool, Name: "memory_get", Bundle: slugOps, Target: "ops/notes/c", Status: store.JournalRefused},
	} {
		e.At = at.Add(time.Duration(i) * time.Minute)
		svc.Journal(t.Context(), &e)
	}

	read := func(query string) *readsRows {
		t.Helper()
		r := call(t, h, methodGET, "/api/admin/bundles/ops/reads"+query, admin, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		var page readsRows
		require.NoError(t, json.Unmarshal([]byte(r.raw), &page))
		assert.Equal(t, slugOps, page.Bundle)
		for _, gone := range []string{"hash", "prefix", "memory_get"} {
			assert.NotContains(t, r.raw, gone, "a token's hash and prefix, and a call's name, are never here")
		}
		return &page
	}

	callers := read("?by=token")
	for _, gone := range []string{"one", "twotwo", "threethree", "notes/a"} {
		assert.NotContains(t, call(t, h, methodGET, "/api/admin/bundles/ops/reads?by=token", admin, "").raw, gone, "the callers' page carries identifiers and numbers alone")
	}
	assert.Equal(t, store.ReadsByToken, callers.By)
	assert.Equal(t, []string{"api:reader:2:2", "other:1:1"}, callers.shape()[:2], "the most reads first; the refused call read nothing")
	assert.Equal(t, "api:reader", callers.Readers[0].Actor, "a caller with rows is named as its latest row spells it")
	assert.Equal(t, reader.ID, callers.Readers[0].TokenID)
	assert.Contains(t, *callers.Readers[0].LastReadAt, "2026-12-21T19:01")
	assert.Nil(t, callers.Readers[len(callers.Readers)-1].LastReadAt, "a token that read nothing is last, with no latest")
	assert.Empty(t, callers.NextCursor, "a small page is the last")

	one := read("?by=token&token=" + reader.ID)
	assert.Equal(t, []string{"ops/notes/b:0", "ops/notes/a:0"}, one.shape(), "the rows flip to the documents one caller read, the latest first")
	assert.Empty(t, one.Readers, "and the callers' side is empty")

	// An opening is counted by the GET of a concept: the listing, by a document's own reads, puts it last.
	opened := call(t, h, methodGET, "/api/v1/bundles/ops/concepts/notes/c", readerPlain, "")
	require.Equal(t, http.StatusOK, opened.status, opened.raw)
	documents := read("?by=document&sort=last_read")
	assert.Equal(t, store.ReadsByDocument, documents.By)
	assert.Equal(t, []string{"notes/a:2", "notes/b:1", "notes/c:1"}, documents.shape(), "a document nobody opened is first — the oldest; each row carries its readers")

	readers := read("?by=document&path=notes/a")
	assert.Equal(t, []string{"other:0:1", "reader:0:1"}, readers.shape(), "the rows flip to the document's readers, the latest first")
	assert.Empty(t, readers.Documents)

	many := read("?by=token&limit=2")
	require.NotEmpty(t, many.NextCursor, "a page cut by its limit says where the next begins")
	shown := map[string]bool{}
	for _, c := range many.Readers {
		shown[c.TokenID] = true
	}
	rest := read("?by=token&limit=2&cursor=" + many.NextCursor)
	require.NotEmpty(t, rest.Readers)
	for _, c := range rest.Readers {
		assert.False(t, shown[c.TokenID], "the next page begins after the last row shown, never repeating one")
	}
	for _, asked := range []string{"by=x", "by=token&token=" + reader.ID + "&path=notes/a", "by=document&path=..%2Fx", "by=document&sort=x", "by=token&cursor=zzz", "by=token&cursor=" + many.NextCursor + "&token=" + reader.ID} {
		assert.Equal(t, http.StatusBadRequest, call(t, h, methodGET, "/api/admin/bundles/ops/reads?"+asked, admin, "").status, asked)
	}
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/bundles/ghost/reads", admin, "").status)
	plain, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "writer", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, call(t, h, methodGET, "/api/admin/bundles/ops/reads", plain, "").status, "the reads are the administrator's")

	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/admin/bundles/ops/reads", restricted, "").status)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"beta"}`).status)
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/bundles/beta/reads", restricted, "").status, "a foreign bundle reads as not found")
}
