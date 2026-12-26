package postgres

import (
	"database/sql"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The marks of a review on two connections of one server: the note's row and every source's row are held FOR
// SHARE by a mark's transaction from their read to its commit, so a prune of the source and a write of it wait
// for it. One connection holds the mark's transaction by hand — reviewMarkTx, its commit not made — and the
// store's own prune and write run on another. No time is measured: each wait ends on the lock's timeout, which
// the server reports by its SQLSTATE.

// lockNotAvailable is the SQLSTATE of a statement that gave up its wait for a lock (lock_timeout).
const lockNotAvailable = "55P03"

// aMillisecond is longer than the store's stamp of a write: a source is a change when its write stands in a
// millisecond after the note's, and two writes of one test may land in one.
const aMillisecond = 2 * time.Millisecond

const (
	reviewNote  = "notes/summary"
	reviewRule  = "policy/rule"
	reviewActor = "admin:ada"
)

var reviewMarkedAt = time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)

// aReviewCandidate seeds a base with one candidate of source_changed — a note linking a source that an import
// wrote again after the note — and answers the bundle and the candidate's one source, as it stands.
func aReviewCandidate(t *testing.T, s *Store) (*store.Bundle, store.ReviewSource) {
	t.Helper()
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "kb", "", "0.3", nil)
	require.NoError(t, err)
	writes := 0
	write := func(path string, imported bool, links ...store.LinkInput) int {
		writes++
		body := path + ", as written the " + string(rune('0'+writes)) + " time"
		res, err := s.UpsertConceptIn(ctx, &store.Concept{BundleID: b.ID, Path: path, Type: "Note", Title: path, Status: okf.StatusStable,
			Content: body, ContentHash: body}, b, "editor", store.WriteOptions{Imported: imported, Links: links})
		require.NoError(t, err)
		return res.Version
	}
	write(reviewRule, true)
	// The sleeps only part the stamps of the three writes. A slow machine widens the gaps between them, never
	// narrows one: the sleep is a floor under each gap, not a measure of it.
	time.Sleep(aMillisecond)
	write(reviewNote, true, store.LinkInput{Kind: okf.EdgeLink, Path: reviewRule})
	time.Sleep(aMillisecond)
	version := write(reviewRule, true)
	page, counts, err := s.ReviewSourceChanged(ctx, b.ID, "", 50)
	require.NoError(t, err)
	require.Equal(t, 1, counts.Open, "one candidate")
	require.Len(t, page, 1)
	require.Equal(t, []store.ReviewSource{{Path: reviewRule, Version: version}}, page[0].Sources)
	return b, page[0].Sources[0]
}

// theSource is the concept of the source, as a write outside an import makes it: a new version.
func theSource(b *store.Bundle, body string) *store.Concept {
	return &store.Concept{BundleID: b.ID, Path: reviewRule, Type: "Note", Title: reviewRule, Status: okf.StatusStable, Content: body, ContentHash: body}
}

