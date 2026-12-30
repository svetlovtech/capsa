package eval

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/service"
)

// pageHit is a hit of a concept under a path: one chunk, its Ord the one given.
func pageHit(path, title, text string, score float32) service.Hit {
	return service.Hit{Bundle: slugEvaltest, Path: path, Title: title, Text: text, Score: score, Ord: 0}
}

// kneeHits is an answer of eleven files in order, each one hit, the scores falling gently except between
// the fifth and the sixth.
func kneeHits() []service.Hit {
	scores := []float32{10, 9.8, 9.6, 9.4, 9.2, 5.0, 4.9, 4.8, 4.7, 4.6, 4.5}
	out := make([]service.Hit, 0, len(scores)+1)
	for i, s := range scores {
		out = append(out, pageHit(file(i), "t", text("w", i), s))
	}
	// A second chunk of the fifth file, last in the answer as the product orders a file's chunks.
	return append(out, service.Hit{Bundle: slugEvaltest, Path: file(4), Title: "t", Text: "w4 again", Score: 1, Ord: 1})
}

// file is the n-th concept's path; text a word the n-th alone carries.
func file(n int) string { return "c" + string(rune('a'+n)) + ".md" }

func text(word string, n int) string { return word + string(rune('a'+n)) }

func pagePaths(hits []service.Hit) []string {
	out := make([]string, 0, len(hits))
	for i := range hits {
		out = append(out, hits[i].Path)
	}
	return out
}

// The elbow cuts the page above the largest drop beyond theta, the drop from the file at a place four to
// twelve to the next one; a drop before four or after twelve is no knee; no drop beyond theta keeps the
// fixed eight files; a file's chunks all stay in the page, each where the answer put it.
func TestElbowCutsAtTheKnee(t *testing.T) {
	hits := kneeHits()
	for _, tc := range []struct {
		theta float64
		want  []string
	}{
		{0.10, []string{file(0), file(1), file(2), file(3), file(4), file(4)}},
		{0.15, []string{file(0), file(1), file(2), file(3), file(4), file(4)}},
		{0.20, []string{file(0), file(1), file(2), file(3), file(4), file(4)}},
		// No knee: eight files kept, the fifth's second chunk last, as the answer gave it.
		{0.50, []string{file(0), file(1), file(2), file(3), file(4), file(5), file(6), file(7), file(4)}},
	} {
		got := Elbow(hits, tc.theta)
		assert.Equal(t, tc.want, pagePaths(got), "theta %v", tc.theta)
	}
	// The drop between the first and the second is not looked at.
	early := []service.Hit{pageHit(file(0), "t", "a", 10), pageHit(file(1), "t", "b", 1), pageHit(file(2), "t", "c", .9), pageHit(file(3), "t", "d", .8)}
	assert.Equal(t, []string{file(0), file(1), file(2), file(3)}, pagePaths(Elbow(early, 0.10)), "four files: the page is all of them")
	// One from the twelfth file to the next is looked at: the larger knee wins over the fifth.
	twelve := append(kneeHits(), pageHit(file(11), "t", "l", 4.4), pageHit(file(12), "t", "m", 1))
	assert.Len(t, Elbow(twelve, 0.10), 13, "twelve files, the fifth's second chunk among them")
	// One from the thirteenth to the next is not: the knee stays above the sixth file.
	late := append(kneeHits(), pageHit(file(11), "t", "l", 4.4), pageHit(file(12), "t", "m", 4.3), pageHit(file(13), "t", "n", 1))
	assert.Len(t, Elbow(late, 0.10), 6)
	assert.Empty(t, Elbow(nil, 0.10))
}

