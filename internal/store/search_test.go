package store

import (
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

func texts(hits []Hit) []string {
	out := make([]string, len(hits))
	for i := range hits {
		out[i] = hits[i].Text
	}
	return out
}

// hitPaths lists the concepts of the hits, in order.
func hitPaths(hits []Hit) []string {
	out := make([]string, len(hits))
	for i := range hits {
		out[i] = hits[i].Path
	}
	return out
}

// sortedPaths are the hits' concepts, as a set: the two modes rank differently.
func sortedPaths(hits []Hit) []string {
	if len(hits) == 0 {
		return nil
	}
	out := hitPaths(hits)
	slices.Sort(out)
	return out
}

// The vector search ranks the chunks whose vector the configured model made,
// and those of no recorded model, nearest first; a chunk with no vector and
// another model's vector are not candidates. Equal scores come back as the
// older concept's first, then in the chunk's place.
func TestSearchVectorRanksTheConfiguredModelsChunks(t *testing.T) {
	r := NewDim(testdb.NewDim(t, FirstVectorDim), FirstVectorDim) // a graph made before the model was recorded is 1024 wide
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	ops := seedBundle(t, r, slugOps)
	chat := seedFull(t, r, kb, &conceptSpec{path: "services/chat", typ: typePlaybook, title: chatName, description: "the bridge"})
	joy := seedFull(t, r, kb, &conceptSpec{path: "services/joy"})
	lab := seedFull(t, r, ops, &conceptSpec{path: "hosts/dev-lab"})
	legacy := seedFull(t, r, kb, &conceptSpec{path: "old/legacy"})
	foreign := seedFull(t, r, kb, &conceptSpec{path: "other/model"})
	seedChunk(t, r, chat, &chunkSpec{heading: chatName, text: textChatChunk, vec: unitAt(FirstVectorDim, 0), model: "m"})
	seedChunk(t, r, chat, &chunkSpec{ord: 1, heading: chatName, text: textSecondChunk, vec: unitAt(FirstVectorDim, 7), model: "m"})
	seedChunk(t, r, chat, &chunkSpec{ord: 2, text: "pending chunk"})
	seedChunk(t, r, joy, &chunkSpec{text: textJoyChunk, vec: unitAt(FirstVectorDim, 7), model: "m"})
	seedChunk(t, r, lab, &chunkSpec{text: textLabChunk, vec: unitAt(FirstVectorDim, 0), model: "m"})
	seedChunk(t, r, legacy, &chunkSpec{text: textLegacyChunk, vec: unitAt(FirstVectorDim, 7)}) // made before the model was recorded
	seedChunk(t, r, foreign, &chunkSpec{text: "other chunk", vec: unitAt(FirstVectorDim, 7), model: modelOther})

	q := unitAt(FirstVectorDim, 7)
	hits, err := r.SearchVector(ctx, q, &Filter{EmbeddingModel: "m"}, 10)
	require.NoError(t, err)
	require.Len(t, hits, 5, "every chunk of the model's and of no recorded model; pending and another model's are left out")
	assert.Equal(t, []string{textSecondChunk, textJoyChunk, textLegacyChunk, textChatChunk, textLabChunk}, texts(hits))
	assert.Equal(t, Hit{ConceptID: chat, BundleID: kb.ID, BundleSlug: "kb", Path: "services/chat", Type: typePlaybook, Title: chatName,
		Description: "the bridge", Status: okf.StatusStable, Ord: 1, Heading: chatName, Text: textSecondChunk, Version: 1, Score: 1, EmbeddingModel: "m"}, hits[0])
	assert.InDelta(t, 0.0, hits[3].Score, 1e-6, "orthogonal: a cosine of zero")
	assert.Nil(t, hits[3].StaleAfter)
	assert.Equal(t, "m", hits[0].EmbeddingModel, "a hit names the model that made its vector")
	assert.Empty(t, hits[2].EmbeddingModel, "one made before the model was recorded is ranked, and names no model")

	// The word leg ranks no vector: every chunk is a hit, and each names the
	// model of its vector — none for a chunk without one.
	words, err := r.SearchFTS(ctx, "chunk", &Filter{}, 10)
	require.NoError(t, err)
	models := map[string]string{}
	for _, h := range words {
		models[h.Text] = h.EmbeddingModel
	}
	assert.Equal(t, map[string]string{
		textChatChunk: "m", textSecondChunk: "m", textJoyChunk: "m", textLabChunk: "m", "other chunk": modelOther,
		"pending chunk": "", textLegacyChunk: "",
	}, models)

	hits, err = r.SearchVector(ctx, q, &Filter{BundleID: ops.ID, EmbeddingModel: "m"}, 10)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, Hit{ConceptID: lab, BundleID: ops.ID, BundleSlug: slugOps, Path: "hosts/dev-lab", Type: "", Status: okf.StatusStable,
		Text: textLabChunk, Version: 1, EmbeddingModel: "m"}, hits[0], "the one bundle asked for; its uuid is the concept's own property")
	hits, err = r.SearchVector(ctx, q, &Filter{EmbeddingModel: "m"}, 2)
	require.NoError(t, err)
	assert.Len(t, hits, 2, "the limit is the candidate pool's width")
	hits, err = r.SearchVector(ctx, q, &Filter{EmbeddingModel: "m"}, 0)
	require.NoError(t, err)
	assert.Empty(t, hits)

	for name, bad := range map[string][]float32{"short": {1, 2, 3}} {
		_, err := r.SearchVector(ctx, bad, &Filter{EmbeddingModel: "m"}, 10)
		require.ErrorContains(t, err, "dimensions, want", name)
	}
	nanWide := unitAt(FirstVectorDim, 0)
	nanWide[0] = float32(math.NaN())
	for name, bad := range map[string][]float32{"NaN": nanWide, "zero": make([]float32, FirstVectorDim)} {
		_, err := r.SearchVector(ctx, bad, &Filter{EmbeddingModel: "m"}, 10)
		require.ErrorContains(t, err, "unusable", name)
	}
	_, err = r.SearchVector(ctx, q, &Filter{}, 10)
	assert.ErrorContains(t, err, "needs the model", "a vector search without the model is refused: another model's chunks would be ranked beside it")
}

