package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// clientsPath is the PATH of a test of the setup: a directory of the test's own with the named commands on
// it, and never the host's — no client installed here is found, and none is run. Each command is a file that
// ends at once; Windows looks a command up by its extension, so each stands under both names.
func clientsPath(t *testing.T, exes ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, exe := range exes {
		for _, name := range []string{exe, exe + ".exe"} {
			require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nexit 0\n"), 0o700))
		}
	}
	return dir
}

// The clients are found on the PATH by the OS's rule, or not: each is listed as found or as not found.
func TestInitFoundClients(t *testing.T) {
	for _, tc := range []struct {
		name string
		exes []string
		want string
	}{
		{"nothing is found", nil, "claude-code:not found opencode:not found codex:not found"},
		{"two are found", []string{"opencode", "claude"}, "claude-code:found opencode:found codex:not found"},
		{"all three are found", []string{"claude", "opencode", "codex"}, "claude-code:found opencode:found codex:found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PATH", clientsPath(t, tc.exes...))
			var got []string
			for _, c := range foundClients() {
				got = append(got, c.name+":"+initFoundWord(c.found))
			}
			assert.Equal(t, tc.want, strings.Join(got, " "))
		})
	}
}

// The clients are offered by name; any number is chosen; a client found and chosen is asked whether its entry
// is written now, and a client not found has its entry printed. Where claude is on the PATH, the plugin is
// asked of — and not otherwise.
func TestInitAskClients(t *testing.T) {
	const menu = "Which clients should reach capsa? (any number, like 1,3; Enter: none)\n"
	const now = " now, with its own command? (no: the entry is printed, to add by hand) [Y/n]: "

	t.Run("all three are found", func(t *testing.T) {
		t.Setenv("PATH", clientsPath(t, "claude", "opencode", "codex"))
		var out bytes.Buffer
		in := &initOptions{}
		require.NoError(t, in.askClients(scripted("1,3\nn\ny\ny\n", &out)))
		assert.Equal(t, []chosenClient{{name: "claude-code"}, {name: "codex", writeNow: true}}, in.clients)
		assert.True(t, in.plugin)
		assert.Equal(t, menu+
			"  1) Claude Code (claude): found\n  2) OpenCode (opencode): found\n  3) Codex (codex): found\n"+
			"Choose []: Write the entry into Claude Code (claude)"+now+
			"Write the entry into Codex (codex)"+now+
			"Install capsa's plugin for Claude Code too (its two hooks), by claude's own commands? [y/N]: ", out.String())
	})

	t.Run("nothing is found", func(t *testing.T) {
		t.Setenv("PATH", clientsPath(t))
		var out bytes.Buffer
		in := &initOptions{}
		require.NoError(t, in.askClients(scripted("2\n", &out)))
		assert.Equal(t, []chosenClient{{name: "opencode"}}, in.clients, "offered although it is not on the PATH")
		assert.False(t, in.plugin, "claude is not on the PATH: the plugin is not asked of")
		assert.Equal(t, menu+
			"  1) Claude Code (claude): not found\n  2) OpenCode (opencode): not found\n  3) Codex (codex): not found\n"+
			"Choose []: OpenCode (opencode) is not on the PATH: its entry is printed, to add once the client is installed\n", out.String())
	})

	t.Run("a line that is no choice is asked again", func(t *testing.T) {
		t.Setenv("PATH", clientsPath(t))
		var out bytes.Buffer
		in := &initOptions{}
		require.NoError(t, in.askClients(scripted("4\n1 2\n", &out)))
		assert.Equal(t, []chosenClient{{name: "claude-code"}, {name: "opencode"}}, in.clients)
		assert.Contains(t, out.String(), "choose numbers from 1 to 3, apart by commas, all, or press Enter\n")
		assert.Equal(t, 2, strings.Count(out.String(), "Choose []: "))
	})

	t.Run("Enter is none and all is every client", func(t *testing.T) {
		t.Setenv("PATH", clientsPath(t, "codex"))
		var out bytes.Buffer
		in := &initOptions{}
		require.NoError(t, in.askClients(scripted("\n", &out)))
		assert.Empty(t, in.clients, "Enter: none")
		require.NoError(t, in.askClients(scripted("all\ny\n", &out)))
		assert.Equal(t, []chosenClient{{name: "claude-code"}, {name: "opencode"}, {name: "codex", writeNow: true}}, in.clients)
	})

	// A quit at the question of writing ends the setup: no client is chosen.
	t.Setenv("PATH", clientsPath(t, "opencode"))
	var out bytes.Buffer
	in := &initOptions{}
	require.ErrorIs(t, in.askClients(scripted("2\nq\n", &out)), errInitQuit)
	assert.Empty(t, in.clients)
}

