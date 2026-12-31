package eval

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// wordsStub is the store as the arms of the words read it, answering nothing.
type wordsStub struct{}

func (wordsStub) EnsureDualWords(context.Context) error { return nil }
func (wordsStub) FillDualWords(context.Context) (int, error) {
	return 0, nil
}
func (wordsStub) SearchFTSDual(context.Context, string, *store.Filter, int) ([]store.Hit, error) {
	return nil, nil
}
func (wordsStub) SearchFTSGrown(context.Context, string, []string, *store.Filter, int) ([]store.Hit, error) {
	return nil, nil
}
func (wordsStub) TermDocs(context.Context, []string) (indexed int, docs map[string]int, err error) {
	return 0, nil, nil
}
func (wordsStub) IndexWords(string) []string { return nil }

// filterWords is the store as the dual arm reads it, keeping the filter it was asked under.
type filterWords struct {
	wordsStub
	asked *store.Filter
}

func (w *filterWords) SearchFTSDual(_ context.Context, _ string, f *store.Filter, _ int) ([]store.Hit, error) {
	w.asked = f
	return nil, nil
}

// The dual search is asked under the run's token's restriction, as every leg of the service is: a restricted run's
// token names its bundle, and the filter the arm hands the store names it; an unrestricted run's names none.
func TestTheDualSearchAsksUnderTheTokensRestriction(t *testing.T) {
	for _, tc := range []struct {
		name string
		ids  []string
	}{
		{"unrestricted", nil},
		{"restricted", []string{"the-corpus"}},
	} {
		w := &filterWords{}
		tok := &store.Token{BundleIDs: tc.ids}
		opts := &Options{Arm: &Fusion{Fusion: ArmDualToken}, Words: w}
		_, err := askOne(t.Context(), nil, tok, &Question{Question: "a question"}, 5, opts, ModeFTS)
		require.NoError(t, err, tc.name)
		require.NotNil(t, w.asked, tc.name)
		assert.Equal(t, tc.ids, w.asked.BundleIDs, tc.name)
		if len(tc.ids) > 0 {
			// The list is the arm's own: what it writes into it reaches no token.
			w.asked.BundleIDs[0] = "another"
			assert.Equal(t, []string{"the-corpus"}, tok.BundleIDs, tc.name)
		}
	}
}

// fakeWords is one database as the arms of the words read it: where it stands in the walk, what its dual search
// answers, how many chunks it indexes, and the words its normaliser makes.
type fakeWords struct {
	name     string
	hits     []store.Hit
	indexed  int
	docs     map[string]int
	words    []string
	ensured  int
	filled   int
	refusing error
	// norm, when set, is the normaliser by the text; else words is every text's.
	norm func(string) []string
	// grown keeps the grown query as it was asked: the text, the terms and the filter.
	grownText  string
	grownTerms []string
	grown      *store.Filter
}

func (f *fakeWords) EnsureDualWords(context.Context) error {
	f.ensured++
	return f.refusing
}
func (f *fakeWords) FillDualWords(context.Context) (int, error) {
	f.filled++
	return len(f.hits), f.refusing
}
func (f *fakeWords) SearchFTSDual(context.Context, string, *store.Filter, int) ([]store.Hit, error) {
	return f.hits, f.refusing
}
func (f *fakeWords) SearchFTSGrown(_ context.Context, text string, terms []string, filter *store.Filter, _ int) ([]store.Hit, error) {
	f.grownText, f.grownTerms, f.grown = text, terms, filter
	return f.hits, f.refusing
}
func (f *fakeWords) TermDocs(context.Context, []string) (indexed int, docs map[string]int, err error) {
	return f.indexed, f.docs, f.refusing
}
func (f *fakeWords) IndexWords(text string) []string {
	if f.norm != nil {
		return f.norm(text)
	}
	return f.words
}

// walkOf is a WordsOf over the databases given, in their order; the walk is counted.
func walkOf(databases ...*fakeWords) (of WordsOf, walks *int) {
	walks = new(int)
	return func(_ context.Context, _ *store.Token, ask func(Words) error) error {
		*walks++
		for _, d := range databases {
			if err := ask(d); err != nil {
				return err
			}
		}
		return nil
	}, walks
}

