package service

// The pulse: a window of the change feed and of the query log, counted for
// the console when its two listings do not hold the rows. The console counts
// the listings itself when they do; these answer the same shapes when they
// do not — identifiers and counters only: a day, a kind, an actor's name, an
// hour, a latency; never a path's content, never a query's text.

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// The pulse's window and its bounds.
const (
	DefaultPulseDays = 30
	MaxPulseDays     = 366
	MaxPulseRows     = 100000 // a window that holds more is counted on its newest rows
	PulseActors      = 8      // who wrote, the busiest first
	pulseDay         = "2006-01-02"
)

// ChangeDay is one day of the change feed, in UTC: a count a kind.
type ChangeDay struct {
	Day   string         `json:"day"`
	Kinds map[string]int `json:"kinds"`
	Total int            `json:"total"`
}

// ActorCount is whose writes a window holds: a token's name, an identifier.
type ActorCount struct {
	Actor   string `json:"actor"`
	Changes int    `json:"changes"`
}

// ChangeDays is the change feed counted by day: what the console draws as a
// row a kind with time across.
type ChangeDays struct {
	From   string       `json:"from"`
	Days   []ChangeDay  `json:"days"`
	Kinds  []string     `json:"kinds"`
	Actors []ActorCount `json:"actors"`
	Rows   int          `json:"rows"`
	Cut    bool         `json:"cut"`
	Oldest string       `json:"oldest,omitempty"`
}

// HourCell is one weekday and hour of the query log, in UTC: how many
// searches fell there and how many of them came back empty.
type HourCell struct {
	Weekday int `json:"weekday"`
	Hour    int `json:"hour"`
	Queries int `json:"queries"`
	Empty   int `json:"empty"`
}

// HourLine is one hour of the day over the window: what the two lines under
// the heat map draw — the latency's p50 and p95 (the nearest rank) and the
// empty answers' share.
type HourLine struct {
	Hour    int `json:"hour"`
	Queries int `json:"queries"`
	Empty   int `json:"empty"`
	P50Ms   int `json:"p50_ms"`
	P95Ms   int `json:"p95_ms"`
}

// QueryHours is the query log counted by weekday and hour and by hour of the
// day, and — P50Ms and P95Ms — the latency of the window whole: the nearest
// rank over every search the count holds, an empty one among them, as the
// hours count them — the newest alone when Cut is, as the hours are; zero
// when the window holds none. A row that searched every bundle is in the
// count of an unrestricted token alone.
type QueryHours struct {
	From   string     `json:"from"`
	Cells  []HourCell `json:"cells"`
	Hours  []HourLine `json:"hours"`
	Rows   int        `json:"rows"`
	P50Ms  int        `json:"p50_ms"`
	P95Ms  int        `json:"p95_ms"`
	Cut    bool       `json:"cut"`
	Oldest string     `json:"oldest,omitempty"`
}

// pulseWindow is the window the pulse counts: the token's bundles — a
// bundle outside its list is in no count — and the window's first day: the
// UTC calendar's, whatever zone the server keeps. days 0 is the default,
// anything else is clamped to 1..MaxPulseDays. No token is no count:
// ErrForbidden.
func pulseWindow(tok *store.Token, days int, now time.Time) (bundleIDs []string, since time.Time, n int, err error) {
	if tok == nil {
		return nil, time.Time{}, 0, fmt.Errorf("the pulse: %w", ErrForbidden)
	}
	if days == 0 {
		days = DefaultPulseDays
	}
	days = min(max(days, 1), MaxPulseDays)
	u := now.UTC()
	today := time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
	return tok.BundleIDs, today.AddDate(0, 0, -(days - 1)), days, nil
}

// ChangesByDay counts the change feed by day and by kind from the window's
// first day to today — the rows the feed shows, in the token's bundles. The
// window is taken against now, the caller's clock: the pulse's two counts
// take one. Days is oldest first, the empty days among them; Kinds is every
// kind a day counts, in the feed's order; Actors is who wrote. When the
// window holds more rows than the walk reads, Cut is true, the rows counted
// are the newest and Oldest is the first day counted.
func (s *Service) ChangesByDay(ctx context.Context, tok *store.Token, days int, now time.Time) (*ChangeDays, error) {
	bundleIDs, since, n, err := pulseWindow(tok, days, now)
	if err != nil {
		return nil, err
	}
	// pulseWindow clamps its days; the check is made again where n sizes
	// the two allocations below — a bound counts where it is spent.
	if n < 1 || n > MaxPulseDays {
		return nil, fmt.Errorf("changes by day: a window of %d days", n)
	}
	ticks, cut, err := s.repo.ChangeTicks(ctx, since, bundleIDs, MaxPulseRows)
	if err != nil {
		return nil, fmt.Errorf("changes by day: %w", err)
	}
	return countChanges(ticks, since, n, cut), nil
}

