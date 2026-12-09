package okf

import (
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writeBundle lays out a bundle on disk from path → content ("" = directory).
func writeBundle(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if content == "" {
			require.NoError(t, os.MkdirAll(p, 0o755))
			continue
		}
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
	}
	return root
}

func TestScanBundle(t *testing.T) {
	root := writeBundle(t, map[string]string{
		indexName:               "---\nokf_version: \"0.3\"\ntitle: Ops\n---\n# Ops\n- [chat](./services/chat.md)\n",
		logName:                 "# Update Log\n",
		readmeName:              "not a concept: no frontmatter\n",
		"NOTES.md":              "---\ntitle: no type either\n---\n",
		".hidden/skip.md":       fmTypeXDoc,
		"services/chat.md":      "---\ntype: Service\ntitle: chat\n---\nSee [joy](/services/joy.md) and [assets](/images/pic.png).\n",
		joyPath:                 "---\ntype: Service\ntitle: joy\nstatus: deprecated\nsuperseded_by: /services/chat.md\n---\n",
		"services/index.md":     "# Services\n",
		"images/pic.png":        "png",
		"references/run.sh":     "#!/bin/sh\n",
		"conventions/layout.md": "---\ntype: Convention\nresource: /services/chat.md\nsources:\n  - resource: ./layout.md\n  - resource: https://example.com\n---\n",
	})
	b, err := ScanBundle(root)
	require.NoError(t, err)
	assert.Equal(t, "0.3", b.Version)
	assert.Equal(t, "Ops", b.Title)
	assert.Equal(t, []string{"images/pic.png", "references/run.sh"}, b.Assets)
	ids := make([]string, 0, len(b.Concepts))
	for _, c := range b.Concepts {
		ids = append(ids, c.ID)
	}
	assert.Equal(t, []string{"conventions/layout", chatPath, joyLink}, ids,
		"reserved files, dot-paths and .md files without a type are not concepts")
	assert.Equal(t, servicesDir, b.Concepts[1].Dir)

	// A malformed concept is a bundle error, not a skip.
	broken := writeBundle(t, map[string]string{"bad.md": fmBadType})
	_, err = ScanBundle(broken)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "bad.md")
}

func TestEdges(t *testing.T) {
	root := writeBundle(t, map[string]string{
		"services/chat.md": "---\ntype: Service\n---\n[joy](/services/joy.md), [missing](/nope.md), [asset](/pic.png), [ext](https://x.y)\n[ref]: ./joy.md\n",
		joyPath:            "---\ntype: Service\nstatus: deprecated\nsuperseded_by: /services/chat.md\n---\n",
		"ops/deploy.md":    "---\ntype: Playbook\nresource: /services/joy.md\nsources:\n  - resource: /services/chat.md\n  - resource: all queries in project X\n---\n",
		"pic.png":          "png",
	})
	b, err := ScanBundle(root)
	require.NoError(t, err)
	assert.ElementsMatch(t, []Edge{
		{From: chatPath, To: joyLink, Kind: EdgeLink},
		{From: joyLink, To: chatPath, Kind: EdgeSupersededBy},
		{From: "ops/deploy", To: joyLink, Kind: EdgeResource},
		{From: "ops/deploy", To: chatPath, Kind: EdgeSource},
	}, b.Edges(), "broken links, assets, URLs and scope descriptors are not edges")
}

// A field the manifest maps is an edge: the scan reads the mapping out of the root index.md.
func TestEdgesOfMappedFields(t *testing.T) {
	notes := map[string]string{
		"a.md":     "---\ntype: Note\nclasses: [c.md, sub/b.md]\n---\n",
		"sub/b.md": "---\ntype: Note\nabout: ../c\n---\n",
		"c.md":     "---\ntype: Note\nabout: /nope.md\n---\n",
		"d.md":     "---\ntype: Note\nabout: \"\"\nclasses: []\n---\n",
	}
	manifest := string(index("okf_version: \"0.3\"\nx-capsa-links: { about: about, classes: instance_of }\n"))
	b, err := ScanBundle(writeBundle(t, withIndex(notes, manifest)))
	require.NoError(t, err)
	assert.Equal(t, Manifest{Links: map[string]string{"about": "about", "classes": "instance_of"}}, b.Manifest)
	assert.ElementsMatch(t, []Edge{
		{From: "a", To: "c", Kind: "instance_of"},
		{From: "a", To: "sub/b", Kind: "instance_of"},
		{From: "sub/b", To: "c", Kind: "about"},
	}, b.Edges(), "a value that is not a concept of the bundle, and an empty value, make no edge")

	// Without a mapping the same fields make no edge.
	plain, err := ScanBundle(writeBundle(t, withIndex(notes, string(index("okf_version: \"0.3\"\n")))))
	require.NoError(t, err)
	assert.True(t, plain.Manifest.IsDefault())
	assert.Empty(t, plain.Edges())

	// A manifest of the wrong shape gives the bundle no mapping.
	wrong, err := ScanBundle(writeBundle(t, withIndex(notes, string(index("x-capsa-links:\n  about: about\n  owner: 3\n")))))
	require.NoError(t, err)
	assert.True(t, wrong.Manifest.IsDefault())
	assert.Empty(t, wrong.Edges())
}

