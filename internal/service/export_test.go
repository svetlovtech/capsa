package service

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// writeBundleTo writes through an os.Root and generates the index: the metadata as frontmatter, the
// title (or the slug) as the heading, the concepts in path order, each linked by its title.
func TestWriteBundle(t *testing.T) {
	withMetadata := &store.Bundle{Slug: "kb", Title: "KB", Description: "The knowledge base", OKFVersion: "0.3"}
	rows := []store.ConceptContent{
		{ID: 1, Path: fixtureServicesChat, Content: "---\ntype: Service\n---\nchat\n"},
		{ID: 2, Path: "a", Content: "---\ntype: Note\n---\na\n"},
		{ID: 3, Path: "z", Content: "---\ntype: Note\ntitle: 'The [zero] case'\n---\nz\n"},
	}
	dir := filepath.Join(t.TempDir(), "out")
	require.NoError(t, writeBundleTo(t.Context(), dir, withMetadata, rows, nil))

	raw, err := os.ReadFile(filepath.Join(dir, "services", "chat.md"))
	require.NoError(t, err)
	assert.Equal(t, rows[0].Content, string(raw), "each concept exactly as stored")
	info, err := os.Stat(filepath.Join(dir, "services", "chat.md"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "export is plaintext: files private to the owner")

	index, err := os.ReadFile(filepath.Join(dir, fileNameIndex))
	require.NoError(t, err)
	assert.Equal(t, `---
okf_version: "0.3"
title: "KB"
description: "The knowledge base"
---

# KB

- [a](a.md)
- [chat](services/chat.md)
- [The \[zero\] case](z.md)
`, string(index), "the metadata as frontmatter, then the concepts in path order, titled as the bundle had them — a bracket in a title cannot break its link")

	// No metadata: no frontmatter, and the slug is the title.
	plain := filepath.Join(t.TempDir(), fixturePlain)
	require.NoError(t, writeBundleTo(t.Context(), plain, &store.Bundle{Slug: fixturePlain}, nil, nil))
	index, err = os.ReadFile(filepath.Join(plain, fileNameIndex))
	require.NoError(t, err)
	assert.Equal(t, "# plain\n\n", string(index))

	// A file where the bundle directory should go.
	inTheWay := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(inTheWay, []byte("x"), 0o600))
	err = writeBundleTo(t.Context(), inTheWay, withMetadata, rows, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "create bundle directory:")

	// A directory where a concept file should go.
	blocked := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(blocked, fileNameA), 0o755))
	err = writeBundleTo(t.Context(), blocked, withMetadata, rows, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "write a:")

	// The index itself cannot be written when a directory holds its name.
	require.NoError(t, os.MkdirAll(filepath.Join(blocked, fileNameIndex), 0o755))
	err = writeBundleTo(t.Context(), blocked, withMetadata, rows[:1], nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "write index.md:")
}

func TestWriteBundleEscapesIndexLinks(t *testing.T) {
	const content = "---\ntype: Note\ntitle: Runbook\n---\n# Runbook\n"
	for name, tc := range map[string]struct{ path, target string }{
		"spaces, fragment, parentheses and plus": {
			path:   "ops guide/run book (v2)#1+",
			target: "ops%20guide/run%20book%20%28v2%29%231%2B.md",
		},
		"unicode and a literal percent escape": {
			path:   "заметки/п%20",
			target: "%D0%B7%D0%B0%D0%BC%D0%B5%D1%82%D0%BA%D0%B8/%D0%BF%2520.md",
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			rows := []store.ConceptContent{{Path: tc.path, Content: content}}
			require.NoError(t, writeBundleTo(t.Context(), dir, &store.Bundle{Slug: "kb"}, rows, nil))
			index, err := os.ReadFile(filepath.Join(dir, fileNameIndex))
			require.NoError(t, err)
			assert.Equal(t, []string{"- [Runbook](" + tc.target + ")"}, linksOf(string(index)))

			resolved, inside := okf.ResolvePath("", tc.target)
			require.True(t, inside)
			assert.Equal(t, tc.path+".md", resolved)
			raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(resolved)))
			require.NoError(t, err)
			assert.Equal(t, content, string(raw))
		})
	}
}

