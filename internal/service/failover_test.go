package service

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/store"
)

// answering is an embeddings server that answers every text with a vector
// along axis i (i = the text's place), or fails with a status.
type answering struct {
	*httptest.Server
	status int
}

func newAnswering(t *testing.T, status int) *answering {
	t.Helper()
	a := &answering{status: status}
	a.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		if a.status != 0 {
			w.WriteHeader(a.status)
			return
		}
		data := make([]map[string]any, 0, len(req.Input))
		for i := range req.Input {
			v := make([]float32, store.VectorDim)
			v[i] = 1
			data = append(data, map[string]any{fixtureIndex: i, "embedding": v})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(a.Close)
	return a
}

// A fallback that refuses the batch was asked all the same: the texts left for the second address, and the
// import's line names it from that — while answered stays false and the debug line is unwritten.
func TestServiceToldWhenTheFallbackIsAskedAndRefuses(t *testing.T) {
	f := newServiceFixture(t)
	down := newAnswering(t, 0)
	base := down.URL
	down.Close() // a connection error: the fallback is asked
	mirror := newAnswering(t, http.StatusInternalServerError)
	primary, err := embed.NewOpenAI(&embed.OpenAIConfig{BaseURL: base, Model: "m", Dim: store.VectorDim, Attempts: 1})
	require.NoError(t, err)
	second, err := embed.NewOpenAI(&embed.OpenAIConfig{BaseURL: mirror.URL, Model: "m", Dim: store.VectorDim, Attempts: 1})
	require.NoError(t, err)
	fo := embed.NewFailover(primary, second, "mirror.example")
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	svc := New(f.repo, embed.NewCached(fo, 8), logger, Config{})
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	assert.False(t, svc.FallbackAsked(), "until the fallback is asked, no text left for it")
	_, _, err = svc.PutConcept(t.Context(), writer, f.slug, "notes/a", "---\ntype: Note\n---\nthe harbour keeps its beacon\n")
	require.NoError(t, err, "the write stands: its chunk waits for a vector")
	assert.True(t, svc.FallbackAsked(), "the import's line names the second address from this")
	assert.False(t, svc.FallbackAnswered(), "a refused batch is asked and not answered")
	assert.NotContains(t, logs.String(), "fallback endpoint")
}

// The service is told when the fallback endpoint answered — by host, an identifier, at debug —
// and the line carries nothing of the query. The fallback sits under the query cache, as built.
func TestServiceLogsTheFallbackHostAtDebug(t *testing.T) {
	f := newServiceFixture(t)
	down := newAnswering(t, 0)
	base := down.URL
	down.Close() // a connection error: the fallback is asked
	mirror := newAnswering(t, 0)
	// One attempt at the primary here: the point is the log line, not the
	// retries' backoff (the embed package's own tests cover the order).
	primary, err := embed.NewOpenAI(&embed.OpenAIConfig{BaseURL: base, Model: "m", Dim: store.VectorDim, Attempts: 1})
	require.NoError(t, err)
	second, err := embed.NewOpenAI(&embed.OpenAIConfig{BaseURL: mirror.URL, Model: "m", Dim: store.VectorDim, Attempts: 1})
	require.NoError(t, err)
	fo := embed.NewFailover(primary, second, "mirror.example")
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	svc := New(f.repo, embed.NewCached(fo, 8), logger, Config{})
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	assert.False(t, svc.FallbackAsked(), "until the fallback is asked, no text left for it")
	assert.False(t, svc.FallbackAnswered(), "until the fallback answers, it did not answer")
	_, _, err = svc.PutConcept(t.Context(), writer, f.slug, "notes/a", "---\ntype: Note\n---\nthe harbour keeps its beacon\n")
	require.NoError(t, err, "the write's documents were embedded by the fallback")
	assert.True(t, svc.FallbackAsked(), "the import's line names the second address from this")
	assert.True(t, svc.FallbackAnswered(), "and it answered")

	res, err := svc.Search(t.Context(), writer, &Query{Text: "harbor beacon", Bundle: f.slug, Mode: ModeVector})
	require.NoError(t, err)
	assert.Equal(t, "vector", res.Mode)
	assert.Contains(t, logs.String(), "embeddings answered by the fallback endpoint")
	assert.Contains(t, logs.String(), "host=mirror.example")
	assert.NotContains(t, logs.String(), "harbor beacon", "never a text")
	assert.NotContains(t, logs.String(), "keeps its beacon")
	// The same search again is a cache hit: the fallback is not asked, and
	// not announced.
	logs.Reset()
	_, err = svc.Search(t.Context(), writer, &Query{Text: "harbor beacon", Bundle: f.slug})
	require.NoError(t, err)
	assert.NotContains(t, logs.String(), "fallback endpoint")
	// At info level the line is not written at all.
	var quiet bytes.Buffer
	svc = New(f.repo, embed.NewCached(embed.NewFailover(primary, second, "mirror.example"), 8),
		slog.New(slog.NewTextHandler(&quiet, &slog.HandlerOptions{Level: slog.LevelInfo})), Config{})
	_, err = svc.Search(t.Context(), writer, &Query{Text: "another question", Bundle: f.slug})
	require.NoError(t, err)
	assert.NotContains(t, quiet.String(), "fallback endpoint")
}
