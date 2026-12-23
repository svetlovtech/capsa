package service

// What the agents asked and did not find: one read of the query log's rows

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// The window of the list is bounded: a row folded is still a row, and the prune takes one after the retention,
// so a window longer than a month would be cut by it without saying so.
const (
	MinMissesDays     = 1
	DefaultMissesDays = 7
	MaxMissesDays     = 31
	// DefaultMissesLimit and MaxMissesLimit bound a page of the list.
	DefaultMissesLimit = 20
	MaxMissesLimit     = 100
)

// ErrInvalidMissesDays marks a number of days outside MinMissesDays and MaxMissesDays.
var ErrInvalidMissesDays = errors.New("capsa: days must be from 1 to 31")

// QueryMissView is one line of the list as the routes answer it: the words, the base by its slug — absent when
// every base was searched —, the tool and the mode, how often the words were asked in the window, what the newest
// ask answered and when the first and the last were, and the id of the newest ask — `entry`, what a keep of the
// reviewed set sends, and where the service reads the question, the base, the tool and the mode from. A line
// whose base no longer exists is not a search of every base: it names none and says so by BundleGone. Nothing
// else of a logged search is in it: no token's id, no hit, no latency.
type QueryMissView struct {
	Query         string    `json:"query"`
	Bundle        string    `json:"bundle,omitempty"`
	BundleGone    bool      `json:"bundle_gone,omitempty"`
	Tool          string    `json:"tool"`
	Mode          string    `json:"mode"`
	Times         int       `json:"times"`
	Results       int       `json:"results"`
	TopScore      *float32  `json:"top_score"`
	LowConfidence *bool     `json:"low_confidence,omitempty"`
	FirstAt       time.Time `json:"first_at"`
	LastAt        time.Time `json:"last_at"`
	Entry         int64     `json:"entry"`
}

// QueryAttempts is the counts by attempt as the routes answer them: every search of the window and of the
// caller's reach, each ask of its own — the figure Searches of the list already counts — whatever line its
// words are a word of. Searches is the denominator. Empty is the asks that answered no hit; Weak is the asks
// that found something and that the search's own signal marks. EmptyRate and WeakRate are their shares of the
// denominator, at three decimals, and zero when the denominator is. Recovered is the searches with hits whose
// previous attempt in the window — the same words, base, tool and mode, by time — was empty, once a search: a
// later result can reflect changed filters and does not prove relevance. WeakBy names the row's signal that
// marks an ask weak — the log's low_confidence, never a threshold of this read's; a row logged before the
// signal was kept is weak by no signal and is not counted weak.
type QueryAttempts struct {
	Searches  int     `json:"searches"`
	Empty     int     `json:"empty"`
	Weak      int     `json:"weak"`
	EmptyRate float64 `json:"empty_rate"`
	WeakRate  float64 `json:"weak_rate"`
	Recovered int     `json:"recovered"`
	WeakBy    string  `json:"weak_by"`
}

// QueryMisses is one read of the list. Days is the window read, and From and Until are its ends, [From, Until):
// the first page's read takes Until once and fixes it there, and every page after is read in the same window.
// Since is the oldest row the window holds — nil when it holds none — and says when a retention shorter than the
// window cut it. Searches is every logged search of the window and of the caller's reach; Empty and Weak are
// the searches behind the lines of the list, how often each was asked; Words is the count of the list's lines in
// the window — a page is some of them. Attempts is the same window counted by ask, beside the list and its
// lines. NextCursor continues the page; empty at the end.
type QueryMisses struct {
	Days       int             `json:"days"`
	From       time.Time       `json:"from"`
	Until      time.Time       `json:"until"`
	Since      *time.Time      `json:"since"`
	Searches   int             `json:"searches"`
	Empty      int             `json:"empty"`
	Weak       int             `json:"weak"`
	Words      int             `json:"words"`
	Attempts   QueryAttempts   `json:"attempts"`
	Rows       []QueryMissView `json:"rows"`
	NextCursor string          `json:"next_cursor"`
}

