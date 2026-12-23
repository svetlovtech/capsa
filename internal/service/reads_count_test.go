package service

import (
	"bytes"
	"io"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// A unit test: the deltas are read off the answer the service makes, and nothing is stored.

// Ten places of a fused answer: a concept twice (its second chunk five places below its first), three by
// the vectors, the rest by the words. The concept twice counts once, at its first place, by the leg that
// placed that hit; the discount is the formula at the first, third, fifth and tenth place.
func TestShownDeltasCountAConceptOnceAtItsFirstPlaceByItsLeg(t *testing.T) {
	svc := New(nil, embedtest.NewFake(store.VectorDim), slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	st := searchState{mode: ModeHybrid, hits: []store.Hit{
		{ConceptID: 7, Ord: 1}, {ConceptID: 20}, {ConceptID: 9, Ord: 0}, {ConceptID: 11}, {ConceptID: 24},
		{ConceptID: 7, Ord: 0}, {ConceptID: 9, Ord: 2}, {ConceptID: 25}, {ConceptID: 26}, {ConceptID: 27},
	}}
	st.vecScore = map[hitKey]float32{{concept: 7, ord: 1}: 0.9, {concept: 11}: 0.8, {concept: 26}: 0.7}
	res := svc.search.hitsView(&st, time.Now())
	require.Len(t, res.Hits, 10)
	batches := shownBatches(&st, res)
	require.Len(t, batches, 1, "one database answered")

	assert.Equal(t, []store.ReadDelta{
		{ConceptID: 7, ShownVector: 1, ShownW: 1000},
		{ConceptID: 20, ShownWord: 1, ShownW: 631},
		{ConceptID: 9, ShownWord: 1, ShownW: 500},
		{ConceptID: 11, ShownVector: 1, ShownW: 431},
		{ConceptID: 24, ShownWord: 1, ShownW: 387},
		{ConceptID: 25, ShownWord: 1, ShownW: shownWeight(8)},
		{ConceptID: 26, ShownVector: 1, ShownW: shownWeight(9)},
		{ConceptID: 27, ShownWord: 1, ShownW: 289},
	}, batches[0].deltas, "a concept twice in one answer is one delta, at its first place")
}

// readRows answers the rows of the concepts named, by their id.
func readRows(t *testing.T, repo store.Store, ids ...int64) map[int64]store.Reads {
	t.Helper()
	rows, err := repo.ConceptReads(t.Context(), ids)
	require.NoError(t, err)
	return rows
}

// conceptIDsAt are the ids of the bundle's concepts at the paths, in the order given. The read is
// GetConcept's: it counts nothing.
func conceptIDsAt(t *testing.T, svc *Service, tok *store.Token, slug string, paths ...string) []int64 {
	t.Helper()
	ids := make([]int64, 0, len(paths))
	for _, p := range paths {
		v, err := svc.GetConcept(t.Context(), tok, slug, p)
		require.NoError(t, err, p)
		ids = append(ids, v.id)
	}
	return ids
}

// scriptPaths are the four scripts of fourScripts, in the order its words return them.
var scriptPaths = []string{"notes/latin", "notes/cyrillic", "notes/unspaced", "notes/rtl"}

// readable gives a service with the fake provider, the four scripts stored and indexed, a reader's
// token and the four concepts' ids in the order of scriptPaths.
func readable(t *testing.T) (*Service, store.Store, *store.Token, []int64) {
	t.Helper()
	svc, repo := newService(t, embedtest.NewFake(store.VectorDim))
	fourScripts(t, svc, "kb")
	_, err := svc.IndexPass(t.Context(), 64)
	require.NoError(t, err)
	reader := token(t, svc, store.ScopeRead)
	return svc, repo, reader, conceptIDsAt(t, svc, reader, "kb", scriptPaths...)
}

// A search's answer grows each concept of it once, by the leg that placed the hit, with the discount of
// its first place: by the words shown_word alone, by the vectors shown_vector alone, fused each by its leg.
func TestASearchCountsItsConceptsByTheLegThatPlacedTheHit(t *testing.T) {
	for _, c := range []struct {
		name string
		mode string
	}{{"the words alone", ModeWord}, {"the vectors alone", ModeVector}, {"the fused answer", ModeHybrid}} {
		t.Run(c.name, func(t *testing.T) {
			svc, repo, reader, ids := readable(t)
			res, err := svc.Search(t.Context(), reader, &Query{Text: "backup", Bundle: "kb", Mode: c.mode})
			require.NoError(t, err)
			require.NotEmpty(t, res.Hits)

			// firstPlace is each concept's first place in the answer, as the service made it.
			firstPlace := make(map[int64]int, len(res.Hits))
			for i := range res.Hits {
				id := ids[slices.Index(scriptPaths, res.Hits[i].Path)]
				if _, seen := firstPlace[id]; !seen {
					firstPlace[id] = i + 1
				}
			}
			rows := readRows(t, repo, ids...)
			require.Len(t, rows, len(firstPlace), "a concept of the answer once, however many of its chunks are in it")
			for i := range res.Hits {
				path, source := res.Hits[i].Path, res.Hits[i].Source
				r := rows[ids[slices.Index(scriptPaths, path)]]
				switch source {
				case ModeVector:
					assert.Equal(t, int64(1), r.ShownVector, "%s by the vectors", path)
					assert.Zero(t, r.ShownWord, "%s", path)
				case ModeWord:
					assert.Equal(t, int64(1), r.ShownWord, "%s by the words", path)
					assert.Zero(t, r.ShownVector, "%s", path)
				}
				assert.Equal(t, shownWeight(firstPlace[ids[slices.Index(scriptPaths, path)]]), r.ShownW, "%s at its first place", path)
				assert.NotNil(t, r.LastShownAt, path)
				assert.Nil(t, r.LastOpenedAt, "a search opens nothing")
			}
		})
	}
}

// Two searches sum; an unlogged search and a refused request count nothing.
func TestReadsSumAndCountNothingOfWhatWasNotAsked(t *testing.T) {
	svc, repo, reader, ids := readable(t)
	latin := ids[0]
	for range 2 {
		_, err := svc.Search(t.Context(), reader, &Query{Text: "backup", Bundle: "kb", Mode: ModeWord})
		require.NoError(t, err)
	}
	r := readRows(t, repo, ids...)
	require.Len(t, r, 1, "one concept answers the word")
	assert.Equal(t, int64(2), r[latin].ShownWord)
	assert.Equal(t, int64(2000), r[latin].ShownW)

	_, err := svc.Search(t.Context(), reader, &Query{Text: "backup", Bundle: "kb", Mode: ModeWord, Unlogged: true})
	require.NoError(t, err)
	assert.Equal(t, r, readRows(t, repo, ids...), "an unlogged search counts nothing")

	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	_, _, err = svc.PutConcept(t.Context(), writer, "another", "note", "---\ntype: Note\n---\nelsewhere\n")
	require.NoError(t, err)
	_, stranger, err := svc.tokens.CreateToken(t.Context(), "agent", "another-bundle", []string{store.ScopeRead}, []string{"another"})
	require.NoError(t, err)
	_, err = svc.Search(t.Context(), stranger, &Query{Text: "backup", Bundle: "kb", Mode: ModeWord})
	require.Error(t, err, "a foreign bundle answers as an unknown one")
	_, err = svc.OpenConcept(t.Context(), stranger, "kb", scriptPaths[0])
	require.Error(t, err)
	assert.Equal(t, r, readRows(t, repo, ids...), "a refused request counts nothing")
}

// A direct read at a door grows opened and answers the reads; the reads the server makes on its own count
// nothing and leave the row as it stood — GetConcept, an edit.
func TestADirectReadCountsAndTheServersOwnReadsDoNot(t *testing.T) {
	svc, repo, reader, ids := readable(t)
	latin := ids[0]

	v, err := svc.OpenConcept(t.Context(), reader, "kb", scriptPaths[0])
	require.NoError(t, err)
	require.NotNil(t, v.Reads, "a direct read answers the reads, zeros when never read")
	assert.Equal(t, Reads{Opened: 1, LastOpenedAt: v.Reads.LastOpenedAt, Use: 1}, *v.Reads)
	assert.Equal(t, store.Reads{Opened: 1, LastOpenedAt: v.Reads.LastOpenedAt}, readRows(t, repo, ids...)[latin])

	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	_, _, err = svc.EditConcept(t.Context(), writer, "kb", scriptPaths[0], &Edit{Section: "Before the upgrade", Content: "Copy the database first."})
	require.NoError(t, err)
	assert.Equal(t, int64(1), readRows(t, repo, ids...)[latin].Opened, "an edit's read counts nothing")

	_, err = svc.Search(t.Context(), reader, &Query{Text: "copy", Bundle: "kb", Mode: ModeWord})
	require.NoError(t, err)
	stood := readRows(t, repo, ids...)[latin]
	require.Positive(t, stood.ShownWord)
	_, _, err = svc.EditConcept(t.Context(), writer, "kb", scriptPaths[0], &Edit{Section: "Before the upgrade", Content: "Copy the whole database first."})
	require.NoError(t, err)
	assert.Equal(t, stood, readRows(t, repo, ids...)[latin], "an edit leaves the row as it stood")

	v, err = svc.OpenConcept(t.Context(), reader, "kb", scriptPaths[0])
	require.NoError(t, err)
	assert.Equal(t, int64(2), v.Reads.Opened)
	assert.Equal(t, stood.ShownWord, v.Reads.ShownWord)
	assert.InDelta(t, 2+float64(stood.ShownW)/readWeight, v.Reads.Use, 0.001)
}

// A failure of the write loses the count and nothing else: the answer stands, and a failure is one line
// saying how many deltas were lost — a count, never the query's text. Nothing is backfilled: the next
// read makes the row with what it counts.
func TestAFailedCountIsOneLineAndNoError(t *testing.T) {
	st, db, _ := teststore.StoreOnDB(t)
	var logs bytes.Buffer
	svc := New(st, nil, slog.New(slog.NewTextHandler(&logs, nil)), Config{})
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	for path, body := range map[string]string{"notes/a": "# A\n\nalpha\n", "notes/b": "# B\n\nbravo alpha\n"} {
		_, _, err := svc.PutConcept(t.Context(), writer, "kb", path, "---\ntype: Note\n---\n"+body)
		require.NoError(t, err, path)
	}
	reader := token(t, svc, store.ScopeRead)
	ids := conceptIDsAt(t, svc, reader, "kb", "notes/a", "notes/b")

	// The test's role owns the table, and an owner reads what a revoke cannot stop: it is renamed.
	refuseReadOf(t, db, "concept_reads")
	res, err := svc.Search(t.Context(), reader, &Query{Text: "alpha", Bundle: "kb", Mode: ModeWord})
	require.NoError(t, err, "an answer is not lost for a count")
	assert.Len(t, res.Hits, 2)
	v, err := svc.OpenConcept(t.Context(), reader, "kb", "notes/a")
	require.NoError(t, err)
	assert.Nil(t, v.Reads, "the concept is answered without its reads")
	assert.Contains(t, logs.String(), `msg="capsa: concept reads not counted" lost=2`)
	assert.Contains(t, logs.String(), `msg="capsa: concept reads not counted" lost=1`)
	assert.NotContains(t, logs.String(), "alpha", "no query's text in a log line")

	_, err = db.ExecContext(t.Context(), `ALTER TABLE concept_reads_away RENAME TO concept_reads`)
	require.NoError(t, err)
	_, err = svc.OpenConcept(t.Context(), reader, "kb", "notes/a")
	require.NoError(t, err)
	rows := readRows(t, st, ids...)
	assert.Equal(t, int64(1), rows[ids[0]].Opened, "nothing lost is backfilled")
	assert.Len(t, rows, 1, "the search's two counts are not backfilled")
}
