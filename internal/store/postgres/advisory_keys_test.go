package postgres

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Every advisory lock of the store takes its key from one table, lockKeys: two locks on one key are one lock,
// and what each was to keep apart stands behind the other — a run that moves bases took the adoption's, and a
// vector's write at the home waited for a move, a dry run's alike.
//
// What fails here: two rows on one number; a number outside its family's range, the two families apart from each
// other; a row no source uses; and a key declared in another form, whatever the form — an identifier ending in Lock
// that is no row's name. The identifiers are read from the package's sources, a file of tests apart, whatever
// declared them: a constant, a variable, a conversion.
func TestAdvisoryLockKeysAreApart(t *testing.T) {
	// The table: one name and one number to a lock, each inside its family.
	require.True(t, ledgerKeys.hi < storeKeys.lo, "the ledger's number is no member of the family beside it")
	byNumber, byName := map[int64]string{}, map[string]bool{}
	for _, row := range lockKeys {
		if other, taken := byNumber[row.key]; taken {
			t.Errorf("%s takes the key of %s: %d", row.name, other, row.key)
		}
		byNumber[row.key] = row.name
		byName[row.name] = true
		assert.NotEmpty(t, row.holds, "%s says what it keeps apart", row.name)
		if row.key < row.family.lo || row.key > row.family.hi {
			t.Errorf("%s takes %d, outside the range of its family, the %s's", row.name, row.key, row.family.name)
		}
	}

	// The sources: every identifier ending in Lock is a row's name, and every row's name is used.
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	require.NotEmpty(t, files)
	used := map[string]bool{}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		require.NoError(t, err)
		ast.Inspect(parsed, func(n ast.Node) bool {
			ident, ok := n.(*ast.Ident)
			if !ok || !strings.HasSuffix(ident.Name, "Lock") {
				return true
			}
			if !byName[ident.Name] {
				t.Errorf("%s ends in Lock and is no row of lockKeys: a key declared in another form", ident.Name)
			}
			used[ident.Name] = true
			return true
		})
	}
	for _, row := range lockKeys {
		assert.True(t, used[row.name], "%s is a row, and no source takes it", row.name)
		assert.Equal(t, row.key, keyOf(row.name), "the code reads the row's number")
	}
}
