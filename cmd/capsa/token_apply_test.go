package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// flagApply is the flag of `token create` that runs the client's own command.
const flagApply = "--apply"

// stubOnPATH puts a script on the test's PATH under exe's name: it writes its
// arguments one a line to the file STUB_ARGS names, its environment to the
// file STUB_ENV names, echoes its arguments, and exits with STUB_EXIT. The
// three are the stub's own: applyEnvKeys carries them to the child.
func stubOnPATH(t *testing.T, exe string) (argsFile, envFile string) {
	t.Helper()
	dir := t.TempDir()
	argsFile, envFile = filepath.Join(dir, "args"), filepath.Join(dir, "env")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$STUB_ARGS\"\n/usr/bin/env > \"$STUB_ENV\"\nprintf '%s\\n' \"$@\"\nexit \"${STUB_EXIT:-0}\"\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, exe), []byte(script), 0o700))
	t.Setenv("PATH", dir)
	t.Setenv("STUB_ARGS", argsFile)
	t.Setenv("STUB_ENV", envFile)
	t.Setenv("STUB_EXIT", "0")
	prev := applyEnvKeys
	applyEnvKeys = append(slices.Clone(prev), "STUB_ARGS", "STUB_EXIT", "STUB_ENV")
	t.Cleanup(func() { applyEnvKeys = prev })
	return argsFile, envFile
}

// stubFile is what a stub wrote.
func stubFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(raw)
}

// appliedOf is the `applied` of an answer.
func appliedOf(t *testing.T, got map[string]any) map[string]any {
	t.Helper()
	ap, ok := got["applied"].(map[string]any)
	require.True(t, ok, "no applied in %v", got)
	return ap
}

