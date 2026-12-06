package capsa

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The Live tests job (ci.yml) counts the top-level tests that passed against
// the TestLive functions it expects — so it expects every one of them,
// whatever file of internal/helixdb it is in. The count read the one file
// they all lived in once; a second file with a live test made the job report
// 13 of 12 and fail on a head where every live test had passed (2026-12-06).
// The line is pinned as it is written: the job itself is the check that runs.
func TestCILiveTestsCountEveryTestFile(t *testing.T) {
	ci, err := os.ReadFile(".github/workflows/ci.yml")
	require.NoError(t, err)
	assert.Contains(t, string(ci),
		`want="$(grep -h -c -E '^func TestLive' internal/helixdb/*_test.go | awk '{ s += $1 } END { print s + 0 }')"`,
		"the Live tests job counts the TestLive functions of every test file of the package")
}
