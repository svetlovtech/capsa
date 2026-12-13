package service

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
)

// A concept once, in the answer's order, and the first store.QueryLogHits
// hits alone: a concept twice among the answer's chunks is kept once.
func TestHitKeysKeepAConceptOnceInTheAnswersOrder(t *testing.T) {
	hits := []store.Hit{
		{ConceptID: 1, BundleSlug: "kb", Path: "deploy"},
		{ConceptID: 2, BundleSlug: "kb", Path: "rollback"},
		{ConceptID: 1, BundleSlug: "kb", Path: "deploy"},
		{ConceptID: 3, BundleSlug: "other", Path: "monitoring"},
	}
	assert.Equal(t, []string{"kb/deploy", "kb/rollback", "other/monitoring"}, hitKeys(hits))

	nine := make([]store.Hit, 9)
	for i := range nine {
		nine[i] = store.Hit{ConceptID: int64(i + 1), BundleSlug: "kb", Path: fmt.Sprintf("notes/%d", i)}
	}
	keys := hitKeys(nine)
	require.Len(t, keys, store.QueryLogHits, "nine hits keep eight")
	assert.Equal(t, "kb/notes/7", keys[store.QueryLogHits-1], "the first eight, in their order")
	assert.Empty(t, hitKeys(nil))
}

// A logged search keeps the concepts it answered: its row carries the keys of its answer's first
// hits in the answer's order and no more than eight; a limited answer keeps the limited hits alone; an
// empty answer makes no hits at all. The row names who asked, and the bundle when one was searched.
func TestALoggedSearchKeepsTheConceptsItFound(t *testing.T) {
	svc := quietService(t, embedtest.NewFake(store.VectorDim), Config{})
	seedMany(t, svc, 12)
	reader := token(t, svc, store.ScopeRead)
	ctx := t.Context()

	res, err := svc.Search(ctx, reader, &Query{Text: "деплой ansible", Bundle: "kb", Limit: 10})
	require.NoError(t, err)
	require.Len(t, res.Hits, 10)
	limited, err := svc.Search(ctx, reader, &Query{Text: "деплой ansible", Bundle: "kb", Limit: 3})
	require.NoError(t, err)
	require.Len(t, limited.Hits, 3)
	everyone, err := svc.Search(ctx, reader, &Query{Text: "деплой ansible", Limit: 2})
	require.NoError(t, err)
	require.Len(t, everyone.Hits, 2)
	empty, err := svc.Search(ctx, reader, &Query{Text: "zzzqqq", Bundle: "kb", Mode: ModeWord})
	require.NoError(t, err)
	require.Empty(t, empty.Hits)

	queries, err := svc.RecentQueries(ctx, 10)
	require.NoError(t, err)
	require.Len(t, queries, 4, "newest first")
	assert.Nil(t, queries[0].Hits, "an empty answer keeps none")
	assert.Equal(t, answerKeys(everyone.Hits), queries[1].Hits, "a search of every bundle names none")
	assert.Empty(t, queries[1].Bundle)
	assert.Equal(t, answerKeys(limited.Hits), queries[2].Hits, "the limited answer's hits alone")
	assert.Len(t, queries[2].Hits, 3)
	require.Len(t, queries[3].Hits, store.QueryLogHits, "ten hits keep eight")
	assert.Equal(t, answerKeys(res.Hits[:store.QueryLogHits]), queries[3].Hits, "in the answer's order")
	for i := range queries {
		assert.Equal(t, reader.ID, queries[i].TokenID, "who asked")
		assert.Equal(t, 10, queries[3].Results, "the count is the answer's, not the keys'")
	}
	assert.NotEmpty(t, queries[3].Bundle, "the bundle searched")
	one, err := svc.QueryByID(ctx, queries[3].ID)
	require.NoError(t, err)
	assert.Equal(t, queries[3].Hits, one.Hits)
	assert.Equal(t, queries[3].TokenID, one.TokenID)
}

// answerKeys are the hits' keys as the answer gives them, a concept once.
func answerKeys(hits []Hit) []string {
	seen := make(map[string]struct{}, len(hits))
	out := make([]string, 0, len(hits))
	for i := range hits {
		key := hits[i].Bundle + "/" + hits[i].Path
		if _, twice := seen[key]; twice {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, key)
	}
	return out
}
