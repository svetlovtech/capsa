package api

import (
	"database/sql"
	"encoding/base64"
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
	Query      string `json:"query"`
	Bundle     string `json:"bundle"`
	BundleGone bool   `json:"bundle_gone"`
	Mode       string `json:"mode"`
	Tool       string `json:"tool"`
	Times      int    `json:"times"`
}

// A line of the list carries the id of its newest ask alone with the rest: `entry` — what a keep of the
// reviewed set sends. Every other key of a row is pinned here, and the list, its lines, its counts and its
// cursor are what they were.
func TestQueryMissesRowCarriesTheNewestAsk(t *testing.T) {
	st := teststore.Store(t)
	_, h, admin := adminOver(t, st)
	for _, query := range []string{"two", "two", "one"} {
		require.NoError(t, st.QueryLog(t.Context(), "", "memory_search", query, "", "fts", time.Millisecond, 0, nil, nil, &store.QueryLogMarks{}))
		time.Sleep(2 * time.Millisecond)
	}
	page := missesOf(t, call(t, h, http.MethodGet, "/api/admin/queries/misses", admin, ""))
	require.Len(t, page.Rows, 2)
	assert.Equal(t, []string{"two", "one"}, []string{page.Rows[0].Query, page.Rows[1].Query}, "the list and its order are what they were")
	assert.Equal(t, [3]int{page.Searches, page.Empty, page.Words}, [3]int{3, 3, 2})
	var object struct {
		Rows []struct {
			Query string `json:"query"`
			Entry int64  `json:"entry"`
		} `json:"rows"`
	}
	raw := call(t, h, http.MethodGet, "/api/admin/queries/misses", admin, "").raw
	require.NoError(t, json.Unmarshal([]byte(raw), &object))
	require.Len(t, object.Rows, 2)
	queries, err := st.RecentQueries(t.Context(), 10)
	require.NoError(t, err)
	for _, row := range object.Rows {
		for _, q := range queries {
			if q.ID == row.Entry {
				assert.Equal(t, row.Query, q.Query, "a line's entry is an ask of its own words")
			}
		}
	}
	assert.Equal(t, queries[1].ID, object.Rows[0].Entry, "«two», asked twice: the id of its newer ask, not the older one's")
	assert.Equal(t, queries[0].ID, object.Rows[1].Entry)
	var shaped struct {
		Rows []map[string]json.RawMessage `json:"rows"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &shaped))
	assert.ElementsMatch(t, []string{"query", "tool", "mode", "times", "results", "top_score", "low_confidence", "first_at", "last_at", "entry"}, keysOfMap(shaped.Rows[0]))
}

// attempts is the counts by attempt of the answer, as the route names them.
type attempts struct {
	Searches  int     `json:"searches"`
	Empty     int     `json:"empty"`
	Weak      int     `json:"weak"`
	EmptyRate float64 `json:"empty_rate"`
	WeakRate  float64 `json:"weak_rate"`
	Recovered int     `json:"recovered"`
	WeakBy    string  `json:"weak_by"`
}

// misses is the list's answer, as the route names it.
type misses struct {
	Days       int        `json:"days"`
	From       time.Time  `json:"from"`
	Until      time.Time  `json:"until"`
	Since      *time.Time `json:"since"`
	Searches   int        `json:"searches"`
	Empty      int        `json:"empty"`
	Weak       int        `json:"weak"`
	Words      int        `json:"words"`
	Attempts   attempts   `json:"attempts"`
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
		marks := &store.QueryLogMarks{LowConfidence: *weak}
		require.NoError(t, st.QueryLog(t.Context(), "", "memory_search", query, alpha.ID, mode, 7*time.Millisecond, results, nil, nil, marks))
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
	// Every ask is a search of its own: the five empty asks and the weak one, their shares at three decimals
	// of the six searches; nothing was asked again with hits after an empty ask.
	assert.Equal(t, attempts{Searches: 6, Empty: 5, Weak: 1, EmptyRate: 0.833, WeakRate: 0.167, WeakBy: "low_confidence"}, out.Attempts)
	assert.Equal(t, []missWord{
		{Query: "rollback", Bundle: "alpha", Mode: "fts", Tool: "memory_search", Times: 3},
		{Query: "deploys", Bundle: "alpha", Mode: "fts", Tool: "memory_search", Times: 2},
		{Query: "secrets", Bundle: "alpha", Mode: "hybrid", Tool: "memory_search", Times: 1},
	}, out.Rows)
	assert.Empty(t, out.NextCursor)
	require.NotNil(t, out.Since)
	assert.False(t, out.From.IsZero())
	assert.Equal(t, 7*24*time.Hour, out.Until.Sub(out.From), "the answer names both ends of the window")
	raw := call(t, h, http.MethodGet, "/api/admin/queries/misses", admin, "").raw
	for _, kept := range []string{"token_id", "latency", "hits"} {
		assert.NotContains(t, raw, kept)
	}
	var object struct {
		Attempts map[string]json.RawMessage `json:"attempts"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &object))
	assert.ElementsMatch(t, []string{"searches", "empty", "weak", "empty_rate", "weak_rate", "recovered", "weak_by"}, keysOfMap(object.Attempts))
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
		require.NoError(t, st.QueryLog(t.Context(), "", "memory_search", row.query, row.base, "fts", time.Millisecond, 0, nil, nil, &store.QueryLogMarks{}))
	}
	reader, _, err := svc.Tokens().CreateToken(t.Context(), "cli:test", "alpha-reader", []string{store.ScopeRead}, []string{"alpha"})
	require.NoError(t, err)

	out := missesOf(t, call(t, h, http.MethodGet, "/api/v1/queries/misses", reader, ""))
	assert.Equal(t, 1, out.Searches, "a search of every base may have asked one outside the list: nobody's here")
	assert.Equal(t, attempts{Searches: 1, Empty: 1, EmptyRate: 1, WeakBy: "low_confidence"}, out.Attempts, "the counts by attempt are of the caller's reach alone")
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
	// The object stands behind the scope the route needed before it: read alone lets a token read it.
	reader, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	empty := missesOf(t, call(t, h, http.MethodGet, "/api/v1/queries/misses", reader, ""))
	assert.Equal(t, attempts{WeakBy: "low_confidence"}, empty.Attempts, "no search in the window: every count and every share zero")
	writer, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "writer", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, call(t, h, http.MethodGet, "/api/v1/queries/misses", writer, "").status)
}

