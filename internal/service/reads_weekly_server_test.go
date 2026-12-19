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

// The record of the weeks with the test server: the pass at the week's turn, and the growth over the home and a
// base's own database. The counters are grown by their own statement, a direct read at a time; the clock is the
// test's — a Saturday, so the last closed week is the Monday nine days before it.

// saturday is the clock the tests of the record stand at.
var saturday = time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

// growthCountingStore is the home's store as the growth's tests read it: it counts the statements the service asks
// of it for the growth.
type growthCountingStore struct {
	store.Store
	growth int
}

func (c *growthCountingStore) ReadsGrowth(ctx context.Context, last, before, earlier time.Time, minReads, limit int, bundleIDs []string) ([]store.WeekReads, store.WeeksStanding, error) {
	c.growth++
	return c.Store.ReadsGrowth(ctx, last, before, earlier, minReads, limit, bundleIDs)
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

// opened grows a concept's openings by n — a direct read, n times — by the counters' own statement.
func opened(t *testing.T, repo store.Store, id int64, n int) {
	t.Helper()
	require.NoError(t, repo.GrowReads(t.Context(), []store.ReadDelta{{ConceptID: id, Opened: int64(n)}}))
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

// The pass writes a week once, at its turn: a Saturday takes the snapshot of the week that closed the Monday before,
// a day of the same week writes nothing, and the Monday after takes the week that closed. The first week is a
// baseline. The answer names the week and a count a database that wrote.
func TestReadsWeeklyPassTakesAWeekOnceAtItsTurn(t *testing.T) {
	home, _, _ := teststore.StoreOnDB(t)
	ctx := t.Context()
	svc := New(home, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	b, err := svc.CreateBundle(ctx, "agent", "ops", "", "")
	require.NoError(t, err)
	putNotes(t, svc, "ops", "notes/growing", "notes/quiet")
	opened(t, home, noteID(t, home, b, "notes/growing"), 1)

	_, stands, err := home.LatestReadsWeek(ctx)
	require.NoError(t, err)
	assert.False(t, stands, "nothing stands before a pass")

	closed := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	pass, err := svc.ReadsWeeklyPass(ctx, saturday)
	require.NoError(t, err)
	assert.Equal(t, closed, pass.Week)
	require.Len(t, pass.Databases, 1, "the home's database wrote")
	assert.Equal(t, "", pass.Databases[0].Database)
	assert.Equal(t, 1, pass.Databases[0].Rows, "a row the concept that was read")
	assert.Zero(t, pass.Databases[0].Pruned, "eight weeks are kept: the first prunes nothing")

	// A day of the same week: the closed week is recorded, and nothing is written twice.
	opened(t, home, noteID(t, home, b, "notes/growing"), 6)
	pass, err = svc.ReadsWeeklyPass(ctx, saturday.AddDate(0, 0, 1))
	require.NoError(t, err)
	assert.Equal(t, closed, pass.Week)
	assert.Empty(t, pass.Databases, "before the turn no database is in the answer")

	// The turn: the Monday closes the week of the Saturday.
	pass, err = svc.ReadsWeeklyPass(ctx, saturday.AddDate(0, 0, 2))
	require.NoError(t, err)
	assert.Equal(t, closed.AddDate(0, 0, 7), pass.Week)
	require.Len(t, pass.Databases, 1)
	assert.Equal(t, 1, pass.Databases[0].Rows)
	week, stands, err := home.LatestReadsWeek(ctx)
	require.NoError(t, err)
	assert.True(t, stands)
	assert.Equal(t, closed.AddDate(0, 0, 7), week, "the newest week of the record is the one that closed")
}

// The growth over every base's database: with the setting on, a base in a database of its own and a base in the
// home are each read where it lives, and the rows of both stand in one list — the new by their count, then the
// ratios, the greatest first; a document under five reads is not in it. Three passes stand behind every figure: a
// week's reads are the difference of two snapshots, and the week before's reads need the one before that. The
// token's restriction is each statement's filter: a token given one base is answered that base's alone.
func TestGrowthReadsEveryDatabaseWhereABaseLives(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	standTemplate(t, db, dsn)
	ctx := t.Context()
	counting := &growthCountingStore{Store: home}
	svc := New(counting, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{DatabasePerBase: true, OpenDatabase: baseOpener(t, dsn)})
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
	// The baseline: one read a piece, so a row stands for each in every week.
	opened(t, own, busy, 1)
	opened(t, home, homeBusy, 1)
	_, err = svc.ReadsWeeklyPass(ctx, saturday.AddDate(0, 0, -14))
	require.NoError(t, err)
	// The week before: read a little, so the ratio has a record behind it.
	opened(t, own, busy, 2)
	opened(t, home, homeBusy, 3)
	_, err = svc.ReadsWeeklyPass(ctx, saturday.AddDate(0, 0, -7))
	require.NoError(t, err)
	// The last closed week: busy 7 against 2, homeBusy 5 against 3; the fresh ones are first read here; the idle
	// ones stay under five.
	opened(t, own, busy, 7)
	opened(t, own, noteID(t, own, ops, "notes/fresh"), 6)
	opened(t, own, noteID(t, own, ops, "notes/idle"), 2)
	opened(t, home, homeBusy, 5)
	opened(t, home, noteID(t, home, athome, "notes/fresh"), 8)
	opened(t, home, noteID(t, home, athome, "notes/idle"), 4)
	_, err = svc.ReadsWeeklyPass(ctx, saturday)
	require.NoError(t, err)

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
	}, rowLines(got.Rows), "the new by their count, then the ratios, the greatest first; nothing under five reads")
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

// A base whose record does not hold two closed weeks is left out of the list and named in the log — the home's
// rows stand alone —, and the holding is strict: a base whose database cannot be opened ends the growth with
// ErrBaseDatabase naming it. The pass goes on without a database that cannot be opened, as every pass's does.
func TestGrowthLeavesOutABaseWithoutTwoWeeksAndEndsWithAClosedDatabase(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	standTemplate(t, db, dsn)
	ctx := t.Context()
	open := baseOpener(t, dsn)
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
	opened(t, home, homeNote, 1)
	opened(t, own, noteID(t, own, ops, "notes/busy"), 9)

	// Two passes whose opener refuses the base's database: the home's weeks are taken, and the base's are not.
	closed := func(ctx context.Context, database string) (store.Store, error) {
		if database == ops.Database {
			return nil, errors.New("the database was dropped by hand")
		}
		return open(ctx, database)
	}
	dark := New(home, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{DatabasePerBase: true, OpenDatabase: closed})
	t.Cleanup(func() { _ = dark.CloseBaseStores() })
	for _, days := range []int{-14, -7} {
		pass, err := dark.ReadsWeeklyPass(ctx, saturday.AddDate(0, 0, days))
		require.NoError(t, err, "a database that cannot be opened is left out, never an error")
		require.Len(t, pass.Databases, 1)
		assert.Equal(t, "", pass.Databases[0].Database)
		opened(t, home, homeNote, 2)
	}
	// The last closed week: six more, so the week's reads stand over five.
	opened(t, home, homeNote, 6)
	// The third pass reaches the base's database: one closed week stands there, and the growth needs two.
	_, err = svc.ReadsWeeklyPass(ctx, saturday)
	require.NoError(t, err)

	admin := &store.Token{Name: "admin", Scopes: []string{store.ScopeAdmin}}
	got, err := svc.Growth(ctx, admin, saturday)
	require.NoError(t, err)
	assert.True(t, got.Ready, "ready by the home alone: a base's database made late does not hold the list back")
	assert.Equal(t, []string{"athome/notes/home 8 against 2 growth 4 new false 2026-12-07..2026-11-30"}, rowLines(got.Rows))
	assert.Contains(t, logs.String(), "the growth leaves out a database without two closed weeks of reads", "the line is the growth's")
	assert.Contains(t, logs.String(), "database=ops", "and names the database")

	got, err = dark.Growth(ctx, admin, saturday)
	require.ErrorIs(t, err, ErrBaseDatabase)
	assert.ErrorContains(t, err, "ops")
	assert.Nil(t, got)
}
