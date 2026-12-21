package storetest

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// Assets is the suite of the asset's row: beside its concept in the concept's own request, set anew by a
// changed write and kept by one that changes nothing, refused whole with its concept, gone with the concept
// for good — and a page of the assets that wait. A test seeds through the writes alone and asserts through
// the reads: GetAsset and AssetsWaiting.
func Assets(t *testing.T, newStore Factory) {
	t.Helper()

	t.Run("the row rides the concept's write", func(t *testing.T) { theAssetRowRidesTheConceptsWrite(t, newStore) })
	t.Run("a changed write sets the row anew and an unchanged one keeps it", func(t *testing.T) {
		aChangedWriteSetsTheAssetRowAnew(t, newStore)
	})
	t.Run("an asset on a concept of another type, or ill-formed, refuses the write whole", func(t *testing.T) {
		anIllFormedAssetRefusesTheWriteWhole(t, newStore)
	})
	t.Run("the row goes with the concept for good and stays through the trash", func(t *testing.T) {
		theAssetRowGoesWithTheConceptForGood(t, newStore)
	})
	t.Run("the waiting are a page by their next attempt", func(t *testing.T) { theWaitingAssetsAreAPage(t, newStore) })
	t.Run("the assets are counted unread and unembedded", func(t *testing.T) { theAssetsAreCountedUnreadAndUnembedded(t, newStore) })
	t.Run("a base's assets are a page by the newest row", func(t *testing.T) { theAssetsOfABaseAreAPageByTheNewestRow(t, newStore) })
}

// theAssetsAreCountedUnreadAndUnembedded: one asset at read with no chunk — a format no reader took — is
// counted unread, and one whose chunk is a picture's, of an empty text, unembedded; a text with its chunks
// is in neither, and a concept in the trash in neither.
//
//nolint:thelper // a case of the suite, run as the body of its own subtest
func theAssetsAreCountedUnreadAndUnembedded(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	res, err := r.UpsertConceptIn(ctx, assetConcept(b.ID, "files/none", ""), b, "tok",
		store.WriteOptions{Asset: upload("files/none", assetSum(1), 1, store.AssetRead)})
	require.NoError(t, err)
	_, err = r.UpsertConceptIn(ctx, assetConcept(b.ID, "shots/one", ""), b, "tok",
		store.WriteOptions{Chunks: []store.ChunkInput{{Text: ""}}, Asset: upload("shots/one", assetSum(2), 1, store.AssetRead)})
	require.NoError(t, err)
	_, err = r.UpsertConceptIn(ctx, assetConcept(b.ID, "notes/text", "a text"), b, "tok",
		store.WriteOptions{Chunks: []store.ChunkInput{{Text: "a text"}}, Asset: upload("notes/text", assetSum(3), 1, store.AssetRead)})
	require.NoError(t, err)

	unread, err := r.CountAssetsUnread(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(1), unread, "the format no reader took alone")
	images, err := r.CountImagesUnembedded(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(1), images, "the picture alone")

	// A concept in the trash is in neither count.
	_, err = r.TrashConcept(ctx, b.ID, "files/none", store.WriteOptions{ExpectedVersion: res.Version},
		store.AuditRow{Actor: "admin:ada", Action: store.ActionConceptDelete})
	require.NoError(t, err)
	unread, err = r.CountAssetsUnread(ctx)
	require.NoError(t, err)
	assert.Zero(t, unread, "the one at read with no chunk is in the trash")
}

// assetConcept is a concept of the type Asset under a path, its body the given one.
func assetConcept(bundleID, path, body string) *store.Concept {
	c := coreConcept(bundleID, path, body)
	c.Type, c.Frontmatter = okf.AssetType, []byte(`{"type":"Asset"}`)
	c.Content = "---\ntype: Asset\n---\n" + body
	return c
}

// upload is the row an upload carries: the kind upload, no connection, the hash of the bytes.
func upload(path, sum string, size int64, state string) *store.AssetInput {
	return &store.AssetInput{Kind: store.AssetUpload, ExternalID: path, Name: path, Path: path, MediaType: "text/plain",
		Size: size, SHA256: sum, State: state}
}