// Two concepts are near-duplicates when the Jaccard of their chunks' words is above the share: above,
// the later is folded or demoted below the kept eight; below, it stays.
func TestFoldAndDemoteTheNearDuplicates(t *testing.T) {
	near := pageHit("near.md", "t", "alpha beta gamma delta zeta", 9)
	far := pageHit("far.md", "t", "alpha beta eta theta iota", 9)
	first := pageHit("first.md", "t", "alpha beta gamma delta epsilon", 10)
	// near shares four of six words with first (0,67); far two of eight (0,25).
	assert.Greater(t, jaccard(termsOf(first.Text), termsOf(near.Text)), lexShare)
	assert.Less(t, jaccard(termsOf(first.Text), termsOf(far.Text)), lexShare)

	kept := []service.Hit{first, near, far}
	assert.Equal(t, []string{"first.md", "far.md"}, pagePaths(FoldLex(kept, lexShare)))
	// Measured against the kept before it, wherever it stands.
	assert.Equal(t, []string{"first.md", "far.md"}, pagePaths(FoldLex([]service.Hit{first, far, near}, lexShare)))

	// Demoted: the near-duplicate goes below the kept eight, the rest in their order.
	nine := make([]service.Hit, 0, 10)
	nine = append(nine, first)
	for i := range 8 {
		nine = append(nine, pageHit(file(i), "t", text("x", i), float32(9-i)))
	}
	nine = append(nine, pageHit(file(8), "t", "alpha beta gamma delta epsilon", 1))
	assert.Len(t, byConcept(nine).keys, 10)
	demoted := pagePaths(DemoteLex(nine, lexShare))
	// The kept eight are the first eight kept: the first file and seven more; the demoted follows them.
	assert.Equal(t, append([]string{"first.md"}, pagePaths(nine[1:8])...), demoted[:8])
	assert.Equal(t, file(8), demoted[8])
	assert.Equal(t, file(7), demoted[9])
	assert.Equal(t, pagePaths(nine), pagePaths(DemoteLex(append(nine[:9], pageHit(file(8), "t", "nothing alike here", 1)), lexShare)), "no near-duplicate: the order stands")
	assert.Empty(t, FoldLex(nil, lexShare))
}

// A cut and a fold move no hit: a file's later chunk — the search gives one after its first eight files
// (at most one chunk of a concept among the first eight) — stays after them, not beside its first.
func TestCutAndFoldKeepTheAnswersOrder(t *testing.T) {
	answer := make([]service.Hit, 0, 9)
	for i := range 8 {
		answer = append(answer, pageHit(file(i), "t", text("w", i), float32(10-0.2*float64(i))))
	}
	answer = append(answer, service.Hit{Bundle: slugEvaltest, Path: file(0), Title: "t", Text: "w0 again", Score: 1, Ord: 1})
	// No knee among the drops, and nothing folded: the answer comes back as it went.
	assert.Equal(t, answer, Elbow(answer, 0.10))
	assert.Equal(t, answer, FoldLex(answer, lexShare))
	// A fold takes the near-duplicate out and moves no other hit.
	assert.Equal(t, answer, FoldLex(append(slices.Clone(answer), pageHit("alike.md", "t", text("w", 0), .5)), lexShare))
	// A knee: the files above it, each chunk where the answer put it.
	assert.Equal(t, append(slices.Clone(answer[:4]), answer[8]), Elbow(slices.Concat(answer[:4], []service.Hit{pageHit(file(4), "t", text("w", 4), 1)}, answer[5:]), 0.10))
}

// The demote arm counts an answer when a concept moved below the kept eight, and only then: a
// near-duplicate of eight files that already stood after them demotes nothing.
func TestDemoteCountsOnlyWhatMoved(t *testing.T) {
	alike := pageHit("alike.md", "t", text("w", 0), 5)
	// pages is eight files and the near-duplicate of the first at the place given; -1 is without it.
	pages := func(at int) []service.Hit {
		out := []service.Hit{}
		for i := range 8 {
			if i == at {
				out = append(out, alike)
			}
			out = append(out, pageHit(file(i), "t", text("w", i), float32(10-i)))
		}
		if at == 8 {
			out = append(out, alike)
		}
		return out
	}
	for _, tc := range []struct {
		where string
		at    int
		want  int
	}{
		{"a near-duplicate among the kept", 3, 1},
		{"a near-duplicate after the kept eight", 8, 0},
		{"no near-duplicate", -1, 0},
	} {
		pg := NewPage(ArmDemoteLex05)
		hits := pages(tc.at)
		out, err := pg.apply(ArmDemoteLex05, hits, "")
		require.NoError(t, err)
		assert.Equal(t, tc.want, pg.demoted, tc.where)
		if tc.want == 0 {
			assert.Equal(t, hits, out, "%s: the answer as it went", tc.where)
		} else {
			assert.Equal(t, "alike.md", pagePaths(out)[8], "it moves below the kept eight")
		}
	}
	// A fold counts the concepts it took out.
	pg := NewPage(ArmFoldLex05)
	_, err := pg.apply(ArmFoldLex05, pages(3), "")
	require.NoError(t, err)
	assert.Equal(t, 1, pg.folded)
	_, err = pg.apply("rrf-60", pages(3), "")
	require.ErrorIs(t, err, errUnknownArm, "an arm of another family")
}

