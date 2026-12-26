package capsa

import (
	"fmt"
	"os"
	"testing"

	"github.com/svetlovtech/capsa/internal/ext/tasks"
	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// Without this TestMain nothing stops the binary's server when its tests end: a container is left running after every run.
// The default home is an empty directory of the test binary's own: no test reads the host's home, and a load
// that names no env file and stands in no .env finds none.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "capsa-test-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	userHome = func() (string, error) { return home, nil }
	// The Tasks plugin's rows are the plugin's — its routes' and its two passes: a test that builds a server
	// without the composition root walks the list the binary answers only once the extension is attached, as
	// the root does — its own call replaces this one.
	if err := plugin.Attach(plugin.Tasks.ID, tasks.New()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := testdb.Main(m)
	_ = os.RemoveAll(home)
	os.Exit(code)
}