var assetSum = func(i int) string { return fmt.Sprintf("%064x", i) }

//nolint:thelper // a case of the suite, run as the body of its own subtest
func theAssetRowRidesTheConceptsWrite(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	in := upload("shots/one", assetSum(1), 12, store.AssetRead)
	o := store.WriteOptions{Asset: in, Audit: &store.AuditRow{Actor: "tok", Action: store.ActionFilePut}}

	res, err := r.UpsertConceptIn(ctx, assetConcept(b.ID, "shots/one", "the text"), b, "tok", o)
	require.NoError(t, err)
	assert.True(t, res.Created)

	a, err := r.GetAsset(ctx, b, "shots/one")
	require.NoError(t, err)
	assert.Equal(t, res.ID, a.ConceptID, "the row hangs under the concept the write made")
	assert.Equal(t, store.AssetUpload, a.Kind)
	assert.Equal(t, "shots/one", a.Path)
	assert.Equal(t, assetSum(1), a.SHA256)
	assert.Equal(t, int64(12), a.Size)
	assert.Equal(t, store.AssetRead, a.State)
	assert.Equal(t, "text/plain", a.MediaType)
	assert.Nil(t, a.ConnectionID, "an upload has no connection")
	assert.Equal(t, "", a.SourceHash, "an upload gives no hash of the source's")
	assert.NotNil(t, a.FetchedAt, "the bytes of an upload are stored before the row is")
	assert.Nil(t, a.ReadAt, "the worker stamps the read")
	assert.Nil(t, a.NextAttemptAt, "a row that waits for nobody has no next attempt")

	// The concept itself reads as any concept's, with its chunks.
	c, err := r.GetConceptOf(ctx, b, "shots/one")
	require.NoError(t, err)
	assert.Equal(t, okf.AssetType, c.Type)
}

//nolint:thelper // a case of the suite, run as the body of its own subtest
func aChangedWriteSetsTheAssetRowAnew(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	_, err := r.UpsertConceptIn(ctx, assetConcept(b.ID, "notes/two", "first"), b, "tok",
		store.WriteOptions{Asset: upload("notes/two", assetSum(1), 5, store.AssetRead)})
	require.NoError(t, err)

	// The same concept again, under the version read: nothing is written, and the row stands as it was —
	// the worker's state among it.
	res, err := r.UpsertConceptIn(ctx, assetConcept(b.ID, "notes/two", "first"), b, "tok",
		store.WriteOptions{ExpectedVersion: 1, Asset: upload("notes/two", assetSum(1), 5, store.AssetEmbedded)})
	require.NoError(t, err)
	assert.False(t, res.Changed)
	a, err := r.GetAsset(ctx, b, "notes/two")
	require.NoError(t, err)
	assert.Equal(t, store.AssetRead, a.State, "an unchanged write writes no row of the asset")

	// Another file under the same path: the concept takes a version and the row its new facts.
	c := assetConcept(b.ID, "notes/two", "second")
	res, err = r.UpsertConceptIn(ctx, c, b, "tok", store.WriteOptions{Asset: upload("notes/two", assetSum(2), 6, store.AssetRead)})
	require.NoError(t, err)
	assert.True(t, res.Changed)
	a, err = r.GetAsset(ctx, b, "notes/two")
	require.NoError(t, err)
	assert.Equal(t, res.ID, a.ConceptID)
	assert.Equal(t, assetSum(2), a.SHA256)
	assert.Equal(t, int64(6), a.Size)

	// A write of the path without an asset — an edit of the text — leaves the row.
	c = assetConcept(b.ID, "notes/two", "third")
	_, err = r.UpsertConceptIn(ctx, c, b, "tok", store.WriteOptions{})
	require.NoError(t, err)
	a, err = r.GetAsset(ctx, b, "notes/two")
	require.NoError(t, err)
	assert.Equal(t, assetSum(2), a.SHA256, "the row is the write's that carries it, and no other's")
}

