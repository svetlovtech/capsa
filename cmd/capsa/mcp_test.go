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

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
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

// The entry of capsa init and of `token create` carries the database empty, and the bridge runs beside
// the home's env file, which names it. A database a file names is no second door while the environment
// names the server — the home's file and a file named by ENV_FILE alike: a file is the server's own
// configuration on this machine, and the bridge takes the environment's two values, wherever it runs.
func TestMCPCmdTheDatabaseLeftEmptyByTheEntry(t *testing.T) {
	const dsn = "postgres://nobody@127.0.0.1:1/capsa" // never opened
	clearSettings(t)
	t.Setenv("ENV_FILE", "")
	t.Chdir(t.TempDir()) // no .env here
	homeWithEnvFile(t, "CAPSA_DATABASE_URL="+dsn+"\n")
	t.Setenv(serverEnv, "http://"+closedPort(t))
	t.Setenv(tokenEnv, "mem_not_a_token")
	t.Setenv(envDatabaseURL, "")
	code, out := runArgs(t, cmdMCP)
	assert.Equal(t, exitFail, code, out.stderr)
	assert.Contains(t, out.stderr, "CAPSA_SERVER_URL", "the bridge started: the server not reached")
	assert.NotContains(t, out.stderr, "both set", "and the home's file named no second door")
	assert.Empty(t, out.stdout, "nothing reaches stdout but the protocol")

	named := filepath.Join(t.TempDir(), "client.env")
	require.NoError(t, os.WriteFile(named, []byte("CAPSA_DATABASE_URL="+dsn+"\n"), 0o600))
	t.Setenv("ENV_FILE", named)
	code, out = runArgs(t, cmdMCP)
	assert.Equal(t, exitFail, code, out.stderr)
	assert.Contains(t, out.stderr, "CAPSA_SERVER_URL", "the bridge started all the same: the file's database is no second door")
	assert.NotContains(t, out.stderr, "both set")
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

// The rule of the bridge's configuration, in the cases the tests above leave. The door is decided by
// the first source that names a server: the process's environment, else the env file the load reads.
// The environment's server beside a database an env file names is the bridge — the home's file, or
// one ENV_FILE names: a file is the server's own configuration on this machine. A server a file alone
// names is the bridge with the file's, and a database beside it — in the same file, or in the
// environment — is one door too many.
func TestMCPCmdTheRuleOfItsConfiguration(t *testing.T) {
	const dsn = "postgres://nobody@127.0.0.1:1/capsa" // never opened
	for _, tt := range []struct {
		name string
		// env is the process's environment before any file; home and named are the two env files.
		env           map[string]string
		home, named   string
		wantExit      int
		want, notWant string
	}{
		{
			name:     "the environment's server beside the home's file naming the database: the bridge",
			env:      map[string]string{serverEnv: "http://" + closedPort(t), tokenEnv: "mem_not_a_token"},
			home:     "CAPSA_DATABASE_URL=" + dsn + "\n",
			wantExit: exitFail, want: "CAPSA_SERVER_URL", notWant: "both set",
		},
		{
			name:     "the environment's server beside a file ENV_FILE names naming the database: the bridge",
			env:      map[string]string{serverEnv: "http://" + closedPort(t), tokenEnv: "mem_not_a_token"},
			named:    "CAPSA_DATABASE_URL=" + dsn + "\n",
			wantExit: exitFail, want: "CAPSA_SERVER_URL", notWant: "both set",
		},
		{
			name:     "a file alone names the server, and the same file the database: refused",
			named:    "CAPSA_SERVER_URL=http://127.0.0.1:1\nCAPSA_TOKEN=mem_not_a_token\nCAPSA_DATABASE_URL=" + dsn + "\n",
			wantExit: exitUsage, want: "CAPSA_DATABASE_URL and CAPSA_SERVER_URL are both set",
		},
		{
			name:     "a file alone names the server, and the environment the database: refused",
			env:      map[string]string{envDatabaseURL: dsn},
			named:    "CAPSA_SERVER_URL=http://127.0.0.1:1\nCAPSA_TOKEN=mem_not_a_token\n",
			wantExit: exitUsage, want: "CAPSA_DATABASE_URL and CAPSA_SERVER_URL are both set",
		},
		{
			name:     "the home's file names the server and the database: refused",
			home:     "CAPSA_SERVER_URL=http://127.0.0.1:1\nCAPSA_TOKEN=mem_not_a_token\nCAPSA_DATABASE_URL=" + dsn + "\n",
			wantExit: exitUsage, want: "CAPSA_DATABASE_URL and CAPSA_SERVER_URL are both set",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			clearSettings(t)
			if tt.named == "" {
				t.Setenv("ENV_FILE", filepath.Join(t.TempDir(), "none.env"))
			} else {
				path := filepath.Join(t.TempDir(), "client.env")
				require.NoError(t, os.WriteFile(path, []byte(tt.named), 0o600))
				t.Setenv("ENV_FILE", path)
			}
			homeWithEnvFile(t, tt.home)
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			code, out := runArgs(t, cmdMCP)
			assert.Equal(t, tt.wantExit, code, out.stderr)
			assert.Contains(t, out.stderr, tt.want)
			if tt.notWant != "" {
				assert.NotContains(t, out.stderr, tt.notWant)
			}
			assert.Empty(t, out.stdout, "nothing reaches stdout but the protocol")
		})
	}
}

