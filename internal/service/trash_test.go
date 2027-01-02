package service

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A concept the prune put in the trash stays there while its file says what it stores: a delete in capsa is a
// decision an import does not undo in silence. The plan counts the file kept_trashed and the import the same,
// and the import writes nothing — no version, no row. A file that changed brings the concept back: an update.
func TestImportBringsAFileOfTheTrashBack(t *testing.T) {
	f := newServiceFixture(t)
	reader := token(t, f.svc, store.ScopeRead)
	files := map[string]string{notePath(0) + ".md": noteAt(0), notePath(1) + ".md": noteAt(1)}
	root := writeFiles(t, files)
	_, err := f.svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{})
	require.NoError(t, err)

	// The prune takes the second back: it is in the trash, and a read answers as an unknown one.
	require.NoError(t, os.Remove(filepath.Join(root, notePath(1)+".md")))
	_, err = f.svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{Prune: true, Yes: true})
	require.NoError(t, err)
	_, err = f.svc.GetConcept(t.Context(), reader, "kb", notePath(1))
	assert.ErrorIs(t, err, store.ErrNotFound, "in the trash")

	// The file comes back as it was: the delete stands. The plan and the import count it the same way, and
	// the import writes nothing — no version, no row.
	require.NoError(t, os.WriteFile(filepath.Join(root, notePath(1)+".md"), []byte(noteAt(1)), 0o600))
	rows := len(auditEntries(t, f.repo))
	plan := planned(t, f, root, ImportOptions{})
	assert.Equal(t, []string{notePath(1)}, plan.Paths.KeptTrashed.Paths, "an unchanged file leaves the trash alone")
	assert.Equal(t, 1, plan.KeptTrashed)
	assert.Equal(t, []string{}, plan.Paths.Updated.Paths, "nothing is an update")
	assert.Equal(t, []string{notePath(0)}, plan.Paths.Unchanged.Paths, "the other file says what its concept stores")
	_, err = f.svc.GetConcept(t.Context(), reader, "kb", notePath(1))
	assert.ErrorIs(t, err, store.ErrNotFound, "still in the trash")
	page, err := f.svc.ListTrash(t.Context(), reader, "kb", store.TrashCursor{}, 0)
	require.NoError(t, err)
	require.Len(t, page.Concepts, 1)
	assert.Equal(t, 1, page.Concepts[0].Version, "no version is added")
	assert.Len(t, auditEntries(t, f.repo), rows, "no row: the import changed nothing")

	// The import's answer names the file beside its count: a client that sends the folder again asks nothing of
	// the concept's door for it.
	kept, err := f.svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{})
	require.NoError(t, err)
	assert.Equal(t, 1, kept.KeptTrashed)
	assert.Equal(t, []string{notePath(1)}, kept.KeptTrashedPaths.Paths, "the answer names the file left in the trash")
	assert.Zero(t, kept.KeptTrashedPaths.More)
	assert.Len(t, auditEntries(t, f.repo), rows, "and the import wrote nothing")

	// A file absent from the directory leaves the trash alone too: the prune is the person's, by its flag.
	require.NoError(t, os.Remove(filepath.Join(root, notePath(1)+".md")))
	st, err := f.svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{})
	require.NoError(t, err)
	assert.Zero(t, st.KeptTrashed, "the file is not there to be left")
	_, err = f.svc.GetConcept(t.Context(), reader, "kb", notePath(1))
	assert.ErrorIs(t, err, store.ErrNotFound, "in the trash, with its file gone")

	// The file changed: the person's change brings the concept back — an update, its row written.
	changed := noteAt(1) + "Changed on purpose.\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, notePath(1)+".md"), []byte(changed), 0o600))
	rows = len(auditEntries(t, f.repo))
	plan = planned(t, f, root, ImportOptions{})
	assert.Equal(t, []string{notePath(1)}, plan.Paths.Updated.Paths, "a changed file brings a concept out of the trash")
	assert.Equal(t, []string{}, plan.Paths.KeptTrashed.Paths)
	assert.Equal(t, 1, plan.Updated)
	v, err := f.svc.GetConcept(t.Context(), reader, "kb", notePath(1))
	require.NoError(t, err, "live again")
	assert.Equal(t, 2, v.Version)
	assert.Contains(t, v.Content, "Changed on purpose.")
	assert.Len(t, auditEntries(t, f.repo), rows+1, "the import's row: the run changed something")
	// A prune with the file back among the directory's takes nothing.
	_, err = f.svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{Prune: true})
	require.NoError(t, err)
	_, err = f.svc.GetConcept(t.Context(), reader, "kb", notePath(1))
	assert.NoError(t, err)
}

