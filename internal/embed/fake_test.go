package embed

import (
	"context"
	"hash/fnv"
	"math"
	"strings"
	"unicode"
)

// Fake is a deterministic Provider for this package's own tests, a hashed bag of words: texts that share words land
// close together. It imitates a lexical embedder, not a semantic one: a quality claim needs a real model.
// It is embedtest.Fake, which these tests cannot read because that package imports this one, and it fails with a class.
type Fake struct {
	dim int
	// Err is returned by Embed when it is not nil.
	Err error
	// Class is the class Embed fails with when it is not "" and Err is nil.
	Class FailureClass
}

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

// Embed hashes the words of every text into a unit vector; the first five runes of a word stand for the word, a crude stem.
func (f *Fake) Embed(_ context.Context, texts []string, _ Kind) ([][]float32, error) {
	if f.Err != nil {
		return nil, f.Err
	}
	if f.Class != "" {
		return nil, &ClassError{Class: f.Class}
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
