package service

// The query log: folded, pruned and read by page

import (
	"context"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// Stats' fold of the query log: a page of statsFoldRows rows while a page
// comes back full, at most statsFoldPages. The janitor's pass folds the
// log's bulk (store.QueryLogFoldPage a pass); this one keeps the fold
// moving between two passes. It does not make a backlog cheap: the
// statistics walk every unfolded row — Stats is 5.3 s over 100,000 of them
// and 4.8 ms once they are folded (2026-12-05,
// BenchmarkH1StatsAfterFold) — so the janitor's pass is what clears one. A
// page of this size is 12.6 / 16.6 ms p50 / p95 behind 10,000 rows
// (BenchmarkH1FoldSmall): its requests more than its rows.
const (
	statsFoldRows  = 100
	statsFoldPages = 5
)

// FoldQueryLog folds at most limit rows of the query log into its counters
// and returns how many it took — the janitor's pass. Rows younger than the
// store's grace stay for the next page, and a page that landed already is
// 0 rows and no error.
func (s *Service) FoldQueryLog(ctx context.Context, limit int) (int, error) {
	n, err := s.repo.FoldQueryLog(ctx, limit, time.Now())
	if err != nil {
		return 0, wrap("the query log's fold", err)
	}
	return n, nil
}

// prunePages bounds a pass of the retention: pages of
// store.QueryLogPrunePage rows while one comes back full, at most this
// many — ten thousand rows a pass.
const prunePages = 10

// PruneQueryLog deletes the query log's rows older than before — folded
// rows only, the store's rule — and returns how many it deleted: the
// janitor's retention. A pass takes at most prunePages pages; the rest is
// the next pass's.
func (s *Service) PruneQueryLog(ctx context.Context, before time.Time) (int, error) {
	deleted := 0
	for range prunePages {
		n, err := s.repo.PruneQueryLog(ctx, before, store.QueryLogPrunePage)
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

// foldQueryLogAt is Stats' fold, on the clock it is given. It never fails
// Stats: with nothing folded the statistics are read off the unfolded tail,
// and a fold that fails is logged — by the error, which carries a code.
func (s *Service) foldQueryLogAt(ctx context.Context, now time.Time) {
	for page := range statsFoldPages {
		n, err := s.repo.FoldQueryLog(ctx, statsFoldRows, now)
		if err != nil {
			s.logger.Warn("capsa: the query log's fold failed", "page", page, "error", err)
			return
		}
		if n < statsFoldRows {
			return
		}
	}
}

// RecentQueries returns the newest logged searches (the admin log view).
func (s *Service) RecentQueries(ctx context.Context, limit int) ([]store.QueryLogEntry, error) {
	queries, err := s.repo.RecentQueries(ctx, min(max(limit, 1), 1000))
	return queries, wrap("recent queries", err)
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
// log carries no bundle, so nothing filters by one. limit as on the feed.
func (s *Service) Queries(ctx context.Context, before int64, tool, mode string, limit int) (*QueryPage, error) {
	limit = feedLimit(limit)
	rows, err := s.repo.QueriesBefore(ctx, before, tool, mode, limit+1)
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

// QueryByID is one logged search by its id: what a history row re-runs
// from, read by its number. ErrNotFound when no row has the id.
func (s *Service) QueryByID(ctx context.Context, id int64) (store.QueryLogEntry, error) {
	entry, err := s.repo.QueryByID(ctx, id)
	return entry, wrap("query by id", err)
}
