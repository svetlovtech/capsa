package storetest

import (
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// weekOfReads is the week the tests of the counters name for their reads: a Monday. They read the counters alone;
// the record of the weeks has its own suite.
var weekOfReads = time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)

// readsOf is a concept's reads, by its id: the zero when it has no row.
func readsOf(t *testing.T, r store.Store, id int64) store.Reads {
	t.Helper()
	byID, err := r.ConceptReads(t.Context(), []int64{id})
	require.NoError(t, err)
	return byID[id]
}

// readPathsOf is the order a listing with reads answered.
func readPathsOf(rows []store.ConceptWithReads) []string {
	out := make([]string, len(rows))
	for i := range rows {
		out[i] = rows[i].Path
	}
	return out
}

// walk lists a listing page by page from its start, following the cursor, and answers it whole: every row once.
// A walk longer than maxWalkPages is a cursor that does not advance: it fails there, never hangs.
func walk(t *testing.T, r store.Store, slug string, q store.ReadQuery, page int) []store.ConceptWithReads {
	t.Helper()
	const maxWalkPages = 200
	var (
		all   []store.ConceptWithReads
		after store.ReadCursor
	)
	for range maxWalkPages {
		rows, err := r.ListConceptsByReads(t.Context(), slug, q, after, page)
		require.NoError(t, err)
		all = append(all, rows...)
		if len(rows) < page {
			return all
		}
		after = store.ReadCursorOf(&rows[len(rows)-1], q.Sort)
	}
	require.FailNow(t, "the cursor does not advance: the walk did not end", "after %q", after.Path)
	return nil
}

// laterOf is the later of a row's two stamps; the zero time when it has none.
func laterOf(r store.Reads) time.Time {
	if r.LastShownAt != nil && (r.LastOpenedAt == nil || r.LastShownAt.After(*r.LastOpenedAt)) {
		return *r.LastShownAt
	}
	if r.LastOpenedAt != nil {
		return *r.LastOpenedAt
	}
	return time.Time{}
}

