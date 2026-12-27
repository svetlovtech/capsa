package service

import (
	"os"
	"testing"

	"github.com/svetlovtech/capsa/internal/testdb"
)

// The tests of this package hash and verify passwords by the hundred, and at the production count each
// is seconds under -race: the count is pinned as the package loaded it, then lowered for the tests.
func TestMain(m *testing.M) {
	pinPasswordCount()
	lowerPasswordIterations(testIterations)
	os.Exit(testdb.Main(m))
}
