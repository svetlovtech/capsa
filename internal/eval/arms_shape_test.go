package eval

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

const pathAOne = "a/one.md"
const pathAThree = "a/three.md"
const pathATwo = "a/two.md"
const pathBOne = "b/one.md"

func TestRareWordsDoNotCountMisses(t *testing.T) {
	want, err := goldFilesOf(Question{Gold: []string{goldPathA}})
	require.NoError(t, err)
	var figures RareFigures
	miss := Hits{Paths: []string{"a"}, OtherBundles: map[int]string{0: "other"}}
	fifth := Hits{Paths: []string{"b", "c", "d", "e", "a"}}
	sixth := Hits{Paths: []string{"b", "c", "d", "e", "f", "a"}}
	figures.countRare(miss, Hits{}, true, want)
	assert.Zero(t, figures.R5Any)
	assert.Zero(t, figures.R5All)
	figures.countRare(sixth, fifth, true, want)
	assert.Zero(t, figures.R5Any)
	assert.InDelta(t, 1, figures.R5All, 1e-9)
	figures.countRare(fifth, fifth, false, want)
	assert.InDelta(t, 1, figures.R5Any, 1e-9)
	assert.InDelta(t, 2, figures.R5All, 1e-9)
}

// `--arm` takes the three shape arms, without the cut; the all arm alone is
// one over the words, the others need the vector search.
func TestParseArmTakesTheShapeArmsWithoutTheCut(t *testing.T) {
	for _, name := range ShapeArms {
		a, err := ParseArm(name)
		require.NoError(t, err, name)
		assert.Equal(t, Fusion{Fusion: name}, a, name)
		_, err = ParseArm(name + "+cut-05")
		require.ErrorIs(t, err, ErrUnknownArm, "%s takes no cut", name)
		_, err = ParseArm(name + "-x")
		require.ErrorIs(t, err, ErrUnknownArm, "%s with a suffix is no arm", name)
	}
	_, err := ParseArm("cap-3")
	require.ErrorIs(t, err, ErrUnknownArm)
	assert.True(t, IsShape(ArmKwMin) && !IsShape(ArmRRF60))
	only := func(names ...string) []Fusion {
		out := make([]Fusion, 0, len(names))
		for _, n := range names {
			out = append(out, Fusion{Fusion: n})
		}
		return out
	}
	assert.True(t, ShapeWordsOnly(only(ArmAll, ArmAll)))
	assert.False(t, ShapeWordsOnly(only(ArmAll, ArmCap2)))
	assert.False(t, ShapeWordsOnly(only(ArmKwMin)))
	assert.False(t, ShapeWordsOnly(nil))
}

// A hit is taken while its folder has fewer than two taken; the rest follow
// in the leg's order. None is dropped, and a cap of none is no cap.
func TestCapTakesTwoAFolderThenTheRest(t *testing.T) {
	hits := hitsOf([]string{"1", "2", "3", "4", "5"})
	for i, p := range []string{pathAOne, pathATwo, pathAThree, pathBOne, "one.md", "b/two.md", "c/x/one.md"}[:5] {
		hits[i].Path = p
	}
	got := Cap(hits, CapPerFolder)
	require.Len(t, got, len(hits))
	assert.Equal(t, []string{pathAOne, pathATwo, pathBOne, "one.md", pathAThree}, pathsOf(got))
	assert.InDelta(t, hits[0].Score, got[0].Score, 1e-9, "a hit is the leg's own, reordered")
	assert.Equal(t, "a", folderOf("a/b.md"), "the path without its last segment")
	assert.Empty(t, folderOf("b.md"))
	assert.Nil(t, Cap(nil, 2))
	assert.Equal(t, hits, Cap(hits, 0), "a cap under one is no cap")
}

