package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/store/storetest"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// The ledger of the answers' bytes over the PostgreSQL store.
func TestSuiteAnswerLedger(t *testing.T) {
	storetest.AnswerLedger(t, newEmptyStore)
}

// The window's first day is since's in UTC whatever the session's zone: a store whose sessions sit eight hours west
// of UTC is asked for a day, and a row of the day before — folded into the ledger — is not in it. With the test
// server: the cast of an instant to a date is the server's, and only the server shows the zone's work.
func TestAnswerLedgerWindowIsUTCInASessionWestOfUTC(t *testing.T) {
	pg := testdb.NewPG(t)
	cfg, err := pgx.ParseConfig(pg.URL)
	require.NoError(t, err)
	cfg.RuntimeParams["TimeZone"] = "America/Los_Angeles"
	db := stdlib.OpenDB(*cfg)
	t.Cleanup(func() { _ = db.Close() })
	for _, extension := range []string{"vector", "pg_textsearch"} {
		_, err := db.ExecContext(t.Context(), `CREATE EXTENSION IF NOT EXISTS `+extension)
		require.NoError(t, err)
	}
	s, err := postgres.New(t.Context(), db)
	require.NoError(t, err)
	var zone string
	require.NoError(t, db.QueryRowContext(t.Context(), `SHOW TimeZone`).Scan(&zone))
	assert.Equal(t, "America/Los_Angeles", zone)

	ctx := context.Background()
	since := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	require.NoError(t, s.Journal(ctx, store.JournalEntry{At: since.Add(-time.Hour), TokenID: "tok-1", Actor: "agent", Kind: store.JournalTool,
		Name: "memory_get", Status: store.JournalAnswered, Ms: 3, Bytes: 2500}))
	require.NoError(t, s.Journal(ctx, store.JournalEntry{At: since.Add(time.Hour), TokenID: "tok-1", Actor: "agent", Kind: store.JournalTool,
		Name: "memory_get", Status: store.JournalAnswered, Ms: 3, Bytes: 300}))
	n, err := s.FoldJournal(ctx, 1000, time.Now())
	require.NoError(t, err)
	require.Equal(t, 2, n)
	got, err := s.AnswerLedger(ctx, since, "", "")
	require.NoError(t, err)
	assert.Equal(t, []store.AnswerRow{{Day: since, Tool: "memory_get", TokenID: "tok-1", Calls: 1, Bytes: 300}}, got,
		"the row of the day before since, in UTC, is not in the window")
}
