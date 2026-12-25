package service

import (
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The word leg's answer is judged by its own base's history as the query log keeps it, on a server: a base whose
// history stands over the minimum flags an answer under its line and keeps its hits, a base under the minimum
// doubts nothing, both lines read together; a flagged answer marks its ask weak in the misses, and an answer of
// the nearest words alone — low with a result — is weak there too and stands in no base's history.
func TestAWordAnswerIsJudgedByItsBasesHistoryOnTheServer(t *testing.T) {
	svc, repo := newService(t, nil)
	repo.SetNormalisedWords(true)
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		_, _, err := svc.PutConcept(t.Context(), writer, "kb", name, "---\ntype: Note\n---\nnightly backup of the vault\n")
		require.NoError(t, err, name)
	}
	_, _, err := svc.PutConcept(t.Context(), writer, "tiny", "one", "---\ntype: Note\n---\nnightly backup of the vault\n")
	require.NoError(t, err)
	reader := token(t, svc, store.ScopeRead, store.ScopeAdmin)
	kbRow, err := svc.BundleForRow(t.Context(), writer, "kb")
	require.NoError(t, err)
	tinyRow, err := svc.BundleForRow(t.Context(), writer, "tiny")
	require.NoError(t, err)

	ask := &Query{Text: "nightly backup", Bundle: "kb", Mode: ModeWord}
	res, err := svc.Search(t.Context(), reader, ask)
	require.NoError(t, err)
	require.NotEmpty(t, res.Hits)
	assert.False(t, res.LowConfidence, "a base with no history doubts nothing")
	kbBest, kbLen := res.Hits[0].Score, len(res.Hits)
	ask = &Query{Text: "nightly backup", Bundle: "tiny", Mode: ModeWord}
	res, err = svc.Search(t.Context(), reader, ask)
	require.NoError(t, err)
	require.NotEmpty(t, res.Hits)
	assert.False(t, res.LowConfidence)
	tinyBest, tinyLen := res.Hits[0].Score, len(res.Hits)

	// A history of a hundred asks over the base's own best score: its line stands above every answer it will
	// give. The other base's history holds one ask short of the minimum — its own ask among them.
	over := func(base string, best float32, asks int) {
		for i := 0; i < asks; i++ {
			score := best + 10
			require.NoError(t, repo.QueryLog(t.Context(), reader.ID, toolMemorySearch, "ask "+strconv.Itoa(i), base, modeFTS,
				time.Millisecond, 1, &score, nil, nil))
		}
	}
	over(kbRow.ID, kbBest, wordThresholdMinAsks)
	loggedBases(t, repo, 2)
	over(tinyRow.ID, tinyBest, wordThresholdMinAsks-2)

	// The span is over: the next search reads both histories in one read.
	svc.search.now = func() time.Time { return time.Now().Add(2 * wordThresholdSpan) }
	res, err = svc.Search(t.Context(), reader, &Query{Text: "nightly backup", Bundle: "kb", Mode: ModeWord})
	require.NoError(t, err)
	assert.True(t, res.LowConfidence, "the base's best answer stands under its line")
	assert.Len(t, res.Hits, kbLen, "the flag names the doubt and hides no hit")
	assert.InDelta(t, kbBest, res.Hits[0].Score, 0.0001, "the answer is the same answer")
	res, err = svc.Search(t.Context(), reader, &Query{Text: "nightly backup", Bundle: "tiny", Mode: ModeWord})
	require.NoError(t, err)
	assert.False(t, res.LowConfidence, "a history under the minimum is no line")
	assert.Len(t, res.Hits, tinyLen)

	res, err = svc.Search(t.Context(), reader, &Query{Text: "vauult", Bundle: "kb", Mode: ModeWord})
	require.NoError(t, err)
	assert.Equal(t, FallbackSimilar, res.Similar)
	assert.True(t, res.LowConfidence, "the nearest words alone: low with a result")

	// The log: a flagged answer and an answer of the nearest words are weak asks in the misses, and the nearest
	// words stand in no base's history while a flagged answer stays in its own.
	var misses *QueryMisses
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		misses, err = svc.QueryMisses(t.Context(), reader, 7, "", "", 100)
		require.NoError(t, err)
		if misses.Attempts.Weak >= 2 {
			break
		}
	}
	require.NotNil(t, misses)
	assert.Equal(t, 2, misses.Attempts.Weak, "one flagged answer, one answer of the nearest words")
	assert.Equal(t, weakBySignal, misses.Attempts.WeakBy)
	var nearest *QueryMissView
	for i := range misses.Rows {
		if misses.Rows[i].Query == "vauult" {
			nearest = &misses.Rows[i]
		}
	}
	require.NotNil(t, nearest, "an answer of the nearest words is a line of the misses")
	require.NotNil(t, nearest.LowConfidence)
	assert.True(t, *nearest.LowConfidence)
	assert.Equal(t, maxSimilarHits, nearest.Results, "it answered, and is weak with a result")

	scores := loggedBases(t, repo, 2)
	assert.Len(t, scores[kbRow.ID], wordThresholdMinAsks+2, "the base's two own asks — the flagged one among them — its history of a hundred, and not the answer of the nearest words")
	assert.Len(t, scores[tinyRow.ID], wordThresholdMinAsks, "two own asks and a history one short of the minimum: the line was read while it stood under it")
}

// loggedBases waits for the rows the searches wrote — unawaited, they land a moment after — until the log holds
// want bases with a best score, and answers what it holds.
func loggedBases(t *testing.T, repo store.Store, want int) map[string][]float32 {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		scores, err := repo.BestScores(t.Context(), time.Time{}, modeFTS)
		require.NoError(t, err)
		if len(scores) >= want {
			return scores
		}
	}
	require.FailNow(t, "the query log holds fewer bases than the searches named", "want %d", want)
	return nil
}
