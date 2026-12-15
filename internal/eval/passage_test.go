package eval

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The synthetic fixtures of a passage judgment: three shapes, each a small invented bundle with its
// judged examples (`testdata/passage/<shape>/bundle`, `questions.json`). The gold of every example
// names its shape's slug.
var passageFixtures = []struct{ shape, slug string }{
	{"repeated", "passage-repeated"},
	{"headings", "passage-headings"},
	{"xling", "passage-xling"},
}

func fixtureQuestions(t *testing.T, shape string) []Question {
	t.Helper()
	qs, err := LoadQuestions(filepath.Join("testdata", "passage", shape, "questions.json"))
	require.NoError(t, err)
	return qs
}

func fixtureBundle(shape string) string {
	return filepath.Join("testdata", "passage", shape, "bundle")
}

// sentences are the fixtures' own texts: every line of a body that is no heading and no front matter,
// with every question and every fact — none of them is to reach a raw file or a report.
func sentences(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, f := range passageFixtures {
		files, err := filepath.Glob(filepath.Join(fixtureBundle(f.shape), "*.md"))
		require.NoError(t, err)
		for _, file := range files {
			raw, err := os.ReadFile(file)
			require.NoError(t, err)
			body := strings.SplitN(string(raw), "\n---\n", 2)
			require.Len(t, body, 2, file)
			for line := range strings.SplitSeq(body[1], "\n") {
				line = strings.TrimSpace(line)
				if line != "" && !strings.HasPrefix(line, "#") {
					out = append(out, line)
				}
			}
		}
		for _, q := range fixtureQuestions(t, f.shape) {
			out = append(out, q.Question)
			if q.Passage != nil && q.Passage.Fact != "" {
				out = append(out, q.Passage.Fact)
			}
		}
	}
	return out
}

// handmade is a hand-made answer by a hit's path, heading and text.
type handmade struct {
	path, heading, text string
}

// judgeHandmade judges a hand-made answer as a run does: the flags, one a hit.
func judgeHandmade(t *testing.T, q *Question, hits []handmade) []bool {
	t.Helper()
	serviceHits := make([]service.Hit, len(hits))
	for i, h := range hits {
		serviceHits[i] = service.Hit{Bundle: "passage", Path: h.path, Heading: h.heading, Text: h.text}
	}
	return judge(q, serviceHits, corpusHits(serviceHits, "passage"))
}

// The three shapes, each judged right and wrong by hand-made answers: a hit under the named heading
// or holding the fact is right on a gold file alone, and the judgment reads no model.
func TestFixturesAreJudgedByHandMadeAnswers(t *testing.T) {
	for _, tc := range []struct {
		shape string
		hits  []handmade
		want  map[string][]bool
	}{
		{
			// One sentence in two sections: the heading tells them apart; the fact is in both.
			shape: "repeated",
			hits: []handmade{
				{"requests", "Requests > Registration", "Every request is confirmed within two working days."},
				{"requests", "Requests > Refunds", "Every request is confirmed within two working days."},
				{"offices", "Requests > Registration", "Every request is confirmed within two working days."},
			},
			want: map[string][]bool{"rep-1": {true, false, false}, "rep-2": {true, true, false}},
		},
		{
			// Two headings followed by the same words: the text alone does not tell the sections apart.
			shape: "headings",
			hits: []handmade{
				{"desk", "Conference desk > Registration", "The desk closes by Friday. Bring a photo ID to sign up."},
				{"desk", "Conference desk > REFUNDS", "The desk closes by Friday. Refunds reach the card in ten days."},
			},
			want: map[string][]bool{"head-1": {false, true}, "head-2": {true, false}},
		},
		{
			// A question in English, its answer written in Russian: the judgment is in the answer's language.
			shape: "xling",
			hits: []handmade{
				{"parking", "Парковка у склада > Курьеры", "Курьерам отведён ряд у южных ворот."},
				{"parking", "Парковка у склада > Гостевые места", "Гостевые машины ставятся у северных ворот."},
			},
			want: map[string][]bool{"xling-1": {false, true}, "xling-2": {true, false}},
		},
	} {
		t.Run(tc.shape, func(t *testing.T) {
			qs := fixtureQuestions(t, tc.shape)
			for i := range qs {
				q := &qs[i]
				flags := judgeHandmade(t, q, tc.hits)
				if q.Passage.none() {
					assert.Nil(t, flags, "question %s names no passage", q.ID)
					continue
				}
				assert.Equal(t, tc.want[q.ID], flags, "question %s", q.ID)
			}
		})
	}
}

