package store

import (
	"cmp"
	"context"
	"slices"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// EpisodesByID returns the waiting episodes of the bundle among the ids,
// in id order, each with its text and its backlog vector. An id that is not
// an episode of the bundle, or one that waits no longer, is left out: which
// ids are the bundle's is EpisodeIDsOfBundle's to say.
func (r *Repo) EpisodesByID(ctx context.Context, bundleID string, ids []int64) ([]QueueEpisode, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := r.Rows(ctx, NewPage(helixdb.LabelEpisode).Eq("bundle_id", bundleID).
		InInts("seq", ids).Where(helix.SourceEq("pending", true)).Props(episodeColumns...))
	if err != nil {
		return nil, opErr("episodes by id", err)
	}
	out, err := queueEpisodes(rows, bundleID, "episodes by id")
	if err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b QueueEpisode) int { return cmp.Compare(a.ID, b.ID) })
	return out, nil
}
