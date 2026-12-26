package service

import (
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
	"github.com/svetlovtech/capsa/okf"
)

// A field the manifest maps is an edge in the store, as a link is: an import and a write make it, the map and the
// neighbours carry its kind, and a value that is no concept is dangling to the linter and to the hygiene.

// aboutManifest maps `about` to the kind of the edge its value makes.
const aboutManifest = "x-capsa-links: { about: about }\n"

// noteAbout is a concept whose `about` field is about; "" for none.
func noteAbout(title, about string) string {
	return "---\ntype: Note\ntitle: " + title + "\ndescription: A note.\ngenerated: { by: human:a, at: \"2026-06-20T00:00:00Z\" }\n" +
		about + "---\n# " + title + "\n\nText.\n"
}

// mappedSvc is a service on the test server and a directory whose manifest maps `about`: a is about b, b about c,
// c about a concept nobody wrote. The import is done.
func mappedSvc(t *testing.T) (svc *Service, root string) {
	t.Helper()
	repo := teststore.Store(t)
	svc = New(repo, nil, slog.New(slog.NewTextHandler(&strings.Builder{}, nil)), Config{})
	root = writeFiles(t, map[string]string{
		"notes/a.md": noteAbout("A", "about: ./b.md\n"),
		"notes/b.md": noteAbout("B", "about: ./c.md\n"),
		"notes/c.md": noteAbout("C", "about: /notes/gone.md\n"),
	})
	_, err := svc.ImportBundleWith(t.Context(), "import", withIndex(t, root, aboutManifest), "kb", ImportOptions{})
	require.NoError(t, err)
	return svc, root
}

// graphLinks is what the map draws between the bundle's concepts.
func graphLinks(t *testing.T, svc *Service, slug string) []GraphLink {
	t.Helper()
	g, err := svc.Graph(t.Context(), &store.Token{Name: "cli"}, slug, GraphOptions{})
	require.NoError(t, err)
	return g.Links
}

// An import links the fields the manifest maps, each with its kind; a value that is no concept makes no edge.
func TestImportLinksTheFieldsTheManifestMaps(t *testing.T) {
	svc, root := mappedSvc(t)
	assert.Equal(t, []GraphLink{
		{From: "notes/a", To: "notes/b", Kind: "about"},
		{From: "notes/b", To: "notes/c", Kind: "about"},
	}, graphLinks(t, svc, "kb"), "gone.md is no concept of the bundle: no edge to it")

	v, err := svc.GetConcept(t.Context(), &store.Token{Name: "cli"}, "kb", "notes/a")
	require.NoError(t, err)
	assert.Equal(t, []store.Neighbor{{Path: "notes/b", Type: "Note", Title: "B", Kind: "about", Out: true}}, v.Neighbors, "memory_get answers the edge as a neighbour, with its kind")

	// Without the mapping the same files make no such edge.
	_, err = svc.ImportBundleWith(t.Context(), "import", withIndex(t, root, ""), "plain", ImportOptions{})
	require.NoError(t, err)
	assert.Empty(t, graphLinks(t, svc, "plain"))
}

// A write that changes a mapped field makes its edges again; a write that stores a concept a mapped value named
// links the concept that named it.
func TestAWriteRemakesTheEdgesOfAMappedField(t *testing.T) {
	svc, _ := mappedSvc(t)
	_, writer, err := svc.tokens.CreateToken(t.Context(), "admin", "agent", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), writer, "kb", "notes/a", noteAbout("A", "about: ./c.md\n"))
	require.NoError(t, err)
	assert.Equal(t, []GraphLink{
		{From: "notes/a", To: "notes/c", Kind: "about"},
		{From: "notes/b", To: "notes/c", Kind: "about"},
	}, graphLinks(t, svc, "kb"), "the edge to b is gone with the value that made it")

	_, _, err = svc.PutConcept(t.Context(), writer, "kb", "notes/gone", noteAbout("Gone", ""))
	require.NoError(t, err)
	assert.Equal(t, []GraphLink{
		{From: "notes/a", To: "notes/c", Kind: "about"},
		{From: "notes/b", To: "notes/c", Kind: "about"},
		{From: "notes/c", To: "notes/gone", Kind: "about"},
	}, graphLinks(t, svc, "kb"), "the value that named a missing concept is linked once it is stored")
}

// The relink pass makes the mapped edges again from the stored files: as many as the import made.
func TestTheRelinkPassMakesTheMappedEdges(t *testing.T) {
	svc, _ := mappedSvc(t)
	before := graphLinks(t, svc, "kb")
	bundles, edges, err := svc.RelinkAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, bundles)
	assert.Equal(t, len(before), edges, "one request a bundle, an edge a link made")
	assert.Equal(t, before, graphLinks(t, svc, "kb"))
}

// Over a stored bundle the linter names a mapped value that is no concept, and the hygiene counts it.
func TestAMappedValueThatIsNoConceptIsDangling(t *testing.T) {
	svc, _ := mappedSvc(t)
	rep, err := svc.LintBundleAs(t.Context(), "kb", okf.LintOptions{})
	require.NoError(t, err)
	var found []okf.Finding
	for _, f := range rep.Findings {
		if f.Rule == "CAPSA-W009" {
			found = append(found, f)
		}
	}
	require.Len(t, found, 1, "c alone names what is not a concept: %v", rep.Findings)
	assert.Equal(t, "notes/c.md", found[0].Path)
	assert.Equal(t, okf.SeverityWarning, found[0].Severity)
	assert.Contains(t, found[0].Message, `the field about names "/notes/gone.md"`)

	_, h, err := svc.LintHygieneAs(t.Context(), "kb")
	require.NoError(t, err)
	assert.Equal(t, 1, h.DanglingLinks)
	assert.Equal(t, []okf.MissingTarget{{Target: "notes/gone.md", References: 1, From: []okf.LinkPlace{{Path: "notes/c", Line: 6}}}}, h.MostWanted, "the target, and the concept and the line of the field that names it")
	assert.Zero(t, h.UnknownKeys, "a mapped field is a key capsa reads")
}
