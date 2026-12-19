package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// cmdHub is the hub's command, as the usage tests name it.
const cmdHub = "hub"

// Without CAPSA_SERVERS_FILE `capsa hub` is a usage error, whatever else is named: it is the door of
// the file's servers — the same with nothing named at all and with a database named alone.
func TestHubCmdNeedsTheFile(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
	}{
		{"nothing named", nil},
		{"a database named alone: the hub is the one door", map[string]string{envDatabaseURL: "postgres://nobody@127.0.0.1:1/capsa"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearSettings(t)
			t.Setenv("ENV_FILE", t.TempDir()+"/none.env")
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			code, out := runArgs(t, cmdHub)
			assert.Equal(t, exitUsage, code, out.stderr)
			assert.Contains(t, out.stderr, "CAPSA_SERVERS_FILE is required")
			assert.Contains(t, out.stderr, "door of several servers")
			assert.Empty(t, out.stdout, "nothing reaches stdout but the protocol")
		})
	}
}

// The file is one door: a server (CAPSA_SERVER_URL) or a database beside it is one too many — the
// environment's or an env file's alike — and a usage error names the two settings. A database an env
// file alone names is no second door: the hub starts, and a server not reached is its failure.
func TestHubCmdOneDoorAtATime(t *testing.T) {
	const dsn = "postgres://nobody@127.0.0.1:1/capsa" // never opened
	for _, tt := range []struct {
		name string
		// env is the process's environment before any file; named is the file ENV_FILE names.
		env, named map[string]string
		want       string
	}{
		{
			name: "the environment names the file and a server",
			env:  map[string]string{serversFileEnv: "none.json", serverEnv: "https://capsa.example.com"},
			want: "CAPSA_SERVER_URL and CAPSA_SERVERS_FILE are both set",
		},
		{
			name: "the environment names the file and a database",
			env:  map[string]string{serversFileEnv: "none.json", envDatabaseURL: dsn},
			want: "CAPSA_DATABASE_URL and CAPSA_SERVERS_FILE are both set",
		},
		{
			name: "the environment's file beside an env file naming a server",
			env:  map[string]string{serversFileEnv: "none.json"},
			named: map[string]string{
				serverEnv: "http://127.0.0.1:1", tokenEnv: "mem_not_a_token",
			},
			want: "CAPSA_SERVER_URL and CAPSA_SERVERS_FILE are both set",
		},
		{
			// The environment's server stands whatever the file does: one that clears it opens no
			// door on the file alone.
			name:  "the environment names the file and a server, and an env file clears the server",
			env:   map[string]string{serversFileEnv: "none.json", serverEnv: "https://capsa.example.com"},
			named: map[string]string{serverEnv: ""},
			want:  "CAPSA_SERVER_URL and CAPSA_SERVERS_FILE are both set",
		},
		{
			name:  "an env file names the file, and the environment a database",
			env:   map[string]string{envDatabaseURL: dsn},
			named: map[string]string{serversFileEnv: "none.json"},
			want:  "CAPSA_DATABASE_URL and CAPSA_SERVERS_FILE are both set",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			clearSettings(t)
			path := filepath.Join(t.TempDir(), "client.env")
			lines := make([]string, 0, len(tt.named))
			for k, v := range tt.named {
				lines = append(lines, k+"="+v)
			}
			require.NoError(t, os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600))
			t.Setenv("ENV_FILE", path)
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			code, out := runArgs(t, cmdHub)
			assert.Equal(t, exitUsage, code, out.stderr)
			assert.Contains(t, out.stderr, tt.want)
			assert.NotContains(t, out.stderr, "mem_not_a_token")
			assert.Empty(t, out.stdout, "nothing reaches stdout but the protocol")
		})
	}
}

// A server of the file at an address nothing listens on: the hub starts, the server is not reached
// and the failure names the file's setting and the server — never the token. A file's defect is a
// usage error naming the server and its key, never a value: a token in the file among them.
func TestHubCmdTheFileReadAsTheHubReadsIt(t *testing.T) {
	clearSettings(t)
	t.Setenv("ENV_FILE", t.TempDir()+"/none.env")
	t.Setenv(tokenVar("work"), "mem_not_a_token")
	path := hubFile(t, hubServer("work", "http://"+closedPort(t)))
	t.Setenv(serversFileEnv, path)
	code, out := runArgs(t, cmdHub)
	assert.Equal(t, exitFail, code, out.stderr)
	assert.Contains(t, out.stderr, serversFileEnv)
	assert.Contains(t, out.stderr, "work")
	assert.NotContains(t, out.stderr, "mem_not_a_token")
	assert.Empty(t, out.stdout, "nothing reaches stdout but the protocol")

	// A token in the file: refused, the key named and the value never.
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	bad := strings.Replace(string(raw), `"token_env"`, `"token":"mem_in_the_file","token_env"`, 1)
	require.NoError(t, os.WriteFile(path, []byte(bad), 0o600))
	code, out = runArgs(t, cmdHub)
	assert.Equal(t, exitUsage, code, out.stderr)
	assert.Contains(t, out.stderr, "token")
	assert.NotContains(t, out.stderr, "mem_in_the_file")
	assert.Empty(t, out.stdout)
}

