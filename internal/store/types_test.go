package store

import (
	"math"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A vector is stored and compared when it has the store's width, finite
// components, and is not all zero — a zero vector has no cosine. The
// searches and the chunk writes refuse the others before anything is sent.
func TestValidVector(t *testing.T) {
	good := make([]float32, VectorDim)
	for i := range good {
		good[i] = float32(i%7) - 3
	}
	assert.True(t, validVector(good, VectorDim))
	unit := make([]float32, VectorDim)
	unit[0] = 1
	assert.True(t, validVector(unit, VectorDim))

	short := make([]float32, VectorDim-1)
	short[0] = 1
	assert.False(t, validVector(short, VectorDim), "another width than the index's")
	assert.False(t, validVector(unit, 256), "the shipped width is not a store's that is 256 wide")
	narrow := unitAt(256, 1)
	assert.True(t, validVector(narrow, 256), "a vector of the configured width")
	assert.True(t, validVector(unitAt(64, 0), 64), "the narrowest width a setting takes")
	assert.False(t, validVector(narrow, 0), "no width: no provider, no vector")
	assert.False(t, validVector(good, 0))
	zero := make([]float32, VectorDim)
	assert.False(t, validVector(zero, VectorDim), "all zero: no cosine")
	for _, bad := range []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))} {
		v := make([]float32, VectorDim)
		v[0], v[1] = 1, bad
		assert.False(t, validVector(v, VectorDim), "a component that is not a finite number: %v", bad)
	}
	assert.False(t, validVector(nil, VectorDim))

	// The frozen types keep their fields: what the service and the
	// transports read by name. The last of a write's options is the task's it
	// hangs under: an entry of a journal, like the handoff's note, is written
	// under the task's lease.
	assert.Equal(t, []string{"ID", "Changed", "Version", "Created", "Note"}, fieldNames[UpsertConceptResult]())
	assert.Equal(t, []string{"ExpectedVersion", "MustNotExist", "ExceptLeaseOf", "AnyLeaseRefuses", "Imported", "Chunks", "Links", "Audit", "Handoff", "UnderTask", "BehindTasks"}, fieldNames[WriteOptions]())
	assert.Equal(t, []string{"Kind", "Path"}, fieldNames[LinkInput]())
}

// fieldNames lists a struct type's fields in order: a test's photograph of
// a frozen type.
func fieldNames[T any]() []string {
	typ := reflect.TypeOf(*new(T))
	if typ.Kind() != reflect.Struct {
		panic("fieldNames takes a struct")
	}
	out := make([]string, typ.NumField())
	for i := range typ.NumField() {
		out[i] = typ.Field(i).Name
	}
	return out
}
