package eval

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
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
	// exact 2 of 2 both times; morph one of two, then none; xling none. q3, a morph, is the one lost.
	assert.Equal(t, []categoryDiff{
		{Category: categoryExact, Before: 100, After: 100, Diff: 0, N: 2, Won: new(0), Lost: new(0)},
		{Category: categoryMorph, Before: 50, After: 0, Diff: -50, N: 2, Won: new(0), Lost: new(1)},
		{Category: categoryXling, Before: 0, After: 0, Diff: 0, N: 1, Won: new(0), Lost: new(0)},
	}, c.ByCategory)
	// q3 is in the first five of the before alone; at R@1 and R@10 the same
	// questions are within the cut.
	assert.Equal(t, []paired{{1, 1, 0, 0}, {5, 2, 1, 0}, {10, 4, 0, 0}}, c.Paired)
	assert.Equal(t, 1, c.RankChanged)
	// MRR@10 lost a quarter minus a sixth: 0.083 of a question.
	assert.Equal(t, drop{R5: 1, MRR10: 0.083}, c.Drop)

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
	// The four figures and the words: one loss of five is nothing a stand can tell.
	assert.Contains(t, text, "at R@5: 0 won · 1 lost — sign test p = 1.0000; 95% interval of the difference -54.6 to +25.2 points; minimum detectable effect 56.0 points, 2.8 questions\n")
	assert.Contains(t, text, "paired at R@5: not distinguishable on this stand — -1 questions net, p = 1.0000, the minimum detectable effect 2.8 questions\n")
	assert.Regexp(t, `(?m)^morph +50\.0 +0\.0 +-50\.0 +2 +0 +1$`, text)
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
	assert.Equal(t, drop{R5: 1, MRR10: 1}, c.Drop)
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
	require.ErrorIs(t, err, errDifferentQuestions)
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
		Schema: schema, At: at, Arm: arm{Mode: ModeVector, Limit: DefaultLimit, Modes: map[string]int{ModeVector: 6}},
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
	require.ErrorIs(t, err, errNotScored)
	assert.Contains(t, err.Error(), "other.json (schema 2; this binary reads 1)")

	_, err = LoadScored(write("short.json", `{"schema":1,"answerable":5,"rank":{"q1":2}}`))
	require.ErrorIs(t, err, errNotScored)
	assert.Contains(t, err.Error(), "the rank of 1 questions and says 5 answerable")

	_, err = LoadScored(write("broken.json", `{"rank": {"q1": PRIVATE MATERIAL`))
	require.ErrorIs(t, err, errNotScored)
	assert.Contains(t, err.Error(), "broken.json: not valid JSON, a syntax error at byte 17")
	assert.NotContains(t, err.Error(), "PRIVATE MATERIAL")

	_, err = LoadScored(filepath.Join(dir, "absent.json"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "read absent.json")
}

// present is a count as a comparison keeps it by category: present, or nil when a document carries no
// category an id.
// stands is two documents over n questions where, at the cut of five, the after document alone finds
// w (a win) and the before one alone l (a loss), the others being within five in both. With
// categories, the questions alternate between two and each document names their R@5.
func stands(w, l, n int, categories bool) (before, after *Scored) {
	before, after = &Scored{Rank: make(map[string]int, n)}, &Scored{Rank: make(map[string]int, n)}
	if categories {
		before.Categories, after.Categories = make(map[string]string, n), make(map[string]string, n)
	}
	var b, a [2]int
	for i := range n {
		id := fmt.Sprintf("q%03d", i)
		rankBefore, rankAfter := 1, 1
		switch {
		case i < w:
			rankBefore = 6
			a[i%2]++
		case i < w+l:
			rankAfter = 6
			b[i%2]++
		default:
			a[i%2]++
			b[i%2]++
		}
		before.Rank[id], after.Rank[id] = rankBefore, rankAfter
		if categories {
			before.Categories[id], after.Categories[id] = fmt.Sprintf("c%d", i%2), fmt.Sprintf("c%d", i%2)
		}
	}
	before.Answerable, after.Answerable = n, n
	if categories {
		for i, cat := range []string{"c0", "c1"} {
			half := (n + 1 - i) / 2
			before.ByCategory = append(before.ByCategory, categoryScore{Category: cat, R5: rounded(100*float64(b[i])/float64(half), 1), N: half})
			after.ByCategory = append(after.ByCategory, categoryScore{Category: cat, R5: rounded(100*float64(a[i])/float64(half), 1), N: half})
		}
	}
	return before, after
}

