package postgres

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The plan of the pictures' page — the chunks of an empty text after the page's key, with their concepts and their
// assets' rows, as ListPendingImagesAfter asks. The partial index on the empty text answers it: the pictures' chunks
// are read in the page's order and the texts' chunks are not walked, a tick under a model. The rows are written
// straight into the tables, in the store's own shape, the texts' many and the pictures' few, as a database stands:
// the plan is what is asked of.
func TestThePicturesPageIsReadThroughThePartialIndex(t *testing.T) {
	s, db := opened(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "kb", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `WITH c AS (
		INSERT INTO concepts (bundle_id, path, key, type, status, version, content_hash, data, created_at, updated_at)
		SELECT $1, 'files/' || i, 'kb/files/' || i, 'Asset', 'stable', 1, 'h', '{}'::jsonb, now(), now()
		FROM generate_series(1, 240000) AS i RETURNING id),
		k AS (
		INSERT INTO chunks (concept_id, ord, text, pending, data)
		SELECT id, 0, CASE WHEN id % 20 = 0 THEN '' ELSE 'a text of a few words' END, false, '{}'::jsonb FROM c RETURNING concept_id)
		INSERT INTO assets (concept_id, external_id, kind, name, path, media_type, size, sha256, state, created_at, updated_at)
		SELECT concept_id, 'files/' || concept_id, 'upload', 'files/' || concept_id, 'files/' || concept_id, 'image/png', 1,
			repeat('a', 64), 'embedded', now(), now() FROM k WHERE concept_id % 20 = 0`, b.ID)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `ANALYZE concepts, chunks, assets`)
	require.NoError(t, err)

	args := make([]any, 0, 3)
	args = append(args, int64(0), 0)
	rule, args := picturesRuleOf("model", args)
	q := pendingImages + rule + fmt.Sprintf(`) ORDER BY k.concept_id, k.ord LIMIT $%d`, len(args)+1)
	args = append(args, 256)
	var plan string
	require.NoError(t, db.QueryRowContext(ctx, `EXPLAIN (FORMAT JSON) `+q, args...).Scan(&plan))
	nodes := planNodes(t, plan)
	assert.True(t, planHas(nodes, "Index Name", "chunks_pictures"), "the partial index answers the page: %s", plan)
	for _, n := range nodes {
		if n["Relation Name"] == "chunks" {
			assert.NotEqual(t, "Seq Scan", n["Node Type"], "the texts' chunks are not walked")
		}
	}

	page, err := s.ListPendingImagesAfter(ctx, 10, "model", store.ChunkKey{})
	require.NoError(t, err)
	require.Len(t, page, 10, "a page is taken from the head")
	for i, p := range page {
		assert.Equal(t, "image/png", p.MediaType)
		if i > 0 {
			assert.Less(t, page[i-1].ConceptID, p.ConceptID, "in the page's order")
		}
	}
}

// planNodes is every node of a plan in JSON, the root first.
func planNodes(t *testing.T, plan string) []map[string]any {
	t.Helper()
	var doc []struct {
		Plan map[string]any `json:"Plan"`
	}
	require.NoError(t, json.Unmarshal([]byte(plan), &doc))
	require.Len(t, doc, 1)
	var out []map[string]any
	var walk func(n map[string]any)
	walk = func(n map[string]any) {
		out = append(out, n)
		if children, ok := n["Plans"].([]any); ok {
			for _, c := range children {
				if child, ok := c.(map[string]any); ok {
					walk(child)
				}
			}
		}
	}
	walk(doc[0].Plan)
	return out
}

// planHas says whether a node of the plan carries the key at the value.
func planHas(nodes []map[string]any, key, value string) bool {
	for _, n := range nodes {
		if v, ok := n[key].(string); ok && v == value {
			return true
		}
	}
	return false
}
