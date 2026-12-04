package service

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// advisoryLocks is how many times capsa's audit lock is held in this
// database — by its key, not "every advisory lock": pg_search keeps a
// background worker in each database with a ParadeDB index, and that worker
// holds an advisory lock of its own (the sweep of the index's layers), which
// is nobody's audit row. Read from another connection, so that a transaction
// can be looked at while it is open.
func advisoryLocks(ctx context.Context, t *testing.T, f *serviceFixture) int {
	t.Helper()
	var n int
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT count(*) FROM pg_locks
		WHERE locktype = 'advisory' AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
			AND objid::bigint = (hashtext('capsa:audit')::bigint & 4294967295)
			AND classid::bigint = ((hashtext('capsa:audit')::bigint >> 32) & 4294967295)`).Scan(&n))
	return n
}

// The feed's cursor is commit-ordered: every audit insert waits for the
// lock of a transaction that wrote a row before it and has not committed,
// so a row with a higher id is never committed under a lower one still in
// flight — the case a reader would move past and never see again. A holds
// its row open after the insert; B's write waits for it (here its wait is
// made to run out, which turns "it waits" into an outcome and not a
// timing); the reader sees nothing past the committed head meanwhile; A
// commits, then B lands: A, then B.
func TestAuditIdsFollowCommits(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	ctx := t.Context()
	_, err := svc.CreateBundle(ctx, "admin", f.slug, "", "")
	require.NoError(t, err)
	b, err := svc.bundle(ctx, f.slug)
	require.NoError(t, err)
	rowOf := func(path string) *store.Concept {
		c, err := parse(path, "---\ntype: Note\n---\n"+path+"\n")
		require.NoError(t, err)
		return svc.conceptRow(b.ID, c)
	}
	inside, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	free := releaseOnce(t, release)
	go func() {
		done <- repo.InTx(ctx, func(tx *store.Repo) error {
			if _, err := tx.UpsertConceptIf(ctx, rowOf("a"), "a", store.WriteOptions{Audit: &store.AuditRow{Actor: "a", Action: "concept.put"}}); err != nil {
				return err
			}
			close(inside) // A's row is written and its transaction is open
			<-release
			return nil
		})
	}()
	<-inside

	// B: the same write to another concept, under a lock timeout. Its audit
	// insert waits for A's lock, and the wait runs out: the whole write goes
	// back, concept included.
	err = repo.InTx(ctx, func(tx *store.Repo) error {
		if err := tx.LockTimeout(ctx, 300*time.Millisecond); err != nil {
			return err
		}
		_, err := tx.UpsertConceptIf(ctx, rowOf("b"), "b", store.WriteOptions{Audit: &store.AuditRow{Actor: "b", Action: "concept.put"}})
		return err
	})
	require.Error(t, err)
	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	assert.Equal(t, "55P03", pgErr.Code, "B waited for the lock A holds")
	_, err = svc.GetConcept(ctx, writer, f.slug, "b")
	assert.ErrorIs(t, err, store.ErrNotFound, "nothing of B landed")

	// The reader: nothing of A either — its row has an id, but no commit.
	var aID int64
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT last_value FROM memory_audit_log_id_seq`).Scan(&aID))
	page, err := svc.Changes(ctx, writer, new(int64(0)), "", 0)
	require.NoError(t, err)
	for _, c := range page.Changes {
		assert.NotContains(t, []string{"a", "b"}, c.Path)
	}
	assert.Less(t, page.Next, aID, "the head is the last committed row, before A's id")

	free()
	require.NoError(t, <-done)
	_, _, err = svc.PutConcept(ctx, writer, f.slug, "b", "---\ntype: Note\n---\nb\n")
	require.NoError(t, err)
	page, err = svc.Changes(ctx, writer, new(int64(0)), "", 0)
	require.NoError(t, err)
	require.Len(t, page.Changes, 2)
	assert.Equal(t, []string{"a", "b"}, []string{page.Changes[0].Path, page.Changes[1].Path}, "A, then B")
	assert.Equal(t, aID, page.Changes[0].Cursor)
	assert.Greater(t, page.Changes[1].Cursor, aID)
}

// The audit lock is taken by the row and by nothing else in a concept
// write, and held until commit: a put stores the concept, the chunks and
// the edges before its row, so what one writer makes another wait for is
// an insert and a commit. Seen through pg_locks while the transaction is
// open: no advisory lock after the concept write, one after the row, none
// once committed.
func TestTheAuditLockIsHeldByTheRowAlone(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	ctx := t.Context()
	_, err := svc.CreateBundle(ctx, "admin", f.slug, "", "")
	require.NoError(t, err)
	b, err := svc.bundle(ctx, f.slug)
	require.NoError(t, err)
	c, err := parse("a", "---\ntype: Note\n---\na\n")
	require.NoError(t, err)
	row := svc.conceptRow(b.ID, c)
	audit := store.AuditRow{TokenID: writer.ID, Actor: writer.Name, Action: "concept.put"}
	err = repo.InTx(ctx, func(tx *store.Repo) error {
		so := writeOpts(nil).storeOptions(writer)
		so.Audit = nil
		res, err := tx.UpsertConceptIf(ctx, row, writer.Name, so)
		if err != nil {
			return err
		}
		assert.Zero(t, advisoryLocks(ctx, t, f), "the concept is stored and no audit lock is held yet")
		if err := tx.WriteAudit(ctx, audit, row, res); err != nil {
			return err
		}
		assert.Equal(t, 1, advisoryLocks(ctx, t, f), "the row took it")
		return nil
	})
	require.NoError(t, err)
	assert.Zero(t, advisoryLocks(ctx, t, f), "and the commit let it go")
}
