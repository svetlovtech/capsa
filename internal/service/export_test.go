package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// writeBundle writes through an os.Root and generates the index: the
// metadata as frontmatter, the title (or the slug) as the heading, the
// concepts in path order, each linked by its title. What cannot be written
// is an error naming the step.
func TestWriteBundle(t *testing.T) {
	withMetadata := &store.Bundle{Slug: "kb", Title: "KB", Description: "The knowledge base", OKFVersion: "0.3"}
	rows := []store.ConceptContent{
		{ID: 1, Path: "services/chat", Content: "---\ntype: Service\n---\nchat\n"},
		{ID: 2, Path: "a", Content: "---\ntype: Note\n---\na\n"},
		{ID: 3, Path: "z", Content: "---\ntype: Note\ntitle: 'The [zero] case'\n---\nz\n"},
	}
	dir := filepath.Join(t.TempDir(), "out")
	require.NoError(t, writeBundle(dir, withMetadata, rows))

	raw, err := os.ReadFile(filepath.Join(dir, "services", "chat.md"))
	require.NoError(t, err)
	assert.Equal(t, rows[0].Content, string(raw), "each concept exactly as stored")
	info, err := os.Stat(filepath.Join(dir, "services", "chat.md"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "export is plaintext: files private to the owner")

	index, err := os.ReadFile(filepath.Join(dir, "index.md"))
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
	plain := filepath.Join(t.TempDir(), "plain")
	require.NoError(t, writeBundle(plain, &store.Bundle{Slug: "plain"}, nil))
	index, err = os.ReadFile(filepath.Join(plain, "index.md"))
	require.NoError(t, err)
	assert.Equal(t, "# plain\n\n", string(index))

	// A file where the bundle directory should go.
	inTheWay := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(inTheWay, []byte("x"), 0o600))
	err = writeBundle(inTheWay, withMetadata, rows)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "create bundle directory:")

	// A directory where a concept file should go.
	blocked := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(blocked, "a.md"), 0o755))
	err = writeBundle(blocked, withMetadata, rows)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "write a:")

	// The index itself cannot be written when a directory holds its name.
	require.NoError(t, os.MkdirAll(filepath.Join(blocked, "index.md"), 0o755))
	err = writeBundle(blocked, withMetadata, rows[:1])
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
			require.NoError(t, writeBundle(dir, &store.Bundle{Slug: "kb"}, rows))
			index, err := os.ReadFile(filepath.Join(dir, "index.md"))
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
func linksOf(index string) []string {
	var out []string
	for line := range strings.SplitSeq(index, "\n") {
		if strings.HasPrefix(line, "- [") {
			out = append(out, line)
		}
	}
	return out
}

// The export's index.md links every concept by its title, as the bundle's
// own index does. It is regenerated, not stored — a reserved file is never a
// concept — so the links come in path order, and a hand-ordered index is not
// reproduced byte for byte: every link of the source is a link of the
// export, in another order.
func TestExportIndexLinksByTitle(t *testing.T) {
	svc, _ := newService(t, nil)
	src, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	_, err = svc.ImportBundle(t.Context(), "import", src, "smoke", false, false)
	require.NoError(t, err)
	out := t.TempDir()
	_, err = svc.ExportBundle(t.Context(), "smoke", out, false)
	require.NoError(t, err)

	source, err := os.ReadFile(filepath.Join(src, "index.md"))
	require.NoError(t, err)
	exported, err := os.ReadFile(filepath.Join(out, "index.md"))
	require.NoError(t, err)
	assert.Equal(t, []string{
		"- [Harbor Lighthouse](concepts/harbor-lighthouse.md)",
		"- [Telemetry pipeline](concepts/telemetry-pipeline.md)",
		"- [Deploys](concepts/deploys.md)",
	}, linksOf(string(source)))
	assert.ElementsMatch(t, linksOf(string(source)), linksOf(string(exported)), "title and target, every link")
	assert.Equal(t, []string{
		"- [Deploys](concepts/deploys.md)",
		"- [Harbor Lighthouse](concepts/harbor-lighthouse.md)",
		"- [Telemetry pipeline](concepts/telemetry-pipeline.md)",
	}, linksOf(string(exported)), "in path order")
	assert.Contains(t, string(exported), "- [Harbor Lighthouse](concepts/harbor-lighthouse.md)\n", "a title, not a path, is the link's text")
}

// The directory rule of an export (rule 4: a mass write does not go into a
// directory that holds something else): a non-empty directory is refused
// with nothing written, unless overwrite is set — and then only the files
// of the same name are replaced. The bundle is looked up first: an unknown
// one is "not found", whatever the directory holds.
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
	assert.ErrorIs(t, err, ErrNoBundle, "the bundle is looked up first")

	n, err := svc.ExportBundle(t.Context(), "smoke", out, true)
	require.NoError(t, err)
	assert.Equal(t, 3, n)
	kept, err := os.ReadFile(filepath.Join(out, "keep.txt"))
	require.NoError(t, err)
	assert.Equal(t, "not capsa's\n", string(kept), "nothing else in the directory is touched")
	_, err = os.Stat(filepath.Join(out, "concepts", "deploys.md"))
	assert.NoError(t, err)

	// An empty or a new directory needs no overwrite.
	_, err = svc.ExportBundle(t.Context(), "smoke", filepath.Join(out, "fresh"), false)
	assert.NoError(t, err)
}
