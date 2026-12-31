package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
)

// uploadPicture stores the fixture's picture in the fixture's bundle kb, its file store a directory of the test's
// own, and answers the concept's path.
func uploadPicture(t *testing.T, svc *Service) string {
	t.Helper()
	return uploadBytes(t, svc, "blue-4x2.jpg", "image/jpeg", readFixture(t, "blue-4x2.jpg"))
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
	path := uploadPicture(t, svc)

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
	path := uploadPicture(t, svc)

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
	path := uploadPicture(t, svc)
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

// uploadBytes stores content as a picture of the fixture's bundle kb, under a name and the media type the upload
// names, and answers the concept's path.
func uploadBytes(t *testing.T, svc *Service, name, mediaType string, content []byte) string {
	t.Helper()
	tok := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	a, err := svc.PutAsset(t.Context(), tok, "kb", name, "", mediaType, int64(len(content)), bytes.NewReader(content))
	require.NoError(t, err)
	return a.Path
}

// readFixture reads a picture of the reader's fixtures.
func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("..", "filetext", "testdata", name))
	require.NoError(t, err)
	return content
}

// A picture of a type the model does not take — a GIF — stands with the reason type before a byte is read: the file
// store is not asked, as a store that holds nothing would answer no_bytes. The pass goes on, and the next pass
// writes nothing.
func TestAPictureOfATypeTheModelTakesNotIsRefusedBeforeAByteIsRead(t *testing.T) {
	gif, err := base64.StdEncoding.DecodeString("R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7")
	require.NoError(t, err)
	svc, _ := newService(t, embedtest.NewFakeImage(store.VectorDim))
	svc.SetFileDir(t.TempDir())
	_, err = svc.CreateBundle(t.Context(), "test", "kb", "Knowledge", "")
	require.NoError(t, err)
	path := uploadBytes(t, svc, "dot.gif", "image/gif", gif)
	svc.SetFileDir(t.TempDir()) // a store that holds nothing under the hash

	pass, err := svc.IndexPass(t.Context(), 8)
	require.NoError(t, err)
	assert.Equal(t, 1, pass.ImagesUnembedded)
	assert.Zero(t, pass.Images)
	a := assetState(t, svc, path)
	assert.Equal(t, store.AssetEmbedded, a.State)
	assert.Equal(t, store.AssetUnembeddedType, a.Unembedded)
	again, err := svc.IndexPass(t.Context(), 8)
	require.NoError(t, err)
	assert.Zero(t, again.Images+again.ImagesUnembedded, "judged so before: the tick writes nothing")
}

// refusingBatch is a model that refuses every request of more than one picture and answers one.
type refusingBatch struct {
	embed.ImageEmbedder
	batches, singles int
}

func (r *refusingBatch) EmbedImage(ctx context.Context, images []embed.Image) ([][]float32, error) {
	if len(images) > 1 {
		r.batches++
		return nil, &embed.ClassError{Class: embed.ClassRefused}
	}
	r.singles++
	return r.ImageEmbedder.EmbedImage(ctx, images)
}

// A batch the model refuses is asked for one picture at a time: each answer is stored, and no picture stands with
// a reason.
func TestABatchTheModelRefusesIsAskedOnePictureAtATime(t *testing.T) {
	svc, _ := newService(t, embedtest.NewFakeImage(store.VectorDim))
	svc.SetFileDir(t.TempDir())
	_, err := svc.CreateBundle(t.Context(), "test", "kb", "Knowledge", "")
	require.NoError(t, err)
	jpg := uploadBytes(t, svc, "blue-4x2.jpg", "image/jpeg", readFixture(t, "blue-4x2.jpg"))
	webp := uploadBytes(t, svc, "green-6x3.webp", "image/webp", readFixture(t, "green-6x3.webp"))
	r := &refusingBatch{ImageEmbedder: embedtest.NewFakeImage(store.VectorDim)}
	svc.embed = r

	pass, err := svc.IndexPass(t.Context(), 8)
	require.NoError(t, err)
	assert.Equal(t, 1, r.batches, "the batch was asked once")
	assert.Equal(t, 2, r.singles, "then each picture alone")
	assert.Equal(t, 2, pass.Images)
	assert.Zero(t, pass.Failed)
	assert.Zero(t, pass.ImagesUnembedded)
	for _, path := range []string{jpg, webp} {
		a := assetState(t, svc, path)
		assert.Equal(t, store.AssetEmbedded, a.State)
		assert.Empty(t, a.Unembedded)
	}
}

