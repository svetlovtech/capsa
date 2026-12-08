package store

// The console's page of the episodes' log inside a window — through the
// seek, never from the head.

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// EpisodeLogInWindow is the console's page of the log inside a window: the
// rows that happened at or after since and, until being set, at or before
// it, behind the filter, newest first, cut to limit below the cursor after
// (0: from the window's newest row); total is every row of the window behind
// the filter, without the limit; next is the cursor of the page that
// follows — the page's oldest row, 0 when no row of the window is below it.
// Each row is an EpisodeState, its citations with it, as the route answers
// it. limit of zero or less is no rows.
//
// The window is opened by the seek over the counter (seek.go): one seek
// finds its first row, another — when until is set — the first row after
// it, and the window's rows are then read in ONE request on `seq` above the
// window's floor, to the span of the counter between the two (doc.go, rule
// 1: one bound). Nothing walks from the head, so the page costs the
// window's width and not its position in the log. The seeks and the read
// are three requests and no snapshot spans them, so the window is by each
// row's own time — checked in this package over the rows read — and the
// filters are Go's too: the actor, the waiting flag and the text. The read
// stops at the window's end whatever they cut; the totals are counted over
// the same rows, once a page, and the citations are one request more.
//
// bundleIDs is what the token may read: given, only the episodes of those
// bundles appear, and only the concepts of those bundles are cited — never
// one of a foreign bundle; none given, every bundle's do (rule 3). The
// restriction is Go's here, not the request's: in the request it keeps the
// walk going past the window until the limit's rows of those bundles pass —
// the position's cost again. Another bundle's rows are read with the
// window's and dropped in this package, before anything is answered. The
// seeks are over the whole label and read a time and a seq alone.
//
//nolint:gocritic // hugeParam: an EpisodeFilter travels by value everywhere, as the frozen signatures take it
func (r *Repo) EpisodeLogInWindow(ctx context.Context, bundleIDs []string, since, until time.Time, f EpisodeFilter, after int64, limit int) (out []EpisodeState, total int, next int64, err error) {
	out = []EpisodeState{}
	if limit <= 0 {
		return out, 0, 0, nil
	}
	const op = "episode log in window"
	var floor int64 // the cursor is exclusive: the window's first row is read
	if !since.IsZero() {
		first, ok, err := r.seekByTime(ctx, helixdb.LabelEpisode, "happened_at", Millis(since))
		if err != nil {
			return nil, 0, 0, err
		}
		if !ok {
			return out, 0, 0, nil // no episode at or after since: the window is empty
		}
		floor = first - 1
	}
	var ceiling int64 // the first row at or after until and a millisecond; 0: the window runs to the log's end
	var span int
	if !until.IsZero() {
		first, ok, err := r.seekByTime(ctx, helixdb.LabelEpisode, "happened_at", Millis(until)+1)
		if err != nil {
			return nil, 0, 0, err
		}
		if ok {
			ceiling = first
			if span = int(first - floor - 1); span <= 0 {
				return out, 0, 0, nil // the first row after until is the window's first: nothing is between
			}
		}
	}
	page := NewPage(helixdb.LabelEpisode).After("seq", floor).Asc("seq").
		Props("seq", "bundle_id", propContent, "actor", "happened_at", "consolidated_at", "outcome", "paths", "task", "pending")
	if ceiling > 0 {
		page.Limit(span) // up to the first row after the window — a bound on the read, not on the cut (statesInWindow)
	}
	rows, err := r.Rows(ctx, page)
	if err != nil {
		return nil, 0, 0, opErr(op, err)
	}
	kept, err := statesInWindow(rows, bundleIDs, since, until, f)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("%s: %w", op, err)
	}
	total = len(kept)
	// The page is the newest limit rows below the cursor, newest first.
	end := len(kept)
	if after > 0 {
		end, _ = slices.BinarySearchFunc(kept, after, func(s EpisodeState, at int64) int { return cmp.Compare(s.ID, at) })
	}
	for i := max(end-limit, 0); i < end; i++ {
		out = append(out, kept[i])
	}
	slices.Reverse(out)
	if end > limit {
		next = kept[end-limit].ID
	}
	if len(out) > 0 {
		ids := make([]int64, len(out))
		for i := range out {
			ids[i] = out[i].ID
		}
		paths, err := r.citedByIn(ctx, bundleIDs, ids)
		if err != nil {
			return nil, 0, 0, err
		}
		attachCites(out, paths)
	}
	return out, total, next, nil
}

