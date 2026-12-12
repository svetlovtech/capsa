package main

import (
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/svetlovtech/capsa/okf"
)

// markdownLinkDest reads the destination of an inline Markdown link `[text](dest)`.
var markdownLinkDest = regexp.MustCompile(`\[[^\]]*\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)

// TestExportOpensAsAVault pins the ruling of docs/obsidian.md: a bundle is already a folder a
// vault holds. The export of the smoke bundle writes Markdown alone, every note's frontmatter
// is a YAML mapping, and every link to a path resolves to a note of the same directory — so
// `capsa export --dir <vault>/capsa` opens as a vault with no format of its own.
func TestExportOpensAsAVault(t *testing.T) {
	clearSettings(t)
	scratch(t)

	code, out := runArgs(t, cmdImport, flagDir, smokeBundle(t), flagSlug, slugSmoke, "--index=false")
	require.Equal(t, exitOK, code, out.stderr)

	dir := filepath.Join(t.TempDir(), "vault", "capsa")
	code, out = runArgs(t, cmdExport, flagSlug, slugSmoke, flagDir, dir)
	require.Equal(t, exitOK, code, out.stderr)

	// Every file is a note: the manifest's index.md and the concepts, nothing else.
	var notes []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".md") {
			t.Errorf("an export writes Markdown alone, got %s", path)
		}
		notes = append(notes, path)
		return nil
	})
	require.NoError(t, err)
	require.NotEmpty(t, notes)

	for _, note := range notes {
		content, err := os.ReadFile(note)
		require.NoError(t, err)

		// The frontmatter is a YAML mapping, read by the package the linter uses.
		front, _, ok := okf.SplitFrontmatter(string(content))
		require.True(t, ok, "%s carries frontmatter", note)
		var doc yaml.Node
		require.NoError(t, yaml.Unmarshal([]byte(front.Text()), &doc), "%s: the frontmatter parses", note)
		require.Equal(t, yaml.DocumentNode, doc.Kind, "%s: one frontmatter document", note)
		require.Len(t, doc.Content, 1, "%s: one frontmatter document", note)
		require.Equal(t, yaml.MappingNode, doc.Content[0].Kind, "%s: the frontmatter is a mapping", note)

		assert.NotContains(t, string(content), "[[", "%s: no wikilink stands in an export", note)

		// Every link to a path resolves to a note of the directory: Obsidian follows it.
		for _, m := range markdownLinkDest.FindAllStringSubmatch(string(content), -1) {
			dest := m[1]
			if strings.Contains(dest, "://") || strings.HasPrefix(dest, "mailto:") || strings.HasPrefix(dest, "#") {
				continue
			}
			target, _, _ := strings.Cut(dest, "#")
			if unescaped, err := url.PathUnescape(target); err == nil {
				target = unescaped
			}
			_, err := os.Stat(filepath.Join(filepath.Dir(note), filepath.FromSlash(target)))
			require.NoError(t, err, "%s: the link %s resolves to a note of the directory", note, dest)
		}
	}
}
