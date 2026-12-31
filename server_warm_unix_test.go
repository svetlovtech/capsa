//go:build unix

package capsa

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A target that is not a regular file is refused before it is read: a FIFO with no writer would hold the read
// past the pass's bound, and one line of the failure is what the pass says instead. A symlink to a regular
// file stands — os.Stat follows it, as the read would. Unix alone: a FIFO is made by no call the other
// platforms' tests may make. A unit test: no server, no provider — the pass returns before either is asked.
func TestTheWarmUpPassRefusesAFileThatIsNotRegular(t *testing.T) {
	file := filepath.Join(t.TempDir(), "warm.fifo")
	require.NoError(t, syscall.Mkfifo(file, 0o600))
	var log bytes.Buffer
	s := &server{cfg: &Config{WarmQueriesFile: file}, logger: slog.New(slog.NewTextHandler(&log, nil))}

	require.NoError(t, s.warmOnce(context.Background()))
	assert.Contains(t, log.String(), "reading the warm-up file")
	assert.Contains(t, log.String(), "not a regular file")
}
