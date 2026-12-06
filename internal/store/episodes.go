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
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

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
var episodeColumns = []string{"seq", "content", "actor", "happened_at", "embedding", "embedding_model"}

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
		helix.Prop("content", w.Str("_content", content)), helix.Prop("actor", w.Str("_actor", actor)),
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
	w.Bind("ec", helix.G().NWithLabelWhere(helixdb.LabelCounter, helix.SourceEq("name", name)))
	w.When("ecl", lane, helix.G().N(helix.NodeVar("ec")).Limit(1))
	w.When("ecb", "ecl", helix.G().N(helix.NodeVar("ec")).
		SetProperty("value", helix.ExprProp("value").Add(helix.ExprVal(int64(1)))))
	w.Unless("ecn", "ec", helix.G().N(helix.NodeVar(lane)).Limit(1))
	w.When("ecf", "ecn", helix.G().AddN(helixdb.LabelCounter, helix.Props{
		helix.Prop("name", name), helix.Prop("value", helix.F64(1)),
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
		After("seq", 0).Desc("seq").Limit(limit).Props("seq", "content", "actor", "happened_at"))
	if err != nil {
		return nil, opErr("list episodes", err)
	}
	out := make([]Episode, len(rows))
	for i := range rows {
		out[i] = Episode{ID: rows[i].Int64("seq"), Content: rows[i].Str("content"),
			Actor: rows[i].Str("actor"), HappenedAt: rows[i].Time("happened_at")}
		if err := rows[i].Err(); err != nil {
			return nil, fmt.Errorf("list episodes: %w", err)
		}
	}
	return out, nil
}

// ListEpisodeQueue lists a bundle's waiting episodes in id order, after the
// cursor: pending, with or without a backlog vector. The vector is nil for
// an episode that has none yet.
func (r *Repo) ListEpisodeQueue(ctx context.Context, bundleID string, after int64, limit int) ([]QueueEpisode, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := r.Rows(ctx, NewPage(helixdb.LabelEpisode).After("seq", after).
		Where(helix.SourceEq("bundle_id", bundleID)).Where(helix.SourceEq("pending", true)).
		Asc("seq").Limit(limit).Props(episodeColumns...))
	if err != nil {
		return nil, opErr("list episode queue", err)
	}
	return queueEpisodes(rows, bundleID, "list episode queue")
}

// ListUnembeddedEpisodes lists the waiting episodes that are pending for
// the model — no backlog vector, or one another model made — in id order,
// those without a vector first: what the embedding pass embeds, which after
// a model switch is the whole queue again (journal 016, rule 7). bundleID
// "" is every bundle's. "Another model" has no index, so the question is
// answered by two counts first — index-only — and a queue that holds such
// vectors is asked for the model the store was last indexed with, through
// the equality index on `embedding_model`; only what that page leaves is
// walked (staleEpisodeSeqs).
func (r *Repo) ListUnembeddedEpisodes(ctx context.Context, bundleID, model string, limit int) ([]QueueEpisode, error) {
	if limit <= 0 {
		return nil, nil
	}
	q := helix.ReadQuery("unembedded_episodes")
	waiting := helix.SourceEq("pending", true)
	if bundleID != "" {
		waiting = helix.SourceAnd(waiting, helix.SourceEq("bundle_id", q.ParamString("_bundle", bundleID)))
	}
	embedded := helix.SourceAnd(waiting, helix.SourceEq("embedded", true))
	one := q.ParamI64("_one", 1)
	q.VarAs("waiting", helix.G().NWithLabelWhere(helixdb.LabelEpisode, embedded).Count())
	q.VarAs("fresh", helix.G().NWithLabelWhere(helixdb.LabelEpisode, helix.SourceAnd(embedded,
		helix.SourceEq("embedding_model", q.ParamString("_model", model)))).Count())
	// The marker of the adoption, read in the same request: the model the
	// store was last indexed with is one of its two properties.
	q.VarAs("meta", helix.G().NWithLabelWhere(helixdb.LabelMeta,
		helix.SourceEq("name", helix.ExprVal(embeddingModelMarker))).Limit(one).ValueMap("model", "replaced"))
	// A bound from the low end makes the page an index-ordered read: it
	// stops at its limit whatever the queue holds.
	q.VarAs("rows", helix.G().NWithLabelWhere(helixdb.LabelEpisode, helix.SourceAnd(waiting,
		helix.SourceEq("embedded", false), helix.SourceGt("seq", q.ParamI64("_zero", 0)))).
		OrderBy("seq", helix.OrderAsc).Limit(q.ParamI64("limit", int64(limit))).ValueMap(episodeColumns...))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("waiting", "fresh", "meta", "rows"), &out); err != nil {
		return nil, opErr("list unembedded episodes", err)
	}
	page, err := queueOf(out["rows"], bundleID, "list unembedded episodes")
	if err != nil {
		return nil, err
	}
	waitingN, err := episodeCount(out["waiting"], "waiting")
	if err != nil {
		return nil, fmt.Errorf("list unembedded episodes: %w", err)
	}
	freshN, err := episodeCount(out["fresh"], "fresh")
	if err != nil {
		return nil, fmt.Errorf("list unembedded episodes: %w", err)
	}
	if waitingN == freshN || len(page) >= limit {
		return page, nil
	}
	// Some waiting vectors are another model's: the model the store was
	// last indexed with names the usual one — an indexed page — and the
	// walk is for the rest.
	staleSeqs, err := r.staleEpisodeSeqs(ctx, bundleID, model, out["meta"], limit-len(page), waitingN-freshN)
	if err != nil {
		return nil, fmt.Errorf("list unembedded episodes: %w", err)
	}
	if len(staleSeqs) > 0 {
		stale := NewPage(helixdb.LabelEpisode).Where(helix.SourceEq("pending", true)).InInts("seq", staleSeqs)
		if bundleID != "" {
			stale = stale.Where(helix.SourceEq("bundle_id", bundleID))
		}
		rows, err := r.Rows(ctx, stale.Props(episodeColumns...))
		if err != nil {
			return nil, opErr("list unembedded episodes", err)
		}
		rest, err := queueEpisodes(rows, bundleID, "list unembedded episodes")
		if err != nil {
			return nil, err
		}
		byID := make(map[int64]QueueEpisode, len(rest))
		for _, e := range rest {
			byID[e.ID] = e
		}
		for _, id := range staleSeqs {
			if e, ok := byID[id]; ok {
				page = append(page, e)
			}
		}
	}
	return page, nil
}

