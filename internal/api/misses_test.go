package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// missWord is one line of the list's answer, as the route names it.
type missWord struct {
	Query  string `json:"query"`
	Bundle string `json:"bundle"`
	Mode   string `json:"mode"`
	Tool   string `json:"tool"`
	Times  int    `json:"times"`
}

// misses is the list's answer, as the route names it.
type misses struct {
	Days       int        `json:"days"`
	From       time.Time  `json:"from"`
	Since      *time.Time `json:"since"`
	Searches   int        `json:"searches"`
	Empty      int        `json:"empty"`
	Weak       int        `json:"weak"`
	Words      int        `json:"words"`
	Rows       []missWord `json:"rows"`
	NextCursor string     `json:"next_cursor"`
}

func missesOf(t *testing.T, r resp) misses {
	t.Helper()
	require.Equal(t, http.StatusOK, r.status, r.raw)
	var out misses
	require.NoError(t, json.Unmarshal([]byte(r.raw), &out))
	return out
}

// TestQueryMissesAnswersTheList: the route answers the empty lines first, the base by its slug and the counts
// of the window, and nothing else of a logged search.
func TestQueryMissesAnswersTheList(t *testing.T) {
	st := teststore.Store(t)
	svc, h, admin := adminOver(t, st)
	alpha, err := svc.CreateBundle(t.Context(), "cli:test", "alpha", "", "")
	require.NoError(t, err)
	low := true
	asked := func(query, mode string, results int, weak *bool) {
		t.Helper()
		require.NoError(t, st.QueryLog(t.Context(), "", "memory_search", query, alpha.ID, mode, 7*time.Millisecond, results, nil, nil, weak))
	}
	// How often a line was asked is what orders the list under the empty ones: the counts tell the rows apart
	// whatever the clock says of three asks a millisecond apart.
	asked("deploys", "fts", 0, new(false))
	asked("deploys", "fts", 0, new(false))
	asked("rollback", "fts", 0, new(false))
	asked("rollback", "fts", 0, new(false))
	asked("rollback", "fts", 0, new(false))
	asked("secrets", "hybrid", 2, &low)

	out := missesOf(t, call(t, h, http.MethodGet, "/api/admin/queries/misses", admin, ""))
	assert.Equal(t, 7, out.Days)
	assert.Equal(t, 6, out.Searches)
	assert.Equal(t, 5, out.Empty, "the searches behind the empty lines, not the lines")
	assert.Equal(t, 1, out.Weak)
	assert.Equal(t, 3, out.Words, "the lines of the list in the window")
	assert.Equal(t, []missWord{
		{Query: "rollback", Bundle: "alpha", Mode: "fts", Tool: "memory_search", Times: 3},
		{Query: "deploys", Bundle: "alpha", Mode: "fts", Tool: "memory_search", Times: 2},
		{Query: "secrets", Bundle: "alpha", Mode: "hybrid", Tool: "memory_search", Times: 1},
	}, out.Rows)
	assert.Empty(t, out.NextCursor)
	require.NotNil(t, out.Since)
	assert.False(t, out.From.IsZero())
	raw := call(t, h, http.MethodGet, "/api/admin/queries/misses", admin, "").raw
	for _, kept := range []string{"token_id", "latency", "hits"} {
		assert.NotContains(t, raw, kept)
	}
}

// TestQueryMissesOfAnEmptyWindow: no search in the window is no row, no count and no since.
func TestQueryMissesOfAnEmptyWindow(t *testing.T) {
	_, h, admin := adminAPI(t)
	out := missesOf(t, call(t, h, http.MethodGet, "/api/admin/queries/misses?days=30", admin, ""))
	assert.Equal(t, 30, out.Days)
	assert.Equal(t, 0, out.Searches)
	assert.Nil(t, out.Since)
	assert.Empty(t, out.Rows)
}

