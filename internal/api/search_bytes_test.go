package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/mcp"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// TestSearchAnswerBytes measures what one search costs an agent and what the
// same search costs the console: memory_search's answer over /mcp with the
// arguments an agent sends, beside the playground's requests with the same
// ones. The figures are logged on every run — the presets read them
// (`go test ./internal/api/ -run TestSearchAnswerBytes -v`). What is
// asserted: the two answer the same hits, the explanation stays beside the
// answer and never becomes a second one, and no vector travels. The smoke
// bundle is three fictional concepts.
func TestSearchAnswerBytes(t *testing.T) {
	repo := store.New(testdb.New(t))
	svc := service.New(repo, embed.NewFake(1024), slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{Reranker: &stubReranker{}, RerankCandidates: 20})
	admin, _, err := svc.CreateToken(t.Context(), "test", "admin", []string{store.ScopeRead, store.ScopeAdmin}, nil)
	require.NoError(t, err)
	tok, err := svc.Authenticate(t.Context(), admin)
	require.NoError(t, err)
	files, err := filepath.Glob(filepath.Join("..", "..", "testdata", "smoke", "concepts", "*.md"))
	require.NoError(t, err)
	require.Len(t, files, 3)
	for _, f := range files {
		raw, err := os.ReadFile(f)
		require.NoError(t, err)
		_, _, err = svc.PutConcept(t.Context(), tok, "smoke", strings.TrimSuffix(filepath.Base(f), ".md"), string(raw))
		require.NoError(t, err)
	}
	handler := NewHandler(svc)
	h := http.NewServeMux()
	handler.Register(h)

	// The agent's side: the tool over /mcp, as a client of the revision
	// sends it: the hit count and the bytes of the text an agent's client
	// hands the model — with the structured form and the whole body logged
	// beside.
	mcpServer := httptest.NewServer(mcp.New(svc, mcp.Options{Version: "test"}).Handler())
	t.Cleanup(mcpServer.Close)
	agent := func(name, args string) (n, text int) {
		var params map[string]any
		require.NoError(t, json.Unmarshal([]byte(args), &params))
		params["_meta"] = map[string]any{
			"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
			"io.modelcontextprotocol/clientInfo":         map[string]string{"name": "test", "version": "0"},
			"io.modelcontextprotocol/clientCapabilities": map[string]any{},
		}
		payload, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": params})
		require.NoError(t, err)
		req, err := http.NewRequest(http.MethodPost, mcpServer.URL+"/mcp", strings.NewReader(string(payload)))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("MCP-Protocol-Version", "2026-07-28")
		req.Header.Set("Mcp-Method", "tools/call")
		req.Header.Set("Mcp-Name", "memory_search")
		req.Header.Set("Authorization", "Bearer "+admin)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		raw, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		require.Equal(t, http.StatusOK, resp.StatusCode, string(raw))
		var env struct {
			Result struct {
				Content           []map[string]any `json:"content"`
				StructuredContent json.RawMessage  `json:"structuredContent"`
				IsError           bool             `json:"isError"`
			} `json:"result"`
		}
		require.NoError(t, json.Unmarshal(raw, &env))
		require.False(t, env.Result.IsError, string(raw))
		require.Len(t, env.Result.Content, 1)
		answer, _ := env.Result.Content[0]["text"].(string)
		var res struct {
			Hits []json.RawMessage `json:"hits"`
		}
		require.NoError(t, json.Unmarshal([]byte(answer), &res))
		text = len(answer)
		t.Logf("agent   %-44s %4d hits · text %5d B · structuredContent %5d B · body %6d B", name, len(res.Hits), text, len(env.Result.StructuredContent), len(raw))
		return len(res.Hits), text
	}

	// The console's side: the playground's request for a leg.
	screen := func(name, query string) (n, bytes int) {
		r := call(t, h, "GET", "/api/admin/search?"+query, admin, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		assert.NotContains(t, r.raw, `"embedding"`, "never a vector in the answer")
		var res struct {
			Hits []json.RawMessage `json:"hits"`
		}
		require.NoError(t, json.Unmarshal([]byte(r.raw), &res))
		t.Logf("screen  %-44s %4d hits · body %6d B", name, len(res.Hits), len(r.raw))
		return len(res.Hits), len(r.raw)
	}

	const query = "lighthouse telemetry deploy"
	// The agent's default: the server's choice, a reranker configured.
	n, text := agent("memory_search (the server's choice)", `{"name":"memory_search","arguments":{"query":"`+query+`","bundle":"smoke"}}`)
	require.Positive(t, n, "the fake provider answers and the stub ranks")
	agent("memory_search, fields path and score", `{"name":"memory_search","arguments":{"query":"`+query+`","bundle":"smoke","fields":["path","score"]}}`)

	// The screen's requests, the same arguments; the hit count is the
	// agent's when neither names a leg.
	got, _ := screen("/search (the server's choice)", "q="+url.QueryEscape(query)+"&bundle=smoke")
	assert.Equal(t, n, got, "the screen shows the answer the agent gets")
	_, wide := screen("/search mode=vector", "q="+url.QueryEscape(query)+"&bundle=smoke&mode=vector")
	screen("/search mode=vector rerank=off", "q="+url.QueryEscape(query)+"&bundle=smoke&mode=vector&rerank=off")
	screen("/search mode=word", "q="+url.QueryEscape(query)+"&bundle=smoke&mode=word")
	screen("/search mode=word rerank=off", "q="+url.QueryEscape(query)+"&bundle=smoke&mode=word&rerank=off")

	// The explanation is beside the answer: the view is the tool's answer
	// with a little on each hit, never a second answer.
	assert.Less(t, wide, 2*text+200, "the playground's request stays under twice the agent's text")
}
