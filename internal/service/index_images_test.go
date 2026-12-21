package service

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
)

// uploadPicture stores the fixture's picture in the bundle of the fixture's service, its file store a directory of
// the test's own, and answers the concept's path.
func uploadPicture(t *testing.T, svc *Service, slug string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("..", "filetext", "testdata", "blue-4x2.jpg"))
	require.NoError(t, err)
	tok := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	a, err := svc.PutAsset(t.Context(), tok, slug, "blue-4x2.jpg", "", "image/jpeg", int64(len(content)), bytes.NewReader(content))
	require.NoError(t, err)
	return a.Path
}

func assetState(t *testing.T, svc *Service, path string) *store.Asset {
	t.Helper()
	tok := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	a, err := svc.GetAsset(t.Context(), tok, "kb", path)
	require.NoError(t, err)
	return a
}

// A picture uploaded stands with its chunk pending, waiting; the pass of a model that takes pictures reads the bytes
// from the file store and embeds the chunk — the vector the model's, as a text's is — and the asset stands at
// embedded with no reason. The text's page never sent the empty text.
func TestAPictureIsEmbeddedByThePassOfAModelThatTakesPictures(t *testing.T) {
	svc, repo := newService(t, embedtest.NewFakeImage(store.VectorDim))
	svc.SetFileDir(t.TempDir())
	ctx := t.Context()
	_, err := svc.CreateBundle(ctx, "test", "kb", "Knowledge", "")
	require.NoError(t, err)
	path := uploadPicture(t, svc, "kb")

	a := assetState(t, svc, path)
	assert.Equal(t, store.AssetRead, a.State, "the upload leaves the picture to the pass")
	st, err := svc.Stats(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(1), st.ImagesUnembedded)
	assert.Equal(t, map[string]int64{"waiting": 1}, st.ImagesUnembeddedBy, "not judged yet")

	pass, err := svc.IndexPass(ctx, 8)
	require.NoError(t, err)
	assert.Equal(t, 1, pass.Images, "the picture stored")
	assert.Zero(t, pass.Embedded, "the empty text was sent to no text's path")
	assert.Zero(t, pass.Failed)
	a = assetState(t, svc, path)
	assert.Equal(t, store.AssetEmbedded, a.State)
	assert.Empty(t, a.Unembedded)
	require.NotNil(t, a.EmbeddedAt)
	n, err := repo.CountImagesUnembedded(ctx)
	require.NoError(t, err)
	assert.Zero(t, n, "the chunk has its vector")
	pending, err := svc.PendingChunks(ctx)
	require.NoError(t, err)
	assert.Zero(t, pending)

	// The pass again: nothing is listed, nothing is written.
	again, err := svc.IndexPass(ctx, 8)
	require.NoError(t, err)
	assert.Zero(t, again.Images+again.ImagesUnembedded)
}

