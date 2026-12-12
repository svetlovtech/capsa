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

// wikiLink reads the target of a wikilink, `[[target]]`, `[[target|alias]]` or an embed's
// `![[target]]`; the part before its `#` is the note named.
var wikiLink = regexp.MustCompile(`!?\[\[([^\]|]+)(?:\|[^\]]*)?\]\]`)

// fencedCode and inlineCode hold code: a wikilink or a link there is text, not a link.
var (
	fencedCode = regexp.MustCompile("(?s)```.*?```")
	inlineCode = regexp.MustCompile("`[^`\n]*`")
)

// plainBody strips fenced code blocks, inline code spans and escaped brackets, so only the
// links of the body are scanned.
func plainBody(content string) string {
	body := fencedCode.ReplaceAllString(content, "")
	body = inlineCode.ReplaceAllString(body, "")
	body = strings.ReplaceAll(body, `\[\[`, "")
	body = strings.ReplaceAll(body, `\]\]`, "")
	return body
}

// vaultNotes walks an exported directory and asserts the shape a vault opens: every file is a
// note, the frontmatter is a YAML mapping read by the package the linter uses, every link to a
// path resolves — relative to the note, or `/`-rooted from the vault root the folder stands in —
// and no wikilink stands whose name a note of the directory answers: what resolved was rewritten
// to a Markdown link, and a name no note has stays as written.
func vaultNotes(t *testing.T, dir, root string) {
	t.Helper()
	var notes []string
	bases, paths := map[string]bool{}, map[string]bool{}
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
		rel, rerr := filepath.Rel(dir, path)
		require.NoError(t, rerr)
		base := strings.TrimSuffix(strings.ToLower(d.Name()), ".md")
		bases[base] = true
		paths[strings.TrimSuffix(strings.ToLower(filepath.ToSlash(rel)), ".md")] = true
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

		// A wikilink a note of the directory answers stands rewritten: none is left in the
		// body — one in code or escaped is text, not a link.
		body := plainBody(string(content))
		for _, m := range wikiLink.FindAllStringSubmatch(body, -1) {
			target, _, _ := strings.Cut(m[1], "#")
			key := strings.ToLower(strings.TrimSuffix(filepath.ToSlash(target), ".md"))
			assert.False(t, bases[key] || paths[key],
				"%s: the wikilink [[%s]] names a note of the directory and stands unwritten", note, m[1])
		}

		// Every link to a path resolves: Obsidian follows it from the note, or from the
		// vault root when the destination is `/`-rooted.
		for _, m := range markdownLinkDest.FindAllStringSubmatch(body, -1) {
			dest := m[1]
			if strings.Contains(dest, "://") || strings.HasPrefix(dest, "mailto:") || strings.HasPrefix(dest, "#") {
				continue
			}
			target, _, _ := strings.Cut(dest, "#")
			if unescaped, err := url.PathUnescape(target); err == nil {
				target = unescaped
			}
			from := filepath.Dir(note)
			if strings.HasPrefix(target, "/") {
				from, target = root, strings.TrimPrefix(target, "/")
			}
			_, err := os.Stat(filepath.Join(from, filepath.FromSlash(target)))
			require.NoError(t, err, "%s: the link %s resolves under %s", note, dest, root)
		}
	}
}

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

	vaultNotes(t, dir, dir)
}

// TestImportedVaultExportsAsAVault pins the same ruling on the other door: a vault imported
// with `--from obsidian` exports as a folder the vault opens. The export goes into a
// sub-folder of a copy of the vault — the vault's own notes and attachments stand beside it,
// and a `/`-rooted link resolves from the vault root, as it does in Obsidian. No wikilink
// stands in a concept of an imported vault where a note answers, and the manifest's index.md
// is a note beside the concepts.
func TestImportedVaultExportsAsAVault(t *testing.T) {
	clearSettings(t)
	t.Setenv("ENV_FILE", filepath.Join(t.TempDir(), "none.env"))
	scratch(t)

	out, err := cliRun(t, cmdImport, flagDir, fixtureVault, flagSlug, "vault", "--from", "obsidian", "--index=false")
	require.NoError(t, err, out)

	vault := t.TempDir()
	require.NoError(t, os.CopyFS(vault, os.DirFS(fixtureVault)))
	dir := filepath.Join(vault, "capsa")
	out, err = cliRun(t, cmdExport, flagSlug, "vault", flagDir, dir)
	require.NoError(t, err, out)

	vaultNotes(t, dir, vault)
}
