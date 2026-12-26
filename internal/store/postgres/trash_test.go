package postgres

import (
	"encoding/json"
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// trashMigration is the file that adds the column of the trash: the build from before it carries none of it.
const trashMigration = "0025_trash.sql"

// schemaBeforeTrash is the migrations this binary carries below the trash: what a build from before it applied.
func schemaBeforeTrash(t *testing.T) fstest.MapFS {
	t.Helper()
	fsys, err := Schema()
	require.NoError(t, err)
	entries, err := fs.ReadDir(fsys, ".")
	require.NoError(t, err)
	old := fstest.MapFS{}
	for _, e := range entries {
		if e.Name() >= trashMigration {
			continue
		}
		body, err := fs.ReadFile(fsys, e.Name())
		require.NoError(t, err)
		old[e.Name()] = &fstest.MapFile{Data: body}
	}
	require.Contains(t, old, "0024_journal_target.sql", "the migrations below the trash are read")
	return old
}

// hasColumn: the table holds a column of that name.
func hasColumn(t *testing.T, db querier, table, column string) bool {
	t.Helper()
	var has bool
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT EXISTS (SELECT 1 FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = $1 AND column_name = $2)`, table, column).Scan(&has))
	return has
}

// A database a build from before the trash brought to its ledger is brought to the head by the migrations this
// binary carries, as at every start: the column stands afterwards and is empty on a concept written before it —
// the concept is live, and nothing is written anew.
func TestTheLedgerBringsTheTrashColumnToADatabaseFromBeforeIt(t *testing.T) {
	// A database from nothing: the stand's template carries the schema, and this is about what the open leaves.
	db := testdb.BarePG(t).DB(t)
	// What an administrator leaves a database: the two extensions the schema needs.
	for _, extension := range []string{VectorExt, TextSearchExt} {
		_, err := db.ExecContext(t.Context(), `CREATE EXTENSION `+extension)
		require.NoError(t, err)
	}
	require.NoError(t, Apply(t.Context(), db, schemaBeforeTrash(t)))
	require.False(t, hasColumn(t, db, "concepts", "deleted_at"), "a build from before the trash has no column")
	// A bundle and a concept as a build from before the column wrote them: no column of the trash named.
	_, err := db.ExecContext(t.Context(), `INSERT INTO bundles (id, slug, data, created_at, updated_at)
		VALUES ('trash-base', 'trash', '{}', now(), now())`)
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), `INSERT INTO concepts (bundle_id, path, key, type, status, version, content_hash, data, created_at, updated_at)
		VALUES ('trash-base', 'a.md', 'trash/a.md', 'Concept', 'stable', 1, 'hash', '{}', now(), now())`)
	require.NoError(t, err)

	schema, err := Schema()
	require.NoError(t, err)
	require.NoError(t, Apply(t.Context(), db, schema))

	require.True(t, hasColumn(t, db, "concepts", "deleted_at"))
	var live bool
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT deleted_at IS NULL FROM concepts WHERE key = 'trash/a.md'`).Scan(&live))
	require.True(t, live, "a concept written before the column is live")
	require.Equal(t, 1, rowsOf(t, db, "concepts"), "the migration wrote no row and took none")
}

// A concept in the trash is hidden from every read: a read by key answers ErrNotFound, as an unknown one, and a
// listing, the word search, the links and the neighbours carry it no more; the others stand. The column is set by
// a statement: the door that sets it — the import's prune — has its case in the store's suite.
func TestATrashedConceptIsHiddenFromTheReads(t *testing.T) {
	db := testdb.NewPG(t).DB(t)
	for _, extension := range []string{VectorExt, TextSearchExt} {
		_, err := db.ExecContext(t.Context(), `CREATE EXTENSION IF NOT EXISTS `+extension)
		require.NoError(t, err)
	}
	s, err := New(t.Context(), db)
	require.NoError(t, err)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "trash", "trash", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	kept := trashConcept(t, s, b, "kept", "a zither kept\n")
	gone := trashConcept(t, s, b, "gone", "a xylophone gone\n", store.LinkInput{Kind: "link", Path: "kept"})
	filter := &store.Filter{BundleID: b.ID}
	hits, err := s.SearchFTS(ctx, "xylophone", filter, 10)
	require.NoError(t, err)
	require.Len(t, hits, 1, "the word search finds the concept while it is live")

	trashed, err := db.ExecContext(ctx, `UPDATE concepts SET deleted_at = now() WHERE bundle_id = $1 AND id = $2`, b.ID, gone.ID)
	require.NoError(t, err)
	moved, err := trashed.RowsAffected()
	require.NoError(t, err)
	require.EqualValues(t, 1, moved, "one concept went to the trash")

	_, err = s.GetConcept(ctx, b.ID, "gone")
	require.ErrorIs(t, err, store.ErrNotFound, "a trashed concept answers as an unknown one")
	listed, err := s.ListConcepts(ctx, "trash", "", true)
	require.NoError(t, err)
	require.Len(t, listed, 1, "the listing carries the live concept alone")
	require.Equal(t, kept.Path, listed[0].Path)
	hits, err = s.SearchFTS(ctx, "xylophone", filter, 10)
	require.NoError(t, err)
	require.Empty(t, hits, "the word search carries no chunk of a trashed concept")
	n, err := s.CountLinks(ctx, b.ID)
	require.NoError(t, err)
	require.Zero(t, n, "a link of a trashed source is not counted")
	// The live concept's neighbours: the link the trashed concept made to it is not one.
	neighbours, err := s.ListNeighbors(ctx, kept.ID)
	require.NoError(t, err)
	require.Empty(t, neighbours, "a trashed concept is nobody's neighbour")
	_, err = s.GetConcept(ctx, b.ID, "kept")
	require.NoError(t, err, "the other concept stands")
}

// trashConcept stores one live concept of the bundle, its links with it, and answers what the store read back.
func trashConcept(t *testing.T, s *Store, b *store.Bundle, path, content string, links ...store.LinkInput) *store.Concept {
	t.Helper()
	// The store chunks nothing: the concept's content is its one chunk, as a write of the service carries it.
	chunks := []store.ChunkInput{{Ord: 0, Heading: path, Text: content}}
	_, err := s.UpsertConceptIn(t.Context(), &store.Concept{BundleID: b.ID, Path: path, Type: "Note", Status: "stable",
		Content: content, ContentHash: path}, b, "trash-test", store.WriteOptions{Links: links, Chunks: chunks})
	require.NoError(t, err)
	c, err := s.GetConcept(t.Context(), b.ID, path)
	require.NoError(t, err)
	return c
}
