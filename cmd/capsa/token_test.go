package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/store"
)

// What the tests of `capsa token create` share: flags, clients, addresses.
const (
	cmdUserAdd           = "add"
	cmdTokenCreate       = "create"
	cmdTokenList         = "list"
	keyRevokedAt         = "revoked_at"
	clientOpencode       = "opencode"
	keyType              = "type"
	msgNotHTTPS          = "not https"
	urlMCPLoopback       = "http://127.0.0.1:8116/mcp"
	urlMCPAlt            = "http://127.0.0.1:9000/mcp"
	flagPasswordStdin    = "--password-stdin"
	urlAdminConsole      = "http://127.0.0.1:8116/admin/"
	flagName             = "--name"
	flagKeepSessions     = "--keep-sessions"
	flagClient           = "--client"
	flagTransport        = "--transport"
	flagURL              = "--url"
	flagLogin            = "--login"
	keyHeaders           = "headers"
	clientCursor         = "cursor"
	keyCommand           = "command"
	keyArgs              = "args"
	warnEveryInterface   = "every interface"
	warnListensOn        = "listens on"
	addrLoopback8116     = "127.0.0.1:8116"
	addrWildcard8116     = "0.0.0.0:8116"
	addrIPv6Loopback8116 = "[::1]:8116"
	scopeRead            = "read"
)

func TestTokenCommands(t *testing.T) {
	clearSettings(t)
	scratch(t)

	code, out := runArgs(t, cmdToken, cmdTokenCreate, flagName, "agent", "--scopes", "read, write")
	require.Equal(t, exitOK, code, out.stderr)
	got := mustJSON(t, out)
	token, _ := got[cmdToken].(string)
	assert.Contains(t, token, "sk-capsa-", "the secret is shown once, with its prefix")
	assert.Equal(t, "agent", got["name"])
	assert.Equal(t, []any{scopeRead, "write"}, got["scopes"], "the comma-separated list is split")
	assert.Nil(t, got["bundles"], "no restriction")
	assert.NotContains(t, got, "tools", "a token without --tools has the installation's groups: the field is absent")
	assert.Contains(t, got["note"], "shown once")
	assert.NotContains(t, got, "client_config", "only --client prints one")

	code, out = runArgs(t, cmdToken, cmdTokenCreate, flagName, "lean", "--tools", "core, tasks")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, []any{"core", "tasks"}, mustJSON(t, out)["tools"], "the token's own groups: sorted, as the service keeps them")
	code, out = runArgs(t, cmdToken, cmdTokenCreate, flagName, "never", "--tools", "nope")
	assert.Equal(t, exitUsage, code, "a name that is no group's is a usage error")
	assert.Contains(t, out.stderr, "--tools is a comma-separated list of")
	code, _ = runArgs(t, cmdToken, "revoke", flagName, "never")
	assert.Equal(t, exitFail, code, "a refused list mints no token")

	tests := []struct {
		name string
		args []string
		want string
	}{
		{"a name is unique", []string{cmdToken, cmdTokenCreate, flagName, "agent"}, "token create:"},
		{"an unknown scope", []string{cmdToken, cmdTokenCreate, flagName, "x", "--scopes", "root"}, "unknown scope"},
		{"a bundle that does not exist", []string{cmdToken, cmdTokenCreate, flagName, "x", "--bundles", "ghost"}, "bundle not found"},
		{"no name", []string{cmdToken, cmdTokenCreate, flagName, " "}, "token name must be"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, out := runArgs(t, tt.args...)
			assert.Equal(t, exitFail, code)
			assert.Empty(t, out.stdout, "nothing is printed as a result")
			assert.Contains(t, out.stderr, tt.want)
		})
	}

	code, out = runArgs(t, cmdToken, "revoke", flagName, "agent")
	assert.Equal(t, exitOK, code, "revoking twice is not an error, as for the API")
	assert.Equal(t, map[string]any{"revoked": "agent"}, mustJSON(t, out))

	code, out = runArgs(t, cmdToken, "revoke", flagName, "nobody")
	assert.Equal(t, exitFail, code, "a name that was never issued is not found")
	assert.Contains(t, out.stderr, "token revoke:")
	assert.Contains(t, out.stderr, "not found")

	code, out = runArgs(t, cmdToken, "revoke")
	assert.Equal(t, exitFail, code, "no name: nothing to revoke")
	assert.Contains(t, out.stderr, "token revoke:")

	// A revoked token frees its name: the next create under it is another token.
	code, out = runArgs(t, cmdToken, "revoke", flagName, "agent")
	require.Equal(t, exitOK, code, out.stderr, "a token revoked under that name: a success that writes nothing")
	code, out = runArgs(t, cmdToken, cmdTokenCreate, flagName, "agent")
	require.Equal(t, exitOK, code, out.stderr, "the name is free again")
	assert.NotEqual(t, got["id"], mustJSON(t, out)["id"], "another token under the same name")

	code, out = runArgs(t, cmdToken, cmdTokenList)
	require.Equal(t, exitOK, code, out.stderr)
	rows := mustJSONArray(t, out)
	require.Len(t, rows, 3)
	names := make([]string, 0, len(rows))
	for _, row := range rows {
		names = append(names, row["name"].(string))
		assert.Equal(t, allBundles, row["bundles"], "no restriction: all")
		for _, key := range []string{"id", "name", "scopes", "bundles", "created_at"} {
			assert.Contains(t, row, key, key)
		}
		for _, key := range []string{"prefix", "hash", "token", "token_hash"} {
			assert.NotContains(t, row, key, "no hash and no prefix on the list")
		}
	}
	assert.Equal(t, []string{"agent", "lean", "agent"}, names, "newest first, each under the name it was called")
	assert.Equal(t, []any{scopeRead}, rows[1]["scopes"], "lean")
	assert.Equal(t, []any{scopeRead, "write"}, rows[2]["scopes"], "the first agent keeps the scopes it was made with")
	assert.NotContains(t, rows[0], keyRevokedAt, "a live token")
	assert.Contains(t, rows[2], keyRevokedAt, "the revoked one")
	assert.Equal(t, []any{"core", "tasks"}, rows[1]["tool_groups"])
	assert.NotContains(t, rows[0], "tool_groups", "the installation's groups: absent")
}

