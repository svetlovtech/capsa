package main

import (
	"bufio"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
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

// Without CAPSA_SERVER_URL `capsa mcp` is a usage error, whatever else is named: it is the bridge of a
// server, and the answer names the server's setting and the token's — the same with nothing named at
// all and with a database named alone.
func TestMCPCmdNeedsTheServer(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
	}{
		{"nothing named", nil},
		{"a database named alone: the bridge is the one door", map[string]string{envDatabaseURL: "postgres://nobody@127.0.0.1:1/capsa"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearSettings(t)
			t.Setenv("ENV_FILE", t.TempDir()+"/none.env")
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			code, out := runArgs(t, cmdMCP)
			assert.Equal(t, exitUsage, code, out.stderr)
			assert.Contains(t, out.stderr, "CAPSA_SERVER_URL is required")
			assert.Contains(t, out.stderr, "CAPSA_TOKEN")
			assert.Contains(t, out.stderr, "bridge of a server")
			assert.Empty(t, out.stdout, "nothing reaches stdout but the protocol")
		})
	}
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

// A server named in an env file alone is named: the files are read before the bridge is asked for one.
// The bridge then starts, and a server not reached is the failure of the start — not a usage error.
func TestMCPCmdServerFromEnvFile(t *testing.T) {
	clearSettings(t)
	path := filepath.Join(t.TempDir(), "bridge.env")
	t.Setenv("ENV_FILE", path)
	require.NoError(t, os.WriteFile(path, []byte("CAPSA_SERVER_URL=http://"+closedPort(t)+"\nCAPSA_TOKEN=mem_not_a_token\n"), 0o600))
	code, out := runArgs(t, cmdMCP)
	assert.Equal(t, exitFail, code, out.stderr)
	assert.Contains(t, out.stderr, "CAPSA_SERVER_URL")
	assert.NotContains(t, out.stderr, "mem_not_a_token")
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

// The entry of capsa init and of `token create` carries the database empty, and both run beside the home's
// env file, which names it: the empty value of the process stands over that file — it is read with what
// the environment holds — and the bridge starts. A file named by ENV_FILE, or a .env in the client's
// working directory, wins over the entry: its database is the other door, and the refusal stands.
func TestMCPCmdTheDatabaseLeftEmptyByTheEntry(t *testing.T) {
	clearSettings(t)
	t.Setenv("ENV_FILE", "")
	t.Chdir(t.TempDir()) // no .env here
	homeWithEnvFile(t, "CAPSA_DATABASE_URL=postgres://nobody@127.0.0.1:1/capsa\n")
	t.Setenv(serverEnv, "http://"+closedPort(t))
	t.Setenv(tokenEnv, "mem_not_a_token")
	t.Setenv(envDatabaseURL, "")
	code, out := runArgs(t, cmdMCP)
	assert.Equal(t, exitFail, code, out.stderr)
	assert.Contains(t, out.stderr, "CAPSA_SERVER_URL", "the bridge started: the server not reached")
	assert.NotContains(t, out.stderr, "both set", "and the home's file did not name the other door")
	assert.Empty(t, out.stdout, "nothing reaches stdout but the protocol")

	named := filepath.Join(t.TempDir(), "client.env")
	require.NoError(t, os.WriteFile(named, []byte("CAPSA_DATABASE_URL=postgres://nobody@127.0.0.1:1/capsa\n"), 0o600))
	t.Setenv("ENV_FILE", named)
	code, out = runArgs(t, cmdMCP)
	assert.Equal(t, exitUsage, code, out.stderr)
	assert.Contains(t, out.stderr, "CAPSA_DATABASE_URL and CAPSA_SERVER_URL are both set", "a named file wins over the entry")
	assert.Empty(t, out.stdout)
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
	t.Cleanup(func() { _ = inR.Close(); _ = inW.Close() })
	outR, outW, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() { _ = outR.Close(); _ = outW.Close() })
	prevIn, prevOut := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = inR, outW
	prev := os.Args
	os.Args = []string{"capsa", cmdMCP}
	t.Cleanup(func() { os.Args = prev })
	done := make(chan int, 1)
	go func() { done <- run() }()

	// endBridge closes the writer's end and waits for the bridge to end. The cleanup runs it before the
	// streams go back, on the way out of a failure too — and they go back over a bridge that has ended:
	// the process's streams are the bridge's until it is joined. One that does not end at the end of
	// stdin has the other two ends of its pipes closed under it; one that does not end then has failed
	// the test, and the streams are left to it.
	var once sync.Once
	var exit int
	var joined bool
	waitBridge := func() bool {
		select {
		case exit = <-done:
			return true
		case <-time.After(30 * time.Second):
			return false
		}
	}
	endBridge := func() {
		once.Do(func() {
			_ = inW.Close()
			if joined = waitBridge(); joined {
				return
			}
			_ = inR.Close()
			_ = outW.Close()
			joined = waitBridge()
			if !joined {
				t.Error("the bridge did not end at the end of stdin, nor with its pipes closed under it")
			}
		})
	}
	t.Cleanup(func() {
		endBridge()
		if joined {
			os.Stdin, os.Stdout = prevIn, prevOut
		}
	})

	line := make(chan string, 1)
	go func() {
		l, err := bufio.NewReader(outR).ReadString('\n')
		if err == nil {
			line <- l
		}
	}()
	asked := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"test","version":"0"},"io.modelcontextprotocol/clientCapabilities":{}}}}`
	_, err = inW.WriteString(asked + "\n")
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
	endBridge()
	assert.Equal(t, exitOK, exit, "the end of stdin ends the bridge with success")
}
