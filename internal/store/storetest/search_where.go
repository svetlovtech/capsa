package storetest

// The suite of the frontmatter filter: store.Filter.Where, every key a scalar's
// text, on both searches and on the listing. A concept's frontmatter is kept in
// its data as one JSON text, and the filter reads it there — as a write stores
// it — and never the row's own keys. It runs beside the searches' other suites,
// on the PostgreSQL store.

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// seedWhere stores the litter the where suite reads, each concept with one chunk
// made by "m" so both searches have a ranking to keep, and each as a write
// stores it: runbook and elsewhere in kb (the latter owned by bob), ops' runbook
// in ops, a concept whose tags are a list — and bare, whose title is in the
// row's data alone: it has no frontmatter.
func seedWhere(t *testing.T, r store.Store) (ops *store.Bundle) {
	t.Helper()
	kb := seedBundle(t, r, "kb")
	ops = seedBundle(t, r, slugOps)
	for _, w := range []struct {
		b          *store.Bundle
		name, user string
		tags       []string
	}{
		{kb, "Runbook", "", nil}, {kb, "Elsewhere", "bob", nil}, {ops, "Runbook", "", nil}, {kb, "Tagged", "", []string{"alpha"}},
	} {
		fm := map[string]any{"type": typeNote, "title": w.name}
		if w.user != "" {
			fm["owner"] = w.user
		}
		if w.tags != nil {
			fm["tags"] = w.tags
		}
		res := seedConcept(t, r, w.b, &concept{path: "notes/one-" + w.name, typ: typeNote, title: w.name, frontmatter: fm,
			content: "строка номер notes " + w.name, chunks: []store.ChunkInput{{Text: "строка номер notes " + w.name}}})
		seedVectors(t, r, res, "m", unitAt(0))
	}
	bare := seedConcept(t, r, kb, &concept{path: "notes/one-bare", typ: typeNote, title: "Runbook",
		content: "строка номер notes bare", chunks: []store.ChunkInput{{Text: "строка номер notes bare"}}})
	seedVectors(t, r, bare, "m", unitAt(0))
	return ops
}

// whereOf is a filter of one where key.
func whereOf(key, value string) *store.Filter {
	return &store.Filter{Where: map[string]string{key: value}}
}

// WhereSuite is the suite of the frontmatter filter (store.Filter.Where): what
// it keeps in both searches and in the listing when a write stored it, a value
// that is not a scalar, a concept without a frontmatter, and the token's
// restriction inside it.
func WhereSuite(t *testing.T, open Factory) {
	t.Helper()

	t.Run("a where reads the frontmatter as a write stores it", func(t *testing.T) {
		r := open(t)
		seedWhere(t, r)
		for _, m := range datedModes(t, r) {
			hits, err := m.run(whereOf("title", "Runbook"), 50)
			require.NoError(t, err, m.name)
			require.Len(t, hits, 2, "%s: the two runbooks that carry a frontmatter, one a bundle", m.name)
			for i := range hits {
				assert.Equal(t, "Runbook", hits[i].Title, "%s: the where's text alone", m.name)
			}
			// A free key of the frontmatter: its carrier alone.
			hits, err = m.run(whereOf("owner", "bob"), 50)
			require.NoError(t, err, m.name)
			assert.Equal(t, []string{"notes/one-Elsewhere"}, hitPaths(hits), "%s: a key the row's data does not have", m.name)
			for _, key := range []string{"title", "path"} {
				hits, err = m.run(whereOf(key, "runbook"), 50)
				require.NoError(t, err, m.name)
				assert.Empty(t, hits, "%s: %s is compared as text, and as the frontmatter's key alone", m.name, key)
			}
		}
		rows, err := r.ListConceptsPage(t.Context(), "kb", "", "", map[string]string{"title": "Runbook"}, 0, false)
		require.NoError(t, err)
		require.Len(t, rows, 1, "the listing keeps the frontmatter's runbook: the concept whose title is in the row's data alone is kept by no key")
		assert.Equal(t, "Runbook", rows[0].Title, "the listing keeps the where's text alone")
	})

	t.Run("a value that is not a scalar never equals, its JSON text included", func(t *testing.T) {
		r := open(t)
		seedWhere(t, r)
		for _, m := range datedModes(t, r) {
			for _, value := range []string{"alpha", `["alpha"]`} {
				hits, err := m.run(whereOf("tags", value), 50)
				require.NoError(t, err, m.name)
				assert.Empty(t, hits, "%s: tags is a list in the frontmatter, and %q is not a scalar's text", m.name, value)
			}
		}
		for _, value := range []string{"alpha", `["alpha"]`} {
			rows, err := r.ListConceptsPage(t.Context(), "kb", "", "", map[string]string{"tags": value}, 0, false)
			require.NoError(t, err)
			assert.Empty(t, rows, "the listing answers the where the searches do: %q", value)
		}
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
		ops := seedWhere(t, r)
		for _, m := range datedModes(t, r) {
			restricted := &store.Filter{BundleIDs: []string{ops.ID}, Where: map[string]string{"title": "Runbook"}}
			hits, err := m.run(restricted, 50)
			require.NoError(t, err, m.name)
			require.Len(t, hits, 1, "%s: the restricted bundle's runbook alone", m.name)
			assert.Equal(t, slugOps, hits[0].BundleSlug, "%s: no hit of another bundle", m.name)
			// A key the allowed bundle's concepts do not carry: nothing, and no hit of the bundle next door.
			hits, err = m.run(&store.Filter{BundleIDs: []string{ops.ID}, Where: map[string]string{"owner": "bob"}}, 50)
			require.NoError(t, err, m.name)
			assert.Empty(t, hits, "%s: the where narrows inside the restriction, never out of it", m.name)
		}
		rows, err := r.ListConceptsPage(t.Context(), slugOps, "", "", map[string]string{"title": "Runbook"}, 0, false)
		require.NoError(t, err)
		require.Len(t, rows, 1, "the listing keeps the bundle's own runbook")
		assert.Equal(t, "Runbook", rows[0].Title, "the listing keeps the where's text alone")
	})
}