// A token made for an account is listed under its account — the id and the login — and the installation's
// token under none: both are absent from its line. No part of a secret is on a line.
func TestTokenLinesNameTheAccount(t *testing.T) {
	lines := tokenLines([]store.Token{
		{Name: "adas", UserID: "u-ada", UserLogin: "ada"},
		{Name: "installation"},
	})
	assert.Equal(t, "u-ada", lines[0].UserID)
	assert.Equal(t, "ada", lines[0].UserLogin, "the account, by its login")
	raw, err := json.Marshal(lines[1])
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "user_", "the installation's token is bound to no account")
}

// `capsa token create --for LOGIN` makes the token for that account, by the administrator's rule: within
// what the account holds, never admin, never for another administrator. The answer and the listing name the
// account; a refusal writes nothing.
func TestTokenCreateForAnAccount(t *testing.T) {
	clearSettings(t)
	scratch(t)
	smoke, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	code, out := runArgs(t, "import", "--dir", smoke, "--slug", "smoke")
	require.Equal(t, exitOK, code, out.stderr)
	password := "a password long enough\n"
	for _, who := range [][]string{{"ada", "--bundles", "smoke:read", "--role", "user"}, {"boss"}} {
		code, out = runArgsStdin(t, password, append([]string{cmdUser, cmdUserAdd, flagLogin, who[0], flagPasswordStdin}, who[1:]...)...)
		require.Equal(t, exitOK, code, out.stderr)
	}

	code, out = runArgs(t, cmdToken, cmdTokenCreate, flagName, "adas", "--for", "ada")
	require.Equal(t, exitOK, code, out.stderr)
	got := mustJSON(t, out)
	assert.Equal(t, "ada", got["user_login"], "the answer names the account by its login")
	assert.Contains(t, got["user_id"], "-", "and by its id")
	assert.Equal(t, []any{scopeRead}, got["scopes"], "the account holds read alone, and the token asked for read")
	assert.Nil(t, got["bundles"], "the token names no base: every base the account holds, as it is granted")

	code, out = runArgs(t, cmdToken, cmdTokenCreate, flagName, "no-write", "--for", "ada", "--scopes", "read,write")
	assert.Equal(t, exitFail, code, out.stderr, "a scope the account does not hold is refused")
	code, out = runArgs(t, cmdToken, cmdTokenCreate, flagName, "no-admin", "--for", "ada", "--scopes", "admin")
	assert.Equal(t, exitFail, code, out.stderr, "never admin")
	code, out = runArgs(t, cmdToken, cmdTokenCreate, flagName, "no-boss", "--for", "boss")
	assert.Equal(t, exitFail, code, out.stderr, "never for another administrator")
	code, out = runArgs(t, cmdToken, cmdTokenCreate, flagName, "nobody", "--for", "nobody")
	assert.Equal(t, exitFail, code, out.stderr, "an account that is no login")

	code, out = runArgs(t, cmdToken, cmdTokenList)
	require.Equal(t, exitOK, code, out.stderr)
	rows := mustJSONArray(t, out)
	require.Len(t, rows, 1, "the refusals wrote nothing")
	assert.Equal(t, "ada", rows[0]["user_login"])
	assert.Equal(t, "adas", rows[0]["name"])
}