// TestQueryMissesCursor: a page ends with the cursor of the next, and the next page is read in the same window.
func TestQueryMissesCursor(t *testing.T) {
	st := teststore.Store(t)
	_, h, admin := adminOver(t, st)
	for _, query := range []string{"three", "two", "two", "one", "one", "one"} {
		require.NoError(t, st.QueryLog(t.Context(), "", "memory_search", query, "", "fts", time.Millisecond, 0, nil, nil, &store.QueryLogMarks{}))
	}
	first := missesOf(t, call(t, h, http.MethodGet, "/api/admin/queries/misses?limit=2", admin, ""))
	require.Len(t, first.Rows, 2)
	require.NotEmpty(t, first.NextCursor)
	second := missesOf(t, call(t, h, http.MethodGet, "/api/admin/queries/misses?limit=2&cursor="+first.NextCursor, admin, ""))
	assert.Equal(t, []string{"three"}, missWords(second.Rows), "the page after the cursor")
	assert.Equal(t, first.From, second.From, "the next page is read in the window the first was")
	assert.Equal(t, first.Until, second.Until)
	assert.Equal(t, first.Searches, second.Searches)
	assert.Empty(t, second.NextCursor)

	other := missesOf(t, call(t, h, http.MethodGet, "/api/admin/queries/misses?limit=2&days=3", admin, ""))
	require.NotEmpty(t, other.NextCursor)
	assert.Equal(t, http.StatusBadRequest, call(t, h, http.MethodGet, "/api/admin/queries/misses?cursor="+other.NextCursor, admin, "").status,
		"a cursor is of the window it was made in")
	assert.Equal(t, http.StatusOK, call(t, h, http.MethodGet, "/api/admin/queries/misses?days=3&cursor="+other.NextCursor, admin, "").status)
}

