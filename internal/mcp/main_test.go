package mcp_test

import (
	"fmt"
	"os"
	"testing"

	"github.com/svetlovtech/capsa/internal/ext/tasks"
	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// Every test package that uses testdb has this TestMain — without it
// nothing stops the binary's server when its tests end: a container is left running after every run.
// The Tasks plugin is attached first, as the root attaches it (wiring.go): its five tools are the
// plugin's rows, mounted by every server the fixtures build, and an internal test cannot import the
// plugin — it imports this package — so the external TestMain does.
func TestMain(m *testing.M) {
	if err := plugin.Attach(plugin.Tasks.ID, tasks.New()); err != nil {
		fmt.Fprintln(os.Stderr, "capsa: the Tasks plugin was not attached:", err)
		os.Exit(1)
	}
	os.Exit(testdb.Main(m))
}