// mustJSONArray reads a list printed by printJSON.
func mustJSONArray(t *testing.T, out captured) []map[string]any {
	t.Helper()
	var rows []map[string]any
	require.NoError(t, json.Unmarshal([]byte(out.stdout), &rows), "stdout: %s\nstderr: %s", out.stdout, out.stderr)
	return rows
}

// clientEntryOf runs `token create --client`: the answer, its client_config and stderr.
func clientEntryOf(t *testing.T, name string, args ...string) (got, cc map[string]any, stderr string) {
	t.Helper()
	code, out := runArgs(t, append([]string{cmdToken, cmdTokenCreate, flagName, name}, args...)...)
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	cc, ok := got["client_config"].(map[string]any)
	require.True(t, ok, "no client_config in %v", got)
	return got, cc, out.stderr
}

// asJSON is a value as it was printed, for the assertions on its text.
func asJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	return string(raw)
}

// bearer is the one header capsa takes, as the printed entry carries it.
func bearerOf(token string) map[string]any {
	return map[string]any{"Authorization": "Bearer " + token}
}

// A client configuration that cannot be printed is a usage error, before any configuration is read.
func TestTokenCreateClientUsage(t *testing.T) {
	clearSettings(t)
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"an unknown client", []string{flagClient, "nope"}, "--client is one of opencode, claude-code, claude-desktop, cursor, codex"},
		{"an unknown transport", []string{flagClient, clientOpencode, flagTransport, "carrier"}, "--transport is http or stdio"},
		{"a transport without a client", []string{flagTransport, transportStdio}, "--transport and --url go with --client"},
		{"a url without a client", []string{flagURL, urlMCPLoopback}, "--transport and --url go with --client"},
		{"a url on stdio", []string{flagClient, clientOpencode, flagTransport, transportStdio, flagURL, urlMCPLoopback}, "--url is for --transport http"},
		{"claude desktop over http", []string{flagClient, "claude-desktop", flagTransport, "http"}, "runs stdio servers"},
		{"a url that is not http(s)", []string{flagClient, clientOpencode, flagURL, "ftp://h/mcp"}, "--url must be an http(s) URL"},
		{"stdio without an env file", []string{flagClient, clientOpencode, flagTransport, transportStdio}, "capsa config export --out FILE"},
		{"apply without a client", []string{flagApply}, "--apply goes with --client"},
		{"apply with a client without a command", []string{flagApply, flagClient, clientCursor}, "--apply takes a client whose own command adds the entry: opencode, claude-code, codex"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, out := runArgs(t, append([]string{cmdToken, cmdTokenCreate, flagName, "x"}, tt.args...)...)
			assert.Equal(t, exitUsage, code)
			assert.Contains(t, out.stderr, tt.want)
			assert.Contains(t, out.stderr, "run `capsa --help` for usage")
			assert.Empty(t, out.stdout, "nothing is printed as a result")
			assert.NotContains(t, out.stderr, "CAPSA_DATABASE_URL is required", "the configuration was not read")
		})
	}
}

