package eval

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	goldPathA        = "made/a.md"
	categoryExact    = "exact"
	categoryMorph    = "morph"
	categoryXling    = "xling"
	categoryNegative = "negative"
)

// A made-up set of six questions — five answerable and one negative — and
// one arm over it. The numbers are written by hand next to the test.
func madeUp() (set []Question, arm map[string]Hits) {
	set = []Question{
		{ID: "q1", Question: "one", Category: categoryExact, Gold: []string{goldPathA}},
		{ID: "q2", Question: "two", Category: categoryExact, Gold: []string{"made/b.md", "made/c.md"}},
		{ID: "q3", Question: "three", Category: categoryMorph, Gold: []string{"made/d.md"}},
		{ID: "q4", Question: "four", Category: categoryMorph, Gold: []string{"made/e.md"}},
		{ID: "q5", Question: "five", Category: categoryXling, Gold: []string{"made/f.md"}},
		{ID: "n1", Question: "six", Category: categoryNegative},
	}
	arm = map[string]Hits{
		// A file twice counts once: the gold is the second distinct file.
		"q1": {Paths: []string{"x", "a", "x", "b"}, Mode: ModeVector},
		// Any gold file is a hit: c is one.
		"q2": {Paths: []string{"c", "b"}, Mode: ModeVector},
		"q3": {Paths: []string{"x", "y", "z", "d"}, Mode: ModeVector},
		"q4": {Paths: []string{"x", "y", "z", "w", "v", "e"}, Mode: ModeVector},
		// An empty answer.
		"q5": {Paths: []string{}, Mode: ModeVector},
		"n1": {Paths: []string{"x"}, Mode: ModeVector},
	}
	return set, arm
}

func TestScoreOnAMadeUpSet(t *testing.T) {
	qs, arm := madeUp()
	s, err := Score(qs, arm)
	require.NoError(t, err)

	// The ranks: q1 2, q2 1, q3 4, q4 6, q5 0 — of five answerable questions.
	require.Equal(t, map[string]int{"q1": 2, "q2": 1, "q3": 4, "q4": 6, "q5": 0}, s.Ranks)
	// R@1 1/5, R@3 2/5, R@5 3/5, R@10 4/5.
	assert.InDelta(t, 20.0, s.R1, 1e-9)
	assert.InDelta(t, 40.0, s.R3, 1e-9)
	assert.InDelta(t, 60.0, s.R5, 1e-9)
	assert.InDelta(t, 80.0, s.R10, 1e-9)
	// (1/2 + 1/1 + 1/4 + 1/6) / 5 = 0.3833…
	assert.InDelta(t, 0.383, s.MRR10, 1e-9)
	assert.Equal(t, 6, s.Questions)
	assert.Equal(t, 5, s.Answerable)
	assert.Equal(t, 1, s.Negative)
	assert.Equal(t, 1, s.NegativesReturned)
	// exact 2 of 2, morph 1 of 2, xling 0 of 1; multi and current have no
	// question and are named by no row.
	require.Len(t, s.ByCategory, 3)
	assert.Equal(t, []CategoryScore{{categoryExact, 100.0, 2}, {categoryMorph, 50.0, 2}, {categoryXling, 0.0, 1}}, s.ByCategory)
}

// The figures print as the script's do: to one decimal, and the MRR to three.
func TestScoreRoundsAsTheScriptDoes(t *testing.T) {
	qs, arm := madeUp()
	s, err := Score(qs, arm)
	require.NoError(t, err)
	assert.Equal(t, "20.0", strconv.FormatFloat(s.R1, 'f', 1, 64))
	assert.Equal(t, "60.0", strconv.FormatFloat(s.R5, 'f', 1, 64))
	assert.Equal(t, "0.383", strconv.FormatFloat(s.MRR10, 'f', 3, 64))
}

// rounded is Python's round: the exact binary double, a tie to an even digit.
// Each line was round(x, n) in Python 3 on 2026-12-05.
func TestRoundedIsPythonsRound(t *testing.T) {
	for _, tc := range []struct {
		x    float64
		n    int
		want float64
	}{
		{6.25, 1, 6.2},   // exactly halfway, to even
		{6.75, 1, 6.8},   // exactly halfway, to even
		{6.35, 1, 6.3},   // the double is under the half
		{2.5, 0, 2},      // to even
		{3.5, 0, 4},      // to even
		{0.125, 2, 0.12}, // to even
		{0.375, 2, 0.38}, // to even
		{58.571428571428573, 1, 58.6},
		{0.7607142857142857, 3, 0.761},
		{0.4191156462585033, 3, 0.419},
		{80, 1, 80},
	} {
		assert.InDelta(t, tc.want, rounded(tc.x, tc.n), 1e-9, "round(%v, %d)", tc.x, tc.n)
	}
}

