package service

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A whole export over an earlier one takes nothing away: the directory is refused without overwrite, and with it the
// files of the concepts that stand are written and the rest of the directory is left as it is. The file of a concept
// deleted since the earlier export — here an import with prune took it — stays. So the remedy of an export refused
// below a base's move is a whole export into an empty directory.
func TestAWholeExportOverAnEarlierOneLeavesTheFileOfADeletedConcept(t *testing.T) {
	svc, _ := newService(t, nil)
	src, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	_, err = svc.ImportBundle(t.Context(), "import", src, "smoke", false, false)
	require.NoError(t, err)
	mirror := t.TempDir()
	before, err := svc.ExportBundle(t.Context(), "smoke", mirror, false)
	require.NoError(t, err)
	gone := filepath.Join(mirror, "concepts", "telemetry-pipeline.md")
	_, err = os.Stat(gone)
	require.NoError(t, err, "the earlier export wrote the concept's file")
	// The concept is deleted since: an import with prune of the bundle without it, which an import gave.
	pruned := writeFiles(t, nil)
	for rel, data := range treeOf(t, mirror) {
		if data == nil || rel == filepath.Join("concepts", "telemetry-pipeline.md") {
			continue
		}
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(pruned, rel)), 0o750))
		require.NoError(t, os.WriteFile(filepath.Join(pruned, rel), data, 0o600))
	}
	_, err = svc.ImportBundle(t.Context(), "import", pruned, "smoke", true, false)
	require.NoError(t, err)

	_, err = svc.ExportBundle(t.Context(), "smoke", mirror, false)
	require.ErrorIs(t, err, ErrDirNotEmpty, "an earlier export's directory is refused without overwrite")

	after, err := svc.ExportBundle(t.Context(), "smoke", mirror, true)
	require.NoError(t, err)
	assert.Equal(t, before-1, after, "one concept fewer is written")
	_, err = os.Stat(gone)
	require.NoError(t, err, "the file of a concept deleted since the earlier export stays: a whole export takes nothing away")
	data, err := os.ReadFile(filepath.Join(mirror, "index.md"))
	require.NoError(t, err)
	assert.NotContains(t, string(data), "telemetry-pipeline", "and index.md, written again, no longer names it")
}
