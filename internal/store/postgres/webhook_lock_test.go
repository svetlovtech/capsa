package postgres

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A cursor's placement waits for a clear that holds the token's row, and reads the address again when it goes on:
// it writes no cursor for the webhook the clear took away. Two connections — the clear's, holding the row as
// ClearTokenWebhook locks it, and the placement's, blocked at the row and then refused; the wait ends on a state the
// server reports, never on an interval.
func TestAWebhookCursorPlacementWaitsForAClear(t *testing.T) {
	s, db := storeOnItsDatabase(t)
	ctx := t.Context()
	made, err := s.CreateToken(ctx, "agent-1", "hash-1", "mem_", []string{store.ScopeRead}, nil, nil)
	require.NoError(t, err)
	_, err = s.SetTokenWebhook(ctx, made.ID, "https://hooks.example.test/one", strings.Repeat("ab", 16), nil)
	require.NoError(t, err)

	clearing, err := db.Conn(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = clearing.Close() })
	tx, err := clearing.BeginTx(ctx, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = tx.Rollback() }) // a failed test ends here, and the placement never hangs on the row
	var holder int
	require.NoError(t, tx.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&holder))
	var live bool
	require.NoError(t, tx.QueryRowContext(ctx, `SELECT webhook_url IS NOT NULL FROM tokens WHERE id = $1 FOR UPDATE`, made.ID).Scan(&live))
	require.True(t, live, "the webhook stands while the clear holds the row")

	placed := make(chan error, 1)
	go func() { placed <- s.WebhookCursorPlaced(ctx, made.ID, "db_a", 3) }()
	awaitBlockedBy(t, db, holder, placed)

	_, err = tx.ExecContext(ctx, clearTokenWebhookSQL, made.ID)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, clearWebhookCursorsSQL, made.ID)
	require.NoError(t, err)
	require.NoError(t, tx.Commit())

	require.NoError(t, <-placed, "the placement is no error: the webhook is gone, and nothing is written")
	var rows int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM token_webhook_cursors WHERE token_id = $1`, made.ID).Scan(&rows))
	assert.Zero(t, rows, "no cursor for a webhook the clear took away under the placement")
}
