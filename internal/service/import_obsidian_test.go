package service

import (
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/obsidian"
	"github.com/svetlovtech/capsa/okf"
)

// The golden vault is a directory as Obsidian writes it: wikilinks in every form, an ambiguous name, an
// unresolved one, tags in the body, frontmatter without a type, a plain file, an attachment, the vault's
// own `.obsidian/` and two names OKF reserves. What the adapter makes of it is pinned by bytes: under
// testdata/obsidian/want, `concepts/` holds its files and `edges.txt` its link graph.

var updateGolden = flag.Bool("update-golden", false, "rewrite testdata/obsidian/want from the conversion of testdata/obsidian/vault")

const (
	goldenVault = "testdata/obsidian/vault"
	goldenWant  = "testdata/obsidian/want"
)

// goldenPath is a path under the repository's testdata, as the test's working directory gives it.
func goldenPath(t *testing.T, rel string) string {
	t.Helper()
	return filepath.Join("..", "..", filepath.FromSlash(rel))
}

// assertGolden holds a directory's files by bytes. With -update-golden they are written from want,
// and the diff is read.
func assertGolden(t *testing.T, root string, want map[string]string) {
	t.Helper()
	if *updateGolden {
		for name, content := range want {
			p := filepath.Join(root, filepath.FromSlash(name))
			require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
			require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
		}
		return
	}
	require.Equal(t, want, treeFiles(t, root))
}

// treeFiles is every file under a directory, by its path from it and as text.
func treeFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	var walk func(dir, rel string)
	walk = func(dir, rel string) {
		entries, err := os.ReadDir(dir)
		require.NoError(t, err)
		for _, e := range entries {
			name := filepath.ToSlash(filepath.Join(rel, e.Name()))
			if e.IsDir() {
				walk(filepath.Join(dir, e.Name()), name)
				continue
			}
			raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
			require.NoError(t, err)
			out[name] = string(raw)
		}
	}
	walk(root, "")
	return out
}

// vaultStats is what the adapter counts over the golden vault.
func vaultStats() obsidian.Stats {
	return obsidian.Stats{Converted: 5, Skipped: 2, LinksResolved: 14, LinksAmbiguous: 1, LinksUnresolved: 2,
		Attachments: 1, Assets: 1, TagsMoved: 4, TypesGiven: 2, KeysDropped: 2}
}

func ruleIDs(rules []RuleCount) []string {
	out := make([]string, 0, len(rules))
	for _, r := range rules {
		out = append(out, r.ID)
	}
	return out
}

// vaultLinkLines is what the map draws between a vault's concepts, `from -> to` a line, sorted.
func vaultLinkLines(t *testing.T, svc *Service, slug string) []string {
	t.Helper()
	out := make([]string, 0, 8)
	for _, l := range graphLinks(t, svc, slug) {
		out = append(out, l.From+" -> "+l.To)
	}
	slices.Sort(out)
	return out
}

func TestConvertVaultGolden(t *testing.T) {
	b, lint, secrets, vst, err := convertVault(t.Context(), goldenPath(t, goldenVault), ImportOptions{From: FromObsidian})
	require.NoError(t, err)
	require.Zero(t, secrets, "the golden vault holds no line that looks like a secret")

	want := map[string]string{}
	for _, c := range b.Concepts {
		want["concepts/"+c.ID+".md"] = c.Content
	}
	list := b.Edges()
	edges := make([]string, 0, len(list))
	for _, e := range list {
		edges = append(edges, e.From+" -> "+e.To)
	}
	slices.Sort(edges)
	want["edges.txt"] = strings.Join(edges, "\n") + "\n"
	assertGolden(t, goldenPath(t, goldenWant), want)

	require.Equal(t, vaultStats(), vst)
	assert.Zero(t, lint.Errors)
	// A wikilink that is left is one that did not resolve: OKF-W009 counts them and no other.
	rep, err := okf.LintBundle(b, okf.LintOptions{})
	require.NoError(t, err)
	left := 0
	for _, f := range rep.Findings {
		if f.Rule == "OKF-W009" {
			left++
		}
	}
	assert.Equal(t, vst.LinksUnresolved, left)
}

func TestImportVaultStoresLinksAndTags(t *testing.T) {
	svc, _, _ := faultService(t)
	root := goldenPath(t, goldenVault)
	st, err := svc.ImportBundleWith(t.Context(), "cli", root, "vault", ImportOptions{From: FromObsidian})
	require.NoError(t, err)
	require.Equal(t, 4, st.Created, "the four notes; the root index.md is the bundle's own")
	require.Equal(t, vaultStats(), *st.Obsidian)
	links := vaultLinkLines(t, svc, "vault")
	require.Equal(t, 7, len(links), "every link between two notes is an edge, the ambiguous one by the tie-break: %v", links)

	// The second import of the same vault changes nothing.
	st, err = svc.ImportBundleWith(t.Context(), "cli", root, "vault", ImportOptions{From: FromObsidian})
	require.NoError(t, err)
	require.Zero(t, st.changed())
	require.Equal(t, 4, st.Unchanged)

	// What an export wrote imports again as it stands: the conversion is a fixed point.
	out := filepath.Join(t.TempDir(), "exported")
	_, err = svc.ExportBundle(t.Context(), "vault", out, false)
	require.NoError(t, err)
	st, err = svc.ImportBundleWith(t.Context(), "cli", out, "vault", ImportOptions{From: FromObsidian})
	require.NoError(t, err)
	require.Zero(t, st.changed())
	require.Equal(t, links, vaultLinkLines(t, svc, "vault"))

	// A --from the import does not know is refused before anything is read.
	_, err = svc.ImportBundleWith(t.Context(), "cli", root, "vault", ImportOptions{From: "notion"})
	require.ErrorIs(t, err, errImportFrom)
}

func TestPlainImportOfAVaultConvertsNothing(t *testing.T) {
	svc, _, _ := faultService(t)
	st, err := svc.ImportBundleWith(t.Context(), "cli", goldenPath(t, goldenVault), "vault", ImportOptions{})
	require.NoError(t, err)
	assert.Equal(t, vaultNotice, st.Notice, "the document names the flag")
	assert.Nil(t, st.Obsidian)
	// The two notes that name a type are concepts as they are; the rest is not, and a wikilink is no edge.
	assert.Equal(t, 2, st.Created)
	assert.Empty(t, vaultLinkLines(t, svc, "vault"))
	assert.Contains(t, ruleIDs(st.Lint.TopRules), "OKF-W009", "a wikilink stays a warning")

	plain := writeFiles(t, map[string]string{"index.md": "# Kb\n", "a.md": "---\ntype: Note\n---\nBody.\n"})
	st, err = svc.ImportBundleWith(t.Context(), "cli", plain, "plain", ImportOptions{})
	require.NoError(t, err)
	assert.Empty(t, st.Notice, "a directory with no .obsidian/ is an OKF bundle")
}
