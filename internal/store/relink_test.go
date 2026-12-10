package store

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// A concept that linked to a path while it was missing gets its edge when
// the path is stored: the sources are the concepts whose link_paths name the
// path, each with its file and its version; a relink drops the source's old
// links and makes one edge per stored target — a missing one is none — and a
// source rewritten since the read is left to its own write.
func TestRelinkClosesTheLinksOfACreatedPath(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	seedBundle(t, r, "zz")
	y := seedFull(t, r, kb, &conceptSpec{path: pathNotesY, linkPaths: []string{pathNotesX, pathNotesGone},
		content: "---\ntype: Note\n---\n[x](x.md) [gone](gone.md)\n", version: 3})
	seedFull(t, r, kb, &conceptSpec{path: pathNotesZ})
	x := seedFull(t, r, kb, &conceptSpec{path: pathNotesX, version: 2})

	sources, err := r.RelinkSources(ctx, "kb", pathNotesX)
	require.NoError(t, err)
	require.Len(t, sources, 1, "the concept whose link_paths name the path")
	assert.Equal(t, RelinkSource{ID: y, Key: "kb/notes/y", Path: pathNotesY, Version: 3, Content: "---\ntype: Note\n---\n[x](x.md) [gone](gone.md)\n"}, sources[0])
	sources, err = r.RelinkSources(ctx, "kb", "")
	require.NoError(t, err)
	require.Len(t, sources, 3, "the whole bundle, in path order")
	assert.Equal(t, []string{pathNotesX, pathNotesY, pathNotesZ}, func() []string {
		out := make([]string, len(sources))
		for i := range sources {
			out[i] = sources[i].Path
		}
		return out
	}())
	assert.Equal(t, 2, sources[0].Version)
	none, err := r.RelinkSources(ctx, "kb", "notes/nowhere")
	require.NoError(t, err)
	assert.Empty(t, none)

	src := RelinkSource{ID: y, Key: "kb/notes/y", Path: pathNotesY, Version: 3}
	links := []LinkInput{{Kind: kindLink, Path: pathNotesX}, {Kind: kindLink, Path: pathNotesGone}, {Kind: kindLink, Path: pathNotesX}}
	edges, relinked, err := r.RelinkTo(ctx, src, links)
	require.NoError(t, err)
	assert.Equal(t, 1, edges, "one target is stored; the other is not an edge; a link twice is one")
	assert.True(t, relinked)
	nb, err := r.ListNeighbors(ctx, x)
	require.NoError(t, err)
	assert.Equal(t, []Neighbor{{Path: pathNotesY, Kind: kindLink, Out: false}}, nb, "the created path is linked from the concept that named it")
	row, found, err := r.One(ctx, helixdb.LabelConcept, conceptKeyProp, "kb/notes/y", "link_paths", extraVersion)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, []string{pathNotesGone, pathNotesX}, row.Strs("link_paths"), "the node is touched: its link paths are what its links name")
	assert.Equal(t, int64(3), row.Int64(extraVersion), "and its version did not move: the file did not change")

	stale := src
	stale.Version = 2
	edges, relinked, err = r.RelinkTo(ctx, stale, links)
	require.NoError(t, err)
	assert.Zero(t, edges)
	assert.False(t, relinked, "a source rewritten since the read made its own links")
	nb, err = r.ListNeighbors(ctx, x)
	require.NoError(t, err)
	assert.Len(t, nb, 1, "nothing changed")

	edges, relinked, err = r.RelinkTo(ctx, src, []LinkInput{{Kind: "resource", Path: pathNotesZ}}, Unawaited())
	require.NoError(t, err)
	assert.Equal(t, 1, edges)
	assert.True(t, relinked)
	nb, err = r.ListNeighbors(ctx, y)
	require.NoError(t, err)
	assert.Equal(t, []Neighbor{{Path: pathNotesZ, Kind: "resource", Out: true}}, nb, "the new links replace the old")
	nb, err = r.ListNeighbors(ctx, x)
	require.NoError(t, err)
	assert.Empty(t, nb)
}

// linksOfLine is the test's parser: the links of a file are the paths on
// its `links:` line, each a plain link; a file without the line has none.
func linksOfLine(src RelinkSource) ([]LinkInput, error) {
	_, after, found := strings.Cut(src.Content, "links: ")
	if !found {
		return nil, nil
	}
	var out []LinkInput
	for _, p := range strings.FieldsFunc(after, func(r rune) bool { return r == ' ' || r == '\n' }) {
		out = append(out, LinkInput{Kind: kindLink, Path: p})
	}
	return out, nil
}

