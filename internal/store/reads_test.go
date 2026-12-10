package store

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/internal/usage"
	"github.com/svetlovtech/capsa/okf"
)

// A concept's figures are absent until its first read (0 and no time in a listing), set with the first read and grown
// by the next. Nothing else is written: no audit row, no counter.
func TestGrowReadsSetsThenGrowsTheFigures(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "reads")
	id := seedFull(t, r, b, &conceptSpec{path: "a", typ: typeNote})

	before := mustUse(t, r, "reads")
	require.Len(t, before, 1)
	assert.Equal(t, Reads{}, before[0].Reads, "absent until the first read")

	require.NoError(t, r.GrowReads(ctx, nil))
	require.NoError(t, r.GrowReads(ctx, []usage.Read{{ConceptID: id, Vector: 2}, {ConceptID: id, Words: 0, Direct: 0}}))
	after := mustUse(t, r, "reads")
	require.Len(t, after, 1)
	first := after[0].Reads.LastAt
	assert.Equal(t, int64(2), after[0].Reads.Vector)
	assert.Equal(t, int64(0), after[0].Reads.Words)
	assert.Equal(t, int64(0), after[0].Reads.Direct)
	require.NotNil(t, after[0].Reads.LastAt, "the time of the first read")

	require.NoError(t, r.GrowReads(ctx, []usage.Read{{ConceptID: id, Vector: 1, Words: 3, Direct: 1}}))
	after = mustUse(t, r, "reads")
	require.Len(t, after, 1)
	assert.Equal(t, int64(3), after[0].Reads.Vector)
	assert.Equal(t, int64(3), after[0].Reads.Words)
	assert.Equal(t, int64(1), after[0].Reads.Direct)
	assert.False(t, after[0].Reads.LastAt.Before(*first))
	assert.Equal(t, int64(0), countNodes(ctx, t, r, helixdb.LabelAudit), "the figures are no audit row")
	head, err := r.AuditHead(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(0), head, "the figures grow no counter: the change feed never shows them")
}

// Two writers growing one concept at once, many times, leave the sum of their reads: a conflicting request is sent
// again whole or not at all. The writers are two requests in flight together, one per goroutine, released as one
// every round by a barrier.
func TestTwoWritersGrowingOneConceptLeaveTheSum(t *testing.T) {
	r := newRepo(t)
	b := seedBundle(t, r, "two")
	id := seedFull(t, r, b, &conceptSpec{path: "a", typ: typeNote})
	const writers, rounds = 2, 60
	before := r.Resends().Writes
	for range rounds {
		start := make(chan struct{})
		done := make(chan error, writers)
		for range writers {
			go func() {
				<-start
				done <- r.GrowReads(t.Context(), []usage.Read{{ConceptID: id, Vector: 1, Words: 2, Direct: 3}})
			}()
		}
		close(start)
		for range writers {
			require.NoError(t, <-done)
		}
	}
	after := mustUse(t, r, "two")
	require.Len(t, after, 1)
	assert.Equal(t, int64(writers*rounds), after[0].Reads.Vector, "the sum of the two writers' reads")
	assert.Equal(t, int64(2*writers*rounds), after[0].Reads.Words)
	assert.Equal(t, int64(3*writers*rounds), after[0].Reads.Direct)
	stats := r.Resends()
	assert.Equal(t, int64(writers*rounds), stats.Writes-before)
	// The resends are read, never assumed: a run that met no conflict is not a failure of the sum.
	t.Logf("concept reads under two writers: writes %d, resends %d, exhausted %d", stats.Writes, stats.Resends, stats.Exhausted)
}

// A concept's write changes its file and leaves its reads as they stood; a delete takes them with the node, and a
// late read of a concept that is gone writes nothing.
func TestAConceptWriteLeavesTheReadsAndADeleteTakesThem(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kept")
	audit := AuditRow{Actor: actorAgent, Action: actionConceptPut, Extra: map[string]any{"op": "replace"}}
	// An import's write: what the prune takes back is what an import gave.
	_, err := r.UpsertConceptIf(ctx, concept(b.ID, "a", "first body"), actorImport, WriteOptions{Chunks: chunks("first"), Audit: &audit, Imported: true})
	require.NoError(t, err)
	_, err = r.UpsertConceptIf(ctx, concept(b.ID, "b", "other body"), actorImport, WriteOptions{Chunks: chunks("other"), Audit: &audit, Imported: true})
	require.NoError(t, err)
	ids := map[string]int64{}
	for _, u := range mustUse(t, r, "kept") {
		ids[u.Path] = useID(t, r, "kept", u.Path)
	}
	require.NoError(t, r.GrowReads(ctx, []usage.Read{{ConceptID: ids["a"], Vector: 4}, {ConceptID: ids["b"], Direct: 1}}))
	stood := mustUse(t, r, "kept")[0].Reads

	// The write: a changed file is a new version, the figures the same.
	changed, err := r.UpsertConceptIf(ctx, concept(b.ID, "a", "second body"), actorImport, WriteOptions{Chunks: chunks("second"), Audit: &audit, Imported: true})
	require.NoError(t, err)
	assert.True(t, changed.Changed)
	stored, err := r.GetConceptOf(ctx, b, "a")
	require.NoError(t, err)
	assert.Equal(t, concept(b.ID, "a", "second body").Content, stored.Content, "the file is the write's alone: an export carries no figure")
	after := mustUse(t, r, "kept")
	require.Len(t, after, 2)
	assert.Equal(t, stood, after[0].Reads, "an edit leaves the figures as they stood")

	// The delete takes them with the node; a late read of the concept writes nothing.
	_, _, err = r.DeleteConceptsNotIn(ctx, b.ID, []string{"b"}, &audit)
	require.NoError(t, err)
	require.NoError(t, r.GrowReads(ctx, []usage.Read{{ConceptID: ids["a"], Vector: 7}}))
	after = mustUse(t, r, "kept")
	require.Len(t, after, 1)
	assert.Equal(t, "b", after[0].Path)
	assert.Equal(t, int64(0), after[0].Reads.Vector)
	assert.Equal(t, int64(1), after[0].Reads.Direct)
	assert.Equal(t, int64(1), countNodes(ctx, t, r, helixdb.LabelConcept))
}

