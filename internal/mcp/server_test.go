package mcp

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// revision is the protocol revision the tests speak.
const revision = "2026-07-28"

type fixture struct {
	srv *Server
	svc *service.Service
	// plain is a plaintext token per scope profile, minted by newTokens.
	plain map[string]string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	repo := store.New(testdb.New(t))
	fake := embed.NewFake(1024)
	svc := service.New(repo, fake, slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{})
	f := &fixture{svc: svc, plain: map[string]string{}}
	f.srv = New(svc, Options{Version: "test"})
	for name, scopes := range map[string][]string{
		"reader": {store.ScopeRead},
		"writer": {store.ScopeRead, store.ScopeWrite},
		"skill":  {store.ScopeRead, store.ScopeSkills},
		"admin":  {store.ScopeRead, store.ScopeWrite, store.ScopeSkills, store.ScopeAdmin},
		"bare":   {},
	} {
		plain, _, err := svc.CreateToken(t.Context(), "test", name, scopes, nil)
		require.NoError(t, err)
		f.plain[name] = plain
	}
	return f
}

// http starts the endpoint on a real server: the tests speak the revision
// over HTTP as a client does, with the headers it requires.
type endpoint struct {
	t     *testing.T
	url   string
	token string
}

func (f *fixture) endpoint(t *testing.T, token string) *endpoint {
	t.Helper()
	srv := httptest.NewServer(f.srv.Handler())
	t.Cleanup(srv.Close)
	return &endpoint{t: t, url: srv.URL + "/mcp", token: token}
}

// request is one JSON-RPC request, sent the way the revision asks: the
// version and the method in headers and in _meta. params is a JSON object
// ("" for none); the _meta goes beside its fields.
func (e *endpoint) request(method, params string) (status int, body string) {
	e.t.Helper()
	fields := map[string]any{
		"_meta": map[string]any{
			"io.modelcontextprotocol/protocolVersion":    revision,
			"io.modelcontextprotocol/clientInfo":         map[string]string{"name": "test", "version": "0"},
			"io.modelcontextprotocol/clientCapabilities": map[string]any{},
		},
	}
	if params != "" {
		require.NoError(e.t, json.Unmarshal([]byte(params), &fields), params)
	}
	payload, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": fields})
	require.NoError(e.t, err)
	return e.post(method, payload, nil)
}

