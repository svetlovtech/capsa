package postgres

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The column of a base's database is absent on every row that stood before it: a bundle made as the rows are made
// is of the home database. The decode reads the absence as the home and a name as itself — through the lookup and
// the listing alike — and no answer carries it.
func TestBundleDatabaseIsAbsentUntilARowNamesOne(t *testing.T) {
	s, db := opened(t)
	ctx := t.Context()
	b, err := s.CreateBundle(ctx, "kb", "Knowledge", "", "0.3", nil, nil)
	require.NoError(t, err)

	var absent bool
	require.NoError(t, db.QueryRowContext(ctx, `SELECT database IS NULL FROM bundles WHERE id = $1`, b.ID).Scan(&absent))
	assert.True(t, absent, "the column is absent on the row that was made")
	assert.Empty(t, b.Database)

	_, err = db.ExecContext(ctx, `UPDATE bundles SET database = $2 WHERE id = $1`, b.ID, "b_kb_da1b528")
	require.NoError(t, err)
	stored, err := s.GetBundle(ctx, "kb")
	require.NoError(t, err)
	assert.Equal(t, "b_kb_da1b528", stored.Database)
	list, err := s.ListBundles(ctx, "")
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "b_kb_da1b528", list[0].Database, "the listing reads the column before its counts")

	raw, err := json.Marshal(stored)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "database", "no answer carries the name")
}

// A bundle is stored as it is given: the row names the database of its own, a taken slug is refused with nothing
// written, and a refresh of the metadata leaves the name as it stands.
func TestStoreBundleNamesTheDatabaseAndNeverUpdates(t *testing.T) {
	s, db := opened(t)
	ctx := t.Context()
	registry := store.DraftBundle("kb", "Knowledge", "", "0.3", json.RawMessage(`{}`))
	registry.Database = "b_kb_da1b528"
	stored, err := s.StoreBundle(ctx, registry, nil)
	require.NoError(t, err)
	assert.Equal(t, registry.ID, stored.ID, "the id is the caller's")
	assert.Equal(t, "b_kb_da1b528", stored.Database)

	// The base's row in its own database: the same id, slug and data, and no database.
	_, err = s.StoreBundle(ctx, &store.Bundle{ID: registry.ID, Slug: "kb", Title: "Knowledge", OKFVersion: "0.3", Settings: json.RawMessage(`{}`)}, nil)
	require.ErrorIs(t, err, store.ErrExists, "a slug that stands is refused by the contract")
	assert.EqualError(t, err, "create bundle: slug kb is taken")

	if _, err := s.UpsertBundle(ctx, "kb", "Knowledge, again", "", "0.3", json.RawMessage(`{"embedding":{}}`)); err != nil {
		t.Fatal(err)
	}
	kept, err := s.GetBundle(ctx, "kb")
	require.NoError(t, err)
	assert.Equal(t, "b_kb_da1b528", kept.Database, "a refresh leaves the name")
	assert.Equal(t, "Knowledge, again", kept.Title)

	// A row that cannot be written takes the bundle with it, and none stands under another slug.
	_, err = s.StoreBundle(ctx, &store.Bundle{Slug: "refused", OKFVersion: "0.3"}, &store.AuditRow{Action: "bundle.create", Extra: map[string]any{"bad": make(chan int)}})
	require.Error(t, err)
	var stands int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM bundles WHERE slug IN ('kb', 'refused')`).Scan(&stands))
	assert.Equal(t, 1, stands)
}
