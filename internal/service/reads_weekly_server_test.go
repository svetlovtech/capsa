package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// The record of the weeks with the test server: the pass prunes in every database; the growth over the home and a
// base's own database; and the week a read is written in is the clock's — one clock for the read, the pass and the
// growth. The counters are grown by their own statement where the test names the week, and by a read of the service
// where the clock does. The clock is the test's — a Saturday, so the last closed week is the Monday twelve days
// before it.

// saturday is the clock the tests of the record stand at.
var saturday = time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

// closed is the last closed week at saturday, by its Monday; theWeekBefore the week before it.
var (
	closed        = time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	theWeekBefore = closed.AddDate(0, 0, -7)
)

// growthCountingStore is the home's store as the growth's tests read it: it counts the statements the service asks
// of it for the growth.
type growthCountingStore struct {
	store.Store
	growth int
}

func (c *growthCountingStore) ReadsGrowth(ctx context.Context, last, before time.Time, minReads, limit int, bundleIDs []string) ([]store.WeekReads, store.WeeksStanding, error) {
	c.growth++
	return c.Store.ReadsGrowth(ctx, last, before, minReads, limit, bundleIDs)
}

// readNote is a note of a base, read in the tests.
func readNote(slug, path string) string {
	return "---\ntype: Note\n---\n# " + slug + " " + path + "\n\nA note of the base.\n"
}

// putNotes stores a note a path in a base, as an agent writes.
func putNotes(t *testing.T, svc *Service, slug string, paths ...string) {
	t.Helper()
	writer := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	for _, path := range paths {
		_, _, err := svc.PutConcept(t.Context(), writer, slug, path, readNote(slug, path))
		require.NoError(t, err, slug+" "+path)
	}
}

// noteID is the id of a note the store holds.
func noteID(t *testing.T, repo store.Store, b *store.Bundle, path string) int64 {
	t.Helper()
	c, err := repo.GetConceptOf(t.Context(), b, path)
	require.NoError(t, err, path)
	return c.ID
}

// opened grows a concept's openings by n — a direct read, n times — by the counters' own statement, in the week given.
func opened(t *testing.T, repo store.Store, id int64, n int, week time.Time) {
	t.Helper()
	require.NoError(t, repo.GrowReads(t.Context(), []store.ReadDelta{{ConceptID: id, Opened: int64(n)}}, week))
}

// readAt is a read of a table's case: n openings in a week.
type readAt struct {
	week time.Time
	n    int
}

// figure is a row's figure in words: «—» where none stands, so a null is never read as a zero.
func figure(f *float64) string {
	if f == nil {
		return "—"
	}
	return strconv.FormatFloat(*f, 'f', -1, 64)
}

// rowLines are the rows of a list as the tests compare them: the base and the path, the reads of the two weeks, the
// ratio, new, and the weeks. The title is the store's, read from the frontmatter: none of these notes names one.
func rowLines(rows []GrowthRow) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, fmt.Sprintf("%s/%s %s against %s growth %s new %v %s..%s", r.Bundle, r.Path, figure(&r.ReadsLastWeek),
			figure(r.ReadsWeekBefore), figure(r.Growth), r.New, r.Weeks.Last, r.Weeks.Before))
	}
	return out
}

