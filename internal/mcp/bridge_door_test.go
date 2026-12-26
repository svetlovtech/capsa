package mcp

// The bridge against the real door: the server's own handler under the bearer on an httptest.Server,
// the fixture stored. These need the test server; the bridge's tests without one, which run on the
// three systems, are in the hub's package (internal/mcp/hub/bridge_test.go); these start the bridge by
// the harness of stdio_test.go.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/service"
)

// door starts the fixture's /mcp on a real server as the token: the endpoint a direct POST goes
// to, and the base address the bridge is given.
func (f *fixture) door(t *testing.T, token string) (e *endpoint, address string) {
	t.Helper()
	e = f.endpoint(t, token)
	return e, strings.TrimSuffix(e.url, "/mcp")
}

// asSent is a client's request the way a client of the revision sends it — the version and the
// client in _meta, as `request` builds them — as the line the bridge gets. The bridge carries it
// as it came, and the transport draws the metadata headers from its body.
func asSent(t *testing.T, id int, method, params string) string {
	t.Helper()
	fields := map[string]any{
		"_meta": map[string]any{
			"io.modelcontextprotocol/protocolVersion":    revision,
			"io.modelcontextprotocol/clientInfo":         map[string]string{keyName: testVersion, keyVersion: "0"},
			"io.modelcontextprotocol/clientCapabilities": map[string]any{},
		},
	}
	if params != "" {
		require.NoError(t, json.Unmarshal([]byte(params), &fields), params)
	}
	payload, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": fields})
	require.NoError(t, err)
	return string(payload)
}

// through is one line of the bridge's stdout, as a decoded answer.
func through(t *testing.T, line string) envelope {
	t.Helper()
	var env envelope
	require.NoError(t, json.Unmarshal([]byte(line), &env), line)
	return env
}

// Through the bridge the catalog is the door's own — tools/list equals what a direct POST answers,
// nothing re-described — and a search finds what is stored.
func TestBridgeCarriesTheDoor(t *testing.T) {
	f := newFixture(t)
	f.put(t, "ops", "hosts/contabo-main", conceptFile)
	direct, address := f.door(t, f.plain[tokenWriter])
	s := startBridge(t, address, f.plain[tokenWriter])

	status, listed := direct.request("tools/list", "")
	require.Equal(t, http.StatusOK, status)
	s.say(asSent(t, 1, "tools/list", ""))
	assert.JSONEq(t, listed, s.out.await(t, 1)[0], "the catalog as /mcp answers it")
	require.NotEmpty(t, through(t, listed).Result.Tools)

	s.say(asSent(t, 2, "tools/call", `{"name":"memory_search","arguments":{"query":"порт","bundle":"ops"}}`))
	hit := through(t, s.out.await(t, 2)[1])
	assert.False(t, hit.Result.IsError, "a hit, not an error")
	require.Len(t, hit.Result.Content, 1)
	var page struct {
		Hits []map[string]any `json:"hits"`
	}
	require.NoError(t, json.Unmarshal([]byte(hit.Result.Content[0]["text"].(string)), &page))
	require.Len(t, page.Hits, 1)
	assert.Equal(t, "hosts/contabo-main", page.Hits[0][keyPath])
	require.NoError(t, s.end())
}

// A token's scopes hold through the bridge as they hold over HTTP: a read token is refused a write
// tool in the door's own words, and a tool the door does not hold is its own error — sent under a
// status that is not 2xx, and carried as it was written.
func TestBridgeHoldsTheScopesAsTheDoorDoes(t *testing.T) {
	f := newFixture(t)
	direct, address := f.door(t, f.plain[tokenReader])
	s := startBridge(t, address, f.plain[tokenReader])

	const write = `{"name":"memory_store","arguments":{"bundle":"ops","path":"x","content":"---\ntype: x\n---\n"}}`
	_, refused := direct.request("tools/call", write)
	var answer envelope
	require.NoError(t, json.Unmarshal([]byte(refused), &answer))
	require.True(t, answer.Result.IsError || answer.Error != nil, "the door refuses the write: %s", refused)
	assert.Contains(t, refused, "write", "in the scope it needs")
	s.say(asSent(t, 1, "tools/call", write))
	assert.JSONEq(t, refused, s.out.await(t, 1)[0], "the refusal as /mcp answers it")

	status, unknown := direct.request("tools/call", `{"name":"no_such_tool","arguments":{}}`)
	require.GreaterOrEqual(t, status, http.StatusBadRequest, "the door's own status for a tool it does not hold")
	refusedByProtocol := through(t, unknown)
	require.NotNil(t, refusedByProtocol.Error, "a JSON-RPC error of the door's own")
	s.say(asSent(t, 2, "tools/call", `{"name":"no_such_tool","arguments":{}}`))
	assert.Equal(t, refusedByProtocol.Error, through(t, s.out.await(t, 2)[1]).Error, "the door's own error, carried as it was written")
	require.NoError(t, s.end())
}

// A claim carried by the bridge names who is working from the environment the bridge was given: the
// session, the harness and the machine of the holder, as the door reads the three headers.
func TestBridgeClaimNamesWhoIsWorking(t *testing.T) {
	f := newFixture(t)
	tok := f.token(t, tokenWriter)
	_, err := f.svc.TaskCreate(t.Context(), tok, opsBundle, service.TaskInput{Path: "tasks/bridge", Title: "bridge"})
	require.NoError(t, err)
	t.Setenv("CAPSA_SESSION", "ses_bridge")
	t.Setenv("CAPSA_HARNESS", "harness-of-the-test")
	t.Setenv("CAPSA_MACHINE", "box-of-the-test")
	_, address := f.door(t, f.plain[tokenWriter])
	s := startBridge(t, address, f.plain[tokenWriter])
	s.say(asSent(t, 1, "tools/call", `{"name":"task_claim","arguments":{"bundle":"ops","path":"tasks/bridge"}}`))
	line := s.out.await(t, 1)[0]
	require.NoError(t, s.end())
	res := through(t, line).Result
	require.False(t, res.IsError, line)
	var out struct {
		Task *claimedLease `json:"task"`
	}
	require.NoError(t, json.Unmarshal(res.StructuredContent, &out), line)
	require.NotNil(t, out.Task, line)
	assert.Equal(t, "ses_bridge", out.Task.Session)
	assert.Equal(t, "harness-of-the-test", out.Task.Harness)
	assert.Equal(t, "box-of-the-test", out.Task.Machine)
	assert.Equal(t, tokenWriter, out.Task.Holder)
}

// A session's cookie opens the admin API alone. As the bridge's token it is refused at the first
// request — the probe — and the line names CAPSA_TOKEN, never the cookie's value.
func TestBridgeReadsNoSessionCookie(t *testing.T) {
	f := newFixture(t)
	const password = "a password long enough"
	_, err := f.svc.Console().AddUser(t.Context(), "admin", "alice", password)
	require.NoError(t, err)
	session, _, err := f.svc.Console().Login(t.Context(), "alice", password, "127.0.0.1")
	require.NoError(t, err)
	_, address := f.door(t, "")

	err = Bridge(context.Background(), &stdinUnread{t}, io.Discard, BridgeOptions{ServerURL: address, Token: session})
	require.ErrorIs(t, err, ErrTokenRefused)
	assert.NotContains(t, err.Error(), session)
	assert.NotContains(t, err.Error(), bearer.SessionCookie)
}