// withIndex is files under a bundle root's index.md.
func withIndex(files map[string]string, fm string) map[string]string {
	out := make(map[string]string, len(files)+1)
	maps.Copy(out, files)
	out[indexName] = fm
	return out
}

// MappedEdges is the same edges for a concept parsed alone, as a write hands it to the store.
func TestMappedEdges(t *testing.T) {
	c, err := ParseConcept("notes/a", "notes", []byte("---\ntype: Note\nabout: b\nclasses: [./c.md, /d.md, https://x.y, \"\"]\n---\n"))
	require.NoError(t, err)
	links := map[string]string{"about": "about", "classes": "instance_of", "x-none": "none"}
	assert.Equal(t, []Edge{
		{From: "notes/a", To: "notes/b", Kind: "about"},
		{From: "notes/a", To: "notes/c", Kind: "instance_of"},
		{From: "notes/a", To: "d", Kind: "instance_of"},
	}, c.MappedEdges(links), "the fields in name order; an external or an empty value names nothing")
	assert.Empty(t, c.MappedEdges(nil))
	assert.Empty(t, parsedConcept(t, "---\ntype: Note\nabout: { path: b }\n---\n").MappedEdges(links), "only a string and a list of strings name anything")
}

func parsedConcept(t *testing.T, content string) *Concept {
	t.Helper()
	c, err := ParseConcept("x", "", []byte(content))
	require.NoError(t, err)
	return c
}

// A symbolic link under the root is a way out of the bundle: it is skipped and listed, never followed, while the root itself may be a link.
func TestScanBundleSkipsSymlinks(t *testing.T) {
	base := t.TempDir()
	canonical := filepath.Join(base, "real")
	outside := filepath.Join(base, "outside")
	for _, d := range []string{filepath.Join(canonical, "ops"), outside} {
		require.NoError(t, os.MkdirAll(d, 0o750))
	}
	write := func(p, content string) {
		require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
	}
	write(filepath.Join(canonical, "ops", "deploy.md"), "---\ntype: Playbook\n---\nЧерез ansible\n")
	write(filepath.Join(outside, "secret.md"), "---\ntype: Fact\n---\nСекрет снаружи\n")
	require.NoError(t, os.Symlink(filepath.Join(outside, "secret.md"), filepath.Join(canonical, "link.md")))
	require.NoError(t, os.Symlink(outside, filepath.Join(canonical, "ext")))
	link := filepath.Join(base, "link-root")
	require.NoError(t, os.Symlink(canonical, link))

	b, err := ScanBundle(link) // through a link at the root
	require.NoError(t, err)
	require.Len(t, b.Concepts, 1)
	assert.Equal(t, "ops/deploy", b.Concepts[0].ID)
	assert.ElementsMatch(t, []string{"ext", "link.md"}, b.Skipped)
	assert.Empty(t, b.Assets, "nothing from outside the bundle was even listed")
}

// The bundle's metadata comes from the frontmatter of the root index.md; an index without frontmatter, or with
// frontmatter that does not parse, gives none: it is not an error.
func TestRootIndexMetadata(t *testing.T) {
	for name, index := range map[string]string{
		"plain text":            "# Ops\n",
		"unclosed frontmatter":  "---\ntitle: Ops\n",
		"malformed frontmatter": "---\ntitle: [Ops\n---\n",
	} {
		t.Run(name, func(t *testing.T) {
			b, err := ScanBundle(writeBundle(t, map[string]string{indexName: index, aName: fmTypeXDoc}))
			require.NoError(t, err)
			assert.Empty(t, b.Title)
			assert.Empty(t, b.Version)
			assert.Len(t, b.Concepts, 1)
		})
	}
	// No index at all.
	b, err := ScanBundle(writeBundle(t, map[string]string{aName: fmTypeXDoc}))
	require.NoError(t, err)
	assert.Empty(t, b.Title)
}

