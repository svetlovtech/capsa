package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// recent is the answer of the recent documents, as the route names it.
type recent struct {
	Days     int `json:"days"`
	Concepts int `json:"concepts"`
	ByBundle []struct {
		Bundle   string `json:"bundle"`
		Concepts int    `json:"concepts"`
	} `json:"by_bundle"`
	Newest []struct {
		Bundle    string    `json:"bundle"`
		Path      string    `json:"path"`
		Title     string    `json:"title"`
		CreatedAt time.Time `json:"created_at"`
	} `json:"newest"`
}

// The recent documents are the live concepts first written in the window, over every base: the count, the count by
// bundle — the largest first — and the newest, the newest first, each with its title and the day it was first
// written. A Task is not a document. No body is in the answer, and the answer has no key beyond its five.
func TestAdminRecent(t *testing.T) {
	svc, h, admin := adminAPI(t)
	writer := &store.Token{Name: nameTest, Scopes: []string{store.ScopeWrite}}
	for _, c := range []struct{ slug, path, title string }{{slugOps, "notes/a", "Alpha"}, {slugOps, "notes/b", "Beta"}, {slugBeta, "notes/c", "Gamma"}} {
		_, _, err := svc.PutConcept(t.Context(), writer, c.slug, c.path, "---\ntype: Note\ntitle: "+c.title+"\n---\n# "+c.title+"\n\nThe body of the note.\n")
		require.NoError(t, err, c.path)
	}
	require.Equal(t, http.StatusCreated, call(t, h, http.MethodPost, "/api/admin/bundles/"+slugOps+"/tasks", admin, `{"path":"tasks/x","title":"t","body":"b"}`).status)

	r := call(t, h, http.MethodGet, "/api/admin/recent?days=7", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	var got recent
	require.NoError(t, json.Unmarshal([]byte(r.raw), &got))
	assert.Equal(t, 7, got.Days)
	assert.Equal(t, 3, got.Concepts, "the notes alone: a task is not a document")
	require.Len(t, got.ByBundle, 2)
	assert.Equal(t, slugOps, got.ByBundle[0].Bundle, "the largest first")
	assert.Equal(t, 2, got.ByBundle[0].Concepts)
	assert.Equal(t, slugBeta, got.ByBundle[1].Bundle)
	assert.Equal(t, 1, got.ByBundle[1].Concepts)
	require.Len(t, got.Newest, 3)
	assert.Equal(t, "notes/c", got.Newest[0].Path, "the newest first")
	assert.Equal(t, "Gamma", got.Newest[0].Title)
	assert.Equal(t, slugBeta, got.Newest[0].Bundle)
	assert.Equal(t, "notes/a", got.Newest[2].Path)
	assert.False(t, got.Newest[0].CreatedAt.Before(time.Now().Add(-time.Minute)), "the day is the write's")
	assert.NotContains(t, r.raw, "The body of the note", "no body in the answer")

	var shaped struct {
		Newest []map[string]json.RawMessage `json:"newest"`
	}
	require.NoError(t, json.Unmarshal([]byte(r.raw), &shaped))
	assert.ElementsMatch(t, []string{"bundle", "path", "title", "created_at"}, keysOfMap(shaped.Newest[0]))
}

// The window is bounded as the misses bound theirs: one to thirty-one days, seven by default; outside is 400.
func TestAdminRecentWindowIsBounded(t *testing.T) {
	_, h, admin := adminAPI(t)
	for _, c := range []struct {
		query        string
		days, status int
	}{{"", service.DefaultMissesDays, http.StatusOK}, {"?days=1", 1, http.StatusOK}, {"?days=31", 31, http.StatusOK},
		{"?days=32", 0, http.StatusBadRequest}, {"?days=-1", 0, http.StatusBadRequest}} {
		r := call(t, h, http.MethodGet, "/api/admin/recent"+c.query, admin, "")
		require.Equal(t, c.status, r.status, c.query)
		if c.status == http.StatusOK {
			var got recent
			require.NoError(t, json.Unmarshal([]byte(r.raw), &got))
			assert.Equal(t, c.days, got.Days, c.query)
			assert.Equal(t, 0, got.Concepts, "an empty installation answers empty lists, never null")
			assert.Contains(t, r.raw, `"by_bundle":[]`, "empty lists, never null")
			assert.Contains(t, r.raw, `"newest":[]`)
		}
	}
	assert.Contains(t, call(t, h, http.MethodGet, "/api/admin/recent?days=32", admin, "").raw, "1 to 31")
}

// The recent documents are the whole installation's read: a bundle-restricted admin token is refused with 403 before
// anything is read, and the route stands on the admin API alone — /api/v1 has it not.
func TestAdminRecentIsTheWholeInstallation(t *testing.T) {
	svc, h, admin := adminAPI(t)
	writer := &store.Token{Name: nameTest, Scopes: []string{store.ScopeWrite}}
	_, _, err := svc.PutConcept(t.Context(), writer, slugOps, "notes/a", "---\ntype: Note\n---\n# Alpha\n\nThe body of the note.\n")
	require.NoError(t, err)
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, call(t, h, http.MethodGet, "/api/admin/recent", restricted, "").status)
	assert.Equal(t, http.StatusNotFound, call(t, h, http.MethodGet, "/api/v1/recent", admin, "").status, "the admin API alone")
	assert.Equal(t, http.StatusUnauthorized, call(t, h, http.MethodGet, "/api/admin/recent", "", "").status)
}