// linksOf is the list of the `- [text](target)` lines of a markdown index.
// linksOf is every entry of an index.md by its link — the description an entry
// may carry after the link is not part of it; the export's entries carry none.
func linksOf(index string) []string {
	var out []string
	for line := range strings.SplitSeq(index, "\n") {
		if link, _, described := strings.Cut(line, " — "); described {
			line = link
		}
		if strings.HasPrefix(line, "- [") {
			out = append(out, line)
		}
	}
	return out
}

// The export's index.md links every concept by its title, as the bundle's own index does. It is
// regenerated, not stored — a reserved file is never a concept — so the links come in path order, and
// a hand-ordered index is not reproduced byte for byte: every link of the source is a link of the export.
func TestExportIndexLinksByTitle(t *testing.T) {
	svc, _ := newService(t, nil)
	src, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	_, err = svc.ImportBundle(t.Context(), "import", src, "smoke", false, false)
	require.NoError(t, err)
	out := t.TempDir()
	_, err = svc.ExportBundle(t.Context(), "smoke", out, false)
	require.NoError(t, err)

	source, err := os.ReadFile(filepath.Join(src, fileNameIndex))
	require.NoError(t, err)
	exported, err := os.ReadFile(filepath.Join(out, fileNameIndex))
	require.NoError(t, err)
	assert.Equal(t, []string{
		"- [Harbor Lighthouse](concepts/harbor-lighthouse.md)",
		"- [Telemetry pipeline](concepts/telemetry-pipeline.md)",
		"- [Rollout convention](concepts/deploys.md)",
	}, linksOf(string(source)))
	assert.ElementsMatch(t, linksOf(string(source)), linksOf(string(exported)), "title and target, every link")
	assert.Equal(t, []string{
		"- [Rollout convention](concepts/deploys.md)",
		"- [Harbor Lighthouse](concepts/harbor-lighthouse.md)",
		"- [Telemetry pipeline](concepts/telemetry-pipeline.md)",
	}, linksOf(string(exported)), "in path order")
	assert.Contains(t, string(exported), "- [Harbor Lighthouse](concepts/harbor-lighthouse.md)\n", "a title, not a path, is the link's text")
}

// The directory rule of an export (a mass write does not go into a directory that holds
// something else): a non-empty directory is refused with nothing written, unless overwrite is set —
// and then only the files of the same name are replaced. An unknown bundle is "not found" first.
func TestExportBundleRefusesANonEmptyDirectory(t *testing.T) {
	svc, _ := newService(t, nil)
	src, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	_, err = svc.ImportBundle(t.Context(), "import", src, "smoke", false, false)
	require.NoError(t, err)

	out := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(out, "keep.txt"), []byte("not capsa's\n"), 0o600))
	_, err = svc.ExportBundle(t.Context(), "smoke", out, false)
	require.ErrorIs(t, err, ErrDirNotEmpty)
	assert.Contains(t, err.Error(), "holds 1 entries and nothing was written")
	entries, err := os.ReadDir(out)
	require.NoError(t, err)
	require.Len(t, entries, 1, "nothing was written")
	assert.Equal(t, "keep.txt", entries[0].Name())

	_, err = svc.ExportBundle(t.Context(), "ghost", out, true)
	require.ErrorIs(t, err, ErrNoBundle, "the bundle is looked up first")

	n, err := svc.ExportBundle(t.Context(), "smoke", out, true)
	require.NoError(t, err)
	assert.Equal(t, 3, n)
	kept, err := os.ReadFile(filepath.Join(out, "keep.txt"))
	require.NoError(t, err)
	assert.Equal(t, "not capsa's\n", string(kept), "nothing else in the directory is touched")
	_, err = os.Stat(filepath.Join(out, "concepts", "deploys.md"))
	require.NoError(t, err)

	// An empty or a new directory needs no overwrite.
	_, err = svc.ExportBundle(t.Context(), "smoke", filepath.Join(out, "fresh"), false)
	assert.NoError(t, err)
}

