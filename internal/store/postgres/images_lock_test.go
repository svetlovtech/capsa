package postgres

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The pictures' pass against a write of the picture in flight, each on a connection of its own. The write is held
// by hand — aWriteOfThePicture: the concept's row first, a version on, then the asset's row set anew, as
// changeConcept takes them — and its commit is not made while the pass's write runs. No time is measured: each
// wait ends on a state the server reports.

// aPicture seeds a picture — a concept of the type Asset with one chunk of an empty text and an upload's row — and
// takes its page under the model, which adopts it as the pass does: the bundle, the concept and the picture.
func aPicture(t *testing.T, s *Store) (*store.Bundle, store.UpsertConceptResult, store.PendingImage) {
	t.Helper()
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", nil)
	require.NoError(t, err)
	sum := sha256.Sum256([]byte("shots/one"))
	shot, err := s.UpsertConceptIn(ctx, &store.Concept{BundleID: b.ID, Path: "shots/one", Type: okf.AssetType, Title: "shots/one",
		Status: "stable", Frontmatter: []byte(`{"type":"Asset"}`), Content: "---\ntype: Asset\n---\n",
		ContentHash: hex.EncodeToString(sum[:])}, b, "editor",
		store.WriteOptions{Chunks: []store.ChunkInput{{Text: ""}}, Asset: &store.AssetInput{Kind: store.AssetUpload,
			ExternalID: "shots/one", Name: "shots/one", Path: "shots/one", MediaType: "image/png", Size: 12,
			SHA256: fmt.Sprintf("%064x", 1), State: store.AssetRead}})
	require.NoError(t, err)
	page, err := s.ListPendingImagesAfter(ctx, 1, "m", store.ChunkKey{})
	require.NoError(t, err)
	require.Len(t, page, 1)
	return b, shot, page[0]
}

// aWriteOfThePicture is a write of the picture in flight, by hand on a connection of its own: the concept's row —
// a version on — then the asset's row set anew, as a changed write takes them (changeConcept, upsertAsset), and
// the commit not made, for the caller to make.
func aWriteOfThePicture(t *testing.T, db *sql.DB, shot int64) (tx *sql.Tx, holder int) {
	t.Helper()
	tx, holder = hand(t.Context(), t, db)
	for _, q := range []struct {
		text string
		args []any
	}{
		{`UPDATE concepts SET version = version + 1, updated_at = now() WHERE id = $1`, []any{shot}},
		{`UPDATE assets SET state = $2, unembedded = NULL, embedded_at = NULL, updated_at = now() WHERE concept_id = $1`,
			[]any{shot, store.AssetRead}},
	} {
		if _, err := tx.ExecContext(t.Context(), q.text, q.args...); err != nil {
			require.NoError(t, err)
		}
	}
	return tx, holder
}

// A judgement of the pass for the version the write replaces waits for the write and is not written on the
// replacement: it takes the concept's row FOR SHARE before it reads the version, so a write that holds the row
// stands first, and the judgement reads the version the concept stands at. A guard by a subquery on the version
// alone would wait for the asset's row and, under read committed, re-check its condition from the snapshot of its
// start — the version the write replaced — and judge the replacement.
func TestAJudgementWaitsForAWriteOfThePicture(t *testing.T) {
	s, db := storeOnItsDatabase(t)
	ctx := t.Context()
	b, shot, pic := aPicture(t, s)
	write, holder := aWriteOfThePicture(t, db, shot.ID)
	defer func() { _ = write.Rollback() }()

	var changed bool
	done := make(chan error, 1)
	go func() {
		var err error
		changed, err = s.SetAssetUnembedded(ctx, shot.ID, store.AssetUnembeddedType, "m", pic.Version)
		done <- err
	}()
	awaitBlockedBy(t, db, holder, done)

	// The write commits: the judgement reads the version the concept stands at, and writes nothing.
	require.NoError(t, write.Commit())
	require.NoError(t, <-done)
	assert.False(t, changed, "a judgement for a revision the concept left writes nothing")
	a, err := s.GetAsset(ctx, b, "shots/one")
	require.NoError(t, err)
	assert.Equal(t, store.AssetRead, a.State, "the replacement's state is its own write's")
	assert.Empty(t, a.Unembedded)

	// A judgement for the version the concept stands at is written.
	changed, err = s.SetAssetUnembedded(ctx, shot.ID, store.AssetUnembeddedType, "m", pic.Version+1)
	require.NoError(t, err)
	assert.True(t, changed)
}

// A vector of the pass for the version the write replaces waits for the write and lands nowhere: not on the chunk,
// not as the asset's stamp. The write keeps the chunk's row unlocked — a picture's is of an empty text whatever
// its bytes — so a write guarded by the chunk's statement alone would store the vector, then wait for the asset's
// row and, under read committed, stamp the replacement embedded.
func TestAVectorWaitsForAWriteOfThePicture(t *testing.T) {
	s, db := storeOnItsDatabase(t)
	ctx := t.Context()
	b, shot, pic := aPicture(t, s)
	write, holder := aWriteOfThePicture(t, db, shot.ID)
	defer func() { _ = write.Rollback() }()
	unit := make([]float32, store.VectorDim)
	unit[0] = 1

	var stored bool
	done := make(chan error, 1)
	go func() {
		var err error
		stored, err = s.SetImageVector(ctx, shot.ID, pic.Version, "m", pic.Ord, unit)
		done <- err
	}()
	awaitBlockedBy(t, db, holder, done)

	// The write commits: the vector is for a revision the concept left — nothing is stored and nothing is stamped.
	require.NoError(t, write.Commit())
	require.NoError(t, <-done)
	assert.False(t, stored)
	a, err := s.GetAsset(ctx, b, "shots/one")
	require.NoError(t, err)
	assert.Equal(t, store.AssetRead, a.State)
	assert.Nil(t, a.EmbeddedAt)
	page, err := s.ListPendingImagesAfter(ctx, 0, "m", store.ChunkKey{})
	require.NoError(t, err)
	assert.Len(t, page, 1, "the replacement's chunk has no vector: it waits for the pass")
}