// TestQueryMissesReach: the caller's reach is the statement's filter — a restricted token's list and counts hold
// its bases alone; a base outside it answers as an unknown one.
func TestQueryMissesReach(t *testing.T) {
	st := teststore.Store(t)
	svc, h, admin := adminOver(t, st)
	alpha, err := svc.CreateBundle(t.Context(), "cli:test", "alpha", "", "")
	require.NoError(t, err)
	beta, err := svc.CreateBundle(t.Context(), "cli:test", "beta", "", "")
	require.NoError(t, err)
	for _, row := range []struct {
		query, base string
	}{{"in-alpha", alpha.ID}, {"in-beta", beta.ID}, {"every", ""}} {
		require.NoError(t, st.QueryLog(t.Context(), "", "memory_search", row.query, row.base, "fts", time.Millisecond, 0, nil, nil, new(false)))
	}
	reader, _, err := svc.CreateToken(t.Context(), "cli:test", "alpha-reader", []string{store.ScopeRead}, []string{"alpha"})
	require.NoError(t, err)

	out := missesOf(t, call(t, h, http.MethodGet, "/api/v1/queries/misses", reader, ""))
	assert.Equal(t, 1, out.Searches, "a search of every base may have asked one outside the list: nobody's here")
	assert.Equal(t, []missWord{{Query: "in-alpha", Bundle: "alpha", Mode: "fts", Tool: "memory_search", Times: 1}}, out.Rows)
	assert.Equal(t, http.StatusNotFound, call(t, h, http.MethodGet, "/api/v1/queries/misses?bundle=beta", reader, "").status)
	assert.Equal(t, http.StatusNotFound, call(t, h, http.MethodGet, "/api/v1/queries/misses?bundle=none", reader, "").status)

	named := missesOf(t, call(t, h, http.MethodGet, "/api/admin/queries/misses?bundle=beta", admin, ""))
	assert.Equal(t, 1, named.Searches)
	assert.Equal(t, []missWord{{Query: "in-beta", Bundle: "beta", Mode: "fts", Tool: "memory_search", Times: 1}}, named.Rows)
	assert.Equal(t, http.StatusNotFound, call(t, h, http.MethodGet, "/api/admin/queries/misses?bundle=none", admin, "").status)
}

// TestQueryMissesRefusals: a window outside its bounds, a cursor the route did not make and one of another
// window are usage errors; a token without read is refused by the gate.
func TestQueryMissesRefusals(t *testing.T) {
	svc, h, admin := adminAPI(t)
	for _, path := range []string{"?days=32", "?days=-1", "?cursor=aGVsbG8"} {
		assert.Equal(t, http.StatusBadRequest, call(t, h, http.MethodGet, "/api/admin/queries/misses"+path, admin, "").status, path)
	}
	assert.Equal(t, http.StatusOK, call(t, h, http.MethodGet, "/api/admin/queries/misses?days=1&limit=500", admin, "").status, "a bound outside its limits is the nearest one")
	writer, _, err := svc.CreateToken(t.Context(), nameTest, "writer", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, call(t, h, http.MethodGet, "/api/v1/queries/misses", writer, "").status)
}

// TestQueryMissesCursor: a page ends with the cursor of the next, and the next page is read in the same window.
func TestQueryMissesCursor(t *testing.T) {
	st := teststore.Store(t)
	_, h, admin := adminOver(t, st)
	for _, query := range []string{"three", "two", "two", "one", "one", "one"} {
		require.NoError(t, st.QueryLog(t.Context(), "", "memory_search", query, "", "fts", time.Millisecond, 0, nil, nil, new(false)))
	}
	first := missesOf(t, call(t, h, http.MethodGet, "/api/admin/queries/misses?limit=2", admin, ""))
	require.Len(t, first.Rows, 2)
	require.NotEmpty(t, first.NextCursor)
	second := missesOf(t, call(t, h, http.MethodGet, "/api/admin/queries/misses?limit=2&cursor="+first.NextCursor, admin, ""))
	assert.Equal(t, []string{"three"}, missWords(second.Rows), "the page after the cursor")
	assert.Equal(t, first.From, second.From, "the next page is read in the window the first was")
	assert.Equal(t, first.Searches, second.Searches)
	assert.Empty(t, second.NextCursor)

	other := missesOf(t, call(t, h, http.MethodGet, "/api/admin/queries/misses?limit=2&days=3", admin, ""))
	require.NotEmpty(t, other.NextCursor)
	assert.Equal(t, http.StatusBadRequest, call(t, h, http.MethodGet, "/api/admin/queries/misses?cursor="+other.NextCursor, admin, "").status,
		"a cursor is of the window it was made in")
	assert.Equal(t, http.StatusOK, call(t, h, http.MethodGet, "/api/admin/queries/misses?days=3&cursor="+other.NextCursor, admin, "").status)
}

// missWords is a page as the words of its rows.
func missWords(rows []missWord) []string {
	out := make([]string, len(rows))
	for i := range rows {
		out[i] = rows[i].Query
	}
	return out
}
