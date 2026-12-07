package store

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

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
		ValueMap("seq", propContent, "actor", "happened_at", "consolidated_at", "outcome"))
	q.VarAs("cites", helix.G().NWithLabelWhere(helixdb.LabelEpisode, source).
		OrderBy("seq", helix.OrderDesc).Limit(lim).
		Bind("e").Out(helixdb.EdgeCites).Where(helix.PredEq("bundle_id", bundle)).
		ProjectBindings(helix.ProjectNamedBinding("e", "seq", "episode"), helix.ProjectCurrentBinding(propPath, propPath)))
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
		paths[id] = append(paths[id], cites[i].Str(propPath))
		if err := cites[i].Err(); err != nil {
			return nil, fmt.Errorf("list episode states: %w", err)
		}
	}
	out := make([]EpisodeState, len(rows))
	for i := range rows {
		s := EpisodeState{
			ID: rows[i].Int64("seq"), Content: rows[i].Str(propContent), Actor: rows[i].Str("actor"),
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
