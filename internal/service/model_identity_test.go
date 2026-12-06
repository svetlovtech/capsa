package service

import (
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// renamedProvider is a provider under another model's name: what a model
// switch looks like to the service, with the same vectors underneath.
type renamedProvider struct {
	embed.Provider
	name string
}

func (p *renamedProvider) Name() string { return p.name }

// A model switch is refused, counted and healed. Once the configured model
// is another one, the vectors the old model made are not ranked — the
// search answers nothing by meaning rather than noise — `capsa stats` and
// the admin status count them as stale and as pending, and the worker, or
// `capsa index`, makes them again with no new command. A write to a concept
// heals that concept on its own. The full-text search is untouched: a
// chunk is found by its words whatever made its vector.
func TestAModelSwitchIsRefusedThenHealed(t *testing.T) {
	fake := embed.NewFake(store.VectorDim)
	svc, _ := newService(t, fake)
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	ctx := t.Context()
	for _, p := range []string{fixtureDeploy, "restore", fixtureTriage} {
		_, _, err := svc.PutConcept(ctx, writer, "kb", p, "---\ntype: Playbook\n---\n# "+p+"\n\n"+p+" the "+p+" thing\n")
		require.NoError(t, err)
	}
	res, err := svc.Search(ctx, writer, &Query{Text: fixtureDeploySentence, Bundle: "kb"})
	require.NoError(t, err)
	require.Equal(t, "vector", res.Mode)
	require.NotEmpty(t, res.Hits)
	assert.Equal(t, fixtureDeploy, res.Hits[0].Path, "found by the first model before the switch")

	// The switch: the provider now answers to another model's name.
	svc.embed = &renamedProvider{Provider: fake, name: fixtureOtherModel}
	res, err = svc.Search(ctx, writer, &Query{Text: fixtureDeploySentence, Bundle: "kb"})
	require.NoError(t, err)
	assert.Equal(t, "vector", res.Mode)
	assert.Empty(t, res.Hits, "refused rather than mixed: no vector of the old model is ranked")
	assert.True(t, res.LowConfidence)
	stale, err := svc.StaleEmbeddings(ctx)
	require.NoError(t, err)
	assert.Equal(t, 3, stale, "every chunk is stale for the new model")
	st, err := svc.Stats(ctx)
	require.NoError(t, err)
	assert.Equal(t, 3, st.StaleEmbeddings, "capsa stats says so")
	require.Len(t, st.Bundles, 1)
	assert.Equal(t, 3, st.Bundles[0].Pending, "and counts them as the new model's work")
	fake.Err = errors.New("provider down")
	res, err = svc.Search(ctx, writer, &Query{Text: fixtureDeploySentence, Bundle: "kb"})
	require.NoError(t, err)
	assert.Equal(t, "fts", res.Mode)
	require.NotEmpty(t, res.Hits, "the full-text search does not care which model made a vector")
	assert.Equal(t, fixtureDeploy, res.Hits[0].Path)
	fake.Err = nil

	// A write heals its own concept: the edited concept's chunks are made
	// again with the new model, as a write embeds what is pending.
	_, _, err = svc.EditConcept(ctx, writer, "kb", fixtureDeploy, &Edit{Section: fixtureDeploy, Content: "changed for the new model"})
	require.NoError(t, err)
	stale, err = svc.StaleEmbeddings(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, stale)
	res, err = svc.Search(ctx, writer, &Query{Text: "changed for the new model", Bundle: "kb"})
	require.NoError(t, err)
	require.NotEmpty(t, res.Hits, "the healed concept is ranked again")
	assert.Equal(t, fixtureDeploy, res.Hits[0].Path)

	// The worker — or `capsa index` — heals the rest, in one pass.
	n, err := svc.IndexPending(ctx, 100)
	require.NoError(t, err)
	assert.Positive(t, n.Embedded)
	stale, err = svc.StaleEmbeddings(ctx)
	require.NoError(t, err)
	assert.Zero(t, stale)
	st, err = svc.Stats(ctx)
	require.NoError(t, err)
	assert.Zero(t, st.StaleEmbeddings)
	assert.Zero(t, st.Bundles[0].Pending)
	n, err = svc.IndexPending(ctx, 100)
	require.NoError(t, err)
	assert.Zero(t, n.Embedded, "idempotent: nothing is left to make again")
	res, err = svc.Search(ctx, writer, &Query{Text: "triage the triage thing", Bundle: "kb"})
	require.NoError(t, err)
	require.NotEmpty(t, res.Hits, "every concept is ranked under the new model")
	assert.Equal(t, fixtureTriage, res.Hits[0].Path)
}

// Without a provider nothing is stale: no model is configured, no vector
// is another model's, and only a missing vector counts as pending.
func TestNoProviderMeansNoStaleVectors(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	writer := token(t, svc, store.ScopeWrite)
	_, _, err := svc.PutConcept(t.Context(), writer, f.slug, "notes/a", "---\ntype: Note\n---\na\n")
	require.NoError(t, err)
	stale, err := svc.StaleEmbeddings(t.Context())
	require.NoError(t, err)
	assert.Zero(t, stale)
	st, err := svc.Stats(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, st.Bundles[0].Pending, "the chunk waits for a provider")
	assert.Zero(t, st.StaleEmbeddings)
}

// A vector made before the model was recorded keeps being ranked, across a
// model switch too: the mixing the identity stops is a vector of another
// *known* model, and an unrecorded one is, in the common case, the very
// model still configured. It is counted stale, and `capsa index` stamps it.
func TestALegacyVectorKeepsBeingRanked(t *testing.T) {
	// A graph made before the model was recorded is 1024 wide — the first
	// width, where an unrecorded vector is ranked, and only there.
	fake := embed.NewFake(store.FirstVectorDim)
	client := testdb.NewDim(t, store.FirstVectorDim)
	svc := New(store.NewDim(client, store.FirstVectorDim), fake, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	ctx := t.Context()
	for _, p := range []string{"legacy", "recorded"} {
		_, _, err := svc.PutConcept(ctx, writer, "kb", p, "---\ntype: Playbook\n---\n# "+p+"\n\n"+p+" the "+p+" thing\n")
		require.NoError(t, err)
	}
	svc.embed = &renamedProvider{Provider: fake, name: fixtureOtherModel}
	// The chunk of "legacy" loses its record — made before the model was
	// kept: the property goes, the vector stays.
	_, err := client.Cypher(ctx, "unrecord_model",
		"MATCH (c:Concept {key: $key})-[:HAS_CHUNK]->(k:Chunk) REMOVE k.embedding_model",
		map[string]any{fixtureKey: "kb/legacy"})
	require.NoError(t, err)
	paths := func(q string) []string {
		res, err := svc.Search(ctx, writer, &Query{Text: q, Bundle: "kb"})
		require.NoError(t, err)
		require.Equal(t, "vector", res.Mode)
		out := make([]string, 0, len(res.Hits))
		for _, h := range res.Hits {
			out = append(out, h.Path)
		}
		return out
	}
	assert.Contains(t, paths("legacy the legacy thing"), "legacy", "ranked as if the new model made it")
	assert.NotContains(t, paths("recorded the recorded thing"), "recorded", "the old model's recorded vector is not ranked")
	st, err := svc.Stats(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, st.StaleEmbeddings, "the unrecorded one is counted, beside the old model's recorded one")
	assert.Equal(t, 2, st.Bundles[0].Pending, "and both are the new model's work")
	_, err = svc.IndexPending(ctx, 100)
	require.NoError(t, err)
	st, err = svc.Stats(ctx)
	require.NoError(t, err)
	assert.Zero(t, st.StaleEmbeddings, "and after capsa index nothing is")
	assert.Contains(t, paths("recorded the recorded thing"), "recorded")
	assert.Contains(t, paths("legacy the legacy thing"), "legacy")
}
