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
	Changes         *Trend      `json:"changes"`
	Misses          *Trend      `json:"misses"`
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

// Trends is each number of Home beside last week's (0 days: the default; 1 to 31, as the misses bound theirs).
// One instant bounds the two windows: this one ends now, the last one ends where this one begins. With the
// setting of a database a base off, the home's store alone answers; with it on, every base's database is asked in
// turn — a batch of stores held at a time —, and the counts sum; the logs are the home's beside them (addHomeLogs).
// The token's restriction is each statement's filter. A read that fails ends the answer with its error, as one
// database's does.
func (s *Service) Trends(ctx context.Context, tok *store.Token, days int) (*TrendsView, error) {
	days, err := missesDays(days)
	if err != nil {
		return nil, err
	}
	until := time.Now()
	length := time.Duration(days) * 24 * time.Hour
	w := store.TrendWindow{LastFrom: until.Add(-2 * length), ThisFrom: until.Add(-length), ThisUntil: until}
	total := &store.TrendsCounts{}
	ask := func(repo store.Store) error {
		part, err := repo.Trends(ctx, w, tok.BundleIDs)
		if err != nil {
			return fmt.Errorf("the trends: %w", err)
		}
		total.Add(part)
		return nil
	}
	if s.baseStores == nil {
		if err := ask(s.repo); err != nil {
			return nil, err
		}
		return viewOf(days, w, total), nil
	}
	dbs, err := s.storesOfEveryBase(ctx, tok)
	if err != nil {
		return nil, err
	}
	if len(dbs.rows) == 0 {
		if err := ask(s.repo); err != nil {
			return nil, err
		}
		return viewOf(days, w, total), nil
	}
	if err := s.addHomeLogs(ctx, tok, w, total); err != nil {
		return nil, err
	}
	for start := 0; start < len(dbs.rows); start += maxHeldStores {
		batch, err := s.holdRows(ctx, dbs.rows[start:min(start+maxHeldStores, len(dbs.rows))], "trends")
		if err != nil {
			return nil, err
		}
		for _, repo := range batch.repos {
			if err := ask(repo); err != nil {
				batch.release()
				return nil, err
			}
		}
		batch.release()
	}
	return viewOf(days, w, total), nil
}

// addHomeLogs adds the home's counts of the logs to the bases': the query log is the home's alone — a search is
// logged there whatever base it asked — and the audit rows of the installation are the home's. Its concepts, its
// documents and its bundles are not added: a base's database holds its content, and the home's table of bundles is
// the registry, where every bundle would stand twice.
func (s *Service) addHomeLogs(ctx context.Context, tok *store.Token, w store.TrendWindow, total *store.TrendsCounts) error {
	home, err := s.repo.Trends(ctx, w, tok.BundleIDs)
	if err != nil {
		return fmt.Errorf("the trends: %w", err)
	}
	total.Misses[0] += home.Misses[0]
	total.Misses[1] += home.Misses[1]
	total.Changes[0] += home.Changes[0]
	total.Changes[1] += home.Changes[1]
	return nil
}

// viewOf is the counts as the route answers them: a pair where the store recorded last week, why where not.
func viewOf(days int, w store.TrendWindow, c *store.TrendsCounts) *TrendsView {
	pair := func(kind string, n [2]int) *Trend { return &Trend{Kind: kind, LastWeek: n[0], ThisWeek: n[1]} }
	why := func(s string) *Unanswered { return &Unanswered{Why: s} }
	return &TrendsView{
		Days:    days,
		Windows: TrendWindows{LastFrom: w.LastFrom, LastUntil: w.ThisFrom, ThisFrom: w.ThisFrom, ThisUntil: w.ThisUntil},
		Numbers: TrendsNumbers{
			Bundles:         pair(TrendState, c.Bundles),
			Concepts:        pair(TrendState, c.Concepts),
			NewDocuments:    pair(TrendEvents, c.Documents),
			Changes:         pair(TrendEvents, c.Changes),
			Misses:          pair(TrendEvents, c.Misses),
			Edges:           why(whyEdges),
			ChunksIndexed:   why(whyChunks),
			TasksOpen:       why(whyTasks),
			TasksInProgress: why(whyTasks),
			Stale:           why(whyStale),
			ExpiredLeases:   why(whyLeases),
		},
	}
}
