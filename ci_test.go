package capsa

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The Live tests job (ci.yml) expects every TestLive function, whatever file of
// internal/helixdb it is in. The line is pinned as it is written.
func TestCILiveTestsCountEveryTestFile(t *testing.T) {
	ci, err := os.ReadFile(".github/workflows/ci.yml")
	require.NoError(t, err)
	assert.Contains(t, string(ci),
		`want="$(grep -h -c -E '^func TestLive' internal/helixdb/*_test.go | awk '{ s += $1 } END { print s + 0 }')"`,
		"the Live tests job counts the TestLive functions of every test file of the package")
}
