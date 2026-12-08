package store

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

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
			helix.ProjectCurrentBinding(propPath, propPath),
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
		out[id] = append(out[id], rows[i].Str(propPath))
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

// episodeWalk is how many notes a page of the text's walk reads at a time;
// a test makes it small to cross the page's edge.
var episodeWalk = 200

// logSource is the log's filter as the engine sees it: the bundle, the
// one bound (rule 1 — seq above zero from the top, or below the last row
// read), and beside them the window's two bounds on happened_at — both
// inclusive, at or since and at or until, in one scan — the actor and the
// waiting flag: properties of the node, asked in the walk. The text is not
// here: it is Go's (episodeStatesWithText).
func logSource(bundle helix.ParamRef, q *helix.ReadQueryBuilder, f EpisodeFilter, below int64) helix.SourcePredicate {
	bound := helix.SourceGt("seq", q.ParamI64("_zero", 0))
	if below > 0 {
		bound = helix.SourceLt("seq", q.ParamI64("_below", below))
	}
	preds := []helix.SourcePredicate{bound, helix.SourceEq("bundle_id", bundle)}
	if !f.Since.IsZero() {
		preds = append(preds, helix.SourceGte("happened_at", q.ParamI64("_since", f.Since.UnixMilli())))
	}
	if !f.Until.IsZero() {
		preds = append(preds, helix.SourceLte("happened_at", q.ParamI64("_until", f.Until.UnixMilli())))
	}
	if f.Actor != "" {
		preds = append(preds, helix.SourceEq("actor", q.ParamString("_actor", f.Actor)))
	}
	if f.Waiting {
		preds = append(preds, helix.SourceEq("pending", true))
	}
	return helix.SourceAnd(preds...)
}

// episodeRows is the log's page under a source: newest first, to the limit,
// with what a row of the log carries.
func episodeRows(source helix.SourcePredicate, lim helix.ParamRef) *helix.Traversal {
	return helix.G().NWithLabelWhere(helixdb.LabelEpisode, source).
		OrderBy("seq", helix.OrderDesc).Limit(lim).
		ValueMap("seq", propContent, "actor", "happened_at", "consolidated_at", "outcome", "paths", "task")
}

// episodeCites is the citations of the log's page under a source: the
// concepts of the bundle that cite each note of the page, one row a
// (episode, concept) — the same page as episodeRows, read in the request.
func episodeCites(source helix.SourcePredicate, lim, bundle helix.ParamRef) *helix.Traversal {
	return helix.G().NWithLabelWhere(helixdb.LabelEpisode, source).
		OrderBy("seq", helix.OrderDesc).Limit(lim).
		Bind("e").Out(helixdb.EdgeCites).Where(helix.PredEq("bundle_id", bundle)).
		ProjectBindings(helix.ProjectNamedBinding("e", "seq", "episode"), helix.ProjectCurrentBinding(propPath, propPath))
}

// citedPaths groups the citation rows by episode, each episode's paths in
// path order.
func citedPaths(cites []Row, op string) (map[int64][]string, error) {
	paths := make(map[int64][]string)
	for i := range cites {
		id := cites[i].Int64("episode")
		paths[id] = append(paths[id], cites[i].Str(propPath))
		if err := cites[i].Err(); err != nil {
			return nil, fmt.Errorf("%s: %w", op, err)
		}
	}
	for id := range paths {
		slices.Sort(paths[id])
	}
	return paths, nil
}

// episodeStateOf is one row of the log as the console lists it.
func episodeStateOf(row Row) (EpisodeState, error) {
	s := EpisodeState{
		ID: row.Int64("seq"), Content: row.Str(propContent), Actor: row.Str("actor"),
		HappenedAt: row.Time("happened_at"), ConsolidatedAt: row.TimePtr("consolidated_at"),
		Outcome: row.Str("outcome"), CitedBy: []string{},
	}
	if paths := row.Strs("paths"); len(paths) > 0 {
		s.Paths = paths
	}
	s.Task = row.Str("task")
	return s, row.Err()
}

// attachCites puts each episode's citations on its row.
func attachCites(out []EpisodeState, paths map[int64][]string) {
	for i := range out {
		if cited := paths[out[i].ID]; len(cited) > 0 {
			out[i].CitedBy = cited
		}
	}
}