// weakBySignal is what WeakBy names: the logged search's own signal, kept on the row.
const weakBySignal = "low_confidence"

// missCursorLife is how long a cursor is read: a page is asked for again within the day, and a cursor older
// than that is one of a window that has moved on.
const missCursorLife = 24 * time.Hour

// queryMissCursor is the cursor as it travels: where the page stopped and the window it was read in, both of
// its ends, so the next page is of the same window and the same order.
type queryMissCursor struct {
	After store.QueryMissCursor `json:"after"`
	Days  int                   `json:"days"`
	From  time.Time             `json:"from"`
	Until time.Time             `json:"until"`
}

// missEnd is the end a first page's read fixes: the read's instant, rounded up to the log's millisecond. The
// log rounds a row's instant to its millisecond, so every search logged before the read is inside the window,
// and one logged in the read's own millisecond may stand on a page after it.
func missEnd(now time.Time) time.Time {
	now = now.UTC()
	end := now.Truncate(time.Millisecond)
	if !end.Equal(now) {
		end = end.Add(time.Millisecond)
	}
	return end
}

// missWindow is the window a page is read in: [From, Until).
type missWindow struct {
	From, Until time.Time
}

// of says whether the window is one of days: its ends exactly as many days apart.
func (w missWindow) of(days int) bool {
	return w.Until.Sub(w.From) == time.Duration(days)*24*time.Hour
}

// bundleFilterer answers the bases a read of the misses is narrowed to: the service's feedBundle. The query log asks
// for that one method.
type bundleFilterer interface {
	feedBundle(ctx context.Context, tok *store.Token, bundle string) ([]string, error)
}

// QueryMisses is what the agents asked and did not find over the last days (0: the default; 1 to 31), one page of
// at most limit rows (0: the default) after a cursor. A bundle named narrows the list and the counts to it —
// ErrNoBundle for an unknown one and for one outside the caller's reach, alike — and none named is every base the
// caller may read: the reach is the statement's filter. Weak is the search's own signal on the row, never a
// threshold of this read's; a row logged before the signal was kept is on the list by an empty ask alone.
func (q *queryLog) QueryMisses(ctx context.Context, tok *store.Token, days int, bundle, cursor string, limit int) (*QueryMisses, error) {
	days, err := missesDays(days)
	if err != nil {
		return nil, err
	}
	// One instant for the read. The first page takes the window's end from it, and every page after is read in
	// the window its cursor carries.
	now := time.Now()
	after, window, err := missesCursor(cursor, days, now)
	if err != nil {
		return nil, err
	}
	if window.From.IsZero() {
		until := missEnd(now)
		window = missWindow{From: until.Add(-time.Duration(days) * 24 * time.Hour), Until: until}
	}
	bundleIDs, err := q.bundles.feedBundle(ctx, tok, bundle)
	if err != nil {
		return nil, err
	}
	asked, err := q.repo.QueryMisses(ctx, window.From, window.Until, bundleIDs, after, missesLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("query misses: %w", err)
	}
	out := &QueryMisses{Days: days, From: window.From, Until: window.Until, Since: asked.Since, Searches: asked.Searches, Empty: asked.Empty, Weak: asked.Weak, Words: asked.Words,
		Attempts: attemptsOf(asked.Attempts), Rows: make([]QueryMissView, 0, len(asked.Rows))}
	names, err := q.missNames(ctx, asked.Rows)
	if err != nil {
		return nil, err
	}
	for i := range asked.Rows {
		row := &asked.Rows[i]
		view := QueryMissView{Query: row.Query, Tool: row.Tool, Mode: row.Mode, Times: row.Times, Results: row.Results, TopScore: row.TopScore,
			LowConfidence: row.LowConfidence, FirstAt: row.FirstAt, LastAt: row.LastAt, Entry: row.Entry}
		// A base no longer in the registry names no slug: the line is of a deleted base, not of every base. The
		// cursor keeps the base's id, so the pages go on by the same key.
		if view.Bundle = names[row.BundleID]; row.BundleID != "" && view.Bundle == "" {
			view.BundleGone = true
		}
		out.Rows = append(out.Rows, view)
	}
	if asked.More {
		raw, _ := json.Marshal(queryMissCursor{After: asked.Rows[len(asked.Rows)-1].Cursor(), Days: days, From: window.From, Until: window.Until})
		out.NextCursor = base64.RawURLEncoding.EncodeToString(raw)
	}
	return out, nil
}

