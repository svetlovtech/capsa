package store

import (
	"fmt"
	"math"
	"testing"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// The live bound of the queue's step H1k: after a switch, over 2,000
// embedded waiting episodes, the stale page costs less than the walk over
// the queue that answered it before. The walk read every embedded waiting
// episode of the scope, two properties a row, on every page while the fresh
// page was short — the marker the indexed page asks by was never written.
// Now a chunk page writes it at the adoption: the model the store was last
// indexed with. The samples are the minimum of fifteen, as in
// TestThePendingPageIsASeekAtDepth: the quietest of them says what a call
// costs. The diagnostics are logged: the walk names nothing there, so the
// time is what tells the page from the walk; the page's own filter,
// `embedding_model`, stands under an index.
func TestStaleEpisodesComeBackThroughTheIndex(t *testing.T) {
	const p = 2000
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "h1-stale")
	ids := make([]int64, 0, p)
	for i := range p {
		ids = append(ids, insertEpisode(t, r, b.ID, fmt.Sprintf("note %d", i)))
	}
	for len(ids) > 0 {
		n := min(len(ids), episodeVectorChunk)
		require.NoError(t, r.SetEpisodeEmbeddings(ctx, ids[:n], "m", unitsOf(n)))
		ids = ids[n:]
	}
	queued, err := r.ListEpisodeQueue(ctx, b.ID, 0, p)
	require.NoError(t, err)
	all := idsOf(queued)
	require.Len(t, all, p)

	// The installation adopted m before the switch: a chunk page with it
	// writes the marker of the adoption. The switch: the stale page is the
	// first one, in id order, each still carrying the vector of m.
	_, err = r.ListPendingChunksAfter(ctx, 1, "m", ChunkKey{})
	require.NoError(t, err)
	first, err := r.ListUnembeddedEpisodes(ctx, b.ID, "m2", h1Page)
	require.NoError(t, err)
	require.Equal(t, all[:h1Page], idsOf(first), "the first stale page, in id order")
	for i := range first {
		require.Equal(t, "m", first[i].Model)
	}

	const samples = 15
	page, walk := time.Duration(math.MaxInt64), time.Duration(math.MaxInt64)
	for range samples {
		for _, at := range []struct {
			took *time.Duration
			call func() error
		}{
			{&page, func() error {
				got, err := r.ListUnembeddedEpisodes(ctx, b.ID, "m2", h1Page)
				if err != nil {
					return err
				}
				if len(got) != h1Page {
					return fmt.Errorf("%d stale episodes in a page of %d", len(got), h1Page)
				}
				return nil
			}},
			{&walk, func() error {
				rows, err := r.Rows(ctx, NewPage(helixdb.LabelEpisode).Eq("bundle_id", b.ID).
					Where(helix.SourceEq("pending", true)).Where(helix.SourceEq("embedded", true)).
					After("seq", 0).Asc("seq").Props("seq", "embedding_model"))
				if err != nil {
					return err
				}
				return rowErr(rows)
			}},
		} {
			t0 := time.Now()
			require.NoError(t, at.call())
			if d := time.Since(t0); d < *at.took {
				*at.took = d
			}
		}
	}
	t.Logf("2,000 embedded waiting episodes, a page of %d after a switch in %s, the walk over them in %s (the minimum of %d samples each)", h1Page, page, walk, samples)
	assert.Less(t, page, walk, "the page after a switch costs less than the walk over the queue it replaced")

	checks, err := r.client.Diagnostics(ctx)
	require.NoError(t, err)
	for _, check := range checks {
		if check.Category == "queries" {
			t.Logf("diagnostics %s [%s]: %s", check.ID, check.Status, check.Detail)
			assert.NotContains(t, check.Detail, "Episode.embedding_model", "%s: the page's filter stands under an index", check.ID)
		}
	}
}
