package eval

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// legHit is a chunk of a leg's answer: its path and its leg's score. Every
// hit carries a heading and a text, so the bytes of an answer can be read.
func legHit(path string, score float32) service.Hit {
	return service.Hit{Bundle: "b", Path: path, Ord: 7, Heading: "h " + path, Text: "text of " + path, Score: score, Source: ModeVector}
}

// paths is the order of a list of hits.
func paths(hits []service.Hit) []string {
	out := make([]string, 0, len(hits))
	for i := range hits {
		out = append(out, hits[i].Path)
	}
	return out
}

func TestParseArm(t *testing.T) {
	for _, tc := range []struct {
		given string
		want  Fusion
		err   error
	}{
		{given: "rrf-60", want: Fusion{Fusion: armRRF60}},
		{given: "rrf-60+dedupe", want: Fusion{Fusion: armRRF60Dedupe}},
		{given: "rrf-60+dedupe+cut-05", want: Fusion{Fusion: armRRF60Dedupe, Cut: true}},
		{given: "rrf-60+dedupe+cut-06", err: errUnknownArm},
		{given: "rrf-doc", want: Fusion{Fusion: armRRFDoc}},
		{given: "rrf-doc+cut-05", want: Fusion{Fusion: armRRFDoc, Cut: true}},
		{given: "w-06+cut-05", want: Fusion{Fusion: armW06, Cut: true}},
		{given: "fusion-abs+cut-05", want: Fusion{Fusion: armFusionAbs, Cut: true}},
		{given: "maxmin-03", want: Fusion{Fusion: armMaxMin03}},
		{given: "rrf-60+cut-06", err: errUnknownArm},
		{given: "rrf-60+cut-05+cut-05", err: errUnknownArm},
		{given: ModeVector, err: errUnknownArm},
		{given: "", err: errUnknownArm},
	} {
		got, err := ParseArm(tc.given)
		if tc.err != nil {
			require.ErrorIs(t, err, tc.err, tc.given)
			continue
		}
		require.NoError(t, err, tc.given)
		assert.Equal(t, tc.want, got, tc.given)
		assert.Equal(t, tc.given, got.String(), "an arm names itself as it was given")
	}
	assert.Equal(t, []string{"fusion-abs", "rrf-60", "rrf-60+dedupe", "rrf-doc", "w-06", "maxmin-03"}, Arms, "the document's order")
}

// Two matches in different sections count together only in the file experiment.
func TestRRFDocRanksEachFileOncePerLeg(t *testing.T) {
	first, second := legHit("plan", .9), legHit("plan", 5)
	second.Ord++
	other := first
	other.Bundle = "other"
	shared := []string{"a", "b", "c", "d", "e", "f", "g", "h"}
	vector := make([]service.Hit, 1, len(shared)+3)
	word := make([]service.Hit, 1, len(shared)+2)
	vector[0], word[0] = first, second
	for _, p := range shared {
		vector = append(vector, legHit(p, .8))
		word = append(word, legHit(p, 3))
	}
	chunks, err := fuse(Fusion{Fusion: armRRF60}, vector, word, 0)
	require.NoError(t, err)
	require.Len(t, chunks, 10)
	assert.Equal(t, "plan", chunks[8].Path)

	byFile, err := fuse(Fusion{Fusion: armRRFDoc}, vector, word, 0)
	require.NoError(t, err)
	require.Len(t, byFile, 9)
	assert.Equal(t, "plan", byFile[0].Path)

	// Extra chunks do not add votes or push the next distinct file down.
	vector = append(vector, second, other)
	word = append(word, first)
	files, err := fuse(Fusion{Fusion: armRRFDoc}, vector, word, 0)
	require.NoError(t, err)
	require.Len(t, files, 10)
	assert.Equal(t, "plan", files[0].Path)
	assert.Equal(t, first.Ord, files[0].Ord)
	assert.Equal(t, first.Bundle, files[0].Bundle)
	assert.InDelta(t, 2.0/61, files[0].Score, 1e-6)
	assert.Equal(t, other.Bundle, files[9].Bundle)
	assert.InDelta(t, 1.0/70, files[9].Score, 1e-6)
	assert.InDelta(t, .9, vector[0].Score, 1e-6)
}

