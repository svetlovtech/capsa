package service

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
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

// graphFixture is a bundle of seven notes — hub links to b and c, a to hub,
// and d, e, f stand alone — and a task that links to hub, as a writer stored
// them.
func graphFixture(t *testing.T, svc *Service, slug string) {
	t.Helper()
	writer := &store.Token{Name: "test", Scopes: []string{store.ScopeWrite}}
	put := func(path, title string, links ...string) {
		_, _, err := svc.PutConcept(t.Context(), writer, slug, path, graphFile(title, links...))
		require.NoError(t, err, path)
	}
	put("notes/b", "B")
	put("notes/c", "C")
	put("notes/hub", "Hub", "b", "c")
	put("notes/a", "A", "hub")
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

// The map is the bundle's stars and lines: a concept's counts, a link by its
// two paths and its kind, an island counted, a task left to the board — and
// no text of a chunk anywhere in the answer.
func TestGraphIsABundlesStarsAndLines(t *testing.T) {
	svc, _ := newService(t, nil)
	graphFixture(t, svc, "ops")

	g, err := svc.Graph(t.Context(), &store.Token{Name: "test", Scopes: []string{store.ScopeRead}}, "ops", GraphOptions{})
	require.NoError(t, err)
	assert.Equal(t, "ops", g.Bundle)
	assert.Equal(t, 7, g.Total, "the notes, the task apart")
	assert.False(t, g.Truncated)
	assert.Equal(t, 0, g.LeftOut)
	assert.Equal(t, 1, g.Tasks)
	assert.Equal(t, 3, g.Islands, "d, e and f stand alone")
	assert.Len(t, g.Nodes, 7)
	assert.Equal(t, "notes/a", g.Nodes[0].Path, "in path order while the bundle fits")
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
	assert.Equal(t, 1, stars["notes/a"].LinksOut)
	assert.Equal(t, 1, stars["notes/b"].LinksIn)
	assert.Equal(t, 0, stars["notes/d"].Degree)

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

// A limit under the count ranks the bundle by degree and says what it left
// out: the most linked concept first, a tie in path order, the lines only
// within the view, and a link that leaves it a stub.
func TestGraphRanksByDegreeWhenCut(t *testing.T) {
	svc, _ := newService(t, nil)
	graphFixture(t, svc, "ops")
	reader := &store.Token{Name: "test", Scopes: []string{store.ScopeRead}}

	g, err := svc.Graph(t.Context(), reader, "ops", GraphOptions{Limit: 4})
	require.NoError(t, err)
	assert.Equal(t, 7, g.Total)
	assert.True(t, g.Truncated)
	assert.Equal(t, 3, g.LeftOut, "d, e and f: unlinked, they go first")
	paths := make([]string, 0, len(g.Nodes))
	for _, n := range g.Nodes {
		paths = append(paths, n.Path)
	}
	assert.Equal(t, []string{"notes/hub", "notes/a", "notes/b", "notes/c"}, paths)
	assert.Len(t, g.Links, 3, "every line is within the view")
	assert.Equal(t, 0, g.Islands)

	g, err = svc.Graph(t.Context(), reader, "ops", GraphOptions{Limit: 2})
	require.NoError(t, err)
	assert.Equal(t, 5, g.LeftOut)
	stars := byPath(g)
	assert.Len(t, g.Links, 1, "a → hub; b and c are left out")
	assert.Equal(t, 3, stars["notes/hub"].Stubs, "hub's links to b and to c, and the task's to hub, end in a stub")
	assert.Equal(t, 1, stars["notes/hub"].Degree)
	assert.Equal(t, 0, stars["notes/a"].Stubs)
}

// A bundle the token may not read answers ErrNoBundle, like an unknown one;
// its own is open.
func TestGraphKeepsAForeignBundleUnread(t *testing.T) {
	svc, repo := newService(t, nil)
	graphFixture(t, svc, "ops")
	graphFixture(t, svc, "beta")
	other, err := repo.GetBundle(t.Context(), "ops")
	require.NoError(t, err)
	restricted := &store.Token{Name: "test", Scopes: []string{store.ScopeAdmin}, BundleIDs: []string{other.ID}}

	_, err = svc.Graph(t.Context(), restricted, "beta", GraphOptions{})
	require.ErrorIs(t, err, ErrNoBundle)
	_, err = svc.Graph(t.Context(), &store.Token{Name: "test"}, "ghost", GraphOptions{})
	require.ErrorIs(t, err, ErrNoBundle)

	g, err := svc.Graph(t.Context(), restricted, "ops", GraphOptions{})
	require.NoError(t, err)
	assert.Equal(t, 7, g.Total)
}