// Over HTTP every client gets the entry its documentation describes, with the URL from --url or
// CAPSA_HTTP_ADDR, and a warning where the address reaches this machine only.
func TestTokenCreateClientHTTP(t *testing.T) {
	clearSettings(t)
	scratch(t)
	t.Setenv(envHTTPAddr, addrLoopback8116)
	const url = "http://127.0.0.1:8116/mcp"
	want := map[string]func(t *testing.T, cc map[string]any, token string){
		clientOpencode: func(t *testing.T, cc map[string]any, token string) {
			t.Helper()
			assert.Equal(t, map[string]any{keyType: "remote", keyURL: url, "oauth": false, keyHeaders: bearerOf(token)}, cc["entry"])
			assert.Equal(t, "opencode mcp add capsa --url "+url+" --header 'Authorization=Bearer "+token+"'", cc[keyCommand])
		},
		"claude-code": func(t *testing.T, cc map[string]any, token string) {
			t.Helper()
			assert.Equal(t, map[string]any{keyType: "http", keyURL: url, keyHeaders: bearerOf(token)}, cc["entry"])
			assert.Equal(t, "claude mcp add --transport http capsa "+url+" --header 'Authorization: Bearer "+token+"'", cc[keyCommand])
		},
		clientCursor: func(t *testing.T, cc map[string]any, token string) {
			t.Helper()
			assert.Equal(t, map[string]any{keyURL: url, keyHeaders: bearerOf(token)}, cc["entry"])
			assert.NotContains(t, cc, keyCommand, "no command is documented: the entry goes into mcp.json")
		},
		"codex": func(t *testing.T, cc map[string]any, token string) {
			t.Helper()
			assert.NotContains(t, cc, "entry", "Codex's configuration is TOML, not JSON")
			assert.Equal(t, "codex mcp add capsa --url "+url+" --bearer-token-env-var CAPSA_TOKEN", cc[keyCommand])
			assert.Equal(t, map[string]any{tokenEnv: token}, cc[exportEnv], "the command reads the bearer by variable name")
			assert.Equal(t, "[mcp_servers.capsa]\nurl = \""+url+"\"\nhttp_headers = { \"Authorization\" = \"Bearer "+token+"\" }\n", cc["toml"])
		},
	}
	require.Len(t, want, len(clients)-1, "every client with a remote shape has its assertion")
	for _, cl := range clients {
		if cl.stdioOnly {
			continue
		}
		t.Run(cl.name, func(t *testing.T) {
			got, cc, stderr := clientEntryOf(t, "http-"+cl.name, flagClient, cl.name)
			token, _ := got[cmdToken].(string)
			require.True(t, strings.HasPrefix(token, "sk-capsa-"))
			assert.Equal(t, cl.name, cc["client"])
			assert.Equal(t, "http", cc["transport"])
			assert.Equal(t, cl.place, cc["file"])
			assert.Equal(t, url, cc[keyURL])
			assert.Contains(t, stderr, "listens on 127.0.0.1:8116", "a loopback address reaches this machine only")
			want[cl.name](t, cc, token)
			assert.NotContains(t, asJSON(t, cc), "CAPSA_CONTENT_KEY", "a remote entry carries nothing of the configuration")
		})
	}

	tests := []struct {
		name       string
		addr, flag string
		wantURL    string
		wantWarn   string
		noWarn     string
	}{
		{"the default from a wildcard bind", "0.0.0.0:9000", "", urlMCPAlt, warnEveryInterface, ""},
		{"the default from IPv6 loopback", addrIPv6Loopback8116, "", "http://[::1]:8116/mcp", "listens on [::1]:8116", ""},
		{"the default from a public address", "capsa.example.com:8116", "", "http://capsa.example.com:8116/mcp", "", warnListensOn},
		{"a plain http url elsewhere", addrLoopback8116, "http://10.0.0.5:8116/mcp", "http://10.0.0.5:8116/mcp", msgNotHTTPS, warnListensOn},
		{"an https url", addrLoopback8116, "https://capsa.example.com/mcp", "https://capsa.example.com/mcp", "", msgNotHTTPS},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(envHTTPAddr, tt.addr)
			args := []string{flagClient, clientCursor}
			if tt.flag != "" {
				args = append(args, flagURL, tt.flag)
			}
			_, cc, stderr := clientEntryOf(t, "url-"+strings.ReplaceAll(tt.name, " ", "-"), args...)
			assert.Equal(t, tt.wantURL, cc[keyURL])
			if tt.wantWarn != "" {
				assert.Contains(t, stderr, tt.wantWarn)
			}
			if tt.noWarn != "" {
				assert.NotContains(t, stderr, tt.noWarn)
			}
		})
	}
}

