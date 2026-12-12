package storetest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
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

	// A record changed by hand moves the title and the description alone — the id, the version and the settings
	// stand —, and its row is written with it: a row that cannot be written takes the change back. An unknown slug
	// is not found, and nothing is written.
	t.Run("a record is changed, and its row is written with it", func(t *testing.T) {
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
	})

	// A bundle made as the rows that stood make one lives in the home database: its row names no database of its
	// own, and the lookup and the listing read the same of it.
	t.Run("a bundle made names no database of its own", func(t *testing.T) {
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
		page, err := r.ListConceptsPage(ctx, "kb", "", "Zeta", nil, 1, false)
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

	// A tag named twice is stored as written: the concept answers the list as its file names it, twice.
	t.Run("a tag named twice comes back twice", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		b := seedBundle(t, r, "kb")
		_, err := r.UpsertConceptIn(ctx, &store.Concept{
			BundleID: b.ID, Path: "a", Type: "Note", Title: "a", Status: "draft", Tags: []string{"t", "t", "u", "t"},
			Content: "x", ContentHash: "h",
		}, b, "tok", store.WriteOptions{})
		require.NoError(t, err)
		got, err := r.GetConceptOf(ctx, b, "a")
		require.NoError(t, err)
		assert.Equal(t, []string{"t", "t", "u", "t"}, got.Tags, "the list as it was written")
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

	// The versions of a concept, newest first: each the write that made it — the content as written, by its own
	// actor. An unchanged write makes none.
	t.Run("the versions of a concept are the newest first", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		b := seedBundle(t, r, "kb")
		res, err := r.UpsertConcept(ctx, coreConcept(b.ID, "a", textOne), actorImport)
		require.NoError(t, err)
		_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, "a", textTwo), b, actorEditor, store.WriteOptions{ExpectedVersion: 1})
		require.NoError(t, err)
		_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, "a", textTwo), b, "retrying agent", store.WriteOptions{ExpectedVersion: 1})
		require.NoError(t, err)

		versions, err := r.ListVersions(ctx, res.ID)
		require.NoError(t, err)
		require.Len(t, versions, 2, "one per change: the retried write made none")
		two, one := coreConcept(b.ID, "a", textTwo), coreConcept(b.ID, "a", textOne)
		assert.Equal(t, []store.Version{
			{Version: 2, Content: two.Content, ContentHash: two.ContentHash, Actor: actorEditor, CreatedAt: versions[0].CreatedAt},
			{Version: 1, Content: one.Content, ContentHash: one.ContentHash, Actor: actorImport, CreatedAt: versions[1].CreatedAt},
		}, versions)
		assert.False(t, versions[1].CreatedAt.IsZero())
		assert.False(t, versions[0].CreatedAt.Before(versions[1].CreatedAt), "the newer version is not older")

		versions, err = r.ListVersions(ctx, goneID)
		require.NoError(t, err)
		assert.Empty(t, versions, "a concept that is not there has none")
	})

	// A page of a concept's versions: newest first, below a bound, with the size of what each wrote and not what
	// it wrote; and one version opened whole.
	t.Run("a page of the versions carries the size, and one opens whole", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		b := seedBundle(t, r, "kb")
		res, err := r.UpsertConcept(ctx, coreConcept(b.ID, "a", textOne), actorImport)
		require.NoError(t, err)
		_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, "a", textTwo), b, actorEditor, store.WriteOptions{ExpectedVersion: 1})
		require.NoError(t, err)
		_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, "a", textThree), b, "admin:owner", store.WriteOptions{ExpectedVersion: 2})
		require.NoError(t, err)

		all, err := r.ListVersionsPage(ctx, res.ID, 0, 0)
		require.NoError(t, err)
		require.Len(t, all, 3)
		three, two, one := coreConcept(b.ID, "a", textThree), coreConcept(b.ID, "a", textTwo), coreConcept(b.ID, "a", textOne)
		assert.Equal(t, []store.VersionSummary{
			{Version: 3, Actor: "admin:owner", CreatedAt: all[0].CreatedAt, Size: len(three.Content), ContentHash: three.ContentHash},
			{Version: 2, Actor: actorEditor, CreatedAt: all[1].CreatedAt, Size: len(two.Content), ContentHash: two.ContentHash},
			{Version: 1, Actor: actorImport, CreatedAt: all[2].CreatedAt, Size: len(one.Content), ContentHash: one.ContentHash},
		}, all)

		// A limit cuts the page; the bound is the lowest version shown.
		page, err := r.ListVersionsPage(ctx, res.ID, 0, 2)
		require.NoError(t, err)
		assert.Equal(t, []int{3, 2}, []int{page[0].Version, page[1].Version})
		page, err = r.ListVersionsPage(ctx, res.ID, 2, 2)
		require.NoError(t, err)
		assert.Equal(t, []int{1}, []int{page[0].Version})
		page, err = r.ListVersionsPage(ctx, res.ID, 1, 2)
		require.NoError(t, err)
		assert.Empty(t, page)

		v, err := r.GetVersion(ctx, res.ID, 2)
		require.NoError(t, err)
		assert.Equal(t, store.Version{Version: 2, Content: two.Content, ContentHash: two.ContentHash, Actor: actorEditor, CreatedAt: all[1].CreatedAt}, *v)
		_, err = r.GetVersion(ctx, res.ID, 9)
		require.ErrorIs(t, err, store.ErrNotFound, "a version the concept never had")

		none, err := r.ListVersionsPage(ctx, goneID, 0, 0)
		require.NoError(t, err)
		assert.Empty(t, none, "a concept that is not there has none")
		_, err = r.GetVersion(ctx, goneID, 1)
		assert.ErrorIs(t, err, store.ErrNotFound)
	})

	// The mark of an import on a version, and the base it gives the next import: the content of the newest version
	// an import wrote, and whether the newest version is one. A version no import wrote is never a base; a version
	// written by an older capsa carries no mark, and its actor says it.
	t.Run("the versions say what an import stored last", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		b := seedBundle(t, r, "imports")
		one, two, three := coreConcept(b.ID, "a", textOne), coreConcept(b.ID, "a", textTwo), coreConcept(b.ID, "b", textThree)
		imported, err := r.UpsertConceptIn(ctx, one, b, "eval", store.WriteOptions{Imported: true})
		require.NoError(t, err)
		_, err = r.UpsertConceptIn(ctx, two, b, actorEditor, store.WriteOptions{ExpectedVersion: 1}) // another door wrote since
		require.NoError(t, err)
		native, err := r.UpsertConceptIn(ctx, three, b, actorEditor, store.WriteOptions{}) // no import wrote it
		require.NoError(t, err)
		old, err := r.UpsertConcept(ctx, coreConcept(b.ID, "c", textOne), "cli") // the mark absent
		require.NoError(t, err)

		bases, err := r.ImportBases(ctx, []int64{imported.ID, native.ID, old.ID, goneID})
		require.NoError(t, err)
		assert.Equal(t, map[int64]store.ImportBase{
			imported.ID: {Versions: 2, ImportHash: one.ContentHash},
			native.ID:   {Versions: 1},
			old.ID:      {Versions: 1, NewestImported: true, ImportHash: one.ContentHash},
			goneID:      {},
		}, bases)

		_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, "a", textThree), b, "cli", store.WriteOptions{Imported: true})
		require.NoError(t, err)
		bases, err = r.ImportBases(ctx, []int64{imported.ID})
		require.NoError(t, err)
		assert.Equal(t, map[int64]store.ImportBase{imported.ID: {Versions: 3, NewestImported: true, ImportHash: three.ContentHash}}, bases,
			"the newest import's content is the base")

		empty, err := r.ImportBases(ctx, nil)
		require.NoError(t, err)
		assert.Empty(t, empty)
	})

	// The prune takes back only what an import gave. A concept another way wrote, and one an import wrote and
	// another way changed since, stay though nothing keeps their path; the count a prune's tenth is taken of is
	// what an import gave.
	t.Run("the prune takes back only what an import gave", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		b := seedBundle(t, r, "kb")
		_, err := r.UpsertConceptIn(ctx, coreConcept(b.ID, "given", "given"), b, "cli", store.WriteOptions{Imported: true})
		require.NoError(t, err)
		_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, "edited", "edited"), b, "cli", store.WriteOptions{Imported: true})
		require.NoError(t, err)
		_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, "edited", "edited in capsa"), b, "agent", store.WriteOptions{ExpectedVersion: 1})
		require.NoError(t, err)
		_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, "native", "native"), b, "seeder", store.WriteOptions{})
		require.NoError(t, err)

		missing, native, total, err := r.MissingConcepts(ctx, b.ID, nil)
		require.NoError(t, err)
		assert.Equal(t, []string{"given"}, missing)
		assert.ElementsMatch(t, []string{"edited", "native"}, native)
		assert.Equal(t, 1, total)

		// A path the directory names is not a candidate, and an unknown bundle has none.
		deleted, kept, err := r.DeleteConceptsNotIn(ctx, b.ID, []string{"given"}, nil)
		require.NoError(t, err)
		assert.Zero(t, deleted)
		assert.Zero(t, kept, "named, so not a candidate")
		deleted, kept, err = r.DeleteConceptsNotIn(ctx, "00000000-0000-0000-0000-000000000000", []string{"x"}, nil)
		require.NoError(t, err)
		assert.Zero(t, deleted)
		assert.Zero(t, kept)

		gone, held, err := r.DeleteConceptsNotIn(ctx, b.ID, nil, nil)
		require.NoError(t, err)
		assert.Equal(t, int64(1), gone)
		assert.Zero(t, held)
		_, err = r.GetConcept(ctx, b.ID, "given")
		assert.ErrorIs(t, err, store.ErrNotFound)
		for _, path := range []string{"edited", "native"} {
			_, err = r.GetConcept(ctx, b.ID, path)
			assert.NoError(t, err, path)
		}
	})

	// putChunks stores a concept of three chunks, each headed by the concept's path, and gives the middle one a
	// vector of the model m: the seed of the tests of the chunks.
	putChunks := func(t *testing.T, r store.Store) (*store.Bundle, store.UpsertConceptResult) {
		t.Helper()
		b := seedBundle(t, r, "kb")
		res, err := r.UpsertConceptIn(t.Context(), coreConcept(b.ID, "a", "three chunks"), b, actorEditor, store.WriteOptions{Chunks: []store.ChunkInput{
			{Ord: 0, Heading: "a", Text: "first"}, {Ord: 1, Heading: "a", Text: "second"}, {Ord: 2, Heading: "a", Text: "third"}}})
		require.NoError(t, err)
		n, err := r.SetChunkEmbeddings(t.Context(), res.ID, 1, "m", []int{1}, [][]float32{unitVector(1)})
		require.NoError(t, err)
		require.Equal(t, 1, n)
		return b, res
	}

	// The chunks of one concept: in ordinal order, after a bound, each with the size and the hash of its text and
	// the state of its vector — pending by the exact rule — and never the text nor the vector.
	t.Run("the chunks of one concept are listed with the state of their vectors", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		_, res := putChunks(t, r)

		chunks, err := r.ListChunksOf(ctx, res.ID, -1, 0, "m")
		require.NoError(t, err)
		assert.Equal(t, []store.ChunkSummary{
			{Ord: 0, Heading: "a", Size: 5, Hash: fingerprint("a", "first"), Pending: true},
			{Ord: 1, Heading: "a", Size: 6, Hash: fingerprint("a", "second"), EmbeddingModel: "m"},
			{Ord: 2, Heading: "a", Size: 5, Hash: fingerprint("a", "third"), Pending: true},
		}, chunks)

		// With no model named every vector is as good as any other's: only a missing one is pending.
		chunks, err = r.ListChunksOf(ctx, res.ID, -1, 0, "")
		require.NoError(t, err)
		assert.Equal(t, []bool{true, false, true}, []bool{chunks[0].Pending, chunks[1].Pending, chunks[2].Pending})

		// A bound and a limit cut the page; the pending rule holds inside it.
		chunks, err = r.ListChunksOf(ctx, res.ID, 0, 1, "m")
		require.NoError(t, err)
		assert.Equal(t, []int{1}, []int{chunks[0].Ord})
		assert.False(t, chunks[0].Pending)
		chunks, err = r.ListChunksOf(ctx, res.ID, 0, 0, "m")
		require.NoError(t, err)
		assert.Equal(t, []int{1, 2}, []int{chunks[0].Ord, chunks[1].Ord})

		chunks, err = r.ListChunksOf(ctx, goneID, -1, 0, "m")
		require.NoError(t, err)
		assert.Empty(t, chunks, "a concept that is not there has none")
	})

	// The chunks of one concept that are pending for a model, in ordinal order, each with its concept's path,
	// version and title: what a write of that concept embeds. Another model's vector is pending too, and the read
	// writes nothing.
	t.Run("the pending chunks of one concept are listed for its write", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		_, res := putChunks(t, r)

		pending, err := r.ListPendingChunksOf(ctx, res.ID, "m")
		require.NoError(t, err)
		require.Len(t, pending, 2)
		assert.Equal(t, []int{0, 2}, []int{pending[0].Ord, pending[1].Ord})
		assert.Equal(t, store.PendingChunk{ConceptID: res.ID, Ord: 0, Path: "a", Heading: "a", Text: "first", Version: 1, Title: "a"}, pending[0])

		pending, err = r.ListPendingChunksOf(ctx, res.ID, "other")
		require.NoError(t, err)
		assert.Len(t, pending, 3, "a vector another model made is pending for this one")
		pending, err = r.ListPendingChunksOf(ctx, res.ID, "")
		require.NoError(t, err)
		assert.Len(t, pending, 2, "with no model named only a missing one is")
		pending, err = r.ListPendingChunksOf(ctx, goneID, "m")
		require.NoError(t, err)
		assert.Empty(t, pending, "a concept that is not there has none")
	})

	// The sidecar's read: a page of a bundle's concepts with their chunks — the import's, with the model of each
	// vector and no vector; the export's, the vectors one identity made — and the files by their keys.
	t.Run("a page of concepts comes with its chunks, and the files by their keys", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		b, res := putChunks(t, r)
		other, err := r.UpsertConceptIn(ctx, coreConcept(b.ID, "b", "no chunks"), b, actorEditor, store.WriteOptions{})
		require.NoError(t, err)

		page, last, more, err := r.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb"})
		require.NoError(t, err)
		require.Len(t, page, 2)
		assert.Equal(t, res.ID, page[0].ID)
		assert.Equal(t, "a", page[0].Path)
		assert.Equal(t, 1, page[0].Version)
		assert.Equal(t, "a", page[0].Title)
		assert.Equal(t, coreConcept(b.ID, "a", "three chunks").ContentHash, page[0].Hash)
		assert.Nil(t, page[0].Rank)
		require.Len(t, page[0].Chunks, 3)
		assert.Equal(t, store.ChunkVector{Ord: 0, Heading: "a", Text: "first"}, page[0].Chunks[0], "no model made this one")
		assert.Equal(t, store.ChunkVector{Ord: 1, Heading: "a", Text: "second", Model: "m"}, page[0].Chunks[1])
		assert.Empty(t, page[1].Chunks, "a concept without chunks is in the page")
		assert.Equal(t, "b", last)
		assert.False(t, more)

		page, _, _, err = r.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb", Identity: "m"})
		require.NoError(t, err)
		require.Len(t, page, 2)
		assert.Equal(t, []store.ChunkVector{{Ord: 1, Heading: "a", Text: "second", Vector: unitVector(1)}}, page[0].Chunks,
			"the identity's chunks, without the name of a model")
		assert.Empty(t, page[1].Chunks)

		// A limit of one: the first concept, and more follow; the next page is the last.
		page, last, more, err = r.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb", Limit: 1})
		require.NoError(t, err)
		require.Len(t, page, 1)
		assert.Equal(t, "a", last)
		assert.True(t, more)
		page, last, more, err = r.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb", After: "a", Limit: 1})
		require.NoError(t, err)
		require.Len(t, page, 1)
		assert.Equal(t, "b", last)
		assert.False(t, more)

		// By keys: the concepts named, a key that is not there left out, and no more.
		page, _, more, err = r.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb", Keys: []string{"kb/b", "kb/a", "kb/none"}})
		require.NoError(t, err)
		require.Len(t, page, 2)
		assert.ElementsMatch(t, []int64{res.ID, other.ID}, []int64{page[0].ID, page[1].ID})
		assert.False(t, more)

		files, err := r.ConceptFilesByKeys(ctx, []string{"kb/b", "kb/a", "kb/none"})
		require.NoError(t, err)
		assert.Equal(t, []store.ConceptContent{
			{ID: res.ID, Path: "a", Content: coreConcept(b.ID, "a", "three chunks").Content},
			{ID: other.ID, Path: "b", Content: coreConcept(b.ID, "b", "no chunks").Content}}, files)
		files, err = r.ConceptFilesByKeys(ctx, nil)
		require.NoError(t, err)
		assert.Empty(t, files)
	})

	// The sidecar's write: a concept's vectors are stored under its version, on a chunk pending for the identity
	// alone — never over the identity's own — and nothing is stored for a concept that moved on. One unusable
	// vector, or a count that does not match, refuses the page before anything is written.
	t.Run("vectors are stored under the version of their concept", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		b, res := putChunks(t, r)
		moved, err := r.UpsertConceptIn(ctx, coreConcept(b.ID, "moved", "rewritten"), b, actorEditor, store.WriteOptions{
			Chunks: []store.ChunkInput{{Ord: 0, Heading: "moved", Text: "cut again"}}})
		require.NoError(t, err)
		_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, "moved", "rewritten again"), b, actorEditor, store.WriteOptions{
			ExpectedVersion: 1, Chunks: []store.ChunkInput{{Ord: 0, Heading: "moved", Text: "cut again"}}})
		require.NoError(t, err)

		_, err = r.StoreChunkVectors(ctx, "m", []store.ConceptVectorsIn{
			{ID: res.ID, Version: 1, Ords: []int{0}, Vectors: [][]float32{unitVector(0)}},
			{ID: moved.ID, Version: 2, Ords: []int{0}, Vectors: [][]float32{make([]float32, store.VectorDim)}}}, false)
		require.ErrorContains(t, err, "unusable vector")
		_, err = r.StoreChunkVectors(ctx, "m", []store.ConceptVectorsIn{
			{ID: res.ID, Version: 1, Ords: []int{0, 2}, Vectors: [][]float32{unitVector(0)}}}, false)
		require.ErrorContains(t, err, "2 ords for 1 vectors")
		_, err = r.StoreChunkVectors(ctx, "", []store.ConceptVectorsIn{{ID: res.ID}}, false)
		require.ErrorContains(t, err, "no identity")
		pending, err := r.ListPendingChunksOf(ctx, res.ID, "m")
		require.NoError(t, err)
		assert.Len(t, pending, 2, "nothing was written by a refused page")

		set, err := r.StoreChunkVectors(ctx, "m", []store.ConceptVectorsIn{
			{ID: res.ID, Version: 1, Ords: []int{0, 1, 2}, Vectors: [][]float32{unitVector(0), unitVector(2), unitVector(3)}},
			{ID: moved.ID, Version: 1, Ords: []int{0}, Vectors: [][]float32{unitVector(4)}}}, true)
		require.NoError(t, err)
		assert.Equal(t, 2, set, "two chunks of a — the one that is the identity's own is left alone — and none of the concept that moved on")
		page, _, _, err := r.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb", Identity: "m"})
		require.NoError(t, err)
		require.Len(t, page, 2)
		assert.Equal(t, []store.ChunkVector{
			{Ord: 0, Heading: "a", Text: "first", Vector: unitVector(0)},
			{Ord: 1, Heading: "a", Text: "second", Vector: unitVector(1)},
			{Ord: 2, Heading: "a", Text: "third", Vector: unitVector(3)}}, page[0].Chunks)
		assert.Empty(t, page[1].Chunks)
	})

	// The indexer's write: every vector is checked before anything is sent — a zero vector, a count that does not
	// match, a wrong width — and a refused call stores nothing. A vector lands on a pending chunk alone: never over
	// the model's own, and a late answer for a version that is not the concept's any more stores nothing.
	t.Run("the indexer's write stores a vector on a pending chunk alone", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		b := seedBundle(t, r, "kb")
		res := putChunked(t, r, b, "a", "first", "second", "third")

		_, err := r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{0, 1}, [][]float32{unitVector(1), make([]float32, store.VectorDim)})
		require.ErrorContains(t, err, "store embeddings: chunk 1 has an unusable vector")
		_, err = r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{0, 1}, [][]float32{unitVector(1)})
		require.ErrorContains(t, err, "store embeddings: 2 ords for 1 vectors")
		_, err = r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{0}, [][]float32{{1}})
		require.ErrorContains(t, err, "chunk 0 has an unusable vector")
		n, err := r.CountPendingChunks(ctx, "", "m")
		require.NoError(t, err)
		assert.Equal(t, 3, n, "nothing was stored")

		n, err = r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{0, 1}, [][]float32{unitVector(1), unitVector(2)})
		require.NoError(t, err)
		assert.Equal(t, 2, n)
		page, _, _, err := r.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb", Identity: "m"})
		require.NoError(t, err)
		require.Len(t, page, 1)
		assert.Equal(t, []store.ChunkVector{
			{Ord: 0, Heading: "a", Text: "first", Vector: unitVector(1)},
			{Ord: 1, Heading: "a", Text: "second", Vector: unitVector(2)}}, page[0].Chunks, "a vector lands as it was sent, at the stored width")
		page, _, _, err = r.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb"})
		require.NoError(t, err)
		assert.Equal(t, "m", page[0].Chunks[0].Model)
		assert.Equal(t, "m", page[0].Chunks[1].Model)
		assert.Equal(t, "", page[0].Chunks[2].Model, "a chunk nobody stored a vector for has none")

		// Never over the model's own vector; a late answer for a version that is not the concept's any more
		// stores nothing.
		n, err = r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{0, 1}, [][]float32{unitVector(3), unitVector(4)})
		require.NoError(t, err)
		assert.Equal(t, 0, n)
		n, err = r.SetChunkEmbeddings(ctx, res.ID, 7, "m", []int{2}, [][]float32{unitVector(5)})
		require.NoError(t, err)
		assert.Equal(t, 0, n)

		// What a write of the concept embeds at once: its pending chunks, in order, with the concept's id, path
		// and version.
		pending, err := r.ListPendingChunksOf(ctx, res.ID, "m")
		require.NoError(t, err)
		require.Len(t, pending, 1)
		assert.Equal(t, store.PendingChunk{ConceptID: res.ID, Ord: 2, Path: "a", Heading: "a", Text: "third", Version: 1, Title: "a"}, pending[0])
		n, err = r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{2}, [][]float32{unitVector(3)})
		require.NoError(t, err)
		assert.Equal(t, 1, n)
		pending, err = r.ListPendingChunksOf(ctx, res.ID, "m")
		require.NoError(t, err)
		assert.Empty(t, pending)
		pending, err = r.ListPendingChunksOf(ctx, goneID, "m")
		require.NoError(t, err)
		assert.Empty(t, pending, "a concept that is not there has none")
	})

	// The page of the pending chunks over the whole installation: the concepts in the order of their keys, each
	// chunk once in a walk, the concept behind each its own; a cursor whose concept is gone is the beginning.
	t.Run("the pending chunks are walked in the order of the keys", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb := seedBundle(t, r, "kb")
		other := seedBundle(t, r, "other")
		putChunked(t, r, kb, "a", "a-0", "a-1", "a-2")
		putChunked(t, r, other, "b", "b-0", "b-1")

		page, err := r.ListPendingChunks(ctx, 3, "m")
		require.NoError(t, err)
		require.Len(t, page, 3)

		all := make([]store.PendingChunk, 0, 2*4)
		seen := map[store.ChunkKey]bool{}
		key := store.ChunkKey{}
		for range 4 {
			page, err = r.ListPendingChunksAfter(ctx, 2, "m", key)
			require.NoError(t, err)
			for _, c := range page {
				assert.False(t, seen[store.ChunkKey{ConceptID: c.ConceptID, Ord: c.Ord}], "a chunk is listed once in a walk")
				seen[store.ChunkKey{ConceptID: c.ConceptID, Ord: c.Ord}] = true
				// The pairing: a listed chunk's concept is its own — the heading is the concept's path.
				assert.Equal(t, c.Path, c.Heading)
				assert.Equal(t, fmt.Sprintf("%s-%d", c.Path, c.Ord), c.Text)
				assert.Equal(t, 1, c.Version)
				key = store.ChunkKey{ConceptID: c.ConceptID, Ord: c.Ord}
				all = append(all, c)
			}
		}
		assert.Len(t, all, 5, "three chunks of a, two of b, across two bundles")
		// The order is the keys': kb/a's three chunks, then other/b's two.
		assert.Equal(t, []string{"a", "a", "a", "b", "b"}, pendingPaths(all))

		// A cursor whose concept is gone is the beginning of the page.
		page, err = r.ListPendingChunksAfter(ctx, 10, "m", store.ChunkKey{ConceptID: goneID, Ord: 1})
		require.NoError(t, err)
		assert.Len(t, page, 5)
	})

	// A model switch: the old vectors stay, are counted stale and pending by the exact rule — a status read writes
	// nothing — and are flagged by the page that adopts the model, the vector kept. The pass heals; the cursor
	// tells what was made again from what still waits.
	t.Run("a model switch flags the old vectors and keeps them", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb := seedBundle(t, r, "kb")
		other := seedBundle(t, r, "other")
		res := putChunked(t, r, kb, "a", "x", "y", "z")
		putChunked(t, r, other, "b", "w")
		n, err := r.SetChunkEmbeddings(ctx, res.ID, 1, modelOld, []int{0, 1, 2}, [][]float32{unitVector(1), unitVector(2), unitVector(3)})
		require.NoError(t, err)
		require.Equal(t, 3, n)

		// The exact rule, installation-wide and per bundle: a's three vectors are the new model's to make again;
		// b's chunk, with no vector, is pending for every model and stale for none.
		counts := func(bundleID, model string) (pending, stale int) {
			t.Helper()
			pending, err := r.CountPendingChunks(ctx, bundleID, model)
			require.NoError(t, err)
			stale, err = r.CountStaleEmbeddings(ctx, bundleID, model)
			require.NoError(t, err)
			return pending, stale
		}
		pending, stale := counts("", modelNew)
		assert.Equal(t, 4, pending, "pending for the new model")
		assert.Equal(t, 3, stale, "stale for the new model")
		pending, stale = counts(kb.ID, modelNew)
		assert.Equal(t, 3, pending)
		assert.Equal(t, 3, stale)
		pending, stale = counts(other.ID, modelNew)
		assert.Equal(t, 1, pending)
		assert.Equal(t, 0, stale)
		pending, stale = counts("", modelOld)
		assert.Equal(t, 1, pending, "for the model that made them")
		assert.Equal(t, 0, stale)
		// With no model named only a missing vector counts: b's chunk.
		pending, stale = counts("", "")
		assert.Equal(t, 1, pending)
		assert.Equal(t, 0, stale)

		list, err := r.ListPendingChunks(ctx, 10, modelNew)
		require.NoError(t, err)
		assert.Len(t, list, 4, "the whole corpus again, b's vectorless chunk among it")
		page, _, _, err := r.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb", Identity: modelOld})
		require.NoError(t, err)
		require.Len(t, page, 1)
		require.Len(t, page[0].Chunks, 3)
		assert.Equal(t, [][]float32{unitVector(1), unitVector(2), unitVector(3)},
			[][]float32{page[0].Chunks[0].Vector, page[0].Chunks[1].Vector, page[0].Chunks[2].Vector}, "a flagged chunk keeps its vector")
		pending, _ = counts(kb.ID, modelNew)
		assert.Equal(t, 3, pending, "flagged is still pending by the exact rule")

		// The pass heals.
		n, err = r.SetChunkEmbeddings(ctx, res.ID, 1, modelNew, []int{0, 1, 2}, [][]float32{unitVector(4), unitVector(5), unitVector(6)})
		require.NoError(t, err)
		assert.Equal(t, 3, n, "a flagged chunk is written over: made again by the configured model")
		// The cursor is a's first chunk: what stands after it in the page is b's vectorless chunk.
		list, err = r.ListPendingChunksAfter(ctx, 10, modelNew, store.ChunkKey{ConceptID: res.ID, Ord: 0})
		require.NoError(t, err)
		require.Len(t, list, 1)
		assert.Equal(t, "b", list[0].Path)
		left, err := r.ListPendingChunksOf(ctx, res.ID, modelNew)
		require.NoError(t, err)
		assert.Empty(t, left)
		_, stale = counts("", modelNew)
		assert.Equal(t, 0, stale)
	})

	// The bundles are listed with the counts of their chunks: a row a bundle, by slug. What is pending depends on
	// the model named and what is indexed is what is not; each row's pending is the count the bundle's status answers.
	t.Run("the bundles are listed with the counts of their chunks", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb := seedBundle(t, r, "kb")
		other := seedBundle(t, r, "other")
		seedBundle(t, r, "empty")
		for i, b := range []*store.Bundle{kb, kb, other} {
			res := putChunked(t, r, b, fmt.Sprintf("notes/%d", i), "no vector", "the model's own", "another model's")
			n, err := r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{1}, [][]float32{unitVector(0)})
			require.NoError(t, err)
			require.Equal(t, 1, n)
			n, err = r.SetChunkEmbeddings(ctx, res.ID, 1, "other", []int{2}, [][]float32{unitVector(1)})
			require.NoError(t, err)
			require.Equal(t, 1, n)
		}
		for _, tc := range []struct {
			model     string
			kb, other int64 // the chunks of each pending for the model
			indexed   []int64
		}{
			{"m", 4, 2, []int64{0, 2, 1}}, // no vector, or one another model made
			{"", 2, 1, []int64{0, 4, 2}},  // no model named: only a missing vector, and any vector is indexed
		} {
			list, err := r.ListBundles(ctx, tc.model)
			require.NoError(t, err)
			require.Len(t, list, 3)
			assert.Equal(t, []string{"empty", "kb", "other"}, bundleSlugs(list), "by slug")
			assert.Equal(t, []int64{0, 2, 1}, bundleCounts(list, func(b store.BundleWithCount) int64 { return b.Concepts }), tc.model)
			assert.Equal(t, []int64{0, tc.kb, tc.other}, bundleCounts(list, func(b store.BundleWithCount) int64 { return b.Pending }), tc.model)
			assert.Equal(t, []int64{0, 6, 3}, bundleCounts(list, func(b store.BundleWithCount) int64 { return b.Chunks }), tc.model)
			assert.Equal(t, tc.indexed, bundleCounts(list, func(b store.BundleWithCount) int64 { return b.Indexed }), tc.model)
			for i := range list {
				if list[i].Concepts == 0 {
					continue
				}
				n, err := r.CountPendingChunks(ctx, list[i].ID, tc.model)
				require.NoError(t, err)
				assert.Equal(t, list[i].Pending, int64(n), "%s, model %q: the listing's pending count is the one of the bundle's status", list[i].Slug, tc.model)
			}
		}
	})

	// A rewrite keeps what the page made of a chunk that waits for a vector: the vector of another model, the model
	// that made it, the flag and the place on the page. The pass then heals it under the rewrite's version.
	t.Run("a kept chunk keeps its place while pending", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb := seedBundle(t, r, "kb")
		res := putChunked(t, r, kb, "a", "x", "y")
		n, err := r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{0}, [][]float32{unitVector(1)})
		require.NoError(t, err)
		require.Equal(t, 1, n)
		n, err = r.SetChunkEmbeddings(ctx, res.ID, 1, pathOld, []int{1}, [][]float32{unitVector(2)})
		require.NoError(t, err)
		require.Equal(t, 1, n)
		// For the model m, y's vector is another model's: the page adopts it and flags it.
		page, err := r.ListPendingChunks(ctx, 10, "m")
		require.NoError(t, err)
		require.Len(t, page, 1, "y alone")
		assert.Equal(t, 1, page[0].Ord)

		// The same chunks under a changed body: both are kept, with what each was.
		rewritten, err := r.UpsertConceptIn(ctx, coreConcept(kb.ID, "a", "a, written again"), kb, actorEditor, store.WriteOptions{
			Chunks: []store.ChunkInput{{Ord: 0, Heading: "a", Text: "x"}, {Ord: 1, Heading: "a", Text: "y"}}})
		require.NoError(t, err)
		require.True(t, rewritten.Changed)
		require.Equal(t, 2, rewritten.Version)
		chunks, err := r.ListChunksOf(ctx, res.ID, -1, 0, "m")
		require.NoError(t, err)
		require.Len(t, chunks, 2, "the old chunks are replaced, not added to")
		assert.Equal(t, []bool{false, true}, []bool{chunks[0].Pending, chunks[1].Pending},
			"x keeps a vector of the model's; y keeps one to be made again")
		assert.Equal(t, []string{"m", pathOld}, []string{chunks[0].EmbeddingModel, chunks[1].EmbeddingModel})
		sidecar, _, _, err := r.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb", Identity: pathOld})
		require.NoError(t, err)
		require.Len(t, sidecar, 1)
		assert.Equal(t, []store.ChunkVector{{Ord: 1, Heading: "a", Text: "y", Vector: unitVector(2)}}, sidecar[0].Chunks,
			"y keeps the vector the other model made; x, of the model's own, is not the identity's")
		page, err = r.ListPendingChunks(ctx, 10, "m")
		require.NoError(t, err)
		require.Len(t, page, 1, "y again, after the rewrite")
		assert.Equal(t, store.ChunkKey{ConceptID: res.ID, Ord: 1}, store.ChunkKey{ConceptID: page[0].ConceptID, Ord: page[0].Ord})
		assert.Equal(t, 2, page[0].Version, "cut from the rewrite")

		// The pass heals it, under the rewrite's version.
		n, err = r.SetChunkEmbeddings(ctx, res.ID, 2, "m", []int{1}, [][]float32{unitVector(3)})
		require.NoError(t, err)
		require.Equal(t, 1, n)
		page, err = r.ListPendingChunks(ctx, 10, "m")
		require.NoError(t, err)
		assert.Empty(t, page)
	})

	// The listings, lifted from the store's earlier tests as they were.
	for _, lifted := range []struct {
		name string
		test func(*testing.T, Factory)
	}{
		{"a listing is a keyset on the key", listConceptsPageIsAKeysetOnTheKey},
		{"a listing shows the current knowledge in byte order", listConceptsShowCurrentKnowledgeInByteOrder},
		{"a listing reads past one page", listConceptsReadPastOnePage},
		{"a listing by type lists every status of a type", listConceptsByTypeListsEveryStatusOfAType},
		{"the whole files of a bundle are listed", listConceptContents},
		{"the write creates its bundle, and a refused one leaves none", theWriteCreatesItsBundle},
		{"an audit detail that does not marshal refuses the write", anAuditDetailThatDoesNotMarshalRefusesTheWrite},
		{"concurrent writes of one key", concurrentWritesOfOneKey},
		{"a write answers its conflicts", conceptWriteAnswersItsConflicts},
		{"the write takes one of its lanes", conceptWriteTakesOneOfItsLanes},
		{"an edit carries the stored vectors", anEditCarriesTheStoredVectors},
		{"a write carries a thousand chunks", aWriteCarriesAThousandChunks},
	} {
		t.Run(lifted.name, func(t *testing.T) { lifted.test(t, newStore) })
	}
}

