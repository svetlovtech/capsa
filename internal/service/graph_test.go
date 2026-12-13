package service

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// graphSecret is a sentence of the fixture's bodies: the map carries no
// chunk's text, so it must not reach the answer.
const graphSecret = "zebra quasar 7f3a"

// graphFile is a concept of the map's fixture: a Note whose body carries the
// secret and links to the paths, by their file names in its own directory.
func graphFile(title string, links ...string) string {
	var file strings.Builder
	fmt.Fprintf(&file, "---\ntype: Note\ntitle: %s\n---\n# %s\n\n%s %s.\n\n", title, title, graphSecret, title)
	for _, l := range links {
		fmt.Fprintf(&file, "- [%s](%s.md)\n", l, l)
	}
	return file.String()
}

// graphFixture is a bundle of seven notes — hub links to b and c, a to hub, and d, e, f stand
// alone — and a task that links to hub, as a writer stored them.
func graphFixture(t *testing.T, svc *Service, slug string) {
	t.Helper()
	writer := &store.Token{Name: fixtureTest, Scopes: []string{store.ScopeWrite}}
	put := func(path, title string, links ...string) {
		_, _, err := svc.PutConcept(t.Context(), writer, slug, path, graphFile(title, links...))
		require.NoError(t, err, path)
	}
	put(notePathB, "B")
	put("notes/c", "C")
	put("notes/hub", "Hub", "b", "c")
	put(notePathA, "A", "hub")
	put("notes/d", "D")
	put("notes/e", "E")
	put("notes/f", "F")
	_, _, err := svc.PutConcept(t.Context(), writer, slug, "tasks/do", "---\ntype: Task\ntitle: Ship\nstatus: open\n---\n# Ship\n\nDo it, see [hub](../notes/hub.md).\n")
	require.NoError(t, err)
}

func byPath(g *Graph) map[string]GraphNode {
	out := make(map[string]GraphNode, len(g.Nodes))
	for i := range g.Nodes {
		out[g.Nodes[i].Path] = g.Nodes[i]
	}
	return out
}

// The map is the bundle's stars and lines: a concept's counts, a link by its two paths and its
// kind, an island counted, a task left to the board — and no text of a chunk anywhere in the answer.
func TestGraphIsABundlesStarsAndLines(t *testing.T) {
	svc, _ := newService(t, nil)
	graphFixture(t, svc, "ops")

	g, err := svc.Graph(t.Context(), &store.Token{Name: fixtureTest, Scopes: []string{store.ScopeRead}}, "ops", GraphOptions{})
	require.NoError(t, err)
	assert.Equal(t, "ops", g.Bundle)
	assert.Equal(t, 7, g.Total, "the notes, the task apart")
	assert.False(t, g.Truncated)
	assert.Equal(t, 0, g.LeftOut)
	assert.Equal(t, 1, g.Tasks)
	assert.Equal(t, 3, g.Islands, "d, e and f stand alone")
	assert.Len(t, g.Nodes, 7)
	assert.Equal(t, notePathA, g.Nodes[0].Path, "in path order while the bundle fits")
	assert.Len(t, g.Links, 3)

	stars := byPath(g)
	hub := stars["notes/hub"]
	assert.Equal(t, "Hub", hub.Title)
	assert.Equal(t, "Note", hub.Type)
	assert.Equal(t, "stable", hub.Status)
	assert.Equal(t, 1, hub.Chunks)
	assert.Equal(t, 1, hub.LinksIn)
	assert.Equal(t, 2, hub.LinksOut)
	assert.Equal(t, 3, hub.Degree)
	// The task's link to hub has one end outside the view: a stub on hub.
	assert.Equal(t, 1, hub.Stubs)
	assert.Equal(t, 1, hub.Version)
	assert.False(t, hub.UpdatedAt.IsZero())
	assert.Equal(t, 1, stars[notePathA].LinksOut)
	assert.Equal(t, 1, stars[notePathB].LinksIn)
	assert.Equal(t, 0, stars["notes/d"].Degree)

	// The lines are in path order too, by their ends — not in the order the
	// engine returned its edges in.
	ends := make([]string, 0, len(g.Links))
	for _, l := range g.Links {
		ends = append(ends, l.From+" → "+l.To)
	}
	assert.Equal(t, []string{"notes/a → notes/hub", "notes/hub → notes/b", "notes/hub → notes/c"}, ends)
	lines := make(map[string]GraphLink, len(g.Links))
	for _, l := range g.Links {
		lines[l.From+" → "+l.To] = l
	}
	assert.Contains(t, lines, "notes/hub → notes/b")
	assert.Contains(t, lines, "notes/hub → notes/c")
	assert.Contains(t, lines, "notes/a → notes/hub")
	assert.NotEmpty(t, lines["notes/a → notes/hub"].Kind)

	raw, err := json.Marshal(g)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), graphSecret, "a node carries no chunk's text")
}

