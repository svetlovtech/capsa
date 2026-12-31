package storetest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// NearestPrefixes is the suite of the read that answers the folders of a bundle nearest to a prefix: a mistyped
// one answers the folder it meant with the concepts under it, a prefix a path starts with answers none, and
// another bundle is never read.
func NearestPrefixes(t *testing.T, newStore factory) {
	t.Helper()

	seed := func(t *testing.T, r store.Store, slug string) *store.Bundle {
		t.Helper()
		b := seedBundle(t, r, slug)
		seedConcept(t, r, b, &concept{path: "facts/deploy/rollout"})
		seedConcept(t, r, b, &concept{path: "facts/deploy/rollback"})
		seedConcept(t, r, b, &concept{path: "facts/billing/invoice"})
		return b
	}

	t.Run("a mistyped prefix answers its folders, each with the concepts under it", func(t *testing.T) {
		r := newStore(t)
		b := seed(t, r, "kb")
		near, err := r.NearestPrefixes(t.Context(), b.ID, "facts/deplo/", 3)
		require.NoError(t, err)
		require.NotEmpty(t, near)
		assert.Equal(t, "facts/deploy/", near[0].Prefix, "the folder meant, before any folder above it")
		assert.Equal(t, 2, near[0].Count)
		counts := map[string]int{"facts/": 3, "facts/deploy/": 2, "facts/billing/": 1}
		for _, p := range near {
			assert.Equal(t, counts[p.Prefix], p.Count, "the concepts under %s", p.Prefix)
		}
		near, err = r.NearestPrefixes(t.Context(), b.ID, "fcts/biling/", 3)
		require.NoError(t, err)
		require.NotEmpty(t, near)
		assert.Equal(t, "facts/billing/", near[0].Prefix)
		assert.Equal(t, 1, near[0].Count)
	})

	t.Run("a prefix a path starts with answers none", func(t *testing.T) {
		r := newStore(t)
		b := seed(t, r, "kb")
		for _, asked := range []string{"facts/", "facts/deploy/", "facts/deploy/rollout"} {
			near, err := r.NearestPrefixes(t.Context(), b.ID, asked, 3)
			require.NoError(t, err)
			assert.Empty(t, near, "asked %q", asked)
		}
	})

	t.Run("a prefix unlike any answers none", func(t *testing.T) {
		r := newStore(t)
		b := seed(t, r, "kb")
		for _, asked := range []string{"", "zzzzzzzzzzz/wwwwwwwwww", "x"} {
			near, err := r.NearestPrefixes(t.Context(), b.ID, asked, 3)
			require.NoError(t, err)
			assert.Empty(t, near, "asked %q", asked)
		}
		near, err := r.NearestPrefixes(t.Context(), b.ID, "facts/deplo/", 0)
		require.NoError(t, err)
		assert.Empty(t, near, "a page of nothing asks for nothing")
	})

	t.Run("a folder of another bundle is never answered", func(t *testing.T) {
		r := newStore(t)
		seed(t, r, "kb")
		other := seedBundle(t, r, "other")
		seedConcept(t, r, other, &concept{path: "facts/deploy/rollout"})
		near, err := r.NearestPrefixes(t.Context(), other.ID, "facts/deplo/", 10)
		require.NoError(t, err)
		require.NotEmpty(t, near)
		assert.Equal(t, "facts/deploy/", near[0].Prefix, "the other bundle's folder answers inside its own bundle")
		assert.Equal(t, 1, near[0].Count)
		near, err = r.NearestPrefixes(t.Context(), "id-nobody", "facts/deplo/", 10)
		require.NoError(t, err)
		assert.Empty(t, near, "a bundle that is nobody's answers nothing")
	})

	t.Run("every concept is counted, a deprecated one and a Task among them", func(t *testing.T) {
		r := newStore(t)
		b := seedBundle(t, r, "kb")
		seedConcept(t, r, b, &concept{path: "run/release", status: "deprecated"})
		seedConcept(t, r, b, &concept{path: "run/rollback", typ: "Task"})
		near, err := r.NearestPrefixes(t.Context(), b.ID, "runn/", 10)
		require.NoError(t, err)
		require.Len(t, near, 1)
		assert.Equal(t, "run/", near[0].Prefix)
		assert.Equal(t, 2, near[0].Count)
	})

	t.Run("n bounds the answer", func(t *testing.T) {
		r := newStore(t)
		b := seed(t, r, "kb")
		near, err := r.NearestPrefixes(t.Context(), b.ID, "facts/deplo/", 10)
		require.NoError(t, err)
		require.Greater(t, len(near), 1, "the root and the folder are both near")
		near, err = r.NearestPrefixes(t.Context(), b.ID, "facts/deplo/", 1)
		require.NoError(t, err)
		assert.Len(t, near, 1)
	})
}
