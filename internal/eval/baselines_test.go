package eval

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

// The estimate is bytes over four, rounded up, and nothing else.
func TestEstimateTokensIsBytesOverFour(t *testing.T) {
	for _, tc := range []struct{ name, text string }{
		{"nothing", ""},
		{"four bytes", "abcd"},
		{"five bytes", "abcde"},
		{"eight bytes", "abcdefgh"},
		{"a wide letter is three bytes", "日"},
	} {
		want := (len(tc.text) + 3) / 4
		require.Equal(t, want, EstimateTokens(tc.text), tc.name)
	}
}

// A baseline name is one of the two, or nothing — the product's own arm.
func TestParseBaseline(t *testing.T) {
	b, err := ParseBaseline("")
	require.NoError(t, err)
	require.Empty(t, b)
	for _, name := range Baselines {
		b, err = ParseBaseline(name)
		require.NoError(t, err)
		require.Equal(t, name, b)
	}
	_, err = ParseBaseline("no-memory ")
	require.ErrorIs(t, err, ErrBaseline)
	_, err = ParseBaseline(ModeVector)
	require.ErrorIs(t, err, ErrBaseline)
}

// What the baseline's one answer means over a set: a question is served when
// a gold concept of it is in the answer, and served whole when every one is;
// a negative is asked of nothing; the categories follow the scorer's order.
func TestBaselineFiguresShareWhoseGoldIsInTheAnswer(t *testing.T) {
	multi := Question{ID: "q3", Question: "which two books name the harbour", Category: categoryMulti,
		Gold: []string{goldLighthouse, "evaltest/ledger.md"}}
	late := Question{ID: "q4", Question: "what was said in the fifth session", Category: "5", Gold: []string{"evaltest/oars.md"}}
	qs := append(slices.Clone(set), multi, late) // set: q1 lighthouse, q2 oars, n1 negative
	for _, tc := range []struct {
		name  string
		paths []string
		fits  float64
		all   float64
	}{
		{"nothing in the answer", nil, 0, 0},
		{"one concept: q1 whole, q3 a half", []string{conceptLighthouse}, 50, 25},
		{"the ledger too: q3 whole, the oars still out", []string{conceptLedger, conceptLighthouse}, 50, 50},
		// The gold's ".md" is the scorer's to drop; the answer spells concepts without it.
		{"every gold", []string{conceptOars, conceptLighthouse, conceptLedger}, 100, 100},
	} {
		f := baselineFigures(BaselineFull, qs, nil, tc.paths)
		require.Equal(t, BaselineFull, f.Name, tc.name)
		require.InDelta(t, tc.fits, f.Fits, 1e-9, tc.name)
		require.InDelta(t, tc.all, f.FitsAll, 1e-9, tc.name)
		require.Zero(t, f.AnswerTokens, tc.name) // no window: no cost
	}
	f := baselineFigures(BaselineFull, qs, &Context{Tokens: 100, EstimatedTokens: 90}, []string{conceptLedger, conceptLighthouse})
	categories := make([]string, 0, len(f.ByCategory))
	for _, c := range f.ByCategory {
		categories = append(categories, c.Category)
	}
	// `Categories` first, in its order; a category it does not name after.
	require.Equal(t, []string{categoryExact, categoryMorph, categoryMulti, "5"}, categories)
	require.Equal(t, 90, f.AnswerTokens)
	require.Len(t, f.ByCategory, 4)
}

