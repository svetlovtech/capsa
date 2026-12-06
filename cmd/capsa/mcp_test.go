package main

import (
	"os"
	"testing"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// `capsa mcp` without a token is a usage error that says where the token
// comes from; with one that is not active, a failure that does not echo it.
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

// The stdio server, end to end: the command's own stdin and stdout carry the
// protocol, and the SDK's client — as a local MCP client would — lists the
// token's tools and calls one. Closing the client ends the command.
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

	// The command reads the protocol from a pipe we write to, and writes it
	// to a pipe we read from.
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
	require.Len(t, tools.Tools, 19, "a read+write token's tools: task_note joined the writer's (P3b)")
	assert.Equal(t, "memory_search", tools.Tools[0].Name)
	res, err := cs.CallTool(t.Context(), &gomcp.CallToolParams{Name: "memory_whoami", Arguments: map[string]any{}})
	require.NoError(t, err)
	require.False(t, res.IsError)
	assert.Contains(t, res.Content[0].(*gomcp.TextContent).Text, `"name":"agent"`)
	res, err = cs.CallTool(t.Context(), &gomcp.CallToolParams{Name: "skill_put", Arguments: map[string]any{"bundle": "ops", "name": "x", "description": "d", "body": "b"}})
	require.NoError(t, err)
	assert.True(t, res.IsError, "a tool the token's scopes leave out is refused")

	// The client goes away (closing its ends of the pipes): the server ends
	// with success.
	require.NoError(t, cs.Close())
	assert.Equal(t, exitOK, <-done)
	_ = inR.Close()
	_ = outW.Close()
}