// statesInWindow cuts what one read of the log answered — its rows in seq
// order — to the window's rows behind the filter, oldest first: the page is
// cut from them and the total is their count. The window is by each row's
// own time. The seeks and the read are separate requests: an episode
// written after the upper seek, above until, is in the read when that seek
// found no ceiling to limit it, and after a step of the server's clock a row
// that happened before since stands above the floor — neither is kept. The
// bundle restriction, the actor and the waiting flag cut as the engine's
// predicates did, and the text is the console's rule: a case-insensitive
// substring.
//
//nolint:gocritic // hugeParam: an EpisodeFilter travels by value everywhere, as the frozen signatures take it
func statesInWindow(rows []Row, bundleIDs []string, since, until time.Time, f EpisodeFilter) ([]EpisodeState, error) {
	needle := strings.ToLower(strings.TrimSpace(f.Text))
	allowed := make(map[string]bool, len(bundleIDs))
	for _, id := range bundleIDs {
		allowed[id] = true
	}
	kept := make([]EpisodeState, 0, len(rows))
	for i := range rows {
		if !inWindow(rows[i], since, until) {
			continue // outside the window by its own time, whatever the seeks found
		}
		if len(allowed) > 0 && !allowed[rows[i].Str("bundle_id")] {
			continue // another bundle's row: read with the window's, never answered
		}
		if f.Actor != "" && rows[i].Str("actor") != f.Actor {
			continue
		}
		if f.Waiting && !rows[i].Bool("pending") {
			continue
		}
		s, err := episodeStateOf(rows[i])
		if err != nil {
			return nil, err
		}
		if needle != "" && !strings.Contains(strings.ToLower(s.Content), needle) {
			continue
		}
		kept = append(kept, s)
	}
	return kept, nil
}

// inWindow says whether a row of the log happened inside the window: at or
// after since and, until being set, at or before it — both bounds inclusive,
// compared in milliseconds, as the engine compares them.
func inWindow(row Row, since, until time.Time) bool {
	at := row.Int64("happened_at")
	return (since.IsZero() || at >= Millis(since)) && (until.IsZero() || at <= Millis(until))
}

// citedByIn is CitedBy over the bundles of a list: the paths of the concepts
// of those bundles that cite each of the ids. None given, every bundle's.
func (r *Repo) citedByIn(ctx context.Context, bundleIDs []string, ids []int64) (map[int64][]string, error) {
	out := make(map[int64][]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	const op = "cited by"
	q := helix.ReadQuery("cited_by_in")
	source := []helix.SourcePredicate{helix.SourceIsIn("seq", q.ParamArray("_ids", ids, helix.ParamTypeI64()))}
	t := helix.G()
	if len(bundleIDs) > 0 {
		bundles := q.ParamArray("_bundles", bundleIDs, helix.ParamTypeString())
		source = append(source, helix.SourceIsIn("bundle_id", bundles))
		t = t.NWithLabelWhere(helixdb.LabelEpisode, helix.SourceAnd(source...)).Bind("e").Out(helixdb.EdgeCites).
			Where(helix.PredIsIn("bundle_id", bundles))
	} else {
		t = t.NWithLabelWhere(helixdb.LabelEpisode, helix.SourceAnd(source...)).Bind("e").Out(helixdb.EdgeCites)
	}
	q.VarAs("cites", t.ProjectBindings(
		helix.ProjectNamedBinding("e", "seq", "episode"),
		helix.ProjectCurrentBinding(propPath, propPath),
	))
	var raw map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("cites"), &raw); err != nil {
		return nil, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	cites, err := Rows(raw["cites"])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	return citedPaths(cites, op)
}
