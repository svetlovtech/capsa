package store

import (
	"math"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A vector is stored and compared when it has the stored width, finite
// components, and is not all zero — a zero vector has no cosine. The
// searches and the chunk writes refuse the others before anything is sent.
func TestValidVector(t *testing.T) {
	good := make([]float32, VectorDim)
	for i := range good {
		good[i] = float32(i%7) - 3
	}
	assert.True(t, validVector(good))
	unit := make([]float32, VectorDim)
	unit[0] = 1
	assert.True(t, validVector(unit))

	short := make([]float32, VectorDim-1)
	short[0] = 1
	assert.False(t, validVector(short), "another width than the index's")
	zero := make([]float32, VectorDim)
	assert.False(t, validVector(zero), "all zero: no cosine")
	for _, bad := range []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))} {
		v := make([]float32, VectorDim)
		v[0], v[1] = 1, bad
		assert.False(t, validVector(v), "a component that is not a finite number: %v", bad)
	}
	assert.False(t, validVector(nil))

	// The frozen types keep their fields: what the service and the
	// transports read by name.
	assert.Equal(t, []string{"ID", "Changed", "Version", "Created", "Files"}, fieldNames[UpsertConceptResult]())
	assert.Equal(t, []string{"ExpectedVersion", "MustNotExist", "ExceptLeaseOf", "AnyLeaseRefuses", "Chunks", "Links", "DerivedFrom", "Files", "Audit"}, fieldNames[WriteOptions]())
	assert.Equal(t, []string{"Kind", "Path"}, fieldNames[LinkInput]())
	assert.Equal(t, []string{"TokenID", "Actor", "BundleID", "Path"}, fieldNames[SkillFilesAudit]())
	assert.Equal(t, []string{"Written", "Removed"}, fieldNames[SkillsAudit]())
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
