package store

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
	// transports read by name. The last of each is the handoff's: a
	// write may carry one, and its result names the note it wrote.
	assert.Equal(t, []string{"ID", "Changed", "Version", "Created", "Note"}, fieldNames[UpsertConceptResult]())
	assert.Equal(t, []string{"ExpectedVersion", "MustNotExist", "ExceptLeaseOf", "AnyLeaseRefuses", "Imported", "Chunks", "Links", "Audit", "Handoff"}, fieldNames[WriteOptions]())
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

// The scopes are what the bearer gate checks, and the hash never travels in
// a token's JSON.
func TestScopesAreWhatTheBearerGateChecks(t *testing.T) {
	tok := &Token{Scopes: []string{ScopeRead, ScopeWrite}}
	for scope, has := range map[string]bool{ScopeRead: true, ScopeWrite: true, ScopeAdmin: false, "root": false} {
		assert.Equal(t, has, tok.HasScope(scope), scope)
	}
	assert.Empty(t, (&Token{}).Scopes, "no scope given: none carried, the gate refuses")
	assert.True(t, (&Token{}).AllowsBundle("anything"), "no restriction")
	restricted := &Token{BundleIDs: []string{"one"}}
	assert.True(t, restricted.AllowsBundle("one"))
	assert.False(t, restricted.AllowsBundle("two"))

	raw, err := json.Marshal(&Token{ID: "i", Name: "n", TokenHash: "secret-hash", Prefix: "mem_x", Scopes: []string{ScopeRead}})
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "secret-hash", "what an attacker would need is never shown")
	assert.Contains(t, string(raw), `"all_bundles":false`)
}

// unitAt is a unit vector of the width dim: 1 at i, 0 elsewhere.
func unitAt(dim, i int) []float32 {
	v := make([]float32, dim)
	v[i] = 1
	return v
}