//nolint:thelper // a case of the suite, run as the body of its own subtest
func anIllFormedAssetRefusesTheWriteWhole(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	audit := store.AuditRow{Actor: "tok", Action: store.ActionFilePut}

	cases := map[string]struct {
		c   *store.Concept
		in  *store.AssetInput
		msg string
	}{
		"a concept of another type": {
			c:   coreConcept(b.ID, "notes/x", "body"),
			in:  upload("notes/x", assetSum(1), 1, store.AssetRead),
			msg: "is of the type Playbook, not Asset",
		},
		"a hash that is not one": {
			c:   assetConcept(b.ID, "notes/x", "body"),
			in:  upload("notes/x", "abc", 1, store.AssetRead),
			msg: "not well-formed",
		},
		"an upload without its hash": {
			c:   assetConcept(b.ID, "notes/x", "body"),
			in:  upload("notes/x", "", 1, store.AssetRead),
			msg: "not well-formed",
		},
		"a state not of the five": {
			c:   assetConcept(b.ID, "notes/x", "body"),
			in:  upload("notes/x", assetSum(1), 1, "stored"),
			msg: "not well-formed",
		},
		"a kind not of the two": {
			c:   assetConcept(b.ID, "notes/x", "body"),
			in:  upload("notes/x", assetSum(1), 1, store.AssetRead),
			msg: "not well-formed",
		},
		"a media type not written as one is": {
			c:   assetConcept(b.ID, "notes/x", "body"),
			in:  upload("notes/x", assetSum(1), 1, store.AssetRead),
			msg: "not well-formed",
		},
	}
	cases["a kind not of the two"].in.Kind = "link"
	cases["a media type not written as one is"].in.MediaType = "text"

	for name, k := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := r.UpsertConceptIn(ctx, k.c, b, "tok", store.WriteOptions{Asset: k.in, Audit: &audit})
			require.ErrorIs(t, err, store.ErrInvalidAsset)
			assert.Contains(t, err.Error(), k.msg)
			_, err = r.GetConceptOf(ctx, b, "notes/x")
			assert.ErrorIs(t, err, store.ErrNotFound, "the concept is not written without its row")
			_, err = r.GetAsset(ctx, b, "notes/x")
			assert.ErrorIs(t, err, store.ErrNotFound)
		})
	}

	// A list: one refused item stores none.
	good := assetConcept(b.ID, "notes/good", "body")
	bad := assetConcept(b.ID, "notes/bad", "body")
	badIn := upload("notes/bad", "no", 1, store.AssetRead)
	_, refused, err := r.UpsertConceptsIn(ctx, []store.ConceptWrite{
		{Concept: good, Options: store.WriteOptions{Asset: upload("notes/good", assetSum(7), 1, store.AssetRead)}},
		{Concept: bad, Options: store.WriteOptions{Asset: badIn}},
	}, b, "tok")
	require.ErrorIs(t, err, store.ErrInvalidAsset)
	assert.Equal(t, 1, refused)
	_, err = r.GetConceptOf(ctx, b, "notes/good")
	assert.ErrorIs(t, err, store.ErrNotFound, "the list lands whole or not at all")
}

//nolint:thelper // a case of the suite, run as the body of its own subtest
func theAssetRowGoesWithTheConceptForGood(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	res, err := r.UpsertConceptIn(ctx, assetConcept(b.ID, "shots/gone", "the text"), b, "tok",
		store.WriteOptions{Asset: upload("shots/gone", assetSum(1), 1, store.AssetRead)})
	require.NoError(t, err)
	audit := store.AuditRow{Actor: "admin:ada", Action: store.ActionConceptDelete}

	// The trash takes nothing of the row: hidden with the concept, and back with it.
	_, err = r.TrashConcept(ctx, b.ID, "shots/gone", store.WriteOptions{ExpectedVersion: res.Version}, audit)
	require.NoError(t, err)
	_, err = r.GetAsset(ctx, b, "shots/gone")
	assert.ErrorIs(t, err, store.ErrNotFound, "a concept in the trash answers as an unknown one")
	_, err = r.UpsertConceptIn(ctx, assetConcept(b.ID, "shots/gone", "the text"), b, "tok", store.WriteOptions{})
	require.NoError(t, err)
	a, err := r.GetAsset(ctx, b, "shots/gone")
	require.NoError(t, err)
	assert.Equal(t, res.ID, a.ConceptID, "the row stayed through the trash")

	// Purged for good, the row goes with the concept: the next creation under the path makes its own —
	// one row for one concept, and the old one does not refuse it.
	_, err = r.TrashConcept(ctx, b.ID, "shots/gone", store.WriteOptions{ExpectedVersion: res.Version + 1}, audit)
	require.NoError(t, err)
	gone, _, more, err := r.PurgeTrash(ctx, time.Now().Add(time.Hour), 10, store.AuditRow{Actor: "worker", Action: store.ActionConceptPurge})
	require.NoError(t, err)
	require.Equal(t, int64(1), gone)
	require.False(t, more)
	res, err = r.UpsertConceptIn(ctx, assetConcept(b.ID, "shots/gone", "the text"), b, "tok",
		store.WriteOptions{Asset: upload("shots/gone", assetSum(2), 2, store.AssetRead)})
	require.NoError(t, err, "the create lane inserts its row under the concept made anew")
	assert.True(t, res.Created)
	a, err = r.GetAsset(ctx, b, "shots/gone")
	require.NoError(t, err)
	assert.Equal(t, assetSum(2), a.SHA256)
	assert.Equal(t, res.ID, a.ConceptID)
}