// TestQueryMissesWindowEndsWithTheFirstPage: the first page's read fixes the window's end and the answer
// says it — a search logged between two pages is on neither page nor in their counts; a new walk holds it.
func TestQueryMissesWindowEndsWithTheFirstPage(t *testing.T) {
	st := teststore.Store(t)
	_, h, admin := adminOver(t, st)
	for _, query := range []string{"two", "two", "one"} {
		require.NoError(t, st.QueryLog(t.Context(), "", "memory_search", query, "", "fts", time.Millisecond, 0, nil, nil, &store.QueryLogMarks{}))
	}
	first := missesOf(t, call(t, h, http.MethodGet, "/api/admin/queries/misses?limit=1", admin, ""))
	require.Len(t, first.Rows, 1)
	require.NotEmpty(t, first.NextCursor)
	// Asked between the pages — two pages are seconds apart for a reader; here the log's millisecond is what
	// the end of the window is rounded to, so two pass first. On a new walk «one» is asked four times and
	// stands first, and «new» is a line of its own.
	time.Sleep(2 * time.Millisecond)
	for range 3 {
		require.NoError(t, st.QueryLog(t.Context(), "", "memory_search", "one", "", "fts", time.Millisecond, 0, nil, nil, &store.QueryLogMarks{}))
	}
	require.NoError(t, st.QueryLog(t.Context(), "", "memory_search", "new", "", "fts", time.Millisecond, 0, nil, nil, &store.QueryLogMarks{}))

	second := missesOf(t, call(t, h, http.MethodGet, "/api/admin/queries/misses?limit=1&cursor="+first.NextCursor, admin, ""))
	require.Len(t, second.Rows, 1)
	assert.Equal(t, missWord{Query: "one", Mode: "fts", Tool: "memory_search", Times: 1}, second.Rows[0], "asked once in the window the first page fixed")
	assert.Equal(t, [2]int{first.Searches, first.Empty}, [2]int{second.Searches, second.Empty}, "the counts are the first page's")
	assert.Empty(t, second.NextCursor, "nothing of the window is left: «new» is of no page")
	assert.Equal(t, first.From, second.From)
	assert.Equal(t, first.Until, second.Until)

	fresh := missesOf(t, call(t, h, http.MethodGet, "/api/admin/queries/misses?limit=1", admin, ""))
	assert.Equal(t, missWord{Query: "one", Mode: "fts", Tool: "memory_search", Times: 4}, fresh.Rows[0])
	assert.Equal(t, [3]int{fresh.Searches, fresh.Empty, fresh.Words}, [3]int{7, 7, 3})
}

// heldRow is the insert of one logged search, begun and not committed: the test's own transaction, on a
// connection of its own, for the log's insert follows its search at once and is never held. The row takes its
// instant at the insert and lands when the transaction commits.
func heldRow(t *testing.T, db *sql.DB, query string) *sql.Tx {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"query": query, "latency_ms": 1, "results": 0, "low_confidence": false})
	require.NoError(t, err)
	held, err := db.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = held.Rollback() })
	_, err = held.ExecContext(t.Context(), `INSERT INTO query_log (at, tool, mode, data) VALUES (clock_timestamp(), $1, $2, $3::jsonb)`,
		"memory_search", "fts", string(raw))
	require.NoError(t, err)
	return held
}

// TestQueryMissesReadsARowThatCommittedAfterTheFirstPage: a row whose insert began before the first page's read
// and committed after it is inside the window by its instant. It lands past the first page's cursor: it is on
// the page after and in that page's counts, and the first page's are what they were.
func TestQueryMissesReadsARowThatCommittedAfterTheFirstPage(t *testing.T) {
	st, db, _ := teststore.StoreOnDB(t)
	_, h, admin := adminOver(t, st)
	for query, times := range map[string]int{"six": 3, "two": 2} {
		for range times {
			require.NoError(t, st.QueryLog(t.Context(), "", "memory_search", query, "", "fts", time.Millisecond, 0, nil, nil, &store.QueryLogMarks{}))
		}
	}
	held := heldRow(t, db, "one")

	first := missesOf(t, call(t, h, http.MethodGet, "/api/admin/queries/misses?limit=1", admin, ""))
	assert.Equal(t, []string{"six"}, missWords(first.Rows), "a row that did not commit is on no page")
	assert.Equal(t, [3]int{5, 5, 2}, [3]int{first.Searches, first.Empty, first.Words})
	require.NotEmpty(t, first.NextCursor)
	require.NoError(t, held.Commit())
	newest, err := st.RecentQueries(t.Context(), 1)
	require.NoError(t, err)
	require.Len(t, newest, 1)
	assert.Equal(t, "one", newest[0].Query)
	assert.True(t, newest[0].CreatedAt.Before(first.Until), "the row's instant is older than the end the first page fixed")

	second := missesOf(t, call(t, h, http.MethodGet, "/api/admin/queries/misses?limit=5&cursor="+first.NextCursor, admin, ""))
	assert.Equal(t, []string{"two", "one"}, missWords(second.Rows), "on the page after, by its place in the order")
	assert.Equal(t, [3]int{6, 6, 3}, [3]int{second.Searches, second.Empty, second.Words}, "and in that page's counts: no snapshot is carried")
	assert.Equal(t, first.From, second.From)
	assert.Equal(t, first.Until, second.Until)
	assert.Empty(t, second.NextCursor)
}