// chunkHit is a leg's hit at a chunk of the file its path names: Ord places it.
func chunkHit(path string, ord int, score float32) service.Hit {
	h := legHit(path, score)
	h.Ord = ord
	return h
}

// A file whose best chunk differs between the legs is two single-list places
// under rrf-60 — each at most one sixty-first, outvoted by every same-chunk
// agreement — and the gold file can be held out of the top ten by the other
// files' worse halves. The deduped arm keeps one place a file, the file's
// best: the gold file is back in the top ten.
func TestRRF60DedupeKeepsOnePlaceAFile(t *testing.T) {
	vector := []service.Hit{
		chunkHit("x1", 1, .95), chunkHit("x2", 1, .94), chunkHit("x3", 1, .93),
		chunkHit("x4", 1, .92), chunkHit("x5", 1, .91), chunkHit("a", 1, .90),
		chunkHit("x6", 1, .89), chunkHit("x7", 1, .88), chunkHit("x8", 1, .87),
		chunkHit("x9", 1, .86), chunkHit("x10", 1, .85),
	}
	word := []service.Hit{
		chunkHit("x1", 2, .95), chunkHit("x2", 2, .94), chunkHit("x3", 2, .93),
		chunkHit("x4", 2, .92), chunkHit("x5", 2, .91), chunkHit("y", 1, .90),
	}
	chunks, err := fuse(Fusion{Fusion: armRRF60}, vector, word, 0)
	require.NoError(t, err)
	require.Len(t, chunks, 17)
	assert.Equal(t, []string{
		"x1", "x1", "x2", "x2", "x3", "x3", "x4", "x4", "x5", "x5",
		"a", "y", "x6", "x7", "x8", "x9", "x10",
	}, paths(chunks), "the split files hold two places, the gold one out of the top ten")

	byFile, err := fuse(Fusion{Fusion: armRRF60Dedupe}, vector, word, 0)
	require.NoError(t, err)
	require.Len(t, byFile, 12)
	assert.Equal(t, []string{
		"x1", "x2", "x3", "x4", "x5", "a", "y", "x6", "x7", "x8", "x9", "x10",
	}, paths(byFile), "one place a file, the gold in the top ten")
	assert.Equal(t, 1, byFile[0].Ord, "the kept chunk is the file's best place")
	assert.Equal(t, chunks[0].Score, byFile[0].Score, "a kept place keeps its fused score")
}

// With a single chunk per file both RRF arms agree.
func TestFuseRanksTheTwoLegs(t *testing.T) {
	for _, tc := range []struct {
		name   string
		vector []service.Hit
		word   []service.Hit
		bound  float64
		want   map[string][]string
	}{
		{
			name:   "the words lift a chunk the vectors dislike",
			vector: []service.Hit{legHit("a", .9), legHit("b", .8), legHit("c", .5)},
			word:   []service.Hit{legHit("c", 40), legHit("d", 10), legHit("b", 3)},
			bound:  50,
			want: map[string][]string{
				armFusionAbs:   {"c", "a", "b", "d"},
				armRRF60:       {"c", "b", "a", "d"},
				armRRF60Dedupe: {"c", "b", "a", "d"},
				armRRFDoc:      {"c", "b", "a", "d"},
				armW06:         {"c", "a", "b", "d"},
				armMaxMin03:    {"c", "a", "b", "d"},
			},
		},
		{
			name:   "the weights part",
			vector: []service.Hit{legHit("a", .95), legHit("b", .3)},
			word:   []service.Hit{legHit("c", 30), legHit("b", 28)},
			bound:  40,
			want: map[string][]string{
				armFusionAbs:   {"b", "a", "c"},
				armRRF60:       {"b", "a", "c"},
				armRRF60Dedupe: {"b", "a", "c"},
				armRRFDoc:      {"b", "a", "c"},
				armW06:         {"a", "b", "c"},
				armMaxMin03:    {"b", "c", "a"},
			},
		},
	} {
		for _, arm := range Arms {
			t.Run(tc.name+"/"+arm, func(t *testing.T) {
				out, err := fuse(Fusion{Fusion: arm}, tc.vector, tc.word, tc.bound)
				require.NoError(t, err)
				assert.Equal(t, tc.want[arm], paths(out))
				// Best first, and a tie keeps the vector leg's order.
				for i := 1; i < len(out); i++ {
					assert.LessOrEqual(t, out[i].Score, out[i-1].Score)
				}
			})
		}
	}
}

