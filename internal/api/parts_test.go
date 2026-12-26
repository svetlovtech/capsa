package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The browser's reads of one concept: its versions, one of them whole, and
// its chunks. A listing answers what it shows and nothing more — no
// version's content in the list, no chunk's text, no vector — and a bundle
// outside the token's restriction answers 404 like an unknown one.
func TestAdminConceptVersionsAndChunks(t *testing.T) {
	svc, h, jwt := adminAPI(t)
	_, err := svc.CreateBundle(t.Context(), "admin:test", "kb", "Knowledge", "")
	require.NoError(t, err)
	// A chunk packs sections until 700 bytes (okf.ChunkBody): an intro and
	// two sections past that size make three.
	filler := strings.Repeat("A sentence of the release notes. ", 24)
	v1 := "---\ntype: Note\n---\n# Releases\n\n" + strings.ReplaceAll(filler, "release", "cutting") +
		"\n\n## Tag\n\n" + strings.ReplaceAll(filler, "release", "tagging") +
		"\n\n## Notes\n\n" + strings.ReplaceAll(filler, "release", "writing")
	second := strings.Replace(v1, "## Notes\n\n", "## Notes\n\nWritten last, after the tag. ", 1)
	// The editor's path: expected_version names the version it opened.
	path := "/api/admin/bundles/kb/concepts/howto/releases"
	r := call(t, h, "PUT", path, jwt, fmt.Sprintf(`{"content":%q,"expected_version":0}`, v1))
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	r = call(t, h, "PUT", path, jwt, fmt.Sprintf(`{"content":%q,"expected_version":1}`, second))
	require.Equal(t, http.StatusOK, r.status, r.raw)

	// The versions, newest first: identifiers, sizes and times — no content.
	r = call(t, h, methodGET, "/api/admin/bundles/kb/versions/howto/releases", jwt, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	versions, _ := r.obj()["versions"].([]any)
	require.Len(t, versions, 2)
	v2 := versions[0].(map[string]any)
	assert.InDelta(t, float64(2), v2["version"], 0)
	assert.True(t, strings.HasPrefix(v2["actor"].(string), "admin:"), "the audit names the token, never a person: %q", v2["actor"])
	assert.InDelta(t, float64(len(second)), v2["size"], 0)
	assert.Len(t, v2["content_hash"], 64)
	assert.Contains(t, v2, "created_at")
	assert.NotContains(t, v2, "content")
	assert.NotContains(t, r.raw, "Written last", "no version's content is in the list")
	assert.NotContains(t, r.obj(), "next_before", "two versions make one page")

	// A small page names where the next one starts.
	r = call(t, h, methodGET, "/api/admin/bundles/kb/versions/howto/releases?limit=1", jwt, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Len(t, r.obj()["versions"], 1)
	assert.Equal(t, "2", r.obj()["next_before"])
	r = call(t, h, methodGET, "/api/admin/bundles/kb/versions/howto/releases?limit=1&before=2", jwt, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	one, _ := r.obj()["versions"].([]any)
	assert.InDelta(t, float64(1), one[0].(map[string]any)["version"], 0)
	assert.NotContains(t, r.obj(), "next_before", "the page ended at the first version")

	// One version, whole: as it was written.
	for _, v := range []struct {
		n       string
		content string
	}{{"1", v1}, {"2", second}} {
		r = call(t, h, methodGET, "/api/admin/bundles/kb/version/"+v.n+"/howto/releases", jwt, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		assert.Equal(t, v.content, r.obj()["content"])
		assert.Equal(t, v.n, fmt.Sprint(r.obj()["version"]), "the version is a number")
	}

	// The chunks: ordinals, headings, sizes, hashes and the state of each
	// vector — pending here, no provider being configured.
	r = call(t, h, methodGET, "/api/admin/bundles/kb/chunks/howto/releases", jwt, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	var page service.ChunkPage
	require.NoError(t, json.Unmarshal([]byte(r.raw), &page))
	require.Len(t, page.Chunks, 3, "an intro and two sections")
	for i, c := range page.Chunks {
		assert.Equal(t, i, c.Ord)
		assert.Regexp(t, `^[0-9a-f]{64}$`, c.Hash)
		assert.Positive(t, c.Size)
		assert.True(t, c.Pending)
		assert.Empty(t, c.EmbeddingModel)
	}
	raw, err := json.Marshal(page.Chunks[0])
	require.NoError(t, err)
	first := page.Chunks[0]
	assert.JSONEq(t, `{"ord":0,"heading":`+mustJSON(first.Heading)+`,"size":`+mustJSON(first.Size)+`,"hash":"`+first.Hash+`","pending":true}`, string(raw))
	assert.Equal(t, "Releases", first.Heading, "the first chunk carries the title as its heading")
	assert.NotContains(t, r.raw, "sentence of the", "no chunk's text is in the list")
	assert.NotContains(t, r.raw, `"embedding"`, "no vector is in the list")

	// A page after an ordinal.
	r = call(t, h, methodGET, "/api/admin/bundles/kb/chunks/howto/releases?after=0&limit=1", jwt, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	var again service.ChunkPage
	require.NoError(t, json.Unmarshal([]byte(r.raw), &again))
	assert.Equal(t, page.Chunks[1], again.Chunks[0], "the page after the first ordinal is the second chunk")
	assert.Equal(t, "1", r.obj()["next_after"])
	r = call(t, h, methodGET, "/api/admin/bundles/kb/chunks/howto/releases?after=2&limit=1", jwt, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Empty(t, r.obj()["chunks"])
	assert.NotContains(t, r.obj(), "next_after", "the page ended at the last chunk")

	// Not found, like an unknown one: another bundle, another concept, a
	// version the concept never had, a number that is none.
	for _, path := range []string{
		"/api/admin/bundles/elsewhere/versions/howto/releases",
		"/api/admin/bundles/kb/versions/howto/missing",
		"/api/admin/bundles/kb/version/9/howto/releases",
		"/api/admin/bundles/kb/version/0/howto/releases",
		"/api/admin/bundles/kb/version/x/howto/releases",
		"/api/admin/bundles/kb/chunks/howto/missing",
	} {
		assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, path, jwt, "").status, path)
	}

	// The token's restriction holds: a foreign bundle answers 404.
	_, err = svc.CreateBundle(t.Context(), "admin:test", "mine", "Mine", "")
	require.NoError(t, err)
	limited, _, err := svc.Tokens().CreateToken(t.Context(), "limited", "admin-limited", []string{store.ScopeAdmin}, []string{"mine"})
	require.NoError(t, err)
	r = call(t, h, "PUT", "/api/admin/bundles/mine/concepts/howto/releases", jwt, fmt.Sprintf(`{"content":%q}`, v1))
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/admin/bundles/mine/versions/howto/releases", limited, "").status, "its own bundle answers")
	for _, path := range []string{
		"/api/admin/bundles/kb/versions/howto/releases",
		"/api/admin/bundles/kb/version/1/howto/releases",
		"/api/admin/bundles/kb/chunks/howto/releases",
	} {
		assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, path, limited, "").status, path)
	}
}

// mustJSON is a value as the API marshals it.
func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// The lease of a task as data: the holder's name, since when, until when.
// A task with no lease answers null; a concept that is not a task is not
// found; the token's id is never in the answer.
func TestAdminConceptLease(t *testing.T) {
	svc, h, jwt := adminAPI(t)
	_, err := svc.CreateBundle(t.Context(), "admin:test", "kb", "Knowledge", "")
	require.NoError(t, err)
	task := "---\ntype: Task\nstatus: open\n---\n# Ship the release\n\nCut it, tag it, write the notes.\n"
	note := "---\ntype: Note\n---\n# A note\n\nNot a task.\n"
	for path, content := range map[string]string{"tasks/ship": task, "notes/one": note} {
		r := call(t, h, "PUT", "/api/admin/bundles/kb/concepts/"+path, jwt, fmt.Sprintf(`{"content":%q}`, content))
		require.Equal(t, http.StatusCreated, r.status, r.raw)
	}

	r := call(t, h, methodGET, "/api/admin/bundles/kb/lease/tasks/ship", jwt, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.JSONEq(t, `{"lease":null}`, r.raw, "an open task holds no lease")

	r = call(t, h, methodPOST, "/api/admin/bundles/kb/tasks/claim", jwt, `{"path":"tasks/ship","holder":"agent-7"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)

	r = call(t, h, methodGET, "/api/admin/bundles/kb/lease/tasks/ship", jwt, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	var view leaseView
	require.NoError(t, json.Unmarshal([]byte(r.raw), &view))
	require.NotNil(t, view.Lease)
	assert.Equal(t, "agent-7", view.Lease.Holder)
	assert.True(t, view.Lease.Live)
	assert.False(t, view.Lease.ClaimedAt.IsZero())
	about := view.Lease.ExpiresAt.Sub(view.Lease.ClaimedAt)
	assert.Greater(t, about, time.Minute)
	assert.Less(t, about, time.Hour)
	assert.NotContains(t, r.raw, "token", "the token's id is never in the answer")

	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/bundles/kb/lease/notes/one", jwt, "").status, "a note is not claimed")
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/bundles/kb/lease/tasks/missing", jwt, "").status)
}