// Every filter of Filter holds in both modes as a prefilter — the token's
// bundle restriction with and without a bundle named, the type, the tags,
// the current statuses — so an excluded concept never consumes the limit.
func TestSearchFiltersHoldInBothModes(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	ops := seedBundle(t, r, slugOps)
	ssh := seedFull(t, r, kb, &conceptSpec{path: pathConventionsDeploy, typ: typePlaybook})
	port := seedFull(t, r, kb, &conceptSpec{path: pathHostsContaboMain, typ: "Host"})
	stale := seedFull(t, r, kb, &conceptSpec{path: "conventions/old", status: okf.StatusDeprecated})
	far := seedFull(t, r, ops, &conceptSpec{path: pathElsewhere})
	seedChunk(t, r, ssh, &chunkSpec{text: "Прямой SSH запрещён, всё деплоится ansible'ом из репо.", vec: unit(1), model: "m"})
	seedChunk(t, r, port, &chunkSpec{text: "Порт 8115 занят сервисом runet-ip, контейнер backend_runet_ip.", vec: unit(2), model: "m"})
	seedChunk(t, r, stale, &chunkSpec{text: "сервисом и ansible по-старому", vec: unit(3), model: "m"})
	seedChunk(t, r, far, &chunkSpec{text: "сервисом тоже", vec: unit(4), model: "m"})
	tagConcept(t, r, ssh, "prod")
	tagConcept(t, r, port, "dev")
	// The path prefix is a filter inside the traversal: the rows that ask for
	// it name no property the engine reads without an index.
	diagnosed := "Concept.path"
	before := engineQueries(ctx, t, r.client, diagnosed)

	modes := []struct {
		name string
		run  func(f *Filter, limit int) ([]Hit, error)
	}{
		{modeVector, func(f *Filter, limit int) ([]Hit, error) {
			f.EmbeddingModel = "m"
			return r.SearchVector(ctx, unit(2), f, limit)
		}},
		{"words", func(f *Filter, limit int) ([]Hit, error) {
			return r.SearchFTS(ctx, "ansible сервисом", f, limit)
		}},
	}
	for _, tc := range []struct {
		name   string
		filter Filter
		want   []string
	}{
		{"every bundle", Filter{}, []string{pathConventionsDeploy, pathElsewhere, pathHostsContaboMain}},
		{"not current on request", Filter{IncludeNotCurrent: true}, []string{pathConventionsDeploy, "conventions/old", pathElsewhere, pathHostsContaboMain}},
		{"a type", Filter{Type: "Host"}, []string{pathHostsContaboMain}},
		{"a tag", Filter{Tags: []string{"prod"}}, []string{pathConventionsDeploy}},
		{"another tag", Filter{Tags: []string{"dev"}}, []string{pathHostsContaboMain}},
		{"two tags", Filter{Tags: []string{"prod", "dev"}}, []string{pathConventionsDeploy, pathHostsContaboMain}},
		{"the restriction, no bundle named", Filter{BundleIDs: []string{kb.ID}}, []string{pathConventionsDeploy, pathHostsContaboMain}},
		{"the other restricted bundle", Filter{BundleIDs: []string{ops.ID}}, []string{pathElsewhere}},
		{"a bundle inside the restriction", Filter{BundleID: kb.ID, BundleIDs: []string{kb.ID, ops.ID}}, []string{pathConventionsDeploy, pathHostsContaboMain}},
		{"a bundle outside the restriction", Filter{BundleID: kb.ID, BundleIDs: []string{ops.ID}}, nil},
		{"a bundle nobody restricted", Filter{BundleID: ops.ID}, []string{pathElsewhere}},
		{"a path prefix", Filter{PathPrefix: "conventions/"}, []string{pathConventionsDeploy}},
		{"a path prefix with the not-current", Filter{PathPrefix: "conventions/", IncludeNotCurrent: true}, []string{pathConventionsDeploy, "conventions/old"}},
		{"a path prefix that is a folder's own name", Filter{PathPrefix: "hosts"}, []string{pathHostsContaboMain}},
		{"a path prefix inside the restriction", Filter{PathPrefix: "conventions/", BundleIDs: []string{kb.ID, ops.ID}}, []string{pathConventionsDeploy}},
		{"a path prefix nothing is under", Filter{PathPrefix: "facts/"}, nil},
	} {
		for _, mode := range modes {
			hits, err := mode.run(&tc.filter, 50)
			require.NoError(t, err, "%s: %s", mode.name, tc.name)
			assert.Equal(t, tc.want, sortedPaths(hits), "%s: %s", mode.name, tc.name)
			if tc.want != nil {
				narrow, err := mode.run(&tc.filter, 1)
				require.NoError(t, err, "%s: %s", mode.name, tc.name)
				assert.Len(t, narrow, 1, "%s: %s: the limit", mode.name, tc.name)
				assert.Contains(t, tc.want, narrow[0].Path)
			}
		}
	}
	assert.Empty(t, engineAdded(before, engineQueries(ctx, t, r.client, diagnosed)), "the path prefix asked for no scan of Concept.path")
}

