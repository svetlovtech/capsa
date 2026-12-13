package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/testdb"
)

// initStarts counts the starts of the default double: no test of `capsa init` starts a server of its own,
// since the test binary asked to `serve` would run the tests again. A test of the start itself sets its own
// with useStart.
var initStarts int

var fakeStart = func(*cli) (serveState, error) {
	initStarts++
	return serveState{rec: serveRecord{pid: 4242, start: 7}}, nil
}

func init() {
	initStartServer = fakeStart
}

// useStart gives `capsa init` a start of the test's own, and counts its calls.
func useStart(t *testing.T, start func(*cli) (serveState, error)) *int {
	t.Helper()
	calls := 0
	prev := initStartServer
	initStartServer = func(c *cli) (serveState, error) {
		calls++
		return start(c)
	}
	t.Cleanup(func() { initStartServer = prev })
	return &calls
}

// initConsoleLine is the `console:` line of a document's end.
func initConsoleLine(t *testing.T, doc *initDoc) string {
	t.Helper()
	done := capsys(t)
	printInitDoc(&cobra.Command{Use: "init"}, doc)
	out := done()
	for l := range strings.SplitSeq(out.stderr, "\n") {
		if strings.HasPrefix(l, "console:") {
			return l
		}
	}
	t.Fatal("no console line on stderr:\n" + out.stderr)
	return ""
}

// The document's line says what became of the server where no systemd answers: running, with the two
// commands; not started, with the cause and the command; not reached, with the command.
func TestInitSaysWhatBecameOfTheServerWithoutSystemd(t *testing.T) {
	clearSettings(t)
	env := filepath.Join(t.TempDir(), initEnvName)
	prefix := "ENV_FILE=" + shQuote(env) + " "

	running := &initDoc{EnvFile: env, Login: "owner", Server: initServerView{Mode: initModeDatabase, ConsoleURL: "http://127.0.0.1:8116/admin/", Running: true, PID: 4242}}
	got := initConsoleLine(t, running)
	assert.Contains(t, got, "console: http://127.0.0.1:8116/admin/ — sign in as owner (no systemd here: the server is running, pid 4242 — "+
		prefix+"capsa serve stop ends it; after a reboot, "+prefix+"capsa serve start)")
	assert.NotContains(t, got, "systemctl")

	failed := &initDoc{EnvFile: env, Login: "owner", Server: initServerView{Mode: initModeDatabase, ConsoleURL: "http://127.0.0.1:8116/admin/",
		StartError: "port 8116 is taken on 127.0.0.1 by another process"}}
	got = initConsoleLine(t, failed)
	assert.Contains(t, got, "sign in as owner (no systemd here: the server was not started — port 8116 is taken on 127.0.0.1 by another process; "+
		prefix+"capsa serve start)")

	unreached := &initDoc{EnvFile: env, Stopped: "database", Server: initServerView{Mode: initModeDatabase, ConsoleURL: "http://127.0.0.1:8116/admin/"}}
	got = initConsoleLine(t, unreached)
	assert.Contains(t, got, " (no systemd here: the server is not started — "+prefix+"capsa serve start)")
}

// A start that fails where no systemd answers stops nothing else: the login stands in the whole document,
// the line names the cause and the command, and the exit is the one of a stopped init. A rerun of a home
// whose server runs starts nothing and says running.
func TestInitWhereTheServerIsStartedByHand(t *testing.T) {
	clearSettings(t)
	useSystemd(t, false)
	p := testdb.NewPG(t)
	admin := p.DB(t)
	_, err := admin.ExecContext(t.Context(), `DROP DATABASE IF EXISTS capsa WITH (FORCE)`)
	require.NoError(t, err)
	_, err = admin.ExecContext(t.Context(), `DROP ROLE IF EXISTS capsa`)
	require.NoError(t, err)
	home := filepath.Join(t.TempDir(), "home")
	args := []string{"--home", home, "--database", p.URL, "--login", "owner"}
	env := filepath.Join(home, initEnvName)

	cause := errors.New("port 8116 is taken on 127.0.0.1 by another process — name a free one with CAPSA_HTTP_PORT in the env file")
	calls := useStart(t, func(*cli) (serveState, error) { return serveState{}, cause })
	code, out, doc := initRun(t, append([]string{"init"}, args...)...)
	require.Equal(t, exitFail, code, out.stderr)
	assert.Equal(t, "owner", doc.Login, "the login stands although the server was not started")
	assert.Equal(t, cause.Error(), doc.Server.StartError)
	assert.False(t, doc.Server.Running)
	assert.Empty(t, doc.Stopped, "nothing of the run stopped: the exit alone says the server is not up")
	assert.Contains(t, out.stderr, "(no systemd here: the server was not started — "+cause.Error()+"; ENV_FILE="+shQuote(env)+" capsa serve start)")
	assert.Contains(t, out.stderr, "error: init stopped at server: "+cause.Error())
	assert.NoFileExists(t, filepath.Join(home, initUnitName), "no systemd: no unit is written")
	assert.NotContains(t, out.stdout+out.stderr, "systemctl")
	assert.Equal(t, 1, *calls, "the start that failed was asked once")

	calls = useStart(t, func(*cli) (serveState, error) { return serveState{rec: serveRecord{pid: 4242, start: 7}}, nil })
	code, out, doc = initRun(t, append([]string{"init", "--yes"}, args...)...)
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, 1, *calls)
	assert.True(t, doc.Server.Running)
	assert.False(t, doc.Server.AlreadyRunning)
	assert.Equal(t, 4242, doc.Server.PID)
	assert.Empty(t, doc.Server.StartError)
	assert.Contains(t, out.stderr, "capsa's server in a session of its own (pid 4242)")

	calls = useStart(t, func(*cli) (serveState, error) { return serveState{rec: serveRecord{pid: 4242}, running: true}, nil })
	code, out, doc = initRun(t, append([]string{"init", "--yes"}, args...)...)
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, 1, *calls)
	assert.True(t, doc.Server.AlreadyRunning)
	assert.Equal(t, 4242, doc.Server.PID)
	assert.Contains(t, out.stderr, "(no systemd here: the server is running, pid 4242 — ENV_FILE="+shQuote(env)+" capsa serve stop ends it; "+
		"after a reboot, ENV_FILE="+shQuote(env)+" capsa serve start)")
}
