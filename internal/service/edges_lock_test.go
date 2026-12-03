package service

import (
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A rebuild of a bundle's edges reads under the bundle's row lock. The
// rebuild is whole-bundle — delete everything, insert what the files say —
// so one that read before another write's commit and wrote after it would
// put back the links that write removed; under the lock the second rebuild
// waits before it reads a single concept, and then reads what the first
// committed. A holds the lock and touches nothing else: B's rebuild must
// wait for it (its wait is made to run out here), and lands with the right
// graph once A is done. Without the lock B would have read, deleted nothing
// and committed while A was still open.
func TestEdgesRebuildUnderTheBundleLock(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	ctx := t.Context()
	_, err := svc.CreateBundle(ctx, "admin", f.slug, "", "")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(ctx, writer, f.slug, "a", "---\ntype: Note\n---\nsee [b](b.md)\n")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(ctx, writer, f.slug, "b", "---\ntype: Note\n---\nb\n")
	require.NoError(t, err)
	b, err := svc.bundle(ctx, f.slug)
	require.NoError(t, err)

	held, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	free := releaseOnce(t, release)
	go func() {
		done <- repo.InTx(ctx, func(tx *store.Repo) error {
			if err := tx.LockBundle(ctx, b.ID); err != nil {
				return err
			}
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	// B: a rebuild on its own, under a lock timeout.
	err = repo.InTx(ctx, func(tx *store.Repo) error {
		if err := tx.LockTimeout(ctx, 300*time.Millisecond); err != nil {
			return err
		}
		_, err := svc.rebuildEdges(ctx, tx, b.ID, nil)
		return err
	})
	require.Error(t, err)
	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	assert.Equal(t, "55P03", pgErr.Code, "the rebuild waited for the bundle's lock before it read")
	free()
	require.NoError(t, <-done)

	// Released: the rebuild lands, and the graph is what the files say.
	n, err := svc.rebuildEdgesNow(ctx, b.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, n, "a links to b")
	a, err := svc.GetConcept(ctx, writer, f.slug, "a")
	require.NoError(t, err)
	require.Len(t, a.Neighbors, 1)
	assert.Equal(t, "b", a.Neighbors[0].Path)
	assert.True(t, a.Neighbors[0].Out)

	// A put that removes the link, then the rebuild of a path that holds no
	// lock of its own (the linter's final rebuild): the link stays gone.
	_, _, err = svc.PutConcept(ctx, writer, f.slug, "a", "---\ntype: Note\n---\nno link\n")
	require.NoError(t, err)
	n, err = svc.rebuildEdgesNow(ctx, b.ID)
	require.NoError(t, err)
	assert.Zero(t, n, "nothing links any more")
	a, err = svc.GetConcept(ctx, writer, f.slug, "a")
	require.NoError(t, err)
	assert.Empty(t, a.Neighbors)
}

// A put holds the bundle's row lock from before it locks a concept, until
// it commits: a second writer to the bundle waits at the lock, and a
// bundle's deletion — which locks the row first and its concepts by
// cascade — waits for the put there instead of deadlocking with it. Pinned
// on a real put, paused inside its transaction after its concept is stored
// (the hook a skill's files use). Both waits are made to run out here.
func TestAPutHoldsTheBundleLockBeforeItsConcept(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	ctx := t.Context()
	_, err := svc.CreateBundle(ctx, "admin", f.slug, "", "")
	require.NoError(t, err)
	c, err := parse("a", "---\ntype: Note\n---\na\n")
	require.NoError(t, err)
	held, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	free := releaseOnce(t, release)
	go func() {
		done <- repo.InTx(ctx, func(tx *store.Repo) error {
			_, _, _, err := svc.writeConcept(ctx, tx, writer, f.slug, "a", c, writeOpts(nil), func(*store.Repo, *store.Bundle, *store.Concept, store.UpsertConceptResult) error {
				close(held)
				<-release
				return nil
			})
			return err
		})
	}()
	<-held
	b, err := svc.bundle(ctx, f.slug)
	require.NoError(t, err)

	// A second writer waits for the bundle.
	err = repo.InTx(ctx, func(tx *store.Repo) error {
		if err := tx.LockTimeout(ctx, 300*time.Millisecond); err != nil {
			return err
		}
		return tx.LockBundle(ctx, b.ID)
	})
	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	assert.Equal(t, "55P03", pgErr.Code, "the bundle is the put's until it commits")

	// A deletion waits at its first statement, the bundle's row.
	err = repo.InTx(ctx, func(tx *store.Repo) error {
		if err := tx.LockTimeout(ctx, 300*time.Millisecond); err != nil {
			return err
		}
		return tx.DeleteBundle(ctx, f.slug, nil)
	})
	require.ErrorAs(t, err, &pgErr)
	assert.Equal(t, "55P03", pgErr.Code, "the deletion waits for the put, at the bundle: no concept of the put is asked for first")
	free()
	require.NoError(t, <-done)
	_, err = svc.GetConcept(ctx, writer, f.slug, "a")
	require.NoError(t, err, "the put landed")
}

// releaseOnce frees a held transaction exactly once — by the test when it
// gets there, by the cleanup when an assertion stops it first, so a failed
// test never leaves a transaction open under the database's cleanup.
func releaseOnce(t *testing.T, ch chan struct{}) func() {
	t.Helper()
	var once sync.Once
	free := func() { once.Do(func() { close(ch) }) }
	t.Cleanup(free)
	return free
}
