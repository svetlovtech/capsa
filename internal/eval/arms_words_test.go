package eval

import (
	"context"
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
