package capsa

import (
	"os"
	"testing"

	"github.com/svetlovtech/capsa/internal/testdb"
)

// Every test package that uses testdb has this TestMain — without it the
// harness's server dies with the binary on Linux, but its directory stays.
func TestMain(m *testing.M) { os.Exit(testdb.Main(m)) }
