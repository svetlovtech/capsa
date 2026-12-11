package postgres

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A write of vectors waits for an adoption in flight. One connection holds the adoption's lock and has written
// the marker of another model, uncommitted: the write would store the replaced model's vector, the marker being
// invisible yet. It waits, and once the adoption commits it reads the marker and stores nothing. The adoption is
// held by hand; no time is measured — the wait ends on a state the server reports.
func TestAWriteOfVectorsWaitsForAnAdoption(t *testing.T) {
	s, db := storeOnItsDatabase(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "wait", "Knowledge", "", "0.3", nil)
	require.NoError(t, err)
	made, err := s.UpsertConceptIn(ctx, &store.Concept{
		BundleID: b.ID, Path: "a", Type: "Note", Title: "a", Status: "stable", Content: "x", ContentHash: "x",
	}, b, "editor", store.WriteOptions{Chunks: []store.ChunkInput{{Ord: 0, Heading: "a", Text: "x"}}})
	require.NoError(t, err)
	unit := func(i int) []float32 {
		v := make([]float32, store.VectorDim)
		v[i] = 1
		return v
	}

	// The first adoption: a page under the first model.
	_, err = s.ListPendingChunks(ctx, 10, "first")
	require.NoError(t, err)

	// The second, by hand on a connection of its own: the adoption's lock, then the marker, uncommitted.
	adopt, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = adopt.Rollback() }()
	var holder int
	require.NoError(t, adopt.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&holder))
	require.NoError(t, lockAdoption(ctx, adopt, "the adoption of the test"))
	_, err = adopt.ExecContext(ctx, `INSERT INTO meta (name, value) VALUES ($1, 'second')
		ON CONFLICT (name) DO UPDATE SET value = EXCLUDED.value`, embeddingModelMarker)
	require.NoError(t, err)

	// The first model's answer arrives while the adoption stands.
	done := make(chan error, 1)
	var stored int
	go func() {
		n, err := s.SetChunkEmbeddings(ctx, made.ID, 1, "first", []int{0}, [][]float32{unit(1)})
		stored = n
		done <- err
	}()
	awaitBlockedBy(t, db, holder, done)

	// The adoption commits: the write reads the marker it wrote and stores nothing.
	require.NoError(t, adopt.Commit())
	require.NoError(t, <-done)
	assert.Zero(t, stored, "nothing is stored under a model the adoption replaced")
}
