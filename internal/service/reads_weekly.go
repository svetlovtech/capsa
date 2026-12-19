package service

// The documents that grow fastest — reads week over week —, measured from the record of the weeks: each read writes
// its own week's row, and a week's reads are that row alone. The growth reads two weeks and answers a list; a figure
// without a record behind it is never answered. The home's store and every base's database are asked in turn, as the
// freshness is: the token's restriction each statement's filter, the holding strict.

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

const (
	// GrowthMinReads is how many reads — as Use weighs them — a document needs in the last closed week to stand in
	// the list: under five a ratio is noise, one read more a doubling. The page's empty state names the figure.
	GrowthMinReads = 5
	// GrowthRows is how many documents the list names.
	GrowthRows = 20
	// growthRowsBound is how many rows one database's statement answers at the most, in the growth's own order —
	// taken before the cut, so a document the order puts first is never removed by it. It keeps one answer small,
	// and it is a bound, never a figure.
	growthRowsBound = 500
	// growthDay is how a week is named in the answer: the Monday of the record.
	growthDay = "2006-01-02"
	// whyNotReady is the reason the route answers where no database's record covers the two closed weeks asked.
	whyNotReady = "two closed weeks are needed"
	// leftOut is the log line of a database the growth leaves out: its record began inside the two closed weeks.
	leftOut = "capsa: the growth leaves out a database whose record does not cover the two closed weeks"
)

// WeekStart is the Monday of the week t falls in, at midnight UTC: the week the record names a week by. A week
// closes at its Monday, whatever zone the server keeps. The store's, which every read names its week by.
func WeekStart(t time.Time) time.Time {
	return store.WeekStart(t)
}

// ClosedWeeks names the two weeks the growth reads at now, each by its Monday: the last closed week — the one
// before to-day's — and the week before it.
func ClosedWeeks(now time.Time) (last, before time.Time) {
	this := WeekStart(now)
	return this.AddDate(0, 0, -7), this.AddDate(0, 0, -14)
}

// ReadsWeeklyCount is what one pass of the record did in one database: the rows of the weeks older than WeeksKept
// that went. Database is "" for the home's, else the name the registry gives a base's database.
type ReadsWeeklyCount struct {
	Database string `json:"database"`
	Pruned   int    `json:"pruned"`
}

// ReadsWeeklyPass is one pass of the record: the last closed week it ran at, and a count a database that pruned.
type ReadsWeeklyPass struct {
	Week      time.Time          `json:"week"`
	Databases []ReadsWeeklyCount `json:"databases"`
}

// ReadsWeeklyPass is the worker's pass over the record of the weeks, at now. In every database — the home's, and
// with the setting on every base's own, in turn — the rows of a week older than WeeksKept are pruned: nothing else
// is written, for a read writes its own week's row. The prune is idempotent, and one that failed is the next
// pass's. A database that pruned no row is in no count. A database that cannot be opened is left out and named in
// the log, as every pass's; another error ends the pass with it — what the databases before it pruned stands.
func (s *Service) ReadsWeeklyPass(ctx context.Context, now time.Time) (*ReadsWeeklyPass, error) {
	last, _ := ClosedWeeks(now)
	out := &ReadsWeeklyPass{Week: last, Databases: []ReadsWeeklyCount{}}
	keep := last.AddDate(0, 0, -7*(store.WeeksKept-1))
	err := s.walkDatabases(ctx, "reads-weekly", func(ctx context.Context, repo store.Store, database string) error {
		pruned, err := repo.PruneReadsWeekly(ctx, keep)
		if err != nil {
			return fmt.Errorf("%s: %w", passDatabase(database), err)
		}
		if pruned > 0 {
			out.Databases = append(out.Databases, ReadsWeeklyCount{Database: database, Pruned: pruned})
		}
		return nil
	})
	return out, wrap("the record of the weeks", err)
}

// passDatabase names a database in an error: the home's by its name, a base's by its slug.
func passDatabase(database string) string {
	if database == "" {
		return "the home"
	}
	return database
}

// Clock is the service's clock beside its own: it answers the time the service reads, and a clock given replaces
// it — a test's. The route of the growth asks it, so a read's week, the pass's and the route's are one clock's,
// and a test sets the three at once.
func (s *Service) Clock(now ...func() time.Time) time.Time {
	if len(now) > 0 {
		s.now = now[0]
	}
	return s.now()
}

