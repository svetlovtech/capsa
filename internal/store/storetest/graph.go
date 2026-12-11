package storetest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// Graph is the suite's read of a bundle's whole link graph: every concept in path order with the count of its chunks
// and its links in and out, each link once, and the near edges of the model when a view asks for them.
func Graph(t *testing.T, factory Factory) {
	t.Helper()
	t.Run("the stars and the lines", func(t *testing.T) { graphStarsAndLines(t, factory(t)) })
	t.Run("the near edges are answered when asked", func(t *testing.T) { graphNearWhenAsked(t, factory(t)) })
}

// graphFixture is a bundle of five notes — hub links to b and c, a to hub, d stands alone in two chunks — and a
// task that links to hub. It gives the paths in path order.
func graphFixture(t *testing.T, r store.Store) *store.Bundle {
	t.Helper()
	b := seedBundle(t, r, "ops")
	note := func(path, title string, links ...string) {
		seedFull(t, r, b, &conceptSpec{path: path, typ: typeNote, title: title, content: title, linkPaths: links})
	}
	note("notes/b", "B")
	note("notes/c", "C")
	chunkedWrite(t, r, b, "notes/d", "notes/d", &store.WriteOptions{}, "first", "second")
	note("notes/hub", "Hub", "notes/b", "notes/c")
	note("notes/a", "A", "notes/hub")
	seedFull(t, r, b, &conceptSpec{path: "tasks/do", typ: okf.TaskType, status: "open", title: "Ship", content: "Do it", linkPaths: []string{"notes/hub"}})
	return b
}

// graphStarsAndLines: the nodes are in path order with their counts — a concept's chunks, the links that leave it
// and reach it, a task's link counted as the store's own — and each link is answered once. A bundle that is not
// there answers nothing and no error. Not asked for the near edges, the read answers none and says of nobody
// that it waits.
func graphStarsAndLines(t *testing.T, r store.Store) {
	t.Helper()
	b := graphFixture(t, r)
	nodes, links, near, err := r.BundleGraph(t.Context(), b.ID, store.GraphOptions{})
	require.NoError(t, err)
	assert.Empty(t, near, "not asked for, not answered")

	paths := make([]string, 0, len(nodes))
	byPath := make(map[string]store.GraphNode, len(nodes))
	for i := range nodes {
		n := &nodes[i]
		paths = append(paths, n.Path)
		byPath[n.Path] = *n
		assert.False(t, n.Waits, "%s: not asked for, not read", n.Path)
	}
	assert.Equal(t, []string{"notes/a", "notes/b", "notes/c", "notes/d", "notes/hub", "tasks/do"}, paths, "in path order, a task apart from nobody")
	hub := byPath["notes/hub"]
	assert.Equal(t, "Hub", hub.Title)
	assert.Equal(t, typeNote, hub.Type)
	assert.Equal(t, okf.StatusStable, hub.Status)
	assert.Zero(t, hub.Chunks, "stored with no chunk of its own: the count is the chunks' and nothing else's")
	assert.Equal(t, 2, hub.LinksOut, "to b and to c")
	assert.Equal(t, 2, hub.LinksIn, "from a, and from the task: the store's own count leaves no link out")
	assert.EqualValues(t, 1, hub.Version)
	assert.False(t, hub.UpdatedAt.IsZero())
	assert.Equal(t, 1, byPath["notes/a"].LinksOut)
	assert.Zero(t, byPath["notes/a"].LinksIn)
	assert.Equal(t, 1, byPath["notes/b"].LinksIn)
	assert.Equal(t, 2, byPath["notes/d"].Chunks)
	assert.Equal(t, 1, byPath["tasks/do"].LinksOut)

	seen := map[store.GraphLink]int{}
	for _, l := range links {
		seen[l]++
		assert.Equal(t, "link", l.Kind)
	}
	assert.Len(t, links, 4)
	for _, want := range []store.GraphLink{{From: hub.ID, Kind: "link", To: byPath["notes/b"].ID}, {From: hub.ID, Kind: "link", To: byPath["notes/c"].ID},
		{From: byPath["notes/a"].ID, Kind: "link", To: hub.ID}, {From: byPath["tasks/do"].ID, Kind: "link", To: hub.ID}} {
		assert.Equal(t, 1, seen[want], "each link once: %d → %d", want.From, want.To)
	}

	nodes, links, _, err = r.BundleGraph(t.Context(), "no-such-bundle", store.GraphOptions{})
	require.NoError(t, err)
	assert.Empty(t, nodes)
	assert.Empty(t, links)
}

// graphNearWhenAsked: before the pass every concept waits and there is no edge; after it the read answers those
// the identity made, each with its score, and nobody waits. One of another identity is never answered, and without
// one none is. A near edge is no link: the lines are the same.
func graphNearWhenAsked(t *testing.T, r store.Store) {
	t.Helper()
	b := seedBundle(t, r, "near")
	a, m, d := seedNearThree(t, r, b)
	plain, links, _, err := r.BundleGraph(t.Context(), b.ID, store.GraphOptions{})
	require.NoError(t, err)
	require.Len(t, plain, 3)

	nodes, _, near, err := r.BundleGraph(t.Context(), b.ID, store.GraphOptions{Near: true, Model: modelNear})
	require.NoError(t, err)
	assert.Empty(t, near, "no pass has run")
	for i := range nodes {
		assert.True(t, nodes[i].Waits, "%s waits for the pass", nodes[i].Path)
	}

	_, _, err = r.NearPass(t.Context(), modelNear, "", 0)
	require.NoError(t, err)
	again, againLinks, near, err := r.BundleGraph(t.Context(), b.ID, store.GraphOptions{Near: true, Model: modelNear})
	require.NoError(t, err)
	assert.Equal(t, links, againLinks, "a near edge makes no link")
	for i := range again {
		assert.False(t, again[i].Waits, "%s: the pass ran over it", again[i].Path)
	}
	leaving := map[int64][]store.GraphNearEdge{}
	for _, e := range near {
		assert.Equal(t, modelNear, e.Model)
		assert.NotEqual(t, e.From, e.To)
		assert.GreaterOrEqual(t, e.Score, float64(-1), "a cosine")
		assert.LessOrEqual(t, e.Score, float64(1))
		leaving[e.From] = append(leaving[e.From], e)
	}
	assert.Len(t, leaving[a], 2, "a → m and a → d")
	assert.Len(t, leaving[m], 2)
	assert.Len(t, leaving[d], 2, "every concept made has its edges")

	_, _, near, err = r.BundleGraph(t.Context(), b.ID, store.GraphOptions{Near: true, Model: modelSwitched})
	require.NoError(t, err)
	assert.Empty(t, near, "an edge of another identity is not answered")
	_, _, near, err = r.BundleGraph(t.Context(), b.ID, store.GraphOptions{Near: true})
	require.NoError(t, err)
	assert.Empty(t, near, "without an identity none is")
}
