package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// A write is stamped with the start of its transaction — now(), in changeConcept — and not with the moment it
// commits. The note's write is held open by hand: its row stamped as the store's write stamps it, the commit not
// made. A write of the source, the store's own, begins after it and commits before it. The source is stamped
// the later, and the note stands a candidate once both stand — a note written leaves the review only when no
// source is stamped later than it.

// aFloor is longer than the store's stamp's resolution: it stands between the note's stamp and the beginning
// of the source's write, so the two stamps are never one millisecond.
const aFloor = 5 * time.Millisecond

// theNote is the concept of the note, as a write outside an import makes it: linking the source.
func theNote(b *store.Bundle, body string) *store.Concept {
	return &store.Concept{BundleID: b.ID, Path: reviewNote, Type: "Note", Title: reviewNote, Status: okf.StatusStable, Content: body, ContentHash: body}
}

// theNoteWrite is a write of the note outside an import, its link to the source kept.
func theNoteWrite() store.WriteOptions {
	return store.WriteOptions{Links: []store.LinkInput{{Kind: okf.EdgeLink, Path: reviewRule}}}
}

func TestAWriteIsStampedWithTheStartOfItsTransaction(t *testing.T) {
	s, db := storeOnItsDatabase(t)
	ctx := t.Context()
	b, _ := aReviewCandidate(t, s)

	// The note written after its source leaves the review: no source is stamped later than it.
	_, err := s.UpsertConceptIn(ctx, theNote(b, reviewNote+", written after its source"), b, "editor", theNoteWrite())
	require.NoError(t, err)
	_, total := openCandidates(t, s, b)
	require.Zero(t, total, "the note written after its source is no candidate")

	// The note is stamped in a transaction that stands open.
	held, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = held.Rollback() }()
	_, err = held.ExecContext(ctx, `UPDATE concepts SET updated_at = now() WHERE bundle_id = $1 AND path = $2`, b.ID, reviewNote)
	require.NoError(t, err)
	_, err = held.ExecContext(ctx, `SELECT pg_sleep($1)`, aFloor.Seconds())
	require.NoError(t, err)

	// The source is written while the note's stands open: the write waits for no row of the note's, and commits.
	within, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	made, err := s.UpsertConceptIn(within, theSource(b, reviewRule+", written while the note's write stands open"), b, "editor", store.WriteOptions{})
	require.NoError(t, err)
	require.NoError(t, held.Commit())

	// The source began its transaction after the note's did: it is stamped the later, and the note stands a
	// candidate, though its write committed last.
	page, total := openCandidates(t, s, b)
	assert.Equal(t, 1, total, "the note stands a candidate")
	require.Len(t, page, 1)
	assert.Equal(t, []store.ReviewSource{{Path: reviewRule, Version: made.Version}}, page[0].Sources, "with the source as it stands")

	// Written again, after the source, the note leaves the review.
	_, err = s.UpsertConceptIn(ctx, theNote(b, reviewNote+", written once more"), b, "editor", theNoteWrite())
	require.NoError(t, err)
	_, total = openCandidates(t, s, b)
	assert.Zero(t, total, "no source is stamped later than the note")
}
