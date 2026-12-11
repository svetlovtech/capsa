package capsa

import (
	"os"
	"testing"

	"github.com/svetlovtech/capsa/internal/testdb"
)

// Without this TestMain nothing stops the binary's server when its tests end: a container is left running after every run.
func TestMain(m *testing.M) { os.Exit(testdb.Main(m)) }
