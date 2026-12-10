package storetest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// actionBundleCreate is the audit action of a bundle's creation.
const actionBundleCreate = "bundle.create"

// Core is the suite of the core: bundles, concepts, their versions and chunks, and the one write.
func Core(t *testing.T, newStore Factory) {
	t.Helper()

	t.Run("a bundle is created, refreshed and read back", func(t *testing.T) {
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
	})

	// A bundle created on one slug by several writers at once: one bundle, one uuid.
	t.Run("several writers of one new bundle make one bundle", func(t *testing.T) {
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
	})

	// A creation never updates: a taken slug is refused and nothing is written over it; a row that cannot be
	// written leaves nothing behind; no audit row is no row.
	t.Run("a bundle's creation is a creation only", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		b, err := r.CreateBundle(ctx, "kb", "Knowledge", "d", "0.3", nil,
			&store.AuditRow{Actor: store.ScopeAdmin, Action: actionBundleCreate, Extra: map[string]any{"slug": "kb"}})
		require.NoError(t, err)
		assert.Len(t, b.ID, 36)

		_, err = r.CreateBundle(ctx, "kb", "Again", "", "0.3", nil, &store.AuditRow{Actor: store.ScopeAdmin, Action: actionBundleCreate})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "is taken")
		stored, err := r.GetBundle(ctx, "kb")
		require.NoError(t, err)
		assert.Equal(t, "Knowledge", stored.Title, "nothing was written over it")

		_, err = r.CreateBundle(ctx, "fresh", "", "", "0.3", nil,
			&store.AuditRow{Actor: store.ScopeAdmin, Action: actionBundleCreate, Extra: map[string]any{"bad": make(chan int)}})
		require.Error(t, err)
		_, err = r.GetBundle(ctx, "fresh")
		require.ErrorIs(t, err, store.ErrNotFound, "nothing is left behind by a refused row")

		// Without an audit row there is no row: the import's way of a bare bundle.
		_, err = r.CreateBundle(ctx, "bare", "", "", "0.3", nil, nil)
		require.NoError(t, err)
	})

	// A concept is stored with what hangs under it, read back, and listed in the byte order of its path: the
	// upper case before the lower, as Go's strings order and a database's collation does not.
	t.Run("a concept is stored, read back and listed in path order", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		b := seedBundle(t, r, "kb")
		put := func(path, body string, tags ...string) store.UpsertConceptResult {
			res, err := r.UpsertConceptIn(ctx, &store.Concept{
				BundleID: b.ID, Path: path, Type: "Note", Title: path, Status: "draft", Tags: tags,
				Frontmatter: []byte("---\ntype: Note\n---\n"), Body: body, Content: "---\ntype: Note\n---\n" + body,
				ContentHash: path + ":" + body,
			}, b, "tok", store.WriteOptions{Chunks: []store.ChunkInput{{Ord: 0, Heading: "h", Text: body}}})
			require.NoError(t, err)
			return res
		}
		made := put("Zeta", "first", "b", "a")
		assert.True(t, made.Created)
		assert.True(t, made.Changed)
		assert.Equal(t, 1, made.Version)
		other := put("adam", "second")
		assert.NotEqual(t, made.ID, other.ID)

		got, err := r.GetConceptOf(ctx, b, "Zeta")
		require.NoError(t, err)
		assert.Equal(t, made.ID, got.ID)
		assert.Equal(t, "first", got.Body)
		assert.Equal(t, []string{"b", "a"}, got.Tags, "the tags as the file names them")
		assert.Equal(t, "tok", got.CreatedBy)
		bundles, err := r.ListBundles(ctx, "m")
		require.NoError(t, err)
		require.Len(t, bundles, 1)
		assert.Equal(t, int64(2), bundles[0].Concepts)
		assert.Equal(t, int64(2), bundles[0].Chunks)
		assert.Equal(t, int64(2), bundles[0].Pending, "a chunk with no vector waits for one")
		assert.Equal(t, int64(0), bundles[0].Indexed)
		byID, err := r.GetConcept(ctx, b.ID, "adam")
		require.NoError(t, err)
		assert.Equal(t, other.ID, byID.ID)
		_, err = r.GetConceptOf(ctx, b, "nope")
		require.ErrorIs(t, err, store.ErrNotFound)

		list, err := r.ListConcepts(ctx, "kb", "", false)
		require.NoError(t, err)
		require.Len(t, list, 2)
		assert.Equal(t, "Zeta", list[0].Path, "the byte order, not a collation's")
		assert.Equal(t, "adam", list[1].Path)
		page, err := r.ListConceptsPage(ctx, "kb", "", "Zeta", 1, false)
		require.NoError(t, err)
		require.Len(t, page, 1)
		assert.Equal(t, "adam", page[0].Path)
		files, err := r.ListConceptContents(ctx, "kb")
		require.NoError(t, err)
		require.Len(t, files, 2)
		assert.Equal(t, "---\ntype: Note\n---\nfirst", files[0].Content)

		// A rewrite makes a version; the same content again writes nothing.
		again := put("Zeta", "rewritten")
		assert.False(t, again.Created)
		assert.Equal(t, 2, again.Version)
		same := put("Zeta", "rewritten")
		assert.False(t, same.Changed, "an unchanged write is a no-op")
		assert.Equal(t, 2, same.Version)
		assert.Equal(t, made.ID, same.ID)
		got, err = r.GetConceptOf(ctx, b, "Zeta")
		require.NoError(t, err)
		assert.Equal(t, 2, got.Version)
		assert.Empty(t, got.Tags, "a rewrite names its tags anew, and this one named none")
	})

	// The guards of the one write: the expected version, a creation only, and a bundle nobody wrote into.
	t.Run("a write is refused by its guards, and writes nothing", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		b := seedBundle(t, r, "kb")
		c := &store.Concept{BundleID: b.ID, Path: "notes/a", Type: "Note", Status: "stable", Content: "a", ContentHash: "h1"}
		_, err := r.UpsertConceptIn(ctx, c, b, "tok", store.WriteOptions{ExpectedVersion: 1})
		require.ErrorIs(t, err, store.ErrVersionConflict, "a version expected of a concept that is not there")
		require.ErrorIs(t, err, store.ErrNotFound)
		made, err := r.UpsertConceptIn(ctx, c, b, "tok", store.WriteOptions{MustNotExist: true})
		require.NoError(t, err)
		assert.True(t, made.Created)
		_, err = r.UpsertConceptIn(ctx, c, b, "tok", store.WriteOptions{MustNotExist: true})
		require.ErrorIs(t, err, store.ErrVersionConflict, "a creation only, over a concept that stands")

		c.Content, c.ContentHash = "b", "h2"
		_, err = r.UpsertConceptIn(ctx, c, b, "tok", store.WriteOptions{ExpectedVersion: 7})
		require.ErrorIs(t, err, store.ErrVersionConflict, "another version than the stored one")
		res, err := r.UpsertConceptIn(ctx, c, b, "tok", store.WriteOptions{ExpectedVersion: 1})
		require.NoError(t, err)
		assert.Equal(t, 2, res.Version)

		// A bundle nobody wrote into is made by the first write that needs it.
		draft := &store.Bundle{Slug: "fresh", Title: "Fresh"}
		_, err = r.UpsertConceptIn(ctx, &store.Concept{BundleID: "none", Path: "p", Type: "Note", Status: "draft", Content: "c", ContentHash: "h"},
			draft, "tok", store.WriteOptions{})
		require.NoError(t, err)
		_, err = r.GetBundle(ctx, "fresh")
		require.NoError(t, err)
		_, err = r.UpsertConceptIn(ctx, &store.Concept{BundleID: "none", Path: "p", Type: "Note", Status: "draft", ContentHash: "h"},
			draft, "tok", store.WriteOptions{ExpectedVersion: 9})
		require.ErrorIs(t, err, store.ErrVersionConflict)
	})

	// A deletion takes everything under the bundle; an unknown slug is not found, once and again.
	t.Run("a deleted bundle is gone, with what hung under it", func(t *testing.T) {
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
	})
}
