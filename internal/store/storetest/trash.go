package storetest

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// Trash is the suite of the trash: a delete hides a concept and takes nothing, every read skips it, a restore
// brings it back, and a write of its path makes it live again. The prune is the door that trashes: a test seeds
// through it and asserts through the reads.
func Trash(t *testing.T, newStore factory) {
	t.Helper()

	t.Run("the prune puts a concept in the trash", func(t *testing.T) { thePrunePutsAConceptInTheTrash(t, newStore) })
	t.Run("the restore brings a concept back", func(t *testing.T) { theRestoreBringsAConceptBack(t, newStore) })
	t.Run("a restore of a path that is live again is the write's conflict", func(t *testing.T) {
		aRestoreOfALivePathIsTheWritesConflict(t, newStore)
	})
	t.Run("a write of a path in the trash makes it live", func(t *testing.T) { aWriteOfAPathInTheTrashMakesItLive(t, newStore) })
	t.Run("a write that names the version leaves a concept in the trash there", func(t *testing.T) {
		aWriteThatNamesTheVersionLeavesATrashedConceptThere(t, newStore)
	})
	t.Run("an import's write of what a trashed concept holds leaves it there", func(t *testing.T) {
		anImportsWriteOfWhatATrashedConceptHoldsLeavesItThere(t, newStore)
	})
	t.Run("a Task in the trash is in no listing and no claim", func(t *testing.T) { aTaskInTheTrashIsInNoListingAndNoClaim(t, newStore) })
	t.Run("a mark is written on no note in the trash", func(t *testing.T) { aMarkIsWrittenOnNoNoteInTheTrash(t, newStore) })
	t.Run("a Task in the trash is the janitor's neither", func(t *testing.T) { aTaskInTheTrashIsTheJanitorsNeither(t, newStore) })
	t.Run("a concept in the trash is no neighbour", func(t *testing.T) { aConceptInTheTrashIsNoNeighbour(t, newStore) })
	t.Run("the graph draws no edge to a concept in the trash", func(t *testing.T) {
		theGraphDrawsNoEdgeToAConceptInTheTrash(t, newStore)
	})
	t.Run("a concept in the trash waits for no normalised words", func(t *testing.T) {
		aConceptInTheTrashWaitsForNoNormalisedWords(t, newStore)
	})
	t.Run("a delete puts one concept in the trash, under its version and its lease", func(t *testing.T) {
		aDeletePutsOneConceptInTheTrash(t, newStore)
	})
}