// The restore through the service: the concept comes back as it was with its version grown, its audit row
// stands, and a path that is live is the write's conflict. The token's restriction holds as on every write.
func TestServiceRestoresAConcept(t *testing.T) {
	f := newServiceFixture(t)
	writer := token(t, f.svc, store.ScopeWrite)
	files := map[string]string{notePath(0) + ".md": noteAt(0), notePath(1) + ".md": noteAt(1)}
	root := writeFiles(t, files)
	_, err := f.svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{})
	require.NoError(t, err)
	require.NoError(t, os.Remove(filepath.Join(root, notePath(1)+".md")))
	_, err = f.svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{Prune: true, Yes: true})
	require.NoError(t, err)

	v, err := f.svc.RestoreConcept(t.Context(), writer, "kb", notePath(1))
	require.NoError(t, err)
	assert.Equal(t, 2, v.Version)
	assert.True(t, v.Changed, "the restore stores a version: the view says so, as a changed write's does")
	assert.Contains(t, v.Content, "Text 001.")
	restored := 0
	for _, e := range auditEntries(t, f.repo) {
		if e.Action == store.ActionConceptRestore && e.Path == notePath(1) {
			restored++
			assert.JSONEq(t, `{"restored": true, "changed": true, "version": 2}`, string(e.Detail))
		}
	}
	assert.Equal(t, 1, restored, "one row, in the same request")
	_, err = f.svc.RestoreConcept(t.Context(), writer, "kb", notePath(1))
	assert.ErrorIs(t, err, store.ErrVersionConflict, "a path that is live")
	_, err = f.svc.RestoreConcept(t.Context(), writer, "kb", notePath(9))
	assert.ErrorIs(t, err, store.ErrNotFound, "a path not in the trash")
	_, err = f.svc.RestoreConcept(t.Context(), writer, "nowhere", notePath(1))
	assert.ErrorIs(t, err, ErrNoBundle, "an unknown bundle")
}

// The delete through the service: a concept goes to the trash and its audit row stands in the same request; the
// version the caller expected is judged — another one is the write's conflict, 0 is invalid — and the scope and
// the token's restriction hold as on every write.
func TestServicePutsAConceptInTheTrash(t *testing.T) {
	f := newServiceFixture(t)
	writer := token(t, f.svc, store.ScopeWrite)
	files := map[string]string{notePath(0) + ".md": noteAt(0), notePath(1) + ".md": noteAt(1)}
	root := writeFiles(t, files)
	_, err := f.svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{})
	require.NoError(t, err)

	// Another version than the stored one is the write's conflict, and 0 is invalid: nothing is written.
	assert.ErrorIs(t, f.svc.TrashConcept(t.Context(), writer, "kb", notePath(0), ExpectVersion(7)), store.ErrVersionConflict)
	assert.ErrorIs(t, f.svc.TrashConcept(t.Context(), writer, "kb", notePath(0), MustNotExist()), ErrInvalidVersion, "0 creates only")
	_, err = f.svc.GetConcept(t.Context(), writer, "kb", notePath(0))
	require.NoError(t, err, "a refused delete writes nothing")

	// The stored version: the trash. A read answers as an unknown one from then on, on the service's own reads.
	require.NoError(t, f.svc.TrashConcept(t.Context(), writer, "kb", notePath(0), ExpectVersion(1)))
	_, err = f.svc.GetConcept(t.Context(), writer, "kb", notePath(0))
	assert.ErrorIs(t, err, store.ErrNotFound, "a concept in the trash answers as an unknown one")
	assert.ErrorIs(t, f.svc.TrashConcept(t.Context(), writer, "kb", notePath(0)), store.ErrNotFound, "in the trash already")
	deleted := 0
	for _, e := range auditEntries(t, f.repo) {
		if e.Action == store.ActionConceptDelete && e.Path == notePath(0) {
			deleted++
			assert.JSONEq(t, `{"expected_version": 1, "deleted": true, "changed": true, "version": 1}`, string(e.Detail))
		}
	}
	assert.Equal(t, 1, deleted, "one row, in the same request")

	// The scope, the restriction and the policy: as on every write. A live concept stands under a refused delete.
	reader := token(t, f.svc, store.ScopeRead)
	assert.ErrorIs(t, f.svc.TrashConcept(t.Context(), reader, "kb", notePath(1)), ErrForbidden, "no write scope")
	_, err = f.svc.CreateBundle(t.Context(), "test", "other", "", "")
	require.NoError(t, err)
	_, restricted, err := f.svc.tokens.CreateToken(t.Context(), "test", "elsewhere", []string{store.ScopeRead, store.ScopeWrite}, []string{"other"})
	require.NoError(t, err)
	assert.ErrorIs(t, f.svc.TrashConcept(t.Context(), restricted, "kb", notePath(1)), ErrNoBundle, "a base the token was not given")
	assert.ErrorIs(t, f.svc.TrashConcept(t.Context(), writer, "nowhere", notePath(1)), ErrNoBundle, "an unknown bundle")
	_, err = f.svc.GetConcept(t.Context(), writer, "kb", notePath(1))
	require.NoError(t, err)

	// A Task a live lease sits on is not trashed, whoever holds it.
	_, err = f.svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Path: "tasks/t", Title: "T", Body: "do it"})
	require.NoError(t, err)
	_, err = f.svc.ClaimTask(t.Context(), writer, "kb", "tasks/t", "")
	require.NoError(t, err)
	assert.ErrorIs(t, f.svc.TrashConcept(t.Context(), writer, "kb", "tasks/t"), store.ErrLeaseHeld)
}

