package service

import (
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// The identity of a vector carries its width beside the model and the recipe, and one function
// decides it. At the shipped width and at the first one (1024: what every database had before the width
// was a setting) the identity is the bare model's name, or `<model>@v2` — so every database already stored
// stays valid whatever the shipped width becomes; at another width it is another identity, never ranked with the configured one.
func TestVectorIdentityCarriesTheWidth(t *testing.T) {
	assert.Empty(t, VectorIdentity("", RecipeV1, 768), "no model: no identity")
	assert.Equal(t, "m", VectorIdentity("m", RecipeV1, store.VectorDim), "the shipped width keeps the bare name")
	assert.Equal(t, "m@v2", VectorIdentity("m", RecipeV2, store.VectorDim), "and the recipe's form")
	assert.Equal(t, "m", VectorIdentity("m", RecipeV1, store.FirstVectorDim), "the first width keeps the bare name too: a database stored at it stays valid")
	assert.Equal(t, "m@v2", VectorIdentity("m", RecipeV2, store.FirstVectorDim))
	assert.Equal(t, "m@768", VectorIdentity("m", RecipeV1, 768))
	assert.Equal(t, "m@v2@768", VectorIdentity("m", RecipeV2, 768), "the recipe, then the width")
	assert.Equal(t, "m@v3", VectorIdentity("m", RecipeV3, store.VectorDim), "v3 is its own identity")
	assert.Equal(t, "m@v3@768", VectorIdentity("m", RecipeV3, 768))
	assert.Equal(t, "m@64", VectorIdentity("m", RecipeV1, 64))
	assert.NotEqual(t, VectorIdentity("m", RecipeV1, 768), VectorIdentity("m", RecipeV1, 640), "two widths are two identities")
}

// A corpus of a 768-wide model is stored, searched and found at 768: the service records every
// vector with the identity of that width, on the store's and the server's width. A change of model
// at the same width is refused, counted, made again.
func TestACorpusIsSearchedAtTheConfiguredWidth(t *testing.T) {
	client := teststore.StoreDim(t, 768)
	svc := New(client, embedtest.NewFake(768), slog.New(slog.DiscardHandler), Config{})
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	ctx := t.Context()
	for _, p := range []string{fixtureDeploy, "restore"} {
		_, _, err := svc.PutConcept(ctx, writer, "kb", p, "---\ntype: Playbook\n---\n# "+p+"\n\n"+p+" the "+p+" thing\n")
		require.NoError(t, err)
	}
	assert.Equal(t, "fake@768", svc.chunkIdentity())
	res, err := svc.Search(ctx, writer, &Query{Text: fixtureDeploySentence, Bundle: "kb", Mode: ModeVector})
	require.NoError(t, err)
	require.Equal(t, "vector", res.Mode)
	require.NotEmpty(t, res.Hits)
	assert.Equal(t, fixtureDeploy, res.Hits[0].Path)
	stale, err := svc.StaleEmbeddings(ctx)
	require.NoError(t, err)
	assert.Zero(t, stale)

	svc.embed = &renamedProvider{Provider: embedtest.NewFake(768), name: fixtureOtherModel}
	assert.Equal(t, "other-model@768", svc.chunkIdentity())
	res, err = svc.Search(ctx, writer, &Query{Text: fixtureDeploySentence, Bundle: "kb", Mode: ModeVector})
	require.NoError(t, err)
	assert.Equal(t, "vector", res.Mode)
	assert.Empty(t, res.Hits, "refused rather than mixed: no vector of another model is ranked")
	stale, err = svc.StaleEmbeddings(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, stale)
	_, err = svc.IndexPending(ctx, 100)
	require.NoError(t, err)
	stale, err = svc.StaleEmbeddings(ctx)
	require.NoError(t, err)
	assert.Zero(t, stale)
}