// treeOf is a directory as a map: a file's relative path to its bytes, a
// directory's to nil — so that a directory left empty is a difference too.
func treeOf(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	require.NoError(t, filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == dir {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		if d.IsDir() {
			out[rel] = nil
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out[rel] = data
		return nil
	}))
	return out
}

// mtimesOf sets every file of the directory to one moment and returns the
// moments the files carry — what "not rewritten" is checked against.
func mtimesOf(t *testing.T, dir string) map[string]time.Time {
	t.Helper()
	old := time.Unix(1_000_000, 0)
	out := map[string]time.Time{}
	require.NoError(t, filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		require.NoError(t, os.Chtimes(p, old, old))
		info, err := os.Stat(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		out[rel] = info.ModTime()
		return nil
	}))
	return out
}

// modTime is when a file under dir was last written.
func modTime(t *testing.T, p string) time.Time {
	t.Helper()
	info, err := os.Stat(p)
	require.NoError(t, err)
	return info.ModTime()
}

// An export with a cursor brings an earlier export in step with the change feed: a concept the feed
// changed is written as it is stored now, a file with the same bytes is left alone (its time of
// modification stays), a deleted concept's file is removed, and the folder ends as a whole export writes it.
func TestExportBundleSince(t *testing.T) {
	svc, _ := newService(t, nil)
	src, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	_, err = svc.ImportBundle(t.Context(), "import", src, "smoke", false, false)
	require.NoError(t, err)
	writer := token(t, svc, store.ScopeWrite)

	// A whole export prints a cursor: the head, read before the files.
	mirror := t.TempDir()
	cursor, err := svc.FeedHead(t.Context(), "smoke")
	require.NoError(t, err)
	n, err := svc.ExportBundle(t.Context(), "smoke", mirror, false)
	require.NoError(t, err)
	require.Equal(t, 3, n)

	// Three changes through the tools' path: none names the whole bundle.
	_, _, err = svc.PutConcept(t.Context(), writer, "smoke", "notes/new", "---\ntype: Note\ntitle: 'The [new] one'\n---\nnew\n")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), writer, "smoke", "concepts/deploys", "---\ntype: Convention\ntitle: Deploys\nstatus: stable\n---\nA changed body.\n")
	require.NoError(t, err)
	_, err = svc.DeprecateConcept(t.Context(), writer, "smoke", "concepts/harbor-lighthouse", "")
	require.NoError(t, err)

	// The directory is not empty: the mirror's every run but its first asks
	// to write into it, as a whole export does.
	before := mtimesOf(t, mirror)
	d, err := svc.ExportBundleSince(t.Context(), "smoke", mirror, cursor, true)
	require.NoError(t, err)
	assert.Equal(t, cursor, d.Since)
	assert.Equal(t, 3, d.Changed)
	assert.Equal(t, 4, d.Written, "three concepts and index.md")
	assert.Zero(t, d.Removed)
	assert.False(t, d.Whole, "no row names the whole bundle")
	page, err := svc.Changes(t.Context(), writer, &d.Cursor, "smoke", 0)
	require.NoError(t, err)
	assert.Empty(t, page.Changes, "the new cursor is the head: nothing of the window is left")
	assert.Equal(t, before[filepath.Join("concepts", "telemetry-pipeline.md")], modTime(t, filepath.Join(mirror, "concepts", "telemetry-pipeline.md")), "a file with the same bytes is not rewritten")
	for _, rel := range []string{filepath.Join("concepts", "deploys.md"), filepath.Join("concepts", "harbor-lighthouse.md"), filepath.Join("notes", "new.md"), fileNameIndex} {
		assert.NotEqual(t, before[filepath.Base(rel)], modTime(t, filepath.Join(mirror, rel)), "%s is written", rel)
	}
	whole := t.TempDir()
	_, err = svc.ExportBundle(t.Context(), "smoke", whole, false)
	require.NoError(t, err)
	assert.Equal(t, treeOf(t, whole), treeOf(t, mirror), "the mirror is a whole export, byte for byte")
	got, err := os.ReadFile(filepath.Join(mirror, "notes", "new.md"))
	require.NoError(t, err)
	assert.Equal(t, "---\ntype: Note\ntitle: 'The [new] one'\n---\nnew\n", string(got), "as it is stored now")

	// Again from the same cursor — the directory is not empty, so overwrite is asked, as on any later
	// run of a mirror: the same bytes, nothing written; and from the new one: an empty window.
	still := mtimesOf(t, mirror)
	d, err = svc.ExportBundleSince(t.Context(), "smoke", mirror, cursor, true)
	require.NoError(t, err)
	assert.Equal(t, 3, d.Changed)
	assert.Zero(t, d.Written, "idempotent: nothing is written")
	assert.Zero(t, d.Removed)
	for rel, at := range still {
		assert.Equal(t, at, modTime(t, filepath.Join(mirror, rel)), "%s keeps its time", rel)
	}
	next := d.Cursor
	d, err = svc.ExportBundleSince(t.Context(), "smoke", mirror, next, true)
	require.NoError(t, err)
	assert.Equal(t, ExportDelta{Since: next, Cursor: next}, *d, "an empty window")

	// A delete: an import with --prune of the bundle without one concept an import gave; one changed
	// in capsa since, as deploys was, stays. The import's own row names the whole bundle, so every
	// concept is compared then; the deleted one has its file removed.
	pruned := writeFiles(t, nil)
	for rel, data := range treeOf(t, whole) {
		if data == nil || rel == filepath.Join("concepts", "telemetry-pipeline.md") {
			continue
		}
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(pruned, rel)), 0o750))
		require.NoError(t, os.WriteFile(filepath.Join(pruned, rel), data, 0o600))
	}
	_, err = svc.ImportBundle(t.Context(), "import", pruned, "smoke", true, false)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(mirror, "concepts", "only-here"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(mirror, "concepts", "only-here", "other.md"), []byte("not capsa's\n"), 0o600))
	d, err = svc.ExportBundleSince(t.Context(), "smoke", mirror, next, true)
	require.NoError(t, err)
	assert.Equal(t, next, d.Since)
	assert.Equal(t, 1, d.Changed, "the delete's row is the one change: the import's names no concept")
	assert.Equal(t, 1, d.Written, "index.md: two links fewer")
	assert.Equal(t, 1, d.Removed)
	assert.True(t, d.Whole, "the import's row names the whole bundle")
	_, err = os.Stat(filepath.Join(mirror, "concepts", "telemetry-pipeline.md"))
	require.ErrorIs(t, err, fs.ErrNotExist, "a deleted concept's file is removed")
	_, err = svc.GetConcept(t.Context(), writer, "smoke", "concepts/deploys")
	require.NoError(t, err, "a concept changed in capsa since its import stays under a prune")
	kept, err := os.ReadFile(filepath.Join(mirror, "concepts", "only-here", "other.md"))
	require.NoError(t, err)
	assert.Equal(t, "not capsa's\n", string(kept), "nothing else in the directory is touched")
	fresh := t.TempDir()
	_, err = svc.ExportBundle(t.Context(), "smoke", fresh, false)
	require.NoError(t, err)
	want := treeOf(t, fresh)
	want[filepath.Join("concepts", "only-here")] = nil
	want[filepath.Join("concepts", "only-here", "other.md")] = []byte("not capsa's\n")
	assert.Equal(t, want, treeOf(t, mirror), "and as a whole export again, around what is not capsa's")

	// The directory rule is the export's: not empty needs overwrite.
	_, err = svc.ExportBundleSince(t.Context(), "smoke", mirror, 0, false)
	require.ErrorIs(t, err, ErrDirNotEmpty)
	_, err = svc.ExportBundleSince(t.Context(), "ghost", t.TempDir(), 0, true)
	require.ErrorIs(t, err, ErrNoBundle, "the bundle is looked up first")

	// From the beginning: every concept the feed ever named is in the window — the first import's row
	// among them — and what a file holds that differs is written.
	for i := range 3 {
		_, _, err = svc.PutConcept(t.Context(), writer, "smoke", "notes/many", fmt.Sprintf("---\ntype: Note\n---\n%d\n", i))
		require.NoError(t, err)
	}
	d, err = svc.ExportBundleSince(t.Context(), "smoke", mirror, 0, true)
	require.NoError(t, err)
	assert.Equal(t, 5, d.Changed, "the three writes through the tools, the concept the prune deleted and the one written thrice: the same path is one concept, and an import's writes have no row of their own")
	assert.Equal(t, 2, d.Written, "the new concept and index.md")
	assert.Zero(t, d.Removed)
	assert.True(t, d.Whole)
	_, err = svc.ExportBundle(t.Context(), "smoke", fresh, true)
	require.NoError(t, err)
	want = treeOf(t, fresh)
	want[filepath.Join("concepts", "only-here")] = nil
	want[filepath.Join("concepts", "only-here", "other.md")] = []byte("not capsa's\n")
	assert.Equal(t, want, treeOf(t, mirror), "and as a whole export again, around what is not capsa's")
}

