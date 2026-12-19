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
	flagHub              = "--hub"
	flagTransport        = "--transport"
	flagURL              = "--url"
	flagLogin            = "--login"
	keyHeaders           = "headers"
	keyHub               = "hub"
	clientCursor         = "cursor"
	keyCommand           = "command"
	keyArgs              = "args"
	warnEveryInterface   = "every interface"
	warnListensOn        = "listens on"
	addrLoopback8116     = "127.0.0.1:8116"
	addrWildcard8116     = "0.0.0.0:8116"
	addrIPv6Loopback8116 = "[::1]:8116"
	addrConcrete8116     = "10.0.0.5:8116"
	warnCleartext        = "the URL is not https: the bearer token travels to 10.0.0.5:8116 in clear — put TLS in front of /mcp"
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

// `capsa token create --hub NAME` prints, beside the token — shown once, as always — this server's line for
// the hub's file and the variable to set the token to: the address is --url's, else this machine's server
// as CAPSA_HTTP_ADDR names it, without /mcp's path. A name or an address the file refuses, and --hub beside
// --client or --transport, are usage errors before a token is made: the listing names none.
func TestTokenCreateHubLine(t *testing.T) {
	clearSettings(t)
	scratch(t)
	t.Setenv(envHTTPAddr, addrWildcard8116)

	for _, tt := range []struct {
		name string
		args []string
		want string
	}{
		{"a name the file refuses", []string{flagHub, "Bad_Name"}, "name must match [a-z][a-z0-9-]{0,31}"},
		{"a name supplied and empty", []string{flagHub, ""}, "name must match [a-z][a-z0-9-]{0,31}"},
		{"an address with no host", []string{flagHub, "work", flagURL, "http://:8116"}, "url must be a base address with the scheme http or https and a host"},
		{"an address with a path", []string{flagHub, "work", flagURL, "https://capsa.example.com/api"}, "url must name the server alone"},
		{"an address whose port does not parse", []string{flagHub, "work", flagURL, "http://host:bad"}, "--url must be an http(s) URL"},
		{"a client's entry beside it", []string{flagHub, "work", flagClient, clientOpencode}, "--hub goes alone: a client's entry"},
		{"a transport beside it", []string{flagHub, "work", flagTransport, transportStdio}, "--hub goes alone: --transport goes with --client"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			code, out := runArgs(t, append([]string{cmdToken, cmdTokenCreate, flagName, "refused"}, tt.args...)...)
			assert.Equal(t, exitUsage, code, out.stderr)
			assert.Empty(t, out.stdout, "nothing is printed as a result")
			assert.Contains(t, out.stderr, tt.want)
			assert.Contains(t, out.stderr, "run `capsa --help` for usage")
		})
	}
	code, out := runArgs(t, cmdToken, cmdTokenList)
	require.Equal(t, exitOK, code, out.stderr)
	assert.Empty(t, mustJSONArray(t, out), "a refused flag minted no token")

	// --hub is asked by its presence: absent, the document is the ordinary one, with no line in it.
	code, out = runArgs(t, cmdToken, cmdTokenCreate, flagName, "plain")
	require.Equal(t, exitOK, code, out.stderr)
	assert.NotContains(t, mustJSON(t, out), keyHub, "no line asked, none printed")

	code, out = runArgs(t, cmdToken, cmdTokenCreate, flagName, "agent", flagHub, "work")
	require.Equal(t, exitOK, code, out.stderr)
	got := mustJSON(t, out)
	token, _ := got[cmdToken].(string)
	require.True(t, strings.HasPrefix(token, "sk-capsa-"), "the secret is shown once, with its prefix")
	assert.Equal(t, map[string]any{"name": "work", urlKey: "http://127.0.0.1:8116", "token_env": "CAPSA_TOKEN_WORK"}, got[keyHub],
		"the base address — no path — of a wildcard bind, reached on the loopback")
	assert.Equal(t, "shown once; store it now; set CAPSA_TOKEN_WORK to this token where the hub reads its settings, "+
		"and paste hub under servers of the file CAPSA_SERVERS_FILE names", got["note"])
	assert.Equal(t, 1, strings.Count(out.stdout, token), "the token once: the line carries the variable's name, never the token")
	assert.NotContains(t, out.stderr, token)
	assert.NotContains(t, got, "client_config", "no client's entry beside a hub's line")
	assert.Contains(t, out.stderr, warnEveryInterface, "the address is warned of as a client's entry's is")

	// --url is the line's address, /mcp's path taken off; a name's hyphens are the variable's underscores.
	code, out = runArgs(t, cmdToken, cmdTokenCreate, flagName, "lab", flagHub, "my-lab", flagURL, "https://capsa.example.com/mcp")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, map[string]any{"name": "my-lab", urlKey: "https://capsa.example.com", "token_env": "CAPSA_TOKEN_MY_LAB"}, got[keyHub])
	assert.Equal(t, 1, strings.Count(out.stdout, got[cmdToken].(string)))
	assert.NotContains(t, out.stderr, warnEveryInterface, "--url stands over CAPSA_HTTP_ADDR")

	// Without --url, a concrete CAPSA_HTTP_ADDR over plain http is warned of by --url's line: on
	// stderr, and the token is minted and the line carried — a warning, never a refusal.
	t.Setenv(envHTTPAddr, addrConcrete8116)
	code, out = runArgs(t, cmdToken, cmdTokenCreate, flagName, "cleartext", flagHub, "work")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, map[string]any{"name": "work", urlKey: "http://10.0.0.5:8116", "token_env": "CAPSA_TOKEN_WORK"}, got[keyHub],
		"the base address of a concrete bind, /mcp's path taken off")
	assert.Contains(t, out.stderr, warnCleartext)
	assert.NotContains(t, out.stderr, warnEveryInterface)
	assert.NotContains(t, out.stderr, warnListensOn, "the address is neither a wildcard bind nor a loopback name")
	assert.Equal(t, 1, strings.Count(out.stdout, got[cmdToken].(string)), "the token is minted as to-day, and shown once")

	// /mcp is taken off the path alone: a host called mcp keeps its name, with the path after it or without.
	for _, tt := range []struct{ name, flag, want string }{
		{"with-the-path-and-a-slash", "http://mcp/mcp/", "http://mcp"},
		{"with-the-path", "http://mcp/mcp", "http://mcp"},
		{"the-host-alone", "http://mcp", "http://mcp"},
	} {
		code, out = runArgs(t, cmdToken, cmdTokenCreate, flagName, tt.name, flagHub, "mcp", flagURL, tt.flag)
		require.Equal(t, exitOK, code, out.stderr)
		got = mustJSON(t, out)
		assert.Equal(t, map[string]any{"name": "mcp", urlKey: tt.want, "token_env": "CAPSA_TOKEN_MCP"}, got[keyHub], tt.flag)
	}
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
		{"the default from a public address", "capsa.example.com:8116", "", "http://capsa.example.com:8116/mcp", "not https", warnListensOn},
		{"the default from a concrete address", addrConcrete8116, "", "http://10.0.0.5:8116/mcp", warnCleartext, warnListensOn},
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

