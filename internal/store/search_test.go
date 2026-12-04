package store

import (
	"math"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The query vector goes through the same gate as a stored one, before the
// scan: an unusable vector would fail the whole search with no clear cause.
func TestSearchVectorRefusesUnusableQueries(t *testing.T) {
	r := testRepo(t)
	for name, q := range map[string][]float32{
		"another width": {1, 2, 3},
		"all zero":      make([]float32, VectorDim),
		"one NaN":       secondComponent(float32(math.NaN())),
		"one Inf":       secondComponent(float32(math.Inf(-1))),
	} {
		t.Run(name, func(t *testing.T) {
			hits, err := r.SearchVector(t.Context(), q, &Filter{EmbeddingModel: "m"}, 10)
			require.Error(t, err)
			assert.Nil(t, hits)
		})
	}
	hits, err := r.SearchVector(t.Context(), unit(0), &Filter{EmbeddingModel: "m"}, 10)
	require.NoError(t, err, "a unit vector is fine, against an empty database")
	assert.Empty(t, hits)
}

// A search on a database 0.1.0 left answers in plaintext. The hit's heading and
// text were opened; its title and description come from the concept row and
// went out as the ciphertext itself (`enc1:…` as the title of every result).
func TestSealedSearchOpensTitleAndDescription(t *testing.T) {
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "sealed")
	c := concept(b.ID, "services/deploy", "deploy body")
	c.Title, c.Description = "deploy-flow", "Как деплоится"
	res, err := r.UpsertConcept(ctx, c, "test")
	require.NoError(t, err)
	c.ID = res.ID
	require.NoError(t, r.ReplaceChunks(ctx, c.ID, []ChunkInput{{Ord: 0, Heading: "Deploy", Text: "deploy with ansible"}}))
	sealAs010(ctx, t, r, box) // as 0.1.0 left it
	r.SetBox(box)
	var stored string
	require.NoError(t, r.db.QueryRow(ctx, `SELECT title FROM memory_concepts WHERE id = $1`, c.ID).Scan(&stored))
	assert.True(t, hasPrefix(stored), "the row is sealed")
	storeEmbeddings(ctx, t, r, c.ID, []int{0}, [][]float32{unit(0)})

	hits, err := r.SearchVector(ctx, unit(0), &Filter{EmbeddingModel: "m"}, 10)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, "deploy-flow", hits[0].Title)
	assert.Equal(t, "Как деплоится", hits[0].Description)
	assert.Equal(t, "Deploy", hits[0].Heading)
	assert.Equal(t, "deploy with ansible", hits[0].Text)
}

// A sealed hit whose concept columns do not open — written under another
// key, or copied from another row — is an error, never a result with
// ciphertext in it. The AAD is the one the row write sealed them with.
func TestSealedSearchRefusesATitleFromAnotherRow(t *testing.T) {
	key, err := NewBox(testKey[:])
	require.NoError(t, err)
	r := testRepo(t)
	r.SetBox(key)
	ctx := t.Context()
	b := seedBundle(t, r, "sealed")
	c := concept(b.ID, "a", "body")
	c.Title = "A title"
	res, err := r.UpsertConcept(ctx, c, "test")
	require.NoError(t, err)
	c.ID = res.ID
	require.NoError(t, r.ReplaceChunks(ctx, c.ID, []ChunkInput{{Ord: 0, Heading: "H", Text: "chunk"}}))
	storeEmbeddings(ctx, t, r, c.ID, []int{0}, [][]float32{unit(0)})
	hits, err := r.SearchVector(ctx, unit(0), &Filter{EmbeddingModel: "m"}, 10)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, "A title", hits[0].Title)

	// The same title, sealed for another path of the bundle, does not open here.
	moved, err := key.Seal("A title", conceptAAD(b.ID, "elsewhere")+"title")
	require.NoError(t, err)
	_, err = r.db.Exec(ctx, `UPDATE memory_concepts SET title = $2 WHERE id = $1`, c.ID, moved)
	require.NoError(t, err)
	hits, err = r.SearchVector(ctx, unit(0), &Filter{EmbeddingModel: "m"}, 10)
	require.Error(t, err, "a title bound to another row does not open")
	assert.Nil(t, hits)
}

// filterArgs is the one place the filter's parameters are laid out for the
// two searches' shared WHERE clause: nil for "no limit", an empty array for
// "no restriction", never a NULL array.
func TestFilterArgs(t *testing.T) {
	assert.Equal(t, []any{nil, nil, []string{}, false, []string{}, nil}, filterArgs(&Filter{}), "an empty filter")
	assert.Equal(t, []any{"b", "Host", []string{"prod"}, true, []string{"x", "y"}, "m"},
		filterArgs(&Filter{BundleID: "b", Type: "Host", Tags: []string{"prod"}, IncludeNotCurrent: true, BundleIDs: []string{"x", "y"}, EmbeddingModel: "m"}))
	assert.Equal(t, []any{nil, nil, []string{}, false, []string{}, nil}, filterArgs(&Filter{EmbeddingModel: ""}), "no model is no restriction")
}

