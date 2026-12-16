package postgres

import (
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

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
	db := testdb.NewPG(t).DB(t)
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
