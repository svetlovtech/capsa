package store

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/testdb"
)

// The row counts a bundle's queue off the label, in the listing's one
// request (step U1j): the waiting episodes of each bundle, none where no
// note waits, and one fewer once a note is marked — the count is the one of
// the bundle's own queue, and the rows add up to the installation's.
func TestListBundlesCountsTheWaitingEpisodes(t *testing.T) {
	ctx := t.Context()
	r, wire := wiredRepo(t, testdb.New(t))
	kb := seedBundle(t, r, "kb")
	other := seedBundle(t, r, slugOther)
	seedBundle(t, r, "empty")
	var first int64
	for i, b := range []*Bundle{kb, kb, other} {
		id, err := r.InsertEpisode(ctx, b.ID, fmt.Sprintf("note %d", i), "seeder", nil)
		require.NoError(t, err)
		if i == 0 {
			first = id
		}
	}
	waiting := func(b BundleWithCount) int64 { return b.Waiting }

	wire.take()
	list, err := r.ListBundles(ctx, "m")
	require.NoError(t, err)
	seen := wire.take()
	assert.Len(t, seen, 1, "one request, whatever the bundles: %v", wireNames(seen))
	require.Len(t, list, 3)
	assert.Equal(t, []int64{0, 2, 1}, wireOf(list, waiting), "by slug: empty, kb, other")
	n, err := r.CountWaitingEpisodes(ctx)
	require.NoError(t, err)
	assert.Equal(t, 3, n, "the rows add up to the installation's queue")
	count, _, err := r.CountEpisodeQueue(ctx, kb.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(count), rowOf(t, list).Waiting, "the listing's count is the queue's own")

	marked, already, err := r.MarkEpisodesConsolidated(ctx, kb.ID, []int64{first}, "noop", nil, "", &AuditRow{Actor: "seeder", Action: actionEpisodeConsolidate})
	require.NoError(t, err)
	assert.Equal(t, []int64{first}, marked)
	assert.Empty(t, already)
	list, err = r.ListBundles(ctx, "m")
	require.NoError(t, err)
	assert.Equal(t, []int64{0, 1, 1}, wireOf(list, waiting), "a marked note leaves the count")
}

// kb2 is the listing's row of the bundle kb.
func rowOf(t *testing.T, list []BundleWithCount) BundleWithCount {
	t.Helper()
	for i := range list {
		if list[i].Slug == "kb" {
			return list[i]
		}
	}
	t.Fatal("kb is not in the listing")
	return BundleWithCount{}
}
