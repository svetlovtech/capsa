package service

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/store"
)

// recorder is a provider that keeps the texts it was asked for — what a
// chunk was embedded as.
type recorder struct {
	embed.Provider
	mu    sync.Mutex
	texts []string
}

func (r *recorder) Embed(ctx context.Context, texts []string, kind embed.Kind) ([][]float32, error) {
	r.mu.Lock()
	r.texts = append(r.texts, texts...)
	r.mu.Unlock()
	return r.Provider.Embed(ctx, texts, kind)
}

func (r *recorder) sent() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.texts...)
}

// A vector's identity is the model AND the recipe, and the default is v1: a
// chunk is embedded as its breadcrumb and its text, and recorded with the
// bare model's name — every graph already stored stays valid. Under v2 a
// chunk is embedded as `title: … | text: …` and recorded as `<model>@v2`: a
// server configured with v1 does not rank it and makes it again — with v1's
// text, under v1's identity — at its next pass, as after a model switch.
func TestRecipeIsPartOfTheVectorsIdentity(t *testing.T) {
	assert.Equal(t, RecipeV1, Config{}.recipe(), "the default is v1")
	assert.Equal(t, RecipeV2, Config{EmbeddingsRecipe: RecipeV2}.recipe())
	assert.Equal(t, RecipeV1, Config{EmbeddingsRecipe: "v3"}.recipe(), "a name that is not v2 is v1")

	rec := &recorder{Provider: embed.NewFake(1024)}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	f := newServiceFixtureIn(t, "kb", Config{})
	repo, v1 := f.repo, f.svc
	v1.embed = rec
	assert.Equal(t, "fake", v1.chunkIdentity(), "v1 keeps the bare model's name")
	v2 := New(repo, rec, logger, Config{EmbeddingsRecipe: RecipeV2})
	assert.Equal(t, "fake@v2", v2.chunkIdentity())
	assert.Equal(t, "title: Shipping | text: ship it", v2.chunkInput(store.PendingChunk{Heading: "Deploy", Text: "ship it", Title: "Shipping"}))
	assert.Equal(t, "Deploy\nship it", v1.chunkInput(store.PendingChunk{Heading: "Deploy", Text: "ship it", Title: "Shipping"}))

	writer := token(t, v1, store.ScopeRead, store.ScopeWrite)
	ctx := t.Context()
	_, _, err := v1.PutConcept(ctx, writer, "kb", "deploy", "---\ntype: Playbook\ntitle: Shipping\n---\n## Deploy\n\nship the release thing\n")
	require.NoError(t, err)
	sent := rec.sent()
	require.NotEmpty(t, sent)
	assert.Equal(t, "Deploy\nship the release thing", sent[len(sent)-1], "v1: the breadcrumb and the text, as before")

	// The chunk as the store lists it: its concept's title comes with it.
	pending, err := repo.ListPendingChunksAfter(ctx, 10, "another-identity", store.ChunkKey{})
	require.NoError(t, err)
	require.Len(t, pending, 1)
	id, title := pending[0].ConceptID, pending[0].Title
	assert.Equal(t, "Shipping", title)

	under := func(identity string) int {
		t.Helper()
		list, err := repo.ListPendingChunksOf(ctx, id, identity)
		require.NoError(t, err)
		return len(list)
	}
	paths := func(s *Service, q string) []string {
		t.Helper()
		res, err := s.Search(ctx, writer, &Query{Text: q, Bundle: "kb"})
		require.NoError(t, err)
		require.Equal(t, "vector", res.Mode)
		out := make([]string, 0, len(res.Hits))
		for _, h := range res.Hits {
			out = append(out, h.Path)
		}
		return out
	}
	assert.Equal(t, 0, under("fake"), "written by v1: not pending for the model's name")
	assert.Equal(t, 1, under("fake@v2"), "and pending for the same model under v2: another identity")
	assert.Contains(t, paths(v1, "ship the release thing"), "deploy")

	// A server on v2 does not rank v1's vector, counts it stale, and its
	// pass makes the chunk again — as v2's text, recorded under v2.
	assert.Empty(t, paths(v2, "ship the release thing"), "a vector of another identity is never ranked")
	stale, err := v2.StaleEmbeddings(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, stale)
	n, err := v2.IndexPending(ctx, 100)
	require.NoError(t, err)
	assert.Equal(t, 1, n.Embedded)
	sent = rec.sent()
	assert.Equal(t, "title: Shipping | text: ship the release thing", sent[len(sent)-1], "v2: the title before the chunk's text")
	assert.Equal(t, 0, under("fake@v2"))
	assert.Equal(t, 1, under("fake"), "v1's is the other identity now")
	assert.Empty(t, paths(v1, "ship the release thing"), "and v1 does not rank v2's vector")
	assert.Contains(t, paths(v2, "ship the release thing"), "deploy")
	stale, err = v1.StaleEmbeddings(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, stale, "what `capsa index` on v1 would make again")

	// A write under v2 records its own chunks at once, under v2.
	_, _, err = v2.PutConcept(ctx, writer, "kb", "rollback", "---\ntype: Playbook\ntitle: Releases\n---\n## Rollback\n\nundo the release thing\n")
	require.NoError(t, err)
	sent = rec.sent()
	assert.Equal(t, "title: Releases | text: undo the release thing", sent[len(sent)-1])
	res, err := v2.Search(ctx, writer, &Query{Text: "undo the release thing", Bundle: "kb"})
	require.NoError(t, err)
	require.Equal(t, "vector", res.Mode)
	require.NotEmpty(t, res.Hits)
	assert.Equal(t, "rollback", res.Hits[0].Path, "found through a vector made under v2, at the write")
}