// Under a model that takes no pictures the pass embeds nothing: the asset stands at embedded with the reason
// no_capability — nothing waits for the pass on its behalf — and the counter names the reason; a second pass writes
// nothing. A model switched to one that takes pictures, as `capsa index` runs after a switch, lists it again by the
// rule of the chunks and embeds it. A picture over the file bound stands with its own reason, and no byte is read.
func TestAPictureStandsWithoutAVectorUnderAModelThatTakesNone(t *testing.T) {
	svc, repo := newService(t, embedtest.NewFake(store.VectorDim))
	svc.SetFileDir(t.TempDir())
	ctx := t.Context()
	_, err := svc.CreateBundle(ctx, "test", "kb", "Knowledge", "")
	require.NoError(t, err)
	path := uploadPicture(t, svc, "kb")

	pass, err := svc.IndexPass(ctx, 8)
	require.NoError(t, err)
	assert.Equal(t, 1, pass.ImagesUnembedded, "judged in one statement")
	assert.Zero(t, pass.Images)
	a := assetState(t, svc, path)
	assert.Equal(t, store.AssetEmbedded, a.State)
	assert.Equal(t, store.AssetUnembeddedNoCapability, a.Unembedded)
	assert.Nil(t, a.EmbeddedAt, "no vector was made")
	st, err := svc.Stats(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(1), st.ImagesUnembedded)
	assert.Equal(t, map[string]int64{store.AssetUnembeddedNoCapability: 1}, st.ImagesUnembeddedBy)
	again, err := svc.IndexPass(ctx, 8)
	require.NoError(t, err)
	assert.Zero(t, again.ImagesUnembedded, "judged so before: the tick writes nothing")

	// The switch: a model that takes pictures lists it again — as `capsa index` does after a switch — and the
	// bound decides first: under the picture's size the reason is large, before a byte is read.
	svc.embed = embedtest.NewFakeImage(store.VectorDim)
	svc.cfg.FileMaxBytes = a.Size - 1
	pass, err = svc.IndexPass(ctx, 8)
	require.NoError(t, err)
	assert.Equal(t, 1, pass.ImagesUnembedded, "judged again: the reason of this model and this bound")
	a = assetState(t, svc, path)
	assert.Equal(t, store.AssetUnembeddedLarge, a.Unembedded)
	st, err = svc.Stats(ctx)
	require.NoError(t, err)
	assert.Equal(t, map[string]int64{store.AssetUnembeddedLarge: 1}, st.ImagesUnembeddedBy)

	// The bound as it was: the vector the model without the capability could not make.
	svc.cfg.FileMaxBytes = 0
	pass, err = svc.IndexPass(ctx, 8)
	require.NoError(t, err)
	assert.Equal(t, 1, pass.Images)
	a = assetState(t, svc, path)
	assert.Equal(t, store.AssetEmbedded, a.State)
	assert.Empty(t, a.Unembedded, "the reason is cleared")
	n, err := repo.CountImagesUnembedded(ctx)
	require.NoError(t, err)
	assert.Zero(t, n)
}

// A picture whose bytes the file store holds not stands with the reason no_bytes: the asset's state is written, the
// pass goes on, and the next pass lists it again.
func TestAPictureWhoseBytesTheStoreHoldsNotStandsWithAReason(t *testing.T) {
	svc, _ := newService(t, embedtest.NewFakeImage(store.VectorDim))
	dir := t.TempDir()
	svc.SetFileDir(dir)
	_, err := svc.CreateBundle(t.Context(), "test", "kb", "Knowledge", "")
	require.NoError(t, err)
	path := uploadPicture(t, svc, "kb")
	// The blob is content-addressed under its hash: a store without it holds nothing under the hash.
	svc.fileStore = nil
	svc.SetFileDir(t.TempDir())

	pass, err := svc.IndexPass(t.Context(), 8)
	require.NoError(t, err)
	assert.Equal(t, 1, pass.ImagesUnembedded)
	a := assetState(t, svc, path)
	assert.Equal(t, store.AssetEmbedded, a.State)
	assert.Equal(t, store.AssetUnembeddedNoBytes, a.Unembedded)
}

// A page of pictures stops before a byte is read at the bounds of one request — the model's count (96) and its
// base64 (20 MB) — so the pass holds one request's pictures at a time, never the page's; never before one picture,
// which is then refused by name. A picture of 5 000 000 bytes is 6 666 693 bytes of data URI: the third takes a
// request to 20 000 079.
func TestAPageOfPicturesStopsAtTheBoundsOfARequest(t *testing.T) {
	const small = int64(1000)
	page := func(n int, size int64) []store.PendingImage {
		out := make([]store.PendingImage, n)
		for i := range out {
			out[i] = store.PendingImage{Size: size}
		}
		return out
	}
	cases := []struct {
		name string
		page []store.PendingImage
		want int
	}{
		{"no picture", nil, 0},
		{"under the count", page(95, small), 95},
		{"the count stops a long page of small pictures", page(200, small), 96},
		{"the base64 stops a page under the count", page(200, 5_000_000), 2},
		{"one over the bound is taken alone", page(3, 15_000_000), 1},
		{"a small picture fits beside two large, a third large does not", append(page(2, 5_000_000), store.PendingImage{Size: small}, store.PendingImage{Size: 5_000_000}), 3},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, imagePageEnd(c.page))
		})
	}
}