// TestQueryMissesLeavesToANewWalkARowThatLandsAheadOfTheCursor: the same row as a line that stands ahead of the
// first page's cursor once it lands — asked once, the newest, under a cursor of a line asked once too — is on
// no page of that walk, and in the counts of the page after. A new walk holds it, first.
func TestQueryMissesLeavesToANewWalkARowThatLandsAheadOfTheCursor(t *testing.T) {
	st, db, _ := teststore.StoreOnDB(t)
	_, h, admin := adminOver(t, st)
	require.NoError(t, st.QueryLog(t.Context(), "", "memory_search", "one", "", "fts", time.Millisecond, 0, nil, nil, &store.QueryLogMarks{}))
	require.NoError(t, st.QueryLog(t.Context(), "", "memory_search", "secrets", "", "fts", time.Millisecond, 2, nil, nil, &store.QueryLogMarks{LowConfidence: true}))
	// Two milliseconds at least between the two asks, so that their times never tie: the late row is the newest by
	// its instant, and the pause only ever grows.
	time.Sleep(2 * time.Millisecond)
	held := heldRow(t, db, "two")

	first := missesOf(t, call(t, h, http.MethodGet, "/api/admin/queries/misses?limit=1", admin, ""))
	assert.Equal(t, []string{"one"}, missWords(first.Rows))
	assert.Equal(t, [3]int{2, 1, 2}, [3]int{first.Searches, first.Empty, first.Words})
	require.NotEmpty(t, first.NextCursor)
	require.NoError(t, held.Commit())

	second := missesOf(t, call(t, h, http.MethodGet, "/api/admin/queries/misses?limit=5&cursor="+first.NextCursor, admin, ""))
	assert.Equal(t, []string{"secrets"}, missWords(second.Rows), "ahead of the cursor, on no page of this walk")
	assert.Equal(t, [3]int{3, 2, 3}, [3]int{second.Searches, second.Empty, second.Words}, "and in the counts of the page after")
	assert.Empty(t, second.NextCursor)
	fresh := missesOf(t, call(t, h, http.MethodGet, "/api/admin/queries/misses?limit=5", admin, ""))
	assert.Equal(t, []string{"two", "one", "secrets"}, missWords(fresh.Rows), "a new walk holds it, first")
}

