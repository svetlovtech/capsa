package postgres

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/svetlovtech/capsa/internal/store"
)

// A vector is stored and compared when it has the store's width, finite
// components, and is not all zero — a zero vector has no cosine. The
// searches and the chunk writes refuse the others before anything is sent.
func TestUsableVector(t *testing.T) {
	shipped := &Store{dim: store.VectorDim}
	good := make([]float32, store.VectorDim)
	for i := range good {
		good[i] = float32(i%7) - 3
	}
	assert.True(t, shipped.usableVector(good))
	unit := make([]float32, store.VectorDim)
	unit[0] = 1
	assert.True(t, shipped.usableVector(unit))

	short := make([]float32, store.VectorDim-1)
	short[0] = 1
	assert.False(t, shipped.usableVector(short), "another width than the index's")
	assert.False(t, (&Store{dim: 256}).usableVector(unit), "the shipped width is not a store's that is 256 wide")
	narrow := unitAt(256, 1)
	assert.True(t, (&Store{dim: 256}).usableVector(narrow), "a vector of the configured width")
	assert.True(t, (&Store{dim: 64}).usableVector(unitAt(64, 0)), "the narrowest width a setting takes")
	noWidth := &Store{}
	assert.False(t, noWidth.usableVector(narrow), "no width: no provider, no vector")
	assert.False(t, noWidth.usableVector(good))
	zero := make([]float32, store.VectorDim)
	assert.False(t, shipped.usableVector(zero), "all zero: no cosine")
	for _, bad := range []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))} {
		v := make([]float32, store.VectorDim)
		v[0], v[1] = 1, bad
		assert.False(t, shipped.usableVector(v), "a component that is not a finite number: %v", bad)
	}
	assert.False(t, shipped.usableVector(nil))
}

// unitAt is a unit vector of the width dim: 1 at i, 0 elsewhere.
func unitAt(dim, i int) []float32 {
	v := make([]float32, dim)
	v[i] = 1
	return v
}
