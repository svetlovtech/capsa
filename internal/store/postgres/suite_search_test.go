package postgres_test

import (
	"database/sql"
	"testing"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/store/storetest"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// The searches' suite over the PostgreSQL store: the vector search, the word search, the literal lookup, the
// word search's opt-in normalisation, whose index the store builds at its switch, the nearest words, the words as
// written (the standby of the word search), the created range, the updated
// range, the excluded paths, the source and the generated range, the frontmatter filter, the tags' two ways, a store at another width, a change of the width under one model
// and a store left at the old width.
func TestSuiteSearch(t *testing.T) {
	storetest.Search(t, newEmptyStore)
	storetest.NormalisedWords(t, newEmptyStore)
	storetest.Similar(t, newEmptyStore)
	storetest.AsWritten(t, newEmptyStore)
	storetest.CreatedRange(t, newDatedStore)
	storetest.UpdatedRange(t, newUpdatedStore)
	storetest.ExcludedPathsSourceAndGenerated(t, newEmptyStore)
	storetest.ExactPathAndNamedTasks(t, newEmptyStore)
	storetest.WhereSuite(t, newEmptyStore)
	storetest.TagsSuite(t, newEmptyStore)
	storetest.AnotherWidth(t, atWidth)
	storetest.WidthSwitch(t, aDatabase)
	storetest.WidthUnderTheBareName(t, aDatabase)
	storetest.APictureUnderTheBareName(t, aDatabase)
	storetest.WidthLeftAtTheOldWidth(t, aDatabase)
}

// aDatabase is one empty database and its doors: the store at each width asked for, on that database alone.
func aDatabase(tb testing.TB) storetest.Doors {
	tb.Helper()
	db := newEmptyDB(tb)
	return func(dims ...uint) []store.Store {
		out := make([]store.Store, 0, len(dims))
		for _, dim := range dims {
			s, err := postgres.NewDim(tb.Context(), db, dim)
			if err != nil {
				tb.Fatalf("the store on PostgreSQL at %d: %v", dim, err)
			}
			out = append(out, s)
		}
		return out
	}
}

// newEmptyDB is an empty database of the test's with the schema applied and the two extensions the schema and the
// searches need.
func newEmptyDB(tb testing.TB) *sql.DB {
	tb.Helper()
	db := testdb.NewPG(tb).DB(tb)
	for _, extension := range []string{"vector", "pg_textsearch"} {
		if _, err := db.ExecContext(tb.Context(), `CREATE EXTENSION IF NOT EXISTS `+extension); err != nil {
			tb.Fatalf("the extension %s: %v", extension, err)
		}
	}
	return db
}

// newDatedStore is an empty store and the way a concept's created time is written on its database: the test's own
// statement, since the store reads the clock at a write and no door of it takes that time.
func newDatedStore(tb testing.TB) (store.Store, storetest.Dater) {
	tb.Helper()
	db := newEmptyDB(tb)
	s, err := postgres.New(tb.Context(), db)
	if err != nil {
		tb.Fatalf("the store on PostgreSQL: %v", err)
	}
	return s, func(tb testing.TB, _ store.Store, key string, at time.Time) {
		tb.Helper()
		if _, err := db.ExecContext(tb.Context(), `UPDATE concepts SET created_at = $1 WHERE key = $2`, at.UTC(), key); err != nil {
			tb.Fatalf("the created time of a concept: %v", err)
		}
	}
}

// newUpdatedStore is an empty store and the way a concept's updated time is written on its database:
// the test's own statement, since the store reads the clock at a write and no door of it takes that time.
func newUpdatedStore(tb testing.TB) (store.Store, storetest.Dater) {
	tb.Helper()
	db := newEmptyDB(tb)
	s, err := postgres.New(tb.Context(), db)
	if err != nil {
		tb.Fatalf("the store on PostgreSQL: %v", err)
	}
	return s, func(tb testing.TB, _ store.Store, key string, at time.Time) {
		tb.Helper()
		if _, err := db.ExecContext(tb.Context(), `UPDATE concepts SET updated_at = $1 WHERE key = $2`, at.UTC(), key); err != nil {
			tb.Fatalf("the updated time of a concept: %v", err)
		}
	}
}

// atWidth is an empty store with the vectors dim wide.
func atWidth(tb testing.TB, dim uint) store.Store {
	tb.Helper()
	s, err := postgres.NewDim(tb.Context(), newEmptyDB(tb), dim)
	if err != nil {
		tb.Fatalf("the store on PostgreSQL: %v", err)
	}
	return s
}