// A limit under the count ranks the bundle by degree and says what it left out: the most linked
// concept first, a tie in path order, the lines only within the view, and a link that leaves it a stub.
func TestGraphRanksByDegreeWhenCut(t *testing.T) {
	svc, _ := newService(t, nil)
	graphFixture(t, svc, "ops")
	reader := &store.Token{Name: fixtureTest, Scopes: []string{store.ScopeRead}}

	g, err := svc.Graph(t.Context(), reader, "ops", GraphOptions{Limit: 4})
	require.NoError(t, err)
	assert.Equal(t, 7, g.Total)
	assert.True(t, g.Truncated)
	assert.Equal(t, 3, g.LeftOut, "d, e and f: unlinked, they go first")
	paths := make([]string, 0, len(g.Nodes))
	for _, n := range g.Nodes {
		paths = append(paths, n.Path)
	}
	assert.Equal(t, []string{"notes/hub", notePathA, notePathB, "notes/c"}, paths)
	assert.Len(t, g.Links, 3, "every line is within the view")
	assert.Equal(t, 0, g.Islands)

	g, err = svc.Graph(t.Context(), reader, "ops", GraphOptions{Limit: 2})
	require.NoError(t, err)
	assert.Equal(t, 5, g.LeftOut)
	stars := byPath(g)
	assert.Len(t, g.Links, 1, "a → hub; b and c are left out")
	assert.Equal(t, 3, stars["notes/hub"].Stubs, "hub's links to b and to c, and the task's to hub, end in a stub")
	assert.Equal(t, 1, stars["notes/hub"].Degree)
	assert.Equal(t, 0, stars[notePathA].Stubs)
}

// A bundle the token may not read answers ErrNoBundle, like an unknown one;
// its own is open.
func TestGraphKeepsAForeignBundleUnread(t *testing.T) {
	svc, repo := newService(t, nil)
	graphFixture(t, svc, "ops")
	graphFixture(t, svc, "beta")
	other, err := repo.GetBundle(t.Context(), "ops")
	require.NoError(t, err)
	restricted := &store.Token{Name: fixtureTest, Scopes: []string{store.ScopeAdmin}, BundleIDs: []string{other.ID}}

	_, err = svc.Graph(t.Context(), restricted, "beta", GraphOptions{})
	require.ErrorIs(t, err, ErrNoBundle)
	_, err = svc.Graph(t.Context(), &store.Token{Name: fixtureTest}, "ghost", GraphOptions{})
	require.ErrorIs(t, err, ErrNoBundle)

	g, err := svc.Graph(t.Context(), restricted, "ops", GraphOptions{})
	require.NoError(t, err)
	assert.Equal(t, 7, g.Total)
}

// starPaths is the stars of a view, in its order.
func starPaths(g *Graph) []string {
	out := make([]string, 0, len(g.Nodes))
	for i := range g.Nodes {
		out = append(out, g.Nodes[i].Path)
	}
	return out
}

