package eval

import (
	"math"
	"strconv"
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
		{given: "rrf-doc-k00", want: Fusion{Fusion: armRRFDocK00}},
		{given: "rrf-doc-k20+cut-05", want: Fusion{Fusion: armRRFDocK20, Cut: true}},
		{given: "rrf-doc-w03", want: Fusion{Fusion: armRRFDocW03}},
		{given: "rrf-doc-w07", want: Fusion{Fusion: armRRFDocW07}},
		{given: "dbsf-03+cut-05", want: Fusion{Fusion: armDBSF03, Cut: true}},
		{given: "dbsf-07", want: Fusion{Fusion: armDBSF07}},
		{given: "rrf-doc-k60", err: errUnknownArm},
		{given: "rrf-doc-k30", err: errUnknownArm},
		{given: "rrf-doc-w09", err: errUnknownArm},
		{given: "rrf-doc-w", err: errUnknownArm},
		{given: "dbsf", err: errUnknownArm},
		{given: "dbsf-09", err: errUnknownArm},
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
	// Every name `--arm` takes is taken, and the parameters' arms stand after the six.
	assert.Equal(t, []string{"fusion-abs", "rrf-60", "rrf-60+dedupe", "rrf-doc", "w-06", "maxmin-03", "rrf-doc-k00", "rrf-doc-k10", "rrf-doc-k20",
		"rrf-doc-w03", "rrf-doc-w05", "rrf-doc-w07", "dbsf-03", "dbsf-05", "dbsf-07"}, Arms, "the document's order")
	for _, arm := range Arms {
		got, err := ParseArm(arm)
		require.NoError(t, err, arm)
		assert.Equal(t, Fusion{Fusion: arm}, got, arm)
		_, err = ParseArm(arm + "+" + Cut05)
		require.NoError(t, err, "the cut is a switch on every fusion: %s", arm)
	}
	for _, arm := range ParamArms {
		assert.True(t, isFileArm(arm), arm)
	}
	assert.True(t, isFileArm(armRRFDoc), "the control ranks files")
	assert.False(t, isFileArm(armRRF60))
	assert.False(t, isFileArm(armRRF60Dedupe), "the dedupe is a chunk fusion, keyed after it")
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
				// k of zero weighs the tops of the legs against the agreement; the weights and alpha
				// are read off the legs' own scores.
				armRRFDocK00: {"c", "a", "b", "d"},
				armRRFDocK10: {"c", "b", "a", "d"},
				armRRFDocK20: {"c", "b", "a", "d"},
				armRRFDocW03: {"c", "b", "d", "a"},
				armRRFDocW05: {"c", "b", "a", "d"},
				armRRFDocW07: {"b", "c", "a", "d"},
				armDBSF03:    {"c", "a", "d", "b"},
				armDBSF05:    {"a", "c", "d", "b"},
				armDBSF07:    {"a", "b", "d", "c"},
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
				armRRFDocK00:   {"a", "b", "c"},
				armRRFDocK10:   {"b", "a", "c"},
				armRRFDocK20:   {"b", "a", "c"},
				armRRFDocW03:   {"b", "c", "a"},
				armRRFDocW05:   {"b", "a", "c"},
				armRRFDocW07:   {"b", "a", "c"},
				armDBSF03:      {"c", "a", "b"},
				armDBSF05:      {"a", "c", "b"},
				armDBSF07:      {"a", "c", "b"},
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
		{arm: armRRFDocK10, want: map[string]float64{"a": 1. / 11, "b": 1./12 + 1./13, "c": 1./13 + 1./11, "d": 1. / 12}},
		{arm: armRRFDocW03, want: map[string]float64{"a": .3 / 61, "b": .3/62 + .7/63, "c": .3/63 + .7/61, "d": .7 / 62}},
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

// FuseRRFK at sixty is the service's FuseRRF — the order, the scores and the
// ties — on the fixtures of the two RRF arms; the control `rrf-doc` keeps
// calling the service's.
func TestFuseRRFKAtSixtyIsTheServices(t *testing.T) {
	vector := []service.Hit{legHit("a", .9), legHit("b", .8), legHit("c", .5), legHit("d", .4)}
	word := []service.Hit{legHit("c", 40), legHit("d", 10), legHit("b", 3), legHit("e", 1), legHit("f", 1)}
	// A second chunk of the same file in the vector leg — the file key keeps
	// the first alone — and the word leg's chunk of that file, told apart by
	// its heading.
	vector[1].Ord++
	word[2].Heading = "w " + word[2].Path
	for _, key := range []func(*service.Hit) string{chunkKey, priorKey} {
		want, wantScores := service.FuseRRF(vector, word, key)
		got, scores := FuseRRFK(vector, word, key, 60)
		assert.Equal(t, paths(want), paths(got))
		assert.InDeltaSlice(t, wantScores, scores, 1e-12)
		// The same chunk stands for a file — the vector leg's — by its place and its heading.
		for i := range want {
			assert.Equal(t, want[i].Ord, got[i].Ord, "%s", want[i].Path)
			assert.Equal(t, want[i].Heading, got[i].Heading, "%s", want[i].Path)
		}
	}
	control, err := fuse(Fusion{Fusion: armRRFDoc}, vector, word, 0)
	require.NoError(t, err)
	sixty, err := fuse(Fusion{Fusion: armRRFDocW05}, vector, word, 0)
	require.NoError(t, err)
	assert.Equal(t, paths(control), paths(sixty), "a half is the control's order")
	for i := range control {
		assert.InDelta(t, float64(control[i].Score)/2, sixty[i].Score, 1e-6)
	}
}

// The k arms on legs whose tops disagree: at k of zero the legs' own tops
// stand first — a rank is worth its whole reciprocal — and from ten the file
// both legs put third stands first. A smaller k favours the tops of the legs
// over the agreement in the middle; sixty the agreement most.
func TestTheKArmsWeighTheTopsAgainstTheAgreement(t *testing.T) {
	vector := []service.Hit{legHit("a", .9), legHit("b", .8), legHit("m", .7), legHit("d", .6), legHit("e", .5), legHit("f", .4), legHit("g", .3), legHit("z", .2)}
	word := []service.Hit{legHit("z", 80), legHit("y", 70), legHit("m", 60), legHit("x", 50), legHit("w", 40), legHit("v", 30), legHit("u", 20), legHit("a", 10)}
	for _, tc := range []struct {
		arm  string
		want []string
	}{
		{arm: armRRFDocK00, want: []string{"a", "z", "m", "b", "y", "d", "x", "e", "w", "f", "v", "g", "u"}},
		{arm: armRRFDocK10, want: []string{"m", "a", "z", "b", "y", "d", "x", "e", "w", "f", "v", "g", "u"}},
		{arm: armRRFDocK20, want: []string{"m", "a", "z", "b", "y", "d", "x", "e", "w", "f", "v", "g", "u"}},
		{arm: armRRFDoc, want: []string{"m", "a", "z", "b", "y", "d", "x", "e", "w", "f", "v", "g", "u"}},
	} {
		out, err := fuse(Fusion{Fusion: tc.arm}, vector, word, 0)
		require.NoError(t, err, tc.arm)
		assert.Equal(t, tc.want, paths(out), tc.arm)
	}
	// The score of a leg's own top against the agreed file's, by k: at zero the top's is the larger.
	for _, tc := range []struct {
		k        float64
		topFirst bool
	}{{0, true}, {10, false}, {20, false}, {60, false}} {
		fused, s := FuseRRFK(vector, word, priorKey, tc.k)
		var top, agreed float64
		for i := range fused {
			switch fused[i].Path {
			case "a":
				top = s[i]
			case "m":
				agreed = s[i]
			}
		}
		if tc.topFirst {
			assert.Greater(t, top, agreed, "k %v", tc.k)
		} else {
			assert.Less(t, top, agreed, "k %v", tc.k)
		}
	}
}

// The weighted ranks at w of one are the vector leg's order and the word
// leg's items after them at no score; at zero the word leg's order, the
// vector leg's alone after. The arms are the three between.
func TestTheWeightArmsAreTheLegsAtOneAndZero(t *testing.T) {
	vector := []service.Hit{legHit("a", .9), legHit("b", .8), legHit("c", .5)}
	word := []service.Hit{legHit("c", 40), legHit("d", 10), legHit("b", 3)}
	one, scores := fuseRanks(vector, word, priorKey, rrfK, 1, 0)
	assert.Equal(t, []string{"a", "b", "c", "d"}, paths(one))
	assert.InDeltaSlice(t, []float64{1. / 61, 1. / 62, 1. / 63, 0}, scores, 1e-12)
	zero, scores := fuseRanks(vector, word, priorKey, rrfK, 0, 1)
	assert.Equal(t, []string{"c", "d", "b", "a"}, paths(zero))
	assert.InDeltaSlice(t, []float64{1. / 61, 1. / 62, 1. / 63, 0}, scores, 1e-12)
	for _, arm := range []string{armRRFDocW03, armRRFDocW05, armRRFDocW07} {
		out, err := fuse(Fusion{Fusion: arm}, vector, word, 0)
		require.NoError(t, err, arm)
		require.Len(t, out, 4)
	}
}

// dbsf on legs whose scores are of different spread — the vectors' a
// half apart, the words' two over thirty: the z-scores are named (the best
// and the worst of each list one and minus one), a leg's term is zero where
// the leg did not return the file, and alpha's arms part: a small alpha
// follows the words, a large one the vectors. The vector's score is
// Hit.Cosine where the hit carries one, its Score where it does not.
func TestDBSFNamesTheZScores(t *testing.T) {
	vector := []service.Hit{legHit("a", .95), legHit("b", .3)}
	word := []service.Hit{legHit("c", 30), legHit("b", 28)}
	for _, tc := range []struct {
		arm    string
		want   []string
		scores map[string]float64
	}{
		{arm: armDBSF03, want: []string{"c", "a", "b"}, scores: map[string]float64{"a": .3, "b": -1, "c": .7}},
		{arm: armDBSF05, want: []string{"a", "c", "b"}, scores: map[string]float64{"a": .5, "b": -1, "c": .5}},
		{arm: armDBSF07, want: []string{"a", "c", "b"}, scores: map[string]float64{"a": .7, "b": -1, "c": .3}},
	} {
		out, err := fuse(Fusion{Fusion: tc.arm}, vector, word, 0)
		require.NoError(t, err, tc.arm)
		assert.Equal(t, tc.want, paths(out), tc.arm)
		for _, h := range out {
			assert.InDelta(t, tc.scores[h.Path], h.Score, 1e-6, "%s %s", tc.arm, h.Path)
		}
	}
	// The cosine is read, not the score. Two values give z of one and minus one
	// however far apart they are, so only the order of the two sources tells
	// them apart: the table's legs again, the vectors' cosines in the other
	// order than their scores, and the ranking turns with them — the higher
	// cosine is b's, and b stands before a.
	reversed := []service.Hit{legHit("a", .95), legHit("b", .3)}
	low, high := float32(.3), float32(.95)
	reversed[0].Cosine, reversed[1].Cosine = &low, &high
	out, err := fuse(Fusion{Fusion: armDBSF05}, reversed, word, 0)
	require.NoError(t, err)
	// a scores a half of minus one, b a half of one and of minus one, c a half of one.
	assert.Equal(t, []string{"c", "b", "a"}, paths(out))
	for _, h := range out {
		assert.InDelta(t, map[string]float64{"c": .5, "b": 0, "a": -.5}[h.Path], h.Score, 1e-6, h.Path)
	}
	// A hit with no cosine reads its score: the same two answer as the table does.
	reversed[0].Cosine, reversed[1].Cosine = nil, nil
	plain, err := fuse(Fusion{Fusion: armDBSF05}, reversed, word, 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "c", "b"}, paths(plain))
	// A list of one, or of no spread, gives every z zero: the order is the ties'.
	flat, err := fuse(Fusion{Fusion: armDBSF05}, []service.Hit{legHit("a", .5), legHit("b", .5)}, []service.Hit{legHit("c", 1)}, 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b", "c"}, paths(flat))
	assert.Zero(t, flat[0].Score)
	none := zScores(nil, legScore)
	assert.Empty(t, none)
	one := zScores([]service.Hit{legHit("a", 1)}, legScore)
	assert.Zero(t, one[0])
}

// A spread narrower than the rounding of the mean's square is a spread still:
// fifty files — a page at the wider limit — whose cosines stand one float32
// step apart take their z-scores, and dbsf ranks the odd file by them. The
// squares' mean less the square of the mean reads such a list as flat.
func TestZScoresKeepASpreadNarrowerThanTheMeansRounding(t *testing.T) {
	const n = 50
	vector := make([]service.Hit, n)
	for i := range vector {
		vector[i] = legHit("f"+strconv.Itoa(i), .8)
		c := float32(.8)
		vector[i].Cosine = &c
	}
	odd := math.Nextafter32(.8, 1)
	vector[0].Cosine = &odd
	z := zScores(vector, vectorScore)
	// The odd one stands the root of n − 1 above the mean and each other one the reciprocal of that below it;
	// the mean is rounded to the float64 step, which is a larger share of the small deviations.
	assert.InDelta(t, math.Sqrt(n-1), z[0], 1e-6)
	for i := 1; i < n; i++ {
		assert.InDelta(t, -1/math.Sqrt(n-1), z[i], 1e-8, "file %d", i)
	}
	// dbsf reads them: the words put the odd file last, and a half of seven over a half of minus one ranks it first.
	word := []service.Hit{legHit("top", 30), legHit("f0", 1)}
	out, err := fuse(Fusion{Fusion: armDBSF05}, vector, word, 0)
	require.NoError(t, err)
	require.Len(t, out, n+1)
	assert.Equal(t, "f0", out[0].Path)
	assert.InDelta(t, .5*(math.Sqrt(n-1)-1), out[0].Score, 1e-5)
	assert.Equal(t, "top", out[1].Path)
	// The same fifty at one cosine are flat: every z zero, the ties' order.
	c := float32(.8)
	vector[0].Cosine = &c
	assert.Zero(t, zScores(vector, vectorScore)[0])
}

// A name that is no file arm ranks nothing: the control and its parameters
// alone go to the file key.
func TestFuseFilesRefusesWhatIsNoFileArm(t *testing.T) {
	legs := []service.Hit{legHit("a", .9)}
	fused, scores := fuseFiles(armRRF60, legs, legs)
	assert.Nil(t, fused)
	assert.Nil(t, scores)
	_, err := fuse(Fusion{Fusion: armRRFDocK00}, nil, nil, 0)
	require.NoError(t, err)
}

// A file arm's answer is the union of the two legs' files, none cut away: two
// legs of eight disjoint files fuse into sixteen — the page `--limit 8` asks
// each leg for is not the answer's cap, where the product's hybrid answers
// eight chunks at that limit.
func TestAFileArmAnswersTheUnionOfTheLegsUncut(t *testing.T) {
	names := []string{"a", "b", "c", "d", "e", "f", "g", "h"}
	vector, word := make([]service.Hit, 0, len(names)), make([]service.Hit, 0, len(names))
	for i, p := range names {
		vector = append(vector, legHit(p, .9-float32(i)/10))
		word = append(word, legHit("w-"+p, float32(9-i)))
	}
	for _, arm := range append([]string{armRRFDoc}, ParamArms...) {
		files, err := fuse(Fusion{Fusion: arm}, vector, word, 0)
		require.NoError(t, err, arm)
		seen := make(map[string]struct{}, len(files))
		for i := range files {
			seen[files[i].Path] = struct{}{}
		}
		require.Len(t, files, 2*len(names), arm)
		require.Len(t, seen, 2*len(names), arm)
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
