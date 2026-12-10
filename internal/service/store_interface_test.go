package service

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The service reaches a store through store.Store alone. A file of the package that names the concrete
// repository ties the service to one store.
func TestNoFileNamesTheConcreteRepository(t *testing.T) {
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	require.NotEmpty(t, files)
	for _, file := range files {
		t.Run(file, func(t *testing.T) {
			src, err := os.ReadFile(file)
			require.NoError(t, err)
			// The name is written in two literals so that this file does not trip its own check.
			assert.NotContains(t, string(src), "store."+"Repo")
		})
	}
}