// GrowthWeeks names the two weeks a row is read over: the last closed week and the one before it, by their Mondays.
type GrowthWeeks struct {
	Last   string `json:"last"`
	Before string `json:"before"`
}

// GrowthRow is one document of the list. ReadsLastWeek is the document's own row of the last closed week, as Use
// weighs it. ReadsWeekBefore is its own row of the week before — null when that week is not measured, the record's
// first week being later than it —, and Growth, the ratio of the two, is null then and when New is true: a document
// with no reads the week before is new, and a ratio against nothing is not a number. A read is a count and a
// figure to three decimals at the most.
type GrowthRow struct {
	Bundle          string      `json:"bundle"`
	Path            string      `json:"path"`
	Title           string      `json:"title"`
	ReadsLastWeek   float64     `json:"reads_last_week"`
	ReadsWeekBefore *float64    `json:"reads_week_before"`
	Growth          *float64    `json:"growth"`
	New             bool        `json:"new"`
	Weeks           GrowthWeeks `json:"weeks"`
}

// GrowthView is the answer of the growth: ready — a database's record covers the two closed weeks asked, having
// begun at or before the week before the last closed one — and the documents read more in the last closed week than
// the one before, the first GrowthRows; or, where no database's does, no row and the reason. A covered database with
// no read in the last closed week answers ready and no row.
type GrowthView struct {
	Ready  bool        `json:"ready"`
	Reason string      `json:"reason,omitempty"`
	Rows   []GrowthRow `json:"rows"`
}

// Growth lists the documents that grow fastest, at now: the last closed week against the one before it, in the
// token's bundles. The home's store is asked once, and with the setting of a database a base off it answers whole.
// With the setting on, every base of the caller's that lives in a database of its own is asked there, in turn — a
// batch of stores held at a time, strict: a database that cannot be opened ends the answer with its error. The
// readiness of a database is the coverage of its record, not a row in each of the two weeks: a week with no read
// leaves no row. A database is ready whose record stands and began at or before the week before the last closed
// one; one whose record began in the last closed week or later is left out and named in the log with its first
// week, as a base's database made a week ago is until the week after, and when no database is ready the list is
// not. Every database answers its rows in the growth's order; the pages are merged in the same order, written
// again in Go. The names are the registry's, read in the home: a base whose row the registry does not hold is
// named by its id.
func (s *Service) Growth(ctx context.Context, tok *store.Token, now time.Time) (*GrowthView, error) {
	if tok == nil {
		return nil, fmt.Errorf("the growth: %w", ErrForbidden)
	}
	last, before := ClosedWeeks(now)
	out := &GrowthView{Rows: []GrowthRow{}}
	var answered []growthPart
	ask := func(repo store.Store, name string) error {
		rows, stood, err := repo.ReadsGrowth(ctx, last, before, GrowthMinReads*readWeight, growthRowsBound, tok.BundleIDs)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if !stood.Stands || stood.First.After(before) {
			s.logger.Warn(leftOut, "database", name, "first_week", firstWeekOf(stood))
			return nil
		}
		out.Ready = true
		answered = append(answered, growthPart{rows: rows, stood: stood})
		return nil
	}
	if err := ask(s.repo, "the home"); err != nil {
		return nil, fmt.Errorf("the growth: %w", err)
	}
	if s.baseStores != nil {
		dbs, err := s.storesOfEveryBase(ctx, tok)
		if err != nil {
			return nil, err
		}
		others := make([]store.BundleDatabase, 0, len(dbs.rows))
		for i := range dbs.rows {
			if dbs.rows[i].Database != "" {
				others = append(others, dbs.rows[i])
			}
		}
		for start := 0; start < len(others); start += maxHeldStores {
			batch, err := s.holdTrends(ctx, others[start:min(start+maxHeldStores, len(others))])
			if err != nil {
				return nil, fmt.Errorf("the growth: %w", err)
			}
			for i, repo := range batch.repos {
				if err := ask(repo, batch.rows[i].Bundle.Slug); err != nil {
					batch.release()
					return nil, fmt.Errorf("the growth: %w", err)
				}
			}
			batch.release()
		}
	}
	var rows []GrowthRow
	for _, part := range answered {
		names, err := s.namesOfBundles(ctx, part.rows)
		if err != nil {
			return nil, err
		}
		rows = append(rows, growthRows(part.rows, last, before, part.stood, names)...)
	}
	sortGrowth(rows)
	out.Rows = rows[:min(len(rows), GrowthRows)]
	if !out.Ready {
		out.Reason = whyNotReady
	}
	return out, nil
}

