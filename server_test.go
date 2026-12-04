package capsa

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// logging builds a server logger over a buffer, with the handler the binary
// uses, so a test can read what the server said.
func logging() (*slog.Logger, *bytes.Buffer) {
	var logs bytes.Buffer
	return slog.New(slog.NewTextHandler(&logs, nil)), &logs
}

func TestServerWiresEverything(t *testing.T) {
	pool := testdb.New(t)
	repo := store.New(pool)
	fake := embed.NewFake(1024)
	srv := NewServer(&Config{DatabaseURL: "postgres://u:p@db:5432/capsa", IndexInterval: 50 * time.Millisecond, EmbeddingsModel: "fake"}, fake)
	require.NoError(t, srv.Start(context.Background(), pool, quietLogger()))
	assert.True(t, srv.svc.HasEmbeddings())
	assert.Same(t, srv.svc, srv.Service(), "the CLI subcommands work through the service")

	// Routes: health open, the admin API behind the admin scope, MCP at /mcp.
	get := func(method, path, token string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, http.NoBody)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}
	assert.Equal(t, http.StatusUnauthorized, get(http.MethodPost, "/mcp", "").Code, "the MCP endpoint needs a bearer token")
	assert.Equal(t, http.StatusUnauthorized, get(http.MethodGet, "/api/admin/bundles", "").Code)
	assert.Equal(t, http.StatusOK, get(http.MethodGet, "/healthz", "").Code)
	assert.Equal(t, http.StatusOK, get(http.MethodGet, "/readyz", "").Code)
	adminPage := get(http.MethodGet, "/admin/", "")
	assert.Equal(t, http.StatusOK, adminPage.Code, "the admin page is served")
	assert.Equal(t, http.StatusMovedPermanently, get(http.MethodGet, "/admin", "").Code)
	reader, _, err := srv.svc.CreateToken(context.Background(), "test", "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, get(http.MethodGet, "/api/admin/bundles", reader).Code, "a read token does not open the admin API")
	assert.NotContains(t, []int{http.StatusUnauthorized, http.StatusForbidden}, get(http.MethodPost, "/mcp", reader).Code, "a read token reaches the MCP endpoint")

	// The worker embeds what a write left pending: simulate with a direct import
	// of a bundle while the provider is down, then let the worker run.
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "a.md"), []byte("---\ntype: x\n---\nalpha beta gamma\n"), 0o644))
	fake.Err = context.DeadlineExceeded // any error: the import stores chunks, indexing fails
	_, err = srv.svc.ImportBundle(context.Background(), "test", root, "kb", false, false)
	require.NoError(t, err)
	fake.Err = nil
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = srv.RunWorker(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		n, err := repo.CountPendingChunks(context.Background(), "", "")
		require.NoError(t, err)
		if n == 0 || time.Now().After(deadline) {
			assert.Equal(t, 0, n, "the worker embedded the pending chunk")
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done

	// A bad configuration is reported at startup, not at the first request —
	// with an injected provider too: Validate always runs, and a fake provider
	// needs no embeddings URL, only the database the server is wired over.
	bad := NewServer(&Config{DatabaseURL: "postgres://u:p@db:5432/capsa", EmbeddingsDim: 7}, embed.NewFake(1024))
	err = bad.Start(context.Background(), pool, quietLogger())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "1024")
	mismatch := NewServer(&Config{DatabaseURL: "postgres://u:p@db:5432/capsa", EmbeddingsModel: "fake"}, embed.NewFake(8))
	err = mismatch.Start(context.Background(), pool, quietLogger())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "dimensions")
}

func TestServerWithoutProvider(t *testing.T) {
	pool := testdb.New(t)
	srv := NewServer(&Config{DatabaseURL: "postgres://u:p@db:5432/capsa"}, nil)
	logger, logs := logging()
	require.NoError(t, srv.Start(context.Background(), pool, logger))
	assert.False(t, srv.svc.HasEmbeddings())
	assert.Contains(t, logs.String(), "CAPSA_EMBEDDINGS_BASE_URL is empty", "said once, at startup")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/admin/bundles", http.NoBody))
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.NoError(t, srv.RunWorker(ctx), "nothing to index for: the worker returns at once")
}