// A chunk holding two query terms adjacent gets a quarter of a term's contribution; one holding them
// apart gets nothing; a tie keeps the leg's order.
func TestBigramLiftsTheAdjacentTerms(t *testing.T) {
	apart := pageHit("apart.md", "t", "neural and the networks apart", 2.1)
	adjacent := pageHit("adjacent.md", "t", "neural networks learn", 2.0)
	other := pageHit("other.md", "t", "a text of neither", 1.0)
	word := []service.Hit{apart, adjacent, other}
	got, lifted := Bigram(word, "neural networks")
	assert.Equal(t, 1, lifted)
	assert.Equal(t, []string{"adjacent.md", "apart.md", "other.md"}, pagePaths(got), "2 + 0,25·2/2 passes 2,1")
	assert.InDelta(t, 2.25, float64(got[0].Score), 1e-6)
	assert.InDelta(t, 2.1, float64(got[1].Score), 1e-6)
	assert.InDelta(t, 1.0, float64(got[2].Score), 1e-6, "no query term: nothing added")
	assert.Equal(t, []string{"apart.md", "adjacent.md", "other.md"}, pagePaths(word), "the leg given is not written")
	assert.InDelta(t, 2.0, float64(word[1].Score), 1e-6)
	tie, _ := Bigram([]service.Hit{pageHit("a.md", "t", "x y", 1), pageHit("b.md", "t", "y x", 1.25)}, "x y")
	assert.Equal(t, []string{"b.md", "a.md"}, pagePaths(tie), "a tie keeps the leg's order")
	_, none := Bigram([]service.Hit{adjacent}, "neural")
	assert.Zero(t, none, "a query of one term lifts nothing")
}

// A hit whose concept's title holds a query term is lifted above one whose title holds none, each in its order.
func TestTitleTopLiftsTheMatchingConcept(t *testing.T) {
	plain := pageHit("plain.md", "Quantum dots", "neural networks in text", 10)
	matching := pageHit("matching.md", "Neural networks: a survey", "a text", 9)
	matching2 := service.Hit{Bundle: slugEvaltest, Path: "matching.md", Title: "Neural networks: a survey", Text: "more", Score: 1, Ord: 1}
	got := TitleTop([]service.Hit{plain, matching, matching2}, "neural networks")
	assert.Equal(t, []string{"matching.md", "matching.md", "plain.md"}, pagePaths(got))
	assert.Equal(t, "a text", got[0].Text, "a concept's chunks keep their order")
	assert.Equal(t, []string{"plain.md", "matching.md", "matching.md"}, pagePaths(TitleTop([]service.Hit{plain, matching, matching2}, "in text")), "the body is not read: no title holds the term")
	assert.Equal(t, []string{"plain.md"}, pagePaths(TitleTop([]service.Hit{plain}, "")), "a query of no term orders nothing")
	// Nothing lifted — a query of no term, punctuation alone, or a term no title holds — and the answer
	// comes back as it went: a file's later chunk, after the files that follow it, is not brought beside
	// its first.
	answer := kneeHits()
	assert.Equal(t, answer, TitleTop(answer, "!!!"), "a query of no term moves no hit")
	assert.Equal(t, answer, TitleTop(answer, "unheld"), "a term no title holds moves no hit")
}