// refusingOne is a model that refuses every request that holds a picture of one media type — the batch's and its
// own — and answers the rest.
type refusingOne struct {
	embed.ImageEmbedder
	refuses  string
	refusals int // the requests refused
	answered int // the pictures answered
}

func (r *refusingOne) EmbedImage(ctx context.Context, images []embed.Image) ([][]float32, error) {
	for _, img := range images {
		if img.MediaType == r.refuses {
			r.refusals++
			return nil, &embed.ClassError{Class: embed.ClassRefused}
		}
	}
	r.answered += len(images)
	return r.ImageEmbedder.EmbedImage(ctx, images)
}

// A picture the model refuses stands with the reason refused, for the model that judged it — and is not listed
// again for it: the next pass sends nothing, counts nothing and changes nothing. For another model it is a picture
// without a vector: asked again, judged again.
func TestAPictureTheModelRefusesIsAskedOnceAModel(t *testing.T) {
	svc, _ := newService(t, embedtest.NewFakeImage(store.VectorDim))
	svc.SetFileDir(t.TempDir())
	_, err := svc.CreateBundle(t.Context(), "test", "kb", "Knowledge", "")
	require.NoError(t, err)
	jpg := uploadBytes(t, svc, "blue-4x2.jpg", "image/jpeg", readFixture(t, "blue-4x2.jpg"))
	webp := uploadBytes(t, svc, "green-6x3.webp", "image/webp", readFixture(t, "green-6x3.webp"))
	r := &refusingOne{ImageEmbedder: embedtest.NewFakeImage(store.VectorDim), refuses: "image/webp"}
	svc.embed = r

	pass, err := svc.IndexPass(t.Context(), 8)
	require.NoError(t, err)
	assert.Equal(t, 2, r.refusals, "the batch and the picture alone were refused")
	assert.Equal(t, 1, r.answered)
	assert.Equal(t, 1, pass.Images)
	assert.Equal(t, 1, pass.ImagesUnembedded)
	a := assetState(t, svc, webp)
	assert.Equal(t, store.AssetEmbedded, a.State)
	assert.Equal(t, store.AssetUnembeddedRefused, a.Unembedded)
	assert.Empty(t, assetState(t, svc, jpg).Unembedded)

	again, err := svc.IndexPass(t.Context(), 8)
	require.NoError(t, err)
	assert.Equal(t, 2, r.refusals, "the refused picture is not sent again")
	assert.Equal(t, 1, r.answered)
	assert.Zero(t, again.Images+again.ImagesUnembedded, "judged so before: the tick writes nothing")

	// Another identity — the title before the text — is another model: the picture is asked again and judged again.
	svc.cfg.EmbeddingsRecipe = RecipeV2
	other, err := svc.IndexPass(t.Context(), 8)
	require.NoError(t, err)
	assert.Equal(t, 4, r.refusals, "the batch and the picture alone, for the other model")
	assert.Equal(t, 1, other.ImagesUnembedded)
	assert.Equal(t, store.AssetUnembeddedRefused, assetState(t, svc, webp).Unembedded)
}

// downImage is a model whose every request fails in a way that names no reason.
type downImage struct {
	embed.ImageEmbedder
	calls int
}

func (d *downImage) EmbedImage(_ context.Context, _ []embed.Image) ([][]float32, error) {
	d.calls++
	return nil, &embed.ClassError{Class: embed.ClassUnreachable}
}

