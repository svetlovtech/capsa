package postgres

import (
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// storedWithLinks stores a concept with its links through the one write and answers what the write answers. hash
// is the hash of its file: a write with another one is a new version.
func storedWithLinks(t *testing.T, s *Store, b *store.Bundle, path, content, hash string, links ...store.LinkInput) store.UpsertConceptResult {
	t.Helper()
	c, err := s.UpsertConceptIn(t.Context(), &store.Concept{BundleID: b.ID, Path: path, Type: "Note", Status: "stable", Content: content, ContentHash: hash},
		b, "ann", store.WriteOptions{Links: links})
	require.NoError(t, err)
	return c
}

// storedLinkPaths is what the concept's row holds — its link_paths, nil when it carries none — and its version.
// The interface has no read of them: they are what the relink writes.
func storedLinkPaths(t *testing.T, db *sql.DB, key string) (paths []string, version int) {
	t.Helper()
	var raw []byte
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT data->'link_paths', version FROM concepts WHERE key = $1`, key).Scan(&raw, &version))
	if len(raw) > 0 {
		require.NoError(t, json.Unmarshal(raw, &paths))
	}
	return paths, version
}

// sourcesOf is the source of one path of a bundle, as RelinkSources reads it for that path.
func sourcesOf(t *testing.T, s *Store, slug, path string) []store.RelinkSource {
	t.Helper()
	sources, err := s.RelinkSources(t.Context(), slug, path)
	require.NoError(t, err)
	return sources
}

// pathsOf is the paths of the sources, in their order.
func pathsOf(sources []store.RelinkSource) []string {
	out := make([]string, len(sources))
	for i := range sources {
		out[i] = sources[i].Path
	}
	return out
}

// A concept that linked to a path while it was missing gets its edge when the path is stored: the sources are the
// concepts of the bundle whose link_paths name the path, each with its file and its version; a relink drops the
// source's old links and makes one edge per stored target — a missing one is none, a link twice is one — writes
// link_paths as its links name it, in order, and does not move the version; a source rewritten since the read is
// left to its own write. A write whose file names no link takes the paths and the edges away, and a deleted
// concept's edges go with it.
func TestRelinkClosesTheLinksOfACreatedPath(t *testing.T) {
	s, db := opened(t)
	ctx := t.Context()
	kb, err := s.UpsertBundle(ctx, "kb", "kb", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	zz, err := s.UpsertBundle(ctx, "zz", "zz", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	const yFile = "---\ntype: Note\n---\n[x](x.md) [gone](gone.md)\n"
	// While x is missing, a concept of each bundle names it: a write keeps the path in link_paths and makes no edge.
	y := storedWithLinks(t, s, kb, "notes/y", yFile, "1", store.LinkInput{Kind: "link", Path: "notes/x"}, store.LinkInput{Kind: "link", Path: "notes/gone"})
	storedWithLinks(t, s, kb, "notes/z", "no links here\n", "1")
	storedWithLinks(t, s, kb, "notes/w", "names another missing one\n", "1", store.LinkInput{Kind: "link", Path: "notes/missing"})
	storedWithLinks(t, s, zz, "notes/y", yFile, "1", store.LinkInput{Kind: "link", Path: "notes/x"})
	x, err := s.UpsertConceptIn(ctx, &store.Concept{BundleID: kb.ID, Path: "notes/x", Type: "Note", Status: "stable", Content: "x\n", ContentHash: "2"},
		kb, "ann", store.WriteOptions{})
	require.NoError(t, err)

	sources, err := s.RelinkSources(ctx, "kb", "notes/x")
	require.NoError(t, err)
	assert.Equal(t, []store.RelinkSource{{ID: y.ID, Key: "kb/notes/y", Path: "notes/y", Version: y.Version, Content: yFile}}, sources,
		"the one concept of the bundle whose link_paths name the path, with its file and its version")
	sources, err = s.RelinkSources(ctx, "kb", "")
	require.NoError(t, err)
	assert.Equal(t, []string{"notes/w", "notes/x", "notes/y", "notes/z"}, pathsOf(sources), "the whole bundle, in key order")
	none, err := s.RelinkSources(ctx, "kb", "notes/nowhere")
	require.NoError(t, err)
	assert.Empty(t, none)

	src := sourcesOf(t, s, "kb", "notes/x")[0] // y, at the version its file was read at
	links := []store.LinkInput{{Kind: "link", Path: "notes/x"}, {Kind: "link", Path: "notes/gone"}, {Kind: "link", Path: "notes/x"}}
	edges, relinked, err := s.RelinkTo(ctx, src, links)
	require.NoError(t, err)
	assert.Equal(t, 1, edges, "one target is stored; the other is not an edge; a link twice is one")
	assert.True(t, relinked)
	nb, err := s.ListNeighbors(ctx, x.ID)
	require.NoError(t, err)
	assert.Equal(t, []store.Neighbor{{Path: "notes/y", Type: "Note", Kind: "link", Out: false}}, nb, "the created path is linked from the concept that named it")
	paths, version := storedLinkPaths(t, db, "kb/notes/y")
	assert.Equal(t, []string{"notes/gone", "notes/x"}, paths, "link_paths is what its links name, in order")
	assert.Equal(t, src.Version, version, "and its version did not move: the file did not change")

	stale := src
	stale.Version++ // the version of a write that came after the file was read
	edges, relinked, err = s.RelinkTo(ctx, stale, nil)
	require.NoError(t, err)
	assert.Zero(t, edges)
	assert.False(t, relinked, "a source rewritten since the read made its own links")
	nb, err = s.ListNeighbors(ctx, x.ID)
	require.NoError(t, err)
	assert.Len(t, nb, 1, "nothing changed")

	edges, relinked, err = s.RelinkTo(ctx, src, []store.LinkInput{{Kind: "resource", Path: "notes/z"}})
	require.NoError(t, err)
	assert.Equal(t, 1, edges)
	assert.True(t, relinked)
	nb, err = s.ListNeighbors(ctx, y.ID)
	require.NoError(t, err)
	assert.Equal(t, []store.Neighbor{{Path: "notes/z", Type: "Note", Kind: "resource", Out: true}}, nb, "the new links replace the old")
	nb, err = s.ListNeighbors(ctx, x.ID)
	require.NoError(t, err)
	assert.Empty(t, nb)

	// The file is written again, naming no link: the write takes link_paths and the edge away.
	y2 := storedWithLinks(t, s, kb, "notes/y", "---\ntype: Note\n---\nno links here\n", "2")
	paths, version = storedLinkPaths(t, db, "kb/notes/y")
	assert.Empty(t, paths, "a file that names no link carries no link_paths")
	assert.Equal(t, y.Version+1, version)
	nb, err = s.ListNeighbors(ctx, y2.ID)
	require.NoError(t, err)
	assert.Empty(t, nb, "and makes no edge")
	sources, err = s.RelinkSources(ctx, "kb", "notes/x")
	require.NoError(t, err)
	assert.Empty(t, sources, "the concept names the path no more")

	// An edge to a concept of the bundle, and the target's deletion: the edge goes with it, by the table's cascade.
	// The row is deleted straight from the table: a write made in capsa is not the import's to take back.
	storedWithLinks(t, s, kb, "notes/y", "---\ntype: Note\n---\nlinks: z\n", "3", store.LinkInput{Kind: "link", Path: "notes/z"})
	n, err := s.CountLinks(ctx, kb.ID)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	_, err = db.ExecContext(ctx, `DELETE FROM concepts WHERE key = $1`, "kb/notes/z")
	require.NoError(t, err)
	n, err = s.CountLinks(ctx, kb.ID)
	require.NoError(t, err)
	assert.Zero(t, n, "the edge to a deleted concept goes with it")
	nb, err = s.ListNeighbors(ctx, y2.ID)
	require.NoError(t, err)
	assert.Empty(t, nb)
}

// A relink whose links are none drops the source's edge: the count of the bundle goes with it.
func TestRelinkToNoLinksDropsTheCount(t *testing.T) {
	s, _ := opened(t)
	ctx := t.Context()
	kb, err := s.UpsertBundle(ctx, "kb", "kb", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	b := storedWithLinks(t, s, kb, "b", "b\n", "1")
	a := storedWithLinks(t, s, kb, "a", "---\ntype: Note\n---\nlinks: b\n", "1", store.LinkInput{Kind: "link", Path: "b"})
	n, err := s.CountLinks(ctx, kb.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, n)

	sources, err := s.RelinkSources(ctx, "kb", "b")
	require.NoError(t, err)
	require.Len(t, sources, 1, "a names b")
	assert.Equal(t, a.ID, sources[0].ID)
	edges, relinked, err := s.RelinkTo(ctx, sources[0], nil)
	require.NoError(t, err)
	require.True(t, relinked)
	assert.Zero(t, edges)
	n, err = s.CountLinks(ctx, kb.ID)
	require.NoError(t, err)
	assert.Zero(t, n, "the link dropped, none")
	nb, err := s.ListNeighbors(ctx, b.ID)
	require.NoError(t, err)
	assert.Empty(t, nb)
}