// staleEpisodeSeqs are up to need waiting episodes whose vector a model
// other than model made, in id order, of the bundle's scope ("" every
// bundle). total is how many such episodes there are. The model the store
// was last indexed with (meta's row: the marker of the adoption) is asked
// first, through the equality index on embedding_model; when it names fewer
// than there are, the rest are found by a walk over the embedded waiting
// episodes that reads two properties a row — the fallback, not the page:
// every adoption writes the marker (adoptModel), so after a switch the page
// is the index's from the first listing. A graph that never adopted a model
// has no marker: its stale page is the walk's.
func (r *Repo) staleEpisodeSeqs(ctx context.Context, bundleID, model string, meta json.RawMessage, need int, total int64) ([]int64, error) {
	embedded := func() *Page {
		p := NewPage(helixdb.LabelEpisode).
			Where(helix.SourceEq("pending", true)).Where(helix.SourceEq("embedded", true))
		if bundleID != "" {
			p = p.Where(helix.SourceEq("bundle_id", bundleID))
		}
		return p
	}
	metaRows, err := Rows(meta)
	if err != nil || len(metaRows) > 1 {
		return nil, fmt.Errorf("the model the store was last indexed with: %w", err)
	}
	var seqs []int64
	last := ""
	if len(metaRows) == 1 {
		last = lastIndexedModel(metaRows[0], model)
	}
	if last != "" && last != model {
		rows, err := r.Rows(ctx, embedded().
			Where(helix.SourceEq("embedding_model", last)).
			After("seq", 0).Asc("seq").Limit(need).Props("seq"))
		if err != nil {
			return nil, err
		}
		for i := range rows {
			seqs = append(seqs, rows[i].Int64("seq"))
		}
		if err := rowsErr(rows); err != nil {
			return nil, err
		}
		if err := metaRows[0].Err(); err != nil {
			return nil, err
		}
		if len(seqs) >= need || int64(len(seqs)) >= total {
			return seqs, nil
		}
	}
	// The walk: every embedded waiting episode of the scope, two properties a row.
	rows, err := r.Rows(ctx, embedded().After("seq", 0).Asc("seq").Props("seq", "embedding_model"))
	if err != nil {
		return nil, err
	}
	seen := make(map[int64]bool, len(seqs))
	for _, id := range seqs {
		seen[id] = true
	}
	for i := range rows {
		id := rows[i].Int64("seq")
		if id > 0 && !seen[id] && rows[i].Str("embedding_model") != model {
			seqs = append(seqs, id)
			seen[id] = true
		}
	}
	if err := rowsErr(rows); err != nil {
		return nil, err
	}
	slices.Sort(seqs)
	return seqs[:min(len(seqs), need)], nil
}