// Every page arm is a name of --arm, without the cut; a name near one is refused as unknown.
func TestParseArmTakesThePageArms(t *testing.T) {
	for _, name := range PageArms {
		a, err := ParseArm(name)
		require.NoError(t, err, name)
		assert.Equal(t, Fusion{Fusion: name}, a)
		assert.True(t, IsPage(name))
		_, err = ParseArm(name + "+" + Cut05)
		require.ErrorIs(t, err, errUnknownArm, "%s takes no cut", name)
	}
	for _, name := range []string{"elbow-5", "elbow", "fold-lex", "bigram", "title", "demote-lex-05+cut-05"} {
		_, err := ParseArm(name)
		require.ErrorIs(t, err, errUnknownArm, name)
		assert.False(t, IsPage(name))
	}
	assert.False(t, PageArmsRideTheMode(nil))
	assert.True(t, PageArmsRideTheMode([]Fusion{{Fusion: ArmElbow10}, {Fusion: ArmTitleTop}}))
	assert.False(t, PageArmsRideTheMode([]Fusion{{Fusion: ArmElbow10}, {Fusion: ArmBigram025}}))
	// A fusion in the list asks the two legs, alone or beside a page arm.
	assert.False(t, PageArmsRideTheMode([]Fusion{{Fusion: armW06}}))
	assert.False(t, PageArmsRideTheMode([]Fusion{{Fusion: ArmElbow10}, {Fusion: armRRF60}}))
}

// A run under a page arm rides the service's answer: its order is the product's with a page read off it,
// and the figures are aggregates.
func TestRunUnderThePageArmsCountsItsFigures(t *testing.T) {
	svc := serviceOf(t, true)
	stored(t, svc)
	product, err := Run(t.Context(), svc, &Options{Questions: set, Slug: slugEvaltest, Mode: ModeHybrid, NoImport: true})
	require.NoError(t, err)
	for _, name := range PageArms {
		t.Run(name, func(t *testing.T) {
			rep, err := Run(t.Context(), svc, &Options{Questions: set, Slug: slugEvaltest, Mode: ModeHybrid, NoImport: true, Arm: &Fusion{Fusion: name}})
			require.NoError(t, err)
			assert.Equal(t, name, rep.Arm.Fusion)
			assert.Equal(t, 2, rep.Answerable)
			require.NotNil(t, rep.Page)
			assert.Equal(t, len(set), rep.Page.Answers)
			for _, q := range set {
				paths := rep.raw[q.ID].Paths
				if name == ArmElbow10 || name == ArmElbow15 || name == ArmElbow20 || name == ArmFoldLex05 {
					// A cut or a fold keeps the product's order: the page is a subsequence of it.
					rest := product.raw[q.ID].Paths
					for _, p := range paths {
						i := indexOf(rest, p)
						require.NotEqual(t, -1, i, "question %s", q.ID)
						rest = rest[i+1:]
					}
				}
				switch name {
				case ArmElbow10, ArmElbow15, ArmElbow20:
					assert.LessOrEqual(t, len(distinct(paths)), elbowTo, "question %s", q.ID)
				case ArmFoldLex05, ArmDemoteLex05, ArmTitleTop:
					assert.LessOrEqual(t, len(paths), len(product.raw[q.ID].Paths), "question %s", q.ID)
				}
			}
			switch name {
			case ArmElbow10, ArmElbow15, ArmElbow20:
				assert.Positive(t, rep.Page.Files)
			case ArmBigram025:
				assert.Equal(t, map[string]int{fusionMode: len(set)}, rep.Arm.Modes)
			default:
				assert.Equal(t, product.Arm.Modes, rep.Arm.Modes, "the answer is the product's own mode")
			}
		})
	}
	// With no arm the run asks the service as before: nothing of the page is written.
	assert.Nil(t, product.Page)
}

// indexOf is the first place of p in paths, -1 when it is not there.
func indexOf(paths []string, p string) int {
	for i, x := range paths {
		if x == p {
			return i
		}
	}
	return -1
}

// distinct is the paths once each, in their order.
func distinct(paths []string) []string {
	seen := map[string]struct{}{}
	out := []string{}
	for _, p := range paths {
		if _, ok := seen[p]; !ok {
			seen[p] = struct{}{}
			out = append(out, p)
		}
	}
	return out
}