// A door's delete puts one concept in the trash: it answers as an unknown one, its audit row stands, and the
// version the caller had read is judged — another version is the write's conflict, and a live lease keeps it.
//
//nolint:thelper // a case of the suite, run as the body of its own subtest
func aDeletePutsOneConceptInTheTrash(t *testing.T, newStore factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	c, err := r.UpsertConceptIn(ctx, coreConcept(b.ID, "note", "note"), b, "seeder", store.WriteOptions{})
	require.NoError(t, err)
	audit := store.AuditRow{Actor: "admin:ada", Action: store.ActionConceptDelete}

	// Another version than the stored one: the conflict, and nothing is written.
	_, err = r.TrashConcept(ctx, b.ID, "note", store.WriteOptions{ExpectedVersion: c.Version + 1}, audit)
	var conflict *store.VersionConflictError
	require.ErrorAs(t, err, &conflict)
	assert.Equal(t, c.Version+1, conflict.Expected, "the conflict names the version the caller had read")
	assert.EqualError(t, err, fmt.Sprintf("%v: note is at version %d, not %d", store.ErrVersionConflict, c.Version, c.Version+1))
	_, err = r.GetConcept(ctx, b.ID, "note")
	require.NoError(t, err, "the concept stands: a refused delete writes nothing")
	entries, err := r.AuditAfter(ctx, 0, 100)
	require.NoError(t, err)
	for _, e := range entries {
		assert.NotEqual(t, store.ActionConceptDelete, e.Action, "a refused delete writes no row")
	}

	// The stored version: the trash.
	gone, err := r.TrashConcept(ctx, b.ID, "note", store.WriteOptions{ExpectedVersion: c.Version}, audit)
	require.NoError(t, err)
	assert.True(t, gone.Trashed)
	assert.Equal(t, c.Version, gone.Version, "the version does not grow on a delete")
	_, err = r.GetConcept(ctx, b.ID, "note")
	assert.ErrorIs(t, err, store.ErrNotFound, "a concept in the trash answers as an unknown one")
	entries, err = r.AuditAfter(ctx, 0, 100)
	require.NoError(t, err)
	row := theAction(entries, store.ActionConceptDelete, "note")
	require.NotNil(t, row, "the delete has its row")
	assert.Equal(t, "admin:ada", row.Actor)

	// Again: as an unknown one, and no second row. An unknown path and an unknown bundle the same way.
	_, err = r.TrashConcept(ctx, b.ID, "note", store.WriteOptions{}, audit)
	assert.ErrorIs(t, err, store.ErrNotFound, "a concept in the trash already")
	_, err = r.TrashConcept(ctx, b.ID, "never", store.WriteOptions{}, audit)
	assert.ErrorIs(t, err, store.ErrNotFound)
	_, err = r.TrashConcept(ctx, "ghost", "note", store.WriteOptions{}, audit)
	assert.ErrorIs(t, err, store.ErrNotFound)
	entries, err = r.AuditAfter(ctx, 0, 100)
	require.NoError(t, err)
	count := 0
	for _, e := range entries {
		if e.Action == store.ActionConceptDelete {
			count++
		}
	}
	assert.Equal(t, 1, count)

	// A Task a live lease sits on is kept, whoever holds it; the restore brings the note back.
	task := seedTask(t, r, b, "task")
	_, ok, err := r.ClaimTaskRowBy(ctx, task, "token-1", store.Claimant{Holder: "holder"}, testLease)
	require.NoError(t, err)
	require.True(t, ok)
	_, err = r.TrashConcept(ctx, b.ID, "task", store.WriteOptions{}, audit)
	assert.ErrorIs(t, err, store.ErrLeaseHeld, "a live lease keeps the concept out of the trash")
	_, err = r.GetConcept(ctx, b.ID, "task")
	require.NoError(t, err)
	_, err = restore(t, r, b, "note")
	assert.NoError(t, err)
}

// theAction is the audit row of an action on a path among the entries: nil when none.
func theAction(entries []store.AuditEntry, action, path string) *store.AuditEntry {
	for i := range entries {
		if entries[i].Action == action && entries[i].Path == path {
			return &entries[i]
		}
	}
	return nil
}

// putInTheTrash puts the concepts of the bundle an import gave, less the paths named, in the trash through the prune: one
// audit row each.
func putInTheTrash(t *testing.T, r store.Store, b *store.Bundle, paths ...string) {
	t.Helper()
	audit := store.AuditRow{Actor: "cli:import", Action: store.ActionConceptDelete}
	gone, kept, err := r.DeleteConceptsNotIn(t.Context(), b.ID, paths, &audit)
	require.NoError(t, err)
	require.Positive(t, gone, "something went to the trash")
	require.Zero(t, kept)
}

// restore is the restore as the service asks it: an audit row of its own.
func restore(t *testing.T, r store.Store, b *store.Bundle, path string) (*store.Concept, error) {
	t.Helper()
	audit := store.AuditRow{Actor: "admin:ada", Action: store.ActionConceptRestore}
	c, err := r.RestoreConcept(t.Context(), b.ID, path, audit)
	if err != nil {
		return nil, fmt.Errorf("restore %s: %w", path, err)
	}
	return c, nil
}

// theRestoreAction is the audit row of a restore among the entries: nil when none.
func theRestoreAction(entries []store.AuditEntry, path string) *store.AuditEntry {
	for i := range entries {
		if entries[i].Action == store.ActionConceptRestore && entries[i].Path == path {
			return &entries[i]
		}
	}
	return nil
}

