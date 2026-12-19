package service

// The documents that grow fastest — reads week over week —, measured from the record of the weeks the worker
// makes: a snapshot of every concept's counters at the close of a week, a row a concept a week. A week's reads are
// the difference of two snapshots; the growth reads three weeks and answers a list; a figure without a record
// behind it is never answered. The home's store and every base's database are asked in turn, as the freshness is:
// the token's restriction each statement's filter, the holding strict.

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
	// growthRowsBound is how many rows one database's statement answers at the most, the most read first. A week
	// that holds more documents with GrowthMinReads reads than these is cut by its least read before the ratio orders
	// them: it keeps one answer small, and it is a bound, never a figure.
	growthRowsBound = 500
	// growthDay is how a week is named in the answer: the Monday of the record.
	growthDay = "2006-01-02"
	// whyNotReady is the reason the route answers before two closed weeks stand in any database.
	whyNotReady = "two closed weeks are needed"
)

// WeekStart is the Monday of the week t falls in, at midnight UTC: the week the record names a week by. A week
// closes at its Monday, whatever zone the server keeps.
func WeekStart(t time.Time) time.Time {
	u := t.UTC()
	day := time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
	return day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7))
}

// ClosedWeeks names the three weeks the growth reads at now, each by its Monday: the last closed week — the one
// before to-day's —, the week before it and the one before that.
func ClosedWeeks(now time.Time) (last, before, earlier time.Time) {
	this := WeekStart(now)
	return this.AddDate(0, 0, -7), this.AddDate(0, 0, -14), this.AddDate(0, 0, -21)
}

// ReadsWeeklyCount is what one pass of the record wrote in one database: the rows of the closed week's snapshot
// and the rows of the weeks older than eight that went. Database is "" for the home's, else a base's slug.
type ReadsWeeklyCount struct {
	Database string `json:"database"`
	Rows     int    `json:"rows"`
	Pruned   int    `json:"pruned"`
}

// ReadsWeeklyPass is one pass of the record: the closed week it took, and a count a database that wrote. Before the
// week's turn — the closed week already recorded everywhere — no database is in the answer.
type ReadsWeeklyPass struct {
	Week      time.Time          `json:"week"`
	Databases []ReadsWeeklyCount `json:"databases"`
}

// ReadsWeeklyPass is the worker's pass over the record of the weeks, at now. In every database — the home's, and
// with the setting on every base's own, in turn — the last closed week is asked of the record: where it already
// stands nothing is written; where it does not, one snapshot of every concept's counters is taken for it, in bounded
// pages, and the rows of the weeks older than WeeksKept are pruned. The first closed week a pass takes is a
// baseline. A database that cannot be opened is left out and named in the log, as every pass's; another error ends
// the pass with it — what the databases before it wrote stands, and the next pass writes nothing twice.
func (s *Service) ReadsWeeklyPass(ctx context.Context, now time.Time) (*ReadsWeeklyPass, error) {
	last, _, _ := ClosedWeeks(now)
	out := &ReadsWeeklyPass{Week: last, Databases: []ReadsWeeklyCount{}}
	keep := last.AddDate(0, 0, -7*(store.WeeksKept-1))
	err := s.walkDatabases(ctx, "reads-weekly", func(ctx context.Context, repo store.Store, database string) error {
		latest, stands, err := repo.LatestReadsWeek(ctx)
		if err != nil {
			return fmt.Errorf("%s: %w", passDatabase(database), err)
		}
		if stands && !latest.Before(last) {
			return nil // the closed week is recorded: before the next turn nothing is written
		}
		rows, err := repo.SnapshotReads(ctx, last, now)
		if err != nil {
			return fmt.Errorf("%s: %w", passDatabase(database), err)
		}
		pruned, err := repo.PruneReadsWeekly(ctx, keep)
		if err != nil {
			return fmt.Errorf("%s: %w", passDatabase(database), err)
		}
		out.Databases = append(out.Databases, ReadsWeeklyCount{Database: database, Rows: rows, Pruned: pruned})
		return nil
	})
	return out, wrap("the record of a week", err)
}

// passDatabase names a database in an error: the home's by its name, a base's by its slug.
func passDatabase(database string) string {
	if database == "" {
		return "the home"
	}
	return database
}

// GrowthWeeks names the two weeks a row is read over: the last closed week and the one before it, by their Mondays.
type GrowthWeeks struct {
	Last   string `json:"last"`
	Before string `json:"before"`
}

