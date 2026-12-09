package capsa

import (
	"os"
	"testing"

	"github.com/svetlovtech/capsa/internal/testdb"
)

// Without this TestMain the harness's server dies with the binary, but its directory stays.
func TestMain(m *testing.M) { os.Exit(testdb.Main(m)) }