// The second pass asks the store with the terms as the index's normaliser made them — apart from the text, which
// alone is normalised again — under the first pass's filter, and its answer is blended with the first pass's.
func TestTheSecondPassAsksTheTermsAsTheIndexMadeThem(t *testing.T) {
	w := &fakeWords{indexed: 20, docs: map[string]int{"databas": 1},
		norm: func(text string) []string {
			if text == "where are the rows kept" {
				return []string{"row"}
			}
			return []string{"databas"}
		},
		hits: []store.Hit{{Path: "notes/one", Score: 4}},
	}
	tok := &store.Token{BundleIDs: []string{"the-corpus"}}
	first := &service.Result{Mode: ModeFTS, Hits: []service.Hit{{Path: "notes/one", Score: 2}, {Path: "notes/two", Score: 1}}}
	res, err := growWords(t.Context(), w, tok, "where are the rows kept", first, 5)
	require.NoError(t, err)
	assert.Equal(t, "where are the rows kept", w.grownText, "the text, apart from the terms")
	assert.Equal(t, []string{"databas"}, w.grownTerms, "the index's word, never normalised again")
	require.NotNil(t, w.grown)
	assert.Equal(t, []string{"the-corpus"}, w.grown.BundleIDs, "the first pass's filter")
	assert.Equal(t, prfMode, res.Mode)
	require.Len(t, res.Hits, 2)
	assert.Equal(t, 2+prfSecondWeight*4, float64(res.Hits[0].Score), "a hit of both passes carries both scores")
}

// The arms' door over several databases: the dual index is made and filled on each, a question is asked on each and
// the answers are made one — best first whatever the database, a tie keeping the earlier database's hit, the limit's
// first —, the terms' document frequency is summed, and the normaliser is the first database's.
func TestTheArmsOfTheWordsReadEveryDatabaseOfTheSearch(t *testing.T) {
	home := &fakeWords{name: "home", hits: []store.Hit{{Path: "a", Score: 3}, {Path: "c", Score: 1}}, indexed: 10,
		docs: map[string]int{"stem": 1}, words: []string{"queri"}}
	base := &fakeWords{name: "base", hits: []store.Hit{{Path: "b", Score: 3}, {Path: "d", Score: 2}}, indexed: 30,
		docs: map[string]int{"stem": 2}, words: []string{"other"}}
	of, walks := walkOf(home, base)
	tok := &store.Token{}
	e := &everyWords{of: of, tok: tok}
	require.NoError(t, e.EnsureDualWords(t.Context()))
	total, err := e.FillDualWords(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 4, total, "each database's fill counts for the walk")
	assert.Equal(t, 1, home.ensured, "the home's index is made")
	assert.Equal(t, 1, base.ensured, "and the base's, in a database of its own")

	hits, err := e.SearchFTSDual(t.Context(), "a question", nil, 3)
	require.NoError(t, err)
	require.Len(t, hits, 3, "the limit's first over every database")
	assert.Equal(t, []string{"a", "b", "d"}, []string{hits[0].Path, hits[1].Path, hits[2].Path}, "best first, a tie keeping the earlier database's")

	indexed, docs, err := e.TermDocs(t.Context(), []string{"stem"})
	require.NoError(t, err)
	assert.Equal(t, 40, indexed, "the chunks of every database")
	assert.Equal(t, map[string]int{"stem": 3}, docs, "a term's documents summed")
	assert.Equal(t, []string{"queri"}, e.IndexWords("query"), "the first database's normaliser")
	assert.Equal(t, 4, *walks, "a door is a walk; the normaliser's is not")
}

// An error of one database ends the walk with it, and nothing of the databases after it is asked; a walk that stands
// on no database is a door the run refuses.
func TestTheArmsOfTheWordsStopAtADatabasesError(t *testing.T) {
	first := &fakeWords{name: "first", refusing: errors.New("the server closed the connection")}
	second := &fakeWords{name: "second"}
	of, _ := walkOf(first, second)
	e := &everyWords{of: of}
	err := e.EnsureDualWords(t.Context())
	require.ErrorContains(t, err, "the server closed the connection")
	assert.Equal(t, 0, second.ensured, "the database after the failing one is not asked")

	none, _ := walkOf()
	opts := &Options{Arm: &Fusion{Fusion: ArmPRFWords}, WordsOf: none}
	err = bindWords(t.Context(), opts, &store.Token{})
	require.ErrorIs(t, err, errNoWords, "a walk over no database")
}

