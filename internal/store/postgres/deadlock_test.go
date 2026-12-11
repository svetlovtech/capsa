package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// Two cycles a write can stand in, each held by hand on a connection of its own: the write is the server's victim
// and takes the round again. The server names the victim by who waited first — the first to wait runs its check
// first, `deadlock_timeout` after it began, and finding the cycle is the victim — so the write is made to wait
// before the hand's statement that closes the cycle is sent. No time is measured: every step ends on a state the
// server reports. A machine that stalls that statement past the write's check makes the hand the victim; the cycle
// is played again then, and five rounds without the write as the victim fail the test rather than pass it for
// nothing.

// plays is how many times a cycle is played until the write must have been the victim.
const plays = 5

// cycleClosed sends the hand's statement that closes the cycle and waits for its end. It answers whether the
// store's transaction was the victim: the hand's statement then ended by the victim letting its locks go, while
// the hand's transaction stands. The hand the victim answers false: its statement was refused with the deadlock,
// and its transaction is the caller's to drop.
func cycleClosed(t *testing.T, statement func() error) bool {
	t.Helper()
	closed := make(chan error, 1)
	go func() { closed <- statement() }()
	select {
	case err := <-closed:
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == deadlockDetected {
			return false
		}
		require.NoError(t, err)
		return true
	case <-time.After(30 * time.Second):
		// Far above a cycle's `deadlock_timeout`: only a server that breaks no cycle, or one set to wait longer
		// than this, runs it out.
		t.Fatal("the hand's statement still waits after 30 s: no cycle was broken")
		return false
	}
}

// note is a concept of a bundle, stored or to store, with the content named.
func note(b *store.Bundle, path, content string) *store.Concept {
	return &store.Concept{
		BundleID: b.ID, Path: path, Type: "Note", Title: path, Status: "stable", Content: content, ContentHash: content,
	}
}

// hand is a transaction of the test's own on a connection of its own: its backend's number, for the server's view
// of who waits for whom.
func hand(ctx context.Context, t *testing.T, db *sql.DB) (tx *sql.Tx, pid int) {
	t.Helper()
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, tx.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&pid))
	return tx, pid
}

// A write that was the victim of a cycle with an adoption takes the round again and lands. The adoption's side is
// the hand's: the chunks of the concept are flagged — their rows are held — in the order that cycles with a write,
// which holds the concept's row and then wants its chunks. The write waits for them; the adoption's next statement,
// every concept's row, waits for the write; the server breaks the cycle, and the write is its victim. Sent again,
// it waits for the adoption and lands once the hand lets its locks go.
func TestAWriteTakesTheRoundAgainFromACycleWithAnAdoption(t *testing.T) {
	s, db := storeOnItsDatabase(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "cycle", "Knowledge", "", "0.3", nil)
	require.NoError(t, err)
	made, err := s.UpsertConceptIn(ctx, note(b, "a", "x"), b, "editor",
		store.WriteOptions{Chunks: []store.ChunkInput{{Ord: 0, Heading: "a", Text: "x"}}})
	require.NoError(t, err)
	_, err = s.ListPendingChunks(ctx, 10, "first")
	require.NoError(t, err)

	one := make([]float32, store.VectorDim)
	one[1] = 1 // a vector of the store's width, not all zero

	// play stores the first model's vector on the concept's chunk — an adoption of another model flags it —
	// and answers the write of a round, and whether the write was the victim.
	play := func(round, version int) (res store.UpsertConceptResult, victim bool) {
		n, err := s.SetChunkEmbeddings(ctx, made.ID, version, "first", []int{0}, [][]float32{one})
		require.NoError(t, err)
		require.Equal(t, 1, n, "the chunk takes the first model's vector again")

		// The adoption, by hand: the chunks flagged, and the transaction left open.
		adopt, holder := hand(ctx, t, db)
		defer func() { _ = adopt.Rollback() }()
		_, err = adopt.ExecContext(ctx, flagStaleVectors+fmt.Sprintf(chunkStale, "k", 1), "second")
		require.NoError(t, err)

		// The write holds the concept's row and waits for the chunk.
		content := fmt.Sprintf("y%d", round)
		done := make(chan error, 1)
		go func() {
			var err error
			res, err = s.UpsertConceptIf(ctx, note(b, "a", content), "editor",
				store.WriteOptions{Chunks: []store.ChunkInput{{Ord: 0, Heading: "a", Text: content}}})
			done <- err
		}()
		//nolint:contextcheck // the helper waits on a state the server reports and reads t.Context() itself
		awaitBlockedBy(t, db, holder, done)

		// The cycle closes: the victim is the write, and nothing of it stands. Without the round again it would
		// answer the deadlock here.
		if !cycleClosed(t, func() error {
			_, err := adopt.ExecContext(ctx, queueAllForNear)
			return err
		}) {
			// The hand was the victim: the write landed under no cycle.
			require.NoError(t, <-done)
			return res, false
		}

		// The round again: the write waits for the adoption's row, and lands when the hand lets go.
		//nolint:contextcheck // the helper waits on a state the server reports and reads t.Context() itself
		awaitBlockedBy(t, db, holder, done)
		require.NoError(t, adopt.Rollback())
		require.NoError(t, <-done)
		return res, true
	}
	for round := 0; ; round++ {
		require.Less(t, round, plays, "the adoption's side was the victim at every round: the machine stalls the hand's statement past the write's check")
		version := made.Version + round // each round the hand was the victim of landed the write too
		res, victim := play(round, version)
		if !victim {
			continue
		}
		assert.True(t, res.Changed)
		assert.Equal(t, version+1, res.Version)
		stored, err := s.GetConcept(ctx, b.ID, "a")
		require.NoError(t, err)
		assert.Equal(t, res.Version, stored.Version)
		break
	}
}

