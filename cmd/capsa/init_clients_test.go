package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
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
			got := make([]string, 0, len(initFound))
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
		require.NoError(t, in.askClients(scripted("1,3\nn\ny\n"+"y\n", &out)))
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
		args := "" // empty when the client's command did not run
		if _, err := os.Stat(argsFile); err == nil {
			args = stubFile(t, argsFile)
		}
		return doc, out.stderr, args, httpPort
	}
	// Claude Code's settings are the test's own — under CLAUDE_CONFIG_DIR, never a client's on this machine.
	claudeDir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claudeDir)
	settings := filepath.Join(claudeDir, "settings.json")

	// Compose, no embeddings, no reranker; OpenCode chosen and written now.
	doc, stderr, args, httpPort := run(t, "opencode", "1\n\n\n2\ny\n", "0")
	require.Len(t, doc.Clients, 1)
	assert.Equal(t, "opencode", doc.Clients[0].Client)
	assert.Equal(t, transportStdio, doc.Clients[0].Transport)
	assert.Contains(t, args, "mcp\nadd\ncapsa\n--env\nCAPSA_SERVER_URL=http://127.0.0.1:"+httpPort+"\n--env\nCAPSA_TOKEN={env:CAPSA_TOKEN}\n--env\nCAPSA_DATABASE_URL=\n--\n")
	assert.Contains(t, doc.Clients[0].Command, "--env CAPSA_SERVER_URL=http://127.0.0.1:"+httpPort+" ")
	assert.NotContains(t, args, doc.Tokens[1].Token, "the reference stands in the place of the token")
	require.NotNil(t, doc.Applied)
	assert.Equal(t, exitOK, doc.Applied.ExitCode)
	assert.NotContains(t, stderr, "plugin:", "claude is not on the PATH: the plugin is not asked of")
	// The end in a person's words: what was made, where, the line the entry leaves, and the sentence.
	assert.Contains(t, stderr, "made: the home's env file; capsa's server, started by Docker Compose; the console's login "+doc.Login+
		" (its password in the document, shown once); the tokens admin and agent (in the document, shown once); "+
		"OpenCode's entry, written by its own command\n"+
		"where: "+doc.Home+"\n"+
		"left: OpenCode's entry reads CAPSA_TOKEN from its environment - set it once to the agent token, "+
		"in the document on stdout (tokens), before the client runs\n"+
		"say to the agent: \"Search your capsa memory before you answer, and store in it what is worth keeping.\"\n")
	assert.Equal(t, 1, strings.Count(stderr, "left: OpenCode"), "the client's own command ran once")
	assert.NoFileExists(t, settings, "OpenCode has no store the setup writes: no settings file is made")

	// Claude Code chosen and written now, and the plugin asked for: the plugin's commands ran last, and
	// the agent token went into the env of Claude Code's settings — its other keys as they were written,
	// the file the owner's alone — so the entry leaves nothing to set.
	require.NoError(t, os.WriteFile(settings, []byte("{\n  \"model\": \"opus\"\n}"), 0o644))
	doc, stderr, args, _ = run(t, "claude", "1\n\n\n1\ny\n"+"y\n", "0")
	require.Len(t, doc.Clients, 1)
	assert.Equal(t, "claude-code", doc.Clients[0].Client)
	assert.Equal(t, "plugin\ninstall\ncapsa@capsa\n", args)
	assert.Equal(t, "{\n  \"model\": \"opus\",\n  \"env\": {\n    \"CAPSA_TOKEN\": \""+doc.Tokens[1].Token+"\"\n  }\n}", stubFile(t, settings))
	assertOwnerOnly(t, settings)
	assert.Contains(t, stderr, "plugin: capsa's plugin is installed for Claude Code (capsa@capsa)\n")
	assert.Contains(t, stderr, "the tokens admin and agent (in the document, shown once); Claude Code's entry, written by its own command; "+
		"Claude Code's CAPSA_TOKEN, in the env of its settings; capsa's plugin for Claude Code\n")
	assert.NotContains(t, stderr, "left:", "the entry is written and its token set: nothing is left")
	require.NotNil(t, doc.Applied)
	assert.Empty(t, doc.Applied.Env)
	assert.Equal(t, "CAPSA_TOKEN is in Claude Code's settings, for every session: "+settings, doc.Applied.Note)

	// A settings file that is not strict JSON: said with its path, the file left as it stood, and the
	// line the entry leaves stands.
	require.NoError(t, os.WriteFile(settings, []byte("{\n  // my own\n}"), 0o644))
	_, stderr, _, _ = run(t, "claude", "1\n\n\n1\ny\n"+"y\n", "0")
	assert.Contains(t, stderr, "claude-code: CAPSA_TOKEN is not in Claude Code's settings ("+settings+": not strict JSON: invalid character '/'")
	assert.Equal(t, "{\n  // my own\n}", stubFile(t, settings))
	assert.Equal(t, 1, strings.Count(stderr, "left: Claude Code's entry reads CAPSA_TOKEN"), "the client's command ran once")

	// Chosen, and not written now: no file of the client is touched, and the entry is printed.
	other := filepath.Join(t.TempDir(), "claude")
	t.Setenv("CLAUDE_CONFIG_DIR", other)
	_, stderr, _, _ = run(t, "claude", "1\n\n\n1\nn\n"+"n\n", "0")
	assert.Contains(t, stderr, "left: Claude Code's entry is in the document on stdout (clients) - add it by hand\n")
	assert.NoFileExists(t, filepath.Join(other, "settings.json"), "the entry was not written: no store is written")

	// No client, the plugin asked for, and its command fails: said with its exit status, and the run ends well.
	doc, stderr, args, _ = run(t, "claude", "1\n\n\n\ny\n", "4")
	// No client chosen: the document carries the entry of the agent token for the client found on this machine,
	// with that token alone — not the admin's — and nothing of a token is on stderr.
	require.Len(t, doc.Clients, 1, "the agent token's entry is in the document")
	entry := doc.Clients[0]
	assert.Equal(t, "claude-code", entry.Client)
	assert.Equal(t, transportStdio, entry.Transport)
	var agent, admin string
	for _, tk := range doc.Tokens {
		switch tk.Name {
		case initAgentToken:
			agent = tk.Token
		case initAdminToken:
			admin = tk.Token
		}
	}
	require.NotEmpty(t, agent)
	require.NotEmpty(t, admin)
	raw, err := json.Marshal(entry)
	require.NoError(t, err)
	assert.Contains(t, string(raw), agent, "the entry carries the token init made")
	assert.NotContains(t, string(raw), admin, "and nothing else: not the admin token")
	assert.Contains(t, stderr, "left: Claude Code's entry is in the document on stdout (clients) - add it by hand\n")
	assert.NotContains(t, stderr, "no client has capsa's entry yet")
	assert.NotContains(t, stderr, agent, "a token is on stderr never")
	assert.Equal(t, "plugin\nmarketplace\nadd\nsvetlovtech/capsa\n", args, "the marketplace first, and the plugin never")
	assert.Contains(t, stderr, "plugin: not installed — `claude plugin marketplace add svetlovtech/capsa` exited 4; "+
		"by hand: claude plugin marketplace add svetlovtech/capsa && claude plugin install capsa@capsa\n")
}

