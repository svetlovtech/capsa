package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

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
	q := unembeddedQuery(bundleID, model, limit)
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("waiting", "fresh", "meta", "rows"), &out); err != nil {
		return nil, opErr("list unembedded episodes", err)
	}
	page, err := queueOf(out["rows"], bundleID, "list unembedded episodes")
	if err != nil {
		return nil, err
	}
	waitingN, freshN, err := unembeddedCounts(out)
	if err != nil {
		return nil, err
	}
	if waitingN == freshN || len(page) >= limit {
		return page, nil
	}
	// Some waiting vectors are another model's: the model the store was
	// last indexed with names the usual one — an indexed page — and the
	// walk is for the rest.
	rest, err := r.staleEpisodes(ctx, bundleID, model, out["meta"], limit-len(page), waitingN-freshN)
	if err != nil {
		return nil, err
	}
	return append(page, rest...), nil
}

// unembeddedQuery is the listing's request: two counts first — index-only,
// the waiting that have a vector and those of them the model made — the
// marker of the adoption, and the page of the waiting without a vector, in
// id order, bounded from the low end so the page is an index-ordered read.
func unembeddedQuery(bundleID, model string, limit int) *helix.ReadQueryBuilder {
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
		helix.SourceEq(propName, helix.ExprVal(embeddingModelMarker))).Limit(one).ValueMap("model", "replaced"))
	// A bound from the low end makes the page an index-ordered read: it
	// stops at its limit whatever the queue holds.
	q.VarAs("rows", helix.G().NWithLabelWhere(helixdb.LabelEpisode, helix.SourceAnd(waiting,
		helix.SourceEq("embedded", false), helix.SourceGt("seq", q.ParamI64("_zero", 0)))).
		OrderBy("seq", helix.OrderAsc).Limit(q.ParamI64("limit", int64(limit))).ValueMap(episodeColumns...))
	return q
}

// unembeddedCounts reads the listing's two counts: the waiting episodes that
// have a vector, and those of them the model made.
func unembeddedCounts(out map[string]json.RawMessage) (waitingN, freshN int64, err error) {
	waitingN, err = episodeCount(out["waiting"], "waiting")
	if err != nil {
		return 0, 0, fmt.Errorf("list unembedded episodes: %w", err)
	}
	freshN, err = episodeCount(out["fresh"], "fresh")
	if err != nil {
		return 0, 0, fmt.Errorf("list unembedded episodes: %w", err)
	}
	return waitingN, freshN, nil
}

