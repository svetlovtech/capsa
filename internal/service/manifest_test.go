package service

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

// The manifest as an index.md states it: two fields mapped to the kinds of their edges, a read-only bundle.
const fixtureManifest = "x-capsa-links:\n  depends_on: depends-on\n  relates_to: related-to\nx-capsa-write: read_only\n"

var wantManifest = okf.Manifest{Links: map[string]string{"depends_on": "depends-on", "relates_to": "related-to"}, Write: okf.WriteReadOnly}

// manifestSvc is a service on the test server and a directory of one concept.
func manifestSvc(t *testing.T) (svc *Service, root string) {
	t.Helper()
	repo := store.New(testdb.New(t))
	svc = New(repo, nil, slog.New(slog.NewTextHandler(&strings.Builder{}, nil)), Config{})
	root = writeFiles(t, map[string]string{
		"notes/kept.md": "---\ntype: Note\ntitle: Kept\ndescription: A kept note.\ngenerated: { by: human:a, at: \"2026-06-20T00:00:00Z\" }\n---\n# Kept\n\nText.\n",
	})
	return svc, root
}

// withIndex is the directory with an index.md whose frontmatter carries manifest keys beside the bundle's own.
func withIndex(t *testing.T, root, manifest string) string {
	t.Helper()
	index := "---\nokf_version: \"0.3\"\ntitle: \"KB\"\ndescription: \"The knowledge base\"\n" + manifest + "---\n\n# KB\n\n- [Kept](notes/kept.md)\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, fileNameIndex), []byte(index), 0o600))
	return root
}

// An import keeps what index.md states of the bundle; an import whose file states nothing takes it
// away: the store says what the last import's file said.
func TestImportKeepsTheManifestOfIndexMd(t *testing.T) {
	svc, root := manifestSvc(t)
	_, err := svc.ImportBundleWith(t.Context(), "import", withIndex(t, root, fixtureManifest), "kb", ImportOptions{})
	require.NoError(t, err)
	m, err := svc.Manifest(t.Context(), "kb")
	require.NoError(t, err)
	assert.Equal(t, wantManifest, m, "the two keys as the file states them")
	assert.True(t, m.ReadOnly())

	// The unknown key beside them is not kept, and does not take them along.
	_, err = svc.ImportBundleWith(t.Context(), "import", withIndex(t, root, fixtureManifest+"x-capsa-search: hybrid\n"), "kb", ImportOptions{})
	require.NoError(t, err)
	m, err = svc.Manifest(t.Context(), "kb")
	require.NoError(t, err)
	assert.Equal(t, wantManifest, m, "a key capsa does not know is left out; the known ones are kept")

	_, err = svc.ImportBundleWith(t.Context(), "import", withIndex(t, root, ""), "kb", ImportOptions{})
	require.NoError(t, err)
	m, err = svc.Manifest(t.Context(), "kb")
	require.NoError(t, err)
	assert.True(t, m.IsDefault(), "a file without the keys leaves the bundle with the defaults")

	_, err = svc.Manifest(t.Context(), "no-such-bundle")
	require.ErrorIs(t, err, ErrNoBundle)
}

// An export writes the manifest into the index.md it makes, the keys sorted, so that import, export and
// import again carry the same manifest.
func TestExportCarriesTheManifestThroughImport(t *testing.T) {
	svc, root := manifestSvc(t)
	_, err := svc.ImportBundleWith(t.Context(), "import", withIndex(t, root, fixtureManifest), "kb", ImportOptions{})
	require.NoError(t, err)

	out := filepath.Join(t.TempDir(), "out")
	n, err := svc.ExportBundle(t.Context(), "kb", out, false)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	raw, err := os.ReadFile(filepath.Join(out, fileNameIndex))
	require.NoError(t, err)
	assert.Contains(t, string(raw), "---\nokf_version: \"0.3\"\ntitle: \"KB\"\ndescription: \"The knowledge base\"\n"+
		"x-capsa-links:\n  depends_on: depends-on\n  relates_to: related-to\nx-capsa-write: read_only\n---\n",
		"the bundle's own keys, then the manifest's in one shape")

	// The third import reads the exported file: without the keys in it, the bundle would go back to the defaults.
	_, err = svc.ImportBundleWith(t.Context(), "import", out, "kb", ImportOptions{})
	require.NoError(t, err)
	m, err := svc.Manifest(t.Context(), "kb")
	require.NoError(t, err)
	assert.Equal(t, wantManifest, m, "the third import reads what the first stored")

	// A bundle with the default manifest exports an index.md without a key of the prefix.
	_, err = svc.CreateBundle(t.Context(), "admin", "plain", "Plain", "No manifest")
	require.NoError(t, err)
	plain := filepath.Join(t.TempDir(), "plain")
	_, err = svc.ExportBundle(t.Context(), "plain", plain, false)
	require.NoError(t, err)
	raw, err = os.ReadFile(filepath.Join(plain, fileNameIndex))
	require.NoError(t, err)
	assert.NotContains(t, string(raw), okf.ManifestPrefix)
}