// `capsa hub --check` asks each server and reads no stdin: one JSON object a server on stdout — a
// server reached with an active token, one not reached — and exit 1 when one did not answer or
// refused its token, 0 when every one answered with its token active.
func TestHubCmdCheck(t *testing.T) {
	address, plain := mcpDoor(t)
	clearSettings(t)
	t.Setenv("ENV_FILE", t.TempDir()+"/none.env")
	t.Setenv(tokenVar("work"), plain)
	path := hubFile(t, hubServer("work", address))
	t.Setenv(serversFileEnv, path)
	code, out := runArgs(t, cmdHub, "--check")
	require.Equal(t, exitOK, code, out.stderr)
	var row map[string]any
	require.NoError(t, json.Unmarshal([]byte(out.stdout), &row))
	assert.Equal(t, "work", row["name"])
	assert.Equal(t, address, row["url"])
	assert.Equal(t, true, row["reached"])
	assert.Equal(t, "active", row["token"])
	assert.NotContains(t, out.stdout, plain)

	// A second server nothing answers: its row says so and the command exits 1, naming it.
	t.Setenv(tokenVar("home"), "mem_not_a_token")
	path = hubFile(t, hubServer("work", address), hubServer("home", "http://"+closedPort(t)))
	t.Setenv(serversFileEnv, path)
	code, out = runArgs(t, cmdHub, "--check")
	assert.Equal(t, exitFail, code, out.stderr)
	lines := strings.Split(strings.TrimSpace(out.stdout), "\n")
	require.Len(t, lines, 2, "one object a server, in the file's order")
	require.NoError(t, json.Unmarshal([]byte(lines[1]), &row))
	assert.Equal(t, "home", row["name"])
	assert.Equal(t, false, row["reached"])
	assert.Equal(t, "unknown", row["token"])
	assert.Contains(t, out.stderr, "home")
	assert.NotContains(t, out.stderr, "mem_not_a_token")

	// A server that answers 401 to its token is reached, and its token refused: its row says so,
	// and the command exits 1 naming it by that word — every call to it would fail.
	t.Setenv(tokenVar("grumpy"), "mem_not_a_token")
	path = hubFile(t, hubServer("grumpy", address))
	t.Setenv(serversFileEnv, path)
	code, out = runArgs(t, cmdHub, "--check")
	assert.Equal(t, exitFail, code, out.stderr)
	require.NoError(t, json.Unmarshal([]byte(strings.TrimSpace(out.stdout)), &row))
	assert.Equal(t, "grumpy", row["name"])
	assert.Equal(t, true, row["reached"])
	assert.Equal(t, "refused", row["token"])
	assert.Contains(t, out.stderr, `server "grumpy" refused its token`)
	assert.NotContains(t, out.stderr, "did not answer", "one group by its word")
	assert.NotContains(t, out.stdout, "mem_not_a_token")

	// Both groups in one run: each is named by its own word.
	t.Setenv(tokenVar("home"), "mem_not_a_token")
	path = hubFile(t, hubServer("work", address), hubServer("home", "http://"+closedPort(t)), hubServer("grumpy", address))
	t.Setenv(serversFileEnv, path)
	code, out = runArgs(t, cmdHub, "--check")
	assert.Equal(t, exitFail, code, out.stderr)
	assert.Contains(t, out.stderr, `server "home" did not answer; server "grumpy" refused its token`)
}

// The failure of --check names each group of servers by its word, in the file's order.
func TestHubCheckFailures(t *testing.T) {
	assert.Equal(t, []string{`server "home" did not answer`}, checkFailures([]string{"home"}, nil))
	assert.Equal(t, []string{`server "grumpy" refused its token`}, checkFailures(nil, []string{"grumpy"}))
	assert.Equal(t, []string{`server "home", "lab" did not answer`, `server "grumpy" refused its token`},
		checkFailures([]string{"home", "lab"}, []string{"grumpy"}))
	assert.Empty(t, checkFailures(nil, nil), "every server answered with its token active")
}

