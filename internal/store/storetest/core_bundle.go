package storetest

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

//nolint:thelper // a case of the core, run as the body of its own subtest
func aBundleIsCreatedRefreshedAndReadBack(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()

	kb, err := r.UpsertBundle(ctx, "kb", "Knowledge", "what we know", "0.3", nil)
	require.NoError(t, err)
	assert.Len(t, kb.ID, 36, "a uuid, as every API hands out")
	assert.Equal(t, "0.3", kb.OKFVersion)
	assert.JSONEq(t, `{}`, string(kb.Settings), "no settings is an empty object")
	assert.False(t, kb.CreatedAt.IsZero(), "the server's clock")
	assert.Equal(t, kb.CreatedAt, kb.UpdatedAt, "one request, one clock reading")

	// A refresh keeps the id and the creation, and replaces the metadata.
	again, err := r.UpsertBundle(ctx, "kb", "Renamed", "desc", "0.4", []byte(`{"embed":"m"}`))
	require.NoError(t, err)
	assert.Equal(t, kb.ID, again.ID, "upsert keeps the id")
	assert.Equal(t, kb.CreatedAt, again.CreatedAt, "and the creation")
	assert.Equal(t, "Renamed", again.Title)
	assert.Equal(t, "0.4", again.OKFVersion)
	assert.JSONEq(t, `{"embed":"m"}`, string(again.Settings))
	assert.False(t, again.UpdatedAt.Before(again.CreatedAt))

	got, err := r.GetBundle(ctx, "kb")
	require.NoError(t, err)
	assert.Equal(t, *again, *got, "read back as stored")
	_, err = r.GetBundle(ctx, "nope")
	require.ErrorIs(t, err, store.ErrNotFound)
}

// A bundle created on one slug by several writers at once: one bundle, one uuid.
//
//nolint:thelper // a case of the core, run as the body of its own subtest
func severalWritersOfOneNewBundleMakeOneBundle(t *testing.T, newStore Factory) {
	r := newStore(t)
	type made struct {
		b   *store.Bundle
		err error
	}
	results := make(chan made, 4)
	start := make(chan struct{})
	for range 4 {
		go func() {
			<-start
			b, err := r.UpsertBundle(t.Context(), "kb", "Knowledge", "", "0.3", nil)
			results <- made{b, err}
		}()
	}
	close(start)
	ids := map[string]bool{}
	for range 4 {
		m := <-results
		require.NoError(t, m.err)
		require.NotNil(t, m.b)
		ids[m.b.ID] = true
	}
	assert.Len(t, ids, 1, "every writer answers the one bundle that stands")
	stored, err := r.GetBundle(t.Context(), "kb")
	require.NoError(t, err)
	assert.True(t, ids[stored.ID])
	assert.False(t, stored.CreatedAt.IsZero())
}

// A record changed by hand moves the title and the description alone — the id, the version and the settings
// stand —, and its row is written with it: a row that cannot be written takes the change back. An unknown slug
// is not found, and nothing is written.
//
//nolint:thelper // a case of the core, run as the body of its own subtest
func aRecordIsChangedAndItsRowIsWrittenWithIt(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	made, err := r.CreateBundle(ctx, "kb", "Knowledge", "what we know", "0.3", json.RawMessage(`{"a":1}`), nil)
	require.NoError(t, err)
	rows := func() int {
		all, err := r.RecentAudit(ctx, 100)
		require.NoError(t, err)
		return len(all)
	}
	before := rows()

	got, err := r.UpdateBundle(ctx, "kb", "Knowledge, wider", "what we know, and how", &store.AuditRow{Actor: "user:owner", Action: "bundle.update", Extra: map[string]any{"slug": "kb"}})
	require.NoError(t, err)
	assert.Equal(t, "Knowledge, wider", got.Title)
	assert.Equal(t, "what we know, and how", got.Description)
	assert.Equal(t, "0.3", got.OKFVersion, "the version stands")
	assert.JSONEq(t, `{"a":1}`, string(got.Settings), "the settings stand")
	assert.Equal(t, before+1, rows(), "the change writes its row")
	stored, err := r.GetBundle(ctx, "kb")
	require.NoError(t, err)
	assert.Equal(t, made.ID, stored.ID, "the id stands")
	assert.Equal(t, got.Title, stored.Title)
	assert.Equal(t, got.Description, stored.Description)
	assert.True(t, got.UpdatedAt.Equal(stored.UpdatedAt))

	_, err = r.UpdateBundle(ctx, "kb", "Never", "", &store.AuditRow{Actor: "user:owner", Action: "bundle.update", Extra: map[string]any{"bad": make(chan int)}})
	require.Error(t, err)
	stored, err = r.GetBundle(ctx, "kb")
	require.NoError(t, err)
	assert.Equal(t, "Knowledge, wider", stored.Title, "a refused row takes the change back with it")

	_, err = r.UpdateBundle(ctx, "nope", "x", "", nil)
	assert.ErrorIs(t, err, store.ErrNotFound)
}

