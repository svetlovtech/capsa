package service

import (
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// importNote is the file of one note of a bundle an import fills: the name is its title and its text.
func importNote(name, text string) string {
	return "---\ntype: Note\ntitle: " + name + "\ndescription: A note of the bundle.\n---\n# " + name + "\n\n" + text + "\n"
}

// The import's three ways. The content of the last import is the base: a file that alone changed is
// stored, a concept that alone changed in capsa stands, and when both changed the file waits for Yes.
// A concept no import wrote is never taken from capsa.
func TestImportTakesAFileOnlyOverItsOwnLastWrite(t *testing.T) {
	var logs strings.Builder
	svc := New(store.New(testdb.New(t)), nil, slog.New(slog.NewTextHandler(&logs, nil)), Config{})
	root := writeFiles(t, map[string]string{
		"a.md": importNote("A", "Text A."), "b.md": importNote("B", "Text B."), "c.md": importNote("C", "Text C."),
		"d.md": importNote("D", "Text D."), "e.md": importNote("E", "Text E."),
	})
	st, err := svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{})
	require.NoError(t, err)
	assert.Equal(t, 5, st.Created)
	tok := token(t, svc, store.ScopeWrite)

	// a, b and e: changed in capsa. b and c: changed in the file. d: in neither.
	// f: written in capsa alone, and its file says another thing.
	for _, p := range []string{"a", "b", "e"} {
		_, _, err := svc.PutConcept(t.Context(), tok, "kb", p, importNote(strings.ToUpper(p), "Changed in capsa."))
		require.NoError(t, err)
	}
	_, _, err = svc.PutConcept(t.Context(), tok, "kb", "f", importNote("F", "Written in capsa."))
	require.NoError(t, err)
	require.NoError(t, writeFile(root, "b.md", importNote("B", "Changed in the file.")))
	require.NoError(t, writeFile(root, "c.md", importNote("C", "Changed in the file.")))
	require.NoError(t, writeFile(root, "f.md", importNote("F", "Changed in the file.")))

	st, err = svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{})
	require.NoError(t, err, "a conflict is no failed import")
	assert.Equal(t, ImportStats{Concepts: 6, Updated: 1, Unchanged: 1, Complete: true, Kept: 2, Conflicts: 2, Pending: st.Pending}, withoutLint(st))
	for p, want := range map[string]struct {
		version int
		text    string
	}{
		"a": {2, "Changed in capsa."}, // kept: what capsa holds stands
		"e": {2, "Changed in capsa."}, // kept: the file is still what the import stored
		"b": {2, "Changed in capsa."}, // a conflict: neither is taken
		"c": {2, "Changed in the file."},
		"d": {1, "Text D."},
		"f": {1, "Written in capsa."}, // no import wrote it: a conflict
	} {
		got, err := svc.GetConcept(t.Context(), tok, "kb", p)
		require.NoError(t, err)
		assert.Equal(t, want.version, got.Version, "%s", p)
		assert.Contains(t, got.Content, want.text, "%s", p)
	}
	named := logs.String()
	assert.Contains(t, named, "capsa: import left files alone")
	assert.Contains(t, named, `count=2 paths="[b f]"`, "the paths are named")
	assert.NotContains(t, named, "Text A.", "a log line carries a path, never a text")

	// Yes takes the files of a conflict; a concept that alone changed in capsa stands.
	st, err = svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{Yes: true})
	require.NoError(t, err)
	assert.Equal(t, ImportStats{Concepts: 6, Updated: 2, Unchanged: 2, Complete: true, Kept: 2, TakenConflicts: 2, Pending: st.Pending}, withoutLint(st))
	for p, want := range map[string]struct {
		version int
		text    string
	}{
		"a": {2, "Changed in capsa."},
		"e": {2, "Changed in capsa."},
		"b": {3, "Changed in the file."},
		"f": {2, "Changed in the file."},
	} {
		got, err := svc.GetConcept(t.Context(), tok, "kb", p)
		require.NoError(t, err)
		assert.Equal(t, want.version, got.Version, "%s", p)
		assert.Contains(t, got.Content, want.text, "%s", p)
	}
	assert.Contains(t, logs.String(), "import took files over what capsa changed")

	// Nothing moved since: no way but the unchanged one and the kept.
	st, err = svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{})
	require.NoError(t, err)
	assert.Equal(t, ImportStats{Concepts: 6, Unchanged: 4, Complete: true, Kept: 2, Pending: st.Pending}, withoutLint(st))
}

// wayOf by the base of the last import, for a file that differs from the stored concept: no version on
// record takes the file, a concept no import wrote is never taken from it, and an import's own write is
// what the two sides are measured from.
func TestWayOfDecidesByTheLastImport(t *testing.T) {
	base, stored, file := "base", "stored", "file"
	for _, tt := range []struct {
		name       string
		versions   int
		importHash string
		want       importWay
	}{
		{"nothing on record", 0, "", takeNoBase},
		{"no import wrote it", 1, "", conflict},
		{"the file alone changed", 2, stored, take},
		{"capsa alone changed", 2, file, keep},
		{"both changed", 3, base, conflict},
	} {
		assert.Equal(t, tt.want, wayOf(store.ImportBase{Versions: tt.versions, ImportHash: tt.importHash}, file, stored), tt.name)
	}
}
