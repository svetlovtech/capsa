package hub

// The hub's file: what CAPSA_SERVERS_FILE names, read as `capsa hub` reads it. An error names the
// server and its field — never a value.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// serverByName answers the server of a name; ok is false when the file does not have it. The tests are its door:
// nothing of production calls it.
func serverByName(servers []HubServer, name string) (HubServer, bool) {
	for _, s := range servers {
		if s.Name == name {
			return s, true
		}
	}
	return HubServer{}, false
}

// writeHubFile writes the hub's file for a test and answers its path.
func writeHubFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "servers.json")
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	return path
}

// hubVars answers the variables of a test's file: the ones it names with a value, the rest empty.
func hubVars(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

// A file as it stands is read in its order, and a token is read from the variable its server names.
func TestHubFileRead(t *testing.T) {
	path := writeHubFile(t, `{"servers":[
		{"name":"work","url":"https://capsa.work.example.com","token_env":"CAPSA_TOKEN_WORK"},
		{"name":"home-2","url":"http://127.0.0.1:8116","token_env":"CAPSA_HOME_2"}
	]}`)
	servers, err := ReadHubServers(path, hubVars(map[string]string{"CAPSA_TOKEN_WORK": " a token ", "CAPSA_HOME_2": "another"}))
	require.NoError(t, err)
	require.Len(t, servers, 2)
	assert.Equal(t, []string{"work", "home-2"}, names(servers), "the file's order")
	assert.Equal(t, "https://capsa.work.example.com", servers[0].URL)
	assert.Equal(t, "CAPSA_TOKEN_WORK", servers[0].TokenEnv)
	assert.Equal(t, "a token", servers[0].Token, "the spaces around a token are not the token")
	assert.Equal(t, HubServer{Name: "home-2", URL: "http://127.0.0.1:8116", TokenEnv: "CAPSA_HOME_2", Token: "another"}, servers[1])

	home, ok := serverByName(servers, "home-2")
	assert.True(t, ok)
	assert.Equal(t, servers[1], home)
	_, ok = serverByName(servers, "elsewhere")
	assert.False(t, ok)

	// A name of thirty-two characters is the longest; a variable may hold digits and underscores.
	path = writeHubFile(t, `{"servers":[{"name":"`+strings.Repeat("a", 32)+`","url":"https://a.example.com","token_env":"A_1"}]}`)
	_, err = ReadHubServers(path, hubVars(map[string]string{"A_1": "x"}))
	require.NoError(t, err)
}

// Every defect of the file is a usage error naming the server and its field — never a value.
func TestHubFileRefused(t *testing.T) {
	const (
		work = `{"name":"work","url":"https://capsa.example.com","token_env":"CAPSA_TOKEN_WORK"}`
		home = `{"name":"home","url":"https://home.example.com","token_env":"CAPSA_TOKEN_HOME"}`
	)
	vars := hubVars(map[string]string{"CAPSA_TOKEN_WORK": "w", "CAPSA_TOKEN_HOME": "h"})
	for _, tt := range []struct {
		name  string
		body  string
		wants []string
		// never: a value no error may carry.
		never []string
	}{
		{name: "no server", body: `{"servers":[]}`, wants: []string{ServersFileEnv, "names no server"}},
		{name: "no key", body: `{}`, wants: []string{ServersFileEnv, "names no server"}},
		{name: "not an object", body: `[` + work + `]`, wants: []string{ServersFileEnv, "is not the hub's file"}},
		{name: "not JSON", body: `{"servers": [`, wants: []string{ServersFileEnv, "is not the hub's file"}},
		{name: "an unknown key of the file", body: `{"servers":[` + work + `],"tokens":[]}`, wants: []string{ServersFileEnv, `an unknown key, "tokens"`}},
		{name: "servers is not an array", body: `{"servers":{"name":"work"}}`, wants: []string{ServersFileEnv, "servers must be an array"}, never: []string{"work"}},
		{name: "seventeen", body: `{"servers":[` + strings.Repeat(work+",", 16) + home + `]}`, wants: []string{ServersFileEnv, "names 17 servers: 16 at the most"}},
		{name: "a bad name", body: `{"servers":[{"name":"Work","url":"https://capsa.example.com","token_env":"CAPSA_TOKEN_WORK"}]}`,
			wants: []string{"server 1: name must match"}, never: []string{"Work"}},
		{name: "a name twice", body: `{"servers":[` + work + `,` + work + `]}`, wants: []string{`server "work" stands twice`}},
		{name: "the hub's own word as a name", body: `{"servers":[{"name":"all","url":"https://capsa.example.com","token_env":"CAPSA_TOKEN_WORK"}]}`,
			wants: []string{`server "all": name is not the hub's own word "all"`}},
		{name: "a name twice, the second one named", body: `{"servers":[` + work + `,{"name":"work","url":"https://other.example.com","token_env":"CAPSA_TOKEN_WORK"}]}`,
			wants: []string{`server "work" stands twice`}, never: []string{"other.example.com"}},
		{name: "a bad url", body: `{"servers":[{"name":"work","url":"capsa.example.com/mcp","token_env":"CAPSA_TOKEN_WORK"}]}`,
			wants: []string{`server "work": url must be a base address`}, never: []string{"capsa.example.com/mcp"}},
		{name: "a port and no host", body: `{"servers":[{"name":"work","url":"http://:8116","token_env":"CAPSA_TOKEN_WORK"}]}`,
			wants: []string{`server "work": url must be a base address with the scheme http or https and a host`}},
		{name: "a url with user information", body: `{"servers":[{"name":"work","url":"https://u:p@capsa.example.com","token_env":"CAPSA_TOKEN_WORK"}]}`,
			wants: []string{`server "work": url must not carry user information`}, never: []string{"u:p"}},
		{name: "a url with a path", body: `{"servers":[{"name":"work","url":"https://capsa.example.com/mcp","token_env":"CAPSA_TOKEN_WORK"}]}`,
			wants: []string{`server "work": url must name the server alone`}},
		{name: "a url with a query", body: `{"servers":[{"name":"work","url":"https://capsa.example.com?x=1","token_env":"CAPSA_TOKEN_WORK"}]}`,
			wants: []string{`server "work": url must name the server alone`}, never: []string{"x=1"}},
		// A delimiter alone leaves no query and no fragment to see: the /mcp the client appends
		// would land in the one or in the other. It is refused wherever it stands.
		{name: "a url ending in a question mark", body: `{"servers":[{"name":"work","url":"https://capsa.example.com?","token_env":"CAPSA_TOKEN_WORK"}]}`,
			wants: []string{`server "work": url must name the server alone`}},
		{name: "a url ending in a hash", body: `{"servers":[{"name":"work","url":"https://capsa.example.com#","token_env":"CAPSA_TOKEN_WORK"}]}`,
			wants: []string{`server "work": url must name the server alone`}},
		{name: "a url with a fragment", body: `{"servers":[{"name":"work","url":"https://capsa.example.com#mcp","token_env":"CAPSA_TOKEN_WORK"}]}`,
			wants: []string{`server "work": url must name the server alone`}},
		{name: "no url", body: `{"servers":[{"name":"work","token_env":"CAPSA_TOKEN_WORK"}]}`, wants: []string{`server "work": url is required`}},
		{name: "a url that is not a string", body: `{"servers":[{"name":"work","url":7,"token_env":"CAPSA_TOKEN_WORK"}]}`, wants: []string{`server "work": url must be a string`}},
		{name: "the key token", body: `{"servers":[{"name":"work","url":"https://capsa.example.com","token":"a value of a token","token_env":"CAPSA_TOKEN_WORK"}]}`,
			wants: []string{`server "work": an unknown key, "token"`}, never: []string{"a value of a token"}},
		{name: "a bad token_env", body: `{"servers":[{"name":"work","url":"https://capsa.example.com","token_env":"capsa_token_work"}]}`,
			wants: []string{`server "work": token_env must match`}, never: []string{"capsa_token_work"}},
		{name: "no token_env", body: `{"servers":[{"name":"work","url":"https://capsa.example.com"}]}`, wants: []string{`server "work": token_env is required`}},
		{name: "an empty token variable", body: `{"servers":[{"name":"work","url":"https://capsa.example.com","token_env":"CAPSA_TOKEN_NONE"}]}`,
			wants: []string{`server "work": token_env names CAPSA_TOKEN_NONE, which is empty`}},
		{name: "a server that is not an object", body: `{"servers":["work"]}`, wants: []string{ServersFileEnv, "is not the hub's file"}, never: []string{"work"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := writeHubFile(t, tt.body)
			servers, err := ReadHubServers(path, vars)
			require.Error(t, err)
			var usage *hubFileError
			assert.True(t, errors.As(err, &usage), "a usage error: %v", err)
			assert.Nil(t, servers)
			for _, want := range tt.wants {
				assert.Contains(t, err.Error(), want)
			}
			for _, never := range tt.never {
				assert.NotContains(t, err.Error(), never)
			}
		})
	}
}

// A file that is not there is a usage error naming the setting; the path is not an error's to quote.
func TestHubFileMissing(t *testing.T) {
	_, err := ReadHubServers(filepath.Join(t.TempDir(), "absent.json"), hubVars(nil))
	require.Error(t, err)
	var usage *hubFileError
	assert.True(t, errors.As(err, &usage))
	assert.Contains(t, err.Error(), ServersFileEnv)
	assert.Contains(t, err.Error(), "cannot be read")
}

// lineJSON is a server's line as a document prints it.
func lineJSON(t *testing.T, line HubLine) string {
	t.Helper()
	raw, err := json.Marshal(line)
	require.NoError(t, err)
	return string(raw)
}

// A server's line is made by the file's own rules and read back as the file reads it: its variable is
// derived from its name, and what the file refuses it refuses — the field named, never a value.
func TestHubLine(t *testing.T) {
	line, err := NewHubLine("work", "https://capsa.example.com")
	require.NoError(t, err)
	assert.Equal(t, HubLine{Name: "work", URL: "https://capsa.example.com", TokenEnv: "CAPSA_TOKEN_WORK"}, line)
	assert.Equal(t, `{"name":"work","url":"https://capsa.example.com","token_env":"CAPSA_TOKEN_WORK"}`, lineJSON(t, line), "the three keys of the file, and no other")
	lab, err := NewHubLine("my-lab", "http://127.0.0.1:8116")
	require.NoError(t, err)
	assert.Equal(t, "CAPSA_TOKEN_MY_LAB", lab.TokenEnv, "a hyphen of a name is an underscore of its variable: no two names share one")

	// The line as it is printed is a line of the file: pasted under servers, the hub reads it back.
	path := writeHubFile(t, `{"servers":[`+lineJSON(t, line)+`]}`)
	servers, err := ReadHubServers(path, hubVars(map[string]string{"CAPSA_TOKEN_WORK": "a token"}))
	require.NoError(t, err)
	assert.Equal(t, []HubServer{{Name: "work", URL: "https://capsa.example.com", TokenEnv: "CAPSA_TOKEN_WORK", Token: "a token"}}, servers)

	for _, tt := range []struct {
		name, hub, address, want string
		never                    string // a value no error may carry
	}{
		{"a name in capitals", "Work", "https://capsa.example.com", "name must match", "Work"},
		{"an underscore in a name", "my_lab", "https://capsa.example.com", "name must match", "my_lab"},
		{"no name", "", "https://capsa.example.com", "name must match", ""},
		{"an address with no host", "work", "http://:8116", "url must be a base address with the scheme http or https and a host", ""},
		{"an address with user information", "work", "https://u:p@capsa.example.com", "url must not carry user information", "u:p"},
		{"an address with a path", "work", "https://capsa.example.com/mcp", "url must name the server alone", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			line, err := NewHubLine(tt.hub, tt.address)
			var usage *hubFileError
			assert.True(t, errors.As(err, &usage), "the file's own error: %v", err)
			assert.Equal(t, HubLine{}, line)
			assert.Contains(t, err.Error(), tt.want)
			if tt.never != "" {
				assert.NotContains(t, err.Error(), tt.never)
			}
		})
	}
}
