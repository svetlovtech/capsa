package tasks

import (
	"fmt"
	"os"
	"testing"

	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// Every test package that uses testdb has this TestMain — without it nothing stops the binary's server when
// its tests end: a container is left running after every run. The Tasks plugin is attached first, as the root
// attaches it (wiring.go): a server the tests build mounts its rows from the registry's entry.
func TestMain(m *testing.M) {
	if err := plugin.Attach(plugin.Tasks.ID, New()); err != nil {
		fmt.Fprintln(os.Stderr, "capsa: the Tasks plugin was not attached:", err)
		os.Exit(1)
	}
	os.Exit(testdb.Main(m))
}