// The index an export with a cursor writes from the listing — the titles the concepts are stored
// under — is the one a whole export writes from the files: for plain, quoted, bracketed and missing titles alike.
func TestExportSinceIndexMatchesAWholeExport(t *testing.T) {
	svc, _ := newService(t, nil)
	src := writeFiles(t, map[string]string{
		fileNameIndex:          "---\nokf_version: \"0.3\"\ntitle: Ops\n---\n# Ops\n",
		fileNameA:              "---\ntype: Note\n---\nno title\n",
		"deep/b.md":            "---\ntype: Note\ntitle: 'The [zero] case'\n---\nb\n",
		"deep/c.md":            "---\ntype: Note\ntitle: \"Quoted, with a comma\"\n---\nc\n",
		"deep/d/deprecated.md": "---\ntype: Note\ntitle: Old\nstatus: deprecated\n---\nd\n",
		"tasks/open.md":        "---\ntype: Task\ntitle: An open task\nstatus: open\n---\nt\n",
		"tasks/stable.md":      "---\ntype: Task\ntitle: A task at stable\nstatus: stable\n---\ns\n",
	})
	_, err := svc.ImportBundle(t.Context(), "import", src, "titles", false, false)
	require.NoError(t, err)
	writer := token(t, svc, store.ScopeWrite)
	_, _, err = svc.PutConcept(t.Context(), writer, "titles", "deep/e", "---\ntype: Note\ntitle: '  Padded  '\n---\ne\n")
	require.NoError(t, err)

	whole, delta := t.TempDir(), t.TempDir()
	_, err = svc.ExportBundle(t.Context(), "titles", whole, false)
	require.NoError(t, err)
	d, err := svc.ExportBundleSince(t.Context(), "titles", delta, 0, false)
	require.NoError(t, err)
	assert.Equal(t, 8, d.Written, "seven concepts and index.md")
	assert.Equal(t, treeOf(t, whole), treeOf(t, delta), "a Task is exported at every status, and named in the index of either export")
	// A Task is exported at every status: its file carries the rank the import gave it, alike in either export.
	task, err := os.ReadFile(filepath.Join(delta, "tasks", "stable.md"))
	require.NoError(t, err)
	assert.Contains(t, string(task), "type: Task\n", "a Task stored at stable is a file of the export")
	assert.Contains(t, string(task), "title: A task at stable\nstatus: stable\n")
}
