package postgres

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/svetlovtech/capsa/internal/store"
)

// Three rules a statement is built from, each written once: what judges a chunk for a model, what a write of
// vectors refuses, what a relink inserts. Their texts and orders are pinned here, as no server sees them.

func TestPendingRuleNamesTheModelsParameter(t *testing.T) {
	// Every statement names the chunks table k.
	// With no model only a missing vector counts, stale or not, and nothing is appended.
	for _, stale := range []bool{false, true} {
		rule, out := pendingRule("", nil, stale)
		assert.Equal(t, fmt.Sprintf(chunkNoVector, "k"), rule)
		assert.Empty(t, out)
	}
	for _, tc := range []struct {
		stale bool
		want  string
	}{
		{false, chunkPending},
		{true, chunkStale},
	} {
		rule, out := pendingRule("m", []any{"bundle"}, tc.stale)
		assert.Equal(t, []any{"bundle", "m"}, out)
		assert.Equal(t, fmt.Sprintf(tc.want, "k", 2), rule, "stale %v", tc.stale)
	}
}

func TestUsableAllRefusesBeforeAnythingIsSent(t *testing.T) {
	s := &Store{dim: 3}
	good := []float32{1, 0, 0}
	assert.NoError(t, s.usableAll(opEmbeddings, "", []int{0}, [][]float32{good}))
	assert.NoError(t, s.usableAll(opVectors, "concept 7", []int{0, 1}, [][]float32{good, good}))

	for _, tc := range []struct {
		err  error
		want string
	}{
		{s.usableAll(opEmbeddings, "", []int{0, 1}, [][]float32{good}), "store embeddings: 2 ords for 1 vectors"},
		{s.usableAll(opVectors, "concept 7", []int{0}, nil), "store vectors: concept 7: 1 ords for 0 vectors"},
		{s.usableAll(opEmbeddings, "", []int{1}, [][]float32{{0, 0, 0}}),
			"store embeddings: chunk 1 has an unusable vector (length 3, NaN, Inf or all zero; the width is 3)"},
		{s.usableAll(opVectors, "concept 7", []int{1}, [][]float32{{0, 0, 0}}),
			"store vectors: concept 7 chunk 1 has an unusable vector (length 3, NaN, Inf or all zero; the width is 3)"},
	} {
		assert.EqualError(t, tc.err, tc.want)
	}
}

func TestLinkRowsIsOneWalkInOrder(t *testing.T) {
	links := []store.LinkInput{
		{Kind: "relates", Path: "b"}, {Kind: "supports", Path: "a"}, {Kind: "relates", Path: "b"}, {Kind: "blocks", Path: "c"},
	}
	kinds, targets, paths := linkRows("team/x", links)
	assert.Equal(t, []string{"relates", "supports", "blocks"}, kinds, "a link twice is one edge, in the order of the links")
	assert.Equal(t, []string{"team/b", "team/a", "team/c"}, targets)
	assert.Equal(t, []string{"a", "b", "c"}, paths, "the distinct paths, sorted")

	kinds, targets, paths = linkRows("team/x", nil)
	assert.Nil(t, kinds)
	assert.Nil(t, targets)
	assert.Nil(t, paths)
}