// ListEpisodeStates lists the newest episodes of the bundle that pass the
// filter, with their state and their citations, and how many pass it without
// the limit: one request, one snapshot for a page, the concepts that cite
// it and the count. The actor, the time and the waiting flag are the
// engine's, asked in the walk (logSource). The text is Go's: a substring
// is not a word, and the engine's index over an episode's content matches
// whole terms — so the notes behind the filter are walked newest first, in
// pages, and kept when the text is in them (episodeStatesWithText).
func (r *Repo) ListEpisodeStates(ctx context.Context, bundleID string, f EpisodeFilter, limit int) ([]EpisodeState, int, error) {
	if limit <= 0 {
		return nil, 0, nil
	}
	if needle := strings.ToLower(strings.TrimSpace(f.Text)); needle != "" {
		f.Text = ""
		return r.episodeStatesWithText(ctx, bundleID, f, needle, limit)
	}
	const op = "list episode states"
	q := helix.ReadQuery("episode_states")
	bundle := q.ParamString("_bundle", bundleID)
	source := logSource(bundle, q, f, 0)
	lim := q.ParamI64("limit", int64(limit))
	q.VarAs("rows", episodeRows(source, lim))
	q.VarAs("cites", episodeCites(source, lim, bundle))
	q.VarAs("total", helix.G().NWithLabelWhere(helixdb.LabelEpisode, source).Count())
	var raw map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("rows", "cites", "total"), &raw); err != nil {
		return nil, 0, opErr(op, err)
	}
	rows, err := Rows(raw["rows"])
	if err != nil {
		return nil, 0, fmt.Errorf("%s: %w", op, err)
	}
	cites, err := Rows(raw["cites"])
	if err != nil {
		return nil, 0, fmt.Errorf("%s: %w", op, err)
	}
	total, err := episodeCount(raw["total"], "total")
	if err != nil {
		return nil, 0, fmt.Errorf("%s: %w", op, err)
	}
	paths, err := citedPaths(cites, op)
	if err != nil {
		return nil, 0, err
	}
	out := make([]EpisodeState, len(rows))
	for i := range rows {
		if out[i], err = episodeStateOf(rows[i]); err != nil {
			return nil, 0, fmt.Errorf("%s: %w", op, err)
		}
	}
	attachCites(out, paths)
	return out, int(total), nil
}

// episodeStatesWithText is the log's page when a text is asked: the
// bundle's notes behind the filter are walked newest first, in pages of
// episodeWalk behind one bound, and a note is kept when needle — the text,
// lowercased — is in its content, lowercased: the console's rule. The walk
// reads to the end, so the total is every match; the page is the newest
// limit of them, and their citations are one request.
func (r *Repo) episodeStatesWithText(ctx context.Context, bundleID string, f EpisodeFilter, needle string, limit int) ([]EpisodeState, int, error) {
	const op = "list episode states"
	var page []EpisodeState
	total := 0
	var below int64
	for {
		q := helix.ReadQuery("episode_states_text")
		source := logSource(q.ParamString("_bundle", bundleID), q, f, below)
		var raw map[string]json.RawMessage
		if err := r.read(ctx, q.VarAs("rows", episodeRows(source, q.ParamI64("_walk", episodeWalk))).Returning("rows"), &raw); err != nil {
			return nil, 0, opErr(op, err)
		}
		rows, err := Rows(raw["rows"])
		if err != nil {
			return nil, 0, fmt.Errorf("%s: %w", op, err)
		}
		for i := range rows {
			s, err := episodeStateOf(rows[i])
			if err != nil {
				return nil, 0, fmt.Errorf("%s: %w", op, err)
			}
			if strings.Contains(strings.ToLower(s.Content), needle) {
				total++
				if len(page) < limit {
					page = append(page, s)
				}
			}
		}
		if len(rows) < episodeWalk {
			break
		}
		below = rows[len(rows)-1].Int64("seq")
	}
	if len(page) == 0 {
		return []EpisodeState{}, 0, nil
	}
	ids := make([]int64, len(page))
	for i := range page {
		ids[i] = page[i].ID
	}
	paths, err := r.CitedBy(ctx, bundleID, ids)
	if err != nil {
		return nil, 0, err
	}
	attachCites(page, paths)
	return page, total, nil
}