// An index.md in a subdirectory is reserved too: it is not a concept, and it is not the bundle's index either.
func TestNestedIndexIsNotTheRootIndex(t *testing.T) {
	b, err := ScanBundle(writeBundle(t, map[string]string{
		indexName:      "---\ntitle: Root\n---\n",
		"sub/index.md": "---\ntitle: Nested\n---\n",
		"sub/a.md":     fmTypeXDoc,
	}))
	require.NoError(t, err)
	assert.Equal(t, "Root", b.Title)
	assert.Empty(t, b.NonConcepts, "reserved files are neither concepts nor non-concepts")
	assert.Len(t, b.Concepts, 1)
}

// A file or a directory the process may not read is an error of the scan, not a silently thinner bundle.
func TestScanBundleRefusesWhatItCannotRead(t *testing.T) {
	root := writeBundle(t, map[string]string{aName: fmTypeXDoc, "secret.md": "---\ntype: y\n---\n"})
	secret := filepath.Join(root, "secret.md")
	require.NoError(t, os.Chmod(secret, 0))
	t.Cleanup(func() { _ = os.Chmod(secret, 0o600) })
	t.Run("a file", func(t *testing.T) {
		_, err := ScanBundle(root)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "okf: read secret.md")
	})
	t.Run("a directory", func(t *testing.T) {
		require.NoError(t, os.Chmod(secret, 0o600))
		sub := filepath.Join(root, "sub")
		require.NoError(t, os.Mkdir(sub, 0))
		t.Cleanup(func() { _ = os.Chmod(sub, 0o755) })
		_, err := ScanBundle(root)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "okf: scan bundle")
	})
	t.Run("no root at all", func(t *testing.T) {
		_, err := ScanBundle(filepath.Join(root, "missing"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "okf: open bundle root")
	})
}

// The bundle root is the bundle however it was named: "." from inside it, or a directory whose own name starts
// with a dot. Only dot-paths under the root are left out.
func TestScanBundleOfTheRootItself(t *testing.T) {
	base := t.TempDir()
	inner := writeBundle(t, map[string]string{aName: fmTypeXDoc, ".obsidian/x.md": fmTypeXDoc})
	t.Chdir(inner)
	b, err := ScanBundle(".")
	require.NoError(t, err)
	ids := conceptIDs(b)
	assert.Equal(t, []string{"a"}, ids, "the files under the working directory, without its dot-path")

	dotted := filepath.Join(base, ".bundle")
	require.NoError(t, os.MkdirAll(dotted, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dotted, bName), []byte(fmTypeXDoc), 0o644))
	b, err = ScanBundle(dotted)
	require.NoError(t, err)
	assert.Equal(t, []string{"b"}, conceptIDs(b), "a dot-name of the root itself is not a dot-path inside it")
}

func conceptIDs(b *Bundle) []string {
	ids := make([]string, 0, len(b.Concepts))
	for _, c := range b.Concepts {
		ids = append(ids, c.ID)
	}
	return ids
}

// An entry of a task's journal makes a has_note edge to a Task of the bundle alone.
func TestEdgesHasNote(t *testing.T) {
	root := writeBundle(t, map[string]string{
		"tasks/a.md":                   "---\ntype: Task\nstatus: open\n---\nWork.\n",
		"tasks/a/" + entryName + ".md": "---\ntype: TaskEntry\n" + TaskKey + ": ../a.md\n---\nStep one.\n",
		"notes/b.md":                   "---\ntype: TaskEntry\n" + TaskKey + ": /tasks/a.md\n---\nStep two.\n",
		"notes/c.md":                   "---\ntype: TaskEntry\n" + TaskKey + ": /notes/d.md\n---\nPointing at a note.\n",
		"notes/d.md":                   "---\ntype: Note\n" + TaskKey + ": /tasks/gone.md\n---\nA note.\n",
		indexName:                      "---\nokf_version: \"0.3\"\n---\n# KB\n",
	})
	b, err := ScanBundle(root)
	require.NoError(t, err)
	assert.ElementsMatch(t, []Edge{
		{From: tasksA + "/" + entryName, To: tasksA, Kind: EdgeHasNote},
		{From: "notes/b", To: tasksA, Kind: EdgeHasNote},
	}, b.Edges(), "the edge goes to a Task of the bundle; a value that names a note or nothing makes none")
}