// A link from a task does not lift a note over an unlinked one when the map is cut: the rank is
// the links among the concepts the map draws, and a task is not one of them.
func TestGraphRanksByTheLinksItDraws(t *testing.T) {
	svc, _ := newService(t, nil)
	writer := &store.Token{Name: fixtureTest, Scopes: []string{store.ScopeWrite}}
	put := func(path, file string) {
		_, _, err := svc.PutConcept(t.Context(), writer, "ops", path, file)
		require.NoError(t, err, path)
	}
	put(notePathB, graphFile("B"))
	put("notes/z", graphFile("Z"))
	put("tasks/do", "---\ntype: Task\ntitle: Ship\nstatus: open\n---\n# Ship\n\nDo it, see [z](../notes/z.md).\n")
	reader := &store.Token{Name: fixtureTest, Scopes: []string{store.ScopeRead}}

	g, err := svc.Graph(t.Context(), reader, "ops", GraphOptions{})
	require.NoError(t, err)
	assert.Equal(t, 2, g.Total)
	assert.Empty(t, g.Links)
	stars := byPath(g)
	assert.Equal(t, 0, stars["notes/z"].Degree, "a task's link is a stub, not a line")
	assert.Equal(t, 1, stars["notes/z"].Stubs)

	// Cut to one star: z is linked only by the task and b by nobody — a tie,
	// and the path decides. The store's own counts would have kept z.
	g, err = svc.Graph(t.Context(), reader, "ops", GraphOptions{Limit: 1})
	require.NoError(t, err)
	assert.Equal(t, []string{notePathB}, starPaths(g))
	assert.Equal(t, 1, g.LeftOut)
}

// A concept that is neither a task nor current nor deprecated is not a star and is not counted:
// the map draws draft, stable and deprecated alone, and its links end in a stub on the other star.
func TestGraphLeavesAnUnknownStatusOut(t *testing.T) {
	svc, _ := newService(t, nil)
	writer := &store.Token{Name: fixtureTest, Scopes: []string{store.ScopeWrite}}
	put := func(path, file string) {
		_, _, err := svc.PutConcept(t.Context(), writer, "ops", path, file)
		require.NoError(t, err, path)
	}
	put(notePathA, "---\ntype: Note\ntitle: A\nstatus: archived\n---\n# A\n\nThe body of a.\n")
	put(notePathB, graphFile("B", "a"))
	put("notes/d", "---\ntype: Note\ntitle: D\nstatus: draft\n---\n# D\n\nThe body of d.\n")
	put("notes/g", "---\ntype: Note\ntitle: G\nstatus: deprecated\nsuperseded_by: notes/b\n---\n# G\n\nThe body of g.\n")

	// Whole, and cut to two of the three: a is in neither, and its link to b lifts b over nobody —
	// a is not a star, so the rank of b is zero and the path decides.
	want := []string{notePathB, "notes/d", "notes/g"}
	for _, limit := range []int{0, 2} {
		g, err := svc.Graph(t.Context(), &store.Token{Name: fixtureTest, Scopes: []string{store.ScopeRead}}, "ops", GraphOptions{Limit: limit})
		require.NoError(t, err)
		keep := 3
		if limit > 0 {
			keep = limit
		}
		assert.Equal(t, 3, g.Total, "limit %d: b, d and g — a is of a status the map does not draw", limit)
		assert.Equal(t, 0, g.Tasks, "limit %d", limit)
		assert.Equal(t, 3-keep, g.LeftOut, "limit %d", limit)
		assert.Equal(t, want[:keep], starPaths(g), "limit %d: in path order, nobody being linked", limit)
		assert.Equal(t, 0, byPath(g)[notePathB].Degree, "limit %d", limit)
		assert.Empty(t, g.Links, "limit %d: no link has two drawn ends", limit)
	}
	g, err := svc.Graph(t.Context(), &store.Token{Name: fixtureTest, Scopes: []string{store.ScopeRead}}, "ops", GraphOptions{})
	require.NoError(t, err)
	assert.Equal(t, 1, byPath(g)[notePathB].Stubs, "b's link to a ends in a stub")
}