// Reads is the suite of a concept's reads, through the store.
func Reads(t *testing.T, newStore Factory) {
	t.Helper()

	t.Run("a row is made at the first read, grown by the next, and nothing else is written", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		b := seedBundle(t, r, "reads")
		a := seedFull(t, r, b, &conceptSpec{path: "a", typ: typeNote, content: "the body of a"})
		require.NoError(t, r.GrowReads(ctx, nil, weekOfReads, store.Unawaited()))
		require.NoError(t, r.GrowReads(ctx, []store.ReadDelta{{ConceptID: 1 << 40}}, weekOfReads, store.Unawaited()), "a delta of nothing is no write")
		assert.Equal(t, store.Reads{}, readsOf(t, r, a), "no row before the first read")
		head, err := r.AuditHead(ctx)
		require.NoError(t, err)
		assert.Zero(t, head)

		require.NoError(t, r.GrowReads(ctx, []store.ReadDelta{{ConceptID: a, ShownVector: 1, ShownW: 1000}}, weekOfReads, store.Unawaited()))
		first := readsOf(t, r, a)
		assert.Equal(t, int64(1), first.ShownVector)
		assert.Zero(t, first.ShownWord)
		assert.Zero(t, first.Opened)
		require.NotNil(t, first.LastShownAt, "the time of the first show")
		assert.Nil(t, first.LastOpenedAt, "never opened")

		// Two deltas of one concept are summed before the statement; a concept that is not there is left out.
		require.NoError(t, r.GrowReads(ctx, []store.ReadDelta{
			{ConceptID: a, ShownVector: 1, ShownW: 500},
			{ConceptID: a, Opened: 1},
			{ConceptID: 1 << 40, Opened: 3},
		}, weekOfReads, store.Unawaited()))
		second := readsOf(t, r, a)
		assert.Equal(t, int64(2), second.ShownVector)
		assert.Equal(t, int64(1500), second.ShownW)
		assert.Equal(t, int64(1), second.Opened)
		require.NotNil(t, second.LastShownAt)
		require.NotNil(t, second.LastOpenedAt)
		assert.False(t, second.LastShownAt.Before(*first.LastShownAt), "the stamp never goes back")
		head, err = r.AuditHead(ctx)
		require.NoError(t, err)
		assert.Zero(t, head, "the row grows no counter: the change feed never shows it")
	})

	// A type whose concepts are never current knowledge is left out of the default of a listing by reads, whatever
	// status one stands at — memory_list's door: a Task stored at stable is not current knowledge, and the
	// listing's statuses alone let it through. The twin of the Tasks is listed; asked for the not-current, the
	// page names every type as the listing by path does — a deprecated concept and the two Tasks are back.
	t.Run("a Task is left out of the default of a listing by reads, whatever its status", func(t *testing.T) {
		r := newStore(t)
		b := seedBundle(t, r, "tasks")
		specs := []conceptSpec{
			{path: "tasks/open", typ: okf.TaskType, status: okf.TaskOpen},
			{path: "tasks/stable", typ: okf.TaskType, status: okf.StatusStable},
			{path: "notes/twin", typ: typeNote, status: okf.StatusStable},
			{path: "notes/old", typ: typeNote, status: okf.StatusDeprecated},
		}
		for i := range specs {
			seedFull(t, r, b, &specs[i])
		}
		assert.Equal(t, []string{"notes/twin"}, readPathsOf(walk(t, r, "tasks", store.ReadQuery{}, 2)), "the default")
		assert.Equal(t, []string{"notes/old", "notes/twin", "tasks/open", "tasks/stable"}, readPathsOf(walk(t, r, "tasks", store.ReadQuery{IncludeNotCurrent: true}, 2)), "the not-current asked")
	})

	t.Run("two writers growing one concept leave the sum", func(t *testing.T) {
		r := newStore(t)
		b := seedBundle(t, r, "two")
		a := seedFull(t, r, b, &conceptSpec{path: "a", typ: typeNote})
		const writers, rounds = 2, 60
		for range rounds {
			start := make(chan struct{})
			done := make(chan error, writers)
			for range writers {
				go func() {
					<-start
					done <- r.GrowReads(t.Context(), []store.ReadDelta{{ConceptID: a, ShownVector: 1, ShownWord: 2, ShownW: 3000, Opened: 3}}, weekOfReads, store.Unawaited())
				}()
			}
			close(start)
			for range writers {
				require.NoError(t, <-done)
			}
		}
		got := readsOf(t, r, a)
		assert.Equal(t, int64(writers*rounds), got.ShownVector, "the sum of the two writers' deltas")
		assert.Equal(t, int64(2*writers*rounds), got.ShownWord)
		assert.Equal(t, int64(3*writers*rounds), got.Opened)
	})

	t.Run("an edit leaves the row as it stood and a delete takes it", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		b := seedBundle(t, r, "kept")
		// What an import gave: the prune takes back.
		imported := func(path, body string) int64 {
			c := &store.Concept{BundleID: b.ID, Path: path, Type: typeNote, Status: "stable", Content: body, ContentHash: body}
			res, err := r.UpsertConceptIn(ctx, c, b, "import", store.WriteOptions{Imported: true})
			require.NoError(t, err)
			return res.ID
		}
		a, other := imported("a", "the first body"), imported("b", "another body")
		require.NoError(t, r.GrowReads(ctx, []store.ReadDelta{{ConceptID: a, ShownWord: 4, ShownW: 2000}, {ConceptID: other, Opened: 1}}, weekOfReads, store.Unawaited()))
		stood := readsOf(t, r, a)

		// The edit: a changed file is a new version, the row the same.
		edited := imported("a", "the second body")
		require.Equal(t, a, edited)
		stored, err := r.GetConceptOf(ctx, b, "a")
		require.NoError(t, err)
		assert.Equal(t, int(2), stored.Version, "the write stored a version")
		assert.Equal(t, stood, readsOf(t, r, a), "an edit leaves the row as it stood")

		// A concept in the trash answers no reads of its own; the row of the other stands.
		gone, kept, err := r.DeleteConceptsNotIn(ctx, b.ID, []string{"b"}, nil)
		require.NoError(t, err)
		assert.Equal(t, int64(1), gone)
		assert.Zero(t, kept)
		assert.Equal(t, store.Reads{}, readsOf(t, r, a), "a concept in the trash has no reads to show")
		assert.Equal(t, int64(1), readsOf(t, r, other).Opened, "the other's row stands")
	})

	t.Run("the listing orders, filters and pages by every figure", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		b := seedBundle(t, r, "use")
		ids := map[string]int64{}
		for _, p := range []string{"a", "b", "c", "d", "e"} {
			ids[p] = seedFull(t, r, b, &conceptSpec{path: p, typ: typeNote, title: p})
		}
		// a is never read. The rest, each by a statement of its own with a pause between, so that their stamps —
		// kept to a millisecond — are in this order.
		for _, d := range []struct {
			path string
			grow store.ReadDelta
		}{
			{"d", store.ReadDelta{ShownVector: 2, ShownW: 2000}},
			{"b", store.ReadDelta{ShownVector: 1, ShownW: 1000, Opened: 2}},
			{"c", store.ReadDelta{ShownWord: 3, ShownW: 500 + 362 + 289}},
			{"e", store.ReadDelta{Opened: 1}},
		} {
			d.grow.ConceptID = ids[d.path]
			require.NoError(t, r.GrowReads(ctx, []store.ReadDelta{d.grow}, weekOfReads, store.Unawaited()))
			// A slow machine widens the pauses and breaks nothing: the stamps only grow further apart.
			time.Sleep(5 * time.Millisecond)
		}
		all, err := r.ListConceptsByReads(ctx, "use", store.ReadQuery{}, store.ReadCursor{}, 0)
		require.NoError(t, err)
		require.Len(t, all, 5)
		assert.Equal(t, []string{"a", "b", "c", "d", "e"}, readPathsOf(all), "by the path")
		assert.Equal(t, store.Reads{}, all[0].Reads, "a concept never read answers zeros")
		assert.Equal(t, store.Reads{ShownVector: 1, ShownW: 1000, Opened: 2, LastShownAt: all[1].Reads.LastShownAt, LastOpenedAt: all[1].Reads.LastOpenedAt}, all[1].Reads)

		orders := []struct {
			name string
			q    store.ReadQuery
			want []string
		}{
			{"use, the least first", store.ReadQuery{Sort: store.ReadByUse}, []string{"a", "e", "c", "d", "b"}},
			{"use, the most first", store.ReadQuery{Sort: store.ReadByUse, Desc: true}, []string{"b", "d", "c", "e", "a"}},
			{"opened, the most first", store.ReadQuery{Sort: store.ReadByOpened, Desc: true}, []string{"b", "e", "a", "c", "d"}},
			{"shown, the most first", store.ReadQuery{Sort: store.ReadByShown, Desc: true}, []string{"c", "d", "b", "a", "e"}},
			{"use, the most first, unopened", store.ReadQuery{Sort: store.ReadByUse, Desc: true, Unopened: true}, []string{"d", "c", "a"}},
			{"the path, unshown", store.ReadQuery{Unshown: true}, []string{"a", "e"}},
			{"the path, backwards", store.ReadQuery{Desc: true}, []string{"e", "d", "c", "b", "a"}},
		}
		for _, o := range orders {
			t.Run(o.name, func(t *testing.T) {
				whole, err := r.ListConceptsByReads(t.Context(), "use", o.q, store.ReadCursor{}, 0)
				require.NoError(t, err)
				assert.Equal(t, o.want, readPathsOf(whole))
				for _, page := range []int{1, 2, 3} {
					assert.Equal(t, o.want, readPathsOf(walk(t, r, "use", o.q, page)), "paged by %d", page)
				}
			})
		}

		t.Run("by the last read, a concept never read is the oldest", func(t *testing.T) {
			asc, err := r.ListConceptsByReads(t.Context(), "use", store.ReadQuery{Sort: store.ReadByLastRead}, store.ReadCursor{}, 0)
			require.NoError(t, err)
			desc, err := r.ListConceptsByReads(t.Context(), "use", store.ReadQuery{Sort: store.ReadByLastRead, Desc: true}, store.ReadCursor{}, 0)
			require.NoError(t, err)
			assert.Equal(t, "a", readPathsOf(asc)[0], "never read: the first of the oldest first")
			assert.Equal(t, "a", readPathsOf(desc)[4], "and the last of the newest first")
			// The stamps are the server's: the order is read from the rows themselves, never assumed.
			stamped := asc[1:]
			assert.True(t, slices.IsSortedFunc(stamped, func(x, y store.ConceptWithReads) int { return laterOf(x.Reads).Compare(laterOf(y.Reads)) }))
			other := readPathsOf(desc[:4])
			slices.Reverse(other)
			assert.Equal(t, readPathsOf(stamped), other, "the same rows, the other way")
			ways := []struct {
				q    store.ReadQuery
				want []string
			}{{store.ReadQuery{Sort: store.ReadByLastRead}, readPathsOf(asc)}, {store.ReadQuery{Sort: store.ReadByLastRead, Desc: true}, readPathsOf(desc)}}
			for _, w := range ways {
				assert.Equal(t, w.want, readPathsOf(walk(t, r, "use", w.q, 1)), "paged by 1")
				assert.Equal(t, w.want, readPathsOf(walk(t, r, "use", w.q, 2)), "paged by 2")
			}
		})

		t.Run("the reads of a bundle's paths: a row for a path that has one, none for the rest", func(t *testing.T) {
			r := newStore(t)
			ctx := t.Context()
			b := seedBundle(t, r, "paths")
			other := seedBundle(t, r, "paths-other")
			read := seedFull(t, r, b, &conceptSpec{path: "read", typ: typeNote})
			gone := seedFull(t, r, b, &conceptSpec{path: "gone", typ: typeNote})
			theirs := seedFull(t, r, other, &conceptSpec{path: "theirs", typ: typeNote})
			require.NoError(t, r.GrowReads(ctx, []store.ReadDelta{{ConceptID: read, ShownWord: 2, ShownW: 750, Opened: 1}}, weekOfReads, store.Unawaited()))
			require.NoError(t, r.GrowReads(ctx, []store.ReadDelta{{ConceptID: theirs, Opened: 5}}, weekOfReads, store.Unawaited()))
			_, err := r.TrashConcept(ctx, b.ID, "gone", store.WriteOptions{}, store.AuditRow{Actor: actorAnn, Action: store.ActionConceptDelete})
			require.NoError(t, err)
			require.NoError(t, r.GrowReads(ctx, []store.ReadDelta{{ConceptID: gone, Opened: 1}}, weekOfReads, store.Unawaited()))

			empty, err := r.PathReads(ctx, b.ID, nil)
			require.NoError(t, err)
			assert.Empty(t, empty, "no path asked is no row")

			rows, err := r.PathReads(ctx, b.ID, []string{"read", "quiet", "gone", "theirs", "not-there", "read"})
			require.NoError(t, err)
			assert.Len(t, rows, 1, "one path has a row: never read, in the trash, of another bundle and not there answer none")
			assert.Equal(t, readsOf(t, r, read), rows["read"], "the same counts and stamps as by the id")
			assert.Equal(t, int64(2), rows["read"].ShownWord)
			assert.Equal(t, int64(750), rows["read"].ShownW)
			assert.Equal(t, int64(1), rows["read"].Opened)
			require.NotNil(t, rows["read"].LastOpenedAt)

			theirRows, err := r.PathReads(ctx, other.ID, []string{"theirs", "read"})
			require.NoError(t, err)
			assert.Equal(t, []string{"theirs"}, slices.Sorted(maps.Keys(theirRows)), "the bundle's alone: the other bundle's read path is not its")
			assert.Equal(t, int64(5), theirRows["theirs"].Opened)

			// Fifty paths are one call's answer: the rows of all that were read, and no page to follow.
			ids := make([]int64, 0, 50)
			paths := make([]string, 0, 50)
			for i := range 50 {
				paths = append(paths, fmt.Sprintf("many/%02d", i))
				ids = append(ids, seedFull(t, r, b, &conceptSpec{path: paths[i], typ: typeNote}))
			}
			deltas := make([]store.ReadDelta, 0, 50)
			for i, id := range ids {
				if i%2 == 0 {
					deltas = append(deltas, store.ReadDelta{ConceptID: id, ShownVector: 1, ShownW: 1000})
				}
			}
			require.NoError(t, r.GrowReads(ctx, deltas, weekOfReads, store.Unawaited()))
			many, err := r.PathReads(ctx, b.ID, paths)
			require.NoError(t, err)
			assert.Len(t, many, 25, "every other one was read, and the answer is whole")
			for i := range 50 {
				if i%2 == 0 {
					assert.Contains(t, many, paths[i])
				} else {
					assert.NotContains(t, many, paths[i])
				}
			}
		})

		t.Run("under a prefix, the concept of the prefix itself is on whatever page is its own", func(t *testing.T) {
			nested := seedBundle(t, r, "nested")
			seedFull(t, r, nested, &conceptSpec{path: "dir", typ: typeNote})
			in := seedFull(t, r, nested, &conceptSpec{path: "dir/in", typ: typeNote})
			seedFull(t, r, nested, &conceptSpec{path: "other", typ: typeNote})
			require.NoError(t, r.GrowReads(t.Context(), []store.ReadDelta{{ConceptID: in, Opened: 1}}, weekOfReads, store.Unawaited()))
			q := store.ReadQuery{Prefix: "dir", Sort: store.ReadByUse, Desc: true}
			whole, err := r.ListConceptsByReads(t.Context(), "nested", q, store.ReadCursor{}, 0)
			require.NoError(t, err)
			assert.Equal(t, []string{"dir/in", "dir"}, readPathsOf(whole))
			assert.Equal(t, []string{"dir/in", "dir"}, readPathsOf(walk(t, r, "nested", q, 1)), "the never-read one is on the second page")
			assert.Equal(t, []string{"dir", "dir/in"}, readPathsOf(walk(t, r, "nested", store.ReadQuery{Prefix: "dir"}, 1)), "by the path: the prefix's own concept is first")
			assert.Equal(t, []string{"dir/in", "dir"}, readPathsOf(walk(t, r, "nested", store.ReadQuery{Prefix: "dir", Desc: true}, 1)), "the path, backwards")
		})
	})
}
