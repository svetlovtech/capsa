package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The root of an export's files closes without a word of its own — the first close is nil — and after it the
// files are closed: a write is refused. What a closed root answers to a second close is the standard library's
// own, and Close adds nothing to it.
func TestExportFilesCloseAnswersTheRootSError(t *testing.T) {
	files, err := OpenExportFiles(t.TempDir())
	require.NoError(t, err)
	require.NoError(t, files.Close(), "a root that opened closes")
	_, err = files.Put("a.md", []byte("# A\n"))
	assert.Error(t, err, "a closed root writes nothing")
	assert.Equal(t, files.root.Close(), files.Close(), "a second close answers what the root answers, nothing added")
}
