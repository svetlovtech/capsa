package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The reads of Today — the bundles' listing, the change feed, the misses, a bundle's board and its hygiene —
// carry inspect as the console's switch stands. For a session of the console the recorder reads the switch
// itself: a GET with inspect=true leaves no row in the journal, whatever route answers it, and the answer is the
// read's. A bearer's call is a row as before — the switch is the console's, and a token's read is always kept;
// the routes that read the parameter themselves (the concept's GET, the search, the facts under the reader) keep
// their own rule on both doors. Another value of the parameter is the handler's business: none of these routes
// reads it.
// withParam is the path with inspect added after the query it already has.
func withParam(path, value string) string {
	if strings.Contains(path, "?") {
		return path + "&inspect=" + value
	}
	return path + "?inspect=" + value
}

func TestAdminInspectedReadsOfTheConsoleLeaveNoJournalRow(t *testing.T) {
	svc, h, admin := adminAPI(t)
	add(t, svc, userAlice)
	cookie := signIn(t, h, userAlice, "127.0.0.1:4000")
	require.Equal(t, http.StatusCreated, call(t, h, http.MethodPost, "/api/admin/bundles", admin, `{"slug":"ops","title":"Ops"}`).status)
	rows := func() int {
		page, err := svc.JournalPage(t.Context(), &[]int64{0}[0], "", "", "", 1000)
		require.NoError(t, err)
		return len(page.Journal)
	}
	reads := []struct{ name, path string }{
		{"the bundles' listing", "/api/admin/bundles"},
		{"the change feed", "/api/admin/changes?newest&limit=8"},
		{"the misses", "/api/admin/queries/misses?days=7&limit=5"},
		{"a bundle's board", "/api/admin/bundles/ops/tasks/board?limit=10"},
		{"a bundle's hygiene", "/api/admin/bundles/ops/hygiene"},
	}
	for _, read := range reads {
		had := rows()
		plain := get(t, h, carrying(from(t, http.MethodGet, read.path, ""), cookie))
		require.Equal(t, http.StatusOK, plain.status, "%s: %s", read.name, plain.raw)
		require.Equal(t, had+1, rows(), "%s: a read of to-day is a row", read.name)
		inspected := get(t, h, carrying(from(t, http.MethodGet, withParam(read.path, "true"), ""), cookie))
		require.Equal(t, http.StatusOK, inspected.status, inspected.raw)
		// The answer is the read's. The misses name the moment of the read itself (`until`): that one field moves.
		var plainAnswer, inspectedAnswer any
		require.NoError(t, json.Unmarshal([]byte(plain.raw), &plainAnswer), read.name)
		require.NoError(t, json.Unmarshal([]byte(inspected.raw), &inspectedAnswer), read.name)
		for _, answer := range []any{plainAnswer, inspectedAnswer} {
			if object, is := answer.(map[string]any); is {
				delete(object, "until")
				delete(object, "from")
			}
		}
		assert.Equal(t, plainAnswer, inspectedAnswer, "%s: inspected, the answer is the read's", read.name)
		assert.Equal(t, had+1, rows(), "%s: an inspected read leaves no row", read.name)
		// Another value is not the switch: the call is a row, as a read of to-day.
		other := get(t, h, carrying(from(t, http.MethodGet, withParam(read.path, "false"), ""), cookie))
		require.Equal(t, http.StatusOK, other.status, other.raw)
		assert.Equal(t, had+2, rows(), "%s: inspect=false is a read of to-day", read.name)
	}
	// A bearer's call is a row whatever the parameter says: the switch is the console's.
	had := rows()
	bearer := call(t, h, http.MethodGet, "/api/admin/bundles?inspect=true", admin, "")
	require.Equal(t, http.StatusOK, bearer.status, bearer.raw)
	assert.Equal(t, had+1, rows(), "a token's read is always kept")
	// A write is never the switch's: the method alone is looked at.
	written := call(t, h, http.MethodPost, "/api/admin/bundles?inspect=true", admin, `{"slug":"play","title":"Play"}`)
	require.Equal(t, http.StatusCreated, written.status, written.raw)
	assert.Equal(t, had+2, rows(), "a write with the parameter is a row")
	// The journal's own read answers the rows that stand, identifiers alone.
	page := get(t, h, carrying(from(t, http.MethodGet, "/api/admin/journal?since=0", ""), cookie))
	require.Equal(t, http.StatusOK, page.status, page.raw)
	var view journalView
	require.NoError(t, json.Unmarshal([]byte(page.raw), &view))
	assert.NotEmpty(t, view.Journal)
}

// An export is a read out of the installation, not a page's look: a session's GET of it is a row of the journal
// with inspect=true as without it. The switch exempts the reads of the console's pages alone (the test above
// stands as it is).
func TestAdminInspectedExportIsAJournalRow(t *testing.T) {
	svc, h, admin := adminAPI(t)
	add(t, svc, userAlice)
	cookie := signIn(t, h, userAlice, "127.0.0.1:4000")
	require.Equal(t, http.StatusCreated, call(t, h, http.MethodPost, "/api/admin/bundles", admin, `{"slug":"ops","title":"Ops"}`).status)
	rows := func() []store.JournalEntry {
		page, err := svc.JournalPage(t.Context(), &[]int64{0}[0], "", "", "", 1000)
		require.NoError(t, err)
		return page.Journal
	}
	for _, query := range []string{"", "?inspect=true", "?inspect=false"} {
		had := rows()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, carrying(from(t, http.MethodGet, Prefix+"/bundles/ops/export"+query, ""), cookie))
		require.Equal(t, http.StatusOK, rec.Code, "%s: the export answers the session", query)
		assert.Positive(t, rec.Body.Len(), "%s: the archive is written", query)
		after := rows()
		require.Len(t, after, len(had)+1, "%s: an export is a row whatever the switch says", query)
		row := after[len(after)-1]
		assert.Equal(t, "GET /api/admin/bundles/{slug}/export", row.Name)
		assert.Equal(t, "ops", row.Bundle)
		assert.Equal(t, store.JournalAPI, row.Kind)
	}
}