// The fused score is the formula's, on the legs' own hits: path, heading and
// text stay, the score is replaced, and the source names the fusion.
func TestFuseScoresByTheFormula(t *testing.T) {
	vector := []service.Hit{legHit("a", .9), legHit("b", .8), legHit("c", .5)}
	word := []service.Hit{legHit("c", 40), legHit("d", 10), legHit("b", 3)}
	for _, tc := range []struct {
		arm   string
		want  map[string]float64
		bound float64
	}{
		{arm: armFusionAbs, bound: 50, want: map[string]float64{"c": .25 + .4, "a": .45, "b": .4 + .03, "d": .1}},
		{arm: armRRF60, want: map[string]float64{"c": 1./63 + 1./61, "b": 1./62 + 1./63, "a": 1. / 61, "d": 1. / 62}},
		{arm: armW06, want: map[string]float64{"c": .6*(.5/.9) + .4, "a": .6, "b": .6*(.8/.9) + .4*.075, "d": .1}},
		{arm: armMaxMin03, want: map[string]float64{"c": 1 + .3*.5, "a": .9, "b": .8 + .3*.075, "d": .25}},
	} {
		out, err := fuse(Fusion{Fusion: tc.arm}, vector, word, tc.bound)
		require.NoError(t, err, tc.arm)
		require.Len(t, out, 4)
		for _, h := range out {
			assert.InDelta(t, tc.want[h.Path], h.Score, 1e-6, "%s %s", tc.arm, h.Path)
			assert.Equal(t, "h "+h.Path, h.Heading)
			assert.Equal(t, "text of "+h.Path, h.Text)
			assert.Equal(t, fusionMode, h.Source)
		}
	}
}

// A cosine is read in [0, 1] — the key-term boost can carry the best past
// one — and a score that is no number is none.
func TestFuseReadsACosineInUnit(t *testing.T) {
	vector := []service.Hit{legHit("high", 1.05), legHit("low", -.2), legHit("nan", float32(math.NaN()))}
	out, err := fuse(Fusion{Fusion: armFusionAbs}, vector, nil, 50)
	require.NoError(t, err)
	require.Len(t, out, 3)
	assert.Equal(t, []string{"high", "low", "nan"}, paths(out))
	assert.InDelta(t, .5, out[0].Score, 1e-6)
	assert.Zero(t, out[1].Score)
	assert.Zero(t, out[2].Score)
}

// fusion-abs divides by a bound it is given: none, or one that is no number,
// and the arm is refused before a question is asked. An arm of no fusion is
// refused the same way.
func TestFuseRefusesWhatItCannotScore(t *testing.T) {
	legs := []service.Hit{legHit("a", .9)}
	for _, bound := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		out, err := fuse(Fusion{Fusion: armFusionAbs}, legs, legs, bound)
		require.ErrorIs(t, err, errNoBM25Max, "bound %v", bound)
		assert.Nil(t, out)
	}
	_, err := fuse(Fusion{}, legs, legs, 50)
	require.ErrorIs(t, err, errUnknownArm)
	// The other fusions read no bound.
	for _, arm := range []string{armRRF60, armW06, armMaxMin03} {
		_, err := fuse(Fusion{Fusion: arm}, legs, legs, 0)
		require.NoError(t, err, arm)
	}
	// No leg answered: nothing is ranked.
	out, err := fuse(Fusion{Fusion: armRRF60, Cut: true}, nil, nil, 0)
	require.NoError(t, err)
	assert.Empty(t, out)
}

// The cut keeps, of the first ten, the hits scoring at least half the best:
// the first one always, a high hit past the window never, and a share that
// is exactly the line stays.
func TestCutKeepsHalfTheBestInsideTen(t *testing.T) {
	scores := []float32{1, .6, .49, .7, .5, .1, .1, .1, .1, .1, .9, .9}
	hits := make([]service.Hit, 0, len(scores))
	for i, s := range scores {
		hits = append(hits, legHit(string(rune('a'+i)), s))
	}
	out := Cut(hits, cutTop, cutShare)
	assert.Equal(t, []string{"a", "b", "d", "e"}, paths(out))
	// Everything else is far below the best: the first one stays.
	out = Cut([]service.Hit{legHit("a", 1), legHit("b", .1)}, cutTop, cutShare)
	assert.Equal(t, []string{"a"}, paths(out))
	// Fewer than the window, and nothing at all.
	out = Cut([]service.Hit{legHit("a", 1), legHit("b", .9)}, cutTop, cutShare)
	assert.Equal(t, []string{"a", "b"}, paths(out))
	assert.Empty(t, Cut(nil, cutTop, cutShare))
}

