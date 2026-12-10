package postgres_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A bundle a write makes of a draft is made as a draft is: a fresh uuid when the draft names none — two drafts
// without one cannot share it — and the defaults of an empty version and of empty settings.
func TestABundleAMadeOfADraftHasAnIdAndTheDefaults(t *testing.T) {
	s, _ := storeWithItsDatabase(t)
	ctx := t.Context()
	seen := map[string]bool{}
	for _, slug := range []string{"fresh", "another"} {
		draft := &store.Bundle{Slug: slug, Title: "A title"}
		_, err := s.UpsertConceptIn(ctx, &store.Concept{BundleID: "none", Path: "p", Type: "Note", Status: "draft", Content: "c", ContentHash: "h"},
			draft, "tok", store.WriteOptions{})
		require.NoError(t, err)
		b, err := s.GetBundle(ctx, slug)
		require.NoError(t, err)
		assert.NotEmpty(t, b.ID)
		assert.False(t, seen[b.ID], "two bundles share an id")
		seen[b.ID] = true
		assert.Equal(t, "0.3", b.OKFVersion)
		assert.JSONEq(t, `{}`, string(b.Settings))
		assert.Equal(t, "A title", b.Title)
	}
}

// A changed write makes the concepts whose near edges reached the concept wait for the near pass again, each under
// its own key — what the page of the waiting reads — and the concept under its own. A concept the edges did not
// reach is left alone.
func TestAChangedWriteQueuesTheNeighboursUnderTheirOwnKeys(t *testing.T) {
	s, db := storeWithItsDatabase(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	concept := func(path, hash string) int64 {
		c := &store.Concept{BundleID: b.ID, Path: path, Type: "Note", Status: "stable", Content: hash, ContentHash: hash}
		res, err := s.UpsertConceptIn(ctx, c, b, "tok", store.WriteOptions{})
		require.NoError(t, err)
		return res.ID
	}
	far, middle := concept("far", "1"), concept("middle", "1")
	concept("apart", "1")
	_, err = db.ExecContext(ctx, `UPDATE concepts SET near_queued = NULL`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO near_edges (src_id, dst_id, score, embedding_model) VALUES ($1, $2, 0.9, 'm')`, far, middle)
	require.NoError(t, err)

	_, err = s.UpsertConceptIn(ctx, &store.Concept{BundleID: b.ID, Path: "middle", Type: "Note", Status: "stable", Content: "2", ContentHash: "2"},
		b, "tok", store.WriteOptions{})
	require.NoError(t, err)

	rows, err := db.QueryContext(ctx, `SELECT key, COALESCE(near_queued, '') FROM concepts ORDER BY key`)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	var got [][2]string
	for rows.Next() {
		var r [2]string
		require.NoError(t, rows.Scan(&r[0], &r[1]))
		got = append(got, r)
	}
	require.NoError(t, rows.Err())
	assert.Equal(t, [][2]string{{"kb/apart", ""}, {"kb/far", "kb/far"}, {"kb/middle", "kb/middle"}}, got)
}