// Over stdio the entry runs the capsa of this machine and names the env file in use by
// absolute path; one that sets CAPSA_TOKEN is refused before a token is minted.
func TestTokenCreateClientStdio(t *testing.T) {
	clearSettings(t)
	url := scratch(t)
	key := "MARKER-embeddings-api-key"
	envFile := filepath.Join(t.TempDir(), "capsa.env")
	require.NoError(t, os.WriteFile(envFile, []byte("CAPSA_DATABASE_URL="+url+"\nCAPSA_EMBEDDINGS_API_KEY="+key+"\nCAPSA_LOG_LEVEL=debug\n"), 0o600))
	t.Setenv("ENV_FILE", envFile)
	exe, err := os.Executable()
	require.NoError(t, err)
	env := map[string]any{"ENV_FILE": envFile, tokenEnv: ""}
	want := map[string]func(t *testing.T, cc map[string]any, token string){
		clientOpencode: func(t *testing.T, cc map[string]any, token string) {
			t.Helper()
			env[tokenEnv] = token
			assert.Equal(t, map[string]any{keyType: "local", keyCommand: []any{exe, cmdMCP}, "environment": env}, cc["entry"])
			assert.Equal(t, fmt.Sprintf("opencode mcp add capsa --env ENV_FILE=%s --env CAPSA_TOKEN=%s -- %s mcp", envFile, token, exe), cc[keyCommand])
		},
		"claude-code": func(t *testing.T, cc map[string]any, token string) {
			t.Helper()
			env[tokenEnv] = token
			assert.Equal(t, map[string]any{keyType: transportStdio, keyCommand: exe, keyArgs: []any{cmdMCP}, exportEnv: env}, cc["entry"])
			assert.Equal(t, fmt.Sprintf("claude mcp add --transport stdio capsa --env ENV_FILE=%s --env CAPSA_TOKEN=%s -- %s mcp", envFile, token, exe), cc[keyCommand])
		},
		"claude-desktop": func(t *testing.T, cc map[string]any, token string) {
			t.Helper()
			env[tokenEnv] = token
			assert.Equal(t, map[string]any{keyCommand: exe, keyArgs: []any{cmdMCP}, exportEnv: env}, cc["entry"], "no type: the entry is the one Claude Desktop documents")
			assert.NotContains(t, cc, keyCommand, "no command is documented: the entry goes into the configuration file")
		},
		clientCursor: func(t *testing.T, cc map[string]any, token string) {
			t.Helper()
			env[tokenEnv] = token
			assert.Equal(t, map[string]any{keyType: transportStdio, keyCommand: exe, keyArgs: []any{cmdMCP}, exportEnv: env}, cc["entry"])
		},
		"codex": func(t *testing.T, cc map[string]any, token string) {
			t.Helper()
			assert.NotContains(t, cc, "entry")
			assert.Equal(t, fmt.Sprintf("codex mcp add capsa --env ENV_FILE=%s --env CAPSA_TOKEN=%s -- %s mcp", envFile, token, exe), cc[keyCommand])
			assert.Equal(t, fmt.Sprintf("[mcp_servers.capsa]\ncommand = %q\nargs = [\"mcp\"]\n\n[mcp_servers.capsa.env]\nENV_FILE = %q\nCAPSA_TOKEN = %q\n", exe, envFile, token), cc["toml"])
		},
	}
	require.Len(t, want, len(clients), "every client has its assertion")
	for _, cl := range clients {
		t.Run(cl.name, func(t *testing.T) {
			args := []string{flagClient, cl.name}
			if !cl.stdioOnly {
				args = append(args, flagTransport, transportStdio) // Claude Desktop has stdio only: its default
			}
			got, cc, stderr := clientEntryOf(t, "stdio-"+cl.name, args...)
			token, _ := got[cmdToken].(string)
			assert.Equal(t, transportStdio, cc["transport"])
			assert.Equal(t, cl.place, cc["file"])
			assert.Contains(t, cc["note"], "ENV_FILE", "the entry says what it depends on")
			assert.Contains(t, asJSON(t, cc), token)
			assert.NotContains(t, asJSON(t, cc), key, "a secret of the configuration is printed into an export file only")
			assert.NotContains(t, stderr, key)
			assert.NotContains(t, stderr, warnListensOn, "a process is not an address")
			want[cl.name](t, cc, token)
		})
	}

	// The file wins over the environment: one that sets CAPSA_TOKEN is refused.
	withToken := filepath.Join(t.TempDir(), "with-token.env")
	require.NoError(t, os.WriteFile(withToken, []byte("CAPSA_DATABASE_URL="+url+"\nexport CAPSA_TOKEN=mem_someoneelses\n"), 0o600))
	t.Setenv("ENV_FILE", withToken)
	code, out := runArgs(t, cmdToken, cmdTokenCreate, flagName, "x", flagClient, clientOpencode, flagTransport, transportStdio)
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "sets CAPSA_TOKEN")
	assert.Empty(t, out.stdout)
	clearSettings(t) // the refused run loaded that file into the environment
	t.Setenv(envDatabaseURL, url)
	code, out = runArgs(t, "stats")
	require.Equal(t, exitOK, code, out.stderr)
	assert.EqualValues(t, len(clients), mustJSON(t, out)["tokens"], "nothing was minted for the refused entry")
}

