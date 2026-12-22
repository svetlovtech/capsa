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

// everyNumberOfHome is each number the console's Home shows, by the name the route answers it under.
var everyNumberOfHome = []string{"bundles", "concepts", "edges", "chunks_indexed", "new_documents", "misses",
	"tasks_open", "tasks_in_progress", "stale", "expired_leases"}

// The trends answer every number of Home — each a pair with its kind, or a why —, the window and the two windows'
// bounds. The pairs are the store's own counts: the documents first written and the live concepts of this week,
// and the searches that found nothing. The change feed is not among them: no number of Home counts its rows.
func TestAdminTrends(t *testing.T) {
	svc, h, admin := adminAPI(t)
	writer := &store.Token{Name: nameTest, Scopes: []string{store.ScopeWrite}}
	for _, c := range []struct{ slug, path, title string }{{slugOps, "notes/a", "Alpha"}, {slugOps, "notes/b", "Beta"}, {slugBeta, "notes/c", "Gamma"}} {
		_, _, err := svc.PutConcept(t.Context(), writer, c.slug, c.path, "---\ntype: Note\ntitle: "+c.title+"\n---\n# "+c.title+"\n\nThe body of the note.\n")
		require.NoError(t, err, c.path)
	}
	// A search that finds nothing is logged, and is a miss.
	assert.Equal(t, http.StatusOK, call(t, h, http.MethodGet, "/api/admin/search?q=quuxbow", admin, "").status)

	r := call(t, h, http.MethodGet, "/api/admin/trends?days=7", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	var got service.TrendsView
	require.NoError(t, json.Unmarshal([]byte(r.raw), &got))
	var shaped struct {
		Numbers map[string]map[string]json.RawMessage `json:"numbers"`
	}
	require.NoError(t, json.Unmarshal([]byte(r.raw), &shaped))
	assert.Equal(t, 7, got.Days)
	assert.Len(t, shaped.Numbers, len(everyNumberOfHome), "every number of Home, once")
	for _, name := range everyNumberOfHome {
		number, ok := shaped.Numbers[name]
		require.True(t, ok, name)
		_, pair := number["this_week"]
		_, why := number["why"]
		assert.NotEqual(t, pair, why, "%s: a pair or a why, never both and never neither", name)
		if pair {
			assert.Contains(t, number, "last_week", name)
			assert.Contains(t, number, "kind", name)
		} else {
			assert.NotEmpty(t, number["why"], name)
		}
	}
	now := time.Now()
	week := 7 * 24 * time.Hour
	assert.WithinDuration(t, now, got.Windows.ThisUntil, time.Minute)
	assert.WithinDuration(t, now.Add(-week), got.Windows.ThisFrom, time.Minute)
	assert.Equal(t, got.Windows.ThisFrom, got.Windows.LastUntil, "the windows are back to back")
	assert.WithinDuration(t, now.Add(-2*week), got.Windows.LastFrom, time.Minute)
	assert.Equal(t, service.Trend{Kind: service.TrendEvents, ThisWeek: 3, LastWeek: 0}, *got.Numbers.NewDocuments, "the notes alone: a task is not a document")
	assert.Equal(t, service.Trend{Kind: service.TrendState, ThisWeek: 3, LastWeek: 0}, *got.Numbers.Concepts, "nothing stood a week ago")
	assert.Equal(t, service.Trend{Kind: service.TrendState, ThisWeek: 2, LastWeek: 0}, *got.Numbers.Bundles)
	assert.Equal(t, service.Trend{Kind: service.TrendEvents, ThisWeek: 1, LastWeek: 0}, *got.Numbers.Misses.Trend)
	assert.NotContains(t, r.raw, `"changes"`, "no number of Home counts the change feed's rows: the route answers no pair of them")
	assert.NotNil(t, got.Numbers.Edges.Why, "a link carries no time: absent, with why")
	assert.NotNil(t, got.Numbers.Stale.Why)
	assert.NotContains(t, r.raw, "The body of the note", "no body in the answer")
}

// The window is bounded as the misses and the recent bound theirs: one to thirty-one days, seven by default — a
// literal 0 is the default, as on theirs —; outside is 400.
func TestAdminTrendsWindowIsBounded(t *testing.T) {
	_, h, admin := adminAPI(t)
	for _, c := range []struct {
		query        string
		days, status int
	}{{"", service.DefaultMissesDays, http.StatusOK}, {"?days=1", 1, http.StatusOK}, {"?days=31", 31, http.StatusOK},
		{"?days=0", service.DefaultMissesDays, http.StatusOK}, {"?days=-1", 0, http.StatusBadRequest}, {"?days=32", 0, http.StatusBadRequest}} {
		r := call(t, h, http.MethodGet, "/api/admin/trends"+c.query, admin, "")
		require.Equal(t, c.status, r.status, c.query)
		if c.status == http.StatusOK {
			var got service.TrendsView
			require.NoError(t, json.Unmarshal([]byte(r.raw), &got))
			assert.Equal(t, c.days, got.Days, c.query)
			assert.Equal(t, time.Duration(c.days)*24*time.Hour, got.Windows.ThisUntil.Sub(got.Windows.ThisFrom), "the window is the days asked")
		}
	}
	assert.Contains(t, call(t, h, http.MethodGet, "/api/admin/trends?days=32", admin, "").raw, "1 to 31")
}

// The trends are the whole installation's read: a bundle-restricted admin token is refused with 403 before
// anything is read, and the route stands on the admin API alone — /api/v1 has it not.
func TestAdminTrendsIsTheWholeInstallation(t *testing.T) {
	svc, h, admin := adminAPI(t)
	require.Equal(t, http.StatusCreated, call(t, h, http.MethodPost, "/api/admin/bundles", admin, `{"slug":"`+slugOps+`","title":"Ops"}`).status)
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, call(t, h, http.MethodGet, "/api/admin/trends", restricted, "").status)
	assert.Equal(t, http.StatusNotFound, call(t, h, http.MethodGet, "/api/v1/trends", admin, "").status, "the admin API alone")
	assert.Equal(t, http.StatusUnauthorized, call(t, h, http.MethodGet, "/api/admin/trends", "", "").status)
}

// The trends are a read of Home: a session's GET with inspect=true leaves no row in the journal, and a bearer's
// call leaves one — the switch is the console's.
func TestAdminTrendsInspectedLeavesNoJournalRow(t *testing.T) {
	svc, h, admin := adminAPI(t)
	add(t, svc, userAlice)
	cookie := signIn(t, h, userAlice, "127.0.0.1:4000")
	rows := func() int {
		page, err := svc.JournalPage(t.Context(), &[]int64{0}[0], "", "", "", 1000)
		require.NoError(t, err)
		return len(page.Journal)
	}
	had := rows()
	inspected := get(t, h, carrying(from(t, http.MethodGet, "/api/admin/trends?days=7&inspect=true", ""), cookie))
	require.Equal(t, http.StatusOK, inspected.status, inspected.raw)
	assert.Equal(t, had, rows(), "an inspected read leaves no row")
	plain := get(t, h, carrying(from(t, http.MethodGet, "/api/admin/trends?days=7", ""), cookie))
	require.Equal(t, http.StatusOK, plain.status, plain.raw)
	assert.Equal(t, had+1, rows(), "a read of the page without the switch is a row")
	bearer := call(t, h, http.MethodGet, "/api/admin/trends?days=7&inspect=true", admin, "")
	require.Equal(t, http.StatusOK, bearer.status, bearer.raw)
	assert.Equal(t, had+2, rows(), "a token's read is always kept")
}