//nolint:thelper // a case of the suite, run as the body of its own subtest
func theWaitingAssetsAreAPage(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	states := []string{store.AssetPending, store.AssetEmbedded, store.AssetFailed, store.AssetRead, store.AssetGone}
	for i, state := range states {
		p := fmt.Sprintf("files/%d", i)
		_, err := r.UpsertConceptIn(ctx, assetConcept(b.ID, p, "the text"), b, "tok",
			store.WriteOptions{Asset: upload(p, assetSum(i+1), 1, state)})
		require.NoError(t, err)
	}

	// A read waits for nobody: the row has no next attempt, and a failure has one.
	a, err := r.GetAsset(ctx, b, "files/1")
	require.NoError(t, err)
	assert.Nil(t, a.NextAttemptAt)
	a, err = r.GetAsset(ctx, b, "files/2")
	require.NoError(t, err)
	require.NotNil(t, a.NextAttemptAt)

	page, err := r.AssetsWaiting(ctx, nil, 1)
	require.NoError(t, err)
	require.Len(t, page, 1, "the bound holds")
	first := page[0]
	assert.Equal(t, store.AssetPending, first.State, "the earliest next attempt is the first row: the write of the first row")
	assert.Equal(t, "files/0", first.Path)

	require.NotNil(t, first.NextAttemptAt)
	rest, err := r.AssetsWaiting(ctx, &store.AssetCursor{NextAttemptAt: *first.NextAttemptAt, ID: first.ID}, 10)
	require.NoError(t, err)
	for i := range rest {
		assert.NotEqual(t, first.ID, rest[i].ID, "a page never answers the cursor's row")
		assert.Contains(t, []string{store.AssetPending, store.AssetFailed}, rest[i].State, "only the states that wait are in a page")
	}
	none, err := r.AssetsWaiting(ctx, &store.AssetCursor{NextAttemptAt: time.Now().Add(time.Hour), ID: 1 << 40}, 10)
	require.NoError(t, err)
	assert.Empty(t, none)
}

