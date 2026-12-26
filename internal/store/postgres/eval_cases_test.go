package postgres_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/store/storetest"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// The family of the reviewed set, over the PostgreSQL store.
func TestSuiteEvalCases(t *testing.T) {
	storetest.EvalCases(t, newEmptyStore)
}

// The migration of the reviewed set is applied with the schema, and its row stands in the ledger under the
// number the file is named by.
func TestEvalCasesMigrationIsInTheLedger(t *testing.T) {
	// A database from nothing: the stand's template carries the schema, and this is about what the open leaves.
	db := testdb.BarePG(t).DB(t)
	for _, extension := range []string{"vector", "pg_textsearch"} {
		if _, err := db.ExecContext(t.Context(), `CREATE EXTENSION `+extension); err != nil {
			t.Fatalf("the extension %s: %v", extension, err)
		}
	}
	if _, err := postgres.New(t.Context(), db); err != nil {
		t.Fatalf("the store on PostgreSQL: %v", err)
	}
	var version int
	var name string
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT version, name FROM schema_migrations WHERE name = $1`, "eval_cases").Scan(&version, &name))
	assert.Equal(t, 21, version)
}
