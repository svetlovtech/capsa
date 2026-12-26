package storetest

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// ask writes one logged search of the list's own making: the words, the base, what it answered and the
// search's signal when it had one.
func ask(t *testing.T, r store.Store, query, bundle string, results int, low *bool) {
	t.Helper()
	var marks *store.QueryLogMarks
	if low != nil {
		marks = &store.QueryLogMarks{LowConfidence: *low}
	}
	require.NoError(t, r.QueryLog(t.Context(), "", toolMemorySearch, query, bundle, modeFTS, time.Millisecond, results, nil, nil, marks))
}

// loggedAsk is one ask of a test's table: the words, what it answered and the search's signal when it had one.
type loggedAsk struct {
	query   string
	results int
	low     *bool
}

// missesWords is the list's page as the words of its rows.
func missesWords(out *store.QueryMisses) []string {
	words := make([]string, len(out.Rows))
	for i := range out.Rows {
		words[i] = out.Rows[i].Query
	}
	return words
}

// window is a window that holds every row a test has logged by then: from a day ago until an hour ahead.
func window() (from, until time.Time) {
	ahead := time.Now().Add(time.Hour)
	return ahead.Add(-25 * time.Hour), ahead
}

// QueryMisses is the list of what the agents asked and did not find: what is on it and in what order, what the
// window and a restricted caller's reach keep out, what a fold and a prune change, the end the first page's
// read fixes, and the cursor between two pages.
func QueryMisses(t *testing.T, newStore Factory) {
	t.Helper()
	seed := func(t *testing.T) store.Store {
		t.Helper()
		r := newStore(t)
		ask(t, r, "deploys", "a", 0, new(false))
		ask(t, r, "rollback", "a", 0, new(false))
		ask(t, r, "rollback", "a", 0, new(false))
		ask(t, r, "rollback", "a", 0, new(false))
		ask(t, r, "deploys", "a", 0, new(false))
		ask(t, r, "secrets", "a", 2, new(true))
		ask(t, r, "backups", "a", 4, new(false))
		ask(t, r, "olds", "a", 4, nil)
		ask(t, r, "tokens", "a", 0, nil)
		ask(t, r, "tokens", "a", 1, new(false))
		ask(t, r, "foreign", "b", 0, new(false))
		ask(t, r, "every", "", 0, new(false))
		return r
	}
	from, until := window()

	t.Run("the empty lines first, then the most asked, then the weak", func(t *testing.T) {
		out, err := seed(t).QueryMisses(t.Context(), from, until, nil, nil, 20)
		require.NoError(t, err)
		assert.Equal(t, []string{"rollback", "deploys", "every", "foreign", "secrets"}, missesWords(out))
		assert.Equal(t, 12, out.Searches, "every logged search of the window, found or not")
		assert.Equal(t, 7, out.Empty, "the searches behind the empty lines: deploys twice, rollback three times")
		assert.Equal(t, 1, out.Weak)
		assert.Equal(t, 5, out.Words, "the lines of the list in the window")
		assert.False(t, out.More)
		require.NotNil(t, out.Since)
		assert.True(t, out.Since.After(from))
		assert.Equal(t, "a", out.Rows[0].BundleID)
		assert.Equal(t, toolMemorySearch, out.Rows[0].Tool)
		assert.Equal(t, modeFTS, out.Rows[0].Mode)
		assert.Equal(t, 3, out.Rows[0].Times)
		assert.Equal(t, 0, out.Rows[0].Results)
		assert.Nil(t, out.Rows[0].TopScore, "an empty answer has no score")
		assert.False(t, *out.Rows[0].LowConfidence, "the signal is kept as written")
		assert.False(t, out.Rows[0].FirstAt.After(out.Rows[0].LastAt))
		weak := out.Rows[4]
		assert.Equal(t, "secrets", weak.Query)
		assert.Equal(t, 2, weak.Results)
		assert.True(t, *weak.LowConfidence)
	})

	t.Run("a line is read by its newest ask", func(t *testing.T) {
		out, err := seed(t).QueryMisses(t.Context(), from, until, nil, nil, 20)
		require.NoError(t, err)
		// tokens found nothing once and something later, backups found, olds was logged before the signal was
		// kept and is neither weak nor not weak.
		assert.NotContains(t, missesWords(out), "tokens")
		assert.NotContains(t, missesWords(out), "backups")
		assert.NotContains(t, missesWords(out), "olds")
		// A line logged without the signal is on the list by an empty ask alone, and carries no key.
		r := newStore(t)
		ask(t, r, "older", "a", 0, nil)
		out, err = r.QueryMisses(t.Context(), from, until, nil, nil, 20)
		require.NoError(t, err)
		require.Len(t, out.Rows, 1)
		assert.Nil(t, out.Rows[0].LowConfidence)
	})

	t.Run("the same times, the newest asked first", func(t *testing.T) {
		// Two lines asked the same number of times: the one asked later stands first.
		r := newStore(t)
		ask(t, r, "alpha", "a", 0, new(false))
		// Two asks a millisecond apart at least, so that their times never tie: the pause only ever grows.
		time.Sleep(2 * time.Millisecond)
		ask(t, r, "zeta", "a", 0, new(false))
		out, err := r.QueryMisses(t.Context(), from, until, nil, nil, 20)
		require.NoError(t, err)
		assert.Equal(t, []string{"zeta", "alpha"}, missesWords(out))
	})

	t.Run("a restricted caller sees its bases alone", func(t *testing.T) {
		r := seed(t)
		out, err := r.QueryMisses(t.Context(), from, until, []string{"a"}, nil, 20)
		require.NoError(t, err)
		assert.Equal(t, []string{"rollback", "deploys", "secrets"}, missesWords(out))
		assert.Equal(t, 10, out.Searches)
		assert.Equal(t, 5, out.Empty)
		assert.Equal(t, 1, out.Weak)
		assert.Equal(t, 3, out.Words)
		out, err = r.QueryMisses(t.Context(), from, until, []string{"b"}, nil, 20)
		require.NoError(t, err)
		assert.Equal(t, []string{"foreign"}, missesWords(out))
		assert.Equal(t, []int{1, 1, 0, 1}, []int{out.Searches, out.Empty, out.Weak, out.Words})
	})

	t.Run("the window keeps out what was asked before it", func(t *testing.T) {
		r := seed(t)
		out, err := r.QueryMisses(t.Context(), until, until.Add(time.Hour), nil, nil, 20)
		require.NoError(t, err)
		assert.Empty(t, out.Rows)
		assert.Equal(t, []int{0, 0, 0, 0}, []int{out.Searches, out.Empty, out.Weak, out.Words})
		assert.Nil(t, out.Since)
	})

	t.Run("a page goes on after its cursor", func(t *testing.T) {
		r := seed(t)
		first, err := r.QueryMisses(t.Context(), from, until, []string{"a"}, nil, 2)
		require.NoError(t, err)
		assert.Equal(t, []string{"rollback", "deploys"}, missesWords(first))
		assert.True(t, first.More)
		next := first.Rows[len(first.Rows)-1].Cursor()
		second, err := r.QueryMisses(t.Context(), from, until, []string{"a"}, &next, 2)
		require.NoError(t, err)
		assert.Equal(t, []string{"secrets"}, missesWords(second))
		assert.False(t, second.More)
		assert.Equal(t, []int{10, 5, 1, 3}, []int{first.Searches, first.Empty, first.Weak, first.Words}, "the counts of a page are the window's")
		assert.Equal(t, [4]int{first.Searches, first.Empty, first.Weak, first.Words}, [4]int{second.Searches, second.Empty, second.Weak, second.Words},
			"the sums are the same from page to page")
		none, err := r.QueryMisses(t.Context(), from, until, []string{"a"}, nil, 0)
		require.NoError(t, err)
		assert.Empty(t, none.Rows)
	})

	t.Run("the window ends where the first page's read fixed it", func(t *testing.T) {
		// The service takes the window's end once, at the first page's read — the read's instant rounded up
		// to the log's millisecond — and reads every page after over the same [from, until): a search logged
		// between two pages is on neither page nor in their counts.
		r := newStore(t)
		ask(t, r, "one", "a", 0, new(false))
		// The log keeps an ask at its millisecond, rounded: an ask within half a millisecond of the window's
		// end may stand on the end's other side. So two milliseconds at least part the first ask from the end,
		// and the first page's read from the asks after it — a pause only ever grows the distance.
		time.Sleep(2 * time.Millisecond)
		until := time.Now().Truncate(time.Millisecond).Add(time.Millisecond)
		from := until.Add(-24 * time.Hour)
		first, err := r.QueryMisses(t.Context(), from, until, nil, nil, 20)
		require.NoError(t, err)
		require.Len(t, first.Rows, 1, "an ask before the read is inside the window")
		time.Sleep(2 * time.Millisecond)
		ask(t, r, "one", "a", 0, new(false))
		ask(t, r, "two", "a", 0, new(false))
		again, err := r.QueryMisses(t.Context(), from, until, nil, nil, 20)
		require.NoError(t, err)
		assert.Equal(t, first, again, "the page and the counts are the first read's")
		require.Len(t, again.Rows, 1)
		assert.Equal(t, 1, again.Rows[0].Times)
		fresh, err := r.QueryMisses(t.Context(), from, time.Now().Add(time.Hour), nil, nil, 20)
		require.NoError(t, err)
		assert.Equal(t, []int{3, 3, 0, 2}, []int{fresh.Searches, fresh.Empty, fresh.Weak, fresh.Words}, "a read of a new window holds them")
		assert.Equal(t, 2, fresh.Rows[0].Times)
	})

	t.Run("a fold between two reads changes no answer", func(t *testing.T) {
		r := seed(t)
		before, err := r.QueryMisses(t.Context(), from, until, []string{"a"}, nil, 20)
		require.NoError(t, err)
		folded, err := r.FoldQueryLog(t.Context(), 1000, time.Now().Add(time.Hour))
		require.NoError(t, err)
		require.Equal(t, 12, folded)
		after, err := r.QueryMisses(t.Context(), from, until, []string{"a"}, nil, 20)
		require.NoError(t, err)
		assert.Equal(t, before, after)
	})

	t.Run("a prune that took the window's oldest rows moves since", func(t *testing.T) {
		r := newStore(t)
		// A logged search's time has the millisecond's resolution: three asked inside one millisecond tie on it,
		// and a prune that takes one leaves `since` where it stood. Two milliseconds apart, they never tie.
		ask(t, r, "first", "a", 0, new(false))
		time.Sleep(2 * time.Millisecond)
		ask(t, r, "second", "a", 0, new(false))
		time.Sleep(2 * time.Millisecond)
		ask(t, r, "third", "a", 0, new(false))
		before, err := r.QueryMisses(t.Context(), from, until, nil, nil, 20)
		require.NoError(t, err)
		require.NotNil(t, before.Since)
		assert.Equal(t, []int{3, 3, 0, 3}, []int{before.Searches, before.Empty, before.Weak, before.Words})
		later := time.Now().Add(time.Hour)
		folded, err := r.FoldQueryLog(t.Context(), 1, later)
		require.NoError(t, err)
		require.Equal(t, 1, folded)
		gone, err := r.PruneQueryLog(t.Context(), later, 100)
		require.NoError(t, err)
		require.Equal(t, 1, gone)
		after, err := r.QueryMisses(t.Context(), from, until, nil, nil, 20)
		require.NoError(t, err)
		require.NotNil(t, after.Since)
		assert.True(t, after.Since.After(*before.Since), "the oldest row the window holds is a newer one: %s then %s", before.Since, after.Since)
		assert.Equal(t, []int{2, 2, 0, 2}, []int{after.Searches, after.Empty, after.Weak, after.Words})
		assert.ElementsMatch(t, []string{"second", "third"}, missesWords(after))
	})

	t.Run("the counts are of searches, the list of lines", func(t *testing.T) {
		// A word asked five times with nothing found counts five in empty and one in words: a popular wording
		// is five searches behind one line of the list.
		r := newStore(t)
		for range 5 {
			ask(t, r, "deploys", "a", 0, new(false))
		}
		for range 2 {
			ask(t, r, "secrets", "a", 2, new(true))
		}
		ask(t, r, "backups", "a", 4, new(false))
		out, err := r.QueryMisses(t.Context(), from, until, nil, nil, 1)
		require.NoError(t, err)
		assert.Equal(t, []int{8, 5, 2, 2}, []int{out.Searches, out.Empty, out.Weak, out.Words}, "a page of one row, the counts of the window")
		require.Len(t, out.Rows, 1)
		assert.Equal(t, "deploys", out.Rows[0].Query)
		assert.Equal(t, 5, out.Rows[0].Times)
		assert.True(t, out.More)
	})

	t.Run("a row carries the words and the counts alone", func(t *testing.T) {
		out, err := seed(t).QueryMisses(t.Context(), from, until, []string{"a"}, nil, 20)
		require.NoError(t, err)
		raw, err := json.Marshal(out.Rows[2])
		require.NoError(t, err)
		var keys map[string]any
		require.NoError(t, json.Unmarshal(raw, &keys))
		assert.ElementsMatch(t, []string{"query", "bundle", "tool", "mode", "times", "results", "top_score", "low_confidence", "first_at", "last_at", "entry"}, keysOf(keys))
		assert.NotContains(t, string(raw), "latency")
		assert.NotContains(t, string(raw), "hits")
	})

	t.Run("a row carries the id of its newest ask", func(t *testing.T) {
		// Two asks of one key are two rows of the log and one line; the line's entry is the newer row's — what
		// a keep of the reviewed set sends, and where the service reads the question, the base, the tool and
		// the mode from. The same words asked of another base are another line, with the id of its own ask.
		r := newStore(t)
		ask(t, r, "deploys", "a", 0, new(false))
		time.Sleep(2 * time.Millisecond)
		ask(t, r, "deploys", "a", 0, new(false))
		ask(t, r, "deploys", "b", 0, new(false))
		queries, err := r.RecentQueries(t.Context(), 10)
		require.NoError(t, err)
		require.Len(t, queries, 3)
		out, err := r.QueryMisses(t.Context(), from, until, nil, nil, 20)
		require.NoError(t, err)
		require.Len(t, out.Rows, 2)
		for i := range out.Rows {
			row := &out.Rows[i]
			var newest int64
			for j := range queries {
				if queries[j].Query == row.Query && queries[j].Bundle == row.BundleID {
					newest = queries[j].ID
					break
				}
			}
			assert.Equal(t, newest, row.Entry, "the newest ask of the line %q of %q", row.Query, row.BundleID)
			kept, err := r.QueryByID(t.Context(), row.Entry)
			require.NoError(t, err)
			assert.Equal(t, store.QueryLogEntry{Query: row.Query, Tool: row.Tool, Mode: row.Mode, Bundle: row.BundleID},
				store.QueryLogEntry{Query: kept.Query, Tool: kept.Tool, Mode: kept.Mode, Bundle: kept.Bundle}, "the keep reads the line's own ask")
		}
		oldest := queries[len(queries)-1].ID
		for i := range out.Rows {
			assert.NotEqual(t, oldest, out.Rows[i].Entry, "an ask a newer one of its key has outlived is no line's entry")
		}
	})

	t.Run("the counts by attempt over a sequence of one key", func(t *testing.T) {
		// Each ask is a search of its own, whatever line its words are a word of: the same two asks in the
		// other order count the same empty attempt — the list's empty does not, by its newest ask — and only
		// a search with hits after an empty one is a recovery.
		for _, tc := range []struct {
			name                             string
			asks                             []int
			searches, empty, weak, recovered int
		}{
			{name: "empty, then hits", asks: []int{0, 8}, searches: 2, empty: 1, recovered: 1},
			{name: "hits, then empty", asks: []int{8, 0}, searches: 2, empty: 1},
			{name: "empty twice", asks: []int{0, 0}, searches: 2, empty: 2},
			{name: "hits twice", asks: []int{8, 8}, searches: 2},
		} {
			t.Run(tc.name, func(t *testing.T) {
				r := newStore(t)
				for _, results := range tc.asks {
					ask(t, r, "deploys", "a", results, new(false))
					// Two milliseconds at least between two asks, so that time tells them apart: the pause only
					// ever grows. Two of one millisecond are told apart by the row's id all the same.
					time.Sleep(2 * time.Millisecond)
				}
				out, err := r.QueryMisses(t.Context(), from, until, nil, nil, 20)
				require.NoError(t, err)
				assert.Equal(t, store.QueryAttempts{Searches: tc.searches, Empty: tc.empty, Weak: tc.weak, Recovered: tc.recovered}, out.Attempts)
				assert.Equal(t, out.Searches, out.Attempts.Searches, "the denominator is the window's searches, the list's figure")
			})
		}
	})

	t.Run("a weak ask, a row without the signal and an empty one the signal marks", func(t *testing.T) {
		// Weak is an ask that found something and that the row's own signal marks: it is a recovery when it
		// follows an empty ask, for it answered hits. A row without the signal is weak by none. An empty ask
		// the signal marks is empty alone: no hit is the signal's first case, and Empty already carries it.
		for _, tc := range []struct {
			name                             string
			asks                             []loggedAsk
			searches, empty, weak, recovered int
		}{
			{name: "empty, then weak with hits", asks: []loggedAsk{{"secrets", 0, new(false)}, {"secrets", 2, new(true)}},
				searches: 2, empty: 1, weak: 1, recovered: 1},
			{name: "weak with hits, then empty", asks: []loggedAsk{{"secrets", 2, new(true)}, {"secrets", 0, new(false)}},
				searches: 2, empty: 1, weak: 1},
			{name: "found, logged before the signal was kept", asks: []loggedAsk{{"olds", 4, nil}}, searches: 1},
			{name: "found, not weak by the signal", asks: []loggedAsk{{"backups", 4, new(false)}}, searches: 1},
			{name: "empty, marked by the signal", asks: []loggedAsk{{"vectors", 0, new(true)}}, searches: 1, empty: 1},
		} {
			t.Run(tc.name, func(t *testing.T) {
				r := newStore(t)
				for _, one := range tc.asks {
					ask(t, r, one.query, "a", one.results, one.low)
					time.Sleep(2 * time.Millisecond)
				}
				out, err := r.QueryMisses(t.Context(), from, until, nil, nil, 20)
				require.NoError(t, err)
				assert.Equal(t, store.QueryAttempts{Searches: tc.searches, Empty: tc.empty, Weak: tc.weak, Recovered: tc.recovered}, out.Attempts)
			})
		}
	})

	t.Run("the window's edge: an ask at its start is counted, one before it is not", func(t *testing.T) {
		// The start is on the log's millisecond, so an ask logged after it is stored at or after it; the ask
		// before it stands two milliseconds away at least.
		r := newStore(t)
		ask(t, r, "before", "a", 0, new(false))
		ask(t, r, "deploys", "a", 0, new(false))
		time.Sleep(2 * time.Millisecond)
		start := time.Now().Truncate(time.Millisecond)
		ask(t, r, "at-start", "a", 0, new(false))
		ask(t, r, "deploys", "a", 8, new(false))
		out, err := r.QueryMisses(t.Context(), start, start.Add(time.Hour), nil, nil, 20)
		require.NoError(t, err)
		assert.Equal(t, store.QueryAttempts{Searches: 2, Empty: 1}, out.Attempts, "the two inside the window alone; the empty ask before the start is nobody's previous")
	})

	t.Run("two searches of one key across the window's edge make no recovery", func(t *testing.T) {
		// The previous attempt is looked for in the window: an empty ask before its start is nobody's
		// previous, and the search with hits inside it recovers nothing.
		r := newStore(t)
		ask(t, r, "deploys", "a", 0, new(false))
		time.Sleep(2 * time.Millisecond)
		start := time.Now().Truncate(time.Millisecond)
		ask(t, r, "deploys", "a", 8, new(false))
		out, err := r.QueryMisses(t.Context(), start, start.Add(time.Hour), nil, nil, 20)
		require.NoError(t, err)
		assert.Equal(t, store.QueryAttempts{Searches: 1}, out.Attempts, "found, with nothing before it in the window")
		wide, err := r.QueryMisses(t.Context(), from, until, nil, nil, 20)
		require.NoError(t, err)
		assert.Equal(t, store.QueryAttempts{Searches: 2, Empty: 1, Recovered: 1}, wide.Attempts, "a window that holds both reads the order")
	})

	t.Run("an empty window counts nothing by attempt", func(t *testing.T) {
		out, err := seed(t).QueryMisses(t.Context(), until, until.Add(time.Hour), nil, nil, 20)
		require.NoError(t, err)
		assert.Equal(t, store.QueryAttempts{}, out.Attempts)
	})

	t.Run("the names of the bases are answered by their ids", func(t *testing.T) {
		r := newStore(t)
		mk := func(slug string) *store.Bundle {
			t.Helper()
			b, err := r.CreateBundle(t.Context(), slug, slug, "", "0.3", nil, &store.AuditRow{Actor: store.ScopeAdmin, Action: actionBundleCreate})
			require.NoError(t, err)
			return b
		}
		alpha, beta := mk("alpha"), mk("beta")
		names, err := r.BundleSlugs(t.Context(), []string{alpha.ID, beta.ID, "no-such-base"})
		require.NoError(t, err)
		assert.Equal(t, map[string]string{alpha.ID: "alpha", beta.ID: "beta"}, names)
		none, err := r.BundleSlugs(t.Context(), nil)
		require.NoError(t, err)
		assert.Empty(t, none)
	})
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