// The hub against the real door, through the command: the file names the door, one tools/list over
// stdin is answered with the door's catalog, and the end of stdin ends the command with success.
func TestHubCmdCarriesACall(t *testing.T) {
	address, plain := mcpDoor(t)
	clearSettings(t)
	t.Setenv("ENV_FILE", t.TempDir()+"/none.env")
	t.Setenv(tokenVar("work"), plain)
	path := hubFile(t, hubServer("work", address))
	// The file named by an env file alone, beside a database: no second door.
	named := filepath.Join(t.TempDir(), "client.env")
	require.NoError(t, os.WriteFile(named, []byte("CAPSA_SERVERS_FILE="+path+"\nCAPSA_DATABASE_URL=postgres://nobody@127.0.0.1:1/capsa\n"), 0o600)) // never opened
	t.Setenv("ENV_FILE", named)
	asked := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"test","version":"0"},"io.modelcontextprotocol/clientCapabilities":{}}}}`
	code, stdout := throughHubStreams(t, asked+"\n", cmdHub)
	assert.Equal(t, exitOK, code, "the end of stdin ends the hub with success")
	assert.Contains(t, stdout, `"id":1`)
	assert.Contains(t, stdout, `"tools"`)
	assert.Contains(t, stdout, "memory_search")
}

// The file the process's environment names stands whatever an env file does: one that clears the
// setting, naming no database or naming one — a file's database is no second door — leaves the door
// open on the environment's file. The load's own error is dropped, as the bridge drops its load's.
func TestHubCmdTheEnvironmentsFileStands(t *testing.T) {
	address, plain := mcpDoor(t)
	path := hubFile(t, hubServer("work", address))
	for _, tt := range []struct{ name, named string }{
		{"the file clears the setting and names no database", "CAPSA_SERVERS_FILE=\n"},
		{"the file clears the setting and names a database", "CAPSA_SERVERS_FILE=\nCAPSA_DATABASE_URL=postgres://nobody@127.0.0.1:1/capsa\n"}, // never opened
	} {
		t.Run(tt.name, func(t *testing.T) {
			clearSettings(t)
			t.Setenv(tokenVar("work"), plain)
			t.Setenv(serversFileEnv, path)
			named := filepath.Join(t.TempDir(), "client.env")
			require.NoError(t, os.WriteFile(named, []byte(tt.named), 0o600))
			t.Setenv("ENV_FILE", named)
			code, out := runArgs(t, cmdHub, "--check")
			assert.Equal(t, exitOK, code, out.stderr)
			assert.Contains(t, out.stdout, `"name":"work"`)
			assert.Contains(t, out.stdout, `"reached":true`)
			assert.NotContains(t, out.stdout, plain)
		})
	}
}

// The hub's byte budget is CAPSA_MCP_MAX_RESULT_BYTES as a server reads it: two servers answering
// eight hits of 3 KiB make a one list the default keeps whole, and 4 KiB cuts it — whole hits from
// the end, `truncated`, `hits_dropped` at the top, the answer within the budget.
func TestHubCmdFitsTheOneListToTheSetting(t *testing.T) {
	hit := `{"bundle":"ops","path":"%s","title":"%s","score":0.5,"text":"` + strings.Repeat("a", 3_000) + `"}`
	searchOf := func(paths ...string) func(http.ResponseWriter, string) {
		return func(w http.ResponseWriter, id string) {
			list := make([]string, len(paths))
			for i, p := range paths {
				list[i] = fmt.Sprintf(hit, p, p)
			}
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"content":[{"type":"text","text":"as text"}],"structuredContent":{"mode":"hybrid","hits":[%s]}}}`,
				id, strings.Join(list, ","))
		}
	}
	clearSettings(t)
	t.Setenv(tokenVar("work"), "mem_not_a_token")
	t.Setenv(tokenVar("home"), "mem_not_a_token")
	path := hubFile(t, hubServer("work", hubSpoke(t, searchOf("w1", "w2", "w3", "w4"))), hubServer("home", hubSpoke(t, searchOf("h1", "h2", "h3", "h4"))))
	t.Setenv(serversFileEnv, path)
	asked := `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"memory_search","arguments":{"query":"q"}}}`
	for _, tt := range []struct {
		name, named string
		budget      int
	}{
		{name: "the default keeps the one list whole", named: "# nothing named\n", budget: 32 << 10},
		{name: "4 KiB cuts it", named: maxResultBytesEnv + "=4096\n", budget: 4096},
	} {
		t.Run(tt.name, func(t *testing.T) {
			named := filepath.Join(t.TempDir(), "client.env")
			require.NoError(t, os.WriteFile(named, []byte(tt.named), 0o600))
			t.Setenv("ENV_FILE", named)
			_, stdout := throughHubStreams(t, asked+"\n", cmdHub)
			var resp struct {
				Result struct {
					StructuredContent json.RawMessage `json:"structuredContent"`
				} `json:"result"`
			}
			require.NoError(t, json.Unmarshal([]byte(strings.TrimSpace(stdout)), &resp), stdout)
			var out struct {
				Hits        []map[string]any `json:"hits"`
				Truncated   bool             `json:"truncated"`
				HitsDropped int              `json:"hits_dropped"`
			}
			require.NoError(t, json.Unmarshal(resp.Result.StructuredContent, &out))
			assert.LessOrEqual(t, len(resp.Result.StructuredContent), tt.budget, "the answer is within the budget")
			if tt.budget > 4096 {
				assert.Len(t, out.Hits, 8, "eight hits of 3 KiB stand under the default")
				assert.False(t, out.Truncated, "nothing was cut")
				return
			}
			assert.Less(t, len(out.Hits), 8, "whole hits from the end")
			assert.Equal(t, 8-len(out.Hits), out.HitsDropped)
			assert.True(t, out.Truncated)
		})
	}
}