// The relink pass links every concept of a bundle again from its file: a
// stale edge of the old content goes, a link to a target stored meanwhile
// becomes an edge, and a pass of many sources ends with one awaited write.
func TestRelinkBundleIsAPassOverTheBundle(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	a := seedFull(t, r, kb, &conceptSpec{path: "a", linkPaths: []string{"b", pathNowhere}, content: "---\ntype: Note\n---\nlinks: b nowhere\n"})
	b := seedFull(t, r, kb, &conceptSpec{path: "b", linkPaths: []string{"c"}, content: "---\ntype: Note\n---\nlinks: c\n"})
	c := seedFull(t, r, kb, &conceptSpec{path: "c", content: "---\ntype: Note\n---\nno links here\n"})
	linkConcepts(t, r, a, c, kindLink) // stale: the file of a no longer links to c

	edges, err := r.RelinkBundle(ctx, "kb", "", linksOfLine)
	require.NoError(t, err)
	assert.Equal(t, 2, edges, "a to b, b to c: nowhere is not an edge, c has no link")
	nb, err := r.ListNeighbors(ctx, c)
	require.NoError(t, err)
	assert.Equal(t, []Neighbor{{Path: "b", Kind: kindLink, Out: false}}, nb, "a's stale edge is gone")
	nb, err = r.ListNeighbors(ctx, b)
	require.NoError(t, err)
	assert.Equal(t, []Neighbor{{Path: "a", Kind: kindLink, Out: false}, {Path: "c", Kind: kindLink, Out: true}}, nb)

	edges, err = r.RelinkBundle(ctx, "kb", "c", linksOfLine)
	require.NoError(t, err)
	assert.Equal(t, 1, edges, "only b names c")
	_, err = r.RelinkBundle(ctx, "kb", "", func(RelinkSource) ([]LinkInput, error) { return nil, errors.New("a parser that fails") })
	require.ErrorContains(t, err, "relink a: a parser that fails", "the pass stops at the first source that does not parse")
}

// CountLinks is the edges that leave a bundle's concepts, and only its own: made again, they are the
// same number; dropped, none.
func TestCountLinksIsTheEdgesOfOneBundle(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	other := seedBundle(t, r, "zz")
	a := seedFull(t, r, kb, &conceptSpec{path: "a", linkPaths: []string{"b"}, content: "---\ntype: Note\n---\nlinks: b\n"})
	b := seedFull(t, r, kb, &conceptSpec{path: "b"})
	x := seedFull(t, r, other, &conceptSpec{path: "x"})
	y := seedFull(t, r, other, &conceptSpec{path: "y"})
	linkConcepts(t, r, a, b, kindLink)
	linkConcepts(t, r, x, y, kindSource)

	n, err := r.CountLinks(ctx, kb.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, n, "a to b; the other bundle's edge is not counted")
	edges, err := r.RelinkBundle(ctx, "kb", "", linksOfLine)
	require.NoError(t, err)
	assert.Equal(t, 1, edges, "the pass answers the links that are edges")
	n, err = r.CountLinks(ctx, kb.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, n, "made again, they are as many: the pass made none")
	sources, err := r.RelinkSources(ctx, "kb", "b")
	require.NoError(t, err)
	require.Len(t, sources, 1, "a names b")
	_, relinked, err := r.RelinkTo(ctx, sources[0], nil)
	require.NoError(t, err)
	require.True(t, relinked)
	n, err = r.CountLinks(ctx, kb.ID)
	require.NoError(t, err)
	assert.Zero(t, n, "the link dropped, none")
}

// Two writers that make the same concept's links again do not duplicate an
// edge: the request touches the node, so one of them conflicts and is sent
// again by the write sender, onto the links the other made.
func TestRelinkWritersConflictInsteadOfDuplicating(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	src := RelinkSource{Key: "kb/s", Path: "s", Version: 1}
	src.ID = seedFull(t, r, kb, &conceptSpec{path: "s"})
	seedFull(t, r, kb, &conceptSpec{path: "t1"})
	seedFull(t, r, kb, &conceptSpec{path: "t2"})
	links := []LinkInput{{Kind: kindLink, Path: "t1"}, {Kind: kindSource, Path: "t2"}}

	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Go(func() {
			edges, relinked, err := r.RelinkTo(ctx, src, links)
			if err == nil && (!relinked || edges != 2) {
				err = fmt.Errorf("edges %d, relinked %v", edges, relinked)
			}
			errs[i] = err
		})
	}
	wg.Wait()
	for _, err := range errs {
		require.NoError(t, err)
	}
	assert.Equal(t, int64(2), countEdges(ctx, t, r, helixdb.EdgeLinks), "two links, two edges: however many writers")
}