// A concept brought back is a row of the feed, as its delete is: a mirror that consumed the delete writes the
// restored file again from an export since its cursor.
func TestExportSinceWritesAConceptBroughtBack(t *testing.T) {
	f := newServiceFixture(t)
	writer := token(t, f.svc, store.ScopeWrite)
	files := map[string]string{notePath(0) + ".md": noteAt(0), notePath(1) + ".md": noteAt(1)}
	root := writeFiles(t, files)
	_, err := f.svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{})
	require.NoError(t, err)
	err = f.svc.TrashConcept(t.Context(), writer, "kb", notePath(1))
	require.NoError(t, err)

	// A mirror as it stands after the delete, and the head it consumed up to.
	mirror := t.TempDir()
	_, err = f.svc.ExportBundle(t.Context(), "kb", mirror, false)
	require.NoError(t, err)
	assert.NoFileExists(t, filepath.Join(mirror, notePath(1)+".md"))
	head, err := f.svc.FeedHead(t.Context(), "kb")
	require.NoError(t, err)

	_, err = f.svc.RestoreConcept(t.Context(), writer, "kb", notePath(1))
	require.NoError(t, err)

	page, err := f.svc.Changes(t.Context(), writer, &head, "kb", 0)
	require.NoError(t, err)
	require.Len(t, page.Changes, 1, "the restore is a change of the feed")
	assert.Equal(t, store.ActionConceptRestore, page.Changes[0].Kind)
	assert.Equal(t, notePath(1), page.Changes[0].Path)

	d, err := f.svc.ExportBundleSince(t.Context(), "kb", mirror, head, true)
	require.NoError(t, err)
	assert.Equal(t, 1, d.Changed, "one concept: the one brought back")
	assert.Equal(t, 2, d.Written, "its file and index.md, which lists it again")
	assert.Zero(t, d.Removed)
	body, err := os.ReadFile(filepath.Join(mirror, notePath(1)+".md"))
	require.NoError(t, err, "the restored file is written again")
	assert.Equal(t, noteAt(1), string(body))
}

