package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// providerCounts is what a fake embeddings provider was asked: the batches, and the texts in them.
type providerCounts struct {
	mu      sync.Mutex
	batches int
	texts   int
}

// countingProvider answers /embeddings as an OpenAI-compatible provider does — one vector per input — and
// counts the batches and the texts it was asked for.
func countingProvider(t *testing.T) (*httptest.Server, *providerCounts) {
	t.Helper()
	counts := &providerCounts{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req) //nolint:errchkjson // a test double answers whatever it is asked
		counts.mu.Lock()
		counts.batches++
		counts.texts += len(req.Input)
		counts.mu.Unlock()
		vec := make([]float64, store.VectorDim)
		for i := range vec {
			vec[i] = 0.01
		}
		data := make([]map[string]any, 0, len(req.Input))
		for i := range req.Input {
			data = append(data, map[string]any{keyEmbedding: vec, keyIndex: i})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{keyData: data}) //nolint:errchkjson // a map of numbers
	}))
	t.Cleanup(srv.Close)
	return srv, counts
}

// embeddingsOf decodes the `embeddings` object of an import's document.
func embeddingsOf(t *testing.T, got map[string]any) map[string]any {
	t.Helper()
	emb, ok := got["embeddings"].(map[string]any)
	require.True(t, ok, "the document carries the object: %v", got)
	return emb
}

// The import's document names where the chunks' text went — the endpoint's scheme and host, the model, and
// the counts: what the provider was asked, counted once, and what still waits.
func TestImportDocumentNamesTheEmbeddingsEndpoint(t *testing.T) {
	clearSettings(t)
	scratch(t)
	smoke := smokeBundle(t) // before the first runArgs: each call changes the working directory
	endpoint, counts := countingProvider(t)
	u, err := url.Parse(endpoint.URL)
	require.NoError(t, err)
	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", endpoint.URL+"/v1")
	t.Setenv(envEmbeddingsModel, "bge-m3")
	t.Setenv("CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", "")

	code, out := runArgs(t, cmdImport, flagDir, smoke, flagSlug, slugSmoke)
	require.Equal(t, exitOK, code, out.stderr)
	got := oneJSONDocument(t, out)
	emb := embeddingsOf(t, got)
	counts.mu.Lock()
	texts, batches := counts.texts, counts.batches
	counts.mu.Unlock()
	require.Positive(t, batches, "the provider was asked")
	assert.Equal(t, "http://"+u.Host, emb["endpoint"], "the scheme and the host, and nothing else of the address")
	assert.Equal(t, "bge-m3", emb["model"])
	assert.EqualValues(t, texts, emb["sent"], "every text the provider was asked for is counted, once")
	assert.EqualValues(t, got["embedded"], emb["sent"], "and it is the indexing pass's own count: nothing is counted twice")
	assert.Equal(t, float64(0), emb["failed"])
	assert.Equal(t, float64(0), emb["pending"], "what the import reported as pending is embedded by now")
	assert.NotContains(t, out.stderr, "was sent to", "a provider on the loopback takes the chunks: no line names it")

	// The step left out: the endpoint is named all the same, and nothing was sent — the zero is written.
	code, out = runArgs(t, cmdImport, flagDir, smoke, flagSlug, slugSmoke, "--index=false")
	require.Equal(t, exitOK, code, out.stderr)
	emb = embeddingsOf(t, oneJSONDocument(t, out))
	assert.Equal(t, "http://"+u.Host, emb["endpoint"])
	assert.Equal(t, float64(0), emb["sent"])
	assert.Equal(t, float64(0), emb["failed"])
	assert.Contains(t, emb, "pending")
}

// With no endpoint the object says so: nothing is counted and nothing left this host; the line on stderr
// says that the chunks wait and that `capsa stats` counts them.
func TestImportDocumentSaysNoEndpointIsSet(t *testing.T) {
	clearSettings(t)
	scratch(t)
	smoke := smokeBundle(t)

	code, out := runArgs(t, cmdImport, flagDir, smoke, flagSlug, slugSmoke)
	require.Equal(t, exitOK, code, out.stderr)
	got := oneJSONDocument(t, out)
	assert.Equal(t, map[string]any{"endpoint": nil, "note": "none set - search is by words alone; nothing left this host"},
		embeddingsOf(t, got))
	pending, ok := got["pending_chunks"].(float64)
	require.True(t, ok)
	assert.Positive(t, pending, "nothing was embedded: every chunk waits")
	assert.Contains(t, out.stderr, fmt.Sprintf("no embeddings endpoint configured (CAPSA_EMBEDDINGS_BASE_URL): %d chunks wait for a vector "+
		"and `capsa stats` counts them (pending_chunks); nothing left this host", int(pending)))
	assert.NotContains(t, out.stdout, "no embeddings endpoint", "a diagnostic never shares stdout with the answer")
	assert.Equal(t, 1, strings.Count(out.stderr, "no embeddings endpoint"), "one line says it")
}

