package eval

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
)

const goldBG = "b/g.md"

func hit(path string, score float32) service.Hit {
	return service.Hit{Bundle: "b", Path: path, Score: score}
}

func priorPaths(hits []service.Hit) []string {
	out := make([]string, 0, len(hits))
	for i := range hits {
		out = append(out, hits[i].Path)
	}
	return out
}

func TestParsePriorTakesTheGrid(t *testing.T) {
	for _, tc := range []struct {
		s, name string
		lambda  float64
	}{
		{"use-00", PriorUse, 0}, {"use-05", PriorUse, 0.05}, {"links-10", PriorLinks, 0.1}, {"age-20", PriorAge, 0.2},
	} {
		p, err := ParsePrior(tc.s)
		require.NoError(t, err, tc.s)
		assert.Equal(t, tc.name, p.Name, tc.s)
		assert.InDelta(t, tc.lambda, p.Lambda, 1e-12, tc.s)
		assert.Equal(t, tc.s, p.String(), "a name is read back as it was written")
	}
	for _, s := range []string{"", "use", "use-5", "use-15", "use-25", "vector-05", "use-05-10", "use-0a"} {
		_, err := ParsePrior(s)
		require.ErrorIs(t, err, ErrUnknownPrior, s)
	}
	assert.NotEmpty(t, ErrUnknownPrior.Error())
	// A list is read apart by commas; nothing is nil.
	list, err := ParsePriors("use-05, links-20")
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, "links-20", list[1].String())
	none, err := ParsePriors("")
	require.NoError(t, err)
	assert.Nil(t, none)
}

func TestPriorUseCountsTheDevsAnswersAndReranksTheHoldout(t *testing.T) {
	p, err := ParsePrior("use-05")
	require.NoError(t, err)
	// The counter: what the dev half's top-8 gave, by bundle and path.
	p.counts[priorKey(&service.Hit{Bundle: "b", Path: "a"})] = 4
	p.counts[priorKey(&service.Hit{Bundle: "b", Path: "c"})] = 1
	// A holdout answer: the best-scored concept was never given, the second
	// four times — the second goes first.
	hits := []service.Hit{hit("z", 0.71), hit("a", 0.70), hit("c", 0.69)}
	require.NoError(t, p.rerank(context.Background(), hits))
	assert.Equal(t, []string{"a", "z", "c"}, priorPaths(hits))
	assert.InDelta(t, 0.75, hits[0].Score, 1e-6)
	// The count is divided by the answer's own best: c's is a quarter of it.
	assert.InDelta(t, 0.69+0.05*0.25, hits[2].Score, 1e-6)
	// A bundle is part of the key: another bundle's concept of the same
	// path counts nothing.
	p.counts = map[string]int{}
	p.counts["other\x1fq"] = 3
	hits = []service.Hit{hit("r", 0.5), hit("q", 0.4)}
	require.NoError(t, p.rerank(context.Background(), hits))
	assert.Equal(t, []string{"r", "q"}, priorPaths(hits), "an answer whose concepts were never given keeps its order")
	// Nothing is read of the store for use.
	assert.Empty(t, p.read)
}

func TestPriorLinksDividesByTheAnswersBest(t *testing.T) {
	p, err := ParsePrior("links-20")
	require.NoError(t, err)
	reads := map[string]int{}
	p.inOf = func(_ context.Context, _, path string) (int, error) {
		reads[path]++
		switch path {
		case "a":
			return 10, nil
		case "b":
			return 5, nil
		}
		return 0, nil
	}
	hits := []service.Hit{hit("z", 0.71), hit("a", 0.70), hit("a", 0.65), hit("b", 0.69)}
	require.NoError(t, p.rerank(context.Background(), hits))
	// a: +0,2, b: +0,1 — both of a's chunks share its bonus; z: nothing.
	assert.Equal(t, []string{"a", "a", "b", "z"}, priorPaths(hits))
	assert.InDelta(t, 0.79, hits[2].Score, 1e-6)
	// A concept is read once however many of its chunks the answer holds.
	assert.Equal(t, map[string]int{"a": 1, "b": 1, "z": 1}, reads)
	// An error of a read is the run's.
	p.inOf = func(context.Context, string, string) (int, error) { return 0, assert.AnError }
	assert.ErrorIs(t, p.rerank(context.Background(), []service.Hit{hit("new", 0.5)}), assert.AnError)
}

func TestPriorAgeIsTheFormulaAgainstTheRunsClock(t *testing.T) {
	p, err := ParsePrior("age-10")
	require.NoError(t, err)
	ref := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	p.reference = ref
	p.dateOf = func(_ context.Context, _, path string) (time.Time, error) {
		switch path {
		case "old":
			return ref.Add(-20 * 24 * time.Hour), nil
		case "new":
			return ref.Add(-10 * 24 * time.Hour), nil
		case "future":
			return ref.Add(24 * time.Hour), nil
		}
		return time.Time{}, nil // no date: the corpus's concepts without one
	}
	hits := []service.Hit{hit("old", 0.80), hit("new", 0.75), hit("future", 0.5), hit("none", 0.9)}
	require.NoError(t, p.rerank(context.Background(), hits))
	// salience 1, no access term: e^(−λ·days) — e^(−1) and e^(−2); a
	// concept past the clock is today's (1); one without a date is today's.
	assert.Equal(t, []string{"none", "future", "new", "old"}, priorPaths(hits))
	assert.InDelta(t, 1.5, hits[1].Score, 1e-6)
	assert.InDelta(t, 0.75+math.Exp(-1), hits[2].Score, 1e-6)
	assert.InDelta(t, 0.80+math.Exp(-2), hits[3].Score, 1e-6)
	f := p.figures()
	assert.Equal(t, 3, f.Dated, "three of the four carry a date")
	assert.Equal(t, 4, f.Read)
}