// growthPart is one database's answer to the growth: its rows and the record as it stands in the database.
type growthPart struct {
	rows  []store.WeekReads
	stood store.WeeksStanding
}

// firstWeekOf names a record left out in the log line: its first week by its Monday, «none» where no row stands.
// A week is a date, never a body.
func firstWeekOf(stood store.WeeksStanding) string {
	if !stood.Stands {
		return "none"
	}
	return stood.First.Format(growthDay)
}

// namesOfBundles is the registry's rows of the bases the rows name — by the base's id —, read in the home a page
// at a time until every one of them is named or the registry ends.
func (s *Service) namesOfBundles(ctx context.Context, rows []store.WeekReads) (map[string]store.Bundle, error) {
	ids := make(map[string]struct{}, len(rows))
	for i := range rows {
		ids[rows[i].BundleID] = struct{}{}
	}
	out := map[string]store.Bundle{}
	for after := ""; len(out) < len(ids); {
		page, next, err := s.repo.BundlesAfter(ctx, after, databasesPage)
		if err != nil {
			return nil, fmt.Errorf("the registry: %w", err)
		}
		for i := range page {
			if _, want := ids[page[i].ID]; want {
				out[page[i].ID] = page[i]
			}
		}
		if next == "" {
			return out, nil
		}
		after = next
	}
	return out, nil
}

// growthRows is the arithmetic of the list over one database's answer: a document's reads in the last closed week
// are its own row of that week, and the week before's its own row of that one where it stands — a document with no
// row there had no reads in it, and is new. Where the record's first week in the database is later than the week
// before, that week's reads are not measured, and the row says so. The store has left out every document under
// GrowthMinReads; the order is growthOrder's.
func growthRows(rows []store.WeekReads, last, before time.Time, stood store.WeeksStanding, names map[string]store.Bundle) []GrowthRow {
	weeks := GrowthWeeks{Last: last.Format(growthDay), Before: before.Format(growthDay)}
	out := make([]GrowthRow, 0, len(rows))
	for _, r := range rows {
		row := GrowthRow{Bundle: r.BundleID, Path: r.Path, Title: r.Title, Weeks: weeks, ReadsLastWeek: rounded(float64(r.Last) / readWeight)}
		if b, named := names[r.BundleID]; named {
			row.Bundle = b.Slug
		}
		if stood.First.After(before) {
			out = append(out, row) // the record begins after the week before: its reads are not measured
			continue
		}
		reads := int64(0)
		if r.Before.Stands {
			reads = r.Before.Use
		}
		switch {
		case reads == 0:
			row.New = true // no reads the week before: new, whatever stood
		case reads > 0:
			row.ReadsWeekBefore = new(rounded(float64(reads) / readWeight))
			row.Growth = new(math.Round(float64(r.Last)/float64(reads)*10) / 10)
		}
		out = append(out, row)
	}
	return out
}

// growthOrder is the list's order: the new documents first, by their reads; then those with a ratio, the greatest
// first and by the reads among equals; then those whose week before is not measured, by their reads; among equals
// the bundle, then the path — two keys, compared in bytes, as the store's statement orders one database's rows
// before it cuts them. So a page cut there is cut here: had the keys been another's, a document this order puts
// first could be missing from every page.
func growthOrder(a, b *GrowthRow) int {
	if ka, kb := growthKind(a), growthKind(b); ka != kb {
		return ka - kb
	}
	if a.Growth != nil && *a.Growth != *b.Growth {
		return cmp.Compare(*b.Growth, *a.Growth) // the greatest first
	}
	if a.ReadsLastWeek != b.ReadsLastWeek {
		return cmp.Compare(b.ReadsLastWeek, a.ReadsLastWeek) // the most read first
	}
	if a.Bundle != b.Bundle {
		return strings.Compare(a.Bundle, b.Bundle)
	}
	return strings.Compare(a.Path, b.Path)
}

// sortGrowth orders the rows as the list answers them: growthOrder over the merged page of several databases.
func sortGrowth(rows []GrowthRow) {
	slices.SortFunc(rows, func(a, b GrowthRow) int { return growthOrder(&a, &b) })
}

// growthKind is the class a row is ordered in: 0 the new, 1 those with a ratio, 2 those whose week before is not measured.
func growthKind(r *GrowthRow) int {
	switch {
	case r.New:
		return 0
	case r.Growth != nil:
		return 1
	}
	return 2
}