// Asked for the near edges, the map answers in the read of its stars those the configured identity made
// between two stars it draws — in path order, each with its score — and how many of the drawn concepts
// wait for the pass: all of them before it, none after. They are no link: the lines and the islands are
// the same, and a limit leaves out an edge with an end outside the view. Not asked for, the answer
// carries neither.
func TestGraphAnswersTheNearEdgesWhenAsked(t *testing.T) {
	svc, _ := newService(t, embedtest.NewFake(1024))
	graphFixture(t, svc, "ops")
	reader := &store.Token{Name: fixtureTest, Scopes: []string{store.ScopeRead}}
	drawn := map[string]bool{notePathA: true, notePathB: true, "notes/c": true, "notes/hub": true, "notes/d": true, "notes/e": true, "notes/f": true}

	// Before the pass every drawn concept waits, and there is no edge.
	g, err := svc.Graph(t.Context(), reader, "ops", GraphOptions{Near: true})
	require.NoError(t, err)
	assert.Empty(t, g.Near)
	assert.Equal(t, 7, g.NearPending, "the notes wait; the task is not drawn and is not counted")

	_, err = svc.IndexPass(t.Context(), 256)
	require.NoError(t, err)
	_, err = svc.NearPassAll(t.Context(), 256)
	require.NoError(t, err)

	g, err = svc.Graph(t.Context(), reader, "ops", GraphOptions{Near: true})
	require.NoError(t, err)
	assert.Equal(t, 0, g.NearPending, "the pass ran over every concept")
	require.NotEmpty(t, g.Near, "the provider's vectors make edges")
	leaving := map[string]int{}
	previous := ""
	for _, e := range g.Near {
		assert.True(t, drawn[e.From] && drawn[e.To], "an edge joins two stars the map draws: %s → %s", e.From, e.To)
		assert.NotEqual(t, e.From, e.To)
		assert.GreaterOrEqual(t, e.Score, float64(-1), "a cosine")
		assert.LessOrEqual(t, e.Score, float64(1))
		assert.LessOrEqual(t, previous, e.From+" "+e.To, "in path order, by their ends")
		previous = e.From + " " + e.To
		leaving[e.From]++
	}
	for from, n := range leaving {
		assert.LessOrEqual(t, n, 3, "%s keeps three edges at most", from)
	}

	plain, err := svc.Graph(t.Context(), reader, "ops", GraphOptions{})
	require.NoError(t, err)
	assert.Equal(t, plain.Links, g.Links, "the links are the same lines")
	assert.Equal(t, plain.Islands, g.Islands, "a near edge makes no island fewer")
	assert.Nil(t, plain.Near)
	assert.Equal(t, 0, plain.NearPending)
	raw, err := json.Marshal(plain)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), `"near`, "not asked for, not answered")

	// Cut to four stars: an edge is drawn only between two of them.
	g, err = svc.Graph(t.Context(), reader, "ops", GraphOptions{Limit: 4, Near: true})
	require.NoError(t, err)
	assert.Equal(t, []string{"notes/hub", notePathA, notePathB, "notes/c"}, starPaths(g))
	inView := map[string]bool{}
	for _, p := range starPaths(g) {
		inView[p] = true
	}
	for _, e := range g.Near {
		assert.True(t, inView[e.From] && inView[e.To], "limit 4: an edge joins two drawn stars: %s → %s", e.From, e.To)
	}

	// A changed write makes its concept wait again, and its edges go with the write.
	writer := &store.Token{Name: fixtureTest, Scopes: []string{store.ScopeWrite}}
	_, _, err = svc.PutConcept(t.Context(), writer, "ops", "notes/d", graphFile("D", "again"))
	require.NoError(t, err)
	g, err = svc.Graph(t.Context(), reader, "ops", GraphOptions{Near: true})
	require.NoError(t, err)
	assert.Positive(t, g.NearPending, "a star waits for the pass again")
	for _, e := range g.Near {
		assert.NotEqual(t, "notes/d", e.From)
		assert.NotEqual(t, "notes/d", e.To)
	}
}