// An address with a userinfo is shown with ***: the username may be the key. Nothing of it reaches the
// document or stderr.
func TestImportShowsAUserinfoAsStars(t *testing.T) {
	clearSettings(t)
	scratch(t)
	smoke := smokeBundle(t)
	endpoint, _ := countingProvider(t)
	u, err := url.Parse(endpoint.URL)
	require.NoError(t, err)
	hidden := "not-" + "shown"
	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", "http://u:"+hidden+"@"+u.Host+"/v1")
	t.Setenv(envEmbeddingsModel, "bge-m3")
	t.Setenv("CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", "")

	code, out := runArgs(t, cmdImport, flagDir, smoke, flagSlug, slugSmoke)
	require.Equal(t, exitOK, code, out.stderr)
	emb := embeddingsOf(t, oneJSONDocument(t, out))
	assert.Equal(t, "http://***@"+u.Host, emb["endpoint"])
	assert.NotContains(t, out.stdout, hidden)
	assert.NotContains(t, out.stderr, hidden)
}

// ShowEndpoint names the scheme and the host, the userinfo as ***, and nothing of what is not an http(s)
// URL with a host.
func TestShowEndpoint(t *testing.T) {
	tests := []struct {
		address string
		shown   string
		ok      bool
	}{
		{"https://api.example.com/v1", "https://api.example.com", true},
		{"http://127.0.0.1:11434/v1", "http://127.0.0.1:11434", true},
		{"https://u:p@api.example.com/v1?key=a-key-in-the-query", "https://***@api.example.com", true},
		{"https://u@api.example.com/v1", "https://***@api.example.com", true},
		{"ftp://api.example.com/v1", "", false},
		{"api.example.com:443/v1", "", false},
		{"", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.address, func(t *testing.T) {
			shown, ok := service.ShowEndpoint(tt.address)
			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.shown, shown)
		})
	}
}

// The line of an import's end names a provider away from this one by its host and counts the chunks — the
// pass's, never a claim that the whole bundle reached it; the userinfo never reaches the line. A local
// address gets no line. The fallback is named when it was asked in the run and is away too — answered or not: a
// text handed to it left this host whatever came back: beside the first address, or alone where that one is local.
func TestNoteEmbeddingsNamesAHostAwayFromThisOne(t *testing.T) {
	shown, ok := service.ShowEndpoint("https://u:p@api.example.com/v1")
	require.True(t, ok)
	sent, failed, pending := 5, 1, 2
	away := service.EmbeddingsReport{Endpoint: &shown, Model: "m", Sent: &sent, Failed: &failed, Pending: &pending}
	const first, mirror = "https://u:p@api.example.com/v1", "https://u:p@mirror.example.com/v1"
	var b bytes.Buffer
	noteEmbeddings(&b, away, first, "", false, pending)
	assert.Equal(t, "the text of 5 chunks was sent to api.example.com (CAPSA_EMBEDDINGS_BASE_URL)\n", b.String())

	// The fallback is asked for a batch the first address did not answer in a way that can change: named from
	// the ask — a batch it refused as much as one it answered.
	b.Reset()
	noteEmbeddings(&b, away, first, mirror, true, pending)
	assert.Equal(t, "the text of 5 chunks was sent to api.example.com (CAPSA_EMBEDDINGS_BASE_URL), "+
		"some of them to its fallback mirror.example.com (CAPSA_EMBEDDINGS_FALLBACK_URL) where api.example.com did not answer\n",
		b.String())
	b.Reset()
	noteEmbeddings(&b, away, first, mirror, false, pending)
	assert.Equal(t, "the text of 5 chunks was sent to api.example.com (CAPSA_EMBEDDINGS_BASE_URL)\n", b.String(),
		"a fallback never asked is not named: no text reached it")
	b.Reset()
	noteEmbeddings(&b, away, "http://127.0.0.1:11434/v1", mirror, true, pending)
	assert.Equal(t, "the text of some of 5 chunks was sent to the fallback mirror.example.com "+
		"(CAPSA_EMBEDDINGS_FALLBACK_URL): 127.0.0.1:11434 did not answer\n", b.String(),
		"a local first address, and a fallback away from this one that was asked — it refused as well as answered")
	b.Reset()
	noteEmbeddings(&b, away, "http://127.0.0.1:11434/v1", mirror, false, pending)
	assert.Empty(t, b.String(), "a local first address and a fallback that was never asked: nothing left this host")
	b.Reset()
	noteEmbeddings(&b, away, "http://127.0.0.1:11434/v1", "http://ollama:11434/v1", true, pending)
	assert.Empty(t, b.String(), "both local: nothing left this host, whichever answered")

	// A loopback or a private address, and a single-label service name: the doctor's rule of a local connection.
	for _, raw := range []string{"http://127.0.0.1:11434/v1", "http://[::1]:11434/v1", "http://10.0.0.5:11434/v1",
		"http://192.168.1.2:8080/v1", "http://ollama:11434/v1", "http://localhost:11434/v1"} {
		b.Reset()
		noteEmbeddings(&b, away, raw, "", false, pending)
		assert.Empty(t, b.String(), raw)
	}

	// Nothing sent: no line, wherever the provider is, and whatever answered.
	zero := 0
	b.Reset()
	noteEmbeddings(&b, service.EmbeddingsReport{Endpoint: &shown, Sent: &zero}, first, mirror, true, pending)
	assert.Empty(t, b.String())

	// No endpoint: the chunks wait, `capsa stats` counts them. An import that went to a server says nothing.
	b.Reset()
	noteEmbeddings(&b, service.EmbeddingsReport{Note: service.EmbeddingsNone}, "", "", false, 7)
	assert.Equal(t, "no embeddings endpoint configured (CAPSA_EMBEDDINGS_BASE_URL): 7 chunks wait for a vector "+
		"and `capsa stats` counts them (pending_chunks); nothing left this host\n", b.String())
	b.Reset()
	noteEmbeddings(&b, service.EmbeddingsReport{Note: embeddingsServerNote}, "", "", false, 7)
	assert.Empty(t, b.String())
}

