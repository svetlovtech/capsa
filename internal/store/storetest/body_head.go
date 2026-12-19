package storetest

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The body's head a row carries with it: the first 1 024 characters of the body as the row keeps it — a count of
// characters, not of bytes — on every summary a listing answers and every hit a search answers. What the service
// makes of it is the service's; the store answers the head and nothing more of the body.

// bodyHeadRows are the three bodies and the head each answers: a long one is cut, a short one is itself, an empty
// one is nothing.
var bodyHeadRows = map[string]struct{ body, head string }{
	"a/long":  {strings.Repeat("ж", 2000), strings.Repeat("ж", store.BodyHeadRunes)},
	"b/short": {"A short body.", "A short body."},
	"c/empty": {"", ""},
}

// headsOf are the hits' heads by the path of each hit's concept.
func headsOf(hits []store.Hit) map[string]string {
	out := map[string]string{}
	for i := range hits {
		out[hits[i].Path] = hits[i].BodyHead
	}
	return out
}

// listingsCarryTheBodyHead: every statement that answers a summary reads the head with it.
func listingsCarryTheBodyHead(t *testing.T, newStore Factory) {
	t.Helper()
	r := newStore(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	for path, row := range bodyHeadRows {
		seedFull(t, r, kb, &conceptSpec{path: path, typ: typeNote, title: path, content: row.body})
	}
	want := map[string]string{}
	for path, row := range bodyHeadRows {
		want[path] = row.head
	}
	heads := func(rows []store.ConceptSummary) map[string]string {
		out := map[string]string{}
		for i := range rows {
			out[rows[i].Path] = rows[i].BodyHead
		}
		return out
	}

	all, err := r.ListConcepts(ctx, "kb", "", false)
	require.NoError(t, err)
	assert.Equal(t, want, heads(all), "ListConcepts")
	page, err := r.ListConceptsPage(ctx, "kb", "", "", nil, 0, false)
	require.NoError(t, err)
	assert.Equal(t, want, heads(page), "ListConceptsPage")
	byReads, err := r.ListConceptsByReads(ctx, "kb", store.ReadQuery{}, store.ReadCursor{}, 0)
	require.NoError(t, err)
	readRows := make([]store.ConceptSummary, 0, len(byReads))
	for i := range byReads {
		readRows = append(readRows, byReads[i].ConceptSummary)
	}
	assert.Equal(t, want, heads(readRows), "ListConceptsByReads")

	got, err := r.GetConcept(ctx, kb.ID, "a/long")
	require.NoError(t, err)
	assert.Equal(t, bodyHeadRows["a/long"].body, got.Body, "a concept read whole answers its whole body")
}

// searchesCarryTheBodyHead: the one column list of every statement that answers a hit reads the head with it — the
// vector search, the word search, the similar words and the grep.
func searchesCarryTheBodyHead(t *testing.T, newStore Factory) {
	t.Helper()
	r := newStore(t)
	r.SetNormalisedWords(true) // before the write: the chunks get their normalised words with it
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	texts := map[string]string{"a/long": "nightly backup needle one", "b/short": "nightly backup needle two", "c/empty": "nightly backup needle three"}
	for path, row := range bodyHeadRows {
		sum := sha256.Sum256([]byte(row.body))
		in := &store.Concept{BundleID: kb.ID, Path: path, Type: typeNote, Status: okf.StatusStable, Title: path, Body: row.body, Content: row.body,
			ContentHash: hex.EncodeToString(sum[:])}
		res, err := r.UpsertConceptIn(ctx, in, kb, actorAnn, store.WriteOptions{Chunks: []store.ChunkInput{{Text: texts[path]}}})
		require.NoError(t, err)
		seedVectors(t, r, res, "m", unitAt(7))
	}
	want := map[string]string{}
	for path, row := range bodyHeadRows {
		want[path] = row.head
	}
	in := &store.Filter{BundleID: kb.ID}

	vectors, err := r.SearchVector(ctx, unitAt(7), &store.Filter{BundleID: kb.ID, EmbeddingModel: "m"}, 10)
	require.NoError(t, err)
	require.Len(t, vectors, 3)
	assert.Equal(t, want, headsOf(vectors), "the vector search")

	words, err := r.SearchFTS(ctx, "needle", in, 10)
	require.NoError(t, err)
	require.Len(t, words, 3)
	assert.Equal(t, want, headsOf(words), "the word search")

	grep, err := r.SearchGrep(ctx, "needle", in, 10)
	require.NoError(t, err)
	require.Len(t, grep, 3)
	assert.Equal(t, want, headsOf(grep), "the grep")

	similar, err := r.SearchSimilar(ctx, "backp", in)
	require.NoError(t, err)
	require.NotEmpty(t, similar, "a query one letter off a word is answered by the similar words")
	for path, head := range headsOf(similar) {
		assert.Equal(t, want[path], head, "the similar words: %s", path)
	}
}
