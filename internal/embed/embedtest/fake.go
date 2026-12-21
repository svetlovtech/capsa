// Package embedtest holds the test doubles of internal/embed.
package embedtest

import (
	"context"
	"crypto/sha256"
	"hash/fnv"
	"math"
	"strings"
	"unicode"

	"github.com/svetlovtech/capsa/internal/embed"
)

// Fake is a test double of embed.Provider: deterministic vectors of the width asked for, a hashed bag of words, so
// texts that share words land close together. It imitates a lexical embedder, not a semantic one: a quality claim
// needs a real model.
type Fake struct {
	dim int
	// Err is returned by Embed when it is not nil.
	Err error
	// Class is the class Embed fails with when it is not "" and Err is nil.
	Class embed.FailureClass
	// images says the fake takes pictures too: NewFakeImage sets it, and Modalities declares it.
	images bool
}

var _ embed.Provider = (*Fake)(nil)

// NewFake returns a Fake with the given dimension (<= 0 = 64).
func NewFake(dim int) *Fake {
	if dim <= 0 {
		dim = 64
	}
	return &Fake{dim: dim}
}

// Name identifies the provider.
func (f *Fake) Name() string { return "fake" }

// Dim returns the vector size.
func (f *Fake) Dim() int { return f.dim }

// NewFakeImage returns a Fake that takes pictures too, beside the texts: it declares ModalityImage, and EmbedImage
// answers a vector by the picture's bytes.
func NewFakeImage(dim int) *Fake {
	f := NewFake(dim)
	f.images = true
	return f
}

// TakesImages says whether the fake declares the capability.
func (f *Fake) TakesImages() bool { return f.images }

// Modalities is what the fake declares: text, and pictures for one made by NewFakeImage.
func (f *Fake) Modalities() embed.Modality {
	if f.images {
		return embed.ModalityText | embed.ModalityImage
	}
	return embed.ModalityText
}

// EmbedImage hashes a picture's bytes into a unit vector: the same bytes are the same vector, and two pictures differ.
// A fake without the capability answers embed.ErrNoImage and sends nothing.
func (f *Fake) EmbedImage(_ context.Context, images []embed.Image) ([][]float32, error) {
	if !f.images {
		return nil, embed.ErrNoImage
	}
	if f.Err != nil {
		return nil, f.Err
	}
	if f.Class != "" {
		return nil, &embed.ClassError{Class: f.Class}
	}
	out := make([][]float32, len(images))
	for i, img := range images {
		sum := sha256.Sum256(img.Data)
		v := make([]float32, f.dim)
		var norm float64
		for j := range v {
			v[j] = float32(int8(sum[j%sha256.Size])) //nolint:gosec // G115: a byte to an int8 is the encoding's own cast
			norm += float64(v[j]) * float64(v[j])
		}
		if norm > 0 {
			n := float32(math.Sqrt(norm))
			for j := range v {
				v[j] /= n
			}
		}
		out[i] = v
	}
	return out, nil
}

// Embed hashes the words of every text into a unit vector; the first five runes of a word stand for the word, a crude stem.
func (f *Fake) Embed(_ context.Context, texts []string, _ embed.Kind) ([][]float32, error) {
	if f.Err != nil {
		return nil, f.Err
	}
	if f.Class != "" {
		return nil, &embed.ClassError{Class: f.Class}
	}
	out := make([][]float32, len(texts))
	for i, t := range texts {
		v := make([]float32, f.dim)
		for _, w := range strings.FieldsFunc(strings.ToLower(t), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
			key := []rune(w)
			if len(key) > 5 {
				key = key[:5]
			}
			h := fnv.New32a()
			_, _ = h.Write([]byte(string(key)))
			v[int(h.Sum32()%uint32(f.dim))]++ //nolint:gosec // G115: dim is a small positive constant
		}
		var norm float64
		for _, x := range v {
			norm += float64(x) * float64(x)
		}
		if norm > 0 {
			n := float32(math.Sqrt(norm))
			for j := range v {
				v[j] /= n
			}
		}
		out[i] = v
	}
	return out, nil
}
