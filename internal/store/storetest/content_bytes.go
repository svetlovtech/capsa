package storetest

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The content's size a row carries with it — in bytes, of the content as the row keeps it — on every summary a
// listing answers and every hit a search answers. No door of the store writes it: a listing and a search that
// answer it name the key.

// listingSizes are the rows' sizes by the path of each row's concept.
func listingSizes(rows []store.ConceptSummary) map[string]int {
	out := map[string]int{}
	for i := range rows {
		out[rows[i].Path] = rows[i].Bytes
	}
	return out
}

// hitSizes are the hits' sizes by the path of each hit's concept.
func hitSizes(hits []store.Hit) map[string]int {
	out := map[string]int{}
	for i := range hits {
		out[hits[i].Path] = hits[i].Bytes
	}
	return out
}

// listingsCarryTheContentBytes: every statement that answers a summary reads the size with it.
func listingsCarryTheContentBytes(t *testing.T, newStore factory) {
	t.Helper()
	r := newStore(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	want := map[string]int{}
	for path, row := range bodyHeadRows {
		seedFull(t, r, kb, &conceptSpec{path: path, typ: typeNote, title: path, content: row.body})
		want[path] = len(row.body)
	}
	all, err := r.ListConcepts(ctx, "kb", "", false)
	require.NoError(t, err)
	assert.Equal(t, want, listingSizes(all), "ListConcepts")
	byReads, err := r.ListConceptsByReads(ctx, "kb", store.ReadQuery{}, store.ReadCursor{}, 0)
	require.NoError(t, err)
	rows := make([]store.ConceptSummary, 0, len(byReads))
	for i := range byReads {
		rows = append(rows, byReads[i].ConceptSummary)
	}
	assert.Equal(t, want, listingSizes(rows), "ListConceptsByReads")
}

// searchesCarryTheContentBytes: the one column list of every statement that answers a hit reads the size with
// it — the vector search, the word search, the similar words and the grep.
func searchesCarryTheContentBytes(t *testing.T, newStore factory) {
	t.Helper()
	r := newStore(t)
	r.SetNormalisedWords(true) // before the write: the chunks get their normalised words with it
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	texts := map[string]string{"a/long": "nightly backup needle one", "b/short": "nightly backup needle two", "c/empty": "nightly backup needle three"}
	want := map[string]int{}
	for path, row := range bodyHeadRows {
		sum := sha256.Sum256([]byte(row.body))
		in := &store.Concept{BundleID: kb.ID, Path: path, Type: typeNote, Status: okf.StatusStable, Title: path, Body: row.body, Content: row.body,
			ContentHash: hex.EncodeToString(sum[:])}
		res, err := r.UpsertConceptIn(ctx, in, kb, actorAnn, store.WriteOptions{Chunks: []store.ChunkInput{{Text: texts[path]}}})
		require.NoError(t, err)
		seedVectors(t, r, res, "m", unitAt(7))
		want[path] = len(row.body)
	}
	in := &store.Filter{BundleID: kb.ID}

	vectors, err := r.SearchVector(ctx, unitAt(7), &store.Filter{BundleID: kb.ID, EmbeddingModel: "m"}, 10)
	require.NoError(t, err)
	require.Len(t, vectors, 3)
	assert.Equal(t, want, hitSizes(vectors), "the vector search")

	words, err := r.SearchFTS(ctx, "needle", in, 10)
	require.NoError(t, err)
	require.Len(t, words, 3)
	assert.Equal(t, want, hitSizes(words), "the word search")

	grep, err := r.SearchGrep(ctx, "needle", in, 10)
	require.NoError(t, err)
	require.Len(t, grep, 3)
	assert.Equal(t, want, hitSizes(grep), "the grep")

	similar, err := r.SearchSimilar(ctx, "backp", in)
	require.NoError(t, err)
	require.NotEmpty(t, similar, "a query one letter off a word is answered by the similar words")
	for path, size := range hitSizes(similar) {
		assert.Equal(t, want[path], size, "the similar words: %s", path)
	}
}