// A bundle made as the rows that stood make one lives in the home database: its row names no database of its
// own, and the lookup and the listing read the same of it.
//
//nolint:thelper // a case of the core, run as the body of its own subtest
func aBundleMadeNamesNoDatabaseOfItsOwn(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b, err := r.CreateBundle(ctx, "home", "Home", "", "0.3", nil, nil)
	require.NoError(t, err)
	assert.Empty(t, b.Database)

	stored, err := r.GetBundle(ctx, "home")
	require.NoError(t, err)
	assert.Empty(t, stored.Database)
	list, err := r.ListBundles(ctx, "")
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Empty(t, list[0].Database)
}

// A deletion takes everything under the bundle; an unknown slug is not found, once and again.
//
//nolint:thelper // a case of the core, run as the body of its own subtest
func aDeletedBundleIsGoneWithWhatHungUnderIt(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b, err := r.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", nil)
	require.NoError(t, err)
	_, err = r.UpsertConceptIn(ctx, &store.Concept{
		BundleID: b.ID, Path: "a", Type: "Note", Status: "draft", Tags: []string{"kept-tag"}, Content: "x", ContentHash: "h",
	}, b, "tok", store.WriteOptions{Chunks: []store.ChunkInput{{Ord: 0, Text: "x"}}})
	require.NoError(t, err)
	require.NoError(t, r.DeleteBundle(ctx, "kb", &store.AuditRow{Actor: store.ScopeAdmin, Action: "bundle.delete", Extra: map[string]any{"slug": "kb"}}))
	_, err = r.GetBundle(ctx, "kb")
	require.ErrorIs(t, err, store.ErrNotFound)
	_, err = r.GetConceptOf(ctx, b, "a")
	require.ErrorIs(t, err, store.ErrNotFound, "and its concepts with it")
	list, err := r.ListConcepts(ctx, "kb", "", true)
	require.NoError(t, err)
	assert.Empty(t, list)
	require.ErrorIs(t, r.DeleteBundle(ctx, "kb", nil), store.ErrNotFound, "once")
}

// A slug that stands refuses a creation by the contract — ErrExists — and by a text that names the slug alone:
// through the one write of a bundle as given, and through a creation that carries its row. Nothing is written
// over the bundle that holds the slug.
//
//nolint:thelper // a case of the core, run as the body of its own subtest
func aTakenSlugIsRefusedByTheContract(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	first, err := r.StoreBundle(ctx, store.DraftBundle("kb", "Knowledge", "", "0.3", nil), nil)
	require.NoError(t, err)

	for _, tc := range []struct {
		name  string
		write func() (*store.Bundle, error)
	}{
		{"a bundle as it is given", func() (*store.Bundle, error) {
			return r.StoreBundle(ctx, store.DraftBundle("kb", "Again", "", "0.3", nil), nil)
		}},
		{"a creation that carries its row", func() (*store.Bundle, error) {
			return r.CreateBundle(ctx, "kb", "Again", "", "0.3", nil,
				&store.AuditRow{Actor: store.ScopeAdmin, Action: actionBundleCreate})
		}},
	} {
		t.Run("refused is "+tc.name, func(t *testing.T) {
			_, err := tc.write()
			require.ErrorIs(t, err, store.ErrExists)
			assert.EqualError(t, err, "create bundle: slug kb is taken")
		})
	}

	kept, err := r.GetBundle(ctx, "kb")
	require.NoError(t, err)
	assert.Equal(t, first.ID, kept.ID, "nothing was written over it")
	assert.Equal(t, "Knowledge", kept.Title)
}