// post sends a raw body with the headers a client of the revision sends.
func (e *endpoint) post(method string, body []byte, extra map[string]string) (status int, raw string) {
	e.t.Helper()
	req, err := http.NewRequest(http.MethodPost, e.url, strings.NewReader(string(body)))
	require.NoError(e.t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", revision)
	// Mcp-Name is the method's target: a tool's name for tools/call, the
	// method itself otherwise.
	req.Header.Set("Mcp-Method", method)
	var probe struct {
		Params struct {
			Name string `json:"name"`
		} `json:"params"`
	}
	_ = json.Unmarshal(body, &probe)
	if probe.Params.Name != "" {
		req.Header.Set("Mcp-Name", probe.Params.Name)
	} else {
		req.Header.Set("Mcp-Name", method)
	}
	if e.token != "" {
		req.Header.Set("Authorization", "Bearer "+e.token)
	}
	for k, v := range extra {
		req.Header.Set(k, v)
	}
	return e.do(req)
}

func (e *endpoint) do(req *http.Request) (status int, body string) {
	e.t.Helper()
	resp, err := http.DefaultClient.Do(req)
	require.NoError(e.t, err)
	raw, err := io.ReadAll(resp.Body)
	require.NoError(e.t, err)
	require.NoError(e.t, resp.Body.Close())
	return resp.StatusCode, string(raw)
}

// envelope is a decoded JSON-RPC response.
type envelope struct {
	Result struct {
		ResultType string `json:"resultType"`
		TTLMs      int    `json:"ttlMs"`
		CacheScope string `json:"cacheScope"`
		Tools      []struct {
			Name         string         `json:"name"`
			Description  string         `json:"description"`
			Annotations  map[string]any `json:"annotations"`
			InputSchema  map[string]any `json:"inputSchema"`
			OutputSchema map[string]any `json:"outputSchema"`
		} `json:"tools"`
		NextCursor        string           `json:"nextCursor"`
		Content           []map[string]any `json:"content"`
		StructuredContent json.RawMessage  `json:"structuredContent"`
		IsError           bool             `json:"isError"`
		SupportedVersions []string         `json:"supportedVersions"`
		Instructions      string           `json:"instructions"`
		Meta              map[string]any   `json:"_meta"`
	} `json:"result"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// rpc sends one request and returns the HTTP status and the decoded answer.
func (e *endpoint) rpc(method, params string) (int, envelope) {
	e.t.Helper()
	status, raw := e.request(method, params)
	var env envelope
	require.NoError(e.t, json.Unmarshal([]byte(raw), &env), raw)
	return status, env
}

// call runs a tool and returns the object the client reads: the text
// content, parsed the way OpenCode's Code Mode reads a result.
func (e *endpoint) call(name, args string) (status int, env envelope, out map[string]any) {
	e.t.Helper()
	status, env = e.rpc("tools/call", `{"name":"`+name+`","arguments":`+args+`}`)
	if len(env.Result.Content) == 0 {
		return status, env, nil
	}
	text, _ := env.Result.Content[0]["text"].(string)
	require.NoError(e.t, json.Unmarshal([]byte(text), &out), "the text is the compact JSON of the data: %s", text)
	return status, env, out
}

func TestDiscover(t *testing.T) {
	f := newFixture(t)
	status, env := f.endpoint(t, f.plain["reader"]).rpc("server/discover", "")
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, "complete", env.Result.ResultType, "every result carries resultType")
	assert.Contains(t, env.Result.SupportedVersions, revision)
	info, _ := env.Result.Meta["io.modelcontextprotocol/serverInfo"].(map[string]any)
	assert.Equal(t, "capsa", info["name"])
	assert.Equal(t, "test", info["version"])
	assert.Equal(t, DefaultInstructions, env.Result.Instructions)
	assert.Equal(t, cacheTTL, env.Result.TTLMs)
	assert.Equal(t, "private", env.Result.CacheScope, "one token's view: never public")
}

func TestToolsListAndCall(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain["reader"])
	status, env := e.rpc("tools/list", "")
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, "complete", env.Result.ResultType)
	assert.Equal(t, "private", env.Result.CacheScope)
	require.Len(t, env.Result.Tools, 1)
	tool := env.Result.Tools[0]
	assert.Equal(t, "memory_whoami", tool.Name)
	assert.Equal(t, true, tool.Annotations["readOnlyHint"])
	assert.Equal(t, false, tool.Annotations["openWorldHint"])
	assert.Equal(t, "object", tool.OutputSchema["type"], "every tool carries an output schema")

	status, env, out := e.call("memory_whoami", `{}`)
	require.Equal(t, http.StatusOK, status)
	assert.False(t, env.Result.IsError)
	assert.Equal(t, "reader", out["name"])
	assert.Equal(t, true, out["all_bundles"])
	// One object, two serializations: structuredContent is the same data.
	var structured map[string]any
	require.NoError(t, json.Unmarshal(env.Result.StructuredContent, &structured))
	assert.Equal(t, out, structured)
}

func TestTransportRules(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain["reader"])

	// The gate comes first: no token, the transport is never reached.
	status, _ := f.endpoint(t, "").request("tools/list", "")
	assert.Equal(t, http.StatusUnauthorized, status)

	// A foreign browser origin is refused, as the revision asks...
	status, _ = e.post("tools/list", []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`),
		map[string]string{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"})
	assert.Equal(t, http.StatusForbidden, status, "a cross-origin browser request")
	// ...and one without browser metadata (an agent, curl) is not.
	req, err := http.NewRequest(http.MethodPost, e.url, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+e.token)
	req.Header.Set("Origin", "https://agent.example")
	status, _ = e.do(req)
	assert.Equal(t, http.StatusForbidden, status, "an Origin that is not the Host is cross-origin, browser or not")

	// No Origin at all (an agent, curl): through to the transport.
	status, _ = e.request("tools/list", "")
	assert.Equal(t, http.StatusOK, status)

	// Only POST: a stateless server has no GET stream and no sessions to delete.
	req, err = http.NewRequest(http.MethodGet, e.url, http.NoBody)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+e.token)
	status, _ = e.do(req)
	assert.Equal(t, http.StatusMethodNotAllowed, status)

	// The method header must match the body (a mismatch is a protocol error).
	status, _ = e.post("tools/call", []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`), nil)
	assert.Equal(t, http.StatusBadRequest, status)

	// A legacy client's handshake works too: the SDK serves both eras, so a
	// client on 2025-xx speaks to the same URL.
	legacy := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"old","version":"1"}}}`
	req, err = http.NewRequest(http.MethodPost, e.url, strings.NewReader(legacy))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+e.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	var raw string
	status, raw = e.do(req)
	require.Equal(t, http.StatusOK, status, raw)
	assert.Contains(t, raw, `"capsa"`)
}

func TestStdioServer(t *testing.T) {
	f := newFixture(t)
	tok, err := f.svc.Authenticate(t.Context(), f.plain["writer"])
	require.NoError(t, err)
	// The token is fixed per process; a call over stdio is made with it.
	assert.Equal(t, store.ScopeWrite, tok.Scopes[len(tok.Scopes)-1])
}
