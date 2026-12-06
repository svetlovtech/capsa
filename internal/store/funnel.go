package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// The funnel's two walks: what the console counts of a bundle's
// consolidation queue when the inbox's listing cannot — a page holds
// episodes with their text and is cut by a byte budget, so it says how many
// wait beyond it and not how old they are. The first walks the waiting
// episodes in id order — the oldest first — and reads `happened_at` alone: an
// episode's text never leaves the engine for the view. The second walks the
// audit rows of a mark back from the log's head and reads when, the detail's
// outcome and how many episodes it took out — identifiers and counters; the
// paths a mark names are never read. Both filters stand on equality indexes
// (`bundle_id`, `pending`, `action`) beside the range on `seq`, so no read
// is named by the server's diagnostics.

// FunnelPage is one page of the funnel's walks: what a request reads.
const FunnelPage = 1000

// FunnelAction is the audit row a mark leaves (Service.Consolidate).
const FunnelAction = "episode.consolidate"

// WaitingTicks walks a bundle's waiting episodes in id order — the oldest
// first: the id is taken inside the request that wrote the episode, so it
// never runs against happened_at — a page at a time, reading when each
// happened. The walk reads atRows episodes and one more to know whether the
// queue holds another: when it does, cut is true and the ticks answered are
// the oldest; a queue of exactly atRows is not cut.
func (r *Repo) WaitingTicks(ctx context.Context, bundleID string, atRows int) (out []time.Time, cut bool, err error) {
	out = []time.Time{}
	var after int64
	limit := max(atRows, 0)
	for len(out) <= limit {
		asked := min(FunnelPage, limit+1-len(out))
		rows, err := r.Rows(ctx, waitingPage(bundleID, after, asked))
		if err != nil {
			return nil, false, opErr("the funnel's waiting", err)
		}
		for i := range rows {
			out = append(out, rows[i].Time("happened_at"))
			after = rows[i].Int64("seq")
			if err := rows[i].Err(); err != nil {
				return nil, false, fmt.Errorf("the funnel's waiting: %w", err)
			}
		}
		if len(rows) < asked {
			break // the queue's end
		}
	}
	if len(out) > limit { // one more than the bound was read: a row is left out
		return out[:limit], true, nil
	}
	return out, false, nil
}

// waitingPage is one page of a bundle's waiting episodes in id order, under
// the last seq read — from the low end on the first page: the bound makes it
// an index-ordered read, stopped at its limit whatever the queue holds. The
// properties are the funnel's alone: `happened_at`, never `content`.
func waitingPage(bundleID string, after int64, asked int) *Page {
	return NewPage(helixdb.LabelEpisode).After("seq", after).Eq("bundle_id", bundleID).
		Where(helix.SourceEq("pending", true)).Asc("seq").Limit(asked).Props("seq", "happened_at")
}

// marksPage is one page of a bundle's marks, newest first, under the last seq
// read. The detail is read for its outcome and its episode count alone; the
// row's `path` is not asked.
func marksPage(bundleID string, before int64, asked int) *Page {
	return NewPage(helixdb.LabelAudit).Before("seq", before).Desc("seq").
		Eq("action", FunnelAction).Eq("bundle_id", bundleID).Limit(asked).Props("seq", "at", "detail")
}

// MarkTick is what the funnel reads of a mark's audit row: when, the outcome
// and how many episodes the mark took out — counted, never named.
type MarkTick struct {
	At       time.Time
	Outcome  string
	Episodes int
}

// MarkTicks walks a bundle's marks — the audit rows of `episode.consolidate`
// — back from the log's head to since, newest first, and no further than
// until, the day after the window: a mark of a later day — the request
// crossed midnight after the window was taken — is read and not counted. A
// mark that had nothing to mark writes no row, so it is not here. The walk
// ends at the first row older than since, or reads atRows marks and one more
// to know whether the log holds another — then cut is true and the rows
// answered are the newest; exactly atRows is not cut.
func (r *Repo) MarkTicks(ctx context.Context, bundleID string, since, until time.Time, atRows int) (out []MarkTick, cut bool, err error) {
	out = []MarkTick{}
	head, err := r.AuditHead(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("the funnel's marks: %w", err)
	}
	before := head + 1 // every row is at or under the head
	limit := max(atRows, 0)
	for len(out) <= limit {
		asked := min(FunnelPage, limit+1-len(out))
		rows, err := r.Rows(ctx, marksPage(bundleID, before, asked))
		if err != nil {
			return nil, false, opErr("the funnel's marks", err)
		}
		for i := range rows {
			t, err := markTick(&rows[i])
			if err != nil {
				return nil, false, err
			}
			before = rows[i].Int64("seq")
			if t.At.Before(since) {
				return out, false, nil // the first row older than the window
			}
			if !t.At.Before(until) {
				continue // a mark of a day after the window: counted nowhere, and not of the bound
			}
			out = append(out, t)
		}
		if len(rows) < asked {
			break // the log's end
		}
	}
	if len(out) > limit { // one more than the bound was read: a row is left out
		return out[:limit], true, nil
	}
	return out, false, nil
}

// markTick is one audit row as the funnel reads it. The detail is what
// Service.Consolidate wrote: identifiers — the paths, the task, the episodes
// — and the outcome; of it the outcome is kept and the episodes are counted.
func markTick(row *Row) (MarkTick, error) {
	t := MarkTick{At: row.Time("at")}
	var detail struct {
		Outcome  string  `json:"outcome"`
		Episodes []int64 `json:"episodes"`
	}
	if err := json.Unmarshal(row.JSON("detail"), &detail); err != nil {
		return MarkTick{}, fmt.Errorf("the funnel's marks: a row's detail: %w", err)
	}
	t.Outcome, t.Episodes = detail.Outcome, len(detail.Episodes)
	if err := row.Err(); err != nil {
		return MarkTick{}, fmt.Errorf("the funnel's marks: %w", err)
	}
	return t, nil
}
