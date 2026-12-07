package eval

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// moved is the made-up arm with one gold moved out of its first five: q3's
// gold, the fourth file, becomes the sixth. The ranks before are 2, 1, 4, 6,
// 0 and after 2, 1, 6, 6, 0 — of five answerable questions.
func moved(t *testing.T) (qs []Question, before, after map[string]Hits) {
	t.Helper()
	qs, before = madeUp()
	after = make(map[string]Hits, len(before))
	maps.Copy(after, before)
	after["q3"] = Hits{Paths: []string{"x", "y", "z", "v", "w", "d"}, Mode: ModeVector}
	return qs, before, after
}

// A comparison sees one gold moved out of its first five: −1 at R@5, one
// question dropped, and the gate — a regression at 0 allowed, none at 1.
func TestCompareOneGoldOutOfItsFirstFive(t *testing.T) {
	qs, before, after := moved(t)
	at := time.Unix(0, 0).UTC()
	a, err := ScoreKept(qs, before, "before.json", at)
	require.NoError(t, err)
	b, err := ScoreKept(qs, after, "after.json", at)
	require.NoError(t, err)
	c, err := Compare(a, b, "before.json", "after.json")
	require.NoError(t, err)

	// R@5 60 → 40: one question of five, 20 points. MRR@10 (1/2 + 1 + 1/4 +
	// 1/6)/5 = 0.383 before, 0.367 after.
	assert.Equal(t, []MetricDiff{
		{metricR1, 20, 20, 0}, {metricR3, 40, 40, 0}, {metricR5, 60, 40, -20}, {metricR10, 80, 80, 0},
		{metricMRR10, 0.383, 0.367, -0.016}, {"negative_returned", 1, 1, 0},
	}, c.Metrics)
	// exact 2 of 2 both times; morph one of two, then none; xling none.
	assert.Equal(t, []CategoryDiff{{categoryExact, 100, 100, 0, 2}, {categoryMorph, 50, 0, -50, 2}, {categoryXling, 0, 0, 0, 1}}, c.ByCategory)
	// q3 is in the first five of the before alone; at R@1 and R@10 the same
	// questions are within the cut.
	assert.Equal(t, []Paired{{1, 1, 0, 0}, {5, 2, 1, 0}, {10, 4, 0, 0}}, c.Paired)
	assert.Equal(t, 1, c.RankChanged)
	// MRR@10 lost a quarter minus a sixth: 0.083 of a question.
	assert.Equal(t, Drop{R5: 1, MRR10: 0.083}, c.Drop)

	c.Gate(0)
	assert.True(t, c.Regression)
	assert.Equal(t, "REGRESSION: R@5 dropped 1 questions and MRR@10 0.083; at most 0 allowed\n", c.Verdict())
	c.Gate(1)
	assert.False(t, c.Regression, "one question is the noise of a second import")
	assert.Equal(t, "no regression\n", c.Verdict())
	text := c.Text()
	assert.Contains(t, text, "before before.json, after after.json: 5 answerable questions\n")
	assert.Regexp(t, `(?m)^R@5 +60\.0 +40\.0 +-20\.0$`, text)
	assert.Contains(t, text, "ranks changed: 1 of 5\n")
	// The document marshals: a NaN would not.
	_, err = json.Marshal(c)
	require.NoError(t, err)
}

// A question at rank 1 lost is exactly one question of MRR@10: the gate at 1
// does not trip on the last digit of a sum of reciprocals.
func TestCompareAMissingFirstHitIsOneQuestion(t *testing.T) {
	qs, before, _ := moved(t)
	after := make(map[string]Hits, len(before))
	maps.Copy(after, before)
	after["q2"] = Hits{Paths: []string{"x"}, Mode: ModeVector} // the gold was first
	a, err := ScoreKept(qs, before, "before.json", time.Unix(0, 0).UTC())
	require.NoError(t, err)
	b, err := ScoreKept(qs, after, "after.json", time.Unix(0, 0).UTC())
	require.NoError(t, err)
	c, err := Compare(a, b, "before.json", "after.json")
	require.NoError(t, err)
	assert.Equal(t, Drop{R5: 1, MRR10: 1}, c.Drop)
	c.Gate(1)
	assert.False(t, c.Regression)
	c.Gate(0)
	assert.True(t, c.Regression)
}

// Two documents that scored different questions are refused, by id.
func TestCompareRefusesDifferentQuestions(t *testing.T) {
	qs, before, after := moved(t)
	at := time.Unix(0, 0).UTC()
	a, err := ScoreKept(qs, before, "before.json", at)
	require.NoError(t, err)
	b, err := ScoreKept(qs, after, "after.json", at)
	require.NoError(t, err)
	delete(b.Rank, "q5")
	_, err = Compare(a, b, "before.json", "after.json")
	require.ErrorIs(t, err, ErrDifferentQuestions)
	assert.Contains(t, err.Error(), "4 ids in both")
}

// A run's JSON and a scored hit list are read by one reader: what `capsa
// eval run` writes, `capsa eval compare` reads as it reads a scored
// document — the figures, the categories and the ranks equal.
func TestScoredIsWhatARunWrites(t *testing.T) {
	qs, before, _ := moved(t)
	at := time.Unix(0, 0).UTC()
	a, err := ScoreKept(qs, before, "before.json", at)
	require.NoError(t, err)
	dir := t.TempDir()
	_, err = Write(dir, &Report{
		Schema: Schema, At: at, Arm: Arm{Mode: ModeVector, Limit: DefaultLimit, Modes: map[string]int{ModeVector: 6}},
		Answerable: a.Answerable, Negative: a.Negative, Metrics: a.Metrics, ByCategory: a.ByCategory, Rank: a.Rank,
	})
	require.NoError(t, err)
	got, err := LoadScored(filepath.Join(dir, LastFile))
	require.NoError(t, err)
	assert.Equal(t, a.Metrics, got.Metrics)
	assert.Equal(t, a.ByCategory, got.ByCategory)
	assert.Equal(t, a.Rank, got.Rank)
	assert.Equal(t, a.Answerable, got.Answerable)
	assert.Empty(t, got.Source, "a run names no hit list")

	path := filepath.Join(dir, "kept.json")
	require.NoError(t, WriteScored(path, a))
	kept, err := LoadScored(path)
	require.NoError(t, err)
	assert.Equal(t, "before.json", kept.Source)
	assert.Equal(t, map[string]int{ModeVector: 6}, kept.Modes)
}

// A file that is not a scored document is refused by name, without quoting
// its content: another schema, no rank of every answerable question, and
// one that is not JSON at all.
func TestLoadScoredRefuses(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
		return path
	}

	_, err := LoadScored(write("other.json", `{"schema":2,"answerable":5,"rank":{}}`))
	require.ErrorIs(t, err, ErrNotScored)
	assert.Contains(t, err.Error(), "other.json (schema 2; this binary reads 1)")

	_, err = LoadScored(write("short.json", `{"schema":1,"answerable":5,"rank":{"q1":2}}`))
	require.ErrorIs(t, err, ErrNotScored)
	assert.Contains(t, err.Error(), "the rank of 1 questions and says 5 answerable")

	_, err = LoadScored(write("broken.json", `{"rank": {"q1": PRIVATE MATERIAL`))
	require.ErrorIs(t, err, ErrNotScored)
	assert.Contains(t, err.Error(), "broken.json: not valid JSON, a syntax error at byte 17")
	assert.NotContains(t, err.Error(), "PRIVATE MATERIAL")

	_, err = LoadScored(filepath.Join(dir, "absent.json"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "read absent.json")
}
