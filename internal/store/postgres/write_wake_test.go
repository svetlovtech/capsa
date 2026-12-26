package postgres_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/feedsignal"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/okf"
)

// The wake of a concept write (writeOnce): a landed write wakes the feed's readers; a refusal of the store's
// own — a conflict of versions, another token's lease — wakes nobody, for it wrote no row; a write whose
// commit failed may have landed, and wakes them. The prune's own wake is
// TestAPruneThatStopsTellsTheFeedOfWhatItDeleted.

func noteOf(bundleID, text string) *store.Concept {
	return &store.Concept{BundleID: bundleID, Path: "notes/a", Type: "Note", Status: "stable", Content: text, ContentHash: text}
}

func audited() *store.AuditRow {
	return &store.AuditRow{Actor: "editor", Action: "concept.put"}
}

// wakeArrived reads the signal's latch: a ping is pending, or none is.
func wakeArrived(sig *feedsignal.Signal) bool {
	select {
	case <-sig.Wake():
		return true
	default:
		return false
	}
}

func TestALandedWriteWakesTheFeedOnce(t *testing.T) {
	s, _ := storeWithItsDatabase(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	sig := feedsignal.New()
	s.SetWake(sig)
	_, err = s.UpsertConceptIn(ctx, noteOf(b.ID, "one"), b, "editor", store.WriteOptions{Audit: audited()})
	require.NoError(t, err)
	require.True(t, wakeArrived(sig), "the landed write did not wake the feed")
	require.False(t, wakeArrived(sig), "the landed write woke the feed again")
}

func TestAWriteRefusedByAVersionConflictWakesNobody(t *testing.T) {
	s, _ := storeWithItsDatabase(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	_, err = s.UpsertConceptIn(ctx, noteOf(b.ID, "one"), b, "editor", store.WriteOptions{Audit: audited()})
	require.NoError(t, err)
	_, err = s.UpsertConceptIn(ctx, noteOf(b.ID, "two"), b, "editor", store.WriteOptions{Audit: audited()})
	require.NoError(t, err)
	// The caller read the first version; the concept stands at the second: the write is refused, and
	// nothing of it stands.
	sig := feedsignal.New()
	s.SetWake(sig)
	_, err = s.UpsertConceptIn(ctx, noteOf(b.ID, "three"), b, "editor",
		store.WriteOptions{ExpectedVersion: 1, Audit: audited()})
	require.ErrorIs(t, err, store.ErrVersionConflict)
	require.False(t, wakeArrived(sig), "a write a conflict of versions refused woke the feed")
}

func TestAWriteRefusedByAnotherTokensLeaseWakesNobody(t *testing.T) {
	s, db := storeWithItsDatabase(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	task := func(text string) *store.Concept {
		return &store.Concept{BundleID: b.ID, Path: "tasks/held", Type: okf.TaskType, Status: okf.TaskOpen, Content: text, ContentHash: text}
	}
	_, err = s.UpsertConceptIn(ctx, task("held"), b, "cli", store.WriteOptions{Audit: &store.AuditRow{Actor: "cli", Action: "concept.put"}})
	require.NoError(t, err)
	// Another token holds the lease on the task, live on the server's clock.
	_, err = db.ExecContext(ctx, `UPDATE concepts SET lease_token = 'holder-token', lease_until = now() + interval '60 seconds'
		WHERE bundle_id = $1 AND path = 'tasks/held'`, b.ID)
	require.NoError(t, err)
	// A write of a changed body under a rule that excepts nobody's but the holder's: the changed lane takes
	// the lease rule, and the write is refused whole.
	sig := feedsignal.New()
	s.SetWake(sig)
	_, err = s.UpsertConceptIn(ctx, task("held anew"), b, "importer",
		store.WriteOptions{ExceptLeaseOf: "importer", Audit: &store.AuditRow{Actor: "importer", Action: "concept.put"}})
	require.ErrorIs(t, err, store.ErrLeaseHeld)
	require.False(t, wakeArrived(sig), "a write another token's lease refused woke the feed")
}

func TestAWriteWhoseCommitFailsWakesTheFeed(t *testing.T) {
	s, db := storeWithItsDatabase(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	sig := feedsignal.New()
	s.SetWake(sig)
	_, err = s.UpsertConceptIn(ctx, noteOf(b.ID, "one"), b, "editor", store.WriteOptions{Audit: audited()})
	require.NoError(t, err)
	require.True(t, wakeArrived(sig), "the landed write did not wake the feed")
	// The fault of TestAWriteWhoseCommitFailsAnswersNoResult: a constraint trigger refuses the commit of
	// every write that makes a version. Whether the write landed is not the store's to know.
	_, err = db.ExecContext(ctx, `CREATE FUNCTION refuse_at_the_commit_wake() RETURNS trigger LANGUAGE plpgsql AS
		$$ BEGIN RAISE EXCEPTION 'refused at the commit'; END $$;
		CREATE CONSTRAINT TRIGGER refused_wake AFTER INSERT ON versions DEFERRABLE INITIALLY DEFERRED
			FOR EACH ROW EXECUTE FUNCTION refuse_at_the_commit_wake()`)
	require.NoError(t, err)
	_, err = s.UpsertConceptIn(ctx, noteOf(b.ID, "two"), b, "editor", store.WriteOptions{Audit: audited()})
	require.Error(t, err)
	var refused *postgres.Error
	require.ErrorAs(t, err, &refused, "the failure is the commit's own")
	require.True(t, wakeArrived(sig), "a write whose commit failed did not wake the feed")
	_, err = db.ExecContext(ctx, `DROP TRIGGER refused_wake ON versions`)
	require.NoError(t, err)
}
