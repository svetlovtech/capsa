package store

import (
	"errors"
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
// embedded waiting episodes, the read behind the stale page costs the
// page's, not the walk's. The walk read every embedded waiting episode of
// the scope, two properties a row, on every page while the fresh page was
// short — the marker the indexed page asks by was never written. Now a
// chunk page writes it at the adoption: the model the store was last
// indexed with, and the page is asked through the equality index on
// `embedding_model`. The two reads are timed like for like, each in the
// listing's own shape; the listing itself is logged and not asserted — its
// time is its vectors', 64 of the stored width decoded a page, whichever
// read found them. The samples are the minimum of fifteen, as in
// TestThePendingPageIsASeekAtDepth: the quietest of them says what a call
// costs. The diagnostics are logged: the walk names nothing there, so
// nothing there tells the page from the walk; the page's own filter stands
// under an index.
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

	// The embedded waiting episodes of the bundle, as the listing scopes
	// them: with a model, the page through the index; without, the walk.
	embedded := func(model string) *Page {
		p := NewPage(helixdb.LabelEpisode).
			Where(helix.SourceEq(chunkPendingProp, true)).Where(helix.SourceEq("embedded", true)).
			Where(helix.SourceEq("bundle_id", b.ID))
		if model != "" {
			p = p.Where(helix.SourceEq("embedding_model", model))
		}
		return p.After(auditSeqProp, 0).Asc(auditSeqProp)
	}
	const samples = 15
	indexed, walk, listing := time.Duration(math.MaxInt64), time.Duration(math.MaxInt64), time.Duration(math.MaxInt64)
	for range samples {
		for _, at := range []struct {
			took *time.Duration
			call func() error
		}{
			{&indexed, func() error {
				rows, err := r.Rows(ctx, embedded("m").Limit(h1Page).Props(auditSeqProp))
				return errors.Join(err, rowErr(rows))
			}},
			{&walk, func() error {
				rows, err := r.Rows(ctx, embedded("").Props(auditSeqProp, "embedding_model"))
				return errors.Join(err, rowErr(rows))
			}},
			{&listing, func() error {
				got, err := r.ListUnembeddedEpisodes(ctx, b.ID, "m2", h1Page)
				if err != nil {
					return err
				}
				if len(got) != h1Page {
					return fmt.Errorf("%d stale episodes in a page of %d", len(got), h1Page)
				}
				return nil
			}},
		} {
			t0 := time.Now()
			require.NoError(t, at.call())
			if d := time.Since(t0); d < *at.took {
				*at.took = d
			}
		}
	}
	t.Logf("2,000 embedded waiting episodes: the stale page's read through the index in %s, the walk's read in %s; the listing after a switch in %s (the minimum of %d samples each)", indexed, walk, listing, samples)
	assert.Less(t, indexed, walk, "the read behind a stale page costs the page's, not the walk's")

	checks, err := r.client.Diagnostics(ctx)
	require.NoError(t, err)
	for _, check := range checks {
		if check.Category == categoryQueries {
			t.Logf("diagnostics %s [%s]: %s", check.ID, check.Status, check.Detail)
			assert.NotContains(t, check.Detail, "Episode.embedding_model", "%s: the page's filter stands under an index", check.ID)
		}
	}
}
