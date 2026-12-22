package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// docStale is a note with a stale_after in its frontmatter — a full-date that has passed, one far ahead, or a
// value that parses as no instant.
func docStale(path, staleAfter string) string {
	return "---\ntype: Note\nstale_after: " + staleAfter + "\n---\n# " + path + "\n\nThe body of the note.\n"
}

// The freshness answers the documents' share as the store counted them: the documents — a Task is not one —, the
// stale, the malformed apart and never among the stale, the share at four decimals at the most, and the bases by
// share, the greatest first, each under its slug.
func TestAdminPulseFreshness(t *testing.T) {
	svc, h, admin := adminAPI(t)
	writer := &store.Token{Name: nameTest, Scopes: []string{store.ScopeWrite}}
	for _, c := range []struct{ slug, path, staleAfter string }{
		{slugOps, "notes/fresh", "2100-01-01"}, {slugOps, "notes/old", "2020-01-01"}, {slugOps, "notes/odd", "never"},
		{slugBeta, "notes/gone", "2020-01-01"},
	} {
		_, _, err := svc.PutConcept(t.Context(), writer, c.slug, c.path, docStale(c.path, c.staleAfter))
		require.NoError(t, err, c.path)
	}

	r := call(t, h, http.MethodGet, "/api/admin/pulse/freshness", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	var got service.FreshnessView
	require.NoError(t, json.Unmarshal([]byte(r.raw), &got))
	assert.Equal(t, 4, got.Documents)
	assert.Equal(t, 2, got.Stale)
	assert.Equal(t, 1, got.Malformed)
	require.NotNil(t, got.Share)
	assert.Equal(t, 0.5, *got.Share)
	assert.Equal(t, 2, got.BasesTotal)
	require.Len(t, got.Bases, 2)
	assert.Equal(t, slugBeta, got.Bases[0].Slug, "the greatest share first")
	assert.Equal(t, []string{slugBeta, slugOps}, []string{got.Bases[0].Slug, got.Bases[1].Slug})
	assert.Equal(t, 1, got.Bases[1].Stale)
	assert.NotContains(t, r.raw, "The body of the note", "no body in the answer")
}

// The freshness follows the pulse: the console's door alone — /api/v1 answers 404 —, a credential needed, and a
// bundle-restricted token answered with its own bases' counts, never refused.
func TestAdminPulseFreshnessIsTheConsolesAndAnswersARestrictedToken(t *testing.T) {
	svc, h, admin := adminAPI(t)
	writer := &store.Token{Name: nameTest, Scopes: []string{store.ScopeWrite}}
	for _, c := range []struct{ slug, path, staleAfter string }{
		{slugOps, "notes/fresh", "2100-01-01"}, {slugOps, "notes/old", "2020-01-01"}, {slugBeta, "notes/gone", "2020-01-01"},
	} {
		_, _, err := svc.PutConcept(t.Context(), writer, c.slug, c.path, docStale(c.path, c.staleAfter))
		require.NoError(t, err, c.path)
	}
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	r := call(t, h, http.MethodGet, "/api/admin/pulse/freshness", restricted, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	var got service.FreshnessView
	require.NoError(t, json.Unmarshal([]byte(r.raw), &got))
	assert.Equal(t, 2, got.Documents, "the base it was given alone")
	assert.Equal(t, 1, got.Stale)
	assert.Equal(t, 1, got.BasesTotal)
	require.Len(t, got.Bases, 1)
	assert.Equal(t, slugOps, got.Bases[0].Slug)
	assert.NotContains(t, r.raw, slugBeta, "a base it was not given is not named")

	assert.Equal(t, http.StatusNotFound, call(t, h, http.MethodGet, "/api/v1/pulse/freshness", admin, "").status, "the console alone")
	assert.Equal(t, http.StatusUnauthorized, call(t, h, http.MethodGet, "/api/admin/pulse/freshness", "", "").status)
	reader, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, call(t, h, http.MethodGet, "/api/admin/pulse/freshness", reader, "").status, "the scope read is enough")
}

// The freshness is a look of the console: a session's GET with inspect=true leaves no row in the journal, and a
// read without the switch is a row.
func TestAdminPulseFreshnessInspectedLeavesNoJournalRow(t *testing.T) {
	svc, h, _ := adminAPI(t)
	add(t, svc, userAlice)
	cookie := signIn(t, h, userAlice, "127.0.0.1:4000")
	rows := func() int {
		page, err := svc.JournalPage(t.Context(), &[]int64{0}[0], "", "", "", 1000)
		require.NoError(t, err)
		return len(page.Journal)
	}
	had := rows()
	inspected := get(t, h, carrying(from(t, http.MethodGet, "/api/admin/pulse/freshness?inspect=true", ""), cookie))
	require.Equal(t, http.StatusOK, inspected.status, inspected.raw)
	assert.Contains(t, inspected.raw, `"share":null`, "no document: no share")
	assert.Equal(t, had, rows(), "an inspected read leaves no row")
	plain := get(t, h, carrying(from(t, http.MethodGet, "/api/admin/pulse/freshness", ""), cookie))
	require.Equal(t, http.StatusOK, plain.status, plain.raw)
	assert.Equal(t, had+1, rows(), "a read of the page without the switch is a row")
}