// QueryMisses is the query log's method, reached through the service.
func (s *Service) QueryMisses(ctx context.Context, tok *store.Token, days int, bundle, cursor string, limit int) (*QueryMisses, error) {
	return s.queryLog.QueryMisses(ctx, tok, days, bundle, cursor, limit)
}

// missNames answers the slugs of the bases a page's rows searched, once: a row of every base (an empty id)
// names none, and a base that is gone is not answered.
func (q *queryLog) missNames(ctx context.Context, rows []store.QueryMiss) (map[string]string, error) {
	ids := make([]string, 0, len(rows))
	for i := range rows {
		if rows[i].BundleID != "" {
			ids = append(ids, rows[i].BundleID)
		}
	}
	names, err := q.repo.BundleSlugs(ctx, ids)
	return names, wrap("the names of the bases", err)
}

// attemptsOf is the counts by attempt with their shares of the searches: at three decimals, and zero over a
// denominator of zero — an empty window.
func attemptsOf(a store.QueryAttempts) QueryAttempts {
	return QueryAttempts{
		Searches: a.Searches, Empty: a.Empty, Weak: a.Weak, Recovered: a.Recovered,
		EmptyRate: shareOf(a.Empty, a.Searches), WeakRate: shareOf(a.Weak, a.Searches), WeakBy: weakBySignal,
	}
}

// shareOf is a count's share of the denominator, rounded to three decimals.
func shareOf(part, whole int) float64 {
	if whole == 0 {
		return 0
	}
	return math.Round(1000*float64(part)/float64(whole)) / 1000
}

// missesDays is the window asked for: 0 the default, anything outside its bounds refused.
func missesDays(days int) (int, error) {
	if days == 0 {
		return DefaultMissesDays, nil
	}
	if days < MinMissesDays || days > MaxMissesDays {
		return 0, fmt.Errorf("%w, got %d", ErrInvalidMissesDays, days)
	}
	return days, nil
}

// missesLimit is the page asked for: 0 the default, anything else clamped to its bounds.
func missesLimit(limit int) int {
	if limit == 0 {
		return DefaultMissesLimit
	}
	return min(max(limit, 1), MaxMissesLimit)
}

// missesCursor is where a page starts and the window it is read in: the start without a cursor; with one, the
// window the cursor carries. A cursor is of one window and of its days: one whose days are not the request's,
// or whose ends are not exactly as many days apart, is refused as of another window — for its pages would be
// cut by another line — and one whose end is later than now or older than a day as spent. Both say the remedy.
// The cursor stays opaque.
func missesCursor(cursor string, days int, now time.Time) (*store.QueryMissCursor, missWindow, error) {
	if cursor == "" {
		return nil, missWindow{}, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	var c queryMissCursor
	if err != nil || json.Unmarshal(raw, &c) != nil || c.From.IsZero() || c.Until.IsZero() {
		return nil, missWindow{}, fmt.Errorf("%w: the cursor is not one this route made; start again without it", ErrInvalidMissesDays)
	}
	window := missWindow{From: c.From, Until: c.Until}
	if c.Days != days || !window.of(days) {
		return nil, missWindow{}, fmt.Errorf("%w: the cursor belongs to another window; start again without it", ErrInvalidMissesDays)
	}
	if c.Until.After(now) || now.Sub(c.Until) > missCursorLife {
		return nil, missWindow{}, fmt.Errorf("%w: the cursor is spent, for it lives a day; start again without it", ErrInvalidMissesDays)
	}
	return &c.After, window, nil
}
