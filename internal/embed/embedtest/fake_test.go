package embedtest

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/embed"
)

const text = "деплой через ansible"

// The double is deterministic, answers unit vectors of the width asked for, and fails with its Err.
func TestFakeIsDeterministicAndUnit(t *testing.T) {
	f := NewFake(1024)
	vecs, err := f.Embed(context.Background(), []string{text, "Деплоится ansible'ом", "ананасы по двести"}, embed.Query)
	require.NoError(t, err)
	cos := func(a, b []float32) float64 {
		var dot, na, nb float64
		for i := range a {
			dot += float64(a[i]) * float64(b[i])
			na += float64(a[i]) * float64(a[i])
			nb += float64(b[i]) * float64(b[i])
		}
		return dot / (math.Sqrt(na) * math.Sqrt(nb))
	}
	assert.Greater(t, cos(vecs[0], vecs[1]), 0.6, "a shared stem brings the texts together")
	assert.Less(t, cos(vecs[0], vecs[2]), 0.1, "no shared word, no similarity")
	for _, v := range vecs {
		var n float64
		for _, x := range v {
			n += float64(x) * float64(x)
		}
		assert.InDelta(t, 1.0, n, 1e-5, "unit vectors")
	}
	again, _ := f.Embed(context.Background(), []string{"деплой через ansible"}, embed.Document)
	assert.Equal(t, vecs[0], again[0], "deterministic across kinds")

	f.Err = errors.New("provider down")
	_, err = f.Embed(context.Background(), []string{"x"}, embed.Query)
	require.ErrorIs(t, err, f.Err)
	assert.Equal(t, "fake", f.Name())
	assert.Equal(t, 1024, f.Dim())
	assert.Equal(t, 64, NewFake(0).Dim())
}

// A Fake with a class fails as the client would: Classify reads the class back, and Err comes first.
func TestFakeAnswersAClass(t *testing.T) {
	for _, class := range embed.Classes {
		f := NewFake(3)
		f.Class = class
		_, err := f.Embed(t.Context(), []string{text}, embed.Document)
		require.Error(t, err, class)
		assert.Equal(t, class, embed.Classify(err))
	}
	f := NewFake(3)
	f.Class, f.Err = embed.ClassTimeout, errors.New("the error comes first")
	_, err := f.Embed(t.Context(), []string{text}, embed.Document)
	require.ErrorIs(t, err, f.Err)
}

func TestFakeImageDeclaresTheCapabilityAndHashesTheBytes(t *testing.T) {
	ctx := context.Background()
	text, image := NewFake(8), NewFakeImage(8)
	assert.Equal(t, embed.ModalityText, text.Modalities())
	assert.Equal(t, embed.ModalityText|embed.ModalityImage, image.Modalities())
	_, ok := embed.ImageEmbedderOf(text)
	assert.False(t, ok)
	_, err := text.EmbedImage(ctx, []embed.Image{{MediaType: "image/png", Data: []byte("abc")}})
	assert.ErrorIs(t, err, embed.ErrNoImage)
	ie, ok := embed.ImageEmbedderOf(image)
	require.True(t, ok)
	vectors, err := ie.EmbedImage(ctx, []embed.Image{{MediaType: "image/png", Data: []byte("abc")}, {MediaType: "image/webp", Data: []byte("abc")}})
	require.NoError(t, err)
	require.Len(t, vectors, 2)
	assert.Equal(t, vectors[0], vectors[1], "the media type is no part of a vector: the bytes are")
	var norm float64
	for _, x := range vectors[0] {
		norm += float64(x) * float64(x)
	}
	assert.InDelta(t, 1, norm, 1e-6)
	assert.Len(t, vectors[0], 8)
	// The capability stands on the embedder the service is given, however it is wrapped.
	inner := embed.NewCached(image, 4)
	_, ok = embed.ImageEmbedderOf(inner)
	assert.True(t, ok)
	_, ok = embed.ImageEmbedderOf(embed.NewCached(text, 4))
	assert.False(t, ok)
}
