package service

// The query log: folded, pruned and read by page

import (
	"context"
	"log/slog"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// Stats' fold of the query log: a page of statsFoldRows rows while a page
// comes back full, at most statsFoldPages. The janitor's pass folds the
// log's bulk; this one keeps the fold moving between two passes. It does
// not make a backlog cheap: the statistics walk every unfolded row — Stats
// is 5.3 s over 100,000 of them and 4.8 ms once they are folded
// (2026-12-05) — so the janitor's pass is what clears one.
const (
	statsFoldRows  = 100
	statsFoldPages = 5
)

// queryLog is the query log: folded, pruned and read by page. It holds what its eight methods read — the home's
// store, the logger and the one interface of its one cross (querylog_misses.go) — and nothing of it is *Service.
type queryLog struct {
	repo    store.Store
	logger  *slog.Logger
	bundles bundleFilterer
}

// newQueryLog makes the query log over the home's store, the logger and the service behind its one interface.
func newQueryLog(repo store.Store, logger *slog.Logger, bundles bundleFilterer) *queryLog {
	return &queryLog{repo: repo, logger: logger, bundles: bundles}
}

// FoldQueryLog folds at most limit rows of the query log into its counters
// and returns how many it took — the janitor's pass. Rows younger than the
// store's grace stay for the next page.
func (q *queryLog) FoldQueryLog(ctx context.Context, limit int) (int, error) {
	n, err := q.repo.FoldQueryLog(ctx, limit, time.Now())
	if err != nil {
		return 0, wrap("the query log's fold", err)
	}
	return n, nil
}

// FoldQueryLog is the query log's method, reached through the service.
func (s *Service) FoldQueryLog(ctx context.Context, limit int) (int, error) {
	return s.queryLog.FoldQueryLog(ctx, limit)
}

// prunePages bounds a pass of the retention: pages of
// store.QueryLogPrunePage rows while one comes back full, at most this many.
const prunePages = 10

// PruneQueryLog deletes the query log's rows older than before — folded
// rows only, the store's rule — and returns how many it deleted: the
// janitor's retention.
func (q *queryLog) PruneQueryLog(ctx context.Context, before time.Time) (int, error) {
	deleted := 0
	for range prunePages {
		n, err := q.repo.PruneQueryLog(ctx, before, store.QueryLogPrunePage)
		if err != nil {
			return deleted, wrap("the query log's prune", err)
		}
		deleted += n
		if n < store.QueryLogPrunePage {
			break
		}
	}
	return deleted, nil
}

// PruneQueryLog is the query log's method, reached through the service.
func (s *Service) PruneQueryLog(ctx context.Context, before time.Time) (int, error) {
	return s.queryLog.PruneQueryLog(ctx, before)
}

// foldQueryLogAt is Stats' fold, on the clock it is given. It never fails
// Stats: with nothing folded the statistics are read off the unfolded tail,
// and a fold that fails is logged.
func (q *queryLog) foldQueryLogAt(ctx context.Context, now time.Time) {
	for page := range statsFoldPages {
		n, err := q.repo.FoldQueryLog(ctx, statsFoldRows, now)
		if err != nil {
			q.logger.Warn("capsa: the query log's fold failed", "page", page, "error", err)
			return
		}
		if n < statsFoldRows {
			return
		}
	}
}

// RecentQueries returns the newest logged searches (the admin log view).
func (q *queryLog) RecentQueries(ctx context.Context, limit int) ([]store.QueryLogEntry, error) {
	queries, err := q.repo.RecentQueries(ctx, min(max(limit, 1), 1000))
	return queries, wrap("recent queries", err)
}

// RecentQueries is the query log's method, reached through the service.
func (s *Service) RecentQueries(ctx context.Context, limit int) ([]store.QueryLogEntry, error) {
	return s.queryLog.RecentQueries(ctx, limit)
}

// QueryPage is one page of the query log, newest first, with the cursor of
// the next page: the last row's id when more follow, 0 at the end.
type QueryPage struct {
	Queries []store.QueryLogEntry `json:"queries"`
	Next    int64                 `json:"next"`
	HasMore bool                  `json:"has_more"`
}

// Queries returns the newest logged searches, newest first — below the id
// before when it is above zero — of one tool and one mode when named. The
// log carries no bundle, so nothing filters by one.
func (q *queryLog) Queries(ctx context.Context, before int64, tool, mode string, limit int) (*QueryPage, error) {
	limit = feedLimit(limit)
	rows, err := q.repo.QueriesBefore(ctx, before, tool, mode, limit+1)
	if err != nil {
		return nil, wrap("queries", err)
	}
	page := &QueryPage{Queries: []store.QueryLogEntry{}}
	if len(rows) > limit {
		rows, page.HasMore = rows[:limit], true
	}
	page.Queries = rows
	if page.HasMore {
		page.Next = rows[len(rows)-1].ID
	}
	return page, nil
}

// Queries is the query log's method, reached through the service.
func (s *Service) Queries(ctx context.Context, before int64, tool, mode string, limit int) (*QueryPage, error) {
	return s.queryLog.Queries(ctx, before, tool, mode, limit)
}

// QueryByID is one logged search by its id: what a history row re-runs
// from. ErrNotFound when no row has the id.
func (q *queryLog) QueryByID(ctx context.Context, id int64) (store.QueryLogEntry, error) {
	entry, err := q.repo.QueryByID(ctx, id)
	return entry, wrap("query by id", err)
}

// QueryByID is the query log's method, reached through the service.
func (s *Service) QueryByID(ctx context.Context, id int64) (store.QueryLogEntry, error) {
	return s.queryLog.QueryByID(ctx, id)
}
