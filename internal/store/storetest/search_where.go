package storetest

// The suite of the frontmatter filter: store.Filter.Where, every key a scalar's
// text, on both searches and on the listing. It runs beside the searches' other
// suites, on the PostgreSQL store.

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// seedWhere stores the litter the where suite reads: two concepts in kb whose
// titles differ and one in ops whose title is the first's, each with one chunk
// made by "m", so both searches have a ranking to keep.
func seedWhere(t *testing.T, r store.Store) (kb, ops *store.Bundle) {
	t.Helper()
	kb = seedBundle(t, r, "kb")
	ops = seedBundle(t, r, slugOps)
	for _, w := range []struct {
		b     *store.Bundle
		title string
	}{
		{kb, "Runbook"}, {kb, "Elsewhere"}, {ops, "Runbook"},
	} {
		c := &concept{path: "notes/one-" + w.title, typ: typeNote, title: w.title,
			content: "строка номер notes " + w.title, chunks: []store.ChunkInput{{Text: "строка номер notes " + w.title}}}
		res := seedConcept(t, r, w.b, c)
		seedVectors(t, r, res, "m", unitAt(0))
	}
	return kb, ops
}

// WhereSuite is the suite of the frontmatter filter (store.Filter.Where): what it keeps in both
// searches and in the listing, a key whose stored value is not a scalar, and the token's restriction
// inside it.
func WhereSuite(t *testing.T, open Factory) {
	t.Helper()

	t.Run("a where keeps its scalars alone", func(t *testing.T) {
		r := open(t)
		seedWhere(t, r)
		for _, m := range datedModes(t, r) {
			hits, err := m.run(&store.Filter{Where: map[string]string{"title": "Runbook"}}, 50)
			require.NoError(t, err, m.name)
			require.Len(t, hits, 2, "%s: the two runbooks, one a bundle", m.name)
			for _, h := range hits {
				assert.Equal(t, "Runbook", h.Title, "%s: the where's text alone", m.name)
			}
			none, err := m.run(&store.Filter{Where: map[string]string{"title": "runbook", "path": "notes"}}, 50)
			require.NoError(t, err, m.name)
			assert.Empty(t, none, "%s: the text is matched as written, and no key but a stored one", m.name)
		}
	})

	t.Run("a key whose stored value is not a scalar never matches", func(t *testing.T) {
		r := open(t)
		seedWhere(t, r)
		for _, m := range datedModes(t, r) {
			hits, err := m.run(&store.Filter{Where: map[string]string{"tags": "alpha"}}, 50)
			require.NoError(t, err, m.name)
			assert.Empty(t, hits, "%s: tags is an array, no text equals it", m.name)
		}
		rows, err := r.ListConceptsPage(t.Context(), "kb", "", "", map[string]string{"tags": "alpha"}, 0, false)
		require.NoError(t, err)
		assert.Empty(t, rows, "the listing answers the where the searches do")
	})

	t.Run("an empty where is no filter", func(t *testing.T) {
		r := open(t)
		seedWhere(t, r)
		for _, m := range datedModes(t, r) {
			plain, err := m.run(&store.Filter{}, 50)
			require.NoError(t, err, m.name)
			empty, err := m.run(&store.Filter{Where: map[string]string{}}, 50)
			require.NoError(t, err, m.name)
			assert.Equal(t, hitPaths(plain), hitPaths(empty), "%s: an empty map changes no hit", m.name)
		}
	})

	t.Run("the token's bundle restriction holds inside a where", func(t *testing.T) {
		r := open(t)
		_, ops := seedWhere(t, r)
		restricted := &store.Filter{BundleIDs: []string{ops.ID}, Where: map[string]string{"title": "Runbook"}}
		for _, m := range datedModes(t, r) {
			hits, err := m.run(restricted, 50)
			require.NoError(t, err, m.name)
			require.Len(t, hits, 1, "%s: the restricted bundle's runbook alone", m.name)
			assert.Equal(t, slugOps, hits[0].BundleSlug, "%s: no hit of another bundle", m.name)
		}
		rows, err := r.ListConceptsPage(t.Context(), "kb", "", "", map[string]string{"title": "Runbook"}, 0, false)
		require.NoError(t, err)
		require.Len(t, rows, 1, "the listing keeps the bundle's own runbook")
		assert.Equal(t, "Runbook", rows[0].Title, "the listing keeps the where's text alone")
	})
}