func TestInitChoice(t *testing.T) {
	for _, tc := range []struct {
		line string
		want []int
		ok   bool
	}{
		{"", nil, true},
		{"all", []int{0, 1, 2}, true},
		{"1,3", []int{0, 2}, true},
		{"3 1", []int{0, 2}, true},
		{"2, 2", []int{1}, true},
		{" ALL ", []int{0, 1, 2}, true},
		{"0", nil, false},
		{"4", nil, false},
		{"1,x", nil, false},
	} {
		got, ok := initChoice(tc.line, 3)
		assert.Equal(t, tc.ok, ok, tc.line)
		assert.Equal(t, tc.want, got, tc.line)
	}
}

// The plugin is installed by claude's own two commands; one that fails is an error naming its exit status.
func TestInitPluginInstall(t *testing.T) {
	skipShellClient(t)
	argsFile, _ := stubOnPATH(t, "claude")
	var out bytes.Buffer
	require.NoError(t, initPluginInstall(t.Context(), &out))
	assert.Equal(t, "plugin\ninstall\ncapsa@capsa\n", stubFile(t, argsFile), "the marketplace, then the plugin")

	t.Setenv("STUB_EXIT", "3")
	t.Setenv("STUB_ARGS", argsFile+"-again")
	err := initPluginInstall(t.Context(), &out)
	require.ErrorContains(t, err, "`claude plugin marketplace add svetlovtech/capsa` exited 3")
}

// The setup at the command hands capsa to a client it finds: the entry is the bridge's, written by the
// client's own command with the reference the client documents in the place of the token, and the agent's
// token is in no argument. The plugin, asked for, is installed by claude's commands — and a command that
// fails is said, while the run ends well. The clients are stubs on a PATH of the test's own; the database is
// the tests' server's.
func TestInitSetupHandsCapsaToTheClients(t *testing.T) {
	skipShellClient(t)
	clearSettings(t)
	useTerminal(t, true)
	useDockerPath(t, true)
	useProbe(t, func(string) error { return nil })
	run := func(t *testing.T, exe, answers, exit string) (initDoc, string, string, string) {
		t.Helper()
		useDocker(t, &fakeDocker{})
		port := initDockerReady(t)
		home := filepath.Join(t.TempDir(), "home")
		httpPort := freePort(t)
		useAsk(t, answers)
		argsFile, _ := stubOnPATH(t, exe)
		t.Setenv("STUB_EXIT", exit)
		code, out, doc := initRun(t, "init", "--home", home, "--http-port", httpPort, "--database-port", port)
		require.Equal(t, exitOK, code, out.stderr)
		assert.Equal(t, initModeDocker, doc.Server.Mode)
		assert.NotContains(t, out.stderr, doc.Tokens[1].Token, "a token is on stderr never")
		return doc, out.stderr, stubFile(t, argsFile), httpPort
	}

	// Compose, no embeddings, no reranker; OpenCode chosen and written now.
	doc, stderr, args, httpPort := run(t, "opencode", "1\n\n\n2\ny\n", "0")
	require.Len(t, doc.Clients, 1)
	assert.Equal(t, "opencode", doc.Clients[0].Client)
	assert.Equal(t, transportStdio, doc.Clients[0].Transport)
	assert.Contains(t, args, "mcp\nadd\ncapsa\n--env\nCAPSA_SERVER_URL=http://127.0.0.1:"+httpPort+"\n--env\nCAPSA_TOKEN={env:CAPSA_TOKEN}\n--\n")
	assert.Contains(t, doc.Clients[0].Command, "--env CAPSA_SERVER_URL=http://127.0.0.1:"+httpPort+" ")
	assert.NotContains(t, args, doc.Tokens[1].Token, "the reference stands in the place of the token")
	require.NotNil(t, doc.Applied)
	assert.Equal(t, exitOK, doc.Applied.ExitCode)
	assert.NotContains(t, stderr, "plugin:", "claude is not on the PATH: the plugin is not asked of")

	// Claude Code chosen and written now, and the plugin asked for: the plugin's commands ran last.
	doc, stderr, args, _ = run(t, "claude", "1\n\n\n1\ny\ny\n", "0")
	require.Len(t, doc.Clients, 1)
	assert.Equal(t, "claude-code", doc.Clients[0].Client)
	assert.Equal(t, "plugin\ninstall\ncapsa@capsa\n", args)
	assert.Contains(t, stderr, "plugin: capsa's plugin is installed for Claude Code (capsa@capsa)\n")

	// No client, the plugin asked for, and its command fails: said with its exit status, and the run ends well.
	doc, stderr, args, _ = run(t, "claude", "1\n\n\n\ny\n", "4")
	assert.Empty(t, doc.Clients)
	assert.Equal(t, "plugin\nmarketplace\nadd\nsvetlovtech/capsa\n", args, "the marketplace first, and the plugin never")
	assert.Contains(t, stderr, "plugin: not installed — `claude plugin marketplace add svetlovtech/capsa` exited 4; "+
		"by hand: claude plugin marketplace add svetlovtech/capsa && claude plugin install capsa@capsa\n")
}
