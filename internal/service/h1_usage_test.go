package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The listing of the bundles is one request whatever the bundles (step
// H1l). It was 1 + 2N: the store's page of every bundle and, a bundle, a
// page of its concepts' ids; then, a bundle again, the count of its pending
// chunks. The admin API's bundles, `memory_whoami` and Stats read it — Stats
// at every call.
func TestListBundlesSendsOneRequest(t *testing.T) {
	svc, tr := newNameService(t)
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	for _, slug := range []string{"kb", fixtureOps, "team"} {
		_, _, err := svc.PutConcept(t.Context(), writer, slug, "notes/one", "---\ntype: Service\ntitle: one\n---\n# one\n\nThe body.\n")
		require.NoError(t, err)
	}
	for range 2 {
		tr.take()
		list, err := svc.ListBundles(t.Context())
		require.NoError(t, err)
		after := tr.take()
		require.Len(t, after, 1, "one request, whatever the bundles:%s", lines(after))
		assert.Equal(t, "list_bundles", after[0])
		require.Len(t, list, 3)
		for i := range list {
			assert.Equal(t, int64(1), list[i].Concepts, list[i].Slug)
			pending, err := svc.repo.CountPendingChunks(t.Context(), list[i].ID, svc.chunkIdentity())
			require.NoError(t, err)
			assert.Equal(t, pending, list[i].Pending, "%s: the listing's pending count is the status's", list[i].Slug)
			assert.Positive(t, list[i].Pending, "no provider: every chunk waits for its vector")
		}
	}
}
