package storetest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// NearestPaths is the suite of the read that answers the paths of a bundle nearest to a path: a mistyped one
// answers its source first with a score, a path unlike any answers none, and another bundle is never read.
func NearestPaths(t *testing.T, newStore Factory) {
	t.Helper()

	seed := func(t *testing.T, r store.Store, slug string) *store.Bundle {
		t.Helper()
		b := seedBundle(t, r, slug)
		seedConcept(t, r, b, &concept{path: "deploy/rollout"})
		seedConcept(t, r, b, &concept{path: "deploy/rollback"})
		seedConcept(t, r, b, &concept{path: "billing/invoice"})
		return b
	}
	paths := func(near []store.NearPath) []string {
		out := make([]string, 0, len(near))
		for i := range near {
			out = append(out, near[i].Path)
		}
		return out
	}

	t.Run("a mistyped path answers its source first, with a score", func(t *testing.T) {
		r := newStore(t)
		b := seed(t, r, "kb")
		near, err := r.NearestPaths(t.Context(), b.ID, "deploy/rollout", 3)
		require.NoError(t, err)
		require.NotEmpty(t, near, "the path asked is one of the bundle's")
		assert.Equal(t, "deploy/rollout", near[0].Path)
		assert.Equal(t, float32(1), near[0].Score, "a path is as near itself as a path can be")
		for i := range near {
			assert.GreaterOrEqual(t, near[i].Score, float32(0.5), "nothing under the floor is answered")
		}
		for i := 1; i < len(near); i++ {
			if near[i].Score == near[i-1].Score {
				assert.Less(t, near[i-1].Path, near[i].Path, "one score, the path's order")
				continue
			}
			assert.Greater(t, near[i-1].Score, near[i].Score, "most similar first")
		}
	})

	t.Run("a path unlike any answers none", func(t *testing.T) {
		r := newStore(t)
		b := seed(t, r, "kb")
		for _, asked := range []string{"", "zzzzzzzzzzz/wwwwwwwwww", "x"} {
			near, err := r.NearestPaths(t.Context(), b.ID, asked, 3)
			require.NoError(t, err)
			assert.Empty(t, near, "asked %q", asked)
		}
		near, err := r.NearestPaths(t.Context(), b.ID, "deploy/rollout", 0)
		require.NoError(t, err)
		assert.Empty(t, near, "a page of nothing asks for nothing")
	})

	t.Run("a path of another bundle is never answered", func(t *testing.T) {
		r := newStore(t)
		seed(t, r, "kb")
		other := seed(t, r, "other")
		near, err := r.NearestPaths(t.Context(), other.ID, "deploy/rollout", 10)
		require.NoError(t, err)
		assert.Equal(t, []string{"deploy/rollout", "deploy/rollback"}, paths(near), "the other bundle's paths answer inside its own bundle")
		near, err = r.NearestPaths(t.Context(), "id-nobody", "deploy/rollout", 10)
		require.NoError(t, err)
		assert.Empty(t, near, "a bundle that is nobody's answers nothing")
	})

	t.Run("every concept is a candidate, a deprecated one and a Task among them", func(t *testing.T) {
		r := newStore(t)
		b := seedBundle(t, r, "kb")
		seedConcept(t, r, b, &concept{path: "run/releese", status: "deprecated"})
		seedConcept(t, r, b, &concept{path: "run/reelease", typ: "Task"})
		near, err := r.NearestPaths(t.Context(), b.ID, "run/release", 10)
		require.NoError(t, err)
		assert.Equal(t, []string{"run/reelease", "run/releese"}, paths(near))
	})

	t.Run("n bounds the answer", func(t *testing.T) {
		r := newStore(t)
		b := seed(t, r, "kb")
		near, err := r.NearestPaths(t.Context(), b.ID, "deploy/rollout", 1)
		require.NoError(t, err)
		assert.Equal(t, []string{"deploy/rollout"}, paths(near))
	})
}