// countChanges is the feed's ticks counted: the days of the window laid out
// first, oldest first, the empty days among them; a day by its kinds; every
// kind a day counts, in the feed's order; who wrote — the busiest first,
// PulseActors at most; and, when the walk cut the window, the first day
// counted. A tick of a day the window does not hold is not drawn, and is
// counted in the kinds and the actors all the same.
func countChanges(ticks []store.ChangeTick, since time.Time, n int, cut bool) *ChangeDays {
	out := &ChangeDays{
		From:  since.Format(pulseDay),
		Days:  make([]ChangeDay, n),
		Kinds: []string{},
		Rows:  len(ticks),
		Cut:   cut,
	}
	byDay := make(map[string]*ChangeDay, n)
	for i := range out.Days {
		out.Days[i] = ChangeDay{Day: since.AddDate(0, 0, i).Format(pulseDay), Kinds: map[string]int{}}
		byDay[out.Days[i].Day] = &out.Days[i]
	}
	counted := map[string]bool{}
	actors := map[string]int{}
	for _, t := range ticks {
		d := byDay[t.At.UTC().Format(pulseDay)]
		if d != nil { // a day the window does not hold is not drawn
			d.Kinds[t.Kind]++
			d.Total++
		}
		counted[t.Kind] = true
		actors[t.Actor]++
	}
	for _, kind := range store.ChangeKinds() {
		if counted[kind] {
			out.Kinds = append(out.Kinds, kind)
		}
	}
	out.Actors = busiestActors(actors)
	if cut && len(ticks) > 0 {
		out.Oldest = ticks[len(ticks)-1].At.UTC().Format(pulseDay)
	}
	return out
}

// busiestActors is who wrote a window, the busiest first and by name among
// equals, PulseActors at most — empty, not nil, when nobody did.
func busiestActors(actors map[string]int) []ActorCount {
	out := make([]ActorCount, 0, len(actors))
	for actor, n := range actors {
		out = append(out, ActorCount{Actor: actor, Changes: n})
	}
	slices.SortFunc(out, func(a, b ActorCount) int {
		if a.Changes != b.Changes {
			return b.Changes - a.Changes // the busiest first
		}
		return strings.Compare(a.Actor, b.Actor)
	})
	return out[:min(len(out), PulseActors)]
}

// QueriesByHour counts the query log by weekday and hour and by hour of the
// day over the window, in the token's bundles, and the latency of the window
// whole. Cells is 7 × 24, the weekday first; Hours is the 24 lines under the
// heat map. Cut and Oldest are as in ChangesByDay, whose clock this takes
// too.
func (s *Service) QueriesByHour(ctx context.Context, tok *store.Token, days int, now time.Time) (*QueryHours, error) {
	bundleIDs, since, _, err := pulseWindow(tok, days, now)
	if err != nil {
		return nil, err
	}
	ticks, cut, err := s.repo.QueryTicks(ctx, since, bundleIDs, MaxPulseRows)
	if err != nil {
		return nil, fmt.Errorf("queries by hour: %w", err)
	}
	return countQueries(ticks, since, cut), nil
}

// countQueries is the log's ticks counted: a cell a weekday and hour — how
// many searches fell there, how many came back empty — the lines of
// hourLines over them, and the latency of the window whole: P50Ms and P95Ms,
// the nearest rank over every tick the hours count, the empty searches among
// them — one figure for every search, whatever day or hour it fell in. Rows,
// Cut and Oldest as in countChanges.
func countQueries(ticks []store.QueryTick, since time.Time, cut bool) *QueryHours {
	out := &QueryHours{
		From:  since.Format(pulseDay),
		Cells: make([]HourCell, 7*24),
		Rows:  len(ticks),
		Cut:   cut,
	}
	latency := make([][]int, 24)
	for i := range out.Cells {
		out.Cells[i].Weekday, out.Cells[i].Hour = i/24, i%24
	}
	for _, t := range ticks {
		u := t.At.UTC()
		hour := u.Hour()
		c := &out.Cells[int(u.Weekday())*24+hour]
		c.Queries++
		if t.Results == 0 {
			c.Empty++
		}
		latency[hour] = append(latency[hour], t.LatencyMs)
	}
	out.Hours = hourLines(out.Cells, latency)
	// The hours' samples together, sorted once more: the window's two figures
	// are the ranks over all of them, not a mean of the hours'.
	window := slices.Concat(latency...)
	slices.Sort(window)
	out.P50Ms, out.P95Ms = nearestRank(window, 0.50), nearestRank(window, 0.95)
	if cut && len(ticks) > 0 {
		out.Oldest = ticks[len(ticks)-1].At.UTC().Format(pulseDay)
	}
	return out
}

// hourLines is the 24 lines under the heat map: an hour's queries and empty
// answers over the week, and its latency's p50 and p95 (the nearest rank)
// over the window.
func hourLines(cells []HourCell, latency [][]int) []HourLine {
	hours := make([]HourLine, 24)
	for h := range hours {
		line := HourLine{Hour: h}
		for wd := range 7 {
			line.Queries += cells[wd*24+h].Queries
			line.Empty += cells[wd*24+h].Empty
		}
		if len(latency[h]) > 0 {
			sorted := latency[h]
			slices.Sort(sorted)
			line.P50Ms, line.P95Ms = nearestRank(sorted, 0.50), nearestRank(sorted, 0.95)
		}
		hours[h] = line
	}
	return hours
}

// nearestRank is a sorted sample's percentile by the nearest rank: the value
// at ceil(p·n), the first one for a single row.
func nearestRank(sorted []int, p float64) int {
	if len(sorted) == 0 {
		return 0
	}
	i := int(math.Ceil(p*float64(len(sorted)))) - 1
	return sorted[min(max(i, 0), len(sorted)-1)]
}