// The prune puts a concept in the trash: it answers as an unknown one from then on, its versions show none, and
// it is of no later prune — neither a candidate again, nor a concept an import gave — while the others stand.
//
//nolint:thelper // a case of the suite, run as the body of its own subtest
func thePrunePutsAConceptInTheTrash(t *testing.T, newStore factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	made, err := r.UpsertConceptIn(ctx, coreConcept(b.ID, "given", "given"), b, "cli", store.WriteOptions{Imported: true})
	require.NoError(t, err)
	gone := made.ID
	_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, "native", "native"), b, "seeder", store.WriteOptions{})
	require.NoError(t, err)

	missing, native, total, err := r.MissingConcepts(ctx, b.ID, []string{"native"})
	require.NoError(t, err)
	assert.Equal(t, []string{"given"}, missing)
	assert.Empty(t, native)
	assert.Equal(t, 1, total)

	putInTheTrash(t, r, b, "native")

	_, err = r.GetConcept(ctx, b.ID, "given")
	assert.ErrorIs(t, err, store.ErrNotFound, "a concept in the trash answers as an unknown one")
	versions, err := r.ListVersions(ctx, gone)
	require.NoError(t, err)
	assert.Empty(t, versions, "its versions show none while it is in the trash")
	page, err := r.GetVersion(ctx, gone, 1)
	assert.ErrorIs(t, err, store.ErrNotFound, "and one of them by its number no more")
	assert.Nil(t, page)
	_, err = r.GetConcept(ctx, b.ID, "native")
	assert.NoError(t, err, "the other concept stands")

	// The trash is of no later prune: the concept is no candidate again, and no longer one an import gave.
	missing, native, total, err = r.MissingConcepts(ctx, b.ID, []string{"native"})
	require.NoError(t, err)
	assert.Empty(t, missing)
	assert.Empty(t, native)
	assert.Zero(t, total)
	trashed, stands, err := r.DeleteConceptsNotIn(ctx, b.ID, nil, &store.AuditRow{Actor: "cli:import", Action: store.ActionConceptDelete})
	require.NoError(t, err)
	assert.Zero(t, trashed)
	assert.Zero(t, stands)
}

// The restore brings a concept back as it was — the same row, its content, its links, its versions — with its
// version grown by one, and writes its audit row: identifiers and flags alone. An unknown path and an unknown
// bundle answer ErrNotFound; a live path — brought back, written again or never deleted — the write's conflict.
//
//nolint:thelper // a case of the suite, run as the body of its own subtest
func theRestoreBringsAConceptBack(t *testing.T, newStore factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	c := coreConcept(b.ID, "notes/gone", "the body")
	_, err := r.UpsertConceptIn(ctx, coreConcept(b.ID, "notes/kept", "kept"), b, "agent", store.WriteOptions{})
	require.NoError(t, err)
	_, err = r.UpsertConceptIn(ctx, c, b, "cli", store.WriteOptions{Imported: true, Links: []store.LinkInput{theLink("notes/kept")}})
	require.NoError(t, err)
	putInTheTrash(t, r, b, "notes/kept")

	back, err := restore(t, r, b, "notes/gone")
	require.NoError(t, err)
	assert.Equal(t, 2, back.Version, "the version grows by one")
	assert.Equal(t, c.Content, back.Content, "as it was")
	assert.False(t, back.Trashed)
	stored, err := r.GetConcept(ctx, b.ID, "notes/gone")
	require.NoError(t, err, "the concept is read again")
	assert.Equal(t, back.ID, stored.ID)
	n, err := r.CountLinks(ctx, b.ID)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n, "its link stands")
	versions, err := r.ListVersions(ctx, back.ID)
	require.NoError(t, err)
	numbers := make([]int, 0, len(versions))
	for _, v := range versions {
		numbers = append(numbers, v.Version)
	}
	assert.ElementsMatch(t, []int{1, 2}, numbers, "its versions show again, with the one it is brought back to")
	// The version the concept stands at is read by its number, as every version a write makes is: the retention
	// keeps it, where a version with no row left the concept with none.
	stood, err := r.GetVersion(ctx, back.ID, 2)
	require.NoError(t, err)
	assert.Equal(t, c.Content, stood.Content)

	entries, err := r.AuditAfter(ctx, 0, 100)
	require.NoError(t, err)
	row := theRestoreAction(entries, "notes/gone")
	require.NotNil(t, row, "the restore writes its audit row")
	assert.JSONEq(t, `{"restored": true, "changed": true, "version": 2}`, string(row.Detail))

	// An unknown path and an unknown bundle are not in the trash: ErrNotFound. A path that is live — brought back
	// or never deleted — is the write's conflict, with the version it stands at; none of them writes a row.
	_, err = restore(t, r, b, "notes/nowhere")
	assert.ErrorIs(t, err, store.ErrNotFound, "an unknown path")
	_, err = r.RestoreConcept(ctx, "00000000-0000-0000-0000-000000000000", "notes/gone", store.AuditRow{Actor: "admin:ada"})
	assert.ErrorIs(t, err, store.ErrNotFound, "an unknown bundle")
	var conflict *store.VersionConflictError
	_, err = restore(t, r, b, "notes/kept")
	require.ErrorAs(t, err, &conflict, "a live path answers the write's conflict")
	assert.Equal(t, 1, conflict.Stored)
	_, err = restore(t, r, b, "notes/gone")
	require.ErrorAs(t, err, &conflict, "once back, a path is live: not in the trash")
	assert.Equal(t, back.Version, conflict.Stored)
	entries, err = r.AuditAfter(ctx, row.ID, 100)
	require.NoError(t, err)
	assert.Empty(t, theRestoreAction(entries, "notes/kept"), "a refused restore writes no row")
	assert.Empty(t, theRestoreAction(entries, "notes/gone"))
}