// The pass prunes in every database: a read nine weeks back — older than the eight kept — goes in the home and in a
// base's own database, and nothing else does; a pass that runs again finds nothing. No row is written by it.
func TestReadsWeeklyPassPrunesInEveryDatabase(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	teststore.StandTemplate(t, db, dsn)
	ctx := t.Context()
	svc := New(home, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{DatabasePerBase: true, OpenDatabase: teststore.BaseOpener(t, dsn)})
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	ops, err := svc.CreateBundle(ctx, "agent", "ops", "", "")
	require.NoError(t, err)
	// A base made with the setting off lives in the home; the service with it on reads it there.
	athome, err := New(home, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{}).CreateBundle(ctx, "agent", "athome", "", "")
	require.NoError(t, err)
	putNotes(t, svc, "ops", "notes/busy")
	putNotes(t, svc, "athome", "notes/busy")
	own, err := svc.storeOf(ctx, ops)
	require.NoError(t, err, "the base's own database")
	old := closed.AddDate(0, 0, -7*store.WeeksKept)
	opened(t, own, noteID(t, own, ops, "notes/busy"), 1, old)
	opened(t, own, noteID(t, own, ops, "notes/busy"), 6, closed)
	opened(t, home, noteID(t, home, athome, "notes/busy"), 1, old)
	opened(t, home, noteID(t, home, athome, "notes/busy"), 5, closed)

	pass, err := svc.ReadsWeeklyPass(ctx, saturday)
	require.NoError(t, err)
	assert.Equal(t, closed, pass.Week)
	assert.ElementsMatch(t, []ReadsWeeklyCount{{Database: "", Pruned: 1}, {Database: ops.Database, Pruned: 1}}, pass.Databases,
		"the home's database and the base's own — named as the registry names it —: a row each")
	for _, c := range []struct {
		repo store.Store
		b    *store.Bundle
	}{{own, ops}, {home, athome}} {
		// The week before the last closed one is not measured (the old week was pruned): the read of the last closed week
		// stands in the answer; asked against its own week, a document read the same is in no row of documents read more.
		rows, stood, err := c.repo.ReadsGrowth(ctx, closed, closed.AddDate(0, 0, -7), 0, 10, nil)
		require.NoError(t, err)
		require.Len(t, rows, 1, "the read of the last closed week stands: nothing else was pruned")
		assert.Equal(t, "notes/busy", rows[0].Path)
		assert.Equal(t, store.WeeksStanding{First: closed, Stands: true}, stood, "the old week is gone: the record begins at the last closed one")
	}
	pass, err = svc.ReadsWeeklyPass(ctx, saturday)
	require.NoError(t, err)
	assert.Empty(t, pass.Databases, "nothing is left to prune, and no database is in the answer")
}

// The growth over every base's database: with the setting on, a base in a database of its own and a base in the
// home are each read where it lives, and the rows of both stand in one list — the growth's order, written in the
// store's statement over each and again in Go over the two pages merged: the new by their count, then the ratios,
// the greatest first; a document under five reads is not in it. Each read wrote its own week's row: no pass stands
// behind a figure. The token's restriction is each statement's filter: a token given one base is answered that
// base's alone.
func TestGrowthReadsEveryDatabaseWhereABaseLives(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	teststore.StandTemplate(t, db, dsn)
	ctx := t.Context()
	counting := &growthCountingStore{Store: home}
	svc := New(counting, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{DatabasePerBase: true, OpenDatabase: teststore.BaseOpener(t, dsn)})
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	ops, err := svc.CreateBundle(ctx, "agent", "ops", "", "")
	require.NoError(t, err)
	// A base made with the setting off lives in the home; the service with it on reads it there.
	athome, err := New(home, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{}).CreateBundle(ctx, "agent", "athome", "", "")
	require.NoError(t, err)
	putNotes(t, svc, "ops", "notes/busy", "notes/fresh", "notes/idle")
	putNotes(t, svc, "athome", "notes/busy", "notes/fresh", "notes/idle")
	own, err := svc.storeOf(ctx, ops)
	require.NoError(t, err, "the base's own database")
	busy := noteID(t, own, ops, "notes/busy")
	homeBusy := noteID(t, home, athome, "notes/busy")
	// The week before: read a little, so the ratio has a row behind it.
	opened(t, own, busy, 2, theWeekBefore)
	opened(t, home, homeBusy, 3, theWeekBefore)
	// The last closed week: busy 7 against 2, homeBusy 5 against 3; the fresh ones are first read here; the idle
	// ones stay under five.
	opened(t, own, busy, 7, closed)
	opened(t, own, noteID(t, own, ops, "notes/fresh"), 6, closed)
	opened(t, own, noteID(t, own, ops, "notes/idle"), 2, closed)
	opened(t, home, homeBusy, 5, closed)
	opened(t, home, noteID(t, home, athome, "notes/fresh"), 8, closed)
	opened(t, home, noteID(t, home, athome, "notes/idle"), 4, closed)

	admin := &store.Token{Name: "admin", Scopes: []string{store.ScopeAdmin}}
	got, err := svc.Growth(ctx, admin, saturday)
	require.NoError(t, err)
	assert.True(t, got.Ready)
	assert.Empty(t, got.Reason)
	assert.Equal(t, []string{
		"athome/notes/fresh 8 against — growth — new true 2026-12-07..2026-11-30",
		"ops/notes/fresh 6 against — growth — new true 2026-12-07..2026-11-30",
		"ops/notes/busy 7 against 2 growth 3.5 new false 2026-12-07..2026-11-30",
		"athome/notes/busy 5 against 3 growth 1.7 new false 2026-12-07..2026-11-30",
	}, rowLines(got.Rows), "one order over the two pages: the new by their count, then the ratios, the greatest first; nothing under five reads")
	assert.Equal(t, 1, counting.growth, "the home's store is asked once")

	restricted := &store.Token{Name: "reader", Scopes: []string{store.ScopeRead}, BundleIDs: []string{athome.ID}}
	got, err = svc.Growth(ctx, restricted, saturday)
	require.NoError(t, err)
	assert.True(t, got.Ready)
	assert.Equal(t, []string{
		"athome/notes/fresh 8 against — growth — new true 2026-12-07..2026-11-30",
		"athome/notes/busy 5 against 3 growth 1.7 new false 2026-12-07..2026-11-30",
	}, rowLines(got.Rows), "the base of the home alone")
	assert.Equal(t, 2, counting.growth, "a read asks the home's store once: a base in the home asks no database of its own")
}