// The near edges are asked through the same read as the stars: a bundle the token may not read answers
// ErrNoBundle, like an unknown one, and its own answers them.
func TestGraphKeepsAForeignBundleUnreadWhenNearIsAsked(t *testing.T) {
	svc, repo := newService(t, embedtest.NewFake(1024))
	graphFixture(t, svc, "ops")
	graphFixture(t, svc, "beta")
	other, err := repo.GetBundle(t.Context(), "ops")
	require.NoError(t, err)
	restricted := &store.Token{Name: fixtureTest, Scopes: []string{store.ScopeAdmin}, BundleIDs: []string{other.ID}}

	_, err = svc.Graph(t.Context(), restricted, "beta", GraphOptions{Near: true})
	require.ErrorIs(t, err, ErrNoBundle)
	_, err = svc.Graph(t.Context(), restricted, "ghost", GraphOptions{Near: true})
	require.ErrorIs(t, err, ErrNoBundle)

	_, err = svc.IndexPass(t.Context(), 256)
	require.NoError(t, err)
	_, err = svc.NearPassAll(t.Context(), 256)
	require.NoError(t, err)
	g, err := svc.Graph(t.Context(), restricted, "ops", GraphOptions{Near: true})
	require.NoError(t, err)
	assert.Equal(t, 7, g.Total)
	assert.Equal(t, 0, g.NearPending)
	require.NotEmpty(t, g.Near)
}

// An edge the store answers twice is one line, one degree and one stub: the edges are deduped once, before
// the ranking and the lines walk them.
func TestGraphCountsADoubledEdgeOnce(t *testing.T) {
	hub, b, task := int64(1), int64(2), int64(3)
	nodes := []store.GraphNode{
		{ID: hub, Path: "notes/hub", Type: "Note", Status: "stable"},
		{ID: b, Path: "notes/b", Type: "Note", Status: "stable"},
		{ID: task, Path: "tasks/do", Type: okf.TaskType, Status: "open"},
	}
	edge := store.GraphLink{From: hub, To: b, Kind: "link"}
	leaving := store.GraphLink{From: b, To: task, Kind: "link"}

	g := graphOf("ops", nodes, []store.GraphLink{edge, leaving, edge, leaving, edge}, nil, defaultGraphNodes)

	assert.Equal(t, []GraphLink{{From: "notes/hub", To: "notes/b", Kind: "link"}}, g.Links)
	stars := byPath(g)
	assert.Equal(t, 1, stars["notes/hub"].Degree)
	assert.Equal(t, 1, stars["notes/b"].LinksIn)
	assert.Equal(t, 1, stars["notes/b"].Stubs, "the edge to the task leaves the view: one stub")
	assert.Equal(t, 0, stars["notes/hub"].Stubs)
	assert.Equal(t, 2, g.Total)
	assert.Equal(t, 1, g.Tasks)
	assert.Equal(t, 0, g.Islands)

	// Under a limit of one the two tie at a link each, and path order draws the first: alone, an island.
	cut := graphOf("ops", nodes, []store.GraphLink{edge, edge, leaving}, nil, 1)
	assert.Equal(t, []string{"notes/b"}, starPaths(cut))
	assert.Empty(t, cut.Links)
	assert.Equal(t, 1, cut.LeftOut)
	assert.True(t, cut.Truncated)
	assert.Equal(t, 0, cut.Islands, "its edge to the task is a stub, so it is not an island")
}