// No memory asks nothing of the store: the service is nil and the run is
// the same as with one — every answer empty, every rank 0, no search timed.
func TestNoMemoryRunsWithNoService(t *testing.T) {
	rep, err := Run(context.Background(), nil, &Options{Questions: slices.Clone(set), Baseline: BaselineNone})
	require.NoError(t, err)
	require.Equal(t, BaselineNone, rep.Arm.Mode)
	require.Equal(t, map[string]int{BaselineNone: 3}, rep.Arm.Modes)
	require.Zero(t, rep.Arm.Limit)
	require.False(t, rep.Import.Ran)
	require.Zero(t, rep.SearchN)
	require.Zero(t, rep.SearchP50Ms)
	require.Zero(t, rep.Answer.Hits)
	require.Nil(t, rep.Baseline.Window)
	require.Zero(t, rep.Baseline.Fits)
	require.Zero(t, rep.Baseline.FitsAll)
	require.Zero(t, rep.Baseline.AnswerTokens)
	for id, hits := range rep.raw {
		require.Empty(t, hits.Paths, id)
		require.Equal(t, BaselineNone, hits.Mode, id)
	}
	require.Len(t, rep.raw, 3)
	for _, id := range []string{"q1", "q2"} {
		require.Zero(t, rep.Rank[id], id)
	}
}

// The full context is refused before anything is read when no window is
// named, and says what it needs when no service is there to read through.
func TestFullContextIsRefusedWithoutAWindow(t *testing.T) {
	// The run refuses before anything is read: no service is there to panic on.
	_, err := Run(context.Background(), nil, &Options{Questions: slices.Clone(set), Slug: slugEvaltest, NoImport: true, Baseline: BaselineFull})
	require.ErrorIs(t, err, ErrNoWindow)
	// With a window and no service to read the bundle through: an error.
	_, _, err = fullContext(context.Background(), nil, slugEvaltest, 0)
	require.ErrorIs(t, err, ErrNoWindow)
	_, _, err = fullContext(context.Background(), nil, slugEvaltest, 8_000)
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrNoWindow)
}

// With the test server: the full context is the concepts as the service
// stores them, longest first, until the window is full — the first that does
// not fit ends it — spelled as the tool spells a concept; the export's own
// index.md is not of the corpus; a window too small for the longest holds
// nothing, and the corpus is counted either way.
func TestFullContextFillsLongestFirstUntilTheWindowIsFull(t *testing.T) {
	svc := serviceOf(t, false)
	stored(t, svc)
	size := map[string]int{}
	tokens := map[string]int{}
	for path, body := range filesOfTheCorpus {
		size[path], tokens[path] = len(body), EstimateTokens(body)
	}
	longest := conceptLedger
	for path := range filesOfTheCorpus {
		if tokens[path] > tokens[longest] {
			longest = path
		}
	}
	everything, bytes := 0, 0
	for path, body := range filesOfTheCorpus {
		everything += tokens[path]
		bytes += len(body)
	}

	paths, c, err := fullContext(t.Context(), svc, slugEvaltest, everything)
	require.NoError(t, err)
	require.Len(t, paths, len(filesOfTheCorpus))
	for i, p := range paths {
		require.NotEqual(t, "index", p, "the export's index.md is not a concept")
		require.NotContains(t, p, ".md", "a concept's path is spelled without .md")
		if i > 0 {
			// Longest first; equals in path order.
			require.True(t, tokens[paths[i-1]] > tokens[p] || tokens[paths[i-1]] == tokens[p] && paths[i-1] < p, "%s before %s", paths[i-1], p)
		}
		require.Contains(t, filesOfTheCorpus, p)
	}
	require.Equal(t, Context{Tokens: everything, EstimatedTokens: everything, Bytes: bytes, Concepts: len(filesOfTheCorpus), Of: len(filesOfTheCorpus)}, c)

	// The longest alone: the next one does not fit and ends the window.
	paths, c, err = fullContext(t.Context(), svc, slugEvaltest, tokens[longest])
	require.NoError(t, err)
	require.Equal(t, []string{longest}, paths)
	require.Equal(t, 1, c.Concepts)
	require.Equal(t, tokens[longest], c.EstimatedTokens)
	require.Equal(t, size[longest], c.Bytes, "the export writes what was stored, byte for byte")
	require.Equal(t, len(filesOfTheCorpus), c.Of)

	// Smaller than the longest: nothing is in the window.
	paths, c, err = fullContext(t.Context(), svc, slugEvaltest, tokens[longest]-1)
	require.NoError(t, err)
	require.Empty(t, paths)
	require.Equal(t, Context{Tokens: tokens[longest] - 1, Of: len(filesOfTheCorpus)}, c)
}
