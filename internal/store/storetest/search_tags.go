package storetest

// The suite of the tags' two ways: store.Filter.TagsAll over the tag list, any
// (the default) and all, on both searches. It runs beside the searches' other
// suites, on the PostgreSQL store. The listing takes no tags, so it has no
// case here.

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// seedTags stores the litter the tags suite reads: in kb one concept with both
// tags, one with the first alone and one with the second alone; in ops one with
// both and one with the second alone, under another directory so every path in
// the store names one concept. Each carries one chunk of the same words, so
// both searches have a ranking to keep.
func seedTags(t *testing.T, r store.Store) (ops *store.Bundle) {
	t.Helper()
	kb := seedBundle(t, r, "kb")
	ops = seedBundle(t, r, slugOps)
	for _, w := range []struct {
		b    *store.Bundle
		path string
		tags []string
	}{
		{kb, "notes/both", []string{"alpha", "beta"}},
		{kb, "notes/alpha", []string{"alpha"}},
		{kb, "notes/beta", []string{"beta"}},
		{ops, "other/both", []string{"alpha", "beta"}},
		{ops, "other/beta", []string{"beta"}},
	} {
		res := seedConcept(t, r, w.b, &concept{path: w.path, typ: typeNote, tags: w.tags,
			content: "строка номер " + w.path, chunks: []store.ChunkInput{{Text: "строка номер " + w.path}}})
		seedVectors(t, r, res, "m", unitAt(0))
	}
	return ops
}

// TagsSuite is the suite of the tags' two ways (store.Filter.TagsAll): what
// any and all keep in both searches, a tag nobody carries, and the token's
// restriction inside both ways.
func TagsSuite(t *testing.T, open Factory) {
	t.Helper()

	t.Run("any keeps one tag's carriers", func(t *testing.T) {
		r := open(t)
		seedTags(t, r)
		for _, m := range datedModes(t, r) {
			hits, err := m.run(&store.Filter{Tags: []string{"alpha"}}, 50)
			require.NoError(t, err, m.name)
			assert.ElementsMatch(t, []string{"notes/alpha", "notes/both", "other/both"}, hitPaths(hits),
				m.name+": the default keeps the carriers of any one tag, in either bundle")
		}
	})

	t.Run("all keeps the concepts that carry every tag", func(t *testing.T) {
		r := open(t)
		seedTags(t, r)
		for _, m := range datedModes(t, r) {
			hits, err := m.run(&store.Filter{Tags: []string{"alpha", "beta"}, TagsAll: true}, 50)
			require.NoError(t, err, m.name)
			assert.ElementsMatch(t, []string{"notes/both", "other/both"}, hitPaths(hits),
				m.name+": all keeps the concepts that name both tags alone")
			one, err := m.run(&store.Filter{Tags: []string{"alpha"}, TagsAll: true}, 50)
			require.NoError(t, err, m.name)
			assert.ElementsMatch(t, []string{"notes/alpha", "notes/both", "other/both"}, hitPaths(one),
				m.name+": every tag of one is that one")
		}
	})

	t.Run("a tag nobody carries keeps nothing", func(t *testing.T) {
		r := open(t)
		seedTags(t, r)
		for _, m := range datedModes(t, r) {
			for _, way := range []struct {
				name string
				f    store.Filter
			}{
				{"any", store.Filter{Tags: []string{"gamma"}}},
				{"all", store.Filter{Tags: []string{"gamma"}, TagsAll: true}},
			} {
				hits, err := m.run(&way.f, 50)
				require.NoError(t, err, m.name)
				assert.Empty(t, hits, "%s, %s: no concept carries it", m.name, way.name)
			}
		}
	})

	t.Run("the token's bundle restriction holds inside the tags' two ways", func(t *testing.T) {
		r := open(t)
		ops := seedTags(t, r)
		for _, m := range datedModes(t, r) {
			all, err := m.run(&store.Filter{BundleIDs: []string{ops.ID}, Tags: []string{"alpha", "beta"}, TagsAll: true}, 50)
			require.NoError(t, err, m.name)
			assert.ElementsMatch(t, []string{"other/both"}, hitPaths(all),
				m.name+": the restricted bundle's carrier of both alone")
			any, err := m.run(&store.Filter{BundleIDs: []string{ops.ID}, Tags: []string{"alpha"}}, 50)
			require.NoError(t, err, m.name)
			assert.ElementsMatch(t, []string{"other/both"}, hitPaths(any),
				m.name+": the restricted bundle's carriers of the one tag alone")
		}
	})
}
