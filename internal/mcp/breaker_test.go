package mcp

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// silent is an embeddings server that answers a vector along the axis of the text's place, or holds every
// request until the client gives up once hung is set.
type silent struct {
	*httptest.Server
	hung  atomic.Bool
	calls atomic.Int64
	// release lets the held requests end at the test's end: a client that gave up does not end its server's.
	release chan struct{}
}

func newSilent(t *testing.T) *silent {
	t.Helper()
	s := &silent{release: make(chan struct{})}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.calls.Add(1)
		if s.hung.Load() {
			_, _ = io.Copy(io.Discard, r.Body)
			select {
			case <-r.Context().Done():
			case <-s.release:
			}
			return
		}
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		data := make([]map[string]any, 0, len(req.Input))
		for i := range req.Input {
			v := make([]float32, store.VectorDim)
			v[i] = 1
			data = append(data, map[string]any{"index": i, "embedding": v})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(func() { close(s.release); s.Close() })
	return s
}

// memory_health names the provider's breaker in both states: closed while the provider answers, open once it ran
// out of its time — and the search beside it answers by the words without asking. Without a provider the object is
// configured alone.
func TestHealthNamesTheBreakerOfTheProvider(t *testing.T) {
	srv := newSilent(t)
	emb, err := embed.NewOpenAI(&embed.OpenAIConfig{BaseURL: srv.URL, Model: "m", Dim: store.VectorDim, Timeout: 200 * time.Millisecond, Attempts: 1})
	require.NoError(t, err)
	svc := service.New(teststore.Store(t), emb, slog.New(slog.DiscardHandler), service.Config{})
	f := &fixture{srv: New(svc, &Options{Version: testVersion}), svc: svc, plain: map[string]string{}}
	plain, _, err := svc.Tokens().CreateToken(t.Context(), testCompany, tokenWriter, []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	f.plain[tokenWriter] = plain
	f.put(t, "kb", "a", "---\ntype: Note\n---\ncanary one\n")
	e := f.endpoint(t, plain)
	const health = `{"bundle":"kb"}`
	const args = `{"bundle":"kb","query":"canary"}`

	// A provider that answers: the breaker is closed, in every shape of the answer.
	assert.Equal(t, map[string]any{"configured": true, "breaker": "closed"}, e.must(toolMemoryHealth, health)["embeddings"])
	assert.Equal(t, map[string]any{"configured": true, "breaker": "closed"}, e.must(toolMemoryHealth, "{}")["embeddings"])
	assert.Equal(t, "hybrid", e.must(toolMemorySearch, args)["mode"])

	// The provider runs out of its time: the search waits for it and the words answer; the breaker is open.
	srv.hung.Store(true)
	res := e.must(toolMemorySearch, args)
	assert.Equal(t, "fts", res["mode"])
	assert.Equal(t, "embedding provider failed: embed 0..1 of 1 with m: embeddings API: timeout", res["fallback_reason"])
	state, _ := e.must(toolMemoryHealth, health)["embeddings"].(map[string]any)
	assert.Equal(t, map[string]any{"configured": true, "breaker": "open", "failures": float64(1),
		"since": state["since"], "last_error": "embed 0..1 of 1 with m: embeddings API: timeout"}, state)
	assert.NotEmpty(t, state["since"])

	// Inside the pause the search asks nothing and answers the breaker's reason at once.
	calls := srv.calls.Load()
	began := time.Now()
	res = e.must(toolMemorySearch, args)
	assert.Less(t, time.Since(began), 100*time.Millisecond, "no wait: the provider is not asked")
	assert.Equal(t, "fts", res["mode"])
	assert.Contains(t, res["fallback_reason"], "embedding provider not asked: it failed")
	assert.Contains(t, res["fallback_reason"], "; asked again in ", "the reason says when the provider is asked again")
	assert.Equal(t, calls, srv.calls.Load(), "the server is asked nothing")
	// A write's near takes the same road.
	block := e.must(toolMemoryStore, `{"bundle":"kb","path":"c","content":"---\ntype: Note\ntitle: canary three\n---\ncanary three\n"}`)
	near, _ := block["near"].(map[string]any)
	require.NotNil(t, near, "a create answers its near")
	assert.Equal(t, "fts", near["mode"])
	assert.Contains(t, near["fallback_reason"], "embedding provider not asked: it failed")
}

// Without a provider the object says so and nothing else.
func TestHealthNamesNoProvider(t *testing.T) {
	f := newFixtureWithoutProvider(t)
	e := f.endpoint(t, f.plain[tokenReader])
	assert.Equal(t, map[string]any{"configured": false}, e.must(toolMemoryHealth, "{}")["embeddings"])
}