// A base whose record holds one closed week alone — first read in the last closed one — is left out of the list and
// named in the log with the Monday its record began on — the home's rows stand alone —, and the holding is strict:
// a base whose database cannot be opened ends the growth with ErrBaseDatabase naming it. The pass goes on without a
// database that cannot be opened, as every pass's does.
func TestGrowthLeavesOutABaseWithoutTwoWeeksAndEndsWithAClosedDatabase(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	teststore.StandTemplate(t, db, dsn)
	ctx := t.Context()
	open := teststore.BaseOpener(t, dsn)
	var logs bytes.Buffer
	svc := New(home, nil, slog.New(slog.NewTextHandler(&logs, nil)), Config{DatabasePerBase: true, OpenDatabase: open})
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	ops, err := svc.CreateBundle(ctx, "agent", "ops", "", "")
	require.NoError(t, err)
	athome, err := New(home, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{}).CreateBundle(ctx, "agent", "athome", "", "")
	require.NoError(t, err, "a base in the home: the registry's row names no database")
	putNotes(t, svc, "ops", "notes/busy")
	putNotes(t, svc, "athome", "notes/home")
	own, err := svc.storeOf(ctx, ops)
	require.NoError(t, err)
	homeNote := noteID(t, home, athome, "notes/home")
	opened(t, home, homeNote, 2, theWeekBefore)
	opened(t, home, homeNote, 6, closed)
	opened(t, own, noteID(t, own, ops, "notes/busy"), 9, closed)

	admin := &store.Token{Name: "admin", Scopes: []string{store.ScopeAdmin}}
	got, err := svc.Growth(ctx, admin, saturday)
	require.NoError(t, err)
	assert.True(t, got.Ready, "ready by the home alone: a base first read in the last closed week does not hold the list back")
	assert.Equal(t, []string{"athome/notes/home 6 against 2 growth 3 new false 2026-12-07..2026-11-30"}, rowLines(got.Rows))
	assert.Contains(t, logs.String(), "the growth leaves out a database whose record does not cover the two closed weeks", "the line is the growth's")
	assert.Contains(t, logs.String(), "first_week=2026-12-07", "and the Monday its record began on")
	assert.Contains(t, logs.String(), "database=ops", "and names the database")

	dark := New(home, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{DatabasePerBase: true, OpenDatabase: func(ctx context.Context, database string) (store.Store, error) {
		if database == ops.Database {
			return nil, errors.New("the database was dropped by hand")
		}
		return open(ctx, database)
	}})
	t.Cleanup(func() { _ = dark.CloseBaseStores() })
	got, err = dark.Growth(ctx, admin, saturday)
	require.ErrorIs(t, err, ErrBaseDatabase)
	assert.ErrorContains(t, err, "ops")
	assert.Nil(t, got)
}

