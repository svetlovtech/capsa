package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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

const (
	fixtureVault = "../../testdata/obsidian/vault"
	goldenWant   = "../../testdata/obsidian/want/concepts"
)

// `capsa import --from obsidian` stores a vault converted: the document carries the adapter's counts, a
// second import changes nothing, and the export is what the conversion wrote, byte for byte. Without
// the flag the same directory is stored as it is read, and stderr names the flag.
func TestImportFromObsidian(t *testing.T) {
	clearSettings(t)
	scratch(t)
	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", "")
	t.Setenv("ENV_FILE", filepath.Join(t.TempDir(), "none.env"))

	out, err := cliRun(t, "import", flagDir, fixtureVault, flagSlug, "vault", "--from", "obsidian", "--wrap", "--index=false")
	require.NoError(t, err, "`--wrap` is implied and not refused: %s", out)
	assert.Contains(t, out, `"created": 4`)
	assert.Contains(t, out, `"obsidian": {
    "files_converted": 5,
    "files_skipped": 2,
    "links_resolved": 14,
    "links_ambiguous": 1,
    "links_unresolved": 2,
    "attachments_skipped": 1,
    "assets_skipped": 1,
    "tags_moved": 4,
    "types_given": 2,
    "keys_dropped": 2
  }`)

	out, err = cliRun(t, "import", flagDir, fixtureVault, flagSlug, "vault", "--from", "obsidian", "--index=false")
	require.NoError(t, err)
	assert.Contains(t, out, `"unchanged": 4`)
	assert.NotContains(t, out, `"created": 4`, "the second import of a vault changes nothing")

	// What the export wrote is the conversion: the same files, byte for byte.
	exported := filepath.Join(t.TempDir(), "exported")
	_, err = cliRun(t, "export", flagDir, exported, flagSlug, "vault")
	require.NoError(t, err)
	want := treeFiles(t, goldenWant)
	got := treeFiles(t, exported)
	require.NotEmpty(t, want)
	for name, content := range want {
		require.Equal(t, content, got[name], name)
	}

	// Without the flag: the notes without a type are not concepts, a wikilink is no edge, and stderr
	// names the flag — nothing is converted in silence.
	out, err = cliRun(t, "import", flagDir, fixtureVault, flagSlug, "plain", "--index=false")
	require.NoError(t, err)
	assert.Contains(t, out, "the directory holds .obsidian/: an Obsidian vault is imported by --from obsidian; nothing was converted")
	assert.Contains(t, out, `"created": 2`)
	assert.NotContains(t, out, `"obsidian"`)
	assert.Contains(t, out, "OKF-W009", "a wikilink in an OKF bundle stays a warning")

	// A --from the import does not know is a usage error, answered before any configuration is read.
	code, captured := runArgs(t, "import", flagDir, "x", flagSlug, "x", "--from", "notion")
	assert.Equal(t, 2, code)
	assert.Contains(t, captured.stderr+captured.stdout, "--from knows obsidian alone")
	assert.NotContains(t, strings.ToLower(captured.stderr+captured.stdout), "connect", "no database was asked")

	// The dry run reads a directory as it stands and converts no vault: the two flags are refused
	// together, before any configuration is read.
	code, captured = runArgs(t, "import", flagDir, "x", flagSlug, "x", "--from", "obsidian", "--dry-run")
	assert.Equal(t, 2, code)
	assert.Contains(t, captured.stderr+captured.stdout, "--dry-run reads a directory as it stands")
	assert.NotContains(t, strings.ToLower(captured.stderr+captured.stdout), "connect", "no database was asked")

	// Against a server the flag is refused before any request — never dropped, which would store the
	// vault as it is read: the conversion runs where the database is.
	s := newTRServer(t, nil)
	trClient(t, s)
	code, captured = runArgs(t, "import", flagDir, t.TempDir(), flagSlug, "vault", "--from", "obsidian")
	assert.Equal(t, exitUsage, code)
	assert.Contains(t, captured.stderr, "--from obsidian needs the database")
	assert.Equal(t, 0, s.seen().requests, "refused before any request")
}
