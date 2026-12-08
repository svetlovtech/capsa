package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// flagApply is the flag of `token create` that runs the client's own command.
const flagApply = "--apply"

// inToken stands for the token in a table's expected arguments.
const inToken = "<the token>"

// What the answer says of a token's way into a client's entry.
const (
	noteReadsEnv    = "the entry reads CAPSA_TOKEN from the client's environment: set it to this token before the client runs"
	noteInArguments = "the token is in the command's arguments, and so in the client's file"
)

// interruptDelay is how long after the wait begins the test cancels the
// context: a moment, as a signal would arrive. Which of the two right answers
// comes out is not asserted.
const interruptDelay = 100 * time.Millisecond

// sleepingStub is a client that never ends on its own: it sleeps until it is
// stopped. `exec` makes sleep the process itself, so nothing outlives it to
// hold the output open.
const sleepingStub = "#!/bin/sh\nexec /bin/sleep 30\n"

// scriptOnPATH puts a script on the test's PATH under exe's name: the lookup
// finds it, and what it does is the script's.
func scriptOnPATH(t *testing.T, exe, script string) {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, exe), []byte(script), 0o700))
	t.Setenv("PATH", dir)
}

// noSuchInterpreter is a client that cannot start: its interpreter line names
// a program that is not there. The lookup finds the script; the start fails
// with no exit status.
const noSuchInterpreter = "#!/no-such-interpreter\n"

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
// environment — not capsa's own token, not the configuration. Codex over
// stdio is the one row the other way: the token is one argument's value, and
// the answer's note says so.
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
		want       []string // the child's arguments, one a line; inToken stands for the token
		command    string   // as the document shows it: the token masked
		env        []any    // the variables the entry reads from the client's environment
		note       string
	}{
		{"opencode over http", clientOpencode, []string{clientOpencode},
			[]string{"mcp", "add", "capsa", "--url", url, "--header", "Authorization=Bearer {env:CAPSA_TOKEN}"},
			"opencode mcp add capsa --url " + url + " --header 'Authorization=Bearer {env:CAPSA_TOKEN}'",
			[]any{tokenEnv}, noteReadsEnv},
		{"claude code over http", "claude", []string{"claude-code"},
			[]string{"mcp", "add", "--transport", "http", "capsa", url, "--header", "Authorization: Bearer ${CAPSA_TOKEN}"},
			"claude mcp add --transport http capsa " + url + " --header 'Authorization: Bearer ${CAPSA_TOKEN}'",
			[]any{tokenEnv}, noteReadsEnv},
		{"codex over http", "codex", []string{"codex"},
			[]string{"mcp", "add", "capsa", "--url", url, "--bearer-token-env-var", tokenEnv},
			"codex mcp add capsa --url " + url + " --bearer-token-env-var " + tokenEnv,
			[]any{tokenEnv}, noteReadsEnv},
		{"opencode over stdio", clientOpencode, []string{clientOpencode, flagTransport, transportStdio},
			[]string{"mcp", "add", "capsa", "--env", "ENV_FILE=" + envFile, "--env", "CAPSA_TOKEN={env:CAPSA_TOKEN}", "--", exe, cmdMCP},
			fmt.Sprintf("opencode mcp add capsa --env ENV_FILE=%s --env 'CAPSA_TOKEN={env:CAPSA_TOKEN}' -- %s mcp", envFile, exe),
			[]any{tokenEnv}, noteReadsEnv},
		{"claude code over stdio", "claude", []string{"claude-code", flagTransport, transportStdio},
			[]string{"mcp", "add", "--transport", "stdio", "capsa", "--env", "ENV_FILE=" + envFile, "--env", "CAPSA_TOKEN=${CAPSA_TOKEN}", "--", exe, cmdMCP},
			fmt.Sprintf("claude mcp add --transport stdio capsa --env ENV_FILE=%s --env 'CAPSA_TOKEN=${CAPSA_TOKEN}' -- %s mcp", envFile, exe),
			[]any{tokenEnv}, noteReadsEnv},
		// Codex over stdio documents no reference for the environment it
		// sets: the token is one argument's value, `CAPSA_TOKEN=<token>`.
		{"codex over stdio", "codex", []string{"codex", flagTransport, transportStdio},
			[]string{"mcp", "add", "capsa", "--env", "ENV_FILE=" + envFile, "--env", "CAPSA_TOKEN=" + inToken, "--", exe, cmdMCP},
			"codex mcp add capsa --env ENV_FILE=" + envFile + " --env CAPSA_TOKEN=" + maskedToken + " -- " + exe + " mcp",
			nil, noteInArguments},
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
			assert.Equal(t, tt.command, ap["command"], "as run: the reference where the token goes, the token masked")
			assert.EqualValues(t, exitOK, ap["exit_code"])
			if tt.env == nil {
				assert.NotContains(t, ap, "env", "no variable to set: the token is in the command's arguments")
			} else {
				assert.Equal(t, tt.env, ap["env"], "the variable to set before the client runs")
			}
			assert.Equal(t, tt.note, ap["note"])
			assert.NotContains(t, ap, "output", "a client that ended well shows nothing")
			assert.NotContains(t, asJSON(t, ap), token)
			assert.Equal(t, strings.ReplaceAll(strings.Join(tt.want, "\n"), inToken, token)+"\n", stubFile(t, argsFile), "the child's arguments")
			env := stubFile(t, envPath)
			assert.Contains(t, env, "STUB_ARGS="+argsFile+"\n", "the stub's own variables reach it")
			assert.NotContains(t, env, token, "the token does not reach the child's environment")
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

	// Found on PATH, and it cannot start: its interpreter is not there.
	// Nothing ran, so there is no exit code to answer with — `applied: null`
	// and the note carry the error, not `exit_code: 0` beside it.
	t.Run("a client that cannot start", func(t *testing.T) {
		scriptOnPATH(t, clientOpencode, noSuchInterpreter)
		code, out := runArgs(t, cmdToken, cmdTokenCreate, flagName, "broken", flagApply, flagClient, clientOpencode)
		assert.Equal(t, exitFail, code)
		got := mustJSON(t, out)
		token, _ := got[cmdToken].(string)
		require.True(t, strings.HasPrefix(token, "mem_"), "the token is printed: the command ends in an error")
		assert.Contains(t, got, "client_config", "the entry is printed, to be added by hand")
		assert.Nil(t, got["applied"], "applied is null: nothing ran")
		assert.Contains(t, got["note"], "opencode did not run: ")
		assert.Contains(t, got["note"], "no such file", "the error's text")
		assert.Contains(t, got["note"], "add the entry in client_config by hand")
		assert.Contains(t, out.stderr, "opencode did not run")
		assert.NotContains(t, out.stderr, token)
		assert.NotContains(t, out.stderr, "exit_code")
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

// An interrupt while the client's command runs does not lose the token: the
// command is stopped, and the document — the token and applied together — is
// printed before the command ends with exit 1. The context is cancelled a
// moment after the wait begins, as a signal would cancel it: no test sends
// one. The client never started, or was stopped: both are right — the first
// on a slow machine — and no interval is asserted.
func TestTokenCreateApplyInterrupted(t *testing.T) {
	clearSettings(t)
	scratch(t)
	t.Setenv(envHTTPAddr, addrLoopback8116)
	scriptOnPATH(t, clientOpencode, sleepingStub)
	cancelApplyAfter(t)

	code, out := runArgs(t, cmdToken, cmdTokenCreate, flagName, "interrupted", flagApply, flagClient, clientOpencode)
	assert.Equal(t, exitFail, code, "an interrupted wait fails the command")
	got := mustJSON(t, out)
	token, _ := got[cmdToken].(string)
	assert.True(t, strings.HasPrefix(token, "mem_"), "the token is printed before the command ends")
	assert.Contains(t, got, "client_config", "and the entry with it")
	if ap, ok := got["applied"].(map[string]any); ok {
		assert.NotEqualValues(t, exitOK, ap["exit_code"], "the client was stopped")
		assert.NotContains(t, asJSON(t, ap), token)
	} else {
		assert.Nil(t, got["applied"], "applied is null: the client never started")
		assert.Contains(t, got["note"], "interrupted")
	}
	assert.Contains(t, out.stderr, "interrupted")
	assert.NotContains(t, out.stderr, token)
}

// cancelApplyAfter replaces the interrupt guard by a context cancelled a
// moment after the wait begins, as a signal would cancel it, and puts the
// guard back at the end.
func cancelApplyAfter(t *testing.T) {
	t.Helper()
	prev := applyContext
	applyContext = func(parent context.Context) (context.Context, context.CancelFunc) {
		ctx, cancel := context.WithCancel(parent)
		timer := time.AfterFunc(interruptDelay, cancel)
		return ctx, func() { timer.Stop(); cancel() }
	}
	t.Cleanup(func() { applyContext = prev })
}

// holdingStub is a client that leaves a child holding its output open — a
// wrapper's — and then waits itself, until it is stopped. The child's pid goes
// to the file STUB_PID names.
const holdingStub = "#!/bin/sh\n/bin/sleep 47 &\necho $! > \"$STUB_PID\"\nexec /bin/sleep 46\n"

// holdingDoneStub is holdingStub's that ends well at once: its child alone
// holds the output open.
const holdingDoneStub = "#!/bin/sh\n/bin/sleep 47 &\necho $! > \"$STUB_PID\"\necho done\n"

// holdingOnPATH puts a stub under exe on the PATH — it names its child's pid
// in a file — and stops that child by its pid at the end: it lives 47 seconds.
func holdingOnPATH(t *testing.T, exe, script string) {
	t.Helper()
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	require.NoError(t, os.WriteFile(filepath.Join(dir, exe), []byte(script), 0o700))
	t.Setenv("PATH", dir)
	t.Setenv("STUB_PID", pidFile)
	prev := applyEnvKeys
	applyEnvKeys = append(slices.Clone(prev), "STUB_PID")
	t.Cleanup(func() { applyEnvKeys = prev })
	t.Cleanup(func() {
		raw, err := os.ReadFile(pidFile)
		if err != nil {
			return
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
		if err != nil {
			return
		}
		if child, err := os.FindProcess(pid); err == nil {
			_ = child.Signal(syscall.SIGTERM)
		}
	})
}

// shortenApplyWait makes the bound of the wait a fraction of a second, so the
// tests of it end at once.
func shortenApplyWait(t *testing.T) {
	t.Helper()
	prev := applyWaitDelay
	applyWaitDelay = 200 * time.Millisecond
	t.Cleanup(func() { applyWaitDelay = prev })
}

// A child of the client's that holds the output open does not hold the wait
// after an interrupt: the command is stopped, the wait ends at the bound, and
// the document — the token and applied — is printed before the command ends
// with exit 1. The child lives 47 seconds; the bound is a fraction of a second,
// and the test's own bound is generous.
func TestTokenCreateApplyInterruptedWithAChildHoldingTheOutput(t *testing.T) {
	clearSettings(t)
	scratch(t)
	t.Setenv(envHTTPAddr, addrLoopback8116)
	holdingOnPATH(t, clientOpencode, holdingStub)
	cancelApplyAfter(t)
	shortenApplyWait(t)

	started := time.Now()
	code, out := runArgs(t, cmdToken, cmdTokenCreate, flagName, "held", flagApply, flagClient, clientOpencode)
	assert.Equal(t, exitFail, code, "an interrupted wait fails the command")
	assert.Less(t, time.Since(started), 30*time.Second, "the wait ends at the bound: the child lives 47 seconds")
	got := mustJSON(t, out)
	token, _ := got[cmdToken].(string)
	assert.True(t, strings.HasPrefix(token, "mem_"), "the token is printed before the command ends")
	ap := appliedOf(t, got)
	assert.NotEqualValues(t, exitOK, ap["exit_code"], "the client was stopped")
	assert.Contains(t, out.stderr, "interrupted")
	assert.NotContains(t, out.stderr, token)
}

// A client that ends well and leaves a child holding its output open ended
// well: the wait ends at the bound, and the answer is the client's success —
// not a command that did not run.
func TestTokenCreateApplyEndedWellWithAChildHoldingTheOutput(t *testing.T) {
	clearSettings(t)
	scratch(t)
	t.Setenv(envHTTPAddr, addrLoopback8116)
	holdingOnPATH(t, clientOpencode, holdingDoneStub)
	shortenApplyWait(t)

	started := time.Now()
	code, out := runArgs(t, cmdToken, cmdTokenCreate, flagName, "held-well", flagApply, flagClient, clientOpencode)
	assert.Equal(t, exitOK, code, out.stderr)
	assert.Less(t, time.Since(started), 30*time.Second, "the wait ends at the bound: the child lives 47 seconds")
	got := mustJSON(t, out)
	token, _ := got[cmdToken].(string)
	assert.True(t, strings.HasPrefix(token, "mem_"))
	ap := appliedOf(t, got)
	assert.EqualValues(t, exitOK, ap["exit_code"], "the client's own end")
	assert.NotContains(t, asJSON(t, ap), token)
}

// Interrupted before the client could start, nothing ran: applied is nil,
// the note says so, and the entry is to be added by hand — the answer a slow
// machine gives in the test above.
func TestApplyEntryInterruptedBeforeTheStart(t *testing.T) {
	scriptOnPATH(t, clientOpencode, sleepingStub)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	e := &clientEntry{client: client{name: "plain", place: "p", command: func(clientArgs) []string {
		return []string{clientOpencode}
	}}, transport: transportHTTP}
	ap, note, err := applyEntry(ctx, e, "mem_plaintext")
	const want = "opencode did not run: interrupted before it started — add the entry in client_config by hand"
	assert.Nil(t, ap)
	assert.EqualError(t, err, want)
	assert.Equal(t, want, note)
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
