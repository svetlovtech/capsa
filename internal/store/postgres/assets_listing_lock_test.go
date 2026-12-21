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
	one, err := s.UpsertConceptIn(ctx, aFileConcept(b.ID, "files/one", "one"), b, "tok", store.WriteOptions{Asset: &store.AssetInput{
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

// aFileConcept is a concept of the type Asset with the body named.
func aFileConcept(bundleID, path, body string) *store.Concept {
	sum := sha256.Sum256([]byte(body))
	return &store.Concept{BundleID: bundleID, Path: path, Type: okf.AssetType, Title: path, Status: "stable",
		Frontmatter: []byte(`{"type":"Asset"}`), Content: "---\ntype: Asset\n---\n" + body,
		ContentHash: hex.EncodeToString(sum[:])}
}

// A gone-write that read the row before a live write marked it reads it again under the concept's row: the mark
// landed in between is found, the write answers ErrAssetNamed, and neither the row nor the concept is written.
// Without the second read the upsert kept the mark, set the row gone, and the concept went to the trash under the
// version the write answered — a file the listing named.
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
		_, err := s.UpsertConceptIn(ctx, aFileConcept(b.ID, "files/one", "gone"), b, "tok", store.WriteOptions{Asset: &store.AssetInput{
			ConnectionID: made.ID, ExternalID: "ext-1", Kind: store.AssetConnection, Name: "one", Path: "folder-1/one",
			MediaType: "application/pdf", Size: 12, State: store.AssetGone, UnderListing: number}})
		gone <- err
	}()
	awaitBlockedBy(t, db, pid, gone)

	// The unchanged lane's mark lands while the gone-write stands at the concept's row: it takes the asset's alone.
	_, err := s.UpsertConceptIn(ctx, aFileConcept(b.ID, "files/one", "one"), b, "tok", store.WriteOptions{Asset: &store.AssetInput{
		ConnectionID: made.ID, ExternalID: "ext-1", Kind: store.AssetConnection, Name: "one", Path: "folder-1/one",
		MediaType: "application/pdf", Size: 12, State: store.AssetPending, Listed: number}})
	require.NoError(t, err)

	require.NoError(t, holder.Commit())
	require.ErrorIs(t, <-gone, store.ErrAssetNamed, "the file was named by a live write under the listing")
	a, _, version, err := s.AssetByExternal(ctx, made.ID, "ext-1")
	require.NoError(t, err)
	assert.Equal(t, store.AssetPending, a.State, "the gone-write landed nothing")
	assert.Equal(t, one.Version, version, "the concept stands where the live write left it")
}
