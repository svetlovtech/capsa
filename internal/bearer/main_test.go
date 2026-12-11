package bearer

import (
	"os"
	"testing"

	"github.com/svetlovtech/capsa/internal/testdb"
)

// Every test package that uses testdb has this TestMain: without it nothing stops the binary's server when its tests end, and a container is left running after every run.
func TestMain(m *testing.M) { os.Exit(testdb.Main(m)) }