// A path that is live again — a write took it after the delete — is not restored over: the write's conflict names
// the version it stands at, and nothing is written.
//
//nolint:thelper // a case of the suite, run as the body of its own subtest
func aRestoreOfALivePathIsTheWritesConflict(t *testing.T, newStore factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	_, err := r.UpsertConceptIn(ctx, coreConcept(b.ID, "notes/a", "one"), b, "cli", store.WriteOptions{Imported: true})
	require.NoError(t, err)
	_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, "notes/kept", "kept"), b, "agent", store.WriteOptions{})
	require.NoError(t, err)
	putInTheTrash(t, r, b, "notes/kept")

	// A write takes the path again, as no import writes: live, at a new version.
	live, err := r.UpsertConceptIn(ctx, coreConcept(b.ID, "notes/a", "one"), b, "agent", store.WriteOptions{})
	require.NoError(t, err)
	require.True(t, live.Changed)
	_, err = restore(t, r, b, "notes/a")
	var conflict *store.VersionConflictError
	require.ErrorAs(t, err, &conflict)
	assert.Equal(t, live.Version, conflict.Stored)
	stored, err := r.GetConcept(ctx, b.ID, "notes/a")
	require.NoError(t, err)
	assert.Equal(t, live.Version, stored.Version, "the restore wrote nothing")
}

// A write of a path in the trash makes the concept live again: the same row, a new version and its audit row of
// a write — whether the write holds what the concept held or other content. A creation alone is refused, as on a
// path that stands. An import's write of the same content is the exception, the case after this one.
//
//nolint:thelper // a case of the suite, run as the body of its own subtest
func aWriteOfAPathInTheTrashMakesItLive(t *testing.T, newStore factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	first, err := r.UpsertConceptIn(ctx, coreConcept(b.ID, "notes/a", "one"), b, "cli", store.WriteOptions{Imported: true})
	require.NoError(t, err)
	_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, "notes/kept", "kept"), b, "agent", store.WriteOptions{})
	require.NoError(t, err)

	putInTheTrash(t, r, b, "notes/kept")
	// The same content, written as no import writes: live again, the version grown, the row written as of a changed write.
	again, err := r.UpsertConceptIn(ctx, coreConcept(b.ID, "notes/a", "one"), b, "agent", store.WriteOptions{
		Audit: &store.AuditRow{Actor: "agent:ada", Action: store.ActionConceptPut}})
	require.NoError(t, err)
	assert.True(t, again.Changed)
	assert.False(t, again.Created)
	assert.Equal(t, first.Version+1, again.Version)
	stored, err := r.GetConcept(ctx, b.ID, "notes/a")
	require.NoError(t, err, "live again")
	assert.Equal(t, again.Version, stored.Version)
	var conflict *store.VersionConflictError
	_, err = restore(t, r, b, "notes/a")
	require.ErrorAs(t, err, &conflict, "and no longer in the trash: the path is live")

	// Other content: the changed lane, on the row of the trash — an import's write, so the path is the prune's again.
	// The delete is the door's: a concept a write made live again is no longer one an import gave.
	_, err = r.TrashConcept(ctx, b.ID, "notes/a", store.WriteOptions{}, store.AuditRow{Actor: "admin:ada", Action: store.ActionConceptDelete})
	require.NoError(t, err)
	changed, err := r.UpsertConceptIn(ctx, coreConcept(b.ID, "notes/a", "two"), b, "cli", store.WriteOptions{Imported: true})
	require.NoError(t, err)
	require.True(t, changed.Changed)
	stored, err = r.GetConcept(ctx, b.ID, "notes/a")
	require.NoError(t, err)
	assert.Equal(t, again.Version+1, stored.Version)
	assert.Equal(t, coreConcept(b.ID, "notes/a", "two").Content, stored.Content)

	// A creation alone is refused on a path in the trash, as on one that stands.
	putInTheTrash(t, r, b, "notes/kept")
	_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, "notes/a", "one"), b, "agent", store.WriteOptions{MustNotExist: true})
	require.ErrorAs(t, err, &conflict, "a creation alone")
	_, err = r.GetConcept(ctx, b.ID, "notes/a")
	assert.ErrorIs(t, err, store.ErrNotFound, "the refused write left it in the trash")
}