// Over stdio the entry is the bridge's: the capsa of this machine, carried to this machine's server — the
// address CAPSA_HTTP_ADDR names — as the token. It names no env file and carries the database empty,
// whatever file is in use: no path and no secret of the configuration reaches it.
func TestTokenCreateClientStdio(t *testing.T) {
	clearSettings(t)
	url := scratch(t)
	key := "MARKER-embeddings-api-key"
	envFile := filepath.Join(t.TempDir(), "capsa.env")
	require.NoError(t, os.WriteFile(envFile, []byte("CAPSA_DATABASE_URL="+url+"\nCAPSA_EMBEDDINGS_API_KEY="+key+"\nCAPSA_LOG_LEVEL=debug\n"), 0o600))
	t.Setenv("ENV_FILE", envFile)
	t.Setenv(envHTTPAddr, addrLoopback8116)
	const server = "http://127.0.0.1:8116"
	exe, err := os.Executable()
	require.NoError(t, err)
	env := map[string]any{serverEnv: server, tokenEnv: "", databaseEnv: ""}
	want := map[string]func(t *testing.T, cc map[string]any, token string){
		clientOpencode: func(t *testing.T, cc map[string]any, token string) {
			t.Helper()
			env[tokenEnv] = token
			assert.Equal(t, map[string]any{keyType: "local", keyCommand: []any{exe, cmdMCP}, "environment": env}, cc["entry"])
			assert.Equal(t, fmt.Sprintf("opencode mcp add capsa --env CAPSA_SERVER_URL=%s --env CAPSA_TOKEN=%s --env CAPSA_DATABASE_URL= -- %s mcp", server, token, exe), cc[keyCommand])
		},
		"claude-code": func(t *testing.T, cc map[string]any, token string) {
			t.Helper()
			env[tokenEnv] = token
			assert.Equal(t, map[string]any{keyType: transportStdio, keyCommand: exe, keyArgs: []any{cmdMCP}, exportEnv: env}, cc["entry"])
			assert.Equal(t, fmt.Sprintf("claude mcp add --transport stdio capsa --env CAPSA_SERVER_URL=%s --env CAPSA_TOKEN=%s --env CAPSA_DATABASE_URL= -- %s mcp", server, token, exe), cc[keyCommand])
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
			assert.Equal(t, fmt.Sprintf("codex mcp add capsa --env CAPSA_SERVER_URL=%s --env CAPSA_TOKEN=%s --env CAPSA_DATABASE_URL= -- %s mcp", server, token, exe), cc[keyCommand])
			assert.Equal(t, fmt.Sprintf("[mcp_servers.capsa]\ncommand = %q\nargs = [\"mcp\"]\n\n[mcp_servers.capsa.env]\nCAPSA_SERVER_URL = %q\nCAPSA_TOKEN = %q\nCAPSA_DATABASE_URL = \"\"\n", exe, server, token), cc["toml"])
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
			assert.Contains(t, cc["note"], "the entry runs `capsa mcp` as the bridge", "the entry says what it is")
			assert.Contains(t, cc["note"], "no second door", "and what it depends on")
			shapes := asJSON(t, map[string]any{"entry": cc["entry"], keyCommand: cc[keyCommand], "toml": cc["toml"]})
			assert.NotContains(t, shapes, "ENV_FILE", "the bridge reads no env file through the entry")
			assert.NotContains(t, shapes, url, "no database reaches the entry: the client's binary opens none")
			assert.NotContains(t, asJSON(t, cc), key, "a secret of the configuration is printed into an export file only")
			assert.NotContains(t, stderr, key)
			assert.NotContains(t, stderr, warnListensOn, "a process is not an address")
			want[cl.name](t, cc, token)
		})
	}

	// A wildcard bind is reached on the loopback: the entry names the address of this machine's server.
	t.Setenv(envHTTPAddr, addrWildcard8116)
	_, cc, _ := clientEntryOf(t, "stdio-wildcard", flagClient, clientOpencode, flagTransport, transportStdio)
	assert.Contains(t, cc[keyCommand], "--env CAPSA_SERVER_URL="+server+" ")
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
		// A concrete host over plain http is warned of by the line --url gets for the same address, and by
		// no other: the address built from CAPSA_HTTP_ADDR is not less clear than a flag's.
		{"a concrete address", "", addrConcrete8116, "http://10.0.0.5:8116/mcp", []string{msgNotHTTPS}},
		{"a public address", "", "capsa.example.com:8116", "http://capsa.example.com:8116/mcp", []string{msgNotHTTPS}},
		{"a concrete address by flag", "http://10.0.0.5:8116", addrWildcard8116, "http://10.0.0.5:8116", []string{msgNotHTTPS}},
		{"an https url", "https://x.example/mcp", addrLoopback8116, "https://x.example/mcp", nil},
		{"an https url by flag", "https://capsa.example.com", addrWildcard8116, "https://capsa.example.com", nil},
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

	// The address built from CAPSA_HTTP_ADDR carries --url's line for it, to the character.
	_, byFlag := mcpAddress("http://"+addrConcrete8116+"/mcp", addrWildcard8116)
	got, built := mcpAddress("", addrConcrete8116)
	assert.Equal(t, byFlag, built)
	assert.Equal(t, []string{warnCleartext}, built, "the cleartext line, whole")
	assert.Equal(t, "http://"+addrConcrete8116+"/mcp", got)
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

// A malformed --url is refused by name and never echoed: an address may carry a password, and a usage
// error reaches stderr and every log that captures it — on the hub's path and on the client's.
func TestTokenRefusesAMalformedURLWithoutEcho(t *testing.T) {
	clearSettings(t)
	scratch(t)
	t.Setenv(envHTTPAddr, addrWildcard8116)

	for _, args := range [][]string{
		{flagHub, "work", flagURL, "htps://user:secret@capsa.example.com"},
		{flagClient, clientOpencode, flagURL, "htps://user:secret@capsa.example.com"},
	} {
		code, out := runArgs(t, append([]string{cmdToken, cmdTokenCreate, flagName, "refused"}, args...)...)
		require.Equal(t, exitUsage, code, out.stderr)
		assert.Contains(t, out.stderr, "--url must be an http(s) URL")
		assert.NotContains(t, out.stderr, "secret", "the password is not echoed")
		assert.NotContains(t, out.stderr, "user:", "the user is not echoed")
		assert.Empty(t, out.stdout, "nothing is printed as a result")
	}
	code, out := runArgs(t, cmdToken, cmdTokenList)
	require.Equal(t, exitOK, code, out.stderr)
	assert.Empty(t, mustJSONArray(t, out), "a refused flag minted no token")
}
