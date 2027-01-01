package service

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// lateWriter is a store where another way's write lands between an import's read and its writes. land is
// armed by the test; once, when the read of the bases has answered — the last read a file's way is
// decided by — it runs, before the first file is sent. Every call goes through to the store it wraps.
type lateWriter struct {
	store.Store
	land func(ctx context.Context)
	// landed says the other write ran.
	landed bool
}

func (w *lateWriter) ImportBases(ctx context.Context, conceptIDs []int64) (map[int64]store.ImportBase, error) {
	bases, err := w.Store.ImportBases(ctx, conceptIDs)
	if w.land != nil && !w.landed {
		w.landed = true
		w.land(ctx)
	}
	return bases, err
}

// importNote is the file of one note of a bundle an import fills: the name is its title and its text.
func importNote(name, text string) string {
	return "---\ntype: Note\ntitle: " + name + "\ndescription: A note of the bundle.\n---\n# " + name + "\n\n" + text + "\n"
}

// The import's three ways. The content of the last import is the base: a file that alone changed is
// stored, a concept that alone changed in capsa stands, and when both changed the file waits for Yes.
// A concept no import wrote is never taken from capsa.
func TestImportTakesAFileOnlyOverItsOwnLastWrite(t *testing.T) {
	var logs strings.Builder
	svc := New(teststore.Store(t), nil, slog.New(slog.NewTextHandler(&logs, nil)), Config{})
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

// An import stores no file over a write another way landed after its read. Every file is sent under the
// version the read saw, so the store refuses it: the file is left alone as the import leaves its own — a
// conflict when the file changed too, kept when it did not — the run goes on, and what the other way
// wrote stands. The exception is a concept that moved on to the file's own content: nothing is left to
// refuse, and the file counts unchanged.
func TestAnImportDoesNotStoreOverAWriteThatLandedAfterItsRead(t *testing.T) {
	for _, tt := range []struct {
		name string
		// files is the directory as the second import reads it: a changed b, a new c.
		files map[string]string
		// path and text are what the other way writes while the import runs.
		path, text string
		// version is what the concept stands at once the run is over.
		version int
		// want is the run's counts, the pending chunks and the lint apart.
		want ImportStats
	}{
		{
			name: "the file changed, and the concept after the read",
			files: map[string]string{
				"b.md": importNote("B", "Changed in the file."),
			},
			path: "b", text: "Changed in capsa.", version: 2,
			want: ImportStats{Concepts: 2, Unchanged: 1, Conflicts: 1, Complete: true},
		},
		{
			name:  "the file did not change, and the concept did after the read",
			files: nil,
			path:  "b", text: "Changed in capsa.", version: 2,
			want: ImportStats{Concepts: 2, Unchanged: 1, Kept: 1, Complete: true},
		},
		{
			name: "a path the read saw free was written after it",
			files: map[string]string{
				"c.md": importNote("C", "Text C."),
			},
			path: "c", text: "Written in capsa.", version: 1,
			want: ImportStats{Concepts: 3, Unchanged: 2, Conflicts: 1, Complete: true},
		},
		{
			// The one write the store does not refuse over a concept that moved on: its content is the
			// file's own, so there is nothing to write — answered as unchanged, counted as unchanged.
			name: "the file changed, and another way stored the file's own text after the read",
			files: map[string]string{
				"b.md": importNote("B", "Changed in the file."),
			},
			path: "b", text: "Changed in the file.", version: 2,
			want: ImportStats{Concepts: 2, Unchanged: 2, Complete: true},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var logs strings.Builder
			// landedErr is what the other write answered.
			var landedErr error
			w := &lateWriter{Store: teststore.Store(t)}
			svc := New(w, nil, slog.New(slog.NewTextHandler(&logs, nil)), Config{})
			root := writeFiles(t, map[string]string{
				"a.md": importNote("A", "Text A."), "b.md": importNote("B", "Text B."),
			})
			_, err := svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{})
			require.NoError(t, err)
			tok := token(t, svc, store.ScopeWrite)
			for rel, content := range tt.files {
				require.NoError(t, writeFile(root, rel, content))
			}
			w.land = func(ctx context.Context) {
				_, _, landedErr = svc.PutConcept(ctx, tok, "kb", tt.path, importNote(strings.ToUpper(tt.path), tt.text))
			}

			st, err := svc.ImportBundleWith(t.Context(), "import", root, "kb", ImportOptions{})
			require.NoError(t, err, "a file left alone is no failed import")
			require.True(t, w.landed, "the other write landed between the read and the writes")
			require.NoError(t, landedErr, "the other write landed")
			want := tt.want
			want.Pending = st.Pending
			assert.Equal(t, want, withoutLint(st))
			got, err := svc.GetConcept(t.Context(), tok, "kb", tt.path)
			require.NoError(t, err)
			assert.Equal(t, tt.version, got.Version)
			assert.Contains(t, got.Content, tt.text, "what the other way wrote stands")
			if tt.want.Conflicts > 0 {
				// A path alone is not quoted on the line; two, with the space between them, are.
				assert.Contains(t, logs.String(), fmt.Sprintf(`count=%d paths=[%s]`, tt.want.Conflicts, tt.path), "the file is named among those left alone")
			}
		})
	}
}