// A write whose caller names the version it read is refused over a concept in the trash, as over one that is not
// there: the conflict's Stored is 0, and it is ErrNotFound too. The concept stays in the trash at the version it was
// deleted at, and nothing is written — whether the write holds what the concept held or other content. A version that
// differs answers the version's conflict, as a live concept does. Without the option the write makes it live, as the
// case before says.
//
//nolint:thelper // a case of the suite, run as the body of its own subtest
func aWriteThatNamesTheVersionLeavesATrashedConceptThere(t *testing.T, newStore factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	_, err := r.UpsertConceptIn(ctx, coreConcept(b.ID, "notes/a", "one"), b, "cli", store.WriteOptions{Imported: true})
	require.NoError(t, err)
	_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, "notes/kept", "kept"), b, "agent", store.WriteOptions{})
	require.NoError(t, err)
	// A door's delete: the concept's row stays, at the version it was deleted at.
	_, err = r.TrashConcept(ctx, b.ID, "notes/a", store.WriteOptions{}, store.AuditRow{Actor: "admin:ada", Action: store.ActionConceptDelete})
	require.NoError(t, err)
	page, err := r.ListTrash(ctx, b.ID, store.TrashCursor{}, 0)
	require.NoError(t, err)
	require.Len(t, page.Rows, 1)
	before := page.Rows[0]
	entries, err := r.AuditAfter(ctx, 0, 100)
	require.NoError(t, err)

	for _, tc := range []struct{ name, text string }{{"what the concept holds", "one"}, {"other content", "two"}} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := r.UpsertConceptIn(ctx, coreConcept(b.ID, "notes/a", tc.text), b, "agent", store.WriteOptions{
				ExpectedVersion: before.Version, RefusesTrashed: true, Audit: &store.AuditRow{Actor: "agent:ada", Action: store.ActionConceptPut}})
			var conflict *store.VersionConflictError
			require.ErrorAs(t, err, &conflict)
			assert.Equal(t, before.Version, conflict.Expected)
			assert.Zero(t, conflict.Stored, "the answer is the one of a concept that is not there")
			assert.ErrorIs(t, err, store.ErrNotFound)
			_, err = r.GetConcept(ctx, b.ID, "notes/a")
			assert.ErrorIs(t, err, store.ErrNotFound, "still in the trash")
		})
	}
	// A version that differs is the conflict a live concept answers, and leaves it there as well: the version is
	// judged before the trash.
	_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, "notes/a", "two"), b, "agent", store.WriteOptions{
		ExpectedVersion: before.Version + 1, RefusesTrashed: true, Audit: &store.AuditRow{Actor: "agent:ada", Action: store.ActionConceptPut}})
	var conflict *store.VersionConflictError
	require.ErrorAs(t, err, &conflict)
	assert.Equal(t, before.Version, conflict.Stored, "a version that differs names the two versions")
	assert.Equal(t, before.Version+1, conflict.Expected)
	_, err = r.GetConcept(ctx, b.ID, "notes/a")
	assert.ErrorIs(t, err, store.ErrNotFound, "still in the trash")
	page, err = r.ListTrash(ctx, b.ID, store.TrashCursor{}, 0)
	require.NoError(t, err)
	require.Len(t, page.Rows, 1)
	assert.Equal(t, before.Version, page.Rows[0].Version, "no version is added")
	after, err := r.AuditAfter(ctx, 0, 100)
	require.NoError(t, err)
	assert.Equal(t, entries, after, "no row: the audit log stands as it was")
}

