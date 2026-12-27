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
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/mcp"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// TestSearchAnswerBytes measures what one search costs an agent and what the
// same search costs the console: memory_search's answer over /mcp with the
// arguments an agent sends, beside the playground's requests with the same
// ones. The figures are logged on every run — the presets read them
// (`go test ./internal/api/ -run TestSearchAnswerBytes -v`). What is
// asserted: the two answer the same hits, the view's `agent_answer` is
// memory_search's document with the same count of bytes (so this answer is
// under the byte budget — the budget is not assumed), the explanation stays beside the answer and never
// becomes a second one, and no vector travels. The smoke bundle is three
// fictional concepts.
func TestSearchAnswerBytes(t *testing.T) {
	repo := teststore.Store(t)
	svc := service.New(repo, embedtest.NewFake(store.VectorDim), slog.New(slog.DiscardHandler), service.Config{Reranker: &stubReranker{}, RerankCandidates: 20, RerankWords: true, RerankVector: true})
	admin, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "admin", []string{store.ScopeRead, store.ScopeAdmin}, nil)
	require.NoError(t, err)
	tok, err := svc.Tokens().Authenticate(t.Context(), admin)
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
	mcpServer := httptest.NewServer(mcp.New(svc, &mcp.Options{Version: nameTest}).Handler())
	t.Cleanup(mcpServer.Close)
	agent := func(name, args string) (n, text int, answer string) {
		var params map[string]any
		require.NoError(t, json.Unmarshal([]byte(args), &params))
		params["_meta"] = map[string]any{
			"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
			"io.modelcontextprotocol/clientInfo":         map[string]string{"name": nameTest, "version": "0"},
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
		// The client carries a Timeout: a handler that never answers fails the test inside the minute,
		// by name, where the suite's timeout would end the binary naming no test.
		resp, err := (&http.Client{Timeout: time.Minute}).Do(req)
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
		answer, _ = env.Result.Content[0]["text"].(string)
		var res struct {
			Hits []json.RawMessage `json:"hits"`
		}
		require.NoError(t, json.Unmarshal([]byte(answer), &res))
		text = len(answer)
		t.Logf("agent   %-44s %4d hits · text %5d B · structuredContent %5d B · body %6d B", name, len(res.Hits), text, len(env.Result.StructuredContent), len(raw))
		return len(res.Hits), text, answer
	}

	// The console's side: the playground's request for a leg.
	// own is the body without the agent's copy of the answer: what the
	// explanation costs beside what the agent gets.
	screen := func(name, query string) (n, own int, agentCopy string) {
		r := call(t, h, methodGET, "/api/admin/search?"+query, admin, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		assert.NotContains(t, r.raw, `"embedding"`, "never a vector in the answer")
		var res struct {
			Hits        []json.RawMessage `json:"hits"`
			AgentAnswer string            `json:"agent_answer"`
			AgentBytes  int               `json:"agent_bytes"`
		}
		require.NoError(t, json.Unmarshal([]byte(r.raw), &res))
		assert.Equal(t, len(res.AgentAnswer), res.AgentBytes, "agent_bytes is the length of agent_answer")
		encoded, err := json.Marshal(res.AgentAnswer)
		require.NoError(t, err)
		t.Logf("screen  %-44s %4d hits · body %6d B · the agent's copy %5d B · the explanation %5d B", name, len(res.Hits), len(r.raw), len(encoded), len(r.raw)-len(encoded))
		return len(res.Hits), len(r.raw) - len(encoded), res.AgentAnswer
	}

	const query = "lighthouse telemetry deploy"
	// The agent's default: the server's choice, a reranker configured.
	n, text, toolText := agent("memory_search (the server's choice)", `{"name":"memory_search","arguments":{"query":"`+query+`","bundle":"smoke"}}`)
	require.Positive(t, n, "the fake provider answers and the stub ranks")
	agent("memory_search, fields path and score", `{"name":"memory_search","arguments":{"query":"`+query+`","bundle":"smoke","fields":["path","score"]}}`)
	// The passage, asked for by name: what the listing saves an agent who reads titles first.
	_, passage, _ := agent("memory_search, fields title, path and text", `{"name":"memory_search","arguments":{"query":"`+query+`","bundle":"smoke","fields":["title","path","text"]}}`)
	assert.Less(t, text, passage, "the answer with no fields is the listing: it costs less than the passage")

	// The screen's requests, the same arguments; the hit count is the
	// agent's when neither names a leg.
	got, _, agentCopy := screen("/search (the server's choice)", "q="+url.QueryEscape(query)+"&bundle=smoke")
	assert.Equal(t, n, got, "the screen shows the answer the agent gets")
	// «What the agent gets» is memory_search's answer: the same document
	// and the same count of bytes as the text the tool hands the model. The
	// client's library orders the keys its own way (the SDK's text is sorted,
	// the service's is in its fields' order), so what is pinned is the
	// document and its length. The two differ the day the budget cuts the
	// tool's — this answer is under it.
	assert.JSONEq(t, toolText, agentCopy, "agent_answer is memory_search's answer")
	assert.Len(t, agentCopy, len(toolText), "and the same count of bytes")
	// The vector leg, named: a leg's answer under its own score, not the server's
	// fused choice any more.
	_, wide, _ := screen("/search mode=vector", "q="+url.QueryEscape(query)+"&bundle=smoke&mode=vector")
	screen("/search mode=vector rerank=off", "q="+url.QueryEscape(query)+"&bundle=smoke&mode=vector&rerank=off")
	_, _, wordCopy := screen("/search mode=word", "q="+url.QueryEscape(query)+"&bundle=smoke&mode=word")
	screen("/search mode=word rerank=off", "q="+url.QueryEscape(query)+"&bundle=smoke&mode=word&rerank=off")
	var shaped struct {
		Mode string `json:"mode"`
	}
	require.NoError(t, json.Unmarshal([]byte(wordCopy), &shaped))
	assert.True(t, strings.HasPrefix(shaped.Mode, "fts"), "the word leg's copy carries the mode the route answers with: %q", shaped.Mode)

	// The explanation is beside the answer: the view is the tool's answer
	// with a little on each hit, never a second one. The agent's copy is
	// counted apart — it is the agent's bytes, shown as they are. The page's
	// hits carry the passage, so the part is measured against the agent's
	// answer that names it: 3 300 B against 1 620 B on 2026-12-20 (the
	// bound: 3 440) — each hit's three counters are part of the explanation.
	// It was measured against the agent's whole text while that carried the
	// passages — 2 362 B with every key named; the search answers a listing
	// now, 988 B here, and the page's part did not shrink with it.
	assert.Less(t, wide, 2*passage+200, "the playground's own part stays under twice the agent's text")
}
