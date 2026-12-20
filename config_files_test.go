package capsa

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// CAPSA_FILES_DIR names the file store's directory: unset or empty none is set, an absolute path is taken
// cleaned, and a path that is not absolute is refused by name at the load.
func TestFilesDirConfig(t *testing.T) {
	withDatabase(t)
	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Empty(t, cfg.FilesDir, "unset: no store")

	for _, dir := range []string{filepath.Join(t.TempDir(), "files"), " " + filepath.Join(t.TempDir(), "a", "..", "b") + " "} {
		t.Setenv("CAPSA_FILES_DIR", dir)
		cfg, err := LoadConfig("")
		require.NoError(t, err)
		assert.Equal(t, filepath.Clean(strings.TrimSpace(dir)), cfg.FilesDir, "absolute, cleaned, the spaces around it ignored")
	}
	t.Setenv("CAPSA_FILES_DIR", "")
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Empty(t, cfg.FilesDir, "empty: no store")
	assert.Contains(t, refusal(t, map[string]string{"CAPSA_FILES_DIR": "files"}), `CAPSA_FILES_DIR: "files" is not an absolute path`)
}