func TestScoreRefusesWhatTheScriptWouldNotRead(t *testing.T) {
	qs, arm := madeUp()
	t.Run("an id twice", func(t *testing.T) {
		_, err := Score(append(qs, qs[0]), arm)
		require.ErrorIs(t, err, ErrDuplicateID)
	})
	t.Run("a gold file with no bundle", func(t *testing.T) {
		odd := append([]Question(nil), qs...)
		odd[0].Gold = []string{"a.md"}
		_, err := Score(odd, arm)
		require.ErrorIs(t, err, ErrGoldPath)
	})
	t.Run("no answerable question", func(t *testing.T) {
		_, err := Score(qs[5:], arm)
		require.ErrorIs(t, err, ErrNoAnswerable)
	})
	t.Run("an answer missing", func(t *testing.T) {
		short := map[string]Hits{}
		for id, h := range arm {
			if id != "q3" && id != "q4" {
				short[id] = h
			}
		}
		_, err := Score(qs, short)
		require.ErrorIs(t, err, ErrIncompleteArm)
		assert.Contains(t, err.Error(), "2 of 5")
	})
}

// A negative the hit list has no answer for returned nothing, as the script
// reads it (`per_q.get(qid, …)`): only the answerable must all be there.
func TestANegativeMissingFromTheArmReturnedNothing(t *testing.T) {
	qs := []Question{
		{ID: "q1", Category: categoryExact, Gold: []string{goldPathA}},
		{ID: "n1", Category: categoryNegative},
		{ID: "n2", Category: categoryNegative},
	}
	s, err := Score(qs, map[string]Hits{"q1": {Paths: []string{"a"}}, "n2": {Paths: []string{"x"}}})
	require.NoError(t, err)
	assert.Equal(t, 2, s.Negative)
	assert.Equal(t, 1, s.NegativesReturned)
	assert.InDelta(t, 100.0, s.R5, 1e-9)
	assert.InDelta(t, 1.0, s.MRR10, 1e-9)
}

func TestScoreOrdersNewCategoriesAfterTheOriginalCategories(t *testing.T) {
	qs := []Question{
		{ID: "q1", Category: "2", Gold: []string{goldPathA}},
		{ID: "q2", Category: categoryExact, Gold: []string{"made/b.md"}},
		{ID: "q3", Category: "1", Gold: []string{"made/c.md"}},
		{ID: "q4", Category: "5"},
	}
	s, err := Score(qs, map[string]Hits{"q1": {Paths: []string{"a"}}, "q2": {Paths: []string{"x"}}, "q3": {}})
	require.NoError(t, err)
	assert.InDelta(t, 33.3, s.R1, 1e-9)
	assert.Equal(t, []CategoryScore{{categoryExact, 0, 1}, {"1", 0, 1}, {"2", 100, 1}}, s.ByCategory)
}

func TestLoadQuestionsAndLoadArm(t *testing.T) {
	qs, arm := madeUp()
	dir := t.TempDir()
	set, hits := filepath.Join(dir, "questions.json"), filepath.Join(dir, "arm.json")
	raw, err := json.Marshal(qs)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(set, raw, 0o600))
	raw, err = json.Marshal(map[string]any{"summary": map[string]int{"questions": 6}, "rank": map[string]int{"q1": 2}, "raw": arm})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(hits, raw, 0o600))

	loaded, err := LoadQuestions(set)
	require.NoError(t, err)
	assert.Equal(t, qs, loaded)
	kept, err := LoadArm(hits)
	require.NoError(t, err)
	assert.Equal(t, arm, kept)
}