// The exact two-sided sign test reaches p under 0.05 at (6,0), (8,1), (10,2) and (12,3), and at
// nothing smaller: the p is the discordant pairs' alone — the same on a stand of 70 and of 300 —
// while the minimum detectable effect is the stand's.
func TestCompareSignTest(t *testing.T) {
	for _, tc := range []struct {
		w, l  int
		p     float64
		shown string
	}{
		{5, 0, 2.0 / 32, "0.0625"}, {6, 0, 2.0 / 64, "0.0312"},
		{7, 1, 18.0 / 256, "0.0703"}, {8, 1, 20.0 / 512, "0.0391"},
		{9, 2, 134.0 / 2048, "0.0654"}, {10, 2, 158.0 / 4096, "0.0386"},
		{11, 3, 940.0 / 16384, "0.0574"}, {12, 3, 1152.0 / 32768, "0.0352"},
		{0, 0, 1, "1.0000"}, {3, 3, 1, "1.0000"},
	} {
		assert.InDelta(t, tc.p, signTest(tc.w, tc.l), 1e-9, "(%d,%d)", tc.w, tc.l)
		assert.Equal(t, tc.shown, figure(signTest(tc.w, tc.l), 4), "(%d,%d)", tc.w, tc.l)
	}
	for _, n := range []int{70, 300} {
		b, a := stands(6, 0, n, false)
		c, err := Compare(b, a, "before.json", "after.json")
		require.NoError(t, err)
		assert.Equal(t, sign{Won: 6, Lost: 0, P: 2.0 / 64}, c.Sign, "n = %d", n)
	}
	b, a := stands(6, 0, 70, false)
	seventy, err := Compare(b, a, "b", "a")
	require.NoError(t, err)
	b, a = stands(6, 0, 300, false)
	threeHundred, err := Compare(b, a, "b", "a")
	require.NoError(t, err)
	assert.Equal(t, seventy.Sign, threeHundred.Sign)
	// In questions the figure is the discordant pairs' alone; in points it is the stand's.
	assert.Equal(t, seventy.MDE.Questions, threeHundred.MDE.Questions)
	assert.Greater(t, seventy.MDE.Points, threeHundred.MDE.Points, "the stand's own figure")
}

// The interval is Newcombe's method 10: his worked cases of 1998 (Statist. Med. 17, 2635, Table
// III), before less after there and after less before here — the ends negated and swapped, in points.
func TestCompareIntervalByWorkedCases(t *testing.T) {
	for _, tc := range []struct {
		both, lost, won, n int
		low, high          float64
	}{
		{36, 12, 2, 50, -34.04, -5.69},
		{36, 14, 0, 50, -41.67, -15.28},
		{18, 12, 2, 50, -32.90, -5.62},
	} {
		iv := newcombe(tc.both, tc.lost, tc.won, tc.n)
		assert.InDelta(t, tc.low, iv.Low, 0.01, "(%d,%d,%d,%d)", tc.both, tc.lost, tc.won, tc.n)
		assert.InDelta(t, tc.high, iv.High, 0.01, "(%d,%d,%d,%d)", tc.both, tc.lost, tc.won, tc.n)
	}
	// No discordant pair: the interval is at zero and symmetric — the margins' own width, as the
	// paper's method 10 never gives a zero-width one — and narrower with the concordant pairs.
	ten, hundred := newcombe(10, 0, 0, 10), newcombe(100, 0, 0, 100)
	assert.Equal(t, -ten.High, ten.Low)
	assert.Equal(t, -hundred.High, hundred.Low)
	assert.Less(t, hundred.High, ten.High)
	assert.InDelta(t, 3.7, hundred.High, 0.01)
	// The quantiles the formula names.
	assert.InDelta(t, 1.959964, quantile(0.975), 1e-6)
	assert.InDelta(t, 0.841621, quantile(0.8), 1e-6)
}

