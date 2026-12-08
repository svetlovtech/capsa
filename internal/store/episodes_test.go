package store

import (
	"fmt"
	"math"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/okf"
)

func insertEpisode(t *testing.T, r *Repo, bundleID, content string) int64 {
	t.Helper()
	id, err := r.InsertEpisode(t.Context(), bundleID, content, actorAgent, nil)
	require.NoError(t, err)
	return id
}

// episodeState is what the node holds: its outcome, whether it is still
// pending, whether it has a vector.
func episodeState(t *testing.T, r *Repo, id int64) (outcome string, pending, vector bool) {
	t.Helper()
	row, found, err := r.One(t.Context(), helixdb.LabelEpisode, auditSeqProp, id, "outcome", chunkPendingProp, "embedded", "embedding")
	require.NoError(t, err)
	require.True(t, found, "episode %d", id)
	require.NoError(t, row.Err())
	return row.Str("outcome"), row.Bool(chunkPendingProp), row.Has("embedding")
}

// seedConceptNode stores a Concept node of the bundle — the target of a
// CITES edge — and gives its `$id`. The concept's write is the concepts
// family's; this is a test's stand-in.
func seedConceptNode(t *testing.T, r *Repo, b *Bundle, path string) int64 {
	t.Helper()
	w := newWrite("seed_concept")
	w.Bind("c", helix.G().AddN(helixdb.LabelConcept, helix.Props{
		helix.Prop(conceptKeyProp, w.Str("_key", b.Slug+"/"+path)), helix.Prop("bundle", w.Str("_bundle", b.Slug)),
		helix.Prop("bundle_id", w.Str("_bundle_id", b.ID)), helix.Prop("path", w.Str("_path", path)),
		helix.Prop("type", helix.ExprVal(typeNote)), helix.Prop("status", helix.ExprVal(okf.StatusStable)),
		helix.Prop(extraVersion, helix.ExprVal(int64(1))),
	}))
	id, ok := mustSend(t, r, w).ID("c")
	require.True(t, ok)
	return id
}

// cite links an episode to a concept by a CITES edge, the way a concept's
// write does — including a link that must never be read back: one to a
// concept of another bundle.
func cite(t *testing.T, r *Repo, episode, concept int64) {
	t.Helper()
	w := newWrite("cite")
	w.Lookup("e", helixdb.LabelEpisode, auditSeqProp, w.I64("_seq", episode))
	w.Bind("c", ByID(w.I64s("_ids", []int64{concept})))
	w.Edge("l", "e", "e", helixdb.EdgeCites, "c", nil)
	ans := mustSend(t, r, w)
	require.True(t, ans.Has("l"), "the edge was written")
}

func idsOf(episodes []QueueEpisode) []int64 {
	out := make([]int64, 0, len(episodes))
	for i := range episodes {
		out = append(out, episodes[i].ID)
	}
	return out
}