// Of a word leg's answer, the chunks whose text carries every term of the
// query, in the leg's order; a query of one term no chunk carries, or of
// none, is the fallback and the `any` list.
func TestAllKeepsTheChunksCarryingEveryTerm(t *testing.T) {
	leg := hitsOf([]string{"the lighthouse keeps its oars", "an oar of pine", "oars and a lighthouse", "nothing here"})
	kept, ok := All(leg, "LIGHTHOUSE oars!")
	require.True(t, ok)
	assert.Equal(t, []string{"a", "c"}, pathsOf(kept), "the heading is not in the index: the text alone")
	_, ok = All(leg, "lighthouse oars keel")
	assert.False(t, ok, "no chunk carries the third term")
	kept, ok = All(leg, "… —")
	require.True(t, ok)
	assert.Len(t, kept, 4, "a query of no term is every chunk's")
	_, ok = All(nil, conceptOars)
	assert.False(t, ok)
}

// A question's rare words are the terms the fewest of its candidates carry,
// among the ones a candidate carries — a term none carries is not a word of
// the answer — a tie in the query's order; fewer when the query has fewer.
func TestRareTermsAreTheFewestCandidates(t *testing.T) {
	candidates := hitsOf([]string{"oars, the THE", "the lighthouse", "the its", "the"})
	terms := rareTerms("WHERE the oars of the lighthouse its", candidates, 2)
	assert.Equal(t, []string{conceptOars, conceptLighthouse}, terms, "one candidate carries each, a tie in the query's order; `the` is carried by all, `where` and `of` by none")
	assert.Equal(t, []string{"its", conceptLighthouse}, rareTerms("its the lighthouse", candidates, 2), "one carries each of the two, four the third: a tie in the query's order")
	assert.Equal(t, []string{"its", conceptOars}, rareTerms("its oars of", candidates, 3), "the query has two the answer carries")
	assert.Empty(t, rareTerms("…", candidates, 2))
	assert.Empty(t, rareTerms("keel", candidates, 2), "a term no candidate carries is no rare word")
}

// A chunk every keyword returned is scored the minimum cosine over them, best
// first; a chunk some returned follows at 0, the most keywords first, a tie
// in the order of first appearance.
func TestKwMinIsTheMinimumCosineOverTheKeywords(t *testing.T) {
	x, y, z, w := service.Hit{Path: "x", Score: 0.9}, service.Hit{Path: "y", Score: 0.8}, service.Hit{Path: "z", Score: 0.7}, service.Hit{Path: "w", Score: 0.6}
	first := []service.Hit{x, y, z}
	second := []service.Hit{{Path: "y", Score: 0.5}, w, {Path: "z", Score: 0.75}}
	got := KwMin([][]service.Hit{first, second})
	require.Len(t, got, 4)
	assert.Equal(t, []string{"z", "y", "x", "w"}, pathsOf(got), "z at the minimum of 0,7 and 0,75, y at 0,5; x and w one keyword each, at 0")
	for i, want := range []float64{0.7, 0.5, 0, 0} {
		assert.InDelta(t, want, got[i].Score, 1e-6, "hit %d", i)
	}
	assert.Equal(t, []string{"x", "y", "z"}, pathsOf(KwMin([][]service.Hit{first})), "one keyword: its own order, the minimum its own score")
	assert.Nil(t, KwMin(nil), "no keyword answered: no candidate")
}

// Every run's document carries the folder share of its answers — the first
// five of the ones not empty — and a shape arm its own counts: means and
// recalls, never a term.
func TestShapeFiguresAreAggregatesAlone(t *testing.T) {
	arm := map[string]Hits{
		"q1": {Paths: []string{pathAOne, pathATwo, pathBOne}},
		"q2": {Paths: []string{pathAOne, pathATwo, pathAThree, "a/four.md", "a/five.md", pathBOne}},
		"n1": {},
	}
	f := shapeFigures(arm, nil)
	assert.InDelta(t, 50.0, f.Folders2Top5, 1e-9, "one of two answers holds two folders in its first five")
	assert.Equal(t, 2, f.Answers)
	assert.Nil(t, f.All)
	assert.Nil(t, f.KwMin)

	sh := NewShape(ArmAll)
	sh.fallback = 1
	sh.rareFigures[2] = &RareFigures{Questions: 4, Answerable: 2, HitsAny: 20, HitsAll: 4, Fallback: 1, R5Any: 1, R5All: 2}
	f = shapeFigures(arm, sh)
	require.NotNil(t, f.All)
	assert.Equal(t, 1, f.All.Fallback)
	assert.Equal(t, &RareFigures{Questions: 4, Answerable: 2, HitsAny: 5, HitsAll: 1, Fallback: 1, R5Any: 50, R5All: 100}, f.All.Rare2)
	assert.Nil(t, f.All.Rare3, "not asked")
	assert.Nil(t, f.KwMin)

	sh = NewShape(ArmKwMin)
	sh.asked, sh.failed, sh.none = 7, 2, 1
	f = shapeFigures(arm, sh)
	assert.Equal(t, &KwMinFigures{Keywords: 7, Failed: 2, None: 1}, f.KwMin)
	assert.Nil(t, f.All)
	assert.InDelta(t, 0.0, shapeFigures(map[string]Hits{}, nil).Folders2Top5, 1e-9, "no answer: no share")
}