// The minimum detectable effect is (z of 0.975 + z of 0.8) times the square root of pi over n: in
// points and in questions, at the discordances and the sizes of the program's stands.
func TestCompareMinimumDetectableEffect(t *testing.T) {
	const z = 2.801585 // 1.959964 + 0.841621
	for _, tc := range []struct {
		pi         float64
		n          int
		points, qs string
	}{
		{0.1, 70, "10.6", "7.4"}, {0.3, 70, "18.3", "12.8"},
		{0.1, 240, "5.7", "13.7"}, {0.3, 240, "9.9", "23.8"},
		{0.1, 400, "4.4", "17.7"}, {0.3, 400, "7.7", "30.7"},
		{0.1, 1535, "2.3", "34.7"}, {0.3, 1535, "3.9", "60.1"},
	} {
		m := mdeOf(tc.pi, tc.n)
		assert.InDelta(t, z*math.Sqrt(tc.pi/float64(tc.n)), m, 1e-6, "pi %v, n %d", tc.pi, tc.n)
		assert.Equal(t, tc.points, figure(100*m, 1), "pi %v, n %d", tc.pi, tc.n)
		assert.Equal(t, tc.qs, figure(m*float64(tc.n), 1), "pi %v, n %d", tc.pi, tc.n)
	}
}

// The words: a gain or a regression only where the sign test is under 0.05 and the difference is not
// under the minimum detectable effect; everything between is not distinguishable on this stand. The
// exit code keeps its meaning — a drop beyond the most allowed is a drop whatever the words say.
func TestComparePairedVerdict(t *testing.T) {
	for _, tc := range []struct {
		w, l, n      int
		underpowered bool
		words        string
	}{
		{6, 0, 70, true, "not distinguishable on this stand — 6 questions net, p = 0.0312, the minimum detectable effect 6.9 questions"},
		{8, 0, 70, false, "a gain — 8 questions net, p = 0.0078, the minimum detectable effect 7.9 questions"},
		{8, 1, 70, true, "not distinguishable on this stand — 7 questions net, p = 0.0391, the minimum detectable effect 8.4 questions"},
		{11, 1, 70, false, "a gain — 10 questions net, p = 0.0063, the minimum detectable effect 9.7 questions"},
		{2, 0, 70, true, "not distinguishable on this stand — 2 questions net, p = 0.5000, the minimum detectable effect 4.0 questions"},
		{1, 0, 300, true, "not distinguishable on this stand — 1 questions net, p = 1.0000, the minimum detectable effect 2.8 questions"},
	} {
		b, a := stands(tc.w, tc.l, tc.n, false)
		c, err := Compare(b, a, "before.json", "after.json")
		require.NoError(t, err)
		assert.Equal(t, tc.underpowered, c.MDE.Underpowered, "(%d,%d) of %d", tc.w, tc.l, tc.n)
		assert.Equal(t, "paired at R@5: "+tc.words+"\n", c.PairedVerdict(), "(%d,%d) of %d", tc.w, tc.l, tc.n)
		c.Gate(1)
		assert.False(t, c.Regression, "a gain is no drop")
	}
	// A regression by the words: the mirror of a gain.
	b, a := stands(0, 8, 70, false)
	c, err := Compare(b, a, "before.json", "after.json")
	require.NoError(t, err)
	assert.Equal(t, "paired at R@5: a regression — 8 questions net lost, p = 0.0078, the minimum detectable effect 7.9 questions\n", c.PairedVerdict())

	// Two lost of seventy: the words cannot tell it, and the gate still drops it — a drop beyond one.
	b, a = stands(0, 2, 70, false)
	c, err = Compare(b, a, "before.json", "after.json")
	require.NoError(t, err)
	assert.Contains(t, c.PairedVerdict(), "not distinguishable on this stand")
	c.Gate(1)
	assert.True(t, c.Regression)
	assert.Equal(t, "REGRESSION: R@5 dropped 2 questions and MRR@10 1.667; at most 1 allowed\n", c.Verdict())
	text := c.Text()
	assert.Contains(t, text, "paired at R@5: not distinguishable on this stand — -2 questions net, p = 0.5000, the minimum detectable effect 4.0 questions\nREGRESSION: R@5 dropped 2 questions")
	// A null: nothing moved, no drop, exit 0.
	b, a = stands(0, 0, 70, false)
	c, err = Compare(b, a, "before.json", "after.json")
	require.NoError(t, err)
	c.Gate(1)
	assert.False(t, c.Regression)
	assert.Equal(t, "no regression\n", c.Verdict())
	assert.Equal(t, sign{Won: 0, Lost: 0, P: 1}, c.Sign)
	assert.Equal(t, -c.Interval.High, c.Interval.Low, "nothing moved: the interval is at zero")
	assert.False(t, c.MDE.Underpowered, "nothing observed, nothing to power")
	assert.Equal(t, "paired at R@5: not distinguishable on this stand — 0 questions net, p = 1.0000, the minimum detectable effect 0.0 questions\n", c.PairedVerdict())
}