// An import's write of what a concept in the trash holds leaves it there: nothing is written — the row of the
// trash, the version and the audit log stand as they were — and the answer says so. Under Imported a differing
// content takes the changed lane and brings the concept back: a changed file wins.
//
//nolint:thelper // a case of the suite, run as the body of its own subtest
func anImportsWriteOfWhatATrashedConceptHoldsLeavesItThere(t *testing.T, newStore factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	_, err := r.UpsertConceptIn(ctx, coreConcept(b.ID, "notes/a", "one"), b, "cli", store.WriteOptions{Imported: true})
	require.NoError(t, err)
	_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, "notes/kept", "kept"), b, "agent", store.WriteOptions{})
	require.NoError(t, err)
	putInTheTrash(t, r, b, "notes/kept")
	page, err := r.ListTrash(ctx, b.ID, store.TrashCursor{}, 0)
	require.NoError(t, err)
	require.Len(t, page.Rows, 1)
	before := page.Rows[0]
	entries, err := r.AuditAfter(ctx, 0, 100)
	require.NoError(t, err)

	// The same content under Imported: left in the trash, and nothing written.
	left, err := r.UpsertConceptIn(ctx, coreConcept(b.ID, "notes/a", "one"), b, "cli", store.WriteOptions{Imported: true,
		Audit: &store.AuditRow{Actor: "cli:import", Action: store.ActionConceptPut}})
	require.NoError(t, err)
	assert.False(t, left.Changed)
	assert.True(t, left.LeftTrashed, "the answer says the concept was left in the trash")
	assert.Equal(t, before.Version, left.Version, "the version read is the one it stands at in the trash")
	_, err = r.GetConcept(ctx, b.ID, "notes/a")
	assert.ErrorIs(t, err, store.ErrNotFound, "still in the trash")
	page, err = r.ListTrash(ctx, b.ID, store.TrashCursor{}, 0)
	require.NoError(t, err)
	require.Len(t, page.Rows, 1)
	assert.Equal(t, before.DeletedAt, page.Rows[0].DeletedAt, "its delete stands as it was")
	assert.Equal(t, before.Version, page.Rows[0].Version, "no version is added")
	after, err := r.AuditAfter(ctx, 0, 100)
	require.NoError(t, err)
	assert.Equal(t, entries, after, "no row: the audit log stands as it was")

	// Other content under Imported: the changed lane, and the concept is live again.
	changed, err := r.UpsertConceptIn(ctx, coreConcept(b.ID, "notes/a", "two"), b, "cli", store.WriteOptions{Imported: true})
	require.NoError(t, err)
	assert.True(t, changed.Changed)
	assert.False(t, changed.LeftTrashed)
	stored, err := r.GetConcept(ctx, b.ID, "notes/a")
	require.NoError(t, err, "a changed file brings the concept back")
	assert.Equal(t, before.Version+1, stored.Version)
	assert.Equal(t, coreConcept(b.ID, "notes/a", "two").Content, stored.Content)
}

// A Task in the trash is in no listing and no claim: the typed listing carries the live tasks alone, the queue
// hands out none of it, its journal shows no note, and it is nobody's held task.
//
//nolint:thelper // a case of the suite, run as the body of its own subtest
func aTaskInTheTrashIsInNoListingAndNoClaim(t *testing.T, newStore factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	made, err := r.UpsertConceptIn(ctx, taskConcept(b.ID, "tasks/gone", okf.TaskOpen, "a task"), b, "cli", store.WriteOptions{Imported: true})
	require.NoError(t, err)
	live := seedTask(t, r, b, "tasks/live")
	_, err = noted(t, r, b, made.ID, "tasks/gone", tokenID(1), "a note")
	require.NoError(t, err)

	putInTheTrash(t, r, b, "tasks/live")

	typed, err := r.ListConceptsByType(ctx, "kb", okf.TaskType, store.TypedQuery{})
	require.NoError(t, err)
	require.Len(t, typed, 1, "the listing carries the live task alone")
	assert.Equal(t, "tasks/live", typed[0].Path)

	got, ok, err := r.ClaimNextReadyTaskIn(ctx, b, "", "", tokenID(2), store.Claimant{Holder: "w2"}, testLease)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "tasks/live", got.Path, "the live task is the queue's")
	_, ok, err = r.ClaimNextReadyTaskIn(ctx, b, "", "", tokenID(3), store.Claimant{Holder: "w3"}, testLease)
	require.NoError(t, err)
	assert.False(t, ok, "and a task in the trash is no claim")

	notes, err := r.ListTaskNotes(ctx, made.ID, 0, 10)
	require.NoError(t, err)
	assert.Empty(t, notes, "its journal shows no note")
	counts, err := r.CountTaskNotes(ctx, []int64{made.ID, live})
	require.NoError(t, err)
	assert.NotContains(t, counts, made.ID)
	_, has, err := r.GetTaskLease(ctx, made.ID)
	require.NoError(t, err)
	assert.False(t, has, "a task in the trash has no lease to read")
}

