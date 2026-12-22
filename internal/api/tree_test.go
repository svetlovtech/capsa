package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// treeRows is the tree's answer as the test reads it: a row is a folder's path, its level and the documents
// under it. The bytes are compared between rows, never as a figure: a document's content is what it is.
type treeRows struct {
	Bundle string `json:"bundle"`
	Prefix string `json:"prefix"`
	Depth  int    `json:"depth"`
	Rows   []struct {
		Prefix    string `json:"prefix"`
		Depth     int    `json:"depth"`
		Documents int64  `json:"documents"`
		Bytes     int64  `json:"bytes"`
	} `json:"rows"`
	Truncated bool   `json:"truncated"`
	NextAfter string `json:"next_after"`
}

// shape is the rows as "prefix:level:documents", one a row, in the order the route answered them.
func shape(t *treeRows) []string {
	out := make([]string, 0, len(t.Rows))
	for _, r := range t.Rows {
		out = append(out, r.Prefix+":"+string(rune('0'+r.Depth))+":"+string(rune('0'+r.Documents)))
	}
	return out
}

// The tree's route answers a bundle's folders with the count of their documents and their bytes — identifiers
// and numbers alone — the prefix asked first, the levels under it down to the depth; a deeper read adds the
// rows of the levels it names and touches no other. The bytes are the documents': a folder's are the sum of
// its children's. What is not asked is refused before anything is read; an unknown bundle is not found, a
// foreign one as well, and a token without the admin scope is refused by the gate.
func TestAdminBundleTree(t *testing.T) {
	svc, h, admin := adminAPI(t)
	writer := &store.Token{Name: nameTest, Scopes: []string{store.ScopeWrite}}
	for _, c := range []struct{ path, body string }{{"notes/b", "one"}, {"notes/deep/c", "twotwo"}, {"other/d", "threethree"}} {
		_, _, err := svc.PutConcept(t.Context(), writer, slugOps, c.path, "---\ntype: Note\n---\n# "+c.path+"\n\n"+c.body+"\n")
		require.NoError(t, err, c.path)
	}

	read := func(path string) *treeRows {
		t.Helper()
		r := call(t, h, methodGET, path, admin, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		var tree treeRows
		require.NoError(t, json.Unmarshal([]byte(r.raw), &tree))
		assert.NotContains(t, r.raw, "threethree", "a row carries no content")
		assert.GreaterOrEqual(t, tree.Rows[0].Bytes, int64(0))
		return &tree
	}

	one := read("/api/admin/bundles/ops/tree")
	assert.Equal(t, slugOps, one.Bundle)
	assert.Equal(t, "", one.Prefix)
	assert.Equal(t, 1, one.Depth, "the depth is 1 when it is not asked")
	assert.Equal(t, []string{"/:0:3", "notes/:1:2", "other/:1:1"}, shape(one))
	assert.False(t, one.Truncated)
	assert.Equal(t, one.Rows[1].Bytes+one.Rows[2].Bytes, one.Rows[0].Bytes, "the root's bytes are the sum of its folders'")

	two := read("/api/admin/bundles/ops/tree?depth=2")
	assert.Equal(t, 2, two.Depth)
	assert.Equal(t, []string{"/:0:3", "notes/:1:2", "notes/deep/:2:1", "other/:1:1"}, shape(two))
	assert.Equal(t, one.Rows[0].Bytes, two.Rows[0].Bytes, "a deeper read leaves the root as it was")

	under := read("/api/admin/bundles/ops/tree?prefix=notes&depth=1")
	assert.Equal(t, "notes/", under.Prefix)
	assert.Equal(t, []string{"notes/:0:2", "notes/deep/:1:1"}, shape(under))
	assert.Equal(t, one.Rows[1].Bytes, under.Rows[0].Bytes)

	for _, asked := range []string{"depth=0", "depth=9", "depth=x", "depth=-1", "prefix=..%2Fx", "after=..%2Fx%2F"} {
		assert.Equal(t, http.StatusBadRequest, call(t, h, methodGET, "/api/admin/bundles/ops/tree?"+asked, admin, "").status, asked)
	}
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/bundles/ghost/tree", admin, "").status)
	plain, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "writer", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, call(t, h, methodGET, "/api/admin/bundles/ops/tree", plain, "").status, "the tree is the admin's")

	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/admin/bundles/ops/tree", restricted, "").status)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"beta"}`).status)
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/bundles/beta/tree", restricted, "").status, "a foreign bundle reads as not found")
}