// lastIndexedModel is the model the store was last indexed with, as the
// marker of the adoption names it for the episodes (embeddingModelMarker,
// written by adoptModel): the model the marker names while it is not the
// one asked for — the installation was not adopted to that model yet, and
// what stands is the one before it — and, once it was, the one that
// adoption replaced. The caller keeps out a marker that is not there.
func lastIndexedModel(marker Row, model string) string {
	if marker.Str("model") != model {
		return marker.Str("model")
	}
	return marker.Str("replaced")
}

// SetEpisodeEmbeddings stores the backlog vector of each episode, with the
// model that made it. Every vector is checked before anything is written,
// as the chunk embeddings are: one unusable vector would fail a whole batch
// and look like a queue that never embeds. A vector lands only on an
// episode that still waits and has no vector of this model yet: one embedded
// meanwhile by the same model keeps its vector (a late answer of the provider
// is a no-op), one of another model gets this one — the re-embedding a model
// switch needs — and a marked episode keeps none.
func (r *Repo) SetEpisodeEmbeddings(ctx context.Context, ids []int64, model string, vecs [][]float32) error {
	if len(ids) != len(vecs) {
		return fmt.Errorf("episode embeddings: %d ids for %d vectors", len(ids), len(vecs))
	}
	if model == "" {
		return errors.New("episode embeddings: a vector is stored with the model that made it")
	}
	for i, v := range vecs {
		if !validVector(v, r.dim) {
			return fmt.Errorf("episode embeddings: episode %d has an unusable vector (length %d, NaN, Inf or all zero; the width is %d)", ids[i], len(v), r.dim)
		}
	}
	for len(ids) > 0 {
		n := min(len(ids), episodeVectorChunk)
		if err := r.setEpisodeVectors(ctx, ids[:n], model, vecs[:n]); err != nil {
			return fmt.Errorf("store episode embeddings: %w", err)
		}
		ids, vecs = ids[n:], vecs[n:]
	}
	return nil
}

// setEpisodeVectors stores one chunk: a guarded set per episode, all in one
// request.
func (r *Repo) setEpisodeVectors(ctx context.Context, ids []int64, model string, vecs [][]float32) error {
	w := newWrite("episode_embeddings")
	m := w.Str("model", model)
	for i, id := range ids {
		e, s := "e"+strconv.Itoa(i), "s"+strconv.Itoa(i)
		w.Lookup(e, helixdb.LabelEpisode, "seq", w.I64("_id"+strconv.Itoa(i), id))
		lane := Of(e, helix.PredEq("pending", true),
			helix.PredOr(helix.PredEq("embedded", false), helix.PredNeq("embedding_model", m)))
		w.If(s, helix.VarNotEmpty(e), lane.
			SetProperty("embedding", vecs[i]).
			SetProperty("embedding_model", m).
			SetProperty("embedded", helix.ExprVal(true)))
	}
	if _, err := r.Send(ctx, w); err != nil {
		return err
	}
	return nil
}