// The queue from end to end at the repository: an episode waits without a
// vector, gets one, has neighbours, is cited, and leaves the queue with its
// outcome and no vector — once.
func TestEpisodeQueue(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	one := insertEpisode(t, r, b.ID, "Прямой SSH запрещён, всё через ansible")
	two := insertEpisode(t, r, b.ID, "Деплой идёт через ansible на contobo-main")
	three := insertEpisode(t, r, b.ID, "Аренда квартир, порт 8110")

	queue, err := r.ListEpisodeQueue(ctx, b.ID, 0, 10)
	require.NoError(t, err)
	require.Len(t, queue, 3)
	assert.Equal(t, []int64{1, 2, 3}, idsOf(queue), "the episode counter numbers them from 1, the oldest first")
	assert.Equal(t, one, queue[0].ID)
	assert.Equal(t, "Прямой SSH запрещён, всё через ansible", queue[0].Content)
	assert.Equal(t, actorAgent, queue[0].Actor)
	assert.Equal(t, b.ID, queue[0].BundleID)
	assert.Nil(t, queue[0].Vector, "no vector yet")
	assert.False(t, queue[0].HappenedAt.IsZero())
	n, oldest, err := r.CountEpisodeQueue(ctx, b.ID)
	require.NoError(t, err)
	assert.Equal(t, 3, n)
	assert.Equal(t, queue[0].HappenedAt, oldest, "the oldest waiting episode is the first in the queue")
	waiting, err := r.CountWaitingEpisodes(ctx)
	require.NoError(t, err)
	assert.Equal(t, 3, waiting, "over every bundle: the console's figure")
	rest, err := r.ListEpisodeQueue(ctx, b.ID, queue[1].ID, 10)
	require.NoError(t, err)
	assert.Equal(t, []int64{three}, idsOf(rest), "the cursor resumes after the last id")
	past, err := r.ListEpisodeQueue(ctx, b.ID, three, 10)
	require.NoError(t, err)
	assert.Empty(t, past, "past the end: an empty page, not an error")
	log, err := r.ListEpisodes(ctx, b.ID, 10)
	require.NoError(t, err)
	require.Len(t, log, 3)
	assert.Equal(t, three, log[0].ID, "the log's newest first, waiting or not")
	assert.Equal(t, "Аренда квартир, порт 8110", log[0].Content)

	// Every vector is checked before anything is written.
	err = r.SetEpisodeEmbeddings(ctx, []int64{one, two}, "fake-a", [][]float32{unit(0)})
	require.Error(t, err, "an id per vector")
	bad := unit(0)
	bad[5] = float32(math.NaN())
	err = r.SetEpisodeEmbeddings(ctx, []int64{one, two}, "fake-a", [][]float32{unit(0), bad})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unusable vector")
	err = r.SetEpisodeEmbeddings(ctx, []int64{one}, "", [][]float32{unit(0)})
	require.Error(t, err, "a vector is stored with its model")
	_, _, hasVector := episodeState(t, r, one)
	assert.False(t, hasVector, "nothing was written")
	require.NoError(t, r.SetEpisodeEmbeddings(ctx, []int64{one, two, three}, "fake-a", [][]float32{unit(0), unit(0), unit(1)}))
	queue, err = r.ListEpisodeQueue(ctx, b.ID, 0, 10)
	require.NoError(t, err)
	require.Len(t, queue[0].Vector, VectorDim)
	assert.InDelta(t, 1, queue[0].Vector[0], 1e-6, "the vector reads back as numbers")
	assert.Equal(t, "fake-a", queue[0].Model)
	unembedded, err := r.ListUnembeddedEpisodes(ctx, b.ID, "fake-a", 10)
	require.NoError(t, err)
	assert.Empty(t, unembedded, "nothing waits for this model")
	unembedded, err = r.ListUnembeddedEpisodes(ctx, "", "fake-a", 10)
	require.NoError(t, err)
	assert.Empty(t, unembedded)
	unembedded, err = r.ListUnembeddedEpisodes(ctx, b.ID, "fake-b", 10)
	require.NoError(t, err)
	assert.Len(t, unembedded, 3, "another model's vectors are pending again: the whole queue, after a switch")
	for _, e := range unembedded {
		assert.Equal(t, "fake-a", e.Model)
	}

	// Neighbours: the two ansible notes are each other's nearest; the rent
	// note is orthogonal to both, and ties break by id.
	refs, err := r.EpisodeNeighbors(ctx, b.ID, []int64{one, three}, 2)
	require.NoError(t, err)
	assert.Equal(t, []EpisodeRef{{ID: two, Score: 1}, {ID: three, Score: 0}}, refs[one])
	assert.Equal(t, []EpisodeRef{{ID: one, Score: 0}, {ID: two, Score: 0}}, refs[three])
	refs, err = r.EpisodeNeighbors(ctx, b.ID, nil, 2)
	require.NoError(t, err)
	assert.Empty(t, refs)
	refs, err = r.EpisodeNeighbors(ctx, b.ID, []int64{one}, 1)
	require.NoError(t, err)
	assert.Equal(t, []EpisodeRef{{ID: two, Score: 1}}, refs[one], "k is kept: the asked episode's own hit is dropped first")

	// The guard: a late answer of the same model changes nothing; another
	// model's vector is made again.
	require.NoError(t, r.SetEpisodeEmbeddings(ctx, []int64{one}, "fake-a", [][]float32{unit(5)}))
	row, found, err := r.One(ctx, helixdb.LabelEpisode, auditSeqProp, one, "embedding")
	require.NoError(t, err)
	require.True(t, found)
	kept := row.Vec("embedding")
	require.Len(t, kept, VectorDim)
	assert.InDelta(t, 1, kept[0], 1e-6, "its vector is kept")
	assert.Zero(t, kept[5], "the late answer of the same model changed nothing")
	four := insertEpisode(t, r, b.ID, "Четвёртая заметка")
	require.NoError(t, r.SetEpisodeEmbeddings(ctx, []int64{four}, "fake-b", [][]float32{unit(0)}))
	require.NoError(t, r.SetEpisodeEmbeddings(ctx, []int64{four}, "fake-a", [][]float32{unit(1)}))
	queue, err = r.ListEpisodeQueue(ctx, b.ID, three, 10)
	require.NoError(t, err)
	require.Len(t, queue, 1)
	assert.Equal(t, "fake-a", queue[0].Model, "made again by the model asked for")
	assert.InDelta(t, 1, queue[0].Vector[1], 1e-6)
	refs, err = r.EpisodeNeighbors(ctx, b.ID, []int64{four}, 2)
	require.NoError(t, err)
	assert.Equal(t, []EpisodeRef{{ID: three, Score: 1}, {ID: one, Score: 0}}, refs[four], "the fourth, along axis 1: the rent note, then a tie broken by id")
	// A vector another model made is no direction to compare by: a fifth
	// note along axis 0, by model B, is nobody's sibling — and an episode
	// without a vector gets no entry.
	five := insertEpisode(t, r, b.ID, "Пятая заметка")
	require.NoError(t, r.SetEpisodeEmbeddings(ctx, []int64{five}, "fake-b", [][]float32{unit(0)}))
	six := insertEpisode(t, r, b.ID, "Шестая заметка")
	refs, err = r.EpisodeNeighbors(ctx, b.ID, []int64{one, five, six, 1 << 40}, 3)
	require.NoError(t, err)
	assert.Equal(t, []EpisodeRef{{ID: two, Score: 1}, {ID: three, Score: 0}, {ID: four, Score: 0}}, refs[one], "the other model's is not a candidate")
	assert.Empty(t, refs[five])
	assert.NotContains(t, refs, six, "no vector: no entry")
	assert.NotContains(t, refs, int64(1<<40), "an unknown id: no entry")

	// Citations: a concept cites two episodes; a concept of another bundle
	// is never named, whatever edge points at it.
	c := seedConceptNode(t, r, b, pathOpsDeploy)
	cFirst := seedConceptNode(t, r, b, "a/first")
	other := seedBundle(t, r, slugOps)
	foreign := insertEpisode(t, r, other.ID, "another bundle's episode")
	cForeign := seedConceptNode(t, r, other, "x")
	cite(t, r, one, c)
	cite(t, r, three, c)
	cite(t, r, three, cFirst)
	cite(t, r, one, cForeign)
	paths, err := r.CitedBy(ctx, b.ID, []int64{one, two, three, foreign})
	require.NoError(t, err)
	assert.Equal(t, map[int64][]string{one: {pathOpsDeploy}, three: {"a/first", pathOpsDeploy}}, paths, "in path order; nobody else's")
	paths, err = r.CitedBy(ctx, b.ID, nil)
	require.NoError(t, err)
	assert.Empty(t, paths)
	mine, err := r.EpisodeIDsOfBundle(ctx, b.ID, []int64{three, one, foreign, 1 << 40})
	require.NoError(t, err)
	assert.Equal(t, []int64{one, three}, mine, "in id order; another bundle's and an unknown one are not")
	none, err := r.EpisodeIDsOfBundle(ctx, b.ID, nil)
	require.NoError(t, err)
	assert.Nil(t, none)
	states, _, err := r.ListEpisodeStates(ctx, b.ID, EpisodeFilter{}, 10)
	require.NoError(t, err)
	require.Len(t, states, 6)
	assert.Equal(t, six, states[0].ID, "newest first")
	byID := map[int64]EpisodeState{}
	for _, s := range states {
		byID[s.ID] = s
	}
	assert.Equal(t, []string{"a/first", pathOpsDeploy}, byID[three].CitedBy)
	assert.Equal(t, []string{pathOpsDeploy}, byID[one].CitedBy)
	assert.Equal(t, []string{}, byID[two].CitedBy, "an empty list, never nil")
	assert.Nil(t, byID[three].ConsolidatedAt)
	assert.Empty(t, byID[three].Outcome, "waiting")
	assert.Equal(t, "Аренда квартир, порт 8110", byID[three].Content)
	states, _, err = r.ListEpisodeStates(ctx, b.ID, EpisodeFilter{}, 2)
	require.NoError(t, err)
	require.Len(t, states, 2)
	assert.Equal(t, []int64{six, five}, []int64{states[0].ID, states[1].ID})

	// The mark: once, with the outcome and no vector; the row names the
	// episodes, the outcome and the paths the service hands in.
	marked, already, err := r.MarkEpisodesConsolidated(ctx, b.ID, []int64{two, one, two}, "applied",
		[]string{pathOpsDeploy}, "",
		&AuditRow{Actor: actorAgent, Action: actionEpisodeConsolidate, Extra: map[string]any{"paths": []string{pathOpsDeploy}}})
	require.NoError(t, err)
	assert.Equal(t, []int64{one, two}, marked, "in id order, each once")
	assert.Empty(t, already)
	outcome, pending, hasVector := episodeState(t, r, one)
	assert.Equal(t, "applied", outcome)
	assert.False(t, pending)
	assert.False(t, hasVector, "the backlog vector was temporary")
	audit, err := r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	require.Len(t, audit, 1)
	assert.Equal(t, actionEpisodeConsolidate, audit[0].Action)
	assert.Equal(t, actorAgent, audit[0].Actor)
	assert.JSONEq(t, `{"episodes": [1, 2], "outcome": "applied", "paths": ["ops/deploy"]}`, string(audit[0].Detail),
		"identifiers only")
	marked, already, err = r.MarkEpisodesConsolidated(ctx, b.ID, []int64{one, two}, "applied", nil, "", nil)
	require.NoError(t, err)
	assert.Empty(t, marked)
	assert.Equal(t, []int64{one, two}, already, "idempotent: a retried mark is safe")
	audit, err = r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	assert.Len(t, audit, 1, "a mark that marks nothing writes no row")

	// A foreign id refuses the call and nothing is marked.
	marked, _, err = r.MarkEpisodesConsolidated(ctx, b.ID, []int64{three, foreign}, "noop", nil, "", nil)
	require.ErrorIs(t, err, ErrNotFound)
	assert.Empty(t, marked)
	_, pending, _ = episodeState(t, r, three)
	assert.True(t, pending, "the whole call went back")
	_, pending, _ = episodeState(t, r, foreign)
	assert.True(t, pending)
	_, _, err = r.MarkEpisodesConsolidated(ctx, b.ID, []int64{1 << 40}, "noop", nil, "", nil)
	require.ErrorIs(t, err, ErrNotFound)
	_, _, err = r.MarkEpisodesConsolidated(ctx, b.ID, nil, "noop", nil, "", nil)
	require.Error(t, err)

	// The marked episodes left the queue and are nobody's sibling any more.
	queue, err = r.ListEpisodeQueue(ctx, b.ID, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, []int64{three, four, five, six}, idsOf(queue))
	n, _, err = r.CountEpisodeQueue(ctx, b.ID)
	require.NoError(t, err)
	assert.Equal(t, 4, n)
	refs, err = r.EpisodeNeighbors(ctx, b.ID, []int64{three}, 2)
	require.NoError(t, err)
	assert.Equal(t, []EpisodeRef{{ID: four, Score: 1}}, refs[three], "a consolidated one is no sibling, and another model's vector is no candidate")

	// A mark with an audit row on an unknown bundle writes nothing.
	_, _, err = r.MarkEpisodesConsolidated(ctx, "00000000-0000-0000-0000-000000000000", []int64{three}, "noop", nil, "",
		&AuditRow{Actor: actorAgent, Action: actionEpisodeConsolidate})
	require.Error(t, err)
	_, pending, _ = episodeState(t, r, three)
	assert.True(t, pending)
	_, err = r.InsertEpisode(ctx, "00000000-0000-0000-0000-000000000000", "no bundle", "agent-1", nil)
	assert.ErrorIs(t, err, ErrNotFound, "an unknown bundle refuses the episode")
}

