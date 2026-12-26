package api

import (
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The admin API reads the MCP door for no name: the shape of a search's answer is a leaf's
// (internal/searchshape), the tool groups' names and their parser are the registry's. The root
// mounts /mcp through the server, not through this package; a test may stand both doors side by side.
func TestTheAdminAPIReadsNoNameOfTheMCPDoor(t *testing.T) {
	const door = "github.com/svetlovtech/capsa/internal/mcp"
	fset := token.NewFileSet()
	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	read := 0
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		read++
		f, err := parser.ParseFile(fset, name, nil, parser.ImportsOnly)
		require.NoError(t, err)
		for _, imp := range f.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			require.NoError(t, err)
			require.NotEqual(t, door, path, "%s imports the MCP door", name)
		}
	}
	require.Positive(t, read, "the package's files were read")
}