// EpisodeNeighbors returns, for each of the ids, its k nearest other waiting
// episodes of the bundle that have a vector, best first, with the cosine
// between their backlog vectors. Waiting episodes only — a consolidated one
// is no sibling, its vector is gone — and of the model of the episode asked
// about: two models' vectors are not comparable. The search ranks the
// bundle's waiting vectors within the candidate set (exact up to
// episodeSearchCap's note), one search per asked episode, because the query
// is that episode's own vector; the asked episode is its own nearest hit and
// is dropped. An asked episode without a vector gets no entry.
func (r *Repo) EpisodeNeighbors(ctx context.Context, bundleID string, ids []int64, k int) (map[int64][]EpisodeRef, error) {
	out := make(map[int64][]EpisodeRef, len(ids))
	if len(ids) == 0 || k <= 0 {
		return out, nil
	}
	rows, err := r.Rows(ctx, NewPage(helixdb.LabelEpisode).Eq("bundle_id", bundleID).
		InInts("seq", ids).Props("seq", "embedding", "embedding_model"))
	if err != nil {
		return nil, opErr("episode neighbors", err)
	}
	q := helix.ReadQuery("episode_neighbors")
	candidates := helix.SourceAnd(
		helix.SourceEq("bundle_id", q.ParamString("_bundle", bundleID)),
		helix.SourceEq("pending", true), helix.SourceEq("embedded", true))
	width := q.ParamI64("k", int64(min(k+1, episodeSearchCap)))
	asked := map[string]int64{} // the search entry, by the episode it was made for
	names := []string{}
	for i := range rows {
		vector := rows[i].Vec("embedding")
		if err := rows[i].Err(); err != nil {
			return nil, fmt.Errorf("episode neighbors: %w", err)
		}
		if vector == nil {
			continue // no vector yet: no direction to compare by
		}
		name := "n" + strconv.Itoa(i)
		q.VarAs(name, helix.G().NWithLabelWhere(helixdb.LabelEpisode, candidates).
			Where(helix.PredEq("embedding_model", q.ParamString("_m"+strconv.Itoa(i), rows[i].Str("embedding_model")))).
			VectorSearchNodesWithin(helixdb.LabelEpisode, "embedding", vector, width).
			ValueMap("seq", "$distance"))
		asked[name], names = rows[i].Int64("seq"), append(names, name)
	}
	if len(names) == 0 {
		return out, nil
	}
	var hits map[string]json.RawMessage
	if err := r.read(ctx, q.Returning(names...), &hits); err != nil {
		return nil, fmt.Errorf("episode neighbors: %w", mapErr(err))
	}
	for name, id := range asked {
		found, err := Rows(hits[name])
		if err != nil {
			return nil, fmt.Errorf("episode neighbors: %w", err)
		}
		refs := make([]EpisodeRef, 0, k)
		for i := range found {
			if other, dist := found[i].Int64("seq"), found[i].Float64("$distance"); other != id && other > 0 {
				// $distance under cosine is (1 − cos)/2: the likeness is 1 − 2·d.
				refs = append(refs, EpisodeRef{ID: other, Score: float32(1 - 2*dist)})
			}
			if err := found[i].Err(); err != nil {
				return nil, fmt.Errorf("episode neighbors: %w", err)
			}
		}
		slices.SortStableFunc(refs, func(a, b EpisodeRef) int {
			if a.Score != b.Score {
				return cmp.Compare(b.Score, a.Score) // the likeness, greatest first
			}
			return cmp.Compare(a.ID, b.ID) // a tie breaks by id
		})
		out[id] = refs[:min(len(refs), k)]
	}
	return out, nil
}