// answerBytes is the heading's and the text's bytes, and a mean of no sample
// is 0.
func TestAnswerBytesAndMean(t *testing.T) {
	assert.Equal(t, len("h a")+len("text of a"), answerBytes([]service.Hit{legHit("a", 1)}))
	assert.Zero(t, answerBytes(nil))
	assert.InDelta(t, 2.5, mean(5, 2), 1e-9)
	assert.Zero(t, mean(5, 0))
}

// A run with an arm asks the service's two legs and records the fused answer
// under `vector+word`: every path of a fused answer is one of the legs' own,
// the cut leaves one to ten hits, and the arms need the provider the vector
// arm needs. The legs are the server's answers; the fake embedder's vectors
// are deterministic.
func TestRunFusesTheTwoLegs(t *testing.T) {
	svc := serviceOf(t, true)
	stored(t, svc)
	vector, err := Run(t.Context(), svc, &Options{Questions: set, Slug: slugEvaltest, Mode: ModeVector, NoImport: true})
	require.NoError(t, err)
	words, err := Run(t.Context(), svc, &Options{Questions: set, Slug: slugEvaltest, Mode: ModeFTS, NoImport: true})
	require.NoError(t, err)
	for _, arm := range Arms {
		if arm == armFusionAbs {
			continue // no bound is given: refused below
		}
		for _, cut := range []bool{false, true} {
			name := arm
			if cut {
				name += "+" + Cut05
			}
			t.Run(name, func(t *testing.T) {
				rep, err := Run(t.Context(), svc, &Options{Questions: set, Slug: slugEvaltest, Mode: ModeVector, NoImport: true, Arm: &Fusion{Fusion: arm, Cut: cut}})
				require.NoError(t, err)
				assert.Equal(t, map[string]int{fusionMode: len(set)}, rep.Arm.Modes)
				assert.Equal(t, name, rep.Arm.Fusion)
				assert.Equal(t, ModeVector, rep.Arm.Mode)
				assert.Empty(t, rep.Arm.Reranker, "no reranker ordered a fusion")
				var hits int
				for _, q := range set {
					own := append(append([]string{}, vector.raw[q.ID].Paths...), words.raw[q.ID].Paths...)
					got := rep.raw[q.ID].Paths
					assert.Subset(t, own, got, "question %s", q.ID)
					if len(own) > 0 {
						assert.NotEmpty(t, got, "question %s", q.ID)
					}
					if cut {
						assert.LessOrEqual(t, len(got), cutTop, "question %s", q.ID)
					}
					hits += len(got)
				}
				assert.InDelta(t, float64(hits)/float64(len(set)), rep.Answer.Hits, .06)
				assert.Positive(t, rep.Answer.Bytes)
			})
		}
	}
}

// fusion-abs without a bound is refused before a question is asked, and a
// leg that answers as another — the vector leg of a service with no provider
// — refuses the arm: the words fused with the words are no arm.
func TestRunRefusesAnArmThatCannotStand(t *testing.T) {
	svc := serviceOf(t, true)
	stored(t, svc)
	rep, err := Run(t.Context(), svc, &Options{Questions: set, Slug: slugEvaltest, Mode: ModeVector, NoImport: true, Arm: &Fusion{Fusion: armFusionAbs}})
	require.ErrorIs(t, err, errNoBM25Max)
	assert.Nil(t, rep)

	plain := serviceOf(t, false)
	stored(t, plain)
	_, err = ask(t.Context(), plain, &store.Token{}, "a question", 5, &Fusion{Fusion: armRRF60}, nil, false, "")
	require.ErrorIs(t, err, errLegFellBack)
	assert.NotErrorIs(t, err, errNoBM25Max)
}