// A mark is written on no note in the trash: the note answers as an unknown one to the mark, as a deleted one did
// before the trash kept it, and no row is written.
//
//nolint:thelper // a case of the suite, run as the body of its own subtest
func aMarkIsWrittenOnNoNoteInTheTrash(t *testing.T, newStore factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	note, _ := writeNoteAs(t, r, b, &store.WriteOptions{Imported: true}, "policy/refunds")
	_, err := r.UpsertConceptIn(ctx, taskConcept(b.ID, "tasks/live", okf.TaskOpen, "a task"), b, "cli", store.WriteOptions{Imported: true})
	require.NoError(t, err)
	mark := func(version int) error {
		return r.SetReviewMark(ctx, &store.ReviewMark{BundleID: b.ID, Path: "policy/refunds", Version: version, Mark: store.ReviewMarkConfirmed,
			Digest: store.ReviewDigest(nil), MarkedBy: "admin:ada", MarkedAt: time.Date(2026, 12, 15, 6, 30, 0, 0, time.UTC)},
			store.AuditRow{Actor: "admin:ada", Action: store.ActionReviewSeen})
	}

	putInTheTrash(t, r, b, "tasks/live")

	rows := len(reviewAuditRows(t, r))
	assert.ErrorIs(t, mark(note.Version), store.ErrNotFound, "a note in the trash is an unknown one to a mark")
	assert.Len(t, reviewAuditRows(t, r), rows, "and the mark writes no row")
}

// A concept in the trash is no neighbour: what is read beside an edge — a concept's neighbours and a page of its
// links — names the live concepts alone, and the page's count with them.
//
//nolint:thelper // a case of the suite, run as the body of its own subtest
func aConceptInTheTrashIsNoNeighbour(t *testing.T, newStore factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	writeNoteAs(t, r, b, &store.WriteOptions{Imported: true}, "policy/gone")
	live, _ := writeNote(t, r, b, "policy/live", theLink("policy/gone"))
	nb, err := r.ListNeighbors(ctx, live.ID)
	require.NoError(t, err)
	require.Len(t, nb, 1, "the link stands before the delete")

	putInTheTrash(t, r, b, "policy/live")

	nb, err = r.ListNeighbors(ctx, live.ID)
	require.NoError(t, err)
	assert.Empty(t, nb, "a concept in the trash is no neighbour")
	rows, total, err := r.ListLinks(ctx, live.ID, store.LinksBoth, nil, 10)
	require.NoError(t, err)
	assert.Empty(t, rows, "and is in no page of the links")
	assert.Zero(t, total, "the page's count names the live links alone")
}

// The graph draws no edge to a concept in the trash: the link is stored still, and is drawn again when the concept
// is brought back.
//
//nolint:thelper // a case of the suite, run as the body of its own subtest
func theGraphDrawsNoEdgeToAConceptInTheTrash(t *testing.T, newStore factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	writeNoteAs(t, r, b, &store.WriteOptions{Imported: true}, "policy/gone")
	writeNote(t, r, b, "policy/live", theLink("policy/gone"))
	_, links, _, err := r.BundleGraph(ctx, b.ID, store.GraphOptions{})
	require.NoError(t, err)
	require.Len(t, links, 1, "the edge is drawn before the delete")

	putInTheTrash(t, r, b)

	_, links, _, err = r.BundleGraph(ctx, b.ID, store.GraphOptions{})
	require.NoError(t, err)
	assert.Empty(t, links, "no edge reaches a concept in the trash")

	_, err = restore(t, r, b, "policy/gone")
	require.NoError(t, err)
	_, links, _, err = r.BundleGraph(ctx, b.ID, store.GraphOptions{})
	require.NoError(t, err)
	assert.Len(t, links, 1, "and the stored edge is drawn again")
}