// A word search hit whose title does not open — sealed with another key
// after the chunk was indexed — is an error, not a result with ciphertext in
// it. The match is on the chunk's text, which is plaintext and stays so; the
// concept's columns are opened on the way out (openHits).
func TestSearchFTSRefusesAHitThatDoesNotOpen(t *testing.T) {
	ctx := t.Context()
	r := testRepo(t)
	b := seedBundle(t, r, "kb")
	c := concept(b.ID, "a", "deploy with ansible")
	c.Title = "A title"
	res, err := r.UpsertConcept(ctx, c, "test")
	require.NoError(t, err)
	require.NoError(t, r.ReplaceChunks(ctx, res.ID, []ChunkInput{{Ord: 0, Heading: "H", Text: "deploy with ansible"}}))
	hits, err := r.SearchFTS(ctx, "ansible", &Filter{}, 10)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, "A title", hits[0].Title)

	other, err := NewBox(otherKey[:])
	require.NoError(t, err)
	sealed, err := other.Seal("A title", conceptAAD(b.ID, "a")+"title")
	require.NoError(t, err)
	_, err = r.db.Exec(ctx, `UPDATE memory_concepts SET title = $2 WHERE id = $1`, res.ID, sealed)
	require.NoError(t, err)

	hits, err = r.SearchFTS(ctx, "ansible", &Filter{}, 10)
	require.Error(t, err, "the text still matches; the title it points at does not open")
	assert.Contains(t, err.Error(), "no content key is configured")
	assert.Nil(t, hits)
}

// A vector search orders equal distances deterministically — the older
// concept first, then the chunk's place — because the SQL now orders by the
// distance alone (the one form the HNSW index can answer) and the database
// returns ties in any order: the exact scan's top-N sort is not stable, and
// the index's is the graph's. The order is the service's, set after the
// read; the answer must not depend on the plan.
func TestSearchVectorOrdersTiesDeterministically(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	// Three concepts with the same two chunk vectors each: every distance
	// ties, across concepts and within them.
	same := []ChunkInput{{Ord: 0, Heading: "H", Text: "alpha"}, {Ord: 1, Heading: "H", Text: "beta"}}
	ids := make([]int64, 3)
	for i, path := range []string{"c", "a", "b"} {
		c := seedConcept(t, r, b.ID, path, "body", same)
		ids[i] = c.ID
		storeEmbeddings(ctx, t, r, c.ID, []int{0, 1}, [][]float32{unit(0), unit(0)})
	}
	// ids are in creation order c, a, b: the older concept first means c
	// before a before b whatever their names.
	want := make([][2]int64, 0, 6)
	for _, id := range ids {
		want = append(want, [2]int64{id, 0}, [2]int64{id, 1})
	}
	for range 5 {
		hits, err := r.SearchVector(ctx, unit(0), &Filter{EmbeddingModel: "m"}, 10)
		require.NoError(t, err)
		require.Len(t, hits, 6)
		got := make([][2]int64, 0, 6)
		for _, h := range hits {
			assert.Equal(t, float32(1), h.Score)
			got = append(got, [2]int64{h.ConceptID, int64(h.Ord)})
		}
		assert.Equal(t, want, got, "the same order every time")
	}
	// A nearer vector leads whatever its concept's age: every other chunk
	// becomes a little farther from the query.
	near := make([]float32, VectorDim)
	near[0], near[1] = 1, 0.5 // cosine 0.894 with the query
	_, err := r.db.Exec(ctx, `UPDATE memory_chunks SET embedding = $2::halfvec WHERE NOT (concept_id = $1 AND ord = 0)`, ids[2], vectorLiteral(near))
	require.NoError(t, err)
	hits, err := r.SearchVector(ctx, unit(0), &Filter{EmbeddingModel: "m"}, 10)
	require.NoError(t, err)
	require.Len(t, hits, 6)
	assert.Equal(t, ids[2], hits[0].ConceptID, "the exact match leads")
	assert.Equal(t, 0, hits[0].Ord)
	assert.Greater(t, hits[0].Score, hits[1].Score)
	assert.Equal(t, append(slices.Clone(want[:4]), want[5]), got2(hits[1:]), "and the ties behind it keep their order")
}

// got2 is the (concept, ord) of each hit.
func got2(hits []Hit) [][2]int64 {
	out := make([][2]int64, 0, len(hits))
	for i := range hits {
		out = append(out, [2]int64{hits[i].ConceptID, int64(hits[i].Ord)})
	}
	return out
}
