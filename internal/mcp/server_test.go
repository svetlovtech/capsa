package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

type fixture struct {
	srv   *Server
	svc   *service.Service
	fake  *embed.Fake
	read  *store.Token
	write *store.Token
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	repo := store.New(testdb.New(t))
	fake := embed.NewFake(1024)
	svc := service.New(repo, fake, slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{})
	s := New(svc)
	f := &fixture{srv: s, svc: svc, fake: fake}
	var err error
	_, f.read, err = svc.CreateToken(t.Context(), "admin", "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	_, f.write, err = svc.CreateToken(t.Context(), "admin", "writer", []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	return f
}

func callArgs(args map[string]any) *mcp.CallToolRequest {
	return &mcp.CallToolRequest{Params: mcp.CallToolParams{Arguments: args}}
}

func withToken(tok *store.Token) context.Context {
	return bearer.WithToken(context.Background(), tok)
}

func resultText(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	require.NotNil(t, res)
	require.NotEmpty(t, res.Content)
	tc, ok := res.Content[0].(mcp.TextContent)
	require.True(t, ok, "expected text content, got %T", res.Content[0])
	return tc.Text
}

func callJSON(t *testing.T, res *mcp.CallToolResult, v any) {
	t.Helper()
	text := resultText(t, res)
	require.False(t, strings.HasPrefix(text, "Error:"), "tool failed: %s", text)
	require.NoError(t, json.Unmarshal([]byte(text), v), text)
}

const conceptFile = "---\ntype: Host\ntitle: contabo-main\n---\n# contabo-main\n\nПорт 8115 занят сервисом runet-ip, контейнер backend_runet_ip.\n"

func TestTools(t *testing.T) {
	f := newFixture(t)
	ctx := withToken(f.write)

	// put: the concept is stored, chunked and embedded at once.
	var put map[string]any
	res, err := f.srv.handlePut(ctx, callArgs(map[string]any{"bundle": "ops", "path": "hosts/contabo-main.md", "content": conceptFile}))
	callJSON(t, res, &put)
	assert.NoError(t, err)
	assert.Equal(t, true, put["created"])
	assert.Equal(t, "hosts/contabo-main", put["path"])
	assert.Equal(t, float64(1), put["version"])

	// search through the handler, with the read token.
	var search service.Result
	res, err = f.srv.handleSearch(withToken(f.read), callArgs(map[string]any{"query": "какой порт у runet-ip", "bundle": "ops", "limit": float64(3)}))
	callJSON(t, res, &search)
	assert.NoError(t, err)
	assert.Equal(t, "vector", search.Mode)
	require.Len(t, search.Hits, 1)
	assert.Equal(t, "hosts/contabo-main", search.Hits[0].Path)

	// Provider down: the full-text index answers and the result says so.
	f.fake.Err = errors.New("down")
	res, err = f.srv.handleSearch(withToken(f.read), callArgs(map[string]any{"query": "порт runet-ip", "bundle": "ops"}))
	callJSON(t, res, &search)
	assert.NoError(t, err)
	assert.Equal(t, "fts", search.Mode)
	assert.Len(t, search.Hits, 1)
	f.fake.Err = nil

	var get service.ConceptView
	res, err = f.srv.handleGet(withToken(f.read), callArgs(map[string]any{"bundle": "ops", "path": "hosts/contabo-main"}))
	callJSON(t, res, &get)
	assert.NoError(t, err)
	assert.Equal(t, conceptFile, get.Content)
	assert.Equal(t, "Host", get.Type)

	var list struct {
		Concepts []store.ConceptSummary `json:"concepts"`
	}
	res, err = f.srv.handleList(withToken(f.read), callArgs(map[string]any{"bundle": "ops"}))
	callJSON(t, res, &list)
	assert.NoError(t, err)
	require.Len(t, list.Concepts, 1)

	var ep struct {
		ID int64 `json:"episode_id"`
	}
	res, err = f.srv.handleRemember(ctx, callArgs(map[string]any{"bundle": "ops", "text": "проверили: порт 8115 занят"}))
	callJSON(t, res, &ep)
	assert.NoError(t, err)
	assert.Greater(t, ep.ID, int64(0))

	var dep map[string]any
	res, err = f.srv.handleDeprecate(ctx, callArgs(map[string]any{"bundle": "ops", "path": "hosts/contabo-main", "superseded_by": "hosts/other"}))
	callJSON(t, res, &dep)
	assert.NoError(t, err)
	assert.Equal(t, "deprecated", dep["status"])
	assert.Equal(t, "/hosts/other.md", dep["superseded_by"])
	assert.Equal(t, float64(2), dep["version"])

	var who map[string]any
	res, err = f.srv.handleWhoami(ctx, callArgs(nil))
	callJSON(t, res, &who)
	assert.NoError(t, err)
	assert.Equal(t, "writer", who["name"])
	assert.Equal(t, true, who["all_bundles"])

	// Scope enforcement: a read token may not write.
	res, err = f.srv.handlePut(withToken(f.read), callArgs(map[string]any{"bundle": "ops", "path": "x", "content": conceptFile}))
	assert.NoError(t, err)
	assert.Contains(t, resultText(t, res), `no "write" scope`)
	res, err = f.srv.handleRemember(withToken(f.read), callArgs(map[string]any{"bundle": "ops", "text": "x"}))
	assert.NoError(t, err)
	assert.Contains(t, resultText(t, res), `no "write" scope`)

	// Service errors surface as Error: text, not as a transport failure.
	res, err = f.srv.handleGet(withToken(f.read), callArgs(map[string]any{"bundle": "ops", "path": "ghost"}))
	assert.NoError(t, err)
	assert.Contains(t, resultText(t, res), "Error: get:", "service errors are Error: text, not transport failures")
	assert.Contains(t, resultText(t, res), "not found")
	res, err = f.srv.handlePut(ctx, callArgs(map[string]any{"bundle": "ops", "path": "bad", "content": "---\ntitle: no type\n---\n"}))
	assert.NoError(t, err)
	assert.Contains(t, resultText(t, res), "Error: put: capsa: not a concept")
}

func TestAuthHandler(t *testing.T) {
	f := newFixture(t)
	plain, _, err := f.svc.CreateToken(t.Context(), "admin", "http-agent", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	revokedPlain, revoked, err := f.svc.CreateToken(t.Context(), "admin", "revoked-agent", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	require.NoError(t, f.svc.RevokeToken(t.Context(), "admin", revoked.ID))

	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := tokenFrom(r.Context())
		_, _ = w.Write([]byte(tok.Name))
	})
	h := bearer.Wrap(f.svc, "", next)
	do := func(header string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/mcp/memory", http.NoBody)
		if header != "" {
			req.Header.Set("Authorization", header)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := do("")
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	rec = do("Bearer nope")
	assert.Equal(t, http.StatusForbidden, rec.Code)
	rec = do("Basic " + plain)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	rec = do("Bearer " + revokedPlain)
	assert.Equal(t, http.StatusForbidden, rec.Code)
	rec = do("bearer " + plain)
	assert.Equal(t, http.StatusOK, rec.Code, "the scheme is case-insensitive")
	assert.Equal(t, "http-agent", rec.Body.String())
}

func TestStreamableHTTPRoundTrip(t *testing.T) {
	f := newFixture(t)
	plain, _, err := f.svc.CreateToken(t.Context(), "admin", "http-agent", []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	_, _, err = f.svc.PutConcept(t.Context(), mustToken(t, f, plain), "ops", "hosts/contabo-main", conceptFile)
	require.NoError(t, err)

	srv := httptest.NewServer(f.srv.Handler())
	t.Cleanup(srv.Close)
	post := func(body string) (int, string) {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/mcp/memory", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+plain)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, string(raw)
	}

	// initialize, tools/list, tools/call over the real transport.
	code, raw := post(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"0"}}}`)
	require.Equal(t, http.StatusOK, code, raw)
	assert.Contains(t, raw, "capsa")
	code, raw = post(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	require.Equal(t, http.StatusOK, code, raw)
	var env struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(sseData(raw)), &env), raw)
	names := make([]string, 0, len(env.Result.Tools))
	for _, tl := range env.Result.Tools {
		names = append(names, tl.Name)
	}
	assert.Equal(t, []string{"memory_deprecate", "memory_get", "memory_list", "memory_put", "memory_remember", "memory_search", "memory_whoami"}, names)

	code, raw = post(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"memory_search","arguments":{"query":"порт runet-ip","bundle":"ops"}}}`)
	require.Equal(t, http.StatusOK, code, raw)
	assert.Contains(t, raw, "hosts/contabo-main")
	assert.Contains(t, raw, `\"mode\":\"vector\"`, "the tool result is JSON inside the JSON-RPC envelope")

	// No token: the transport is never reached.
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/mcp/memory", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	resp, err := http.DefaultClient.Do(req) // #nosec G107 -- the URL is the test server started above
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

// sseData extracts the JSON-RPC payload from an SSE response.
func sseData(raw string) string {
	for line := range strings.SplitSeq(raw, "\n") {
		if data, ok := strings.CutPrefix(line, "data:"); ok {
			return strings.TrimSpace(data)
		}
	}
	return raw
}

func mustToken(t *testing.T, f *fixture, plaintext string) *store.Token {
	t.Helper()
	tok, err := f.svc.Authenticate(t.Context(), plaintext)
	require.NoError(t, err)
	return tok
}
