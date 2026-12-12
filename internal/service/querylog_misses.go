package service

// What the agents asked and did not find: one read of the query log's rows

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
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
// ask answered and when the first and the last were. Nothing else of a logged search is in it: no token's id, no
// hit, no latency.
type QueryMissView struct {
	Query         string    `json:"query"`
	Bundle        string    `json:"bundle,omitempty"`
	Tool          string    `json:"tool"`
	Mode          string    `json:"mode"`
	Times         int       `json:"times"`
	Results       int       `json:"results"`
	TopScore      *float32  `json:"top_score"`
	LowConfidence *bool     `json:"low_confidence,omitempty"`
	FirstAt       time.Time `json:"first_at"`
	LastAt        time.Time `json:"last_at"`
}

// QueryMisses is one read of the list. Since is the oldest row the window holds — nil when it holds none — and
// says when a retention shorter than the window cut it. Searches is every logged search of the window and of the
// caller's reach; Empty and Weak are the searches behind the lines of the list, how often each was asked;
// Words is the count of the list's lines in the window — a page is some of them. NextCursor continues the
// page; empty at the end.
type QueryMisses struct {
	Days       int             `json:"days"`
	From       time.Time       `json:"from"`
	Since      *time.Time      `json:"since"`
	Searches   int             `json:"searches"`
	Empty      int             `json:"empty"`
	Weak       int             `json:"weak"`
	Words      int             `json:"words"`
	Rows       []QueryMissView `json:"rows"`
	NextCursor string          `json:"next_cursor"`
}

// queryMissCursor is the cursor as it travels: where the page stopped and the window it was read in, so the next
// page is of the same window and the same order.
type queryMissCursor struct {
	After store.QueryMissCursor `json:"after"`
	Days  int                   `json:"days"`
	From  time.Time             `json:"from"`
}

// QueryMisses is what the agents asked and did not find over the last days (0: the default; 1 to 31), one page of
// at most limit rows (0: the default) after a cursor. A bundle named narrows the list and the counts to it —
// ErrNoBundle for an unknown one and for one outside the caller's reach, alike — and none named is every base the
// caller may read: the reach is the statement's filter. Weak is the search's own signal on the row, never a
// threshold of this read's; a row logged before the signal was kept is on the list by an empty ask alone.
func (s *Service) QueryMisses(ctx context.Context, tok *store.Token, days int, bundle, cursor string, limit int) (*QueryMisses, error) {
	days, err := missesDays(days)
	if err != nil {
		return nil, err
	}
	after, from, err := missesCursor(cursor, days)
	if err != nil {
		return nil, err
	}
	if from.IsZero() {
		from = time.Now().UTC().Add(-time.Duration(days) * 24 * time.Hour)
	}
	bundleIDs, err := s.feedBundle(ctx, tok, bundle)
	if err != nil {
		return nil, err
	}
	asked, err := s.repo.QueryMisses(ctx, from, bundleIDs, after, missesLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("query misses: %w", err)
	}
	out := &QueryMisses{Days: days, From: from, Since: asked.Since, Searches: asked.Searches, Empty: asked.Empty, Weak: asked.Weak, Words: asked.Words,
		Rows: make([]QueryMissView, 0, len(asked.Rows))}
	names, err := s.missNames(ctx, asked.Rows)
	if err != nil {
		return nil, err
	}
	for i := range asked.Rows {
		row := &asked.Rows[i]
		out.Rows = append(out.Rows, QueryMissView{Query: row.Query, Bundle: names[row.BundleID], Tool: row.Tool, Mode: row.Mode,
			Times: row.Times, Results: row.Results, TopScore: row.TopScore, LowConfidence: row.LowConfidence, FirstAt: row.FirstAt, LastAt: row.LastAt})
	}
	if asked.More {
		raw, _ := json.Marshal(queryMissCursor{After: asked.Rows[len(asked.Rows)-1].Cursor(), Days: days, From: from})
		out.NextCursor = base64.RawURLEncoding.EncodeToString(raw)
	}
	return out, nil
}

// missNames answers the slugs of the bases a page's rows searched, once: a row of every base (an empty id)
// names none.
func (s *Service) missNames(ctx context.Context, rows []store.QueryMiss) (map[string]string, error) {
	ids := make([]string, 0, len(rows))
	for i := range rows {
		if rows[i].BundleID != "" {
			ids = append(ids, rows[i].BundleID)
		}
	}
	names, err := s.repo.BundleSlugs(ctx, ids)
	return names, wrap("the names of the bases", err)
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
// window the cursor carries, once its days are the request's — a cursor of another window is refused, for its
// pages would be cut by another line. The cursor stays opaque.
func missesCursor(cursor string, days int) (*store.QueryMissCursor, time.Time, error) {
	if cursor == "" {
		return nil, time.Time{}, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	var c queryMissCursor
	if err != nil || json.Unmarshal(raw, &c) != nil || c.From.IsZero() {
		return nil, time.Time{}, fmt.Errorf("%w: the cursor is not one this route made; start again without it", ErrInvalidMissesDays)
	}
	if c.Days != days {
		return nil, time.Time{}, fmt.Errorf("%w: the cursor belongs to another window; start again without it", ErrInvalidMissesDays)
	}
	return &c.After, c.From, nil
}