// The judgment reads letters' case and whitespace aside, and a heading by the section's last name.
func TestJudgmentReadsCaseAndWhitespaceAside(t *testing.T) {
	j := &Judgment{Heading: "Refunds", Fact: "by Friday"}
	assert.True(t, j.right(" Conference   desk >\nREFUNDS ", "x"))
	assert.True(t, j.right("", "The desk closes   BY\nfriday."))
	assert.False(t, j.right("Conference desk > Registration", "The desk closes at noon."))
	assert.False(t, j.right("Refunds policy", "The desk closes at noon."), "a section is named whole, not by its beginning")
	assert.False(t, (&Judgment{}).right("Refunds", "by Friday"), "a judgment naming neither judges nothing right")
}

// A run judges every hit of a judged question through the service in process — the fake embedder, no
// network — and the judgment agrees with what the answer carries: a hit is right when it is a gold
// file under the heading or holding the fact. The raw file carries flags alone: none of the fixtures'
// sentences is in it, nor in the report.
func TestRunJudgesEveryHitOfAFixture(t *testing.T) {
	svc := serviceOf(t, true)
	index := func(ctx context.Context) (IndexStep, error) {
		r, err := svc.IndexPending(ctx, 64)
		return IndexStep{Embedded: r.Embedded, Failed: r.Failed}, err
	}
	texts := sentences(t)
	require.NotEmpty(t, texts)
	for _, f := range passageFixtures {
		t.Run(f.shape, func(t *testing.T) {
			qs := fixtureQuestions(t, f.shape)
			rep, err := Run(t.Context(), svc, &Options{Corpus: fixtureBundle(f.shape), Questions: qs, Slug: f.slug, Mode: ModeHybrid, Wrap: true, Actor: nameTest, IndexStep: index})
			require.NoError(t, err)
			require.NotNil(t, rep.Passage)
			assert.Equal(t, len(qs)-count(qs, func(q Question) bool { return q.Passage.none() }), rep.Passage.Judged)

			// The same search, asked again, carries each hit's heading and text: the run's flags are
			// what the judgment makes of them, written out here — a gold file under the heading or
			// holding the fact — and no answer holds a hit the run left unjudged.
			tok := &store.Token{Name: nameTest}
			for _, q := range qs {
				res, err := ask(t.Context(), svc, tok, q.Question, rep.Arm.Limit, nil, nil, false, serviceMode(ModeHybrid))
				require.NoError(t, err)
				kept := rep.raw[q.ID]
				require.Equal(t, corpusHits(res.Hits, f.slug).Paths, kept.Paths, "question %s", q.ID)
				if q.Passage.none() {
					assert.Nil(t, kept.Passage, "question %s names no passage", q.ID)
					continue
				}
				require.Len(t, kept.Passage, len(kept.Paths), "question %s: a flag a hit", q.ID)
				for i, h := range res.Hits {
					gold := (f.slug + "/" + kept.Paths[i]) == strings.TrimSuffix(q.Gold[0], ".md")
					want := gold && (q.Passage.Heading != "" && under(h.Heading, q.Passage.Heading) ||
						q.Passage.Fact != "" && strings.Contains(fold(h.Text), fold(q.Passage.Fact)))
					assert.Equal(t, want, kept.Passage[i], "question %s, hit %d", q.ID, i)
				}
			}

			out := t.TempDir()
			rawPath := filepath.Join(out, "answers.json")
			require.NoError(t, WriteRaw(rawPath, rep))
			raw, err := os.ReadFile(rawPath)
			require.NoError(t, err)
			doc, err := json.Marshal(rep)
			require.NoError(t, err)
			for _, s := range texts {
				assert.NotContains(t, string(raw), s)
				assert.NotContains(t, string(doc), s)
			}
			arm, err := LoadArm(rawPath)
			require.NoError(t, err)
			again, err := Score(qs, arm)
			require.NoError(t, err)
			assert.Equal(t, rep.Passage, again.Passage, "the kept answer scores as the run did")
			assert.Equal(t, rep.Rank, again.Ranks)
		})
	}
}

