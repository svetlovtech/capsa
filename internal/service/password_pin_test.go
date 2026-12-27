package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// testIterations is PBKDF2's count for the tests of this package: a hash or a verification is milliseconds.
const testIterations = 1_000

// The production count as the package loaded it, and one hash made under it: pinPasswordCount fills
// them before anything lowers the count, and TestThePasswordCountIsTheProductionOne reads them.
var (
	productionIterations int
	productionHash       string
	errProductionHash    error
)

// pinPasswordCount reads the count and hashes under it while nothing has lowered it. The TestMain
// calls it first: a test that hashed under the count would hash under the lowered one.
func pinPasswordCount() {
	productionIterations = passwordIterations
	productionHash, errProductionHash = hashPassword(testPassword)
}

// lowerPasswordIterations sets the count for the tests of this package and answers what restores it.
// It stands in a test file: no product file names it, and no other package reaches it.
func lowerPasswordIterations(n int) (restore func()) {
	prev := passwordIterations
	passwordIterations = n
	return func() { passwordIterations = prev }
}

// TestThePasswordCountIsTheProductionOne holds the count the package loads and the format a hash made
// under it carries: the one place the production count is asserted, read from values taken before the
// TestMain lowered the count, so no lowering reaches them.
func TestThePasswordCountIsTheProductionOne(t *testing.T) {
	require.NoError(t, errProductionHash)
	require.Equal(t, 600_000, productionIterations, "the count as the package loads it")
	parts := strings.Split(productionHash, "$")
	require.Len(t, parts, 4)
	require.Equal(t, []string{passwordScheme, "600000"}, parts[:2], "a hash made under the count names it")
	require.Len(t, parts[2], 22, "a salt of 16 bytes, base64url")
	require.Len(t, parts[3], 43, "a key of 32 bytes, base64url")
	require.Less(t, passwordIterations, productionIterations, "the tests run under a lowered count")
}