// An unchecked write of a path in the trash makes the concept live again, as the store's lanes do: the write's
// read meets the row in the trash and carries its version. A creation alone is still refused, so is a write that
// names the version the concept was deleted at — as over one that is not there — and a read of the path still
// answers as an unknown one.
func TestAWriteOfAPathInTheTrashMakesItLive(t *testing.T) {
	f := newServiceFixture(t)
	reader := token(t, f.svc, store.ScopeRead)
	writer := token(t, f.svc, store.ScopeWrite)
	files := map[string]string{notePath(0) + ".md": noteAt(0)}
	root := writeFiles(t, files)
	_, err := f.svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{})
	require.NoError(t, err)
	err = f.svc.TrashConcept(t.Context(), writer, "kb", notePath(0))
	require.NoError(t, err)
	_, err = f.svc.GetConcept(t.Context(), reader, "kb", notePath(0))
	assert.ErrorIs(t, err, store.ErrNotFound, "in the trash")

	// No expected version: the write meets the row and lands over it.
	_, _, err = f.svc.PutConcept(t.Context(), writer, "kb", notePath(0), noteAt(0))
	require.NoError(t, err, "an unchecked write of a path in the trash")
	v, err := f.svc.GetConcept(t.Context(), reader, "kb", notePath(0))
	require.NoError(t, err, "live again")
	assert.Equal(t, 2, v.Version)

	// A creation alone is refused on a path in the trash, as on one that stands.
	err = f.svc.TrashConcept(t.Context(), writer, "kb", notePath(0))
	require.NoError(t, err)
	_, _, err = f.svc.PutConcept(t.Context(), writer, "kb", notePath(0), noteAt(0), MustNotExist())
	var conflict *store.VersionConflictError
	assert.ErrorAs(t, err, &conflict, "a creation alone")
	_, err = f.svc.GetConcept(t.Context(), reader, "kb", notePath(0))
	assert.ErrorIs(t, err, store.ErrNotFound, "still in the trash")

	// The version it was deleted at, named: not the concept the caller read. The write is refused as over one that
	// is not there — the store judges it inside the write — and nothing brings the concept back.
	_, _, err = f.svc.PutConcept(t.Context(), writer, "kb", notePath(0), noteAt(0), ExpectVersion(2))
	var missing *store.VersionConflictError
	require.ErrorAs(t, err, &missing)
	assert.Zero(t, missing.Stored, "the answer is the one of a concept that is not there")
	assert.ErrorIs(t, err, store.ErrNotFound)
	_, err = f.svc.GetConcept(t.Context(), reader, "kb", notePath(0))
	assert.ErrorIs(t, err, store.ErrNotFound, "a write that names the version brings nothing back")
}

// A source rewritten while its target was in the trash loses the edge, which its file still names: the restore
// links the source again, and the two are neighbours as before.
func TestARestoreLinksAgainWhatLinksToTheConcept(t *testing.T) {
	f := newServiceFixture(t)
	writer := token(t, f.svc, store.ScopeWrite)
	source := "---\ntype: Note\ntitle: The source\n---\nSee [the target](n001.md).\n"
	files := map[string]string{notePath(0) + ".md": source, notePath(1) + ".md": noteAt(1)}
	root := writeFiles(t, files)
	_, err := f.svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{})
	require.NoError(t, err)
	links := func() int {
		page, err := f.svc.ConceptLinks(t.Context(), writer, "kb", notePath(0), store.LinksOut, nil, 10)
		require.NoError(t, err)
		return page.Total
	}
	require.Equal(t, 1, links(), "the source links to the target")

	err = f.svc.TrashConcept(t.Context(), writer, "kb", notePath(1))
	require.NoError(t, err)
	_, _, err = f.svc.PutConcept(t.Context(), writer, "kb", notePath(0), source)
	require.NoError(t, err, "the source is written again over the trash: no edge reaches the target")
	assert.Zero(t, links())

	_, err = f.svc.RestoreConcept(t.Context(), writer, "kb", notePath(1))
	require.NoError(t, err)
	assert.Equal(t, 1, links(), "the restore links the source again")
}