// staleEpisodes are up to need waiting episodes, in id order, whose vector a
// model other than model made — found by staleEpisodeSeqs, read by their
// ids, and kept in the order they were found; total is how many such
// episodes there are, meta the marker's row the request brought back.
func (r *Repo) staleEpisodes(ctx context.Context, bundleID, model string, meta json.RawMessage, need int, total int64) ([]QueueEpisode, error) {
	staleSeqs, err := r.staleEpisodeSeqs(ctx, bundleID, model, meta, need, total)
	if err != nil {
		return nil, fmt.Errorf("list unembedded episodes: %w", err)
	}
	if len(staleSeqs) == 0 {
		return nil, nil
	}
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
	page := make([]QueueEpisode, 0, len(staleSeqs))
	for _, id := range staleSeqs {
		if e, ok := byID[id]; ok {
			page = append(page, e)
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
	marker, last, err := markerRow(meta, model)
	if err != nil {
		return nil, err
	}
	var seqs []int64
	if last != "" && last != model {
		// Asked first through the equality index on embedding_model; when
		// it names fewer than there are, the walk finds the rest.
		found, done, err := r.staleByIndex(ctx, embeddedWaiting(bundleID), last, marker, need, total)
		if done || err != nil {
			return found, err
		}
		seqs = found
	}
	// The walk: every embedded waiting episode of the scope, two properties a row.
	return r.staleByWalk(ctx, embeddedWaiting(bundleID), model, seqs, need)
}

// embeddedWaiting is the page of the embedded waiting episodes of the
// bundle's scope ("" every bundle): what both of staleEpisodeSeqs' requests
// read, each with its own filters, order and properties.
func embeddedWaiting(bundleID string) *Page {
	p := NewPage(helixdb.LabelEpisode).
		Where(helix.SourceEq("pending", true)).Where(helix.SourceEq("embedded", true))
	if bundleID != "" {
		p = p.Where(helix.SourceEq("bundle_id", bundleID))
	}
	return p
}

// markerRow is the marker of the adoption as meta carries it — one row, or
// none (a graph that never adopted a model has no marker) — and with it the
// model the store was last indexed with for model (lastIndexedModel): ""
// when nothing stands as one.
func markerRow(meta json.RawMessage, model string) (marker *Row, last string, err error) {
	rows, err := Rows(meta)
	if err != nil || len(rows) > 1 {
		return nil, "", fmt.Errorf("the model the store was last indexed with: %w", err)
	}
	if len(rows) != 1 {
		return nil, "", nil
	}
	return &rows[0], lastIndexedModel(rows[0], model), nil
}

// staleByIndex asks the equality index on embedding_model for the page: up
// to need embedded waiting episodes of p's scope whose vector last made,
// in id order. done says the page is the answer — it names need of them, or
// every one there is (total); else its seqs are a start for the walk.
func (r *Repo) staleByIndex(ctx context.Context, p *Page, last string, marker *Row, need int, total int64) (seqs []int64, done bool, err error) {
	rows, err := r.Rows(ctx, p.
		Where(helix.SourceEq("embedding_model", last)).
		After("seq", 0).Asc("seq").Limit(need).Props("seq"))
	if err != nil {
		return nil, false, err
	}
	for i := range rows {
		seqs = append(seqs, rows[i].Int64("seq"))
	}
	if err := rowsErr(rows); err != nil {
		return nil, false, err
	}
	if err := marker.Err(); err != nil {
		return nil, false, err
	}
	return seqs, len(seqs) >= need || int64(len(seqs)) >= total, nil
}

// staleByWalk is the fallback: every embedded waiting episode of p's scope
// walked, two properties a row, and the ones kept whose vector a model other
// than model made — seqs already in, never twice — in id order, up to need.
func (r *Repo) staleByWalk(ctx context.Context, p *Page, model string, seqs []int64, need int) ([]int64, error) {
	rows, err := r.Rows(ctx, p.After("seq", 0).Asc("seq").Props("seq", "embedding_model"))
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
// sets pending to false, consolidated_at, the outcome — and what the mark
// named: the paths of the concepts written (an `applied` mark), the task a
// `review` mark holds them for; a `noop` names nothing, and its properties
// are empty — and removes the backlog vector; the audit row is written in
// the same request, so a mark no row mentions never happened. Every id must be an episode of the bundle,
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
func (r *Repo) MarkEpisodesConsolidated(ctx context.Context, bundleID string, ids []int64, outcome string, paths []string, task string, audit *AuditRow) (marked, already []int64, err error) {
	if len(ids) == 0 {
		return nil, nil, errors.New("mark episodes: no episodes given")
	}
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	slug, err := r.markSlug(ctx, audit, bundleID)
	if err != nil {
		return nil, nil, err
	}
	for range markAttempts {
		marked, already, err := r.episodeMarks(ctx, bundleID, ids)
		if err != nil {
			return nil, nil, err
		}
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
			SetProperty("embedded", helix.ExprVal(false)).
			SetProperty("paths", w.Strs("paths", paths)).
			SetProperty("task", w.Str("task", task)))
		if audit != nil {
			w.CounterIf("m", helixdb.AuditCounter)
			w.AuditIf("m", *audit, &Bundle{ID: bundleID, Slug: slug}, "", markDetail(audit.Extra, marked, outcome))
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

// markSlug is the bundle's slug for the audit row, read when there is one;
// nothing without an audit row.
func (r *Repo) markSlug(ctx context.Context, audit *AuditRow, bundleID string) (string, error) {
	if audit == nil {
		return "", nil
	}
	slug, err := r.bundleSlug(ctx, bundleID)
	if err != nil {
		return "", fmt.Errorf("mark episodes: %w", err)
	}
	return slug, nil
}

// episodeMarks is the read of a mark: the episodes given, sorted into those
// that still wait and those marked already, each in id order. Every id must
// be an episode of the bundle, whatever its state: one that is not is
// ErrNotFound.
func (r *Repo) episodeMarks(ctx context.Context, bundleID string, ids []int64) (marked, already []int64, err error) {
	rows, err := r.Rows(ctx, NewPage(helixdb.LabelEpisode).Eq("bundle_id", bundleID).
		InInts("seq", ids).Props("seq", "pending"))
	if err != nil {
		return nil, nil, opErr("mark episodes", err)
	}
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
	return marked, already, nil
}

// markDetail is the audit row's detail of a mark: the caller's extra, the
// ids marked and the outcome — identifiers only.
func markDetail(extra map[string]any, marked []int64, outcome string) map[string]any {
	detail := make(map[string]any, len(extra)+2)
	maps.Copy(detail, extra)
	detail["episodes"], detail["outcome"] = marked, outcome
	return detail
}

// queueEpisodes decodes the rows of a queue page.
func queueEpisodes(rows []Row, bundleID, op string) ([]QueueEpisode, error) {
	out := make([]QueueEpisode, len(rows))
	for i := range rows {
		out[i] = QueueEpisode{
			ID: rows[i].Int64("seq"), BundleID: bundleID, Content: rows[i].Str(propContent),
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
		TextSearchNodesWithin(helixdb.LabelEpisode, propContent, q.ParamString("q", text), q.ParamI64("k", int64(limit))).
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