// A model that answers nothing — to the batch and to the picture alone — ends the step with that failure, as a
// text's does: one picture is fewer than indexProbe, and the error is not lost for that. The picture stays
// pending: no vector, no state.
func TestAModelThatAnswersNothingEndsTheStepWithItsFailure(t *testing.T) {
	svc, _ := newService(t, embedtest.NewFakeImage(store.VectorDim))
	svc.SetFileDir(t.TempDir())
	_, err := svc.CreateBundle(t.Context(), "test", "kb", "Knowledge", "")
	require.NoError(t, err)
	path := uploadPicture(t, svc)
	d := &downImage{ImageEmbedder: embedtest.NewFakeImage(store.VectorDim)}
	svc.embed = d

	pass, err := svc.IndexPass(t.Context(), 8)
	require.Error(t, err)
	assert.Equal(t, embed.ClassUnreachable, pass.class())
	assert.Equal(t, 2, d.calls, "the batch, then the picture alone")
	assert.Equal(t, 1, pass.Failed, "counted as refused, once")
	assert.Zero(t, pass.Images)
	assert.Zero(t, pass.ImagesUnembedded)
	a := assetState(t, svc, path)
	assert.Equal(t, store.AssetRead, a.State, "no state was written")
	assert.Empty(t, a.Unembedded)
}

// failingState is the fixture's store with the one write of a picture's state that fails.
type failingState struct {
	store.Store
}

func (f failingState) SetAssetUnembedded(_ context.Context, _ int64, _, _ string, _ int) (bool, error) {
	return false, errors.New("the state is not written")
}

// A judgement the store writes not ends the step with its error: a pass that could not record why a picture stands
// without a vector does not answer that it did. Nothing is counted, the picture's state is not written, and the
// picture that would have been sent after it is not sent.
func TestAJudgementTheStoreWritesNotEndsTheStep(t *testing.T) {
	gif, err := base64.StdEncoding.DecodeString("R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7")
	require.NoError(t, err)
	svc, repo := newService(t, embedtest.NewFakeImage(store.VectorDim))
	svc.SetFileDir(t.TempDir())
	_, err = svc.CreateBundle(t.Context(), "test", "kb", "Knowledge", "")
	require.NoError(t, err)
	path := uploadPicture(t, svc)
	uploadBytes(t, svc, "dot.gif", "image/gif", gif)
	d := &downImage{ImageEmbedder: embedtest.NewFakeImage(store.VectorDim)}
	svc.embed = d

	var total IndexResult
	err = svc.indexImages(t.Context(), failingState{repo}, 8, &total)
	require.Error(t, err)
	assert.Zero(t, total.ImagesUnembedded, "nothing was written, nothing is counted")
	assert.Zero(t, d.calls, "the batch was not sent")
	assert.Equal(t, store.AssetRead, assetState(t, svc, path).State)
}

// cancellingImage is a model whose first request ends the caller's time.
type cancellingImage struct {
	embed.ImageEmbedder
	cancel context.CancelFunc
	calls  int
}

func (c *cancellingImage) EmbedImage(ctx context.Context, images []embed.Image) ([][]float32, error) {
	c.calls++
	c.cancel()
	return c.ImageEmbedder.EmbedImage(ctx, images)
}

// A step whose time ends at the model's answer ends there: the pictures stay pending — no vector, no state —, and
// the next pass embeds them.
func TestAStepWhoseTimeEndsLeavesThePicturesPending(t *testing.T) {
	svc, _ := newService(t, embedtest.NewFakeImage(store.VectorDim))
	svc.SetFileDir(t.TempDir())
	_, err := svc.CreateBundle(t.Context(), "test", "kb", "Knowledge", "")
	require.NoError(t, err)
	path := uploadPicture(t, svc)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := &cancellingImage{ImageEmbedder: embedtest.NewFakeImage(store.VectorDim), cancel: cancel}
	svc.embed = c

	_, err = svc.IndexPass(ctx, 8)
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 1, c.calls)
	a := assetState(t, svc, path)
	assert.Equal(t, store.AssetRead, a.State, "no state was written")
	assert.Empty(t, a.Unembedded)

	pass, err := svc.IndexPass(t.Context(), 8)
	require.NoError(t, err)
	assert.Equal(t, 1, pass.Images)
	a = assetState(t, svc, path)
	assert.Equal(t, store.AssetEmbedded, a.State)
}

