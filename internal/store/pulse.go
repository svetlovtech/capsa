package store

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// The pulse's two walks: what the console counts when its two listings do
// not hold a month of the change feed and of the query log. Each walks
// newest first, a page at a time, and stops at the first row older than its
// window — so the window alone is read, whatever the log holds before it.
// Each answers identifiers and counters only, and the query log's page asks
// for no `query` property: a query's text never leaves the engine for this
// view (TestPulseQueriesPageAsksForNoQuery pins it).

// PulsePage is one page of the pulse's walks: the fold's page, which costs
// its rows and not the label.
const PulsePage = 1000

// ChangeTick is what the pulse reads of an audit row: when, the kind and
// whose write it was — a token's name, an identifier, never content — the
// feed's row without its path.
type ChangeTick struct {
	At    time.Time
	Kind  string
	Actor string
}

// ChangeKinds is the feed's kinds, in the feed's own order: the order the
// console stacks them in.
func ChangeKinds() []string { return slices.Clone(changeActions) }

// ChangeTicks walks the change feed back from its head to since: the rows
// the feed shows (its kinds; a write that changed something), of the given
// bundles only — none given, every bundle; given, a row of another bundle,
// or of none, never appears, as in the feed. Newest first. The walk ends at
// the first row older than since, or at atRows rows — then cut is true and
// the rows answered are the newest.
func (r *Repo) ChangeTicks(ctx context.Context, since time.Time, bundleIDs []string, atRows int) (out []ChangeTick, cut bool, err error) {
	out = []ChangeTick{}
	head, err := r.AuditHead(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("the pulse's changes: %w", err)
	}
	before := head + 1 // every row is at or under the head
	for len(out) < atRows {
		asked := min(PulsePage, atRows-len(out))
		page := NewPage(helixdb.LabelAudit).Before("seq", before).Desc("seq").Where(changedVisible).
			In("action", changeActions).Limit(asked).Props("seq", "at", "action", "actor")
		if len(bundleIDs) > 0 {
			page.In("bundle_id", bundleIDs)
		}
		rows, err := r.Rows(ctx, page)
		if err != nil {
			return nil, false, opErr("the pulse's changes", err)
		}
		for i := range rows {
			t := ChangeTick{At: rows[i].Time("at"), Kind: rows[i].Str("action"), Actor: rows[i].Str("actor")}
			if err := rows[i].Err(); err != nil {
				return nil, false, fmt.Errorf("the pulse's changes: %w", err)
			}
			before = rows[i].Int64("seq")
			if t.At.Before(since) {
				return out, false, nil // the first row older than the window
			}
			out = append(out, t)
		}
		if len(rows) < asked {
			break // the log's end
		}
	}
	return out, len(out) >= atRows, nil
}

// QueryTick is what the pulse reads of a query-log row: when, the latency,
// the result count and the bundle searched ("" for every bundle). Never the
// query's text.
type QueryTick struct {
	At        time.Time
	LatencyMs int
	Results   int
	BundleID  string
}

// pulseQueriesPage is one page of the query log newest first, by `nid` — the
// node's own id, which does not tie as `at` does: the first page from the
// low end as RecentQueries reads it, the next ones under the last id read.
// The properties are the pulse's alone: `query` is not among them.
func pulseQueriesPage(before int64, asked int) *Page {
	page := NewPage(helixdb.LabelQueryLog).Desc("nid").Limit(asked).
		Props("nid", "at", "latency_ms", "results", "bundle")
	if before == 0 {
		return page.After("nid", int64(-1)) // the bound is below the smallest id a node has
	}
	return page.Before("nid", before)
}

// QueryTicks walks the query log back from its newest row to since, of the
// given bundles only: none given, every row; given, a row that searched one
// of them and never a row that searched every bundle — the restriction is
// cut in Go, here where the log's `bundle` has no equality index. Newest
// first. The walk ends at the first row older than since, or when it has
// read atRows rows — a row of another bundle is read and not kept, and is
// of that number: the bound is on what is read, so a sparse restriction
// costs the walk no more requests than a dense one. Then cut is true and the
// rows answered are the newest.
func (r *Repo) QueryTicks(ctx context.Context, since time.Time, bundleIDs []string, atRows int) (out []QueryTick, cut bool, err error) {
	out = []QueryTick{}
	var before int64
	read := 0 // every row the walk read, kept or not
	for len(out) < atRows && read < atRows {
		asked := min(PulsePage, atRows-read)
		rows, err := r.Rows(ctx, pulseQueriesPage(before, asked))
		if err != nil {
			return nil, false, opErr("the pulse's queries", err)
		}
		kept, ended, last, err := pulseTicksOf(rows, since, bundleIDs)
		if err != nil {
			return nil, false, err
		}
		out = append(out, kept...)
		before = last
		read += len(rows)
		if ended {
			return out, false, nil // the first row older than the window
		}
		if len(rows) < asked {
			break // the log's end
		}
	}
	return out, len(out) >= atRows || read >= atRows, nil
}

// pulseTicksOf reads one page of the walk, newest first: the rows of the
// window (none older than since) that searched one of the bundles asked are
// the ones kept — none asked keeps every row; the others are read and left.
// It answers the id of the last row read (the walk's next bound) and whether
// the walk ends in this page: a row older than the window does, behind the
// rows kept before it.
func pulseTicksOf(rows []Row, since time.Time, bundleIDs []string) (kept []QueryTick, ended bool, last int64, err error) {
	for i := range rows {
		t := QueryTick{At: rows[i].Time("at"), LatencyMs: rows[i].Int("latency_ms"), Results: rows[i].Int("results")}
		if rows[i].Has("bundle") {
			t.BundleID = rows[i].Str("bundle")
		}
		if err := rows[i].Err(); err != nil {
			return nil, false, 0, fmt.Errorf("the pulse's queries: %w", err)
		}
		last = rows[i].Int64("nid")
		if t.At.Before(since) {
			return nil, true, last, nil // the first row older than the window
		}
		if len(bundleIDs) > 0 && !slices.Contains(bundleIDs, t.BundleID) {
			continue
		}
		kept = append(kept, t)
	}
	return kept, false, last, nil
}
