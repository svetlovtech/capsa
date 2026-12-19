package service

import (
	"context"
	"fmt"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// The trend of Home's numbers: each number beside last week's — two windows of days back to back — from what the
// store records with a time, and never a number whose last week is not recorded.

// The kinds of a pair.
const (
	// TrendEvents is a count of events inside each window.
	TrendEvents = "events"
	// TrendState is a number as it stands at each window's end: now, and a week ago derived from what the store
	// records with a time.
	TrendState = "state"
)

// Trend is one number's pair: this week's and last week's, and how the pair was made.
type Trend struct {
	Kind     string `json:"kind"`
	ThisWeek int    `json:"this_week"`
	LastWeek int    `json:"last_week"`
}

// Unanswered is a number of Home whose last week the store cannot answer: why, in one line — the record it would
// need.
type Unanswered struct {
	Why string `json:"why"`
}

// Answered is one number of Home whose pair the store can answer as the log stands: the pair where it holds the whole
// of both windows, or — alone — the why naming what it lacks. The two never stand together.
type Answered struct {
	*Trend
	Why string `json:"why,omitempty"`
}

// TrendWindows are the two windows the route compared, so that a reader knows what stood beside what: the last
// one [LastFrom, LastUntil) and this one [ThisFrom, ThisUntil), back to back, of the same length.
type TrendWindows struct {
	LastFrom  time.Time `json:"last_from"`
	LastUntil time.Time `json:"last_until"`
	ThisFrom  time.Time `json:"this_from"`
	ThisUntil time.Time `json:"this_until"`
}

// TrendsNumbers is every number of Home: a pair where the store records last week, and why where it does not.
type TrendsNumbers struct {
	Bundles         *Trend      `json:"bundles"`
	Concepts        *Trend      `json:"concepts"`
	NewDocuments    *Trend      `json:"new_documents"`
	Misses          *Answered   `json:"misses"`
	Edges           *Unanswered `json:"edges"`
	ChunksIndexed   *Unanswered `json:"chunks_indexed"`
	TasksOpen       *Unanswered `json:"tasks_open"`
	TasksInProgress *Unanswered `json:"tasks_in_progress"`
	Stale           *Unanswered `json:"stale"`
	ExpiredLeases   *Unanswered `json:"expired_leases"`
}

// TrendsView is the answer of the trends: the window in days, the two windows' bounds, and every number of Home.
type TrendsView struct {
	Days    int           `json:"days"`
	Windows TrendWindows  `json:"windows"`
	Numbers TrendsNumbers `json:"numbers"`
}

// The numbers the store cannot answer, and the record each would need.
var (
	whyEdges  = "a link carries no time of its making: the edges of a week ago are not recorded"
	whyChunks = "a chunk's indexing carries no time: the indexed chunks of a week ago are not recorded"
	whyTasks  = "a task's status a week ago is not on its row: the transitions are in the change feed, a row a write, and the status at an instant is not one bounded read"
	whyStale  = "a stale concept is judged against its frontmatter of to-day: the instant each concept turned stale is not recorded"
	whyLeases = "a lease that ran out and was released leaves its times on no row: the leases that had run out a week ago are not recorded"
)

// whyMissesCut is the misses' why when the query log's retention is shorter than the two windows: a pruned log
// would count a part of a window as the whole.
func whyMissesCut(retention int) string {
	return fmt.Sprintf("the query log keeps %d days: a window beginning before them is not counted whole", retention)
}

// Trends is each number of Home beside last week's (0 days: the default; 1 to 31, as the misses bound theirs). One
// instant bounds the two windows: this one ends now, the last one ends where this one begins.
//
// The home's store is asked first and is the one source of two things: the registry's bundles and the logs — a
// search is logged in the home whatever base it asked —, each taken once. With the setting of a database a base
// off, or no base of the caller's in the registry, the home's store answers whole. With the setting on, every other
// database adds its concepts and its documents alone — a batch of stores held at a time —, and the counts sum; the
// home's concepts and documents join them when a base of the caller's lives there, and no other database's bundles
// row is added: the registry's copy is the count. A database that cannot be opened ends the answer with its error,
// for a trend's sum without a base is a number nobody can tell; so does a read that fails, as one database's does.
// The token's restriction is each statement's filter.
//
// The misses' pair is answered only when the query log keeps both windows whole — cfg.QueryLogRetentionDays days
// (0: every row) —, and is a why else.
func (s *Service) Trends(ctx context.Context, tok *store.Token, days int) (*TrendsView, error) {
	days, err := missesDays(days)
	if err != nil {
		return nil, err
	}
	until := time.Now()
	length := time.Duration(days) * 24 * time.Hour
	w := store.TrendWindow{LastFrom: until.Add(-2 * length), ThisFrom: until.Add(-length), ThisUntil: until}
	home, err := s.repo.Trends(ctx, w, tok.BundleIDs)
	if err != nil {
		return nil, fmt.Errorf("the trends: %w", err)
	}
	if s.baseStores == nil {
		return viewOf(days, w, home, s.cfg.QueryLogRetentionDays), nil
	}
	dbs, err := s.storesOfEveryBase(ctx, tok)
	if err != nil {
		return nil, err
	}
	if len(dbs.rows) == 0 {
		// No base of the caller's is in the registry: the home's store alone answers, as it always did.
		return viewOf(days, w, home, s.cfg.QueryLogRetentionDays), nil
	}
	total := &store.TrendsCounts{Bundles: home.Bundles, Misses: home.Misses}
	others := make([]store.BundleDatabase, 0, len(dbs.rows))
	for i := range dbs.rows {
		if dbs.rows[i].Database == "" {
			// A base of the caller's lives in the home: its concepts and its documents are the home's, counted once.
			total.Concepts, total.Documents = home.Concepts, home.Documents
			continue
		}
		others = append(others, dbs.rows[i])
	}
	for start := 0; start < len(others); start += maxHeldStores {
		batch, err := s.holdTrends(ctx, others[start:min(start+maxHeldStores, len(others))])
		if err != nil {
			return nil, fmt.Errorf("the trends: %w", err)
		}
		for _, repo := range batch.repos {
			part, err := repo.Trends(ctx, w, tok.BundleIDs)
			if err != nil {
				batch.release()
				return nil, fmt.Errorf("the trends: %w", err)
			}
			for i := range part.Concepts {
				total.Concepts[i] += part.Concepts[i]
				total.Documents[i] += part.Documents[i]
			}
		}
		batch.release()
	}
	return viewOf(days, w, total, s.cfg.QueryLogRetentionDays), nil
}

// holdTrends holds the stores of one batch of the registry's rows for the trends, as holdRows does for a search, but
// strict: a database that cannot be opened ends the read here with its error, the holds taken let go first. The
// search's rule — an answer with fewer hits is better than none — is its own, and no path of the search reads this.
func (s *Service) holdTrends(ctx context.Context, rows []store.BundleDatabase) (everyBase, error) {
	batch := everyBase{}
	for i := range rows {
		repo, done, err := s.holdStore(ctx, &rows[i].Bundle)
		if err != nil {
			batch.release()
			return everyBase{}, err
		}
		batch.repos = append(batch.repos, repo)
		batch.rows = append(batch.rows, rows[i])
		batch.holds = append(batch.holds, done)
	}
	return batch, nil
}

// viewOf is the counts as the route answers them: a pair where the store recorded last week, why where not. The
// misses' pair needs the query log to keep both windows whole: a retention (0: every row) shorter than the two
// windows leaves it a why.
func viewOf(days int, w store.TrendWindow, c *store.TrendsCounts, retention int) *TrendsView {
	pair := func(kind string, n [2]int) *Trend { return &Trend{Kind: kind, LastWeek: n[0], ThisWeek: n[1]} }
	why := func(s string) *Unanswered { return &Unanswered{Why: s} }
	misses := &Answered{Trend: pair(TrendEvents, c.Misses)}
	if retention > 0 && 2*days > retention {
		misses = &Answered{Why: whyMissesCut(retention)}
	}
	return &TrendsView{
		Days:    days,
		Windows: TrendWindows{LastFrom: w.LastFrom, LastUntil: w.ThisFrom, ThisFrom: w.ThisFrom, ThisUntil: w.ThisUntil},
		Numbers: TrendsNumbers{
			Bundles:         pair(TrendState, c.Bundles),
			Concepts:        pair(TrendState, c.Concepts),
			NewDocuments:    pair(TrendEvents, c.Documents),
			Misses:          misses,
			Edges:           why(whyEdges),
			ChunksIndexed:   why(whyChunks),
			TasksOpen:       why(whyTasks),
			TasksInProgress: why(whyTasks),
			Stale:           why(whyStale),
			ExpiredLeases:   why(whyLeases),
		},
	}
}