// The run refuses an arm of the words without a door — ready or through the service — before the import costs anything,
// and another arm never walks.
func TestAnArmOfTheWordsIsRefusedWithoutADoor(t *testing.T) {
	for _, opts := range []*Options{
		{Arm: &Fusion{Fusion: ArmDualToken}},
		{Arm: &Fusion{Fusion: ArmPRFWords}},
	} {
		require.ErrorIs(t, refuseArm(opts), errNoWords)
	}
	of, walks := walkOf(&fakeWords{})
	require.NoError(t, refuseArm(&Options{Arm: &Fusion{Fusion: ArmDualToken}, WordsOf: of}))
	other := &Options{Arm: &Fusion{Fusion: "another-arm"}, WordsOf: of}
	require.NoError(t, bindWords(t.Context(), other, &store.Token{}))
	assert.Equal(t, 0, *walks, "no walk for another arm")
}

// The two arms of the words ride `--arm` as the substring's do: by their name, without the cut, and an unknown name
// is refused naming them among the others.
func TestParseArmTakesTheArmsOfTheWordsWithoutTheCut(t *testing.T) {
	for _, name := range WordArms {
		a, err := ParseArm(name)
		require.NoError(t, err)
		require.Equal(t, Fusion{Fusion: name}, a)
		_, err = ParseArm(name + "+" + Cut05)
		require.ErrorIs(t, err, errUnknownArm, "the arms of the words ride without the cut")
	}
	_, err := ParseArm("dual")
	require.ErrorIs(t, err, errUnknownArm)
	for _, name := range WordArms {
		require.Contains(t, err.Error(), name, "the refusal names the arms")
	}
	require.True(t, IsWordArm(ArmPRFWords))
	require.False(t, IsWordArm(armRRF60))
}

// A list of the words' arms needs no embeddings endpoint; a fusion in it does.
func TestWordArmsWordsOnly(t *testing.T) {
	both := []Fusion{{Fusion: ArmDualToken}, {Fusion: ArmPRFWords}}
	require.True(t, WordArmsWordsOnly(both))
	require.False(t, WordArmsWordsOnly([]Fusion{{Fusion: ArmDualToken}, {Fusion: armRRF60}}))
	require.False(t, WordArmsWordsOnly(nil))
}

// An arm of the words without the store's doors is refused before the import costs anything; with them, never.
func TestAnArmOfTheWordsIsRefusedWithoutTheStore(t *testing.T) {
	for _, name := range WordArms {
		opts := &Options{Arm: &Fusion{Fusion: name}}
		require.ErrorIs(t, refuseArm(opts), errNoWords)
		opts.Words = wordsStub{}
		require.NoError(t, refuseArm(opts))
		require.NoError(t, makeDualWords(t.Context(), opts))
	}
	// Another arm makes no index and asks no doors; the dual arm alone does, and asks them.
	require.ErrorIs(t, makeDualWords(t.Context(), &Options{Arm: &Fusion{Fusion: ArmDualToken}}), errNoWords)
	require.NoError(t, makeDualWords(t.Context(), &Options{Arm: &Fusion{Fusion: ArmPRFWords}}))
	require.NoError(t, makeDualWords(t.Context(), &Options{}))
}

// The two passes blend over their union by the chunk's place: a hit of both keeps its first-pass score and takes
// the share of its second-pass one, a hit of the second pass alone stands at that share, the best first — a tie
// keeping the first pass's order — and the limit's first.
func TestBlendPassesKeepsTheFirstPassAndAddsAShareOfTheSecond(t *testing.T) {
	hit := func(path string, ord int, score float32) service.Hit {
		return service.Hit{Bundle: "kb", Path: path, Ord: ord, Score: score}
	}
	first := []service.Hit{hit("a", 0, 2), hit("b", 0, 1)}
	second := []service.Hit{hit("b", 0, 4), hit("c", 0, 1), hit("a", 1, 4)}
	out := blendPasses(first, second, 10)
	require.Len(t, out, 4)
	require.Equal(t, "a", out[0].Path)
	require.Equal(t, float32(2), out[0].Score)
	require.Equal(t, "b", out[1].Path, "a tie keeps the first pass's order")
	require.InDelta(t, 2, out[1].Score, 1e-6)
	require.Equal(t, "a", out[2].Path)
	require.Equal(t, 1, out[2].Ord)
	require.InDelta(t, 1, out[2].Score, 1e-6)
	require.Equal(t, "c", out[3].Path)
	require.InDelta(t, 0.25, out[3].Score, 1e-6)
	require.Equal(t, float32(1), first[1].Score, "the first pass's own hits are not written on")
	require.Len(t, blendPasses(first, second, 2), 2)
}

var _ Words = wordsStub{} // the doors the run hands the arms are the store's own
