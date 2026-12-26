package sdk

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The sdk imports okf and the standard library alone — a test holds it to that, by the files' imports as
// they stand in the tree (no build): the day the sdk becomes a module of its own, no type moves, and a
// dependency on anything of capsa's would take the internal packages with it.
func TestTheSDKImportsOKFAndTheStandardLibraryAlone(t *testing.T) {
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	require.NotEmpty(t, files)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		fset := token.NewFileSet()
		parsed, err := parser.ParseFile(fset, f, nil, parser.ImportsOnly)
		require.NoError(t, err, f)
		for _, imp := range parsed.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			require.NoError(t, err)
			std := !strings.Contains(strings.SplitN(path, "/", 2)[0], ".")
			assert.True(t, std || path == "github.com/svetlovtech/capsa/okf", "%s imports %s", f, path)
		}
	}
}

// The registry stays a leaf too: it imports the sdk, okf and the standard library alone, so the
// configuration, the service and the transports each read one registry without a cycle. Its files are
// read the same way, from the tree.
func TestTheRegistryIsALeafOverTheSDK(t *testing.T) {
	const dir = "../internal/plugin"
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	require.NoError(t, err)
	require.NotEmpty(t, files)
	allowed := []string{"github.com/svetlovtech/capsa/sdk", "github.com/svetlovtech/capsa/okf"}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.ImportsOnly)
		require.NoError(t, err, f)
		for _, imp := range parsed.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			require.NoError(t, err)
			std := !strings.Contains(strings.SplitN(path, "/", 2)[0], ".")
			assert.True(t, std || slices.Contains(allowed, path), "%s imports %s", filepath.Base(f), path)
		}
	}
}