// CountEpisodeQueue returns how many episodes of the bundle wait in the
// queue, and when the oldest of them happened (the zero time for none). The
// two numbers are the automation's trigger: a count, or an age. The oldest
// is the first waiting episode in id order: the counter is read inside the
// request and the loser of a conflict is sent again whole, so happened_at —
// taken in that request, after — never decreases with the id.
func (r *Repo) CountEpisodeQueue(ctx context.Context, bundleID string) (n int, oldest time.Time, err error) {
	q := helix.ReadQuery("episode_queue_count")
	waiting := helix.SourceAnd(helix.SourceEq("bundle_id", q.ParamString("_bundle", bundleID)), helix.SourceEq("pending", true))
	q.VarAs("waiting", helix.G().NWithLabelWhere(helixdb.LabelEpisode, waiting).Count())
	q.VarAs("oldest", helix.G().NWithLabelWhere(helixdb.LabelEpisode,
		helix.SourceAnd(waiting, helix.SourceGt("seq", q.ParamI64("_zero", 0)))).
		OrderBy("seq", helix.OrderAsc).Limit(q.ParamI64("_one", 1)).ValueMap("happened_at"))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("waiting", "oldest"), &out); err != nil {
		return 0, time.Time{}, opErr("count episode queue", err)
	}
	count, err := episodeCount(out["waiting"], "waiting")
	if err != nil {
		return 0, time.Time{}, fmt.Errorf("count episode queue: %w", err)
	}
	rows, err := Rows(out["oldest"])
	if err != nil || len(rows) > 1 {
		return 0, time.Time{}, fmt.Errorf("count episode queue: the oldest episode: %w", err)
	}
	if len(rows) == 1 {
		oldest = rows[0].Time("happened_at")
		if err := rows[0].Err(); err != nil {
			return 0, time.Time{}, fmt.Errorf("count episode queue: %w", err)
		}
	}
	return int(count), oldest, nil
}

// CountWaitingEpisodes is how many episodes wait in the queue, over every
// bundle: the installation's figure the console shows beside its pending
// chunks.
func (r *Repo) CountWaitingEpisodes(ctx context.Context) (int, error) {
	q := helix.ReadQuery("waiting_episodes")
	q.VarAs("waiting", helix.G().NWithLabelWhere(helixdb.LabelEpisode, helix.SourceEq("pending", true)).Count())
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("waiting"), &out); err != nil {
		return 0, opErr("count waiting episodes", err)
	}
	n, err := episodeCount(out["waiting"], "waiting")
	if err != nil {
		return 0, fmt.Errorf("count waiting episodes: %w", err)
	}
	return int(n), nil
}

