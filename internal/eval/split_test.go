package eval

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// splitFile writes a split of schema 1 to the test's directory: dev and
// holdout are its columns, n1 a negative the set holds.
func splitFile(t *testing.T, dev, holdout []string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{fieldSchema: 1, fieldSet: "made", "seed": 42, "dev_share": 0.2,
		"strata": []string{"category"}, "dev": dev, "holdout": holdout})
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "split.json")
	require.NoError(t, os.WriteFile(path, raw, 0o600))
	return path
}

// Five answerable questions and a negative; in "after" the third question
// left the first five (rank 4 against 6).
var (
	beforeRanks = map[string]int{"q1": 2, "q2": 1, "q3": 4, "q4": 1, "q5": 1}
	afterRanks  = map[string]int{"q1": 2, "q2": 1, "q3": 6, "q4": 1, "q5": 1}
	beforeFig   = Figures{R1: 60, R3: 60, R5: 100, R10: 100, MRR10: 0.75, NegativesReturned: 1}
	afterFig    = Figures{R1: 60, R3: 60, R5: 80, R10: 100, MRR10: 0.733}
)

// The columns are read from the ranks alone — a kept document holds them
// without its answers — and the whole set's are the document's own figures.
func TestSplitColumnsFromRanks(t *testing.T) {
	s, err := LoadSplit(splitFile(t, []string{"q1", "q2", "n1"}, []string{"q3", "q4", "q5"}))
	require.NoError(t, err)
	assert.Equal(t, "made (seed 42, strata category)", s.String())
	ranks := map[string]int{"q1": 1, "q2": 0, "q3": 2, "q4": 7, "q5": 1}
	whole := Figures{R1: 60, R3: 60, R5: 60, R10: 80, MRR10: 0.5, NegativesReturned: 1}

	c, err := s.Columns(ranks, whole, "")
	require.NoError(t, err)
	// Called twice: the figures do not depend on the order of a map's walk.
	again, err := s.Columns(ranks, whole, "")
	require.NoError(t, err)
	assert.Equal(t, c, again)
	assert.Equal(t, Column{Answerable: 2, R1: 50, R3: 50, R5: 50, R10: 50, MRR10: 0.5}, c.Dev)
	assert.Equal(t, Column{Answerable: 3, R1: 33.3, R3: 66.7, R5: 66.7, R10: 100, MRR10: 0.548}, c.Holdout)
	assert.Equal(t, Column{Answerable: 5, R1: 60, R3: 60, R5: 60, R10: 80, MRR10: 0.5}, c.All, "the document's own figures")
	assert.Equal(t, "made", c.Set)
	assert.Contains(t, c.Text(), "holdout            3       33.3       66.7       66.7      100.0      0.548")

	// A question the split does not name, and a document split as another set.
	_, err = s.Columns(map[string]int{"q9": 1}, whole, "")
	require.ErrorIs(t, err, ErrNotInSplit)
	_, err = s.Columns(ranks, whole, "another")
	require.ErrorIs(t, err, ErrAnotherSplit)
	_, err = s.Columns(ranks, whole, "made")
	assert.NoError(t, err)
}

// A split is whole or it is not one: an id in both columns, another schema,
// no question, a file that is not JSON.
func TestLoadSplitRefusesWhatIsNotWhole(t *testing.T) {
	_, err := LoadSplit(splitFile(t, []string{"q1"}, []string{"q1", "q2"}))
	require.ErrorIs(t, err, ErrNotSplit)
	_, err = LoadSplit(splitFile(t, nil, nil))
	require.ErrorIs(t, err, ErrNotSplit)

	for name, body := range map[string]string{
		fieldSchema: `{"schema":2,"set":"made","dev":["q1"],"holdout":[]}`,
		"text":      `not a split`,
	} {
		path := filepath.Join(t.TempDir(), name+".json")
		require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
		_, err := LoadSplit(path)
		require.ErrorIs(t, err, ErrNotSplit, name)
	}
	_, err = LoadSplit(filepath.Join(t.TempDir(), "absent.json"))
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrNotSplit)
}

// The gate is on the holdout: a question that left the first five is the
// gate's when it is a holdout question, and nothing to it when it is a dev
// one — while the whole set's comparison says it dropped in both cases.
func TestCompareGatesOnTheHoldout(t *testing.T) {
	before := &Scored{Schema: Schema, Answerable: 5, Negative: 1, Metrics: beforeFig, Rank: beforeRanks}
	after := &Scored{Schema: Schema, Answerable: 5, Negative: 1, Metrics: afterFig, Rank: afterRanks}
	for _, tc := range []struct {
		name            string
		dev, holdoutIds []string
		drop            Drop
		r5              MetricDiff
	}{
		{"the question is dev's", []string{"q1", "q3", "n1"}, []string{"q2", "q4", "q5"}, Drop{}, MetricDiff{Metric: metricR5, Before: 100, After: 100, Diff: 0}},
		{"the question is holdout's", []string{"q1", "n1"}, []string{"q2", "q3", "q4", "q5"}, Drop{R5: 1, MRR10: 0.083}, MetricDiff{Metric: metricR5, Before: 100, After: 75, Diff: -25}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := LoadSplit(splitFile(t, tc.dev, tc.holdoutIds))
			require.NoError(t, err)
			c, err := Compare(before, after, "before.json", "after.json")
			require.NoError(t, err)
			require.NoError(t, c.OnHoldout(s, before, after, 0))
			// The whole set's comparison is as it was: one question dropped.
			assert.Equal(t, 1, c.Drop.R5)
			assert.Equal(t, tc.drop, c.Holdout.Drop)
			assert.Equal(t, tc.r5, c.Holdout.Metrics[2])
			assert.Equal(t, tc.drop.R5 > 0, c.Holdout.Regression, "at 0 allowed")
			assert.Contains(t, c.Text(), "the gate is on the holdout — split made (seed 42, strata category)")
			assert.Contains(t, c.Text(), map[bool]string{true: "REGRESSION", false: "no regression"}[tc.drop.R5 > 0])
			for _, m := range c.Holdout.Metrics {
				assert.NotEqual(t, "negative_returned", m.Metric, "a column of a split counts no negative")
			}
			assert.Len(t, c.Metrics, 6, "the whole set's comparison keeps it")

			// The same documents, split as this set, with a file naming another.
			asMade := *before
			asMade.Split = &Columns{Set: "made"}
			other := &Split{Set: "another", column: map[string]string{"q1": "dev"}}
			require.ErrorIs(t, c.OnHoldout(other, &asMade, after, 0), ErrAnotherSplit)

			// At one question allowed the holdout passes.
			c2, err := Compare(before, after, "before.json", "after.json")
			require.NoError(t, err)
			require.NoError(t, c2.OnHoldout(s, before, after, 1))
			assert.False(t, c2.Holdout.Regression)
			assert.Contains(t, c2.Verdict(), "no regression")
		})
	}
}

// A document split as another set than the file's is refused.
func TestColumnsRefuseAnotherSet(t *testing.T) {
	s, err := LoadSplit(splitFile(t, []string{"q1"}, []string{"q2"}))
	require.NoError(t, err)
	_, err = s.Columns(map[string]int{"q1": 1, "q2": 1}, Figures{}, "another")
	assert.ErrorIs(t, err, ErrAnotherSplit)
}