// A listing by use is ordered by the figure asked, the query's way, the ties by path; its two filters keep the never
// answered and the answered-never-opened; a deprecated concept is listed only on request.
func TestListConceptsByUseOrdersAndFilters(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "use")
	id := map[string]int64{}
	for _, p := range []string{"a", "b", "c", "d", "e", "f"} {
		id[p] = seedFull(t, r, b, &conceptSpec{path: p, typ: typeNote})
	}
	seedFull(t, r, b, &conceptSpec{path: "g", typ: typeNote, status: okf.StatusDeprecated})
	require.NoError(t, r.GrowReads(ctx, []usage.Read{
		{ConceptID: id["a"], Vector: 5}, {ConceptID: id["b"], Words: 3}, {ConceptID: id["c"], Vector: 1, Direct: 2},
		{ConceptID: id["e"], Direct: 4}, {ConceptID: id["f"], Words: 1},
	}))
	for _, tc := range []struct {
		name string
		q    UseQuery
		want string
	}{
		{"the most answered first", UseQuery{Sort: UseByReads, Desc: true}, "a b c f d e"},
		{"the least answered first", UseQuery{Sort: UseByReads}, "d e c f b a"},
		{"the most opened first", UseQuery{Sort: UseByOpened, Desc: true}, "e c a b d f"},
		{"the never answered", UseQuery{Sort: UseByReads, Desc: true, Unread: true}, "d"},
		{"the answered and never opened", UseQuery{Sort: UseByReads, Desc: true, Unopened: true}, "a b f"},
		{"under a prefix", UseQuery{Sort: UseByReads, Desc: true, Prefix: "c"}, "c"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := r.ListConceptsByUse(ctx, "use", tc.q)
			require.NoError(t, err)
			assert.Equal(t, tc.want, usePaths(got))
		})
	}
	got, err := r.ListConceptsByUse(ctx, "use", UseQuery{Sort: UseByReads, Desc: true, IncludeNotCurrent: true})
	require.NoError(t, err)
	assert.Equal(t, "a b c f d e g", usePaths(got), "a deprecated concept is listed only on request")
	assert.Equal(t, int64(5), got[0].Reads.Vector)
	require.NotNil(t, got[0].Reads.LastAt, "the time of the first read travels with the figures")
}

// The page in path order carries each row's reads, cut to the limit, with the cursor of the last row.
func TestListConceptUsePageCarriesTheReads(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "page")
	id := make([]int64, 7)
	for i := range id {
		id[i] = seedFull(t, r, b, &conceptSpec{path: fmt.Sprintf("p%d", i), typ: typeNote})
	}
	require.NoError(t, r.GrowReads(ctx, []usage.Read{{ConceptID: id[3], Words: 9}}))
	page, err := r.ListConceptUsePage(ctx, "page", "", "", 3, false)
	require.NoError(t, err)
	require.Len(t, page, 3)
	assert.Equal(t, []int64{0, 0, 0}, []int64{page[0].Reads.Words, page[1].Reads.Words, page[2].Reads.Words})
	page, err = r.ListConceptUsePage(ctx, "page", "", "p2", 3, false)
	require.NoError(t, err)
	require.Len(t, page, 3)
	assert.Equal(t, int64(9), page[0].Reads.Words)
	assert.Equal(t, "p3", page[0].Path)
}

// The counts are over the concepts a search answers by default: the never answered and never opened, and the answered
// and never opened. A deprecated concept is in neither.
func TestReadCountsCountsTheUnreadAndTheUnopened(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "counts")
	id := map[string]int64{}
	for _, p := range []string{"a", "b", "c", "d"} {
		id[p] = seedFull(t, r, b, &conceptSpec{path: p, typ: typeNote})
	}
	seedFull(t, r, b, &conceptSpec{path: "g", typ: typeNote, status: okf.StatusDeprecated})
	require.NoError(t, r.GrowReads(ctx, []usage.Read{{ConceptID: id["b"], Words: 3}, {ConceptID: id["c"], Direct: 1}}))
	never, unopened, err := r.ReadCounts(ctx, "counts")
	require.NoError(t, err)
	assert.Equal(t, int64(2), never, "a and d were never answered")
	assert.Equal(t, int64(1), unopened, "b alone was answered and never opened")
}

