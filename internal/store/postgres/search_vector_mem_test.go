package postgres

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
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

// openedNoticing is a database of the test's with both extensions, a pool the server's notices are read on and
// hand to logger, and a store on it at the width and the memory of the build given.
func openedNoticing(t *testing.T, dim uint, mem string, logger *slog.Logger) (*Store, *sql.DB) {
	t.Helper()
	db, err := OpenWithNotices(testdb.NewPG(t).URL, logger)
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
	s, db := openedNoticing(t, 384, "512MB", nil)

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

// A build whose graph no longer fits its memory is logged over the pool's logger, as the engine says it: the
// count of the tuples, the engine's hint, and the setting to raise. Every other notice of the pool stays out of
// the log. The logger is the one the opener was given — CAPSA_LOG_LEVEL and CAPSA_LOG_FORMAT hold for the line:
// under a handler at error it is not written, under a JSON handler it is one JSON object — and slog's default,
// which the process never sets, is told nothing.
func TestTheNoticeOfABuildThatNoLongerFitsIsLogged(t *testing.T) {
	const line = "the index of the vector search: its graph no longer fits the memory of the build; raise the setting"
	tests := []struct {
		name   string
		level  slog.Level
		text   bool // a text handler, as a terminal reads; else JSON
		writes bool
	}{
		{"a text handler at info", slog.LevelInfo, true, true},
		{"a JSON handler at info", slog.LevelInfo, false, true},
		{"a JSON handler at error", slog.LevelError, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var lines, dflt bytes.Buffer
			var handler slog.Handler = slog.NewJSONHandler(&lines, &slog.HandlerOptions{Level: tt.level})
			if tt.text {
				handler = slog.NewTextHandler(&lines, &slog.HandlerOptions{Level: tt.level})
			}
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&dflt, nil)))
			t.Cleanup(func() { slog.SetDefault(previous) })

			s, db := openedNoticing(t, 384, "1MB", slog.New(handler))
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
			require.Empty(t, lines.String(), "nothing before the build")

			require.NoError(t, s.buildVectorIndex(ctx))

			assert.Empty(t, dflt.String(), "slog's default, which the process never sets, is told nothing")
			switch {
			case !tt.writes:
				assert.Empty(t, lines.String(), "nothing is written under a handler at error")
			case tt.text:
				written := lines.String()
				assert.Contains(t, written, "level=WARN")
				assert.Contains(t, written, line)
				assert.Contains(t, written, noFitPrefix)
				assert.Contains(t, written, "tuples=")
				assert.Contains(t, written, "CAPSA_INDEX_BUILD_MEM")
				assert.Contains(t, written, "Increase maintenance_work_mem to speed up builds")
			default:
				var written map[string]any
				require.NoError(t, json.Unmarshal(lines.Bytes(), &written), "one JSON line: %s", lines.String())
				assert.Equal(t, "WARN", written["level"])
				assert.Equal(t, line, written["msg"])
				assert.Equal(t, "CAPSA_INDEX_BUILD_MEM", written["setting"])
				assert.Equal(t, "Increase maintenance_work_mem to speed up builds.", written["hint"], "the engine's own, as it writes it")
				notice, _ := written["notice"].(string)
				tuples, _ := written["tuples"].(string)
				assert.True(t, strings.HasPrefix(notice, noFitPrefix), "the engine's message: %q", notice)
				assert.Contains(t, notice, " after "+tuples+" tuples")
			}
			assert.Contains(t, indexDefinition(t, db), "vector(384)", "the index stands: a notice is no failure")
		})
	}
}