// The ids come from the episode counter: from 1, distinct, without a gap,
// whatever the writers — eight here, each with its own requests — and each
// episode's audit row is written with it.
func TestEpisodeIdsAreTheCounters(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	const writers, each = 8, 5
	start := make(chan struct{})
	results := make(chan int64, writers*each)
	failures := make(chan error, writers*each)
	var wg sync.WaitGroup
	for range writers {
		wg.Go(func() {
			<-start
			for i := range each {
				id, err := r.InsertEpisode(ctx, b.ID, fmt.Sprintf("note %d", i), actorAgent, &AuditRow{Actor: actorAgent, Action: "episode.remember"})
				if err != nil {
					failures <- err
					return
				}
				results <- id
			}
		})
	}
	close(start)
	wg.Wait()
	close(results)
	close(failures)
	for err := range failures {
		require.NoError(t, err)
	}
	ids := make([]int64, 0, writers*each)
	for id := range results {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	want := make([]int64, 0, writers*each)
	for i := 1; i <= writers*each; i++ {
		want = append(want, int64(i))
	}
	assert.Equal(t, want, ids, "1..40, each once: the counter is read and grown inside the request")
	audit, err := r.RecentAudit(ctx, 100)
	require.NoError(t, err)
	assert.Len(t, audit, writers*each, "an episode and its row commit together")
	head, err := r.AuditHead(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(writers*each), head)
	n, _, err := r.CountEpisodeQueue(ctx, b.ID)
	require.NoError(t, err)
	assert.Equal(t, writers*each, n)
	assert.Equal(t, int64(writers*each), countNodes(ctx, t, r, helixdb.LabelEpisode))
	assert.Equal(t, int64(writers*each), countEdges(ctx, t, r, helixdb.EdgeHasEpisode), "each hangs under its bundle")
}

// A model switch makes the whole queue pending again:
// the vectors of the model the store was last indexed with — the marker of
// the adoption names it — are found through the index, the others by a walk
// over the waiting ones; those with no vector come first; a marked episode
// is in neither list.
func TestEpisodeUnembeddedAfterAModelSwitch(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	all := make([]int64, 0, 5)
	for i := range 5 {
		all = append(all, insertEpisode(t, r, b.ID, fmt.Sprintf("note %d", i)))
	}
	vecs := make([][]float32, len(all))
	for i := range vecs {
		vecs[i] = unit(i % 3)
	}
	require.NoError(t, r.SetEpisodeEmbeddings(ctx, all, "model-a", vecs))
	unembedded, err := r.ListUnembeddedEpisodes(ctx, b.ID, "model-a", 10)
	require.NoError(t, err)
	assert.Empty(t, unembedded, "the steady state: nothing waits for its own model")

	// The switch before any adoption — no marker is there: the walk finds them.
	unembedded, err = r.ListUnembeddedEpisodes(ctx, b.ID, "model-b", 2)
	require.NoError(t, err)
	assert.Equal(t, all[:2], idsOf(unembedded), "in id order, as many as asked")
	assert.Equal(t, "model-a", unembedded[0].Model)
	assert.Len(t, unembedded[0].Vector, VectorDim)

	// The installation adopted model-a before the switch — a chunk page with
	// it writes the marker of the adoption — and not model-b yet: the marker
	// still names model-a, the model the store was last indexed with, and the
	// stale episodes come back through the index.
	_, err = r.ListPendingChunksAfter(ctx, 1, "model-a", ChunkKey{})
	require.NoError(t, err)
	unembedded, err = r.ListUnembeddedEpisodes(ctx, b.ID, "model-b", 10)
	require.NoError(t, err)
	assert.Equal(t, all, idsOf(unembedded))
	// The chunk page after the switch adopts model-b: the marker names the
	// model it replaced — the same page, through the index.
	_, err = r.ListPendingChunksAfter(ctx, 1, "model-b", ChunkKey{})
	require.NoError(t, err)
	unembedded, err = r.ListUnembeddedEpisodes(ctx, b.ID, "model-b", 10)
	require.NoError(t, err)
	assert.Equal(t, all, idsOf(unembedded))
	unembedded, err = r.ListUnembeddedEpisodes(ctx, "", "model-b", 10)
	require.NoError(t, err)
	assert.Equal(t, all, idsOf(unembedded), "every bundle")

	// Two are made again: the next pass has the other three — and a new
	// note, with no vector, comes first.
	require.NoError(t, r.SetEpisodeEmbeddings(ctx, all[:2], "model-b", [][]float32{unit(0), unit(1)}))
	six := insertEpisode(t, r, b.ID, "a new note")
	unembedded, err = r.ListUnembeddedEpisodes(ctx, b.ID, "model-b", 10)
	require.NoError(t, err)
	assert.Equal(t, []int64{six, 3, 4, 5}, idsOf(unembedded), "those without a vector, then the other model's")
	unembedded, err = r.ListUnembeddedEpisodes(ctx, b.ID, "model-b", 1)
	require.NoError(t, err)
	assert.Equal(t, []int64{six}, idsOf(unembedded), "a full page of the first kind does not look at the second")

	// For the first model, the two that were made again are the stale ones.
	unembedded, err = r.ListUnembeddedEpisodes(ctx, b.ID, "model-a", 10)
	require.NoError(t, err)
	assert.Equal(t, []int64{six, 1, 2}, idsOf(unembedded))

	// A third model's vector beside Meta's: Meta names fewer than there
	// are, and the walk finds the rest.
	seven := insertEpisode(t, r, b.ID, "a seventh note")
	require.NoError(t, r.SetEpisodeEmbeddings(ctx, []int64{seven}, "model-c", [][]float32{unit(2)}))
	unembedded, err = r.ListUnembeddedEpisodes(ctx, b.ID, "model-b", 10)
	require.NoError(t, err)
	assert.Equal(t, []int64{six, 3, 4, 5, 7}, idsOf(unembedded), "Meta's model first, then the third one's")

	// A marked episode is in neither list.
	_, _, err = r.MarkEpisodesConsolidated(ctx, b.ID, []int64{3}, "noop", nil, "", nil)
	require.NoError(t, err)
	unembedded, err = r.ListUnembeddedEpisodes(ctx, b.ID, "model-b", 10)
	require.NoError(t, err)
	assert.Equal(t, []int64{six, 4, 5, 7}, idsOf(unembedded))
}

// A hundred asked episodes — an inbox page — are searched in one request,
// each with its own vector as the query.
func TestEpisodeNeighborsOfAPage(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	ids := make([]int64, 0, 100)
	vecs := make([][]float32, 0, 100)
	for i := range 100 {
		ids = append(ids, insertEpisode(t, r, b.ID, fmt.Sprintf("note %d", i)))
		vecs = append(vecs, unit(i%8))
	}
	require.NoError(t, r.SetEpisodeEmbeddings(ctx, ids, "m", vecs))
	refs, err := r.EpisodeNeighbors(ctx, b.ID, ids, 2)
	require.NoError(t, err)
	assert.Len(t, refs, 100, "every asked episode has its entry")
	seen := map[int64]bool{}
	for _, id := range ids {
		require.Len(t, refs[id], 2, "episode %d", id)
		assert.NotContains(t, refs[id], EpisodeRef{ID: id}, "never itself")
		for _, ref := range refs[id] {
			seen[ref.ID] = true
			// A sibling shares its axis: the cosine is 1, or 0 for another one.
			assert.Contains(t, []float32{0, 1}, ref.Score)
		}
	}
	for id := range seen {
		assert.Contains(t, ids, id, "a neighbour is one of the page's episodes")
	}
}

// Eight marks of the same three episodes at once: exactly one marks them,
// the rest report them as already consolidated, and one audit row is
// written — the lane holds only while every id it names still waits.
func TestEpisodeMarkUnderConcurrentMarks(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	ids := make([]int64, 0, 3)
	for i := range 3 {
		ids = append(ids, insertEpisode(t, r, b.ID, fmt.Sprintf("note %d", i)))
	}
	type outcome struct {
		marked, already []int64
		err             error
	}
	const writers = 8
	start := make(chan struct{})
	results := make(chan outcome, writers)
	var wg sync.WaitGroup
	for range writers {
		wg.Go(func() {
			<-start
			marked, already, err := r.MarkEpisodesConsolidated(ctx, b.ID, ids, "noop", nil, "", &AuditRow{Actor: actorAgent, Action: actionEpisodeConsolidate})
			results <- outcome{marked, already, err}
		})
	}
	close(start)
	wg.Wait()
	close(results)
	markedBy := 0
	for o := range results {
		require.NoError(t, o.err)
		switch {
		case len(o.marked) > 0:
			markedBy++
			assert.Equal(t, ids, o.marked)
			assert.Empty(t, o.already)
		default:
			assert.Empty(t, o.marked)
			assert.Equal(t, ids, o.already, "the others see them consolidated already")
		}
	}
	assert.Equal(t, 1, markedBy, "exactly one writer marked them")
	audit, err := r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	require.Len(t, audit, 1, "one row: the lane refused the rest")
	assert.Equal(t, actionEpisodeConsolidate, audit[0].Action)
	n, _, err := r.CountEpisodeQueue(ctx, b.ID)
	require.NoError(t, err)
	assert.Zero(t, n)
}

// Every method against a server that is down answers an error.
func TestEpisodeMethodsAgainstADownServer(t *testing.T) {
	c, err := helixdb.New("http://127.0.0.1:1")
	require.NoError(t, err)
	r := New(c)
	ctx := t.Context()
	audit := &AuditRow{Actor: actorAgent, Action: actionEpisodeConsolidate}
	for name, call := range map[string]func() error{
		"InsertEpisode":          func() error { _, err := r.InsertEpisode(ctx, "b", "note", actorAgent, nil); return err },
		"ListEpisodes":           func() error { _, err := r.ListEpisodes(ctx, "b", 1); return err },
		"ListEpisodeQueue":       func() error { _, err := r.ListEpisodeQueue(ctx, "b", 0, 1); return err },
		"ListUnembeddedEpisodes": func() error { _, err := r.ListUnembeddedEpisodes(ctx, "", "m", 1); return err },
		"SetEpisodeEmbeddings":   func() error { return r.SetEpisodeEmbeddings(ctx, []int64{1}, "m", [][]float32{unit(0)}) },
		"EpisodeNeighbors":       func() error { _, err := r.EpisodeNeighbors(ctx, "b", []int64{1}, 2); return err },
		"CountEpisodeQueue":      func() error { _, _, err := r.CountEpisodeQueue(ctx, "b"); return err },
		"CountWaitingEpisodes":   func() error { _, err := r.CountWaitingEpisodes(ctx); return err },
		"MarkEpisodesConsolidated": func() error {
			_, _, err := r.MarkEpisodesConsolidated(ctx, "b", []int64{1}, "noop", nil, "", audit)
			return err
		},
		"CitedBy":            func() error { _, err := r.CitedBy(ctx, "b", []int64{1}); return err },
		"EpisodeIDsOfBundle": func() error { _, err := r.EpisodeIDsOfBundle(ctx, "b", []int64{1}); return err },
		"ListEpisodeStates":  func() error { _, _, err := r.ListEpisodeStates(ctx, "b", EpisodeFilter{}, 1); return err },
		"EpisodeLogInWindow": func() error {
			_, _, _, err := r.EpisodeLogInWindow(ctx, []string{"b"}, time.Time{}, time.Time{}, EpisodeFilter{}, 0, 1)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			require.Error(t, call())
		})
	}
	ids, err := r.EpisodeIDsOfBundle(ctx, "b", nil)
	require.NoError(t, err)
	assert.Nil(t, ids)
}
