package postgres

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/testdb"
)

// What the server says of its storage and of the role: the tests' server runs with fsync off, and its role owns
// the schema its tables go to. Nothing changes: no table is made.
func TestReadSettingsSaysTheStorageAndTheRole(t *testing.T) {
	db := testdb.BarePG(t).DB(t)

	s, err := ReadSettings(t.Context(), db)
	require.NoError(t, err)
	assert.False(t, s.FSync, "the tests' server runs with fsync off")
	assert.Equal(t, "public", s.Schema)
	assert.True(t, s.MayCreate)
	assert.False(t, hasTable(t, db, "schema_migrations"), "the reading made no table")
}