// putChunked stores a concept with one chunk per text through the write, each chunk headed by the concept's path
// — so a test can tell whose a listed chunk is — and gives the write's answer.
func putChunked(t *testing.T, r store.Store, b *store.Bundle, path string, texts ...string) store.UpsertConceptResult {
	t.Helper()
	in := make([]store.ChunkInput, len(texts))
	for i, text := range texts {
		in[i] = store.ChunkInput{Ord: i, Heading: path, Text: text}
	}
	res, err := r.UpsertConceptIn(t.Context(), coreConcept(b.ID, path, path), b, actorEditor, store.WriteOptions{Chunks: in})
	require.NoError(t, err)
	return res
}

// bundleCounts is what pick reads of each row of a listing, and bundleSlugs their slugs, in the listing's order.
func bundleCounts(list []store.BundleWithCount, pick func(store.BundleWithCount) int64) []int64 {
	out := make([]int64, len(list))
	for i := range list {
		out[i] = pick(list[i])
	}
	return out
}

func bundleSlugs(list []store.BundleWithCount) []string {
	out := make([]string, len(list))
	for i := range list {
		out[i] = list[i].Slug
	}
	return out
}

// pendingPaths is the path of the concept behind each chunk of a page, in the page's order.
func pendingPaths(list []store.PendingChunk) []string {
	out := make([]string, len(list))
	for i := range list {
		out[i] = list[i].Path
	}
	return out
}