// A write that was the victim of a cycle with a bundle's deletion takes the round again and lands. The deletion's
// side is the hand's: the cascade has taken the first concept's row. A rewrite of the second concept links to the
// first: it holds its own row and asks for the target's under FOR KEY SHARE, and waits for the cascade; the
// cascade's next row is the second concept, and it waits for the rewrite. The server breaks the cycle, the write
// is its victim, and sent again it lands once the hand lets its locks go.
func TestAWriteTakesTheRoundAgainFromACycleWithADeletion(t *testing.T) {
	s, db := storeOnItsDatabase(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "cycle", "Knowledge", "", "0.3", nil)
	require.NoError(t, err)
	first, err := s.UpsertConceptIn(ctx, note(b, "a", "a"), b, "editor", store.WriteOptions{})
	require.NoError(t, err)
	second, err := s.UpsertConceptIn(ctx, note(b, "b", "b"), b, "editor", store.WriteOptions{})
	require.NoError(t, err)
	toFirst := []store.LinkInput{{Kind: "related", Path: "a"}}

	play := func(round int) (res store.UpsertConceptResult, victim bool) {
		// The deletion, by hand: the cascade has taken the first concept, and the transaction is left open.
		dele, holder := hand(ctx, t, db)
		defer func() { _ = dele.Rollback() }()
		_, err := dele.ExecContext(ctx, `DELETE FROM concepts WHERE id = $1`, first.ID)
		require.NoError(t, err)

		// The rewrite of the second holds its row and waits for the first's, under FOR KEY SHARE.
		content := fmt.Sprintf("y%d", round)
		done := make(chan error, 1)
		go func() {
			var err error
			res, err = s.UpsertConceptIf(ctx, note(b, "b", content), "editor", store.WriteOptions{Links: toFirst})
			done <- err
		}()
		//nolint:contextcheck // the helper waits on a state the server reports and reads t.Context() itself
		awaitBlockedBy(t, db, holder, done)

		// The cycle closes: the victim is the write, and nothing of it stands.
		if !cycleClosed(t, func() error {
			_, err := dele.ExecContext(ctx, `DELETE FROM concepts WHERE id = $1`, second.ID)
			return err
		}) {
			require.NoError(t, <-done)
			return res, false
		}

		// The round again: the rewrite waits for the deletion's second row, and lands when the hand lets go.
		//nolint:contextcheck // the helper waits on a state the server reports and reads t.Context() itself
		awaitBlockedBy(t, db, holder, done)
		require.NoError(t, dele.Rollback())
		require.NoError(t, <-done)
		return res, true
	}
	for round := 0; ; round++ {
		require.Less(t, round, plays, "the deletion's side was the victim at every round: the machine stalls the hand's statement past the write's check")
		version := second.Version + round // each round the hand was the victim of landed the write too
		res, victim := play(round)
		if !victim {
			continue
		}
		assert.True(t, res.Changed)
		assert.Equal(t, version+1, res.Version)
		break
	}
	links, err := s.CountLinks(ctx, b.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, links, "the rewrite's link to the first concept stands, once")
}