// GrowthRow is one document of the list. ReadsLastWeek and ReadsWeekBefore are the reads of the two weeks, as Use
// weighs them; ReadsWeekBefore is null when the week before it was not recorded — the record's first two weeks —, and
// Growth, the ratio of the two, is null then and when New is true: a document with no reads the week before is new,
// and a ratio against nothing is not a number. A read is a count and a figure to three decimals at the most.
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

// GrowthView is the answer of the growth: ready — two closed weeks stand in a database the token may read — and
// the documents read more in the last closed week than the one before, the first GrowthRows; or, before two closed
// weeks stand, no row and the reason.
type GrowthView struct {
	Ready  bool        `json:"ready"`
	Reason string      `json:"reason,omitempty"`
	Rows   []GrowthRow `json:"rows"`
}

// Growth lists the documents that grow fastest, at now: the last closed week against the one before it, in the
// token's bundles. The home's store is asked once, and with the setting of a database a base off it answers whole.
// With the setting on, every base of the caller's that lives in a database of its own is asked there, in turn — a
// batch of stores held at a time, strict: a database that cannot be opened ends the answer with its error. A
// database where two closed weeks do not stand is left out and named in the log, as a base's database made a week
// ago is until its second; when no database stands them the list is not ready. The names are the registry's, read
// in the home: a base whose row the registry does not hold is named by its id.
func (s *Service) Growth(ctx context.Context, tok *store.Token, now time.Time) (*GrowthView, error) {
	if tok == nil {
		return nil, fmt.Errorf("the growth: %w", ErrForbidden)
	}
	last, before, earlier := ClosedWeeks(now)
	weeks := GrowthWeeks{Last: last.Format(growthDay), Before: before.Format(growthDay)}
	out := &GrowthView{Rows: []GrowthRow{}}
	var answered []growthPart
	ask := func(repo store.Store, name string) error {
		part, stood, err := repo.ReadsGrowth(ctx, last, before, earlier, GrowthMinReads*readWeight, growthRowsBound, tok.BundleIDs)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if !stood.Last || !stood.Before {
			s.logger.Warn("capsa: the growth leaves out a database without two closed weeks of reads", "database", name)
			return nil
		}
		out.Ready = true
		answered = append(answered, growthPart{rows: part, stood: stood})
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
		rows = append(rows, growthRows(part.rows, part.stood, names, weeks)...)
	}
	sortGrowth(rows)
	out.Rows = rows[:min(len(rows), GrowthRows)]
	if !out.Ready {
		out.Reason = whyNotReady
	}
	return out, nil
}

// growthPart is one database's answer to the growth: its rows and the weeks that stand in it.
type growthPart struct {
	rows  []store.WeekReads
	stood store.WeeksStanding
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

// growthRows is the arithmetic of the list over one database's answer: a document's reads in the last closed week are
// its snapshot less the one of the week before — a document with no snapshot there had no reads by then, and its
// whole count is the week's —; the week before's reads are that snapshot less the one of the week before that,
// when that week stands in the database: a document with no row in a standing week had no reads in it. Where the
// week before that does not stand — the record's first two weeks —, the week before's reads are not measured and
// the row says so. The store has left out every document under GrowthMinReads; the order is growthOrder's.
func growthRows(rows []store.WeekReads, stood store.WeeksStanding, names map[string]store.Bundle, weeks GrowthWeeks) []GrowthRow {
	out := make([]GrowthRow, 0, len(rows))
	for _, r := range rows {
		last := r.Last.Use - r.Before.Use
		row := GrowthRow{Bundle: r.BundleID, Path: r.Path, Title: r.Title, Weeks: weeks, ReadsLastWeek: rounded(float64(last) / readWeight)}
		if b, named := names[r.BundleID]; named {
			row.Bundle = b.Slug
		}
		var before int64
		switch {
		case !r.Before.Stands:
			// No snapshot the week before: no reads by its close — new, and the count alone.
		case !stood.Earlier:
			out = append(out, row)
			continue // the week before that is not recorded: the week before's reads are not measured
		default:
			before = r.Before.Use - r.Earlier.Use
		}
		switch {
		case before == 0:
			row.New = true // no reads the week before: new, whatever stood
		case before > 0:
			row.ReadsWeekBefore = new(rounded(float64(before) / readWeight))
			row.Growth = new(math.Round(float64(last)/float64(before)*10) / 10)
		}
		out = append(out, row)
	}
	return out
}

// growthOrder is the list's order: the new documents first, by their reads; then those with a ratio, the greatest
// first and by the reads among equals; then those whose week before is not measured, by their reads; among equals
// by base and path.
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
	return strings.Compare(a.Bundle+"/"+a.Path, b.Bundle+"/"+b.Path)
}

// sortGrowth orders the rows as the list answers them: growthOrder over the slice.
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