// theAssetsOfABaseAreAPageByTheNewestRow: the listing answers the rows of one base alone, the newest by its id
// first, each beside its concept's path; the cursor's row is never answered again and the last page carries no
// cursor; a state and a connection narrow the page; a concept in the trash keeps its row out of it.
//
//nolint:thelper // a case of the suite, run as the body of its own subtest
func theAssetsOfABaseAreAPageByTheNewestRow(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	other := seedBundle(t, r, "other")
	// A connection's row is the one the assets' foreign key names.
	made, err := r.CreateConnection(ctx, aConnection(b.ID, time.Now().Add(time.Hour)), connectionSecret,
		store.AuditRow{Actor: "admin:ada", Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	put := func(bundle *store.Bundle, path string, sum int, state string, conn int64) int {
		in := upload(path, assetSum(sum), int64(sum), state)
		if conn != 0 {
			in.Kind, in.ConnectionID = store.AssetConnection, conn
		}
		res, err := r.UpsertConceptIn(ctx, assetConcept(bundle.ID, path, "the text"), bundle, "tok", store.WriteOptions{Asset: in})
		require.NoError(t, err)
		return res.Version
	}
	put(b, "files/a", 1, store.AssetRead, 0)
	put(b, "files/b", 2, store.AssetPending, made.ID)
	put(b, "files/c", 3, store.AssetEmbedded, made.ID)
	failedVersion := put(b, "files/d", 4, store.AssetFailed, 0)
	put(other, "files/e", 5, store.AssetRead, 0)

	page, err := r.ListAssets(ctx, b, store.AssetListQuery{}, nil, 2)
	require.NoError(t, err)
	require.Len(t, page.Assets, 2)
	assert.Equal(t, "files/d", page.Assets[0].Path, "the newest row is the first")
	assert.Equal(t, "files/d", page.Assets[0].ConceptPath, "a row stands beside its concept's path")
	assert.Equal(t, "files/c", page.Assets[1].Path)
	assert.True(t, page.Next.ID > 0, "a row stands after the page")

	last, err := r.ListAssets(ctx, b, store.AssetListQuery{}, &page.Next, 2)
	require.NoError(t, err)
	require.Len(t, last.Assets, 2)
	assert.Equal(t, "files/b", last.Assets[0].Path)
	assert.Equal(t, "files/a", last.Assets[1].Path)
	assert.Zero(t, last.Next.ID, "the last page carries no cursor")

	narrowed, err := r.ListAssets(ctx, b, store.AssetListQuery{ConnectionID: made.ID}, nil, 0)
	require.NoError(t, err)
	require.Len(t, narrowed.Assets, 2)
	assert.Equal(t, "files/c", narrowed.Assets[0].Path)
	assert.Equal(t, "files/b", narrowed.Assets[1].Path)
	assert.Equal(t, "files/c", narrowed.Assets[0].ConceptPath)
	states, err := r.ListAssets(ctx, b, store.AssetListQuery{State: store.AssetFailed}, nil, 0)
	require.NoError(t, err)
	require.Len(t, states.Assets, 1)
	assert.Equal(t, "files/d", states.Assets[0].Path)

	// A concept in the trash keeps its row out of the listing.
	_, err = r.TrashConcept(ctx, b.ID, "files/d", store.WriteOptions{ExpectedVersion: failedVersion},
		store.AuditRow{Actor: "admin:ada", Action: store.ActionConceptDelete})
	require.NoError(t, err)
	none, err := r.ListAssets(ctx, b, store.AssetListQuery{State: store.AssetFailed}, nil, 0)
	require.NoError(t, err)
	assert.Empty(t, none.Assets, "the row of a concept in the trash is not listed")

	// A connection of another base names no row of this one — the bundle's predicate stands on the connection's
	// filter as on every read.
	foreign, err := r.CreateConnection(ctx, aConnection(other.ID, time.Now().Add(time.Hour)), connectionSecret,
		store.AuditRow{Actor: "admin:ada", Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	foreignPage, err := r.ListAssets(ctx, b, store.AssetListQuery{ConnectionID: foreign.ID}, nil, 0)
	require.NoError(t, err)
	assert.Empty(t, foreignPage.Assets, "a connection of another base")
	assert.Zero(t, foreignPage.Next.ID)

	// A limit outside the bound is the page's own: over it is cut to the bound, none or a negative one is the
	// default page.
	for i := range store.AssetPageLimit {
		put(other, fmt.Sprintf("files/f%03d", i), 10+i, store.AssetRead, 0)
	}
	whole, err := r.ListAssets(ctx, other, store.AssetListQuery{}, nil, store.AssetPageLimit*5)
	require.NoError(t, err)
	assert.Len(t, whole.Assets, store.AssetPageLimit, "a limit over the bound is cut to it")
	assert.True(t, whole.Next.ID > 0, "a row stands after the cut page")
	for _, limit := range []int{0, -5} {
		page, err := r.ListAssets(ctx, other, store.AssetListQuery{}, nil, limit)
		require.NoError(t, err)
		assert.Len(t, page.Assets, store.AssetPageLimit, "limit %d is the default page", limit)
		assert.True(t, page.Next.ID > 0)
	}
}