// MarkEpisodesConsolidated takes the episodes out of the queue: one request
// sets pending to false, consolidated_at, the outcome, and removes the
// backlog vector; the audit row is written in the same request, so a mark no
// row mentions never happened. Every id must be an episode of the bundle,
// whatever its state: one that is not answers ErrNotFound with nothing
// written. Returns the ids that were marked (they waited) and those that
// were consolidated already — the call is idempotent, a retried mark is
// safe — each in id order. The detail holds identifiers only.
//
// The mark is read–decide–write (doc.go, rule 5): the read sorts the ids
// into the waiting and the already-marked; the write's lane holds only
// while every id it names still waits (VarMinSize), so the row says exactly
// what the request marked. A lane that refused — an id was marked between
// the two — is read and sent again, a bounded number of times. A mark that
// has nothing to mark writes no row (the old store wrote one: discrepancy 7
// of the inventory, not carried over).
func (r *Repo) MarkEpisodesConsolidated(ctx context.Context, bundleID string, ids []int64, outcome string, audit *AuditRow) (marked, already []int64, err error) {
	if len(ids) == 0 {
		return nil, nil, errors.New("mark episodes: no episodes given")
	}
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	var slug string
	if audit != nil {
		if slug, err = r.bundleSlug(ctx, bundleID); err != nil {
			return nil, nil, fmt.Errorf("mark episodes: %w", err)
		}
	}
	for range markAttempts {
		rows, err := r.Rows(ctx, NewPage(helixdb.LabelEpisode).Eq("bundle_id", bundleID).
			InInts("seq", ids).Props("seq", "pending"))
		if err != nil {
			return nil, nil, opErr("mark episodes", err)
		}
		already, marked = nil, nil
		for i := range rows {
			if rows[i].Err() != nil {
				return nil, nil, fmt.Errorf("mark episodes: %w", rows[i].Err())
			}
			if rows[i].Bool("pending") {
				marked = append(marked, rows[i].Int64("seq"))
			} else {
				already = append(already, rows[i].Int64("seq"))
			}
		}
		if len(marked)+len(already) != len(ids) {
			return nil, nil, fmt.Errorf("%w: an episode given is not an episode of this bundle", ErrNotFound)
		}
		slices.Sort(marked)
		slices.Sort(already)
		if len(marked) == 0 {
			return nil, already, nil
		}
		w := newWrite("mark_episodes")
		w.Bind("q", helix.G().NWithLabelWhere(helixdb.LabelEpisode, helix.SourceAnd(
			helix.SourceEq("bundle_id", w.Str("_bundle", bundleID)), helix.SourceEq("pending", true),
			helix.SourceIsIn("seq", w.I64s("_ids", marked)))))
		w.If("m", helix.VarMinSize("q", len(marked)), helix.G().N(helix.NodeVar("q")).
			SetProperty("pending", helix.ExprVal(false)).
			SetProperty("consolidated_at", helix.ExprTimestamp()).
			SetProperty("outcome", w.Str("outcome", outcome)).
			RemoveProperty("embedding").RemoveProperty("embedding_model").
			SetProperty("embedded", helix.ExprVal(false)))
		if audit != nil {
			detail := make(map[string]any, len(audit.Extra)+2)
			maps.Copy(detail, audit.Extra)
			detail["episodes"], detail["outcome"] = marked, outcome
			w.CounterIf("m", helixdb.AuditCounter)
			w.AuditIf("m", *audit, &Bundle{ID: bundleID, Slug: slug}, "", detail)
		}
		ans, err := r.Send(ctx, w)
		if err != nil {
			return nil, nil, fmt.Errorf("mark episodes: %w", err)
		}
		if ans.Has("m") {
			return marked, already, nil
		}
		// The lane refused: an episode stopped waiting since the read. Read again.
	}
	return nil, nil, fmt.Errorf("mark episodes: %w after %d attempts", ErrConflict, markAttempts)
}

// citedBy is the CITES traversal: from the episodes of the ids out to the
// concepts that cite them, the episode's seq kept by a binding — one row per
// (episode, concept). Only concepts of the bundle are named.
func citedBy(bundleParam, ids helix.ParamRef) *helix.Traversal {
	return helix.G().
		NWithLabelWhere(helixdb.LabelEpisode, helix.SourceAnd(
			helix.SourceEq("bundle_id", bundleParam), helix.SourceIsIn("seq", ids))).
		Bind("e").Out(helixdb.EdgeCites).
		Where(helix.PredEq("bundle_id", bundleParam)).
		ProjectBindings(
			helix.ProjectNamedBinding("e", "seq", "episode"),
			helix.ProjectCurrentBinding("path", "path"),
		)
}

// CitedBy returns, for each of the episode ids, the paths of the concepts
// of the same bundle whose x-capsa-derived-from names it, in path order. A
// concept of another bundle is never named: a path is not another bundle's
// to read. An episode nobody cites gets no map entry.
func (r *Repo) CitedBy(ctx context.Context, bundleID string, ids []int64) (map[int64][]string, error) {
	out := make(map[int64][]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	q := helix.ReadQuery("cited_by")
	q.VarAs("cites", citedBy(q.ParamString("_bundle", bundleID), q.ParamArray("_ids", ids, helix.ParamTypeI64())))
	var raw map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("cites"), &raw); err != nil {
		return nil, fmt.Errorf("cited by: %w", mapErr(err))
	}
	rows, err := Rows(raw["cites"])
	if err != nil {
		return nil, fmt.Errorf("cited by: %w", err)
	}
	for i := range rows {
		id := rows[i].Int64("episode")
		out[id] = append(out[id], rows[i].Str("path"))
		if err := rows[i].Err(); err != nil {
			return nil, fmt.Errorf("cited by: %w", err)
		}
	}
	for id := range out {
		slices.Sort(out[id])
	}
	return out, nil
}

