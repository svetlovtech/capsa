package embed

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTheFakeDeclaresImagesOnlyWhenMadeForThem(t *testing.T) {
	ctx := context.Background()
	text, image := NewFake(8), NewFakeImage(8)
	assert.Equal(t, ModalityText, text.Modalities())
	assert.Equal(t, ModalityText|ModalityImage, image.Modalities())
	_, ok := ImageEmbedderOf(text)
	assert.False(t, ok, "a fake without the capability is no ImageEmbedder")
	_, err := text.EmbedImage(ctx, []Image{picture(3)})
	assert.ErrorIs(t, err, ErrNoImage)
	ie, ok := ImageEmbedderOf(image)
	require.True(t, ok)
	vectors, err := ie.EmbedImage(ctx, []Image{{MediaType: "image/png", Data: []byte("abc")}, {MediaType: "image/png", Data: []byte("abd")}})
	require.NoError(t, err)
	require.Len(t, vectors, 2)
	assert.Equal(t, vectors[0], mustEmbedImage(t, image, "abc"), "the same bytes are the same vector")
	assert.NotEqual(t, vectors[0], vectors[1], "other bytes are another vector")
	var norm float64
	for _, x := range vectors[0] {
		norm += float64(x) * float64(x)
	}
	assert.InDelta(t, 1, norm, 1e-6, "unit")
	image.Class = ClassTimeout
	_, err = image.EmbedImage(ctx, []Image{picture(3)})
	var ce *ClassError
	assert.True(t, errors.As(err, &ce))
}

func mustEmbedImage(t *testing.T, f *Fake, data string) []float32 {
	t.Helper()
	v, err := f.EmbedImage(context.Background(), []Image{{MediaType: "image/png", Data: []byte(data)}})
	require.NoError(t, err)
	return v[0]
}

// recording counts the asks a provider for pictures answers.
type recording struct {
	*Fake
	asks int
}

func (r *recording) EmbedImage(ctx context.Context, images []Image) ([][]float32, error) {
	r.asks++
	return r.Fake.EmbedImage(ctx, images)
}

func TestCachedKeepsAPicturesVectorByModelAndBytes(t *testing.T) {
	ctx := context.Background()
	inner := &recording{Fake: NewFakeImage(8)}
	c := NewCached(inner, 16)
	assert.Equal(t, ModalityText|ModalityImage, c.Modalities())
	ie, ok := ImageEmbedderOf(c)
	require.True(t, ok, "the wrapper carries the capability")
	abc := Image{MediaType: "image/png", Data: []byte("abc")}
	first, err := ie.EmbedImage(ctx, []Image{abc, {MediaType: "image/jpeg", Data: []byte("other")}})
	require.NoError(t, err)
	again, err := ie.EmbedImage(ctx, []Image{abc, {MediaType: "image/jpeg", Data: []byte("other")}})
	require.NoError(t, err)
	assert.Equal(t, 1, inner.asks, "asked once: the second call was the cache's alone")
	third, err := ie.EmbedImage(ctx, []Image{abc})
	require.NoError(t, err)
	assert.Equal(t, 1, inner.asks, "the third ask was the cache's alone")
	assert.Equal(t, first[0], third[0])
	assert.Equal(t, first, again, "the first answer is the one every answer after is")
	// Another media type of the same bytes is another picture.
	_, err = ie.EmbedImage(ctx, []Image{{MediaType: "image/jpeg", Data: []byte("abc")}})
	require.NoError(t, err)
	assert.Equal(t, 2, inner.asks)
	// The cache holds keys and vectors, never the bytes.
	require.Len(t, c.items, 3)
	for el := c.recent.Front(); el != nil; el = el.Next() {
		item := el.Value.(*cacheItem)
		assert.Len(t, item.vec, 8)
	}
	// A cache disabled asks every time, and a fake without the capability is not an ImageEmbedder through the cache.
	off := NewCached(&recording{Fake: NewFakeImage(8)}, 0)
	_, ok = ImageEmbedderOf(off)
	require.True(t, ok)
	for range 2 {
		_, err = off.EmbedImage(ctx, []Image{abc})
		require.NoError(t, err)
	}
	assert.Equal(t, 2, off.Inner().(*recording).asks)
	bare := NewCached(NewFake(8), 16)
	_, ok = ImageEmbedderOf(bare)
	assert.False(t, ok)
	_, err = bare.EmbedImage(ctx, []Image{abc})
	assert.ErrorIs(t, err, ErrNoImage)
	// The key is the model's and the bytes': another model under one cache is another entry.
	assert.Equal(t, imageKey("a", abc), imageKey("a", abc))
	assert.NotEqual(t, imageKey("a", abc), imageKey("b", abc))
	assert.NotEqual(t, imageKey("a", abc), imageKey("a", Image{MediaType: "image/jpeg", Data: []byte("abc")}))
}

func TestFailoverAsksAMirrorOnlyWhenItTakesPictures(t *testing.T) {
	ctx := context.Background()
	images := []Image{picture(3)}
	// A primary without the capability: no request, no mirror.
	down := &recording{Fake: NewFake(8)}
	down.Err = errors.New("down")
	mirror := &recording{Fake: NewFakeImage(8)}
	f := NewFailover(down, mirror, "mirror.example")
	assert.Equal(t, ModalityText, f.Modalities())
	_, ok := ImageEmbedderOf(f)
	assert.False(t, ok)
	_, err := f.EmbedImage(ctx, images)
	assert.ErrorIs(t, err, ErrNoImage)
	assert.Equal(t, 0, mirror.asks)
	// A primary that fails in a way that can change, and a mirror that takes pictures: asked once.
	primary := &recording{Fake: NewFakeImage(8)}
	primary.Err = &statusError{status: 500, retryable: true}
	mirror = &recording{Fake: NewFakeImage(8)}
	f = NewFailover(primary, mirror, "mirror.example")
	var hosts, asked []string
	f.OnFallback = func(host string) { hosts = append(hosts, host) }
	f.OnAsk = func(host string) { asked = append(asked, host) }
	assert.Equal(t, ModalityText|ModalityImage, f.Modalities())
	vecs, err := f.EmbedImage(ctx, images)
	require.NoError(t, err)
	require.Len(t, vecs, 1)
	assert.Equal(t, 1, mirror.asks)
	assert.Equal(t, []string{"mirror.example"}, hosts)
	assert.Equal(t, []string{"mirror.example"}, asked, "asked as the mirror is: said whatever comes back")
	// A mirror without the capability is not asked: the primary's error stands.
	primary = &recording{Fake: NewFakeImage(8)}
	primary.Err = &statusError{status: 500, retryable: true}
	mirror = &recording{Fake: NewFake(8)}
	f = NewFailover(primary, mirror, "mirror.example")
	vecs, err = f.EmbedImage(ctx, images)
	assert.Nil(t, vecs)
	assert.ErrorIs(t, err, primary.Err)
	assert.Equal(t, 0, mirror.asks)
	// A failure that cannot change is final: the mirror is not asked.
	primary = &recording{Fake: NewFakeImage(8)}
	primary.Err = &statusError{status: 400}
	mirror = &recording{Fake: NewFakeImage(8)}
	_, err = NewFailover(primary, mirror, "mirror.example").EmbedImage(ctx, images)
	require.Error(t, err)
	assert.Equal(t, 0, mirror.asks)
	// The two mirrors that were not asked said nothing: one telling of the one ask above.
	assert.Len(t, asked, 1)
}