// unitVector is a vector of the stored width: 1 at i, 0 elsewhere.
func unitVector(i int) []float32 {
	v := make([]float32, store.VectorDim)
	v[i] = 1
	return v
}

// fingerprint is what a listing shows of a chunk instead of its text: the heading and the text hashed together.
func fingerprint(heading, text string) string {
	sum := sha256.Sum256([]byte(heading + "\x00" + text))
	return hex.EncodeToString(sum[:])
}

// The literals of the core's tests: the actors of a write, the bodies of a concept, and the id of a concept that
// was never stored.
const (
	actorEditor = "editor"
	actorAgent  = "agent"

	typeOne  = "one"
	extraBad = "bad"

	textOne   = "one"
	textTwo   = "two"
	textThree = "three"

	modelNew = "new"
	modelOld = "the-old-model"
)

// coreConcept is a stored concept as the service builds one: any text that changes when the content does stands
// in for the service's hash.
func coreConcept(bundleID, path, body string) *store.Concept {
	sum := sha256.Sum256([]byte(body))
	return &store.Concept{BundleID: bundleID, Path: path, Type: "Playbook", Title: path, Tags: []string{"ops"},
		Status: "stable", TrustTier: "unverified", Frontmatter: []byte(`{"type":"Playbook"}`), Body: body,
		Content: "---\ntype: Playbook\n---\n" + body, ContentHash: hex.EncodeToString(sum[:])}
}