// EpisodeIDsOfBundle returns which of the ids are episodes of the bundle,
// whatever their state, in id order. A write that cites episodes refuses
// when an id is missing here: citing an old, consolidated episode is
// legitimate provenance, citing another bundle's is not.
func (r *Repo) EpisodeIDsOfBundle(ctx context.Context, bundleID string, ids []int64) ([]int64, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := r.Rows(ctx, NewPage(helixdb.LabelEpisode).Eq("bundle_id", bundleID).
		InInts("seq", ids).Props("seq"))
	if err != nil {
		return nil, opErr("episode ids of bundle", err)
	}
	out := make([]int64, 0, len(rows))
	for i := range rows {
		out = append(out, rows[i].Int64("seq"))
		if err := rows[i].Err(); err != nil {
			return nil, fmt.Errorf("episode ids of bundle: %w", err)
		}
	}
	slices.Sort(out)
	return out, nil
}

// ListEpisodeStates lists the newest episodes of the bundle, waiting or
// not, with their state and their citations: one request, one snapshot for
// a page and the concepts that cite it.
func (r *Repo) ListEpisodeStates(ctx context.Context, bundleID string, limit int) ([]EpisodeState, error) {
	if limit <= 0 {
		return nil, nil
	}
	q := helix.ReadQuery("episode_states")
	bundle := q.ParamString("_bundle", bundleID)
	source := helix.SourceAnd(helix.SourceGt("seq", q.ParamI64("_zero", 0)), helix.SourceEq("bundle_id", bundle))
	lim := q.ParamI64("limit", int64(limit))
	q.VarAs("rows", helix.G().NWithLabelWhere(helixdb.LabelEpisode, source).
		OrderBy("seq", helix.OrderDesc).Limit(lim).
		ValueMap("seq", "content", "actor", "happened_at", "consolidated_at", "outcome"))
	q.VarAs("cites", helix.G().NWithLabelWhere(helixdb.LabelEpisode, source).
		OrderBy("seq", helix.OrderDesc).Limit(lim).
		Bind("e").Out(helixdb.EdgeCites).Where(helix.PredEq("bundle_id", bundle)).
		ProjectBindings(helix.ProjectNamedBinding("e", "seq", "episode"), helix.ProjectCurrentBinding("path", "path")))
	var raw map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("rows", "cites"), &raw); err != nil {
		return nil, opErr("list episode states", err)
	}
	rows, err := Rows(raw["rows"])
	if err != nil {
		return nil, fmt.Errorf("list episode states: %w", err)
	}
	cites, err := Rows(raw["cites"])
	if err != nil {
		return nil, fmt.Errorf("list episode states: %w", err)
	}
	paths := make(map[int64][]string)
	for i := range cites {
		id := cites[i].Int64("episode")
		paths[id] = append(paths[id], cites[i].Str("path"))
		if err := cites[i].Err(); err != nil {
			return nil, fmt.Errorf("list episode states: %w", err)
		}
	}
	out := make([]EpisodeState, len(rows))
	for i := range rows {
		s := EpisodeState{
			ID: rows[i].Int64("seq"), Content: rows[i].Str("content"), Actor: rows[i].Str("actor"),
			HappenedAt: rows[i].Time("happened_at"), ConsolidatedAt: rows[i].TimePtr("consolidated_at"),
			Outcome: rows[i].Str("outcome"), CitedBy: []string{},
		}
		if cited := paths[s.ID]; len(cited) > 0 {
			s.CitedBy = cited
			slices.Sort(s.CitedBy)
		}
		if err := rows[i].Err(); err != nil {
			return nil, fmt.Errorf("list episode states: %w", err)
		}
		out[i] = s
	}
	return out, nil
}

