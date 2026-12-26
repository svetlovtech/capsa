package capsa

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store/postgres"
)

// A page that names a migration names one of the ledger: a number, a file —
// the tree's `migrations/` is the truth, and a page that names a file the
// binary does not carry sends a reader to a ledger that is not there. Files
// alone: no server, no configuration.
var (
	// ledgerPages are read with the patterns of a directory, so a page added
	// under docs/ or skills/ is held from its first day.
	ledgerPages = []string{
		"README.md", "AGENTS.md", "CONTRIBUTING.md", "SECURITY.md",
		"docs/*.md", "skills/*/SKILL.md",
	}

	// ledgerLine is a line that speaks of a migration. A number on another
	// line is a port, a size or a day, and is not the ledger's.
	ledgerLine = regexp.MustCompile(`(?i)migration`)

	// ledgerBackticked is a migration named on a line of the ledger, inside
	// backticks: a number alone, a file's name, with its extension or without.
	ledgerBackticked = regexp.MustCompile("`(\\d{4})(_[a-z0-9_]+)?(?:\\.sql)?`")

	// ledgerFile is a file of the ledger as a path names it — under
	// `migrations/`, in a message — or bare beside the word: `0017_chunks_trgm failed`.
	ledgerFile = regexp.MustCompile(`(\d{4})(_[a-z0-9_]+)(?:\.sql)?`)
)

// ledger is what the binary carries: the files of the ledger by their name.
func ledger(t *testing.T) map[string]bool {
	t.Helper()
	fsys, err := postgres.Schema()
	require.NoError(t, err)
	entries, err := fs.ReadDir(fsys, ".")
	require.NoError(t, err)
	names := map[string]bool{}
	for _, entry := range entries {
		names[entry.Name()] = true
	}
	require.NotEmpty(t, names, "the ledger carries no file")
	return names
}

// ledgerNumber is a migration's number as its file spells it: four digits.
func ledgerNumber(name string) string {
	return strings.SplitN(name, "_", 2)[0]
}

// TestPagesNameTheLedgersMigrations holds every migration a page names to the
// ledger the binary carries.
func TestPagesNameTheLedgersMigrations(t *testing.T) {
	names := ledger(t)
	numbers := map[string]bool{}
	for name := range names {
		numbers[ledgerNumber(name)] = true
	}
	lines := 0
	for _, pattern := range ledgerPages {
		paths, err := filepath.Glob(pattern)
		require.NoError(t, err)
		require.NotEmpty(t, paths, "no page under %s", pattern)
		for _, path := range paths {
			raw, err := os.ReadFile(path)
			require.NoError(t, err)
			for i, line := range strings.Split(string(raw), "\n") {
				if !ledgerLine.MatchString(line) {
					continue
				}
				lines++
				for _, m := range ledgerBackticked.FindAllStringSubmatch(line, -1) {
					switch name := m[2]; name {
					case "":
						require.True(t, numbers[m[1]], "%s:%d names the migration %s: the ledger carries no file of that number", path, i+1, m[1])
					default:
						require.True(t, names[m[1]+name+".sql"], "%s:%d names the migration %s%s: the ledger carries no file of that name", path, i+1, m[1], name)
					}
				}
				for _, m := range ledgerFile.FindAllStringSubmatch(line, -1) {
					require.True(t, names[m[1]+m[2]+".sql"], "%s:%d names the migration file %s%s: the ledger carries no file of that name", path, i+1, m[1], m[2])
				}
			}
		}
	}
	require.Greater(t, lines, 0, "no page names a migration: the patterns no longer find the ledger's lines")
}
