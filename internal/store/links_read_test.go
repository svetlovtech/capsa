package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// The neighbours of a concept are the concepts one link away, both ways: an
// edge that leaves it is Out, one that reaches it is not; a parallel edge of
// one kind is one neighbour; a link to itself is both. In path order, then
// by kind, then by direction.
func TestListNeighborsBothWays(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	a := seedFull(t, r, kb, &conceptSpec{path: "a"})
	c := seedFull(t, r, kb, &conceptSpec{path: "c"})
	d := seedFull(t, r, kb, &conceptSpec{path: "d"})
	linkConcepts(t, r, a, c, "link")
	linkConcepts(t, r, a, d, "source")
	linkConcepts(t, r, c, a, "link")
	linkConcepts(t, r, a, c, "link") // parallel to the first: one neighbour under the old unique index

	nb, err := r.ListNeighbors(ctx, a)
	require.NoError(t, err)
	assert.Equal(t, []Neighbor{{Path: "c", Kind: "link", Out: false}, {Path: "c", Kind: "link", Out: true}, {Path: "d", Kind: "source", Out: true}}, nb)
	assert.Equal(t, int64(4), countEdges(ctx, t, r, helixdb.EdgeLinks), "the graph keeps the parallel edge; the listing does not repeat it")

	nb, err = r.ListNeighbors(ctx, c)
	require.NoError(t, err)
	assert.Equal(t, []Neighbor{{Path: "a", Kind: "link", Out: false}, {Path: "a", Kind: "link", Out: true}}, nb)

	linkConcepts(t, r, a, a, "link")
	nb, err = r.ListNeighbors(ctx, a)
	require.NoError(t, err)
	assert.Equal(t, []Neighbor{
		{Path: "a", Kind: "link", Out: false}, {Path: "a", Kind: "link", Out: true},
		{Path: "c", Kind: "link", Out: false}, {Path: "c", Kind: "link", Out: true}, {Path: "d", Kind: "source", Out: true},
	}, nb, "a link to itself is both ways")

	nb, err = r.ListNeighbors(ctx, d)
	require.NoError(t, err)
	assert.Equal(t, []Neighbor{{Path: "a", Kind: "source", Out: false}}, nb, "the link that reaches d, from a")
	nb, err = r.ListNeighbors(ctx, 99999)
	require.NoError(t, err)
	assert.Empty(t, nb, "an unknown concept has no neighbours")
}

// The dependencies of tasks are their depends_on links alone, each with the
// status of the task it waits for — the reverse `blocks` edge is derived from
// them and never stored — in the order of the source's path, then the
// target's. No ids is no request.
func TestListDependsOnNamesTheStatusOfEachTarget(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	other := seedBundle(t, r, "zz")
	a := seedFull(t, r, kb, &conceptSpec{path: "tasks/a", typ: "Task", status: "in_progress"})
	b := seedFull(t, r, kb, &conceptSpec{path: "tasks/b", typ: "Task", status: "open"})
	c := seedFull(t, r, kb, &conceptSpec{path: "tasks/c", typ: "Task", status: "done"})
	x := seedFull(t, r, other, &conceptSpec{path: "tasks/x", typ: "Task", status: "open"})
	linkConcepts(t, r, a, c, dependsOnKind)
	linkConcepts(t, r, a, b, dependsOnKind)
	linkConcepts(t, r, b, a, "blocks")
	linkConcepts(t, r, c, a, "link")
	linkConcepts(t, r, a, b, dependsOnKind)

	deps, err := r.ListDependsOn(ctx, []int64{b, a})
	require.NoError(t, err)
	assert.Equal(t, []DependencyEdge{
		{SrcPath: "tasks/a", DstPath: "tasks/b", DstStatus: "open"},
		{SrcPath: "tasks/a", DstPath: "tasks/c", DstStatus: "done"},
	}, deps, "only depends_on, with the status of each target; a parallel edge once")
	deps, err = r.ListDependsOn(ctx, []int64{c, x})
	require.NoError(t, err)
	assert.Empty(t, deps, "a link of another kind is not a dependency; neither bundle is named")
	deps, err = r.ListDependsOn(ctx, nil)
	require.NoError(t, err)
	assert.Empty(t, deps)
	deps, err = r.ListDependsOn(ctx, []int64{99999})
	require.NoError(t, err)
	assert.Empty(t, deps, "an unknown id is no row")
}