// A value of CAPSA_MCP_MAX_RESULT_BYTES no configuration stands over: a number the configuration
// admits is the budget, and anything else — under its least, among them — leaves the hub its default.
func TestHubBudget(t *testing.T) {
	for _, tt := range []struct {
		value string
		want  int
	}{{" 4096 ", 4096}, {"1024", 1024}, {"1023", 0}, {"1", 0}, {"", 0}, {"many", 0}, {"-1", 0}} {
		assert.Equal(t, tt.want, hubBudget(tt.value), "%q", tt.value)
	}
}

// throughHubStreams runs `capsa args...` the way main does with the text as the whole of stdin; the
// writer's end is closed once the first line of stdout came — a client reads its answer before it
// goes — and it answers the exit code and what reached stdout.
func throughHubStreams(t *testing.T, in string, args ...string) (code int, stdout string) {
	t.Helper()
	t.Chdir(t.TempDir())
	inR, inW, err := os.Pipe()
	require.NoError(t, err)
	outR, outW, err := os.Pipe()
	require.NoError(t, err)
	prevIn, prevOut, prevArgs := os.Stdin, os.Stdout, os.Args
	os.Stdin, os.Stdout = inR, outW
	os.Args = append([]string{"capsa"}, args...)
	t.Cleanup(func() { os.Args = prevArgs; os.Stdin, os.Stdout = prevIn, prevOut })
	done := make(chan int, 1)
	lines := bufio.NewReader(outR)
	answers := make(chan string, 1)
	go func() {
		line, err := lines.ReadString('\n')
		if err == nil {
			answers <- line
		}
	}()
	go func() {
		code := run()
		_ = outW.Close()
		done <- code
	}()
	_, _ = inW.WriteString(in)
	var first string
	select {
	case first = <-answers:
	case <-time.After(30 * time.Second):
		_ = inW.Close()
		t.Fatal("the hub did not answer")
	}
	_ = inW.Close() // the end of stdin ends the hub
	select {
	case code = <-done:
		rest, _ := io.ReadAll(lines)
		_ = inR.Close()
		_ = outR.Close()
		return code, first + string(rest)
	case <-time.After(30 * time.Second):
		t.Fatal("the hub did not end at the end of stdin")
		return 0, "" //nolint:namedreturn // a failed test: nothing to answer
	}
}

// hubSpoke is one server of the hub's file in a test: it answers /mcp as the binding says — a ping
// by an empty result, a notification by 202 — and a call by answer. It answers the server's address.
func hubSpoke(t *testing.T, answer func(http.ResponseWriter, string)) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
			http.Error(w, "not a message", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case msg.ID == nil:
			w.WriteHeader(http.StatusAccepted)
		case msg.Method == "ping":
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{}}`, msg.ID)
		default:
			answer(w, string(msg.ID))
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}

// hubServer is one server of the hub's file: its token is read from the variable tokenVar names.
func hubServer(name, address string) map[string]string {
	return map[string]string{"name": name, "url": address, "token_env": tokenVar(name)}
}

// tokenVar is the variable a server's token is read from, by the server's name.
func tokenVar(name string) string { return "CAPSA_TOKEN_" + strings.ToUpper(name) }

// hubFile writes the hub's file into a directory of the test's own and answers its path.
func hubFile(t *testing.T, servers ...map[string]string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"servers": servers})
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "servers.json")
	require.NoError(t, os.WriteFile(path, raw, 0o600))
	return path
}
