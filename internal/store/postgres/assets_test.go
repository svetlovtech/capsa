package postgres

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The plan of the page of the assets that wait — the rows of the states pending and failed by their next
// attempt. The partial index answers it: the rows that wait are read, and the rest of the table is not walked.
// The rows are written straight into the tables, in the store's own shape: the plan is what is asked of.
func TestTheWaitingAssetsAreReadThroughThePartialIndex(t *testing.T) {
	s, db := opened(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "kb", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `WITH c AS (
		INSERT INTO concepts (bundle_id, path, key, type, status, version, content_hash, data, created_at, updated_at)
		SELECT $1, 'files/' || i, 'kb/files/' || i, 'Asset', 'stable', 1, 'h', '{}'::jsonb, now(), now()
		FROM generate_series(1, 3000) AS i RETURNING id)
		INSERT INTO assets (concept_id, external_id, kind, name, path, media_type, size, sha256, state, next_attempt_at, created_at, updated_at)
		SELECT a.id, 'files/' || a.id, 'upload', 'files/' || a.id, 'files/' || a.id, 'text/plain', 1, repeat('a', 64),
			CASE WHEN a.id % 20 = 0 THEN 'pending' ELSE 'embedded' END,
			CASE WHEN a.id % 20 = 0 THEN now() + (a.id || ' seconds')::interval END, now(), now()
		FROM c a`, b.ID)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `ANALYZE assets`)
	require.NoError(t, err)

	var plan string
	require.NoError(t, db.QueryRowContext(ctx, `EXPLAIN (FORMAT JSON) SELECT a.id FROM assets a WHERE a.state IN ('pending', 'failed')
		AND (a.next_attempt_at, a.id) > (now(), 0) ORDER BY a.next_attempt_at, a.id LIMIT 100`).Scan(&plan))
	assert.Contains(t, plan, `"Index Name": "assets_waiting"`, "the partial index answers the page")
	assert.NotContains(t, plan, `"Node Type": "Seq Scan"`, "the table is not walked")
}