// A server's start says, in one line at INFO, where the chunks' text goes: the endpoint's scheme and host
// and the model's name — the userinfo never — or that none is set. Where a fallback is set, its scheme and
// host stand on the same line: the worker may send a batch there.
func TestServeLogsTheEmbeddingsEndpoint(t *testing.T) {
	var b bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&b, nil))
	logEmbeddings(t.Context(), logger, &capsa.Config{EmbeddingsBaseURL: "https://u:p@api.example.com/v1", EmbeddingsModel: "bge-m3"})
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	require.Len(t, lines, 1, "one line: %s", b.String())
	assert.Contains(t, lines[0], "level=INFO")
	assert.Contains(t, lines[0], "capsa: embeddings endpoint")
	assert.Contains(t, lines[0], "endpoint=https://***@api.example.com")
	assert.Contains(t, lines[0], "model=bge-m3")
	assert.NotContains(t, lines[0], ":p@")
	assert.NotContains(t, lines[0], "fallback", "no fallback is set: the first address alone")

	// Both are set: both hosts on the one line, the fallback's userinfo never.
	b.Reset()
	logEmbeddings(t.Context(), logger, &capsa.Config{EmbeddingsBaseURL: "https://u:p@api.example.com/v1", EmbeddingsModel: "bge-m3",
		EmbeddingsFallbackURL: "https://u:q@mirror.example.com/v1"})
	lines = strings.Split(strings.TrimSpace(b.String()), "\n")
	require.Len(t, lines, 1, "one line: %s", b.String())
	assert.Contains(t, lines[0], "capsa: embeddings endpoint")
	assert.Contains(t, lines[0], "endpoint=https://***@api.example.com")
	assert.Contains(t, lines[0], "fallback=https://***@mirror.example.com")
	assert.Contains(t, lines[0], "fallback_setting=CAPSA_EMBEDDINGS_FALLBACK_URL")
	assert.NotContains(t, lines[0], ":q@")
	assert.NotContains(t, lines[0], ":p@")

	// A fallback that is not an http(s) URL with a host is not echoed.
	b.Reset()
	logEmbeddings(t.Context(), logger, &capsa.Config{EmbeddingsBaseURL: "https://api.example.com/v1", EmbeddingsFallbackURL: "mirror.example.com:443/v1"})
	lines = strings.Split(strings.TrimSpace(b.String()), "\n")
	require.Len(t, lines, 1, "one line: %s", b.String())
	assert.NotContains(t, lines[0], "fallback", "the line stands, without the second host")

	b.Reset()
	logEmbeddings(t.Context(), logger, &capsa.Config{})
	lines = strings.Split(strings.TrimSpace(b.String()), "\n")
	require.Len(t, lines, 1, "one line: %s", b.String())
	assert.Contains(t, lines[0], "level=INFO")
	assert.Contains(t, lines[0], "capsa: no embeddings endpoint is set")
}