// The end of a run is said in a person's words: three lines, and one for each client's entry that leaves
// something to do. Nothing secret is among them.
func TestInitPersonEnd(t *testing.T) {
	doc := &initDoc{Home: "/home/me/capsa", EnvFile: "/home/me/capsa/.env", Backup: "/home/me/capsa/.env.bak",
		Server: initServerView{Mode: initModeDatabase, Unit: "/home/me/capsa/capsa.service"},
		Login:  "me", Tokens: []initTokenView{{Name: "admin", Kept: true}, {Name: "agent", Token: "sk-capsa-x"}},
		Imports: []initImportView{{Slug: "kb", Stats: &service.ImportStats{Created: 12}}},
		handed:  []string{"OpenCode"}, unwritten: []string{"Claude Code"}}
	var out bytes.Buffer
	initPersonEnd(&out, doc)
	assert.Equal(t, "made: the home's env file, the old one kept as a backup; a systemd user unit for capsa serve (not enabled); "+
		"the console's login me; the tokens admin and agent (those that existed kept, the others in the document); "+
		"the bundle kb (12 concepts new)\n"+
		"where: /home/me/capsa\n"+
		"left: OpenCode's entry reads CAPSA_TOKEN from its environment - set it once to the agent token, "+
		"in the document on stdout (tokens), before the client runs\n"+
		"left: Claude Code's entry is in the document on stdout (clients) - add it by hand\n"+
		"say to the agent: \"Search your capsa memory before you answer, and store in it what is worth keeping.\"\n", out.String())
	assert.NotContains(t, out.String(), "sk-capsa-x", "a token is on stderr never")

	// A written entry whose token is in the client's own file leaves nothing; one not written is named.
	doc = &initDoc{}
	doc.noteClient("Codex", true)
	assert.Empty(t, doc.handed)
	assert.Empty(t, doc.unwritten)
	doc.Applied = &applied{Env: []string{tokenEnv}}
	doc.noteClient("OpenCode", true)
	doc.noteClient("Codex", false)
	assert.Equal(t, []string{"OpenCode"}, doc.handed)
	assert.Equal(t, []string{"Codex"}, doc.unwritten)
	assert.Equal(t, "OpenCode", initClientLabel("opencode"))
	assert.Equal(t, "cursor", initClientLabel("cursor"))

	// A client whose token the setup put in its store is among what was made, and leaves nothing: the
	// line that says no client has an entry is not said then.
	out.Reset()
	initPersonEnd(&out, &initDoc{Home: "/home/me/capsa", served: []string{"Claude Code"}, stored: true})
	assert.Equal(t, "made: the home's env file; Claude Code's entry, written by its own command; Claude Code's CAPSA_TOKEN, "+
		"in the env of its settings\nwhere: /home/me/capsa\n"+
		"say to the agent: \"Search your capsa memory before you answer, and store in it what is worth keeping.\"\n", out.String())
}