// Through the service, over the harness's server: each shape arm runs as the
// runner asks it, and its figures are the run's — the vectors by the fake
// embedder, the words with no provider. The document carries no text.
func TestRunUnderTheShapeArmsCountsItsFigures(t *testing.T) {
	for _, tc := range []struct {
		arm     string
		mode    string
		vectors bool
	}{{ArmCap2, ModeVector, true}, {ArmKwMin, ModeVector, true}, {ArmAll, ModeFTS, false}} {
		t.Run(tc.arm, func(t *testing.T) {
			svc := serviceOf(t, tc.vectors)
			stored(t, svc)
			sh := NewShape(tc.arm)
			rep, err := Run(t.Context(), svc, &Options{Corpus: corpusDir(t), Questions: set, Slug: slugEvaltest, Mode: tc.mode, NoImport: true,
				Arm: &Fusion{Fusion: tc.arm}, Shape: sh})
			require.NoError(t, err)
			assert.Equal(t, tc.arm, rep.Arm.Fusion)
			assert.Equal(t, 2, rep.Answerable)
			require.NotNil(t, rep.Shape)
			assert.Positive(t, rep.Shape.Answers)
			assert.LessOrEqual(t, rep.Shape.Answers, 3)
			switch tc.arm {
			case ArmCap2:
				assert.Equal(t, map[string]int{CapMode: 3}, rep.Arm.Modes)
				assert.Nil(t, rep.Shape.KwMin)
			case ArmKwMin:
				assert.Equal(t, map[string]int{KwMinMode: 3}, rep.Arm.Modes)
				require.NotNil(t, rep.Shape.KwMin)
				assert.Equal(t, 0, sh.failed, "the fake embedder fails no keyword")
				assert.Zero(t, rep.Shape.KwMin.Failed)
				assert.Positive(t, rep.Shape.KwMin.Keywords)
			case ArmAll:
				require.NotNil(t, rep.Shape.All)
				assert.Equal(t, 3, rep.Shape.All.Rare2.Questions)
				assert.Equal(t, 3, rep.Shape.All.Rare3.Questions)
				assert.Equal(t, 2, rep.Shape.All.Rare2.Answerable)
				assert.LessOrEqual(t, rep.Shape.All.Rare2.HitsAll, rep.Shape.All.Rare2.HitsAny)

				// A query no term of which a candidate carries is not asked
				// (the service refuses an empty one) and ends no run: it is
				// counted. A set's run died on such a question before.
				reader := &store.Token{Name: nameTest, Scopes: []string{store.ScopeRead}}
				res, err := svc.Search(t.Context(), reader, &service.Query{Text: set[0].Question, Limit: 50, Mode: service.ModeWord, SkipRerank: true})
				require.NoError(t, err)
				sh2 := NewShape(ArmAll)
				err = sh2.rare(t.Context(), svc, reader, Question{ID: "none", Question: "zzqqxx wwvvkk"}, res.Hits, 50, slugEvaltest)
				require.NoError(t, err, "a question without a rare word is no error")
				assert.Equal(t, &RareFigures{WithoutWords: 1}, sh2.rareFigures[2])
				assert.Equal(t, &RareFigures{WithoutWords: 1}, sh2.rareFigures[3])
			}
		})
	}
}