// A concept in the trash waits for no normalised words: a chunk of its own that has none is counted by neither the
// store's readiness nor the count, as the fill passes it by. The restore makes the words in its own transaction — the
// concept brought back waits for none — and a write of what the concept holds brings it back as its chunks stand: a
// chunk written with the setting off is counted again then, until the fill makes it.
//
//nolint:thelper // a case of the suite, run as the body of its own subtest
func aConceptInTheTrashWaitsForNoNormalisedWords(t *testing.T, newStore factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	words := []store.ChunkInput{{Heading: "Заголовок", Text: "Архив журналов обновляется"}}
	seedConcept(t, r, b, &concept{path: "old/one", chunks: words})
	r.SetNormalisedWords(true)
	waiting, err := r.CountChunksWithoutNorm(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, waiting, "written before the setting: the chunk waits")

	_, err = r.TrashConcept(ctx, b.ID, "old/one", store.WriteOptions{}, store.AuditRow{Actor: "admin:ada", Action: store.ActionConceptDelete})
	require.NoError(t, err)

	waiting, err = r.CountChunksWithoutNorm(ctx)
	require.NoError(t, err)
	assert.Zero(t, waiting, "a concept in the trash is not counted")

	_, err = restore(t, r, b, "old/one")
	require.NoError(t, err)
	waiting, err = r.CountChunksWithoutNorm(ctx)
	require.NoError(t, err)
	assert.Zero(t, waiting, "brought back with its words: the restore made them in its transaction")
	made, _, more, err := r.FillTextNorm(ctx, "", 10)
	require.NoError(t, err)
	assert.Zero(t, made, "nothing waits for the fill")
	assert.False(t, more)

	// A write of what a concept in the trash holds brings it back as its chunks stand, words or none.
	r.SetNormalisedWords(false)
	seedConcept(t, r, b, &concept{path: "old/two", chunks: words})
	r.SetNormalisedWords(true)
	_, err = r.TrashConcept(ctx, b.ID, "old/two", store.WriteOptions{}, store.AuditRow{Actor: "admin:ada", Action: store.ActionConceptDelete})
	require.NoError(t, err)
	waiting, err = r.CountChunksWithoutNorm(ctx)
	require.NoError(t, err)
	assert.Zero(t, waiting)
	res := seedConcept(t, r, b, &concept{path: "old/two", chunks: words})
	assert.True(t, res.Changed, "the write brings the concept back")
	waiting, err = r.CountChunksWithoutNorm(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, waiting, "its chunk without words is counted again")
	made, _, more, err = r.FillTextNorm(ctx, "", 10)
	require.NoError(t, err)
	assert.Equal(t, 1, made)
	assert.False(t, more, "one concept was all that waited")
	waiting, err = r.CountChunksWithoutNorm(ctx)
	require.NoError(t, err)
	assert.Zero(t, waiting)
}

// A Task in the trash is in neither of the janitor's lists, lease-less or with a lease that ran out: it is not
// returned, and takes no place of the batch — one a call, a live task of a higher id is returned alone. Brought
// back, it is returned as any other.
//
//nolint:thelper // a case of the suite, run as the body of its own subtest
func aTaskInTheTrashIsTheJanitorsNeither(t *testing.T, newStore factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	seedTaskStatus(t, r, b, "tasks/gone", okf.TaskInProgress)
	dead := seedTaskStatus(t, r, b, "tasks/dead-gone", okf.TaskInProgress)
	leaseRanOut(t, r, dead, tokenID(1), "dead-worker")
	seedTaskStatus(t, r, b, "tasks/live", okf.TaskInProgress)
	audit := store.AuditRow{Actor: "admin:ada", Action: store.ActionConceptDelete}
	for _, path := range []string{"tasks/gone", "tasks/dead-gone"} {
		_, err := r.TrashConcept(ctx, b.ID, path, store.WriteOptions{}, audit)
		require.NoError(t, err)
	}

	stale, err := r.ExpireTaskLeases(ctx, 1)
	require.NoError(t, err)
	assert.Equal(t, []string{"tasks/live"}, pathsOf(stale), "one a call: the live task, not a lower id in the trash")
	stale, err = r.ExpireTaskLeases(ctx, 100)
	require.NoError(t, err)
	assert.Equal(t, []string{"tasks/live"}, pathsOf(stale))

	_, err = restore(t, r, b, "tasks/dead-gone")
	require.NoError(t, err)
	stale, err = r.ExpireTaskLeases(ctx, 100)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"tasks/live", "tasks/dead-gone"}, pathsOf(stale), "brought back: its lease that ran out is cleared, and it is returned")
}