func TestShQuote(t *testing.T) {
	tests := []struct{ in, want string }{
		{"mem_abc", "mem_abc"},
		{urlMCPLoopback, urlMCPLoopback},
		{"Authorization: Bearer mem_abc", "'Authorization: Bearer mem_abc'"},
		{"http://h/db?sslmode=require&x=1", "'http://h/db?sslmode=require&x=1'"},
		{"it's", `'it'\''s'`},
		{"", "''"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			assert.Equal(t, tt.want, shQuote(tt.in))
		})
	}
}

func TestMCPAddress(t *testing.T) {
	tests := []struct {
		name       string
		flag, addr string
		wantURL    string
		wantWarn   []string
	}{
		{"loopback", "", addrLoopback8116, urlMCPLoopback, []string{"listens on 127.0.0.1:8116"}},
		{"localhost", "", "localhost:8116", "http://localhost:8116/mcp", []string{"listens on localhost:8116"}},
		{"a wildcard port", "", ":8116", urlMCPLoopback, []string{warnEveryInterface}},
		{warnEveryInterface, "", addrWildcard8116, urlMCPLoopback, []string{warnEveryInterface}},
		{"IPv6 any", "", "[::]:8116", urlMCPLoopback, []string{warnEveryInterface}},
		{"IPv6 loopback", "", addrIPv6Loopback8116, "http://[::1]:8116/mcp", []string{warnListensOn}},
		{"a public address", "", "capsa.example.com:8116", "http://capsa.example.com:8116/mcp", nil},
		{"an https url", "https://x.example/mcp", addrLoopback8116, "https://x.example/mcp", nil},
		{"a plain http url elsewhere", "http://x.example/mcp", addrLoopback8116, "http://x.example/mcp", []string{msgNotHTTPS}},
		{"a loopback url by flag", urlMCPAlt, addrWildcard8116, urlMCPAlt, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, warnings := mcpAddress(tt.flag, tt.addr)
			assert.Equal(t, tt.wantURL, got)
			assert.Len(t, warnings, len(tt.wantWarn))
			for _, w := range tt.wantWarn {
				assert.Contains(t, strings.Join(warnings, "\n"), w)
			}
		})
	}
}

