package main

import (
	"bufio"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/mcp"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// Without CAPSA_SERVER_URL `capsa mcp` is a usage error, whatever else is named:
// it is the bridge of a server, and the answer names the server's setting and the
// token's, before anything is read.
func TestMCPCmdNeedsTheServer(t *testing.T) {
	clearSettings(t)
	t.Setenv("ENV_FILE", t.TempDir()+"/none.env")
	code, out := runArgs(t, cmdMCP)
	assert.Equal(t, exitUsage, code, out.stderr)
	assert.Contains(t, out.stderr, "CAPSA_SERVER_URL is required")
	assert.Contains(t, out.stderr, "CAPSA_TOKEN")
	assert.Contains(t, out.stderr, "bridge of a server")
	assert.Empty(t, out.stdout, "nothing reaches stdout but the protocol")

	// A database named alone is the same answer: the bridge is the one door.
	t.Setenv(envDatabaseURL, "postgres://nobody@127.0.0.1:1/capsa")
	code, out = runArgs(t, cmdMCP)
	assert.Equal(t, exitUsage, code, out.stderr)
	assert.Contains(t, out.stderr, "CAPSA_SERVER_URL is required")
	assert.Empty(t, out.stdout, "nothing reaches stdout but the protocol")
}

// The token is asked for after the server is named: without it, a usage error.
func TestMCPCmdNeedsAToken(t *testing.T) {
	clearSettings(t)
	t.Setenv("ENV_FILE", t.TempDir()+"/none.env")
	t.Setenv(serverEnv, "https://capsa.example.com")
	code, out := runArgs(t, cmdMCP)
	assert.Equal(t, exitUsage, code, out.stderr)
	assert.Contains(t, out.stderr, "CAPSA_TOKEN is required")
	assert.Contains(t, out.stderr, "capsa token create")
	assert.Empty(t, out.stdout, "nothing reaches stdout but the protocol")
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

// mcpDoor starts the server's own /mcp on a real server, the door the bridge is
// carried to, with one token of read,write. It needs a database: teststore's.
func mcpDoor(t *testing.T) (address, token string) {
	t.Helper()
	repo := teststore.Store(t)
	svc := service.New(repo, embed.NewFake(store.VectorDim), slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{})
	srv := mcp.New(svc, mcp.Options{Version: "test"})
	plain, _, err := svc.CreateToken(t.Context(), "test", "agent", []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	server := httptest.NewServer(srv.Handler())
	t.Cleanup(server.Close)
	return server.URL, plain
}

// The bridge against the real door, through the command: one tools/list asked over the bridge
// is answered with the door's catalog, and the end of stdin ends the command with success. A
// token the door refuses is a failure that names CAPSA_TOKEN and never echoes it, answered
// before stdin is read.
func TestMCPCmdBridgeToTheDoor(t *testing.T) {
	address, plain := mcpDoor(t)
	clearSettings(t)
	t.Setenv("ENV_FILE", t.TempDir()+"/none.env")
	t.Setenv(serverEnv, address)

	// A token the door refuses: the ping of the start fails, exit 1, no echo.
	t.Setenv(tokenEnv, "mem_not_a_token")
	code, out := runArgs(t, cmdMCP)
	require.Equal(t, exitFail, code, out.stderr)
	assert.Contains(t, out.stderr, "CAPSA_TOKEN is not an active token")
	assert.NotContains(t, out.stderr, "mem_not_a_token")
	assert.Empty(t, out.stdout, "nothing reaches stdout but the protocol")

	// The token's tools, carried: one line in, one answer out, stdin's end ends it.
	t.Setenv(tokenEnv, plain)
	inR, inW, err := os.Pipe()
	require.NoError(t, err)
	outR, outW, err := os.Pipe()
	require.NoError(t, err)
	prevIn, prevOut := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = inR, outW
	t.Cleanup(func() { os.Stdin, os.Stdout = prevIn, prevOut })
	prev := os.Args
	os.Args = []string{"capsa", cmdMCP}
	t.Cleanup(func() { os.Args = prev })

	done := make(chan int, 1)
	go func() { done <- run() }()

	line := make(chan string, 1)
	go func() {
		r := bufio.NewReader(outR)
		l, err := r.ReadString('\n')
		require.NoError(t, err)
		line <- l
	}()
	asked := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"test","version":"0"},"io.modelcontextprotocol/clientCapabilities":{}}}}`
	_, err = inW.Write([]byte(asked + "\n"))
	require.NoError(t, err)

	select {
	case got := <-line:
		assert.Contains(t, got, `"id":1`)
		assert.Contains(t, got, `"tools"`)
		assert.Contains(t, got, "memory_search")
	case <-time.After(30 * time.Second):
		t.Fatal("the bridge did not answer tools/list")
	}
	// The writer's end closed: the bridge reads EOF and ends with success.
	require.NoError(t, inW.Close())
	assert.Equal(t, exitOK, <-done, "the end of stdin ends the bridge with success")
	_ = inR.Close()
	_ = outW.Close()
}