// A rate limit is no judgement. A 429 that every attempt of the client met is a refusal by its class and
// retryable by its mark: the step ends with it, as a text's does, and the picture stays pending — no reason is
// written for the model. Written as refused, it would be in no page of the model again: its bytes would never be
// sent after the limit lifted.
func TestARateLimitedPictureStaysPending(t *testing.T) {
	limited := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(limited.Close)
	client, err := embed.NewOpenAI(&embed.OpenAIConfig{BaseURL: limited.URL, Model: "pplx-embed-v2-context-0.6b",
		Dim: store.VectorDim, Attempts: 1})
	require.NoError(t, err)
	svc, _ := newService(t, client)
	svc.SetFileDir(t.TempDir())
	_, err = svc.CreateBundle(t.Context(), "test", "kb", "Knowledge", "")
	require.NoError(t, err)
	path := uploadPicture(t, svc)

	pass, err := svc.IndexPass(t.Context(), 8)
	require.Error(t, err)
	assert.Equal(t, embed.ClassRefused, pass.class(), "the provider's refusal ends the step")
	assert.Equal(t, 1, pass.Failed, "counted as refused, once")
	assert.Zero(t, pass.ImagesUnembedded, "no judgement was made")
	a := assetState(t, svc, path)
	assert.Equal(t, store.AssetRead, a.State, "no state was written: the picture waits for a later pass")
	assert.Empty(t, a.Unembedded)
}

// cancellingOne is a model whose batch fails naming no reason and whose request for the picture alone ends the
// caller's time.
type cancellingOne struct {
	embed.ImageEmbedder
	cancel context.CancelFunc
	calls  int
}

func (c *cancellingOne) EmbedImage(ctx context.Context, _ []embed.Image) ([][]float32, error) {
	c.calls++
	if c.calls == 1 {
		return nil, &embed.ClassError{Class: embed.ClassUnreachable}
	}
	c.cancel()
	return nil, ctx.Err()
}

// A caller whose time ends while the picture alone is asked is not a refusal of the provider's: the step ends with
// the cancellation, nothing is counted as refused and no failure of a provider is remembered — as when the cut
// comes at the batch.
func TestAStepCutAtThePictureAloneIsNotARefusal(t *testing.T) {
	svc, _ := newService(t, embedtest.NewFakeImage(store.VectorDim))
	svc.SetFileDir(t.TempDir())
	_, err := svc.CreateBundle(t.Context(), "test", "kb", "Knowledge", "")
	require.NoError(t, err)
	uploadPicture(t, svc)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := &cancellingOne{ImageEmbedder: embedtest.NewFakeImage(store.VectorDim), cancel: cancel}
	svc.embed = c

	pass, err := svc.IndexPass(ctx, 8)
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 2, c.calls, "the batch, then the picture alone")
	assert.Zero(t, pass.Failed, "a caller's cut is not a refusal")
	assert.Empty(t, svc.ProviderFailure(), "a pass cut short remembers no failure of a provider")
}

// failingVector is the fixture's store with the one write of a picture's vector that fails.
type failingVector struct {
	store.Store
}

func (f failingVector) SetImageVector(_ context.Context, _ int64, _ int, _ string, _ int, _ []float32) (bool, error) {
	return false, errors.New("the vector is not written")
}

// The breaker hears the provider's verdict alone: under the probe the provider answers the pictures' batch and the
// store's write of its vector fails — the step ends with the store's error, nothing is stored, and the breaker
// records the provider's success: closed. A store's failure after the provider answered is no verdict of the
// provider's.
func TestAStoreThatFailsAfterTheProviderAnsweredOpensNoBreaker(t *testing.T) {
	f := newPictureBreakerFixture(t, 100*time.Millisecond)
	f.hung.Store(true)
	_, _ = f.search(t)
	before := f.calls.Load()

	// The pause is over: the pictures' step is the probe, and the provider answers.
	f.hung.Store(false)
	f.clock.Add(providerPause.Nanoseconds())
	assert.Equal(t, breakerOpen, f.svc.Embeddings().Breaker)

	var total IndexResult
	err := f.svc.indexImages(t.Context(), failingVector{f.svc.repo}, 8, &total)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "store embeddings")
	assert.Equal(t, before+1, f.calls.Load(), "the batch was asked once, and answered")
	assert.Equal(t, 1, total.Sent)
	assert.Zero(t, total.Images, "nothing was stored")
	assert.Equal(t, EmbeddingsHealth{Configured: true, Breaker: breakerClosed}, f.svc.Embeddings(), "the provider's success is the record")
	assert.Equal(t, store.AssetRead, assetState(t, f.svc, f.picture).State)
}
