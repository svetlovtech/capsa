package postgres

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Every advisory lock of the store has a key of its own: two locks on one key are one lock, and what each was to
// keep apart stands behind the other — a run that moves bases took the adoption's, and a vector's write at the home
// waited for a move, a dry run's alike.
//
// How a key is chosen: the next number of the family, 5211037700 and up — the audit's is the first, an adoption's
// the second, the moves' the third — beside the ledger's own. A lock is declared a constant whose name ends in Lock,
// and the taken keys are the ones this test reads from the package's sources: one declared apart from here is seen
// all the same, and names is where it is counted.
func TestAdvisoryLockKeysAreApart(t *testing.T) {
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	require.NotEmpty(t, files)
	names := []string{"ledgerLock", "auditLock", "adoptLock", "movesLock"}
	byNumber := map[int64]string{}
	found := map[string]bool{}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		require.NoError(t, err)
		ast.Inspect(parsed, func(n ast.Node) bool {
			spec, ok := n.(*ast.ValueSpec)
			if !ok || len(spec.Names) != 1 || len(spec.Values) != 1 || !strings.HasSuffix(spec.Names[0].Name, "Lock") {
				return true
			}
			lit, ok := spec.Values[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.INT {
				return true
			}
			number, err := strconv.ParseInt(lit.Value, 10, 64)
			require.NoError(t, err)
			declared := spec.Names[0].Name
			if other, taken := byNumber[number]; taken {
				t.Errorf("%s takes the key of %s: %d", declared, other, number)
			}
			byNumber[number] = declared
			found[declared] = true
			return true
		})
	}
	for _, name := range names {
		assert.True(t, found[name], "%s is declared, and with a number written whole", name)
	}
	assert.Len(t, byNumber, len(names), "every lock is among the names this test lists")
}
