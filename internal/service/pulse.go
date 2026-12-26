package service

// The pulse: a window of the change feed and of the query log, counted for the console — identifiers
// and counters only: a day, a kind, an actor's name, an hour, a latency; never a path's content, never a query's text.

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

const (
	DefaultPulseDays = 30
	MaxPulseDays     = 366
	MaxPulseRows     = 100000 // a window that holds more is counted on its newest rows
	PulseActors      = 8      // who wrote, the busiest first
	PulseBundles     = 10     // the bundles searched, the busiest first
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

// ChangeDays is the change feed counted by day: what the console draws as a row a kind with time across.
type ChangeDays struct {
	From   string       `json:"from"`
	Days   []ChangeDay  `json:"days"`
	Kinds  []string     `json:"kinds"`
	Actors []ActorCount `json:"actors"`
	Rows   int          `json:"rows"`
	Cut    bool         `json:"cut"`
	Oldest string       `json:"oldest,omitempty"`
}

// HourCell is one weekday and hour of the query log, in UTC: how many searches fell there and how many of them came back empty.
type HourCell struct {
	Weekday int `json:"weekday"`
	Hour    int `json:"hour"`
	Queries int `json:"queries"`
	Empty   int `json:"empty"`
}

// HourLine is one hour of the day over the window: what the two lines under the heat map draw — the
// latency's p50 and p95 (the nearest rank) and the empty answers' share.
type HourLine struct {
	Hour    int `json:"hour"`
	Queries int `json:"queries"`
	Empty   int `json:"empty"`
	P50Ms   int `json:"p50_ms"`
	P95Ms   int `json:"p95_ms"`
}

// QueryDay is one day of the window, in UTC: how many searches fell on it and how many of them came back
// empty, and the latency's p50 and p95 — the nearest rank over that day's searches alone. A day without a
// search is a row of zeros.
type QueryDay struct {
	Day     string `json:"day"`
	Queries int    `json:"queries"`
	Empty   int    `json:"empty"`
	P50Ms   int    `json:"p50_ms"`
	P95Ms   int    `json:"p95_ms"`
}

// BundleCount is the searches of one bundle of the window and how many of them came back empty. Bundle is what
// a row of the query log's listing carries in bundle; "" is every bundle — a search that searched them all.
// Others is 0 on every row but a list's last, when more bundles stand than it names: that row sums the rest,
// under no name, and says how many it sums.
type BundleCount struct {
	Bundle  string `json:"bundle"`
	Queries int    `json:"queries"`
	Empty   int    `json:"empty"`
	Others  int    `json:"others"`
}

// TokenCount is the searches of one token of the window and how many of them came back empty. Token is the
// token's identifier — what a row of the query log's listing carries in token_id; no name is looked up, and ""
// is a row that carries none. Others is as BundleCount's.
type TokenCount struct {
	Token   string `json:"token"`
	Queries int    `json:"queries"`
	Empty   int    `json:"empty"`
	Others  int    `json:"others"`
}

// QueryHours is the query log counted over the window: by weekday and hour and by hour of the day — and, in
// P50Ms and P95Ms, the latency of the window whole, the nearest rank over every search the count holds — and
// the window's searches as three lists: a day, a bundle and a token. Days is one row a day of the window,
// oldest first, the empty days among them. Bundles and Tokens are the busiest first, the named rows at most
// PulseBundles and PulseActors, and one last row summing the rest when more stand. A row that searched every
// bundle is in the count of an unrestricted token alone.
type QueryHours struct {
	From    string        `json:"from"`
	Cells   []HourCell    `json:"cells"`
	Hours   []HourLine    `json:"hours"`
	Days    []QueryDay    `json:"days"`
	Bundles []BundleCount `json:"bundles"`
	Tokens  []TokenCount  `json:"tokens"`
	Rows    int           `json:"rows"`
	P50Ms   int           `json:"p50_ms"`
	P95Ms   int           `json:"p95_ms"`
	Cut     bool          `json:"cut"`
	Oldest  string        `json:"oldest,omitempty"`
}

// clampDays is a window's width inside the pulse's bounds: below one day it is one day, above MaxPulseDays it
// is MaxPulseDays, otherwise what it was. It is written as comparisons, not as min and max: code scanning reads
// a comparison as the bound of an allocation and min and max as none.
func clampDays(days int) int {
	if days < 1 {
		return 1
	}
	if days > MaxPulseDays {
		return MaxPulseDays
	}
	return days
}

// pulseWindow is the window the pulse counts: the token's bundles — a bundle outside its list is in
// no count — and the window's first day: the UTC calendar's, whatever zone the server keeps. No token
// is no count: ErrForbidden.
func pulseWindow(tok *store.Token, days int, now time.Time) (bundleIDs []string, since time.Time, n int, err error) {
	if tok == nil {
		return nil, time.Time{}, 0, fmt.Errorf("the pulse: %w", ErrForbidden)
	}
	if days == 0 {
		days = DefaultPulseDays
	}
	// The clamp is read here and again in each count. Here the window needs the width it counts since back from.
	days = clampDays(days)
	u := now.UTC()
	today := time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
	return tok.BundleIDs, today.AddDate(0, 0, -(days - 1)), days, nil
}

// ChangesByDay counts the change feed by day and by kind from the window's first day to today, in
// the token's bundles; the window is taken against now, the caller's clock. Days is oldest first, the
// empty days among them. When the window holds more rows than the walk reads, Cut is true and the rows are the newest.
func (s *Service) ChangesByDay(ctx context.Context, tok *store.Token, days int, now time.Time) (*ChangeDays, error) {
	bundleIDs, since, n, err := pulseWindow(tok, days, now)
	if err != nil {
		return nil, err
	}
	ticks, cut, err := s.changeTicks(ctx, tok, bundleIDs, since)
	if err != nil {
		return nil, fmt.Errorf("changes by day: %w", err)
	}
	return countChanges(ticks, since, n, cut), nil
}

// changeTicks is the feed's ticks of a window, in the token's bundles. With the setting off the home's store alone is
// asked, as it always was. With it on, the registry is read by its databases, a page at a time, and the home is asked beside every
// database a base the caller may read lives in — the home's rows are the installation's own, a base made and a base deleted, wherever
// its bases live —, one after another — the token's restriction is each statement's filter —, in batches of eight
// stores held at once, a batch let go before the next is held (holdRows); and the lists merge by time, newest
// first; a tick of one day is counted once, wherever its base lives. The union is cut to MaxPulseRows, as one
// database's walk is: a window that holds more is counted on its newest rows — and the merged set keeps the newest
// MaxPulseRows alone as each database's walk returns, never every walk's rows together (mergeTicks). A database that
// cannot be opened is left out and named in the log; a walk that fails ends the read with its error, as the home's does.
func (s *Service) changeTicks(ctx context.Context, tok *store.Token, bundleIDs []string, since time.Time) ([]store.ChangeTick, bool, error) {
	homeAloneWalk := func() ([]store.ChangeTick, bool, error) {
		ticks, cut, err := s.repo.ChangeTicks(ctx, since, bundleIDs, MaxPulseRows)
		if err != nil {
			return nil, false, fmt.Errorf("the feed's walk: %w", err)
		}
		return ticks, cut, nil
	}
	if s.baseStores == nil {
		return homeAloneWalk()
	}
	dbs, err := s.storesOfEveryBase(ctx, tok)
	if err != nil {
		return nil, false, err
	}
	var ticks []store.ChangeTick
	var cut bool
	asked := 0
	walk := func(repo store.Store) error {
		part, partCut, err := repo.ChangeTicks(ctx, since, bundleIDs, MaxPulseRows)
		if err != nil {
			return fmt.Errorf("the feed's walk: %w", err)
		}
		if asked == 0 {
			ticks, cut = part, partCut
		} else {
			ticks, cut = mergeTicks(ticks, part, cut, partCut)
		}
		asked++
		return nil
	}
	if !dbs.home {
		if err := walk(s.repo); err != nil {
			return nil, false, err
		}
	}
	for start := 0; start < len(dbs.rows); start += maxHeldStores {
		batch, err := s.holdRows(ctx, dbs.rows[start:min(start+maxHeldStores, len(dbs.rows))], "pulse")
		if err != nil {
			return nil, false, err
		}
		for _, repo := range batch.repos {
			if err := walk(repo); err != nil {
				batch.release()
				return nil, false, err
			}
		}
		batch.release()
	}
	if asked > 1 {
		slices.SortStableFunc(ticks, newestFirst)
	}
	return ticks, cut, nil
}

// mergeTicks folds one database's walk into the window's ticks: cut is true when the walk or this merge discarded rows.
// The merged set keeps the newest MaxPulseRows alone — sorted where it must cut, so no more than two walks' width is
// ever held, whatever the number of databases.
func mergeTicks(ticks, part []store.ChangeTick, cut, partCut bool) ([]store.ChangeTick, bool) {
	ticks = append(ticks, part...)
	cut = cut || partCut
	if len(ticks) <= MaxPulseRows {
		return ticks, cut
	}
	slices.SortStableFunc(ticks, newestFirst)
	return ticks[:MaxPulseRows], true
}

// newestFirst is the ticks' order for a sort: the newest first.
func newestFirst(a, b store.ChangeTick) int { return b.At.Compare(a.At) }

// countChanges is the feed's ticks counted: the days of the window laid out first, oldest first,
// the empty days among them; a day by its kinds, in the feed's order; who wrote, the busiest first,
// PulseActors at most. A tick of a day the window does not hold is not drawn, and is counted all the same.
func countChanges(ticks []store.ChangeTick, since time.Time, n int, cut bool) *ChangeDays {
	// The clamp is read here and again in the window. Here it is the allocation's own: the slices are sized by
	// n, whatever a caller passes.
	n = clampDays(n)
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

// busiestActors is who wrote a window, the busiest first and by name among equals, PulseActors at most — empty, not nil, when nobody did.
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

// QueriesByHour counts the query log over the window, in the token's bundles: by weekday and hour, by hour
// of the day, and the latency of the window whole, as the three lists of the window's searches — a day, a
// bundle, a token — all from the one walk. Cells is 7 × 24, the weekday first; Hours is the 24 lines under the
// heat map. Cut and Oldest are as in ChangesByDay, and say of the three lists what they say of the heat map.
func (s *Service) QueriesByHour(ctx context.Context, tok *store.Token, days int, now time.Time) (*QueryHours, error) {
	bundleIDs, since, n, err := pulseWindow(tok, days, now)
	if err != nil {
		return nil, err
	}
	ticks, cut, err := s.repo.QueryTicks(ctx, since, bundleIDs, MaxPulseRows)
	if err != nil {
		return nil, fmt.Errorf("queries by hour: %w", err)
	}
	return countQueries(ticks, since, n, cut), nil
}

// nameCount is one name's searches of a window — a bundle's, a token's — and how many of them came back empty.
type nameCount struct{ queries, empty int }

// oneMore is a name's count after one more of its searches, an empty one when empty.
func oneMore(c nameCount, empty bool) nameCount {
	c.queries++
	if empty {
		c.empty++
	}
	return c
}

// countQueries is the log's ticks counted: a cell a weekday and hour, the lines of hourLines over them, and the
// latency of the window whole: the nearest rank over every tick, the empty searches among them. The same ticks
// make the window's three lists, in the one walk: the searches a day — the nearest rank over a day's latencies
// alone — and, by bundle and by token, the busiest first. A tick of a day the window does not hold is in no
// day's row, and is in the heat map and the two lists all the same.
func countQueries(ticks []store.QueryTick, since time.Time, n int, cut bool) *QueryHours {
	// The clamp is read here and again in the window. Here it is the allocation's own: the slices are sized by
	// n, whatever a caller passes.
	n = clampDays(n)
	out := &QueryHours{
		From:    since.Format(pulseDay),
		Cells:   make([]HourCell, 7*24),
		Days:    make([]QueryDay, n),
		Rows:    len(ticks),
		Cut:     cut,
		Bundles: []BundleCount{},
		Tokens:  []TokenCount{},
	}
	latency := make([][]int, 24)
	aDay := make([][]int, n)
	bundles, tokens := map[string]nameCount{}, map[string]nameCount{}
	for i := range out.Cells {
		out.Cells[i].Weekday, out.Cells[i].Hour = i/24, i%24
	}
	for i := range out.Days {
		out.Days[i].Day = since.AddDate(0, 0, i).Format(pulseDay)
	}
	for _, t := range ticks {
		u := t.At.UTC()
		hour := u.Hour()
		empty := t.Results == 0
		c := &out.Cells[int(u.Weekday())*24+hour]
		c.Queries++
		if empty {
			c.Empty++
		}
		latency[hour] = append(latency[hour], t.LatencyMs)
		// Both are UTC midnights, so the distance between the tick's day and the window's first day is a
		// whole number of days — negative before the window, which truncation keeps negative.
		if day := int(time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC).Sub(since) / (24 * time.Hour)); day >= 0 && day < n {
			out.Days[day].Queries++
			if empty {
				out.Days[day].Empty++
			}
			aDay[day] = append(aDay[day], t.LatencyMs)
		}
		bundles[t.BundleID] = oneMore(bundles[t.BundleID], empty)
		tokens[t.TokenID] = oneMore(tokens[t.TokenID], empty)
	}
	for i := range out.Days {
		if len(aDay[i]) > 0 {
			slices.Sort(aDay[i])
			out.Days[i].P50Ms, out.Days[i].P95Ms = ranks(aDay[i])
		}
	}
	out.Hours = hourLines(out.Cells, latency)
	// The hours' samples together, sorted once more: the window's two figures
	// are the ranks over all of them, not a mean of the hours'.
	window := slices.Concat(latency...)
	slices.Sort(window)
	out.P50Ms, out.P95Ms = ranks(window)
	out.Bundles = busiestCounts(bundles, PulseBundles, func(name string, c nameCount, others int) BundleCount {
		return BundleCount{Bundle: name, Queries: c.queries, Empty: c.empty, Others: others}
	})
	out.Tokens = busiestCounts(tokens, PulseActors, func(name string, c nameCount, others int) TokenCount {
		return TokenCount{Token: name, Queries: c.queries, Empty: c.empty, Others: others}
	})
	if cut && len(ticks) > 0 {
		out.Oldest = ticks[len(ticks)-1].At.UTC().Format(pulseDay)
	}
	return out
}

// busiestCounts is a window's names, the busiest first and by name among equals: at most atMost of them named,
// and — when more stand — one last row after them that sums the rest under no name, its others saying how many
// names it sums; every other row carries 0. A name nobody's search fell under is in no row. Empty, not nil,
// when the window holds no search.
func busiestCounts[T any](counts map[string]nameCount, atMost int, row func(name string, c nameCount, others int) T) []T {
	names := slices.Sorted(maps.Keys(counts))
	slices.SortFunc(names, func(a, b string) int {
		if counts[a].queries != counts[b].queries {
			return counts[b].queries - counts[a].queries // the busiest first
		}
		return strings.Compare(a, b)
	})
	named := min(len(names), atMost)
	out := make([]T, 0, min(len(names), atMost+1))
	for _, name := range names[:named] {
		out = append(out, row(name, counts[name], 0))
	}
	if rest := names[named:]; len(rest) > 0 {
		var sum nameCount
		for _, name := range rest {
			sum.queries += counts[name].queries
			sum.empty += counts[name].empty
		}
		out = append(out, row("", sum, len(rest)))
	}
	return out
}

// hourLines is the 24 lines under the heat map: an hour's queries and empty answers over the week,
// and its latency's p50 and p95 (the nearest rank) over the window.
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
			line.P50Ms, line.P95Ms = ranks(sorted)
		}
		hours[h] = line
	}
	return hours
}

// nearestRank is a sorted sample's percentile by the nearest rank: the value at ceil(p·n), the first one for a single row.
func nearestRank(sorted []int, p float64) int {
	if len(sorted) == 0 {
		return 0
	}
	i := int(math.Ceil(p*float64(len(sorted)))) - 1
	return sorted[min(max(i, 0), len(sorted)-1)]
}

// ranks is a sorted sample's p50 and p95 by the nearest rank.
func ranks(sorted []int) (p50, p95 int) {
	return nearestRank(sorted, 0.50), nearestRank(sorted, 0.95)
}