// A hit list without flags — a kept answer of a path-only run, or one written before the judgment —
// scores the files alone: the passage figures are absent and the file figures are the run's.
func TestAHitListWithoutFlagsScoresFilesAlone(t *testing.T) {
	svc := serviceOf(t, true)
	for _, f := range passageFixtures {
		qs := fixtureQuestions(t, f.shape)
		rep, err := Run(t.Context(), svc, &Options{Corpus: fixtureBundle(f.shape), Questions: qs, Slug: f.slug, Mode: ModeFTS, Wrap: true, Actor: nameTest})
		require.NoError(t, err)
		plain := make(map[string]Hits, len(rep.raw))
		for id, h := range rep.raw {
			plain[id] = Hits{Paths: h.Paths, Mode: h.Mode}
		}
		s, err := Score(qs, plain)
		require.NoError(t, err)
		assert.Nil(t, s.Passage)
		assert.Equal(t, rep.Rank, s.Ranks)
		assert.Equal(t, rep.Metrics.R5, s.R5)
	}
}

// A comparison of two judged documents lists, by id alone, the questions whose right file is among
// the first five with a wrong excerpt, in each document; one of two documents not judged carries no
// passage at all.
func TestCompareListsTheWrongExcerptIds(t *testing.T) {
	set, arm := judgedSet()
	before, err := ScoreKept(set, arm, "before.json", time.Time{})
	require.NoError(t, err)
	moved := map[string]Hits{}
	for id, h := range arm {
		moved[id] = Hits{Paths: h.Paths, Passage: slices.Clone(h.Passage)}
	}
	// q3's file is right at 4 and its excerpt right there now; q1's first gold hit opens the wrong one.
	moved["q3"].Passage[3] = true
	moved["q1"].Passage[1] = false
	after, err := ScoreKept(set, moved, "after.json", time.Time{})
	require.NoError(t, err)
	c, err := Compare(before, after, before.Source, after.Source)
	require.NoError(t, err)
	assert.Equal(t, []string{"q3", "q4"}, c.WrongExcerptBefore)
	assert.Equal(t, []string{"q1", "q4"}, c.WrongExcerptAfter)
	require.Len(t, c.Passage, 5)
	assert.Equal(t, PassageJudged{Before: 4, After: 4}, *c.PassageJudged)
	assert.Contains(t, c.Text(), "right file, a wrong excerpt among the first five — after 2: q1 q4\n")
	assert.Contains(t, c.Text(), "by passage: judged before 4, after 4\n")

	// The same answers with no flag: a document not judged by passage. The comparison reads one passage.
	unflagged := make(map[string]Hits, len(arm))
	for id, h := range arm {
		unflagged[id] = Hits{Paths: h.Paths}
	}
	unjudged, err := ScoreKept(set, unflagged, "unjudged.json", time.Time{})
	require.NoError(t, err)
	c, err = Compare(before, unjudged, before.Source, unjudged.Source)
	require.NoError(t, err)
	assert.Equal(t, []string{"q3", "q4"}, c.WrongExcerptBefore)
	assert.Nil(t, c.WrongExcerptAfter)
	assert.Nil(t, c.Passage)
	assert.NotContains(t, c.Text(), "by passage")
}

// count is how many of the questions keep answers for.
func count(qs []Question, keep func(Question) bool) int {
	n := 0
	for _, q := range qs {
		if keep(q) {
			n++
		}
	}
	return n
}