func TestPriorAtLambdaZeroIsTheArmItRidesOn(t *testing.T) {
	for _, s := range []string{"use-00", "age-00", "links-00"} {
		p, err := ParsePrior(s)
		require.NoError(t, err)
		p.counts[priorKey(&service.Hit{Bundle: "b", Path: "q"})] = 9
		p.inOf = func(context.Context, string, string) (int, error) { return 9, nil }
		p.dateOf = func(context.Context, string, string) (time.Time, error) { return time.Now(), nil }
		hits := []service.Hit{hit("z", 0.5), hit("q", 0.4)}
		require.NoError(t, p.rerank(context.Background(), hits))
		assert.Equal(t, []string{"z", "q"}, priorPaths(hits), s)
		assert.InDelta(t, 0.4, hits[1].Score, 1e-6, s)
		// And nothing is asked to feed it.
		require.NoError(t, p.prepare(context.Background(), nil, nil, &Options{}))
		assert.Equal(t, 0, p.fed)
	}
	// Use and age need the dev half: refused before anything is asked.
	for _, s := range []string{"use-05", "age-10"} {
		p, err := ParsePrior(s)
		require.NoError(t, err)
		require.ErrorIs(t, p.prepare(context.Background(), nil, nil, &Options{}), ErrPriorNeedsSplit, s)
	}
	// Links reads nothing until an answer is ranked.
	p, err := ParsePrior("links-05")
	require.NoError(t, err)
	assert.NoError(t, p.prepare(context.Background(), nil, nil, &Options{}))
}

func TestConceptDateReadsTheFrontmatter(t *testing.T) {
	want := time.Date(2023, 7, 14, 15, 30, 0, 0, time.UTC)
	for i, front := range []string{
		"x-locomo-date: \"2023-07-14 15:30:00\"\n",
		"x-locomo-date: 2023-07-14T15:30:00Z\n",
		"date: 2023-07-14\n",
		"tags: [a, b]\nupdated: \"2023-07-14 15:30:00\"\n",
		// LoCoMo's own: a session's date, quoted, the clock before the day.
		"x-locomo-date: \"3:30 pm on 14 July, 2023\"\n",
	} {
		d, ok := conceptDate("---\n" + front + "---\n# A concept\n")
		require.True(t, ok, front)
		assert.Equal(t, "2023-07-14", d.Format("2006-01-02"), front)
		if i != 2 {
			assert.True(t, d.Equal(want), front)
		}
	}
	for _, content := range []string{"", "# No frontmatter\n", "---\ntitle: x\n---\n", "---\ndate: not a date\n---\n"} {
		_, ok := conceptDate(content)
		assert.False(t, ok, content)
	}
}

func TestNDCG10IsBinaryOverTheDistinctFiles(t *testing.T) {
	sp := &Split{Set: "s", Dev: []string{"d1", "d2"}, Holdout: []string{"h1"}}
	qs := []Question{
		{ID: "d1", Gold: []string{goldBG}},
		{ID: "d2", Gold: []string{goldBG}},
		{ID: "h1", Gold: []string{goldBG, "b/h.md"}},
		{ID: "n", Gold: nil},
	}
	arm := map[string]Hits{
		"d1": {Paths: []string{"g", "x"}},                // the gold first: 1
		"d2": {Paths: []string{"x", "g"}},                // second: 1 / log2(3)
		"h1": {Paths: []string{"x", "g", "y", "h", "z"}}, // two of two at 2 and 4
		"n":  {Paths: nil},
	}
	got := ndcg10(qs, arm, sp)
	one := 1 / math.Log2(3)
	two := (one + 1/math.Log2(5)) / (1 + one)
	// A figure is a share in percent to one decimal, as the recall is.
	assert.InDelta(t, 100*(1+one)/2, got.Dev, 0.05+1e-9)
	assert.InDelta(t, 100*two, got.Holdout, 0.05+1e-9)
	assert.InDelta(t, 100*(1+one+two)/3, got.All, 0.05+1e-9)
	// A chunk of the same concept twice is one file: d2's gold is second.
	arm["d2"] = Hits{Paths: []string{"x", "x", "g"}}
	assert.InDelta(t, 100*(1+one)/2, ndcg10(qs, arm, sp).Dev, 0.05+1e-9)
	// Without a split the columns are empty and the whole set is the mean.
	whole := ndcg10(qs, arm, nil)
	assert.InDelta(t, 0.0, whole.Dev, 1e-9)
	assert.InDelta(t, got.All, whole.All, 1e-9)
}