// queueEpisodes decodes the rows of a queue page.
func queueEpisodes(rows []Row, bundleID, op string) ([]QueueEpisode, error) {
	out := make([]QueueEpisode, len(rows))
	for i := range rows {
		out[i] = QueueEpisode{
			ID: rows[i].Int64("seq"), BundleID: bundleID, Content: rows[i].Str("content"),
			Actor: rows[i].Str("actor"), HappenedAt: rows[i].Time("happened_at"),
			Vector: rows[i].Vec("embedding"), Model: rows[i].Str("embedding_model"),
		}
		if err := rows[i].Err(); err != nil {
			return nil, fmt.Errorf("%s: %w", op, err)
		}
	}
	return out, nil
}

// queueOf decodes a page's raw answer into queue episodes.
func queueOf(raw json.RawMessage, bundleID, op string) ([]QueueEpisode, error) {
	rows, err := Rows(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	return queueEpisodes(rows, bundleID, op)
}

// rowsErr is the first row that could not be read.
func rowsErr(rows []Row) error {
	for i := range rows {
		if err := rows[i].Err(); err != nil {
			return err
		}
	}
	return nil
}

// episodeCount is a count()'s answer: one number. name says which.
func episodeCount(raw json.RawMessage, name string) (int64, error) {
	var n int64
	if err := json.Unmarshal(raw, &n); err != nil {
		return 0, fmt.Errorf("the %s count: %w", name, err)
	}
	return n, nil
}

// SearchEpisodeWords finds a bundle's waiting episodes by the words of the
// text: BM25 on the engine's own index over the episode's `content` — the
// word search of the concepts (search.go), on the label of the episodes —
// best first, at most limit. Only an episode that waits is a candidate:
// `pending` is inside the request, so an episode marked handled is in no
// answer, whatever a read before it saw. No vector is read and nothing is
// embedded: the search needs no provider. The tokeniser and the ranking are
// the engine's — the word search names no language — and the statistics are
// the label's, every bundle's episodes together, as another bundle's chunks
// weigh a bundle's hits in the concepts' word search. The text is a
// parameter: no syntax of ours reaches a query parser. A text with no letter
// or digit is asked of nothing: an empty answer, and no request. Among
// equal scores the older episode (the smaller id) is first, so the answer
// does not depend on the index.
func (r *Repo) SearchEpisodeWords(ctx context.Context, bundleID, text string, limit int) ([]EpisodeWordHit, error) {
	const op = "search episode words"
	if limit <= 0 || !hasTerm(text) {
		return nil, nil
	}
	q := helix.ReadQuery("search_episode_words")
	waiting := helix.SourceAnd(
		helix.SourceEq("bundle_id", q.ParamString("_bundle", bundleID)),
		helix.SourceEq("pending", true))
	// The score is read through a named binding, as the concepts' word
	// search reads it: a ValueMap names no `$score`.
	found := helix.G().NWithLabelWhere(helixdb.LabelEpisode, waiting).
		TextSearchNodesWithin(helixdb.LabelEpisode, "content", q.ParamString("q", text), q.ParamI64("k", int64(limit))).
		Bind("hit")
	projection := []helix.BindingProjection{helix.ProjectNamedBinding("hit", "$score", "score")}
	for _, column := range episodeColumns {
		projection = append(projection, helix.ProjectNamedBinding("hit", column, column))
	}
	q.VarAs("hits", found.ProjectBindings(projection...))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("hits"), &out); err != nil {
		// A search carries its text as a parameter, and whether an error
		// text echoes a parameter is unknown: the server's message stays
		// behind its code (search.go, codedError).
		return nil, opErr(op, codedError{err})
	}
	rows, err := Rows(out["hits"])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	episodes, err := queueEpisodes(rows, bundleID, op)
	if err != nil {
		return nil, err
	}
	hits := make([]EpisodeWordHit, len(rows))
	for i := range rows {
		hits[i] = EpisodeWordHit{QueueEpisode: episodes[i], Score: rows[i].Float32("score")}
		if err := rows[i].Err(); err != nil {
			return nil, fmt.Errorf("%s: %w", op, err)
		}
	}
	slices.SortStableFunc(hits, func(a, b EpisodeWordHit) int {
		return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(a.ID, b.ID))
	})
	return hits, nil
}