// A path prefix that keeps every concept leaves the answer as it was: in both
// modes the top hits, in their order, are the search's own.
func TestAPrefixThatKeepsEveryConceptChangesNoHit(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	const concepts = 12
	for i := range concepts {
		c := seedFull(t, r, kb, &conceptSpec{path: fmt.Sprintf("notes/%02d", i), typ: typeNote})
		// Near the query in proportion to i: no two as far, so the order is the distance's.
		vec := unit(0)
		vec[i+1] = float32(concepts-i) / concepts
		seedChunk(t, r, c, &chunkSpec{text: fmt.Sprintf("строка номер %d", i), vec: vec, model: "m"})
	}
	order := func(hits []Hit) []string {
		out := make([]string, 0, len(hits))
		for _, h := range hits {
			out = append(out, h.Path)
		}
		return out
	}
	modes := []struct {
		name string
		run  func(prefix string, limit int) ([]Hit, error)
	}{
		{modeVector, func(prefix string, limit int) ([]Hit, error) {
			return r.SearchVector(ctx, unit(0), &Filter{EmbeddingModel: "m", PathPrefix: prefix}, limit)
		}},
		{"words", func(prefix string, limit int) ([]Hit, error) {
			return r.SearchFTS(ctx, "строка номер", &Filter{PathPrefix: prefix}, limit)
		}},
	}
	for _, m := range modes {
		for _, limit := range []int{concepts, concepts / 2} {
			plain, err := m.run("", limit)
			require.NoError(t, err, m.name)
			all, err := m.run("notes/", limit)
			require.NoError(t, err, m.name)
			require.Len(t, all, limit, "%s: limit %d", m.name, limit)
			assert.Equal(t, order(plain), order(all), "%s: limit %d: a prefix that keeps every concept", m.name, limit)
		}
		none, err := m.run("facts/", concepts)
		require.NoError(t, err, m.name)
		assert.Empty(t, none, "%s: a prefix nothing is under is an empty answer", m.name)
	}
}