// A value of the wrong shape stores nothing: the bundle keeps the manifest it had, and the import's lint
// names the warning.
func TestImportOfAMalformedManifestStoresNothing(t *testing.T) {
	svc, root := manifestSvc(t)
	_, err := svc.ImportBundleWith(t.Context(), "import", withIndex(t, root, fixtureManifest), "kb", ImportOptions{})
	require.NoError(t, err)

	st, err := svc.ImportBundleWith(t.Context(), "import", withIndex(t, root, "x-capsa-links: depends-on\nx-capsa-write: read_only\n"), "kb", ImportOptions{})
	require.NoError(t, err, "a warning does not block the import")
	m, err := svc.Manifest(t.Context(), "kb")
	require.NoError(t, err)
	assert.Equal(t, wantManifest, m, "the bundle keeps what it had")
	assert.GreaterOrEqual(t, st.Lint.Warnings, 1)
	found := false
	for _, r := range st.Lint.TopRules {
		if r.ID == "CAPSA-W008" && r.Severity == okf.SeverityWarning {
			found = true
		}
	}
	assert.True(t, found, "the lint names the rule: %v", st.Lint.TopRules)
}

// A bundle made through a write was never imported: it has no manifest and answers the defaults.
func TestABundleMadeThroughAWriteHasNoManifest(t *testing.T) {
	svc, _ := manifestSvc(t)
	_, writer, err := svc.CreateToken(t.Context(), "admin", "agent", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	_, err = svc.CreateBundle(t.Context(), "admin", "made", "Made", "Through a write")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), writer, "made", "notes/x", "---\ntype: Note\ntitle: X\ndescription: A note.\n---\n# X\n\nText.\n")
	require.NoError(t, err)

	m, err := svc.Manifest(t.Context(), "made")
	require.NoError(t, err)
	assert.True(t, m.IsDefault(), "no mapping, writable")
	assert.False(t, m.ReadOnly())
	assert.Empty(t, m.Frontmatter(), "the defaults add no line to a generated index.md")
}

// A manifest stored before the journal's kind was capsa's own may still map a field to it. Read back the
// mapping is not there: no field makes the edge of a journal but x-capsa-task.
func TestAStoredManifestMapsNoFieldToTheJournalsKind(t *testing.T) {
	stored := json.RawMessage(`{"chunks":{"size":512},"manifest":{"links":{"about":"has_note","serves":"supports"}}}`)
	m := bundleManifest(&store.Bundle{Settings: stored})
	assert.Equal(t, okf.Manifest{Links: map[string]string{"serves": "supports"}}, m, "the other mapping stands")

	stored = json.RawMessage(`{"manifest":{"links":{"about":"has_note","x-capsa-task":"notes"}}}`)
	assert.True(t, bundleManifest(&store.Bundle{Settings: stored}).IsDefault(), "nothing left is no mapping")
}

// The same from a write and from the pass: with that mapping stored, a write of a concept whose field
// names a task makes no HAS_NOTE edge, and neither does the pass — the concept stays an ordinary one, and
// the task's delete is not its delete. A file's x-capsa-task makes its edge as ever.
func TestAStoredMappingToTheJournalsKindMakesNoEntry(t *testing.T) {
	f := newServiceFixture(t)
	writer := token(t, f.svc, store.ScopeWrite)
	_, err := f.svc.TaskCreate(t.Context(), writer, f.slug, TaskInput{Path: taskPathA, Title: "a", Body: "do a"})
	require.NoError(t, err)
	// The bundle's settings as an import kept them before the kind was reserved.
	b, err := f.svc.bundle(t.Context(), f.slug)
	require.NoError(t, err)
	settings, err := withManifest(b.Settings, json.RawMessage(`{"links":{"about":"has_note"}}`))
	require.NoError(t, err)
	_, err = f.repo.UpsertBundle(t.Context(), b.Slug, b.Title, b.Description, b.OKFVersion, settings, store.Unawaited())
	require.NoError(t, err)
	m, err := f.svc.Manifest(t.Context(), f.slug)
	require.NoError(t, err)
	assert.True(t, m.IsDefault(), "the mapping is read as none")

	_, _, err = f.svc.PutConcept(t.Context(), writer, f.slug, "notes/n", noteAbout("N", "about: /"+taskPathA+".md\n"))
	require.NoError(t, err)
	assert.Zero(t, f.notesOf(t, taskPathA), "the write makes no journal of a mapped field")
	_, _, err = f.svc.PutConcept(t.Context(), writer, f.slug, entryPathA, entryFile(taskPathA, "step one"))
	require.NoError(t, err)
	assert.Equal(t, 1, f.notesOf(t, taskPathA), "the entry alone, before the pass")

	_, err = f.svc.relinkBundle(t.Context(), f.slug)
	require.NoError(t, err)
	assert.Equal(t, 1, f.notesOf(t, taskPathA), "the pass neither: the entry alone stands behind the task")
}
