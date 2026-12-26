package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

func basicMemoryBundle(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs("../../testdata/okf-v0.2")
	require.NoError(t, err)
	return dir
}

func TestBasicMemoryV02Lint(t *testing.T) {
	code, out := runArgs(t, cmdLint, flagDir, basicMemoryBundle(t))
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stdout, "9 files checked: 0 errors")
	assert.Contains(t, out.stdout, "OKF-I013", "the declared 0.2 version is recognized")
	t.Log(out.stdout)
}

func TestBasicMemoryV02RoundTrip(t *testing.T) {
	fixture := basicMemoryBundle(t)
	c := loadedCLI(t)
	t.Cleanup(c.close)
	const slug = "workshop"
	code, out := runArgs(t, cmdImport, flagDir, fixture, flagSlug, slug)
	require.Equal(t, exitOK, code, out.stderr)
	require.EqualValues(t, 5, mustJSON(t, out)["created"])

	svc, err := c.service()
	require.NoError(t, err)
	reader := &store.Token{Name: "reader", AllBundles: true, Scopes: []string{scopeRead}}
	found, err := svc.Search(t.Context(), reader, &service.Query{Text: "sidelight", Bundle: slug})
	require.NoError(t, err)
	require.Equal(t, modeFTS, found.Mode)
	require.Len(t, found.Hits, 1)
	require.Equal(t, "trials/footbridge-reading", found.Hits[0].Path)
	source, err := svc.GetConcept(t.Context(), reader, slug, found.Hits[0].Path)
	require.NoError(t, err)
	require.Len(t, source.Neighbors, 1)
	link := source.Neighbors[0]
	require.Equal(t, store.Neighbor{Path: "bench/canvas-hood", Title: "Canvas hood", Type: "note", Kind: "link", Out: true}, link)
	target, err := svc.GetConcept(t.Context(), reader, slug, link.Path)
	require.NoError(t, err)
	assert.Contains(t, target.Content, "The seam faces down.")
	assert.Contains(t, target.Neighbors, store.Neighbor{Path: "bench/glazed-tile", Title: "Glazed tile", Type: "reference", Kind: "link", Out: true})

	exported := t.TempDir()
	code, out = runArgs(t, cmdExport, flagSlug, slug, flagDir, exported)
	require.Equal(t, exitOK, code, out.stderr)
	for _, file := range []string{
		"bench/canvas-hood.md", "bench/glazed-tile.md", "bench/meter-dial.md",
		"trials/diffuser-trial.md", "trials/footbridge-reading.md",
	} {
		original, err := os.ReadFile(filepath.Join(fixture, file))
		require.NoError(t, err)
		copied, err := os.ReadFile(filepath.Join(exported, file))
		require.NoError(t, err)
		assert.Equal(t, original, copied, file)
	}
	index, err := os.ReadFile(filepath.Join(exported, "index.md"))
	require.NoError(t, err)
	assert.Contains(t, string(index), `okf_version: "0.2"`)
	assert.Contains(t, string(index), "[Footbridge reading](trials/footbridge-reading.md)")
	for _, file := range []string{"bench/index.md", "trials/index.md", "log.md"} {
		assert.NoFileExists(t, filepath.Join(exported, file))
	}
}