// The paired counts by category are the same walk's: a category's wins and losses at the cut of five
// with its n. A document that carries no category an id — one written before they were kept — leaves
// them absent, and the text says so.
func TestComparePairedByCategory(t *testing.T) {
	b, a := stands(2, 3, 10, true)
	c, err := Compare(b, a, "before.json", "after.json")
	require.NoError(t, err)
	require.Len(t, c.ByCategory, 2)
	// q0, q1 won (one in each category); q2, q3, q4 lost (c0: q2, q4; c1: q3).
	// R@5 by category: c0 4 of 5 before, 3 after; c1 4 of 5 both times.
	assert.Equal(t, []categoryDiff{{Category: "c0", Before: 80, After: 60, Diff: -20, N: 5, Won: new(1), Lost: new(2)}, {Category: "c1", Before: 80, After: 80, Diff: 0, N: 5, Won: new(1), Lost: new(1)}}, c.ByCategory)
	text := c.Text()
	assert.Contains(t, text, "R@5 by category       before      after       diff      n    won     lost\n")
	assert.Regexp(t, `(?m)^c0 +80\.0 +60\.0 +-20\.0 +5 +1 +2$`, text)
	assert.Regexp(t, `(?m)^c1 +80\.0 +80\.0 +0\.0 +5 +1 +1$`, text)

	b, a = stands(2, 3, 10, false)
	c, err = Compare(b, a, "before.json", "after.json")
	require.NoError(t, err)
	assert.Empty(t, c.ByCategory)
	b.ByCategory = []categoryScore{{Category: "c0", R5: 80, N: 5}}
	a.ByCategory = []categoryScore{{Category: "c0", R5: 60, N: 5}}
	c, err = Compare(b, a, "before.json", "after.json")
	require.NoError(t, err)
	require.Len(t, c.ByCategory, 1)
	assert.Nil(t, c.ByCategory[0].Won)
	assert.Contains(t, c.Text(), "paired counts by category: a document carries no category an id\n")
}

// A replay pairs the documents that scored the same questions, before and after in name order,
// whatever the order they are given in; a document over other questions makes no row. A row
// carries the four figures of its comparison and the day of each document.
func TestReplay(t *testing.T) {
	b, a := stands(6, 0, 70, false)
	day := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	b.At, a.At = day, day.Add(24*time.Hour)
	other, _ := stands(6, 0, 69, false)
	rows, err := Replay([]ReplayDocument{{Name: "z/a", Doc: a}, {Name: "b", Doc: b}, {Name: "m", Doc: other}})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "b", rows[0].Before, "before and after in name order")
	assert.Equal(t, "z/a", rows[0].After)
	assert.Equal(t, "2026-12-17", rows[0].BeforeDay)
	assert.Equal(t, "2026-12-18", rows[0].AfterDay)
	assert.Equal(t, 70, rows[0].Answerable)
	assert.Equal(t, sign{Won: 6, Lost: 0, P: 2.0 / 64}, rows[0].Sign)
	assert.Contains(t, rows[0].PairedWords, "not distinguishable")
	assert.Regexp(t, `(?m)^b\s+2026-12-17\s+z/a\s+2026-12-18`, ReplayText(rows))
	// One document makes no row: an empty list, not none.
	rows, err = Replay([]ReplayDocument{{Name: "b", Doc: b}})
	require.NoError(t, err)
	assert.NotNil(t, rows)
	assert.Empty(t, rows)
}
