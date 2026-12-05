package service

import (
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// The identity of a vector carries its width beside the model and the
// recipe, and one function decides it. At the shipped 1024 the identity is
// what it always was — the bare model's name, or `<model>@v2` — so every
// graph already stored stays valid; at another width it is another identity,
// and a vector of another width is never ranked with the configured one.
func TestVectorIdentityCarriesTheWidth(t *testing.T) {
	assert.Equal(t, "", VectorIdentity("", false, 512), "no model: no identity")
	assert.Equal(t, "m", VectorIdentity("m", false, store.VectorDim), "the shipped width keeps the bare name")
	assert.Equal(t, "m@v2", VectorIdentity("m", true, store.VectorDim), "and the recipe's form")
	assert.Equal(t, "m@512", VectorIdentity("m", false, 512))
	assert.Equal(t, "m@v2@512", VectorIdentity("m", true, 512), "the recipe, then the width")
	assert.Equal(t, "m@64", VectorIdentity("m", false, 64))
	assert.NotEqual(t, VectorIdentity("m", false, 512), VectorIdentity("m", false, 768), "two widths are two identities")
}

// A corpus of a 512-wide model is stored, searched and found at 512: the
// service records every vector with the identity of that width, on the
// store's and the server's width. A change of model at the same width is
// what it always was — refused, counted, made again.
func TestACorpusIsSearchedAtTheConfiguredWidth(t *testing.T) {
	client := testdb.NewDim(t, 512)
	svc := New(store.NewDim(client, 512), embed.NewFake(512), slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	ctx := t.Context()
	for _, p := range []string{"deploy", "restore"} {
		_, _, err := svc.PutConcept(ctx, writer, "kb", p, "---\ntype: Playbook\n---\n# "+p+"\n\n"+p+" the "+p+" thing\n")
		require.NoError(t, err)
	}
	assert.Equal(t, "fake@512", svc.chunkIdentity())
	assert.Equal(t, "fake@512", svc.episodeIdentity())
	res, err := svc.Search(ctx, writer, &Query{Text: "deploy the deploy thing", Bundle: "kb"})
	require.NoError(t, err)
	require.Equal(t, "vector", res.Mode)
	require.NotEmpty(t, res.Hits)
	assert.Equal(t, "deploy", res.Hits[0].Path)
	stale, err := svc.StaleEmbeddings(ctx)
	require.NoError(t, err)
	assert.Zero(t, stale)

	svc.embed = &renamedProvider{Provider: embed.NewFake(512), name: "other-model"}
	assert.Equal(t, "other-model@512", svc.chunkIdentity())
	res, err = svc.Search(ctx, writer, &Query{Text: "deploy the deploy thing", Bundle: "kb"})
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
