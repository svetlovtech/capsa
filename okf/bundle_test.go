package okf

import (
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
		"index.md":              "---\nokf_version: \"0.3\"\ntitle: Ops\n---\n# Ops\n- [chat](./services/chat.md)\n",
		"log.md":                "# Update Log\n",
		"README.md":             "not a concept: no frontmatter\n",
		"NOTES.md":              "---\ntitle: no type either\n---\n",
		".hidden/skip.md":       "---\ntype: x\n---\n",
		"services/chat.md":      "---\ntype: Service\ntitle: chat\n---\nSee [joy](/services/joy.md) and [assets](/images/pic.png).\n",
		"services/joy.md":       "---\ntype: Service\ntitle: joy\nstatus: deprecated\nsuperseded_by: /services/chat.md\n---\n",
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
	assert.Equal(t, []string{"conventions/layout", "services/chat", "services/joy"}, ids,
		"reserved files, dot-paths and .md files without a type are not concepts")
	assert.Equal(t, "services", b.Concepts[1].Dir)

	// A malformed concept is a bundle error, not a skip.
	deleteBroken := writeBundle(t, map[string]string{"bad.md": "---\ntype: [oops\n---\n"})
	_, err = ScanBundle(deleteBroken)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "bad.md")
}

func TestEdges(t *testing.T) {
	root := writeBundle(t, map[string]string{
		"services/chat.md": "---\ntype: Service\n---\n[joy](/services/joy.md), [missing](/nope.md), [asset](/pic.png), [ext](https://x.y)\n[ref]: ./joy.md\n",
		"services/joy.md":  "---\ntype: Service\nstatus: deprecated\nsuperseded_by: /services/chat.md\n---\n",
		"ops/deploy.md":    "---\ntype: Playbook\nresource: /services/joy.md\nsources:\n  - resource: /services/chat.md\n  - resource: all queries in project X\n---\n",
		"pic.png":          "png",
	})
	b, err := ScanBundle(root)
	require.NoError(t, err)
	assert.ElementsMatch(t, []Edge{
		{From: "services/chat", To: "services/joy", Kind: EdgeLink},
		{From: "services/joy", To: "services/chat", Kind: EdgeSupersededBy},
		{From: "ops/deploy", To: "services/joy", Kind: EdgeResource},
		{From: "ops/deploy", To: "services/chat", Kind: EdgeSource},
	}, b.Edges(), "broken links, assets, URLs and scope descriptors are not edges")
}

// A symbolic link under the root is a way out of the bundle: it is skipped and
// listed, never followed, while the root itself may be a link.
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