// What Start refuses, before the first request: a provider or a reranker
// that cannot be built, a key that is not one, a database that stopped
// answering.
func TestServerStartRefusals(t *testing.T) {
	pool := testdb.New(t)
	tests := []struct {
		name string
		srv  *Server
		want string
	}{
		{"a provider that cannot be built", NewServer(&Config{DatabaseURL: "postgres://u:p@db/capsa", EmbeddingsBaseURL: "http://x/v1"}, nil), "embeddings provider:"},
		{"a reranker that cannot be built", NewServer(&Config{DatabaseURL: "postgres://u:p@db:5432/capsa", RerankBaseURL: "https://x/v1", RerankAPI: "nope"}, embed.NewFake(1024)), "unknown rerank API"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.srv.Start(t.Context(), pool, quietLogger())
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
			assert.Nil(t, tt.srv.Handler(), "nothing is served by a server that did not start")
		})
	}

	closed := testdb.New(t)
	closed.Close() // the test's own cleanup closes it again, which is a no-op
	err := NewServer(&Config{DatabaseURL: "postgres://u:p@db/capsa"}, nil).Start(t.Context(), closed, nil)
	require.Error(t, err, "a nil logger is the default one")
	assert.Contains(t, err.Error(), "capsa: configuration:", "the first question the server asks the database is the word search's extension")
	assert.Contains(t, err.Error(), "closed pool")

	fresh := NewServer(&Config{}, nil)
	assert.Nil(t, fresh.Handler(), "no routes before Start")
	assert.Nil(t, fresh.Service())
}

// A reranker that is configured is said at startup with its name and how
// many candidates it sees.
func TestServerWithReranker(t *testing.T) {
	pool := testdb.New(t)
	cfg := &Config{DatabaseURL: "postgres://u:p@db:5432/capsa", RerankBaseURL: "http://127.0.0.1:8080", RerankCandidates: 7}
	srv := NewServer(cfg, embed.NewFake(1024))
	logger, logs := logging()
	require.NoError(t, srv.Start(t.Context(), pool, logger))
	assert.Contains(t, logs.String(), "capsa: reranker on")
	assert.Contains(t, logs.String(), "reranker=rerank:127.0.0.1")
	assert.Contains(t, logs.String(), "candidates=7")
}

// The startup check refuses a sealed value — what a capsa 0.1.0 database
// holds — with the count and the way out, and the server starts again once
// the values are opened: a plaintext database is the only one it serves, and
// it serves it without a word about content. No key is configured anywhere
// in the server, so none can reach a log line.
func TestServerRefusesASealedDatabase(t *testing.T) {
	pool := testdb.New(t)
	plain := store.New(pool)
	b, err := plain.UpsertBundle(t.Context(), "kb", "KB", "", "0.3", nil)
	require.NoError(t, err)
	res, err := plain.UpsertConcept(t.Context(), &store.Concept{BundleID: b.ID, Path: "a", Type: "Note", Title: "a", Status: "stable",
		TrustTier: "unverified", Frontmatter: []byte(`{"type":"Note"}`), Body: "текст", Content: "---\ntype: Note\n---\nтекст\n", ContentHash: "h"}, "test")
	require.NoError(t, err)
	logger, logs := logging()
	srv := NewServer(&Config{DatabaseURL: "postgres://u:p@db:5432/capsa"}, embed.NewFake(1024))
	require.NoError(t, srv.Start(t.Context(), pool, logger))
	assert.NotContains(t, logs.String(), "content", "a plaintext database starts without a word about content")

	// What 0.1.0 left: a value in the sealed form. The check counts by the
	// prefix — what the value opens to is `capsa decrypt`'s, not the
	// server's — so one prefix-bearing value is the whole database's state.
	var content string
	require.NoError(t, pool.QueryRow(t.Context(), `SELECT content FROM memory_concepts WHERE id = $1`, res.ID).Scan(&content))
	_, err = pool.Exec(t.Context(), `UPDATE memory_concepts SET content = 'enc1:3ffd7a39:AAAA' WHERE id = $1`, res.ID)
	require.NoError(t, err)

	logs.Reset()
	refusing := NewServer(&Config{DatabaseURL: "postgres://u:p@db:5432/capsa"}, embed.NewFake(1024))
	err = refusing.Start(t.Context(), pool, quietLogger())
	require.Error(t, err, "the server refuses to start")
	assert.Contains(t, err.Error(), "capsa: content check at startup:")
	assert.Contains(t, err.Error(), store.SealedContentDetail(1))
	assert.Contains(t, err.Error(), store.SealedContentFix)
	assert.Contains(t, err.Error(), "`capsa decrypt --yes`", "the way out is named")
	assert.Contains(t, err.Error(), "CAPSA_CONTENT_KEY", "and the key it takes")
	assert.NotContains(t, err.Error(), "текст", "no content in the message")
	assert.NotContains(t, logs.String(), "sealed", "the refusal is the error's to make, not a log line's")
	assert.Nil(t, refusing.Handler(), "no routes of a server that did not start")
	assert.Nil(t, refusing.Service())

	// Opened — by `capsa decrypt`, which the command's own tests run — the
	// server starts again.
	_, err = pool.Exec(t.Context(), `UPDATE memory_concepts SET content = $2 WHERE id = $1`, res.ID, content)
	require.NoError(t, err)
	logs.Reset()
	srv = NewServer(&Config{DatabaseURL: "postgres://u:p@db:5432/capsa"}, embed.NewFake(1024))
	require.NoError(t, srv.Start(t.Context(), pool, logger))
	assert.NotContains(t, logs.String(), "content")
	assert.NotContains(t, logs.String(), "key=", "no key is configured, so none is logged")
}