// locksTimeOut makes every session the store opens from now on give up a wait for a lock after the timeout. The
// setting is the database's, not SET LOCAL: the store opens its own transactions, and a statement of the store's
// has no transaction of the test's to stand in. The idle connections, made before, are closed, so the next
// statement opens a session under the setting; the transaction the first connection holds stands.
func locksTimeOut(t *testing.T, db *sql.DB) {
	t.Helper()
	var name string
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT current_database()`).Scan(&name))
	_, err := db.ExecContext(t.Context(), `ALTER DATABASE "`+name+`" SET lock_timeout = '300ms'`)
	require.NoError(t, err)
	db.SetMaxIdleConns(0)
}

// timedOutLock says the statement ended on the server: it gave up its wait for a lock.
func timedOutLock(t *testing.T, err error) {
	t.Helper()
	var own *Error
	require.ErrorAs(t, err, &own, "the server's own answer: %v", err)
	assert.Equal(t, lockNotAvailable, own.SQLState, "a wait for a lock that ran out")
}

// heldMark is a mark's transaction on a connection of its own: the base's row, the note's row and the source's
// held, the revisions found standing, the mark and its audit row written — and the commit not made, for the
// caller to make.
func heldMark(t *testing.T, db *sql.DB, b *store.Bundle, source store.ReviewSource) *sql.Tx {
	t.Helper()
	m := &store.ReviewMark{BundleID: b.ID, Path: reviewNote, Version: 1, Mark: store.ReviewMarkConfirmed,
		Digest: store.ReviewDigest([]store.ReviewSource{source}), MarkedBy: reviewActor, MarkedAt: reviewMarkedAt}
	a, err := db.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	current, neverCurrent := listsOf(store.TypeRules()) // the lists an open builds
	require.NoError(t, reviewMarkTx(t.Context(), a, m, store.AuditRow{Actor: reviewActor, Action: store.ActionReviewSeen}, current, neverCurrent))
	return a
}

// openCandidates is the candidates the base still asks about, and their count.
func openCandidates(t *testing.T, s *Store, b *store.Bundle) (page []store.ReviewSourceChange, open int) {
	t.Helper()
	page, counts, err := s.ReviewSourceChanged(t.Context(), b.ID, "", 50)
	require.NoError(t, err)
	return page, counts.Open
}

// A mark's transaction that validated a source before a prune of it committed writes its mark after the prune:
// the prune waits for the mark's transaction instead, and once the mark is committed the prune takes the mark
// with the source. No stale mark outlives the prune.
func TestAPruneOfASourceWaitsForTheMarksTransaction(t *testing.T) {
	s, db := storeOnItsDatabase(t)
	ctx := t.Context()
	b, source := aReviewCandidate(t, s)
	a := heldMark(t, db, b, source)
	defer func() { _ = a.Rollback() }()

	locksTimeOut(t, db)
	_, _, err := s.DeleteConceptsNotIn(ctx, b.ID, []string{reviewNote}, nil)
	timedOutLock(t, err)

	// The mark commits; the prune stands, and takes the mark with the source.
	require.NoError(t, a.Commit())
	gone, _, err := s.DeleteConceptsNotIn(ctx, b.ID, []string{reviewNote}, nil)
	require.NoError(t, err)
	assert.Equal(t, int64(1), gone)
	unseen := store.AuditRow{Actor: reviewActor, Action: store.ActionReviewUnseen}
	require.ErrorIs(t, s.ClearReviewMark(ctx, b.ID, reviewNote, unseen), store.ErrNotFound, "no mark outlives the prune of its source")
}

// A mark's transaction that validated a source at a version before a write of it committed writes its mark after
// the write, over a mark left on the newer version meanwhile: the write waits for the mark's transaction instead,
// and once the mark is committed it stands at its new version, which the mark is not left on — the candidate is
// open again until it is marked for the version that stands. No stale mark replaces a newer one.
func TestAWriteOfASourceWaitsForTheMarksTransaction(t *testing.T) {
	s, db := storeOnItsDatabase(t)
	ctx := t.Context()
	b, source := aReviewCandidate(t, s)
	a := heldMark(t, db, b, source)
	defer func() { _ = a.Rollback() }()

	locksTimeOut(t, db)
	_, err := s.UpsertConceptIn(ctx, theSource(b, "policy/rule, written once more"), b, "editor", store.WriteOptions{})
	timedOutLock(t, err)

	// The mark commits; the write stands, at the next version.
	require.NoError(t, a.Commit())
	made, err := s.UpsertConceptIn(ctx, theSource(b, "policy/rule, written once more"), b, "editor", store.WriteOptions{})
	require.NoError(t, err)
	next := store.ReviewSource{Path: reviewRule, Version: made.Version}
	assert.Equal(t, source.Version+1, next.Version, "the write that waited made one version")

	// The mark is the old revisions': it stands for nothing, and the candidate is open again.
	page, total := openCandidates(t, s, b)
	require.Equal(t, 1, total, "open again, until it is marked for the version that stands")
	require.Len(t, page, 1)
	assert.Equal(t, []store.ReviewSource{next}, page[0].Sources, "with the source as it stands")
	assert.Empty(t, reviewedNotes(t, s, b), "the mark of the version before stands for nothing")

	// Marked for the version that stands, it stands; the mark of the version before is written over.
	m := &store.ReviewMark{BundleID: b.ID, Path: reviewNote, Version: 1, Mark: store.ReviewMarkConfirmed,
		Digest: store.ReviewDigest([]store.ReviewSource{next}), MarkedBy: reviewActor, MarkedAt: reviewMarkedAt}
	require.NoError(t, s.SetReviewMark(ctx, m, store.AuditRow{Actor: reviewActor, Action: store.ActionReviewSeen}))
	_, total = openCandidates(t, s, b)
	assert.Zero(t, total)
	assert.Len(t, reviewedNotes(t, s, b), 1, "one mark: the newer's")
	entries, err := s.AuditAfter(ctx, 0, 20)
	require.NoError(t, err)
	assert.Len(t, entries, 2, "each mark its row: the writer's leaves none")
}

// reviewedNotes is the marks of the base that still stand.
func reviewedNotes(t *testing.T, s *Store, b *store.Bundle) []store.ReviewSourceChange {
	t.Helper()
	rows, _, err := s.ReviewMarkedStanding(t.Context(), b.ID, "", 50)
	require.NoError(t, err)
	return rows
}