// The listing of the trash through the service: the deleted concepts, the newest deletion first, each with the
// days left to the purge from the setting and restorable; a limit cuts the page and the cursor continues it. The
// token's restriction holds as on every read: a base it is not given answers as an unknown one.
func TestServiceListsTheTrash(t *testing.T) {
	f := newServiceFixtureIn(t, "kb", Config{TrashDays: 30})
	writer := token(t, f.svc, store.ScopeWrite)
	reader := token(t, f.svc, store.ScopeRead)
	files := map[string]string{notePath(0) + ".md": noteAt(0), notePath(1) + ".md": noteAt(1), notePath(2) + ".md": noteAt(2)}
	root := writeFiles(t, files)
	_, err := f.svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{})
	require.NoError(t, err)
	for _, i := range []int{1, 0} {
		require.NoError(t, f.svc.TrashConcept(t.Context(), writer, "kb", notePath(i)))
	}
	// The first delete is twenty-nine days and a half old: a day stands to the purge.
	_, err = f.db.ExecContext(t.Context(), `UPDATE concepts SET deleted_at = now() - interval '29 days 12 hours' WHERE key = $1`, "kb/"+notePath(1))
	require.NoError(t, err)

	page, err := f.svc.ListTrash(t.Context(), reader, "kb", store.TrashCursor{}, 0)
	require.NoError(t, err)
	require.Len(t, page.Concepts, 2)
	assert.Equal(t, notePath(0), page.Concepts[0].Path, "the newest deletion first")
	assert.Equal(t, 30, page.Concepts[0].DaysLeft, "deleted a moment ago: the setting's days stand")
	assert.True(t, page.Concepts[0].Restorable)
	assert.Empty(t, page.Concepts[0].Reason)
	assert.Equal(t, 1, page.Concepts[0].Version, "the version it was deleted at")
	assert.Equal(t, notePath(1), page.Concepts[1].Path)
	assert.Equal(t, 1, page.Concepts[1].DaysLeft, "twenty-nine days and a half: one whole day stands")
	assert.Equal(t, store.TrashCursor{}, page.Next, "one page holds all of it")
	assert.Equal(t, 30, page.Days, "the setting the purge runs by, as the process holds it")

	first, err := f.svc.ListTrash(t.Context(), reader, "kb", store.TrashCursor{}, 1)
	require.NoError(t, err)
	require.Len(t, first.Concepts, 1)
	require.NotEqual(t, store.TrashCursor{}, first.Next, "a row stands after the page")
	rest, err := f.svc.ListTrash(t.Context(), reader, "kb", first.Next, 1)
	require.NoError(t, err)
	assert.Equal(t, []string{notePath(1)}, trashedPathsOf(rest.Concepts), "the page after the cursor: the rest, once")
	assert.Equal(t, store.TrashCursor{}, rest.Next)

	_, err = f.svc.ListTrash(t.Context(), reader, "nowhere", store.TrashCursor{}, 0)
	assert.ErrorIs(t, err, ErrNoBundle, "an unknown bundle")
	_, err = f.svc.ImportBundleWith(t.Context(), "import", root, "elsewhere", ImportOptions{})
	require.NoError(t, err)
	other := restrictedToken(t, f.svc, "other", []string{"elsewhere"})
	_, err = f.svc.ListTrash(t.Context(), other, "kb", store.TrashCursor{}, 0)
	assert.ErrorIs(t, err, ErrNoBundle, "a base outside the token's list answers as an unknown one")

	// A Config built by hand names no day: nothing is purged, and every row answers zero days left.
	bare := newServiceFixture(t)
	_, err = bare.svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{})
	require.NoError(t, err)
	require.NoError(t, bare.svc.TrashConcept(t.Context(), token(t, bare.svc, store.ScopeWrite), "kb", notePath(0)))
	page, err = bare.svc.ListTrash(t.Context(), reader, "kb", store.TrashCursor{}, 0)
	require.NoError(t, err)
	require.Len(t, page.Concepts, 1)
	assert.Zero(t, page.Concepts[0].DaysLeft)
	assert.Zero(t, page.Days, "and the answer names no day")
}

// trashedPathsOf is the paths of a page of the trash, in its order.
func trashedPathsOf(rows []TrashedView) []string {
	out := make([]string, len(rows))
	for i := range rows {
		out[i] = rows[i].Path
	}
	return out
}

// trashPageStore stands for a database in the test of the page's bounds: its listing answers one row for the
// limit handed to it, and the test reads the limit back.
type trashPageStore struct {
	listingStore
	handed int
}

func (s *trashPageStore) GetBundle(context.Context, string) (*store.Bundle, error) {
	return &store.Bundle{ID: "id-kb", Slug: "kb"}, nil
}

func (s *trashPageStore) ListTrash(_ context.Context, _ string, _ store.TrashCursor, limit int) (store.TrashPage, error) {
	s.handed = limit
	return store.TrashPage{Rows: make([]store.TrashedConcept, limit)}, nil
}