// One pass of the worker: nothing pending is nothing to do; a provider that
// is down is logged and left for the next pass; the chunks are embedded
// once it answers.
func TestIndexOnce(t *testing.T) {
	pool := testdb.New(t)
	fake := embed.NewFake(1024)
	srv := NewServer(&Config{DatabaseURL: "postgres://u:p@db:5432/capsa"}, fake)
	logger, logs := logging()
	require.NoError(t, srv.Start(t.Context(), pool, logger))
	pending := func() int {
		n, err := store.New(pool).CountPendingChunks(t.Context(), "", "")
		require.NoError(t, err)
		return n
	}

	srv.indexOnce(t.Context())
	assert.Empty(t, logs.String(), "nothing pending: nothing said")

	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "a.md"), []byte("---\ntype: x\n---\nalpha beta gamma\n"), 0o644))
	fake.Err = errors.New("provider down")
	_, err := srv.svc.ImportBundle(t.Context(), "test", root, "kb", false, false)
	require.NoError(t, err)
	require.Positive(t, pending())

	srv.indexOnce(t.Context())
	assert.Contains(t, logs.String(), "capsa: indexing pending chunks")
	assert.Contains(t, logs.String(), "provider down")
	assert.Positive(t, pending(), "nothing was embedded")

	logs.Reset()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	srv.indexOnce(ctx)
	assert.NotContains(t, logs.String(), "indexing pending chunks", "a cancelled pass is not a failure to warn about")

	fake.Err = nil
	srv.indexOnce(t.Context())
	assert.Zero(t, pending())
	assert.Contains(t, logs.String(), "capsa: embedded pending chunks", "count=1")

	// A chunk the provider cannot take does not hold the others back: the
	// pass embeds the rest, leaves it pending, and names its concept.
	logs.Reset()
	picky := &picky{Fake: embed.NewFake(1024)}
	srv = NewServer(&Config{DatabaseURL: "postgres://u:p@db:5432/capsa"}, picky)
	require.NoError(t, srv.Start(t.Context(), pool, logger))
	root = t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "a.md"), []byte("---\ntype: x\n---\nalpha beta\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "b.md"), []byte("---\ntype: y\n---\n"+pickyChunk+" is a chunk the model cannot take.\n"), 0o644))
	_, err = srv.svc.ImportBundle(t.Context(), "test", root, "picky", false, false)
	require.NoError(t, err)
	srv.indexOnce(t.Context())
	assert.Equal(t, 1, pending(), "the chunk the provider refuses alone still waits")
	assert.Contains(t, logs.String(), "capsa: embedded pending chunks", "count=1")
	assert.Contains(t, logs.String(), "capsa: chunks the provider did not embed stay pending")
	assert.Contains(t, logs.String(), "failed=1")
	assert.Contains(t, logs.String(), "paths=[b]")
	assert.NotContains(t, logs.String(), pickyChunk, "not a byte of the chunk in the log")

	// The steady state: the chunk is the whole batch, tried once and refused
	// once; nothing was stored, so the pass gives up on the provider for this
	// pass — and still names the chunk and the provider's reason.
	logs.Reset()
	srv.indexOnce(t.Context())
	assert.Equal(t, 1, pending())
	assert.Contains(t, logs.String(), "capsa: indexing pending chunks")
	assert.Contains(t, logs.String(), "failed=1")
	assert.Contains(t, logs.String(), "paths=[b]")
	assert.Contains(t, logs.String(), "provider refused the text")
	assert.NotContains(t, logs.String(), pickyChunk)
}

// pickyChunk marks a chunk the picky provider cannot take.
const pickyChunk = "PICKY-CHUNK-5e1"

// picky is a provider that refuses every text carrying the marker and
// answers the others, at once: a model that cannot take one chunk. Its
// error carries no word of the text.
type picky struct {
	*embed.Fake
}

func (p *picky) Embed(ctx context.Context, texts []string, kind embed.Kind) ([][]float32, error) {
	for _, text := range texts {
		if strings.Contains(text, pickyChunk) {
			return nil, errors.New("provider refused the text")
		}
	}
	return p.Fake.Embed(ctx, texts, kind)
}