// The counts read page after page to the bundle's end: the cursor of the walk is the path a page carries, so a
// concept of its last page is counted as one of its first. The ask is bounded on purpose: a page read again and
// again — one without the path was — ends here in an error, not in a walk that never ends.
func TestReadCountsReadPastOnePage(t *testing.T) {
	r := newRepo(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	b := seedBundle(t, r, "many")
	seedBundle(t, r, "zz")
	n := 2*listingPage + 3
	seedMany(t, r, b, n, func(i int) string { return fmt.Sprintf("p/%04d", i) })
	answered := useID(t, r, "many", "p/0700")
	opened := useID(t, r, "many", fmt.Sprintf("p/%04d", n-1))
	require.NoError(t, r.GrowReads(ctx, []usage.Read{
		{ConceptID: answered, Words: 2}, {ConceptID: opened, Vector: 1, Direct: 1},
	}))
	never, unopened, err := r.ReadCounts(ctx, "many")
	require.NoError(t, err)
	assert.Equal(t, int64(n-2), never, "every concept but the two read was never answered")
	assert.Equal(t, int64(1), unopened, "one was answered and never opened")
}

// mustUse is the bundle's concepts with their reads, in path order.
func mustUse(t *testing.T, r *Repo, slug string) []ConceptUse {
	t.Helper()
	out, err := r.ListConceptUsePage(t.Context(), slug, "", "", 0, true)
	require.NoError(t, err)
	return out
}

// mustID is the node's id, read by the store's own lookup.
func useID(t *testing.T, r *Repo, slug, path string) int64 {
	t.Helper()
	c, err := r.GetConceptOf(t.Context(), &Bundle{Slug: slug}, path)
	require.NoError(t, err)
	return c.ID
}

func usePaths(rows []ConceptUse) string {
	paths := make([]string, len(rows))
	for i := range rows {
		paths[i] = rows[i].Path
	}
	return strings.Join(paths, " ")
}

// refusing is a transport that refuses every request of those it carries from the one at `at`, counted from one,
// until `at` is nought again.
type refusing struct {
	http.RoundTripper
	n  int
	at int
}

func (f *refusing) RoundTrip(req *http.Request) (*http.Response, error) {
	f.n++
	if f.at > 0 && f.n >= f.at {
		return nil, errors.New("refused by the test")
	}
	return f.RoundTripper.RoundTrip(req)
}

// A walk of two requests refused on its second leaves the first's figures grown and names the reads no request
// grew. Sent again, the first request's figures are not counted twice.
func TestARefusedLaterRequestNamesTheReadsItLeft(t *testing.T) {
	base := testdb.New(t)
	r := New(base)
	ctx := t.Context()
	b := seedBundle(t, r, "left")
	id := seedFull(t, r, b, &conceptSpec{path: "a", typ: typeNote})
	// A second repository on the same server, through a transport that refuses the request it is told.
	f := &refusing{RoundTripper: http.DefaultTransport}
	client, err := helixdb.New(base.URL(), helixdb.WithHTTPClient(&http.Client{Transport: f}))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	r2 := New(client)

	// One read, then reads of concepts that are not there — left alone, each still one of a request: the second
	// request carries the last.
	reads := make([]usage.Read, 0, 1+readsChunk)
	reads = append(reads, usage.Read{ConceptID: id, Vector: 1})
	for i := range readsChunk {
		reads = append(reads, usage.Read{ConceptID: 1_000_000 + int64(i), Direct: 1})
	}
	f.at = f.n + 2
	err = r2.GrowReads(ctx, reads)
	require.Error(t, err)
	var u *usage.UnwrittenError
	require.ErrorAs(t, err, &u)
	assert.Equal(t, reads[readsChunk:], u.Reads, "the reads no request grew")
	after := mustUse(t, r, "left")
	require.Len(t, after, 1)
	assert.Equal(t, int64(1), after[0].Reads.Vector, "the first request's figure stands")

	f.at = 0
	require.NoError(t, r2.GrowReads(ctx, u.Reads))
	after = mustUse(t, r, "left")
	require.Len(t, after, 1)
	assert.Equal(t, int64(1), after[0].Reads.Vector, "sent again, the first request's is not counted twice")
}

// A read of nothing — no concept, no figure — grows nothing and sends no request: an empty one the server refuses.
func TestAReadOfNothingSendsNothing(t *testing.T) {
	r := newRepo(t)
	seedBundle(t, r, "nothing")
	before := r.Resends().Writes
	require.NoError(t, r.GrowReads(t.Context(), []usage.Read{{}, {ConceptID: 1_000_000}, {ConceptID: -1, Vector: 1}}))
	assert.Equal(t, before, r.Resends().Writes, "no request")
}
