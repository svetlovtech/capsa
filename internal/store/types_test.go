package store

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The frozen types keep their fields: what the service and the
// transports read by name. The result's last is the trash's: an import's
// write of what a trashed concept holds leaves it there and says so.
// WriteOptions' last is the handoff's: a write may carry one, and its
// result names the note it wrote. An asset's row rides a write too,
// before the handoff's field. After Imported comes RefusesTrashed: a
// write whose caller named the version meets a concept in the trash as
// one that is not there, where the import's leaves it there and says so.
func TestFrozenTypesKeepTheirFields(t *testing.T) {
	assert.Equal(t, []string{"ID", "Changed", "Version", "Created", "BundleCreated", "Note", "LeftTrashed"}, fieldNames[UpsertConceptResult]())
	assert.Equal(t, []string{"ExpectedVersion", "MustNotExist", "ExceptLeaseOf", "AnyLeaseRefuses", "Imported", "RefusesTrashed", "Chunks", "Links", "Audit", "Asset", "Handoff"}, fieldNames[WriteOptions]())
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
