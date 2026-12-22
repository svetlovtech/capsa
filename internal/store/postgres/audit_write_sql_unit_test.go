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

// One statement writes a row of the audit log — insertAuditRow's, in audit_write.go — and every row goes through
// it: auditRow's, a move's (migrateRow) and a base's making's. A second statement that wrote audit_log would be a
// second shape of the row to keep in step. This is a unit test: it reads the package's source and starts no server.
// The files read are named, so a guard on an empty set would not pass: audit_write.go — the file of the statement —
// and migrate.go are required among them.
func TestTheAuditLogIsWrittenByOneStatement(t *testing.T) {
	names, err := filepath.Glob("*.go")
	require.NoError(t, err)
	var read, holders []string
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		require.NoError(t, err)
		read = append(read, name)
		holds := false
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			if strings.Contains(strings.ToLower(lit.Value), "insert into audit_log") {
				holds = true
			}
			return true
		})
		if holds {
			holders = append(holders, name)
		}
	}
	assert.Contains(t, read, "audit_write.go", "the file of the statement was read")
	assert.Contains(t, read, "migrate.go", "the file of the move was read")
	assert.Equal(t, []string{"audit_write.go"}, holders, "the statement that writes the audit log stands in audit_write.go alone; read: %v", read)
}