// The page the trash's listing answers is bounded above as every listing's is: 0 or less asks the page's size,
// one above it is cut to it, one between stands. The fake answers one row for the limit the service let
// through, so the page's length is the bound's answer.
func TestListTrashHonoursThePageAskedFor(t *testing.T) {
	s := &trashPageStore{}
	svc := New(s, nil, slog.New(slog.DiscardHandler), Config{})
	reader := &store.Token{Name: "reader", Scopes: []string{store.ScopeRead}}
	for _, tc := range []struct {
		limit, want int
	}{
		{0, store.TrashPageLimit},
		{1, 1},
		{store.TrashPageLimit, store.TrashPageLimit},
		{store.TrashPageLimit + 1, store.TrashPageLimit},
		{-3, store.TrashPageLimit},
	} {
		page, err := svc.ListTrash(t.Context(), reader, "kb", store.TrashCursor{}, tc.limit)
		require.NoError(t, err)
		assert.Len(t, page.Concepts, tc.want, "limit %d", tc.limit)
		assert.Equal(t, tc.want, s.handed, "the store is asked for the clamped limit, %d asked", tc.limit)
	}
}

// The purge through the service: the worker's pass over the home's store takes the concepts older than the
// bound — the setting's days back from the clock — and nothing younger, each with its audit row under the
// pass's actor; a second pass over the same bound is idle.
func TestServicePurgesTheTrash(t *testing.T) {
	f := newServiceFixtureIn(t, "kb", Config{TrashDays: 30})
	writer := token(t, f.svc, store.ScopeWrite)
	reader := token(t, f.svc, store.ScopeRead)
	files := map[string]string{notePath(0) + ".md": noteAt(0), notePath(1) + ".md": noteAt(1), notePath(2) + ".md": noteAt(2)}
	root := writeFiles(t, files)
	_, err := f.svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{})
	require.NoError(t, err)
	// The bound is read before the deletes are dated, so a delete of thirty days is not older than it by the
	// clock's march: only the one of thirty-one days is.
	before := time.Now().Add(-30 * 24 * time.Hour)
	for i := range 3 {
		require.NoError(t, f.svc.TrashConcept(t.Context(), writer, "kb", notePath(i)))
		_, err := f.db.ExecContext(t.Context(), `UPDATE concepts SET deleted_at = now() - $1 * interval '1 day' WHERE key = $2`, 31-i, "kb/"+notePath(i))
		require.NoError(t, err)
	}

	gone, more, err := f.svc.PurgeTrash(t.Context(), before)
	require.NoError(t, err)
	assert.Equal(t, []trashPurge{{Slug: "", Purged: 1}}, gone, "the home's store: the one of thirty-one days")
	assert.False(t, more)
	_, err = f.svc.RestoreConcept(t.Context(), writer, "kb", notePath(0))
	assert.ErrorIs(t, err, store.ErrNotFound, "purged for good: as an unknown one")
	for _, i := range []int{1, 2} {
		_, err = f.svc.RestoreConcept(t.Context(), writer, "kb", notePath(i))
		require.NoError(t, err, "the younger stand, restorable")
	}
	purged := 0
	for _, e := range auditEntries(t, f.repo) {
		if e.Action == store.ActionConceptPurge {
			purged++
			assert.Equal(t, notePath(0), e.Path)
			assert.Equal(t, purgeActor, e.Actor)
		}
	}
	assert.Equal(t, 1, purged, "one row, under the pass's actor")
	deletes := 0
	for _, e := range auditEntries(t, f.repo) {
		if e.Action == store.ActionConceptDelete {
			deletes++
		}
	}
	assert.Equal(t, 3, deletes, "the audit log keeps its rows: the three deletes stand")

	gone, more, err = f.svc.PurgeTrash(t.Context(), before)
	require.NoError(t, err)
	assert.Empty(t, gone, "the same bound again: nothing stands, nothing is counted")
	assert.False(t, more)
	page, err := f.svc.ListTrash(t.Context(), reader, "kb", store.TrashCursor{}, 0)
	require.NoError(t, err)
	assert.Empty(t, page.Concepts, "the two younger were brought back: the trash is empty")
}