// The readiness of the growth is the coverage of the record, not a row in each of the two weeks asked: a week with
// no read leaves no row, so a database is ready whose record began at or before the week before the last closed
// one. The case the review named — reads in the week three back, none in the week two back, six openings in the last
// closed week — is ready, and its document is new with six reads. A record that began in the last closed week, or in
// the current one, is not ready and names the reason; an established record with no read in the last closed week is
// ready and answers no row. Each case has a home of its own: the record begins where the case reads first.
func TestGrowthIsReadyByTheCoverageOfTheRecord(t *testing.T) {
	threeBack, thisWeek := theWeekBefore.AddDate(0, 0, -7), closed.AddDate(0, 0, 7)
	cases := []struct {
		name  string
		reads []readAt
		ready bool
		rows  []string
	}{
		{
			name:  "read three weeks back, idle two back, six openings in the last closed week: ready, the document new",
			reads: []readAt{{threeBack, 1}, {closed, 6}},
			ready: true,
			rows:  []string{"ops/notes/read 6 against — growth — new true 2026-12-07..2026-11-30"},
		},
		{
			name:  "the record began in the last closed week: not ready",
			reads: []readAt{{closed, 9}},
			rows:  []string{},
		},
		{
			name:  "the record began in the current week: not ready",
			reads: []readAt{{thisWeek, 5}},
			rows:  []string{},
		},
		{
			name:  "an established record, no read in the last closed week: ready and no row",
			reads: []readAt{{threeBack, 1}, {theWeekBefore, 2}},
			ready: true,
			rows:  []string{},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home, _, _ := teststore.StoreOnDB(t)
			ctx := t.Context()
			svc := New(home, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
			ops, err := svc.CreateBundle(ctx, "agent", "ops", "", "")
			require.NoError(t, err)
			putNotes(t, svc, "ops", "notes/read")
			id := noteID(t, home, ops, "notes/read")
			for _, r := range c.reads {
				opened(t, home, id, r.n, r.week)
			}
			got, err := svc.Growth(ctx, &store.Token{Name: "admin", Scopes: []string{store.ScopeAdmin}}, saturday)
			require.NoError(t, err)
			assert.Equal(t, c.ready, got.Ready)
			if c.ready {
				assert.Empty(t, got.Reason, "a covered week with no read is ready and empty, never the reason")
			} else {
				assert.Equal(t, whyNotReady, got.Reason)
			}
			assert.Equal(t, c.rows, rowLines(got.Rows))
		})
	}
}

// The week a read is written in is the clock's: a read is counted in the week of the service's clock, whatever
// hour the pass runs at. A document with no read in the closed week and five after the Monday that closed it is in
// no row of that closed week — the week of the five is not closed yet, and is not asked —; asked the Monday after,
// it answers the five.
func TestTheWeekOfAReadIsTheClocks(t *testing.T) {
	home, _, _ := teststore.StoreOnDB(t)
	ctx := t.Context()
	svc := New(home, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	_, err := svc.CreateBundle(ctx, "agent", "ops", "", "")
	require.NoError(t, err)
	putNotes(t, svc, "ops", "notes/early", "notes/late")
	admin := &store.Token{Name: "admin", Scopes: []string{store.ScopeAdmin}}
	at := theWeekBefore.Add(time.Hour)
	svc.Clock(func() time.Time { return at })
	// The week before: the record begins with one read.
	_, err = svc.OpenConcept(ctx, admin, "ops", "notes/early")
	require.NoError(t, err)
	// The closed week: five of one document, none of the other.
	at = closed.Add(time.Hour)
	for range 5 {
		_, err = svc.OpenConcept(ctx, admin, "ops", "notes/early")
		require.NoError(t, err)
	}
	// The Monday that closed it, an hour after: five of the other — in the week that is not closed.
	at = closed.AddDate(0, 0, 7).Add(time.Hour)
	for range 5 {
		_, err = svc.OpenConcept(ctx, admin, "ops", "notes/late")
		require.NoError(t, err)
	}
	got, err := svc.Growth(ctx, admin, at)
	require.NoError(t, err)
	require.True(t, got.Ready)
	assert.Equal(t, []string{"ops/notes/early 5 against 1 growth 5 new false 2026-12-07..2026-11-30"}, rowLines(got.Rows),
		"the closed week answers none for the document read after its Monday: that week is not asked")
	// The Monday after closes the week of the five.
	at = closed.AddDate(0, 0, 14).Add(time.Hour)
	got, err = svc.Growth(ctx, admin, at)
	require.NoError(t, err)
	require.True(t, got.Ready)
	assert.Equal(t, []string{"ops/notes/late 5 against — growth — new true 2026-12-14..2026-12-07"}, rowLines(got.Rows))
}
