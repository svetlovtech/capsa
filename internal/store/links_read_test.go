package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/okf"
)

// A parallel edge — which no write of the store makes — is kept by the graph,
// and the listing of the neighbours shows it once. The listing itself is the
// suite's (storetest.Links).
func TestAParallelEdgeIsListedOnce(t *testing.T) {
	r := newRepo(t)
	kb := seedBundle(t, r, "kb")
	a := seedFull(t, r, kb, &conceptSpec{path: "a"})
	c := seedFull(t, r, kb, &conceptSpec{path: "c"})
	linkConcepts(t, r, a, c, kindLink)
	linkConcepts(t, r, a, c, kindLink) // parallel to the first

	nb, err := r.ListNeighbors(t.Context(), a)
	require.NoError(t, err)
	assert.Equal(t, []Neighbor{{Path: "c", Kind: kindLink, Out: true}}, nb)
	assert.Equal(t, int64(2), countEdges(t.Context(), t, r, helixdb.EdgeLinks), "the graph keeps the parallel edge; the listing does not repeat it")
}

// A parallel depends_on edge is one dependency. The dependencies are the
// suite's (storetest.Links).
func TestAParallelDependencyIsListedOnce(t *testing.T) {
	r := newRepo(t)
	kb := seedBundle(t, r, "kb")
	a := seedFull(t, r, kb, &conceptSpec{path: pathTasksA, typ: okf.TaskType})
	b := seedFull(t, r, kb, &conceptSpec{path: pathTasksB, typ: okf.TaskType, status: okf.TaskOpen})
	linkConcepts(t, r, a, b, dependsOnKind)
	linkConcepts(t, r, a, b, dependsOnKind) // parallel

	deps, err := r.ListDependsOn(t.Context(), []int64{a})
	require.NoError(t, err)
	assert.Equal(t, []DependencyEdge{{SrcPath: pathTasksA, DstPath: pathTasksB, DstStatus: okf.TaskOpen}}, deps, "a parallel edge once")
}
