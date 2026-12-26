package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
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

// A chunk of an empty text — a picture's, written pending as every chunk is — is in no page of the pending: a
// text's model makes no vector of it. It stays in the concept's chunks, and nothing is sent of it.
func TestAChunkOfAnEmptyTextIsInNoPageOfThePending(t *testing.T) {
	s, _ := opened(t)
	ctx := context.Background()
	b, err := s.UpsertBundle(ctx, "kb", "kb", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	sum := sha256.Sum256([]byte("body"))
	c := &store.Concept{BundleID: b.ID, Path: "shots/screen", Type: okf.AssetType, Title: "screen", Status: "stable",
		Body: "body", Content: "---\ntype: Asset\n---\nbody", ContentHash: hex.EncodeToString(sum[:])}
	_, err = s.UpsertConceptIn(ctx, c, b, "seeder", store.WriteOptions{Chunks: []store.ChunkInput{{Text: ""}}})
	require.NoError(t, err)
	c = &store.Concept{BundleID: b.ID, Path: "notes/text", Type: okf.AssetType, Title: "text", Status: "stable",
		Body: "body", Content: "---\ntype: Asset\n---\nbody", ContentHash: hex.EncodeToString(sum[:])}
	_, err = s.UpsertConceptIn(ctx, c, b, "seeder", store.WriteOptions{Chunks: []store.ChunkInput{{Text: "a text"}}})
	require.NoError(t, err)

	page, err := s.ListPendingChunks(ctx, 10, "model")
	require.NoError(t, err)
	require.Len(t, page, 1, "the text's chunk alone")
	assert.Equal(t, "notes/text", page[0].Path)
}

// The two counts of the assets: one at read with no chunk is a format no reader took; one whose chunk is a
// picture's — of an empty text — with no vector waits for a multimodal model. A text with its chunks and a
// picture with a vector are in neither; a concept in the trash is in neither.
func TestTheAssetsAreCountedUnreadAndUnembedded(t *testing.T) {
	s, db := opened(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "kb", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	sum := sha256.Sum256([]byte("body"))
	asset := func(path, body string) *store.Concept {
		return &store.Concept{BundleID: b.ID, Path: path, Type: okf.AssetType, Title: path, Status: "stable",
			Body: body, Content: "---\ntype: Asset\n---\n" + body, ContentHash: hex.EncodeToString(sum[:])}
	}
	none, text, picture := []store.ChunkInput{}, []store.ChunkInput{{Text: "a text"}}, []store.ChunkInput{{Text: ""}}
	for i, c := range []*struct {
		*store.Concept
		chunks []store.ChunkInput
	}{{asset("files/none", ""), none}, {asset("shots/one", ""), picture}, {asset("notes/text", "a text"), text}} {
		row := &store.AssetInput{Kind: store.AssetUpload, ExternalID: c.Path, Name: c.Path, Path: c.Path, MediaType: "text/plain",
			Size: 1, SHA256: fmt.Sprintf("%064x", i+1), State: store.AssetRead}
		_, err := s.UpsertConceptIn(ctx, c.Concept, b, "seeder", store.WriteOptions{Chunks: c.chunks, Asset: row})
		require.NoError(t, err)
	}
	unread, err := s.CountAssetsUnread(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(1), unread, "the format no reader took alone")
	images, err := s.CountImagesUnembedded(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(1), images, "the picture alone")
	_, err = db.ExecContext(ctx, `UPDATE chunks SET embedding = '[1,2,3]'::vector WHERE text = ''`)
	require.NoError(t, err)
	images, err = s.CountImagesUnembedded(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(0), images, "a picture with a vector is not waiting")
}