// `--apply` runs the client's own command for the token it just made, with
// the reference the vendor documents where the token goes: the token is in
// neither the child's arguments nor its environment, the answer names the
// variable to set before the client runs, and the child sees a small
// environment — not capsa's own token, not the configuration.
func TestTokenCreateApply(t *testing.T) {
	clearSettings(t)
	scratch(t)
	exe, err := os.Executable()
	require.NoError(t, err)
	envFile := filepath.Join(t.TempDir(), "capsa.env")
	require.NoError(t, os.WriteFile(envFile, []byte("CAPSA_LOG_LEVEL=debug\n"), 0o600))
	t.Setenv("ENV_FILE", envFile)
	t.Setenv(envHTTPAddr, addrLoopback8116)
	t.Setenv(tokenEnv, "mem_of-the-shell") // capsa's own: the child must not see it
	const url = "http://127.0.0.1:8116/mcp"
	tests := []struct {
		name, stub string
		args       []string // the client, then the flags after --client
		want       []string // the child's arguments, one a line
		command    string   // as the document shows it
	}{
		{"opencode over http", clientOpencode, []string{clientOpencode},
			[]string{"mcp", "add", "capsa", "--url", url, "--header", "Authorization=Bearer {env:CAPSA_TOKEN}"},
			"opencode mcp add capsa --url " + url + " --header 'Authorization=Bearer {env:CAPSA_TOKEN}'"},
		{"claude code over http", "claude", []string{"claude-code"},
			[]string{"mcp", "add", "--transport", "http", "capsa", url, "--header", "Authorization: Bearer ${CAPSA_TOKEN}"},
			"claude mcp add --transport http capsa " + url + " --header 'Authorization: Bearer ${CAPSA_TOKEN}'"},
		{"codex over http", "codex", []string{"codex"},
			[]string{"mcp", "add", "capsa", "--url", url, "--bearer-token-env-var", tokenEnv},
			"codex mcp add capsa --url " + url + " --bearer-token-env-var " + tokenEnv},
		{"opencode over stdio", clientOpencode, []string{clientOpencode, flagTransport, transportStdio},
			[]string{"mcp", "add", "capsa", "--env", "ENV_FILE=" + envFile, "--env", "CAPSA_TOKEN={env:CAPSA_TOKEN}", "--", exe, cmdMCP},
			fmt.Sprintf("opencode mcp add capsa --env ENV_FILE=%s --env 'CAPSA_TOKEN={env:CAPSA_TOKEN}' -- %s mcp", envFile, exe)},
		{"claude code over stdio", "claude", []string{"claude-code", flagTransport, transportStdio},
			[]string{"mcp", "add", "--transport", "stdio", "capsa", "--env", "ENV_FILE=" + envFile, "--env", "CAPSA_TOKEN=${CAPSA_TOKEN}", "--", exe, cmdMCP},
			fmt.Sprintf("claude mcp add --transport stdio capsa --env ENV_FILE=%s --env 'CAPSA_TOKEN=${CAPSA_TOKEN}' -- %s mcp", envFile, exe)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			argsFile, envPath := stubOnPATH(t, tt.stub)
			code, out := runArgs(t, append([]string{cmdToken, cmdTokenCreate, flagName, strings.ReplaceAll(tt.name, " ", "-"), flagApply, flagClient}, tt.args...)...)
			require.Equal(t, exitOK, code, out.stderr)
			got := mustJSON(t, out)
			token, _ := got[cmdToken].(string)
			require.True(t, strings.HasPrefix(token, "mem_"))
			require.Contains(t, got, "client_config", "the entry is printed whatever the apply ended in")
			ap := appliedOf(t, got)
			assert.Equal(t, tt.command, ap["command"], "as run: the reference where the token goes")
			assert.EqualValues(t, exitOK, ap["exit_code"])
			assert.Equal(t, []any{tokenEnv}, ap["env"], "the variable to set before the client runs")
			assert.Equal(t, "the entry reads CAPSA_TOKEN from the client's environment: set it to this token before the client runs", ap["note"])
			assert.NotContains(t, ap, "output", "a client that ended well shows nothing")
			assert.NotContains(t, asJSON(t, ap), token)
			assert.Equal(t, strings.Join(tt.want, "\n")+"\n", stubFile(t, argsFile), "the child's arguments")
			env := stubFile(t, envPath)
			assert.Contains(t, env, "STUB_ARGS="+argsFile+"\n", "the stub's own variables reach it")
			assert.NotContains(t, env, token, "the token reaches the child in no way")
			assert.NotContains(t, env, tokenEnv+"=", "capsa's own CAPSA_TOKEN does not reach it")
			assert.NotContains(t, env, envHelixURL, "nor the configuration")
		})
	}

	t.Run("a failing client", func(t *testing.T) {
		_, _ = stubOnPATH(t, clientOpencode)
		t.Setenv("STUB_EXIT", "3")
		code, out := runArgs(t, cmdToken, cmdTokenCreate, flagName, "fails", flagApply, flagClient, clientOpencode)
		assert.Equal(t, exitFail, code)
		got := mustJSON(t, out)
		token, _ := got[cmdToken].(string)
		require.Contains(t, got, "client_config", "the entry is still printed, to be added by hand")
		ap := appliedOf(t, got)
		assert.EqualValues(t, 3, ap["exit_code"])
		assert.Contains(t, ap["output"], "mcp", "the client's last lines")
		assert.NotContains(t, asJSON(t, ap), token)
		assert.Contains(t, out.stderr, "exited 3")
		assert.Contains(t, out.stderr, "add it by hand")
	})

	t.Run("a client absent from PATH", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		code, out := runArgs(t, cmdToken, cmdTokenCreate, flagName, "absent", flagApply, flagClient, clientOpencode)
		assert.Equal(t, exitFail, code)
		got := mustJSON(t, out)
		require.Contains(t, got, "client_config", "the entry is printed")
		assert.Nil(t, got["applied"], "applied is null: nothing ran")
		assert.Contains(t, got["note"], "opencode is not on PATH")
		assert.Contains(t, out.stderr, "is not on PATH")
	})

	t.Run("a refused token runs nothing", func(t *testing.T) {
		_, _ = stubOnPATH(t, clientOpencode)
		code, out := runArgs(t, cmdToken, cmdTokenCreate, flagName, "taken", flagApply, flagClient, clientOpencode)
		require.Equal(t, exitOK, code, out.stderr)
		argsFile, _ := stubOnPATH(t, clientOpencode)
		code, out = runArgs(t, cmdToken, cmdTokenCreate, flagName, "taken", flagApply, flagClient, clientOpencode)
		assert.Equal(t, exitFail, code, "a name is unique")
		assert.Empty(t, out.stdout)
		assert.NoFileExists(t, argsFile)
	})
}

// A client whose documentation puts no reference where the token goes gets
// the token once, in the child's arguments: the answer says so, and the
// token is masked in the command and in the client's lines.
func TestApplyEntryByArguments(t *testing.T) {
	argsFile, _ := stubOnPATH(t, clientOpencode)
	t.Setenv("STUB_EXIT", "1")
	const token = "mem_plaintext"
	e := &clientEntry{client: client{name: "plain", place: "p", command: func(x clientArgs) []string {
		return []string{clientOpencode, x.token}
	}}, transport: transportHTTP}
	ap, note, err := applyEntry(context.Background(), e, token)
	require.EqualError(t, err, "opencode exited 1: the entry is in client_config — add it by hand")
	assert.Empty(t, note)
	assert.Equal(t, "opencode "+maskedToken, ap.Command)
	assert.Nil(t, ap.Env, "no variable to set")
	assert.Contains(t, ap.Note, "arguments")
	assert.Equal(t, maskedToken, ap.Output, "the client's line, the token redacted")
	assert.Equal(t, token+"\n", stubFile(t, argsFile), "the token reached the child's arguments")
}

// lastLines keeps the end of a client's output: what explains a failure.
func TestLastLines(t *testing.T) {
	assert.Equal(t, "", lastLines("  \n"))
	assert.Equal(t, "one", lastLines("one\n"))
	assert.Equal(t, "two\nthree\nfour\nfive\nsix", lastLines("one\ntwo\nthree\nfour\nfive\nsix\n"))
}