// A base in a database of its own (CAPSA_DATABASE_PER_BASE on): the trash is listed through the base's own store,
// and the purge's pass reaches the base's database — a delete older than the bound goes there, row and all, and
// a newer one stays; nothing of the base stands in the home's trash, and a second pass is idle. The old day is
// written by hand: no door writes a day of the past.
func TestTheTrashOfABaseOfItsOwnIsListedAndPurgedThere(t *testing.T) {
	svc, home, dsn, b, _ := ownBase(t, "own")
	ctx := t.Context()
	writer := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	reader := &store.Token{Name: "reader", Scopes: []string{store.ScopeRead}}
	for _, p := range []string{"notes/one", "notes/three"} {
		require.NoError(t, svc.TrashConcept(ctx, writer, "own", p))
	}
	own, err := sql.Open("pgx", mustInDatabase(t, dsn, store.DatabaseName(b.ID, b.Slug)))
	require.NoError(t, err)
	t.Cleanup(func() { _ = own.Close() })
	_, err = own.ExecContext(ctx, `UPDATE concepts SET deleted_at = now() - interval '40 days' WHERE key = 'own/notes/one'`)
	require.NoError(t, err)

	page, err := svc.ListTrash(ctx, reader, "own", store.TrashCursor{}, 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"notes/three", "notes/one"}, trashedPathsOf(page.Concepts), "the base's own trash, the newest first")
	inHome, err := home.ListTrash(ctx, b.ID, store.TrashCursor{}, 0)
	require.NoError(t, err)
	assert.Empty(t, inHome.Rows, "nothing of the base stands in the home's database")

	before := time.Now().Add(-30 * 24 * time.Hour)
	gone, more, err := svc.PurgeTrash(ctx, before)
	require.NoError(t, err)
	assert.False(t, more, "one page held everything")
	assert.Equal(t, []trashPurge{{Slug: "own", Purged: 1}}, gone, "the count is the base's, from its own database")
	page, err = svc.ListTrash(ctx, reader, "own", store.TrashCursor{}, 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"notes/three"}, trashedPathsOf(page.Concepts), "the younger one stays")
	var rows int
	require.NoError(t, own.QueryRowContext(ctx, `SELECT count(*) FROM concepts WHERE key = 'own/notes/one'`).Scan(&rows))
	assert.Zero(t, rows, "the old one is gone from the base's database")

	idle, more, err := svc.PurgeTrash(ctx, before)
	require.NoError(t, err)
	assert.Empty(t, idle, "a second pass is idle")
	assert.False(t, more)
}

// refusingWrites is a store whose concept's write refuses one path: the connection went away mid-run. Every
// other call goes through to the store it wraps.
type refusingWrites struct {
	store.Store

	path string
}

func (f *refusingWrites) UpsertConceptInSeq(ctx context.Context, c *store.Concept, b *store.Bundle, actor string, o store.WriteOptions, opts ...store.SendOption) (store.UpsertConceptResult, error) { //nolint:gocritic // the store's signature
	if c.Path == f.path {
		return store.UpsertConceptResult{}, errors.New("the connection closed")
	}
	return f.Store.UpsertConceptInSeq(ctx, c, b, actor, o, opts...)
}

// A run that fails after a file was left in the trash names that file beside its count, as a run that ended
// does: the answer a client reads on the failure is the one it would have read without it, and a client that
// sends the folder again asks nothing of the concept's door for the path it is named.
func TestImportNamesTheKeptTrashedPathsOfAFailedRun(t *testing.T) {
	f := newServiceFixture(t)
	writer := token(t, f.svc, store.ScopeWrite)
	root := writeFiles(t, map[string]string{notePath(0) + ".md": noteAt(0), notePath(1) + ".md": noteAt(1)})
	_, err := f.svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{})
	require.NoError(t, err)
	require.NoError(t, f.svc.TrashConcept(t.Context(), writer, "kb", notePath(0), ExpectVersion(1)))

	// The second file changed — the import's write — and the store refuses that write; the first says what its
	// trashed concept stores, and is counted before it.
	changed := noteAt(1) + "Changed on purpose.\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, notePath(1)+".md"), []byte(changed), 0o600))
	svc := New(&refusingWrites{Store: f.repo, path: notePath(1)}, nil, f.svc.logger, f.svc.cfg)
	st, err := svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{})
	require.Error(t, err, "the run failed on the second file")
	assert.Equal(t, 1, st.KeptTrashed, "the count collected before the failure stands")
	assert.Equal(t, []string{notePath(0)}, st.KeptTrashedPaths.Paths, "and the answer names the file")
	assert.Zero(t, st.KeptTrashedPaths.More)
}