// The env file of a stdio entry is the one in use, by absolute path.
func TestStdioEnvFile(t *testing.T) {
	clearSettings(t)
	dir := t.TempDir()
	t.Chdir(dir)
	_, err := stdioEnvFile()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "capsa config export --out FILE")

	require.NoError(t, os.WriteFile(filepath.Join(dir, ".env"), []byte("CAPSA_LOG_LEVEL=debug\n"), 0o600))
	path, err := stdioEnvFile()
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(dir, ".env"), path, "the default file, by absolute path")

	other := filepath.Join(dir, "other.env")
	require.NoError(t, os.WriteFile(other, []byte("CAPSA_LOG_LEVEL=debug\n# CAPSA_TOKEN=mem_commented\n"), 0o600))
	t.Setenv("ENV_FILE", other)
	path, err = stdioEnvFile()
	require.NoError(t, err)
	assert.Equal(t, other, path)
	sets, err := envFileSetsToken(other)
	require.NoError(t, err)
	assert.False(t, sets, "a comment is not a setting")
	for _, line := range []string{"CAPSA_TOKEN=mem_x\n", "export CAPSA_TOKEN=mem_x\n", "CAPSA_TOKEN: mem_x\n"} {
		require.NoError(t, os.WriteFile(other, []byte(line), 0o600))
		sets, err := envFileSetsToken(other)
		require.NoError(t, err)
		assert.True(t, sets, "%q sets the token", line)
	}

	t.Setenv("ENV_FILE", filepath.Join(dir, "missing.env"))
	_, err = stdioEnvFile()
	require.Error(t, err, "a file that is not there cannot be pointed at")

	// Only the default home's file stands: no path — the server reads it by itself — and a CAPSA_TOKEN
	// of that file is not looked at, since the environment wins over it.
	t.Setenv("ENV_FILE", "")
	t.Chdir(t.TempDir()) // no .env here
	homeWithEnvFile(t, "CAPSA_LOG_LEVEL=debug\nCAPSA_TOKEN=mem_someoneelses\n")
	path, err = stdioEnvFile()
	require.NoError(t, err)
	assert.Empty(t, path)
}

// homeWithEnvFile makes the default home a directory of the test's own with an env file in it, until the
// test ends; it answers the home. Never the host's.
func homeWithEnvFile(t *testing.T, text string) string {
	t.Helper()
	home := t.TempDir()
	previous := capsa.SetHomeLookup(func() (string, error) { return home, nil })
	t.Cleanup(func() { capsa.SetHomeLookup(previous) })
	file := filepath.Join(home, ".config", serverName, initEnvName)
	require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o700))
	require.NoError(t, os.WriteFile(file, []byte(text), 0o600))
	return file
}

// Only the default home's env file in use: the stdio entry carries no ENV_FILE — the server reads that
// file by itself — and the CAPSA_TOKEN the entry passes is what the server runs as.
func TestTokenCreateClientStdioOnTheDefaultHome(t *testing.T) {
	clearSettings(t)
	url := scratch(t)
	t.Setenv(tokenEnv, "") // a value of the file does not outlive the test
	t.Chdir(t.TempDir())   // no .env here
	homeWithEnvFile(t, "CAPSA_DATABASE_URL="+url+"\nCAPSA_TOKEN=mem_someoneelses\n")
	exe, err := os.Executable()
	require.NoError(t, err)
	got, cc, stderr := clientEntryOf(t, "stdio-home", flagClient, clientOpencode, flagTransport, transportStdio)
	token, _ := got[cmdToken].(string)
	require.NotEmpty(t, token)
	assert.NotEqual(t, "mem_someoneelses", token)
	assert.Equal(t, map[string]any{keyType: "local", keyCommand: []any{exe, cmdMCP}, "environment": map[string]any{tokenEnv: token}}, cc["entry"], "no ENV_FILE in the entry")
	assert.Equal(t, fmt.Sprintf("opencode mcp add capsa --env CAPSA_TOKEN=%s -- %s mcp", token, exe), cc[keyCommand])
	assert.Contains(t, cc["note"], "the entry carries no ENV_FILE")
	assert.NotContains(t, stderr, "mem_someoneelses")
}
