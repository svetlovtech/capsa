package main

import (
	"os"
	"testing"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Without a token `capsa mcp` is a usage error; with an inactive one, a failure that does not echo it.
func TestMCPCmdNeedsAToken(t *testing.T) {
	clearSettings(t)
	scratch(t)
	t.Setenv(tokenEnv, "")
	t.Setenv("ENV_FILE", t.TempDir()+"/none.env")
	code, out := runArgs(t, cmdMCP)
	assert.Equal(t, exitUsage, code, out.stderr)
	assert.Contains(t, out.stderr, "CAPSA_TOKEN is required")
	assert.Contains(t, out.stderr, "capsa token create")
	assert.Empty(t, out.stdout, "nothing reaches stdout but the protocol")

	t.Setenv(tokenEnv, "mem_not_a_token")
	code, out = runArgs(t, cmdMCP)
	assert.Equal(t, exitFail, code, out.stderr)
	assert.Contains(t, out.stderr, "CAPSA_TOKEN is not an active token")
	assert.NotContains(t, out.stderr, "mem_not_a_token")
}

// The stdio server end to end: an SDK client lists the token's tools and calls one; closing it ends the command.
func TestMCPCmdOverStdio(t *testing.T) {
	clearSettings(t)
	scratch(t)
	t.Setenv(tokenEnv, "")
	// A token minted the way an operator would, with the CLI.
	code, out := runArgs(t, cmdToken, cmdTokenCreate, flagName, "agent", "--scopes", "read,write")
	require.Equal(t, exitOK, code, out.stderr)
	plain, _ := mustJSON(t, out)[cmdToken].(string)
	require.Greater(t, len(plain), 20)
	t.Setenv(tokenEnv, plain)

	// The command reads the protocol from a pipe we write to, and writes it to a pipe we read from.
	inR, inW, err := os.Pipe()
	require.NoError(t, err)
	outR, outW, err := os.Pipe()
	require.NoError(t, err)
	prevIn, prevOut := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = inR, outW
	t.Cleanup(func() { os.Stdin, os.Stdout = prevIn, prevOut })
	t.Chdir(t.TempDir())
	prev := os.Args
	os.Args = []string{"capsa", cmdMCP}
	t.Cleanup(func() { os.Args = prev })

	done := make(chan int, 1)
	go func() { done <- run() }()

	client := gomcp.NewClient(&gomcp.Implementation{Name: "test", Version: "0"}, nil)
	cs, err := client.Connect(t.Context(), &gomcp.IOTransport{Reader: outR, Writer: inW}, &gomcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
	require.NoError(t, err)
	tools, err := cs.ListTools(t.Context(), nil)
	require.NoError(t, err)
	require.Len(t, tools.Tools, 15, "a read+write token's tools")
	assert.Equal(t, "memory_search", tools.Tools[0].Name)
	res, err := cs.CallTool(t.Context(), &gomcp.CallToolParams{Name: "memory_whoami", Arguments: map[string]any{}})
	require.NoError(t, err)
	require.False(t, res.IsError)
	assert.Contains(t, res.Content[0].(*gomcp.TextContent).Text, `"name":"agent"`)
	_, err = cs.CallTool(t.Context(), &gomcp.CallToolParams{Name: "memory_grep", Arguments: map[string]any{}})
	require.ErrorContains(t, err, "unknown tool", "a tool of a group the server does not hold is not callable")

	// The client goes away (closing its ends of the pipes): the server ends with success.
	require.NoError(t, cs.Close())
	assert.Equal(t, exitOK, <-done)
	_ = inR.Close()
	_ = outW.Close()
}

// With a server named, `capsa mcp` is the bridge and opens no database. A database named too is
// one door too many: a usage error that names the two settings, and nothing on stdout.
func TestMCPCmdOneDoorAtATime(t *testing.T) {
	clearSettings(t)
	t.Setenv("ENV_FILE", t.TempDir()+"/none.env")
	t.Setenv(tokenEnv, "mem_not_a_token")
	t.Setenv(serverEnv, "https://capsa.example.com")
	t.Setenv(envDatabaseURL, "postgres://nobody@127.0.0.1:1/capsa") // never opened: the door is refused first
	code, out := runArgs(t, cmdMCP)
	assert.Equal(t, exitUsage, code, out.stderr)
	assert.Contains(t, out.stderr, "CAPSA_DATABASE_URL and CAPSA_SERVER_URL are both set")
	assert.Empty(t, out.stdout, "nothing reaches stdout but the protocol")
}

// A server alone: `capsa mcp` is the bridge — a server not reached is a failure that names the
// setting, never the token — and a command that opens the database names the remedy.
func TestMCPCmdServerAlone(t *testing.T) {
	clearSettings(t)
	t.Setenv("ENV_FILE", t.TempDir()+"/none.env")
	t.Setenv(serverEnv, "http://"+closedPort(t))
	t.Setenv(tokenEnv, "mem_not_a_token")
	code, out := runArgs(t, cmdMCP)
	assert.Equal(t, exitFail, code, out.stderr)
	assert.Contains(t, out.stderr, "CAPSA_SERVER_URL")
	assert.NotContains(t, out.stderr, "mem_not_a_token")
	assert.Empty(t, out.stdout, "nothing reaches stdout but the protocol")

	code, out = runArgs(t, "stats")
	assert.Equal(t, exitFail, code, out.stderr)
	assert.Contains(t, out.stderr, "this command opens the database")
	assert.Contains(t, out.stderr, "capsa mcp, capsa import and capsa export are the server's clients")
}
