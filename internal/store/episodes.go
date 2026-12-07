package store

// Episodes: the consolidation queue and the provenance of a write
// (journal 016). memory_remember appends an episode; from here an agent
// consolidates — the queue is listed with each episode's backlog vector, a
// write cites the episodes it was written from (CITES, written by the
// concept's own write: WriteOptions.DerivedFrom), and a mark takes the
// episode out of the queue. Nothing here is sealed: the vector is a function
// of the text, the outcome is an enum word, and the edges hold ids.
//
// An episode's id is its `seq`: the episode counter's value, taken inside
// the request that wrote it — commit-ordered, without a gap, from 1 (doc.go,
// rule 4). In the graph it is an f64; here an int64. Every page and every
// lookup of the family filters on `bundle_id` (the uuid the service hands)
// and on `pending`, both under equality indexes; the queue's order is the
// range index on `seq`.

import (
	"context"
	"fmt"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

const (
	// episodeVectorChunk is how many backlog vectors one request stores: the
	// planner's budget is about 1,435 steps, and an episode costs about ten.
	episodeVectorChunk = 64
	// episodeSearchCap is the widest vector search the engine answers within
	// a filtered set. The prefilter is exact while a bundle's waiting vectors
	// are about 6,144 at 1024 dimensions (24 MiB of them) — documented, not
	// promised: beyond that the search is approximate.
	episodeSearchCap = 800
	// markAttempts is how often a mark whose lane refused — an id stopped
	// waiting between its read and its write — is read and sent again.
	markAttempts = 5
)

// episodeColumns are what a row of the queue carries.
var episodeColumns = []string{"seq", propContent, "actor", "happened_at", "embedding", "embedding_model"}

// InsertEpisode stores a raw memory and, when audit is given, records its
// row in the same request. The episode takes its id from the episode
// counter, grown inside the request; its node hangs under the bundle
// (HAS_EPISODE). An unknown bundle is ErrNotFound and nothing is written —
// not even the counter.
func (r *Repo) InsertEpisode(ctx context.Context, bundleID, content, actor string, audit *AuditRow) (int64, error) {
	slug, err := r.bundleSlug(ctx, bundleID)
	if err != nil {
		return 0, fmt.Errorf("insert episode: %w", err)
	}
	w := newWrite("insert_episode")
	w.Lookup("b", helixdb.LabelBundle, "id", w.Str("_id", bundleID))
	counter, fresh := episodeCounter(w, "b")
	props := helix.Props{
		helix.Prop("bundle", w.Str("_bundle", slug)), helix.Prop("bundle_id", w.Str("_bundle_id", bundleID)),
		helix.Prop(propContent, w.Str("_content", content)), helix.Prop("actor", w.Str("_actor", actor)),
		helix.Prop("happened_at", helix.ExprTimestamp()),
		helix.Prop("seq", helix.ExprInput(helix.ExprProp("value"))), // the counter's, read on its own node
		helix.Prop("pending", helix.ExprVal(true)), helix.Prop("embedded", helix.ExprVal(false)),
	}
	// The node is created from the counter's node: the one just bumped, or
	// the one the first episode made.
	w.When("e1", "ecb", helix.G().N(helix.NodeVar(counter)).AddN(helixdb.LabelEpisode, props))
	w.When("e2", "ecf", helix.G().N(helix.NodeVar(fresh)).AddN(helixdb.LabelEpisode, props))
	w.Edge("x1", "e1", "b", helixdb.EdgeHasEpisode, "e1", nil)
	w.Edge("x2", "e2", "b", helixdb.EdgeHasEpisode, "e2", nil)
	w.Project("s1", "e1", "seq")
	w.Project("s2", "e2", "seq")
	if audit != nil {
		w.CounterIf("b", helixdb.AuditCounter)
		w.AuditIf("b", *audit, &Bundle{ID: bundleID, Slug: slug}, "", audit.Extra)
	}
	ans, err := r.Send(ctx, w)
	if err != nil {
		return 0, fmt.Errorf("insert episode: %w", err)
	}
	seq, ok := episodeSeqOf(ans)
	if !ok {
		// The bundle was there at the read and is gone at the write: its
		// lane is empty, and so is everything under it.
		return 0, fmt.Errorf("%w: bundle %s", ErrNotFound, bundleID)
	}
	return seq, nil
}

// episodeCounter grows the episode counter under the lane — the five
// entries of CounterIf, under names of this family's, because the node that
// takes the number is not an audit row. It answers the variable of the
// counter (a node once bumped) and of the fresh counter (the first episode
// makes it, at 1): a node created from either reads the counter's value.
func episodeCounter(w *writeBatch, lane string) (counter, fresh string) {
	name := w.Str("_ec", helixdb.EpisodeCounter)
	w.Bind("ec", helix.G().NWithLabelWhere(helixdb.LabelCounter, helix.SourceEq(propName, name)))
	w.When("ecl", lane, helix.G().N(helix.NodeVar("ec")).Limit(1))
	w.When("ecb", "ecl", helix.G().N(helix.NodeVar("ec")).
		SetProperty("value", helix.ExprProp("value").Add(helix.ExprVal(int64(1)))))
	w.Unless("ecn", "ec", helix.G().N(helix.NodeVar(lane)).Limit(1))
	w.When("ecf", "ecn", helix.G().AddN(helixdb.LabelCounter, helix.Props{
		helix.Prop(propName, name), helix.Prop("value", helix.F64(1)),
	}))
	return "ec", "ecf"
}

// episodeSeqOf is the seq of the episode an InsertEpisode created, from the
// entry that ran; false when none did.
func episodeSeqOf(ans *Answer) (seq int64, ok bool) {
	for _, name := range []string{"s1", "s2"} {
		rows, err := ans.Rows(name)
		if err == nil && len(rows) > 0 {
			return rows[0].Int64("seq"), true
		}
	}
	return 0, false
}

// ListEpisodes returns the newest episodes of a bundle, waiting or not.
func (r *Repo) ListEpisodes(ctx context.Context, bundleID string, limit int) ([]Episode, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := r.Rows(ctx, NewPage(helixdb.LabelEpisode).Eq("bundle_id", bundleID).
		After("seq", 0).Desc("seq").Limit(limit).Props("seq", propContent, "actor", "happened_at"))
	if err != nil {
		return nil, opErr("list episodes", err)
	}
	out := make([]Episode, len(rows))
	for i := range rows {
		out[i] = Episode{ID: rows[i].Int64("seq"), Content: rows[i].Str(propContent),
			Actor: rows[i].Str("actor"), HappenedAt: rows[i].Time("happened_at")}
		if err := rows[i].Err(); err != nil {
			return nil, fmt.Errorf("list episodes: %w", err)
		}
	}
	return out, nil
}
