package postgres

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// A gone-write under a listing against the mark of a live write in flight. The concept's row is held by hand, so
// the gone-write stands past its first read of the asset's row — at the concept's row, where changeConcept takes
// it — and the unchanged lane's mark lands meanwhile: it writes the asset's row alone. No time is measured: each
// wait ends on a state the server reports.

// aListedFile seeds a connection and one file of it, pending, and a listing that named no file: the file is
// absent under the number the listing took.
func aListedFile(t *testing.T, s *Store) (*store.Bundle, *store.Connection, store.UpsertConceptResult, int) {
	t.Helper()
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", nil)
	require.NoError(t, err)
	made, err := s.CreateConnection(ctx, &store.Connection{BundleID: b.ID, Provider: "gdrive", Title: "Papers", Root: "folder-1",
		MaxMB: 20, NextPassAt: time.Now().Add(time.Hour), State: store.ConnectionActive}, `{"refresh_token":"fixture"}`,
		store.AuditRow{Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	one, err := s.UpsertConceptIn(ctx, aFileConcept(b.ID, "one"), b, "tok", store.WriteOptions{Asset: &store.AssetInput{
		ConnectionID: made.ID, ExternalID: "ext-1", Kind: store.AssetConnection, Name: "one", Path: "folder-1/one",
		MediaType: "application/pdf", Size: 12, State: store.AssetPending}})
	require.NoError(t, err)
	page := &store.ListingPage{Start: true, IDs: []string{"ext-9"}}
	landed, err := s.ConnectionSynced(ctx, made.ID, "", "list-1", time.Now().Add(time.Hour), nil, page)
	require.NoError(t, err)
	require.True(t, landed)
	require.Positive(t, page.Number)
	return b, made, one, page.Number
}

// aFileConcept is a concept of the type Asset with the body named, at the one path the fixture's file stands.
func aFileConcept(bundleID, body string) *store.Concept {
	const path = "files/one"
	sum := sha256.Sum256([]byte(body))
	return &store.Concept{BundleID: bundleID, Path: path, Type: okf.AssetType, Title: path, Status: "stable",
		Frontmatter: []byte(`{"type":"Asset"}`), Content: "---\ntype: Asset\n---\n" + body,
		ContentHash: hex.EncodeToString(sum[:])}
}

// A gone-write that read the row before a mark landed reads it again under the concept's row: the mark landed in
// between is found, the write answers ErrAssetNamed, and neither the row nor the concept is written. Without the
// second read the upsert kept the mark, set the row gone, and the concept went to the trash under the version the
// write answered — a file the listing named.
func TestAGoneWriteReadsTheMarkAgainUnderTheConcept(t *testing.T) {
	s, db := storeOnItsDatabase(t)
	ctx := t.Context()
	b, made, one, number := aListedFile(t, s)
	holder, pid := hand(ctx, t, db)
	defer func() { _ = holder.Rollback() }()
	if _, err := holder.ExecContext(ctx, `UPDATE concepts SET version = version WHERE id = $1`, one.ID); err != nil {
		require.NoError(t, err)
	}

	gone := make(chan error, 1)
	go func() {
		_, err := s.UpsertConceptIn(ctx, aFileConcept(b.ID, "gone"), b, "tok", store.WriteOptions{Asset: &store.AssetInput{
			ConnectionID: made.ID, ExternalID: "ext-1", Kind: store.AssetConnection, Name: "one", Path: "folder-1/one",
			MediaType: "application/pdf", Size: 12, State: store.AssetGone, UnderListing: number}})
		gone <- err
	}()
	awaitBlockedBy(t, db, pid, gone)

	// A mark lands while the gone-write stands past its first read of the asset's row, before its statement. It is
	// the hand's own: the unchanged lane's write takes the concept's row first now (holdUnchanged) and would stand
	// behind the hand with the gone-write, never between them.
	if _, err := holder.ExecContext(ctx, `UPDATE assets SET listed = $1 WHERE concept_id = $2`, number, one.ID); err != nil {
		require.NoError(t, err)
	}

	require.NoError(t, holder.Commit())
	require.ErrorIs(t, <-gone, store.ErrAssetNamed, "the file was named by a live write under the listing")
	a, _, version, err := s.AssetByExternal(ctx, made.ID, "ext-1")
	require.NoError(t, err)
	assert.Equal(t, store.AssetPending, a.State, "the gone-write landed nothing")
	assert.Equal(t, one.Version, version, "the concept stands where the live write left it")
}

// The unchanged lane's mark is held to the concept's row at the version the write read. The gone-write stands at
// the asset's row, which the hand holds; the live write — the file's body, the facts the same, the listing's
// number — starts meanwhile. Released, the gone-write lands at V+1; the live write finds the version moved and is
// read again: the changed lane brings the file back at V+2, and the trash the gone-write answered conflicts.
// Where the mark landed alone, before the guard, the trash took a concept the listing had named.
func TestAnUnchangedWritesMarkIsHeldToTheConceptsRow(t *testing.T) {
	s, db := storeOnItsDatabase(t)
	ctx := t.Context()
	b, made, one, number := aListedFile(t, s)
	holder, pid := hand(ctx, t, db)
	defer func() { _ = holder.Rollback() }()
	if _, err := holder.ExecContext(ctx, `UPDATE assets SET listed = listed WHERE concept_id = $1`, one.ID); err != nil {
		require.NoError(t, err)
	}

	gone := make(chan error, 1)
	go func() {
		_, err := s.UpsertConceptIn(ctx, aFileConcept(b.ID, "gone"), b, "tok", store.WriteOptions{Asset: &store.AssetInput{
			ConnectionID: made.ID, ExternalID: "ext-1", Kind: store.AssetConnection, Name: "one", Path: "folder-1/one",
			MediaType: "application/pdf", Size: 12, State: store.AssetGone, UnderListing: number}})
		gone <- err
	}()
	awaitBlockedBy(t, db, pid, gone)
	var writer int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT pid FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid))`, pid).Scan(&writer))

	// The live write takes the concept's row, which the gone-write holds: it stands there until the gone-write commits.
	live := make(chan error, 1)
	go func() {
		_, err := s.UpsertConceptIn(ctx, aFileConcept(b.ID, "one"), b, "tok", store.WriteOptions{Asset: &store.AssetInput{
			ConnectionID: made.ID, ExternalID: "ext-1", Kind: store.AssetConnection, Name: "one", Path: "folder-1/one",
			MediaType: "application/pdf", Size: 12, State: store.AssetPending, Listed: number}})
		live <- err
	}()
	awaitBlockedBy(t, db, writer, live)

	require.NoError(t, holder.Commit())
	require.NoError(t, <-gone)
	require.NoError(t, <-live)
	_, err := s.TrashConcept(ctx, b.ID, "files/one", store.WriteOptions{ExpectedVersion: one.Version + 1},
		store.AuditRow{Actor: "tok", Action: store.ActionConceptDelete})
	require.ErrorIs(t, err, store.ErrVersionConflict, "the file came back under the listing: the trash of its deletion conflicts")
	a, _, version, err := s.AssetByExternal(ctx, made.ID, "ext-1")
	require.NoError(t, err)
	assert.Equal(t, store.AssetPending, a.State, "the live write brought the file back")
	assert.Equal(t, one.Version+2, version, "the concept is live two versions on")
}
