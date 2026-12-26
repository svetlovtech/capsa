package postgres

import (
	"bytes"
	"database/sql"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// workMem is the memory a pool's connection gets for maintenance, as the server answers SHOW on it.
func workMem(t *testing.T, db *sql.DB) string {
	t.Helper()
	var v string
	require.NoError(t, db.QueryRowContext(t.Context(), `SHOW maintenance_work_mem`).Scan(&v))
	return v
}

// openedNoticing is a database of the test's with both extensions, a pool the server's notices are read on, and a
// store on it at the width and the memory of the build given.
func openedNoticing(t *testing.T, dim uint, mem string) (*Store, *sql.DB) {
	t.Helper()
	db, err := OpenWithNotices(testdb.NewPG(t).URL)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	for _, extension := range []string{"vector", "pg_textsearch"} {
		_, err := db.ExecContext(t.Context(), `CREATE EXTENSION IF NOT EXISTS `+extension)
		require.NoError(t, err)
	}
	s, err := NewDimWith(t.Context(), db, dim, Options{IndexBuildMem: mem})
	require.NoError(t, err)
	return s, db
}

// The memory of the vector index's build is the build's alone: the index is built with it, and after the build's
// transaction the connection that ran it and a connection of another pool answer the server's value.
func TestTheIndexBuildMemoryIsTheBuildsAlone(t *testing.T) {
	other := testdb.NewPG(t).DB(t)
	server := workMem(t, other)
	s, db := openedNoticing(t, 384, "512MB")

	require.Equal(t, "512MB", s.buildMem)
	require.Contains(t, indexDefinition(t, db), "vector(384)", "the index stands at the width")

	// The build once more, on a pool of one connection: the SHOW after it asks the connection that ran it.
	db.SetMaxOpenConns(1)
	_, err := db.ExecContext(t.Context(), `DROP INDEX chunks_by_vector`)
	require.NoError(t, err)
	require.NoError(t, s.buildVectorIndex(t.Context()))
	require.Equal(t, server, workMem(t, db), "the connection of the build: after its transaction, the server's value")
	require.Equal(t, server, workMem(t, other), "another connection: the server's value")
}

// A build whose graph no longer fits its memory is logged as the engine says it: the count of the tuples, the
// engine's hint, and the setting to raise. Every other notice of the pool stays out of the log.
func TestTheNoticeOfABuildThatNoLongerFitsIsLogged(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	s, db := openedNoticing(t, 384, "1MB")
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "fit", "Knowledge", "", "0.3", nil)
	require.NoError(t, err)
	made, err := s.UpsertConceptIn(ctx, &store.Concept{
		BundleID: b.ID, Path: "a", Type: "Note", Title: "a", Status: "stable", Content: "x", ContentHash: "x",
	}, b, "editor", store.WriteOptions{Chunks: []store.ChunkInput{{Ord: 0, Heading: "a", Text: "x"}}})
	require.NoError(t, err)
	// More vectors of the width than 1MB holds a graph of: one unit vector of the basis for each, in order.
	_, err = db.ExecContext(ctx, `INSERT INTO chunks (concept_id, ord, text, embedding, pending, data)
		SELECT $1, i, 'x', (SELECT '[' || string_agg(CASE WHEN j = i % 384 THEN '1' ELSE '0' END, ',' ORDER BY j) || ']'
			FROM generate_series(0, 383) j)::vector, false, '{}'::jsonb
		FROM generate_series(1, 1500) i`, made.ID)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `DROP INDEX chunks_by_vector`)
	require.NoError(t, err)
	require.Empty(t, logs.String(), "nothing before the build")

	require.NoError(t, s.buildVectorIndex(ctx))

	line := logs.String()
	require.Contains(t, line, noFitPrefix)
	require.Contains(t, line, "tuples=")
	require.Contains(t, line, "CAPSA_INDEX_BUILD_MEM")
	require.Contains(t, line, "Increase maintenance_work_mem to speed up builds")
	require.Contains(t, indexDefinition(t, db), "vector(384)", "the index stands: a notice is no failure")
}