// TestQueryMissesOfADeletedBase: a line whose base no longer exists is not a search of every base — the view
// says the base is gone and names none — and the cursor keeps the base's id, so a page goes past it to the
// other line of the same words.
func TestQueryMissesOfADeletedBase(t *testing.T) {
	st := teststore.Store(t)
	svc, h, admin := adminOver(t, st)
	gone, err := svc.CreateBundle(t.Context(), "cli:test", "gone", "", "")
	require.NoError(t, err)
	beta, err := svc.CreateBundle(t.Context(), "cli:test", "beta", "", "")
	require.NoError(t, err)
	// Two lines of the same words, the tool and the mode, each asked twice: their base alone tells them apart,
	// and the deleted base's is asked later, so its line stands first.
	for range 2 {
		require.NoError(t, st.QueryLog(t.Context(), "", "memory_search", "deploys", beta.ID, "fts", time.Millisecond, 0, nil, nil, &store.QueryLogMarks{}))
		time.Sleep(2 * time.Millisecond)
		require.NoError(t, st.QueryLog(t.Context(), "", "memory_search", "deploys", gone.ID, "fts", time.Millisecond, 0, nil, nil, &store.QueryLogMarks{}))
		time.Sleep(2 * time.Millisecond)
	}
	require.NoError(t, st.QueryLog(t.Context(), "", "memory_search", "every", "", "fts", time.Millisecond, 0, nil, nil, &store.QueryLogMarks{}))
	require.NoError(t, svc.DeleteBundle(t.Context(), "cli:test", "gone"))

	raw := call(t, h, http.MethodGet, "/api/admin/queries/misses?limit=1", admin, "")
	first := missesOf(t, raw)
	require.Len(t, first.Rows, 1)
	assert.Equal(t, missWord{Query: "deploys", BundleGone: true, Mode: "fts", Tool: "memory_search", Times: 2}, first.Rows[0])
	assert.Equal(t, [4]int{first.Searches, first.Empty, first.Weak, first.Words}, [4]int{5, 5, 0, 3})
	var page struct {
		Rows []map[string]json.RawMessage `json:"rows"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw.raw), &page))
	assert.NotContains(t, page.Rows[0], "bundle", "a deleted base names none")
	assert.Contains(t, page.Rows[0], "bundle_gone")
	require.NotEmpty(t, first.NextCursor)

	second := missesOf(t, call(t, h, http.MethodGet, "/api/admin/queries/misses?limit=1&cursor="+first.NextCursor, admin, ""))
	require.Len(t, second.Rows, 1)
	assert.Equal(t, missWord{Query: "deploys", Bundle: "beta", Mode: "fts", Tool: "memory_search", Times: 2}, second.Rows[0], "the other line, not the first again")
	require.NotEmpty(t, second.NextCursor)
	third := missesOf(t, call(t, h, http.MethodGet, "/api/admin/queries/misses?limit=1&cursor="+second.NextCursor, admin, ""))
	require.Len(t, third.Rows, 1)
	assert.Equal(t, missWord{Query: "every", Mode: "fts", Tool: "memory_search", Times: 1}, third.Rows[0], "a search of every base is not a deleted base")
	assert.Empty(t, third.NextCursor)
}

// missCursor is a cursor as the route encodes it, for a window of days: the review's own shape, with a row no
// line stands after.
func missCursor(t *testing.T, days int, from, until time.Time) string {
	t.Helper()
	window := map[string]any{"days": days, "from": from, "after": map[string]any{"empty": true, "times": 2147483647}}
	if !until.IsZero() {
		window["until"] = until
	}
	raw, err := json.Marshal(window)
	require.NoError(t, err)
	return base64.RawURLEncoding.EncodeToString(raw)
}

// TestQueryMissesRefusesACursorOutsideItsWindow: a cursor is read only in a window of its days, exactly as many
// days long, and only for a day. The review's own — a window from 2000 with no end — and one a day old are
// refused with the remedy; one made an hour ago is read in the window it was made in.
func TestQueryMissesRefusesACursorOutsideItsWindow(t *testing.T) {
	_, h, admin := adminAPI(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	day := 24 * time.Hour
	anHourAgo := now.Add(-time.Hour)
	for name, cursor := range map[string]string{
		"the review's own, a window with no end": missCursor(t, 7, time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC), time.Time{}),
		"a window from 2000, seven days long":    missCursor(t, 7, time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2000, 1, 8, 0, 0, 0, 0, time.UTC)),
		"one a day old":                          missCursor(t, 7, now.Add(-8*day-time.Minute), now.Add(-day-time.Minute)),
		"a window six days long, asked as seven": missCursor(t, 7, anHourAgo.Add(-6*day), anHourAgo),
		"one of seven days, asked as thirty":     missCursor(t, 30, anHourAgo.Add(-7*day), anHourAgo),
		"a window whose end is later than now":   missCursor(t, 7, now.Add(-7*day+time.Minute), now.Add(time.Minute)),
	} {
		assert.Equal(t, http.StatusBadRequest, call(t, h, http.MethodGet, "/api/admin/queries/misses?cursor="+cursor, admin, "").status, name)
	}
	live := missCursor(t, 7, anHourAgo.Add(-7*day), anHourAgo)
	out := missesOf(t, call(t, h, http.MethodGet, "/api/admin/queries/misses?cursor="+live, admin, ""))
	assert.Equal(t, anHourAgo.Add(-7*day), out.From, "the pages go on in the window the cursor was made in")
	assert.Equal(t, anHourAgo, out.Until)
	assert.Empty(t, out.Rows)
	assert.Empty(t, out.NextCursor)
}

// keysOfMap is the names of an object's keys.
func keysOfMap(m map[string]json.RawMessage) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// missWords is a page as the words of its rows.
func missWords(rows []missWord) []string {
	out := make([]string, len(rows))
	for i := range rows {
		out[i] = rows[i].Query
	}
	return out
}