// The environment naming the server makes the bridge the environment's: its server and its token,
// and no file overrides the two. A file named by ENV_FILE names another server and a token the door
// takes; the environment's server is asked all the same, with the environment's token, and refused.
func TestMCPCmdTheEnvironmentsTwoValuesAreTheBridges(t *testing.T) {
	address, plain := mcpDoor(t)
	clearSettings(t)
	path := filepath.Join(t.TempDir(), "client.env")
	require.NoError(t, os.WriteFile(path, []byte("CAPSA_SERVER_URL=http://"+closedPort(t)+"\nCAPSA_TOKEN="+plain+"\n"), 0o600))
	t.Setenv("ENV_FILE", path)
	t.Setenv(serverEnv, address)
	t.Setenv(tokenEnv, "mem_not_a_token")
	code, out := runArgs(t, cmdMCP)
	assert.Equal(t, exitFail, code, out.stderr)
	assert.Contains(t, out.stderr, "CAPSA_TOKEN is not an active token", "the environment's server, asked with the environment's token")
	assert.NotContains(t, out.stderr, plain)
	assert.Empty(t, out.stdout, "nothing reaches stdout but the protocol")
}

// The file's database is no second door while the environment names the server, and the bridge takes
// the environment's two values. Against the real door, with a file named by ENV_FILE naming the
// database and a token the door refuses, the bridge starts on the environment's server with the
// environment's token, and the end of stdin ends it with success: had the file's been taken, the door
// would have refused the ping.
func TestMCPCmdTheFilesDatabaseIsNoSecondDoor(t *testing.T) {
	address, plain := mcpDoor(t)
	clearSettings(t)
	path := filepath.Join(t.TempDir(), "client.env")
	named := "CAPSA_DATABASE_URL=postgres://nobody@127.0.0.1:1/capsa\nCAPSA_TOKEN=mem_not_a_token\n" // never opened
	require.NoError(t, os.WriteFile(path, []byte(named), 0o600))
	t.Setenv("ENV_FILE", path)
	t.Setenv(serverEnv, address)
	t.Setenv(tokenEnv, plain)
	endedStdin(t)
	code, out := runArgs(t, cmdMCP)
	assert.Equal(t, exitOK, code, out.stderr)
	assert.NotContains(t, out.stderr, "both set")
	assert.Empty(t, out.stdout, "nothing reaches stdout but the protocol")
}

// endedStdin makes the process's stdin a stream at its end, until the test ends: the bridge reads
// nothing from it and ends with success.
func endedStdin(t *testing.T) {
	t.Helper()
	r, w, err := os.Pipe()
	require.NoError(t, err)
	require.NoError(t, w.Close())
	prev := os.Stdin
	os.Stdin = r
	t.Cleanup(func() { os.Stdin = prev; _ = r.Close() })
}

// mcpDoor starts the server's own /mcp on a real server, the door the bridge is
// carried to, with one token of read,write. It needs a database: teststore's.
func mcpDoor(t *testing.T) (address, token string) {
	t.Helper()
	repo := teststore.Store(t)
	svc := service.New(repo, embedtest.NewFake(store.VectorDim), slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{})
	srv := mcp.New(svc, &mcp.Options{Version: "test"})
	plain, _, err := svc.Tokens().CreateToken(t.Context(), "test", "agent", []string{store.ScopeRead, store.ScopeWrite}, nil)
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
