package store

// A window of the episodes' log: what the agents remembered between two
// times, waiting or consolidated.

import (
	"context"
	"fmt"
	"time"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// EpisodesInWindow returns up to limit episodes that happened at or after
// since and before until, oldest first, and the cursor of the next page, the
// last row's seq: unique, so no row that shares a millisecond with another
// is lost between pages. hasMore says a row of the window follows the page.
// after is the cursor of the page before (0: the first page); limit of zero
// or less is no rows; until is open at the zero time.
//
// The first page finds the window's first row by the binary search over the
// episodes' counter (seek.go); every page reads on `seq` after the cursor,
// one bound a page (doc.go, rule 1). bundleIDs is what the token may read
// (rule 3): the search reads a time and a seq alone, and the first row at
// or after since bounds the window for every bundle alike.
func (r *Repo) EpisodesInWindow(ctx context.Context, bundleIDs []string, since, until time.Time, after int64, limit int) (out []Episode, next int64, hasMore bool, err error) {
	out, next = []Episode{}, after
	if limit <= 0 {
		return out, next, false, nil
	}
	start := after
	if after <= 0 {
		first, ok, err := r.seekByTime(ctx, helixdb.LabelEpisode, "happened_at", Millis(since))
		if err != nil {
			return nil, 0, false, err
		}
		if !ok {
			return out, next, false, nil // no episode at or after since: the window is empty
		}
		start = first - 1 // the cursor is exclusive: the window's first row is the page's first
	}
	page := NewPage(helixdb.LabelEpisode).After("seq", start).Asc("seq").Limit(limit+1).
		Props("seq", propContent, "actor", "happened_at")
	if len(bundleIDs) > 0 {
		page.In("bundle_id", bundleIDs)
	}
	rows, err := r.Rows(ctx, page)
	if err != nil {
		return nil, 0, false, opErr("episodes in window", err)
	}
	kept := make([]Episode, 0, len(rows))
	for i := range rows {
		happened := rows[i].Time("happened_at")
		if !until.IsZero() && !happened.Before(until) {
			break // the first row at or after until ends the window; the zero time is no end
		}
		e := Episode{ID: rows[i].Int64("seq"), Content: rows[i].Str(propContent),
			Actor: rows[i].Str("actor"), HappenedAt: happened}
		if err := rows[i].Err(); err != nil {
			return nil, 0, false, fmt.Errorf("episodes in window: %w", err)
		}
		kept = append(kept, e)
	}
	hasMore = len(kept) > limit
	if len(kept) > limit {
		kept = kept[:limit]
	}
	if len(kept) > 0 {
		next = kept[len(kept)-1].ID
	}
	return kept, next, hasMore, nil
}