// Nothing of a private file reaches an error: not its text, not its offset's
// neighbourhood — the shape it should have, and where it broke.
func TestLoadRefusesWithoutQuotingTheFile(t *testing.T) {
	dir := t.TempDir()
	secret := "a private question nobody may read"
	for name, load := range map[string]func(string) error{
		"questions": func(p string) error { _, err := LoadQuestions(p); return err },
		fieldArm:    func(p string) error { _, err := LoadArm(p); return err },
	} {
		path := filepath.Join(dir, name+".json")
		for _, body := range []string{"{\"q9\": \"" + secret + "\"}", secret + " @"} {
			require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
			err := load(path)
			require.Error(t, err, name)
			assert.NotContains(t, err.Error(), secret, name)
			assert.NotContains(t, err.Error(), "q9", name)
		}
	}
	// Not the runner's shape: no "raw".
	path := filepath.Join(dir, "harness.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"an arm": []}`), 0o600))
	_, err := LoadArm(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not in the runner's shape")
	// A file that is not there.
	_, err = LoadQuestions(filepath.Join(dir, "missing.json"))
	require.Error(t, err)
	assert.ErrorIs(t, err, os.ErrNotExist)
}

// The metrics marshal as the figures print — numbers that are numbers, never
// NaN, which is not JSON — and the ranks are the answerable questions' alone.
func TestScoreMarshals(t *testing.T) {
	qs, arm := madeUp()
	s, err := Score(qs, arm)
	require.NoError(t, err)
	assert.False(t, math.IsNaN(s.MRR10))
	raw, err := json.Marshal(s.Metrics)
	require.NoError(t, err)
	assert.JSONEq(t, `{"questions":6,"answerable":5,"negative":1,"R@1":20,"R@3":40,"R@5":60,"R@10":80,"MRR@10":0.383,`+
		`"R@5_by_category":[{"category":"exact","R@5":100,"n":2},{"category":"morph","R@5":50,"n":2},`+
		`{"category":"xling","R@5":0,"n":1}],"negative_returned":1}`, string(raw))
	// Result flattens the metrics beside the ranks.
	raw, err = json.Marshal(s)
	require.NoError(t, err)
	assert.JSONEq(t, `{"questions":6,"answerable":5,"negative":1,"R@1":20,"R@3":40,"R@5":60,"R@10":80,`+
		`"MRR@10":0.383,"R@5_by_category":[{"category":"exact","R@5":100,"n":2},{"category":"morph","R@5":50,"n":2},`+
		`{"category":"xling","R@5":0,"n":1}],"negative_returned":1,"rank":{"q1":2,"q2":1,"q3":4,"q4":6,"q5":0}}`, string(raw))
}

// judged is a made-up set over the files of madeUp, each question naming the passage its right excerpt
// holds, and the arm with a run's flags beside its paths.
func judgedSet() (set []Question, arm map[string]Hits) {
	byHeading := &Judgment{Heading: "Refunds"}
	set = []Question{
		{ID: "q1", Question: "one", Category: categoryExact, Gold: []string{goldPathA}, Passage: byHeading},
		{ID: "q2", Question: "two", Category: categoryExact, Gold: []string{"made/b.md", "made/c.md"}, Passage: &Judgment{Fact: "by Friday"}},
		{ID: "q3", Question: "three", Category: categoryMorph, Gold: []string{"made/d.md"}, Passage: byHeading},
		{ID: "q4", Question: "four", Category: categoryMorph, Gold: []string{"made/e.md"}, Passage: &Judgment{Heading: "ignored", Fact: "nothing"}},
		{ID: "n1", Question: "six", Category: categoryNegative},
	}
	arm = map[string]Hits{
		// x is not gold whatever its excerpt; a is gold and right: the passage's rank is 2, the file's.
		"q1": {Paths: []string{"x", "a", "x", "b"}, Passage: []bool{true, true, false, false}},
		// c is gold and holds the fact; b is gold and does not: the file's rank is 1, the passage's 1.
		"q2": {Paths: []string{"c", "b"}, Passage: []bool{true, false}},
		// d is gold at 4 with a wrong excerpt: a file hit, no passage hit.
		"q3": {Paths: []string{"x", "y", "z", "d"}, Passage: []bool{false, false, false, false}},
		// The file's first hit opens a wrong excerpt; its second a right one: the file is judged by its first.
		"q4": {Paths: []string{"x", "e", "e"}, Passage: []bool{false, false, true}},
		"n1": {Paths: []string{"x"}, Passage: []bool{true}},
	}
	return set, arm
}

// The figures by passage are apart from the figures by file: the same answers, a hit counted when it
// is the right file with a right excerpt, over the judged examples alone. A flag on a file that is not
// gold is nothing.
func TestScoreCountsTheFileAndThePassageApart(t *testing.T) {
	set, arm := judgedSet()
	s, err := Score(set, arm)
	require.NoError(t, err)
	// By file: q1 2, q2 1, q3 4, q4 2.
	assert.Equal(t, map[string]int{"q1": 2, "q2": 1, "q3": 4, "q4": 2}, s.Ranks)
	assert.InDelta(t, 25.0, s.R1, 1e-9)
	assert.InDelta(t, 100.0, s.R5, 1e-9)
	// By passage: q1 2, q2 1, q3 0, q4 0 — of four judged.
	require.NotNil(t, s.Passage)
	assert.Equal(t, 4, s.Passage.Judged)
	assert.Equal(t, map[string]int{"q1": 2, "q2": 1, "q3": 0, "q4": 0}, s.Passage.Rank)
	assert.InDelta(t, 25.0, s.Passage.R1, 1e-9)
	assert.InDelta(t, 50.0, s.Passage.R3, 1e-9)
	assert.InDelta(t, 50.0, s.Passage.R5, 1e-9)
	assert.InDelta(t, 50.0, s.Passage.R10, 1e-9)
	// (1/2 + 1) / 4.
	assert.Equal(t, "0.375", strconv.FormatFloat(s.Passage.MRR10, 'f', 3, 64))
	// The negative is judged by nothing.
	assert.NotContains(t, s.Passage.Rank, "n1")
}

// A right file among the first five with a wrong excerpt is no passage hit, and its id stands in the
// list of a scored document; a document not judged by passage has no list.
func TestWrongExcerptIsListedById(t *testing.T) {
	set, arm := judgedSet()
	s, err := Score(set, arm)
	require.NoError(t, err)
	doc, err := ScoreKept(set, arm, "kept.json", time.Time{})
	require.NoError(t, err)
	assert.Equal(t, []string{"q3", "q4"}, WrongExcerpt(doc))
	assert.Equal(t, s.Passage, doc.Passage, "the scored document carries the figures by passage")

	plain, plainArm := madeUp()
	doc, err = ScoreKept(plain, plainArm, "kept.json", time.Time{})
	require.NoError(t, err)
	assert.Nil(t, doc.Passage)
	assert.Nil(t, WrongExcerpt(doc))
}

// A path-only set scores as it did — the same digits, rounding included — and its document has no
// passage: a set that carries no judgment moves no figure by file. The same answers over the judged
// set with no flag score by file alone too.
func TestAPathOnlySetScoresAsBefore(t *testing.T) {
	plain, plainArm := madeUp()
	before, err := Score(plain, plainArm)
	require.NoError(t, err)
	assert.Nil(t, before.Passage)
	raw, err := json.Marshal(before)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "passage")

	set, arm := judgedSet()
	// The same paths as the judged arm, with no flag: the file's figures alone, and no passage.
	unflagged := make(map[string]Hits, len(arm))
	for id, h := range arm {
		unflagged[id] = Hits{Paths: h.Paths}
	}
	s, err := Score(set, unflagged)
	require.NoError(t, err)
	assert.Nil(t, s.Passage)
	// A flag short of the paths is no judgment of the answer.
	short := map[string]Hits{}
	for id, h := range arm {
		short[id] = Hits{Paths: h.Paths, Passage: h.Passage[:len(h.Paths)-1]}
	}
	s, err = Score(set, short)
	require.NoError(t, err)
	assert.Nil(t, s.Passage)
}

// The public split files still load, and a set made of their ids — path-only — scores by file with no
// passage: what a question set of to-day reads.
func TestPublicSplitsStillLoadAndScoreAsToday(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "eval", "splits", "*.json"))
	require.NoError(t, err)
	require.NotEmpty(t, files)
	for _, file := range files {
		sp, err := LoadSplit(file)
		require.NoError(t, err, file)
		var set []Question
		arm := map[string]Hits{}
		for i, id := range slices.Concat(sp.Dev, sp.Holdout) {
			gold := fmt.Sprintf("%s/doc-%d.md", sp.Set, i)
			set = append(set, Question{ID: id, Category: categoryExact, Gold: []string{gold}})
			arm[id] = Hits{Paths: []string{"doc-" + strconv.Itoa(i)}}
		}
		s, err := Score(set, arm)
		require.NoError(t, err, file)
		assert.Nil(t, s.Passage, file)
		assert.InDelta(t, 100.0, s.R1, 1e-9, file)
		cols, err := sp.Columns(s.Ranks, Figures{R1: s.R1}, "")
		require.NoError(t, err, file)
		assert.InDelta(t, 100.0, cols.Holdout.R1, 1e-9, file)
	}
}
