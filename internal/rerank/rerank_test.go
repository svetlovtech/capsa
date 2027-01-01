package rerank

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	urlVoyage = "https://api.voyageai.com/v1"
	urlCohere = "https://api.cohere.com/v2"
)

// server answers one rerank request and records what it got.
type recorded struct {
	auth   string
	apiKey string
	body   map[string]any
	status int
	reply  string
}

func (r *recorded) handler(t *testing.T) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		t.Helper()
		assert.Equal(t, "/v1/rerank", req.URL.Path, "the rerank route under the base")
		assert.Equal(t, "application/json", req.Header.Get("Content-Type"))
		r.auth = req.Header.Get("Authorization")
		r.apiKey = req.Header.Get("x-api-key")
		raw, _ := io.ReadAll(req.Body)
		if err := json.Unmarshal(raw, &r.body); err != nil {
			t.Errorf("decode the recorded request body: %v", err)
			return
		}
		status := r.status
		if status == 0 {
			status = http.StatusOK
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(r.reply))
	})
}

func TestNewAndAPIForHost(t *testing.T) {
	none, err := New(nil)
	require.NoError(t, err)
	assert.Nil(t, none, "no endpoint: no reranker")

	// A refused address is quoted by its scheme and its host: the user information under *** — a key may sit in it,
	// as the password or as the user name — and never a path or a query, where a key travels too.
	for _, tt := range []struct{ address, shown string }{
		{"ftp://operator:" + marker + "@example.invalid/v1", "ftp://***@example.invalid"},
		{"ftp://" + marker + "@example.invalid/v1", "ftp://***@example.invalid"},
		{"ftp://example.invalid/v1?key=" + marker, "ftp://example.invalid"},
	} {
		_, err = New(&Config{BaseURL: tt.address})
		require.Error(t, err)
		assert.Contains(t, err.Error(), `got "`+tt.shown+`"`)
		assert.NotContains(t, err.Error(), marker)
		assert.NotContains(t, err.Error(), "/v1", "the path is not quoted")
	}

	_, err = New(&Config{BaseURL: "tei:8080"})
	require.Error(t, err, "not an http(s) URL")
	assert.Contains(t, err.Error(), "http(s) URL")
	_, err = New(&Config{BaseURL: "https:///v1"})
	require.Error(t, err, "no host in the URL")
	none, err = New(&Config{BaseURL: "   "})
	require.NoError(t, err)
	assert.Nil(t, none, "a blank endpoint is no endpoint")
	_, err = New(&Config{BaseURL: "https://x.example/v1", API: "weird"})
	require.Error(t, err)
	_, err = New(&Config{BaseURL: urlVoyage, Model: ""})
	require.Error(t, err, "voyage names its model")

	cases := map[string]API{
		"https://openrouter.ai/api/v1": aPIGeneric,
		"https://api.jina.ai/v1":       aPIGeneric,
		"http://127.0.0.1:8080/v1":     aPIGeneric,
		urlVoyage:                      APIVoyage,
		urlCohere:                      APICohere,
	}
	for base, want := range cases {
		assert.Equal(t, want, APIForHost(base), base)
		p, err := New(&Config{BaseURL: base, Model: "m"})
		require.NoError(t, err, base)
		assert.Equal(t, "rerank:m", p.Name())
	}
	assert.Equal(t, APICohere, APIForHost("https://API.Cohere.AI/v2"), "any case, either domain")
	assert.Equal(t, aPIGeneric, APIForHost("https://voyageai.com.evil.example/v1"), "a suffix is a host suffix, not a string one: evil.example")
	assert.Equal(t, aPIGeneric, APIForHost("tei:8080"), "no host to tell")
}

// A provider is recognised by its domain only: the host itself or a subdomain of it. A look-alike that merely ends
// with the name is another host, answered in the generic shape, so its requests never carry the x-api-key a Voyage
// look-alike would collect. The port is not part of the host.
func TestAPIForHostMatchesOnADomainBoundary(t *testing.T) {
	cases := map[string]API{
		// the providers' own domains, in any case, with or without a port
		"https://voyageai.com/v1":                 APIVoyage,
		urlVoyage:                                 APIVoyage,
		"https://API.VOYAGEAI.COM:443/v1":         APIVoyage,
		"http://voyageai.com:8080/v1":             APIVoyage,
		urlCohere:                                 APICohere,
		"https://cohere.ai/v1":                    APICohere,
		"https://Cohere.com:8443":                 APICohere,
		"https://dashboard.api.cohere.com/rerank": APICohere,
		// look-alikes: the name is the end of the string, not of the domain
		"https://notvoyageai.com/v1":           aPIGeneric,
		"https://api.notvoyageai.com/v1":       aPIGeneric,
		"https://voyageai.com.evil.example/v1": aPIGeneric,
		"https://evil-voyageai.com/v1":         aPIGeneric,
		"https://fakevoyageai.com:443/v1":      aPIGeneric,
		"https://notcohere.com/v2":             aPIGeneric, // "not" + cohere.com
		"https://cohere.com.evil.example/v2":   aPIGeneric,
		"https://xcohere.ai":                   aPIGeneric,
		// nobody in particular
		"https://127.0.0.1:8080/v1":    aPIGeneric,
		"https://tei.internal:8080/v1": aPIGeneric,
	}
	for base, want := range cases {
		assert.Equal(t, want, APIForHost(base), base)
	}
	// The consequence: a look-alike is built as a generic endpoint, which serves without a model; the real Voyage host names its model.
	lookAlike, err := New(&Config{BaseURL: "https://notvoyageai.com/v1"})
	require.NoError(t, err)
	assert.Equal(t, "rerank:notvoyageai.com", lookAlike.Name(), "generic: the host is the name")
	_, err = New(&Config{BaseURL: urlVoyage})
	require.Error(t, err, "voyage names its model")
}

func TestRequestShapesAndResponseParses(t *testing.T) {
	cases := []struct {
		name   string
		cfg    Config
		reply  string
		want   []Score
		auth   string
		apiKey string
		check  func(t *testing.T, body map[string]any)
	}{
		{
			name: "generic (OpenRouter/Jina/vLLM/TEI)", cfg: Config{BaseURL: "https://x.example/v1", Model: "qwen/qwen3-reranker", APIKey: "k"},
			reply: `{"data":[{"index":2,"relevance_score":0.91},{"index":0,"relevance_score":0.12}]}`,
			want:  []Score{{2, 0.91}, {0, 0.12}}, auth: "Bearer k",
			check: func(t *testing.T, b map[string]any) {
				t.Helper()
				assert.Equal(t, "qwen/qwen3-reranker", b["model"])
				assert.InDelta(t, 2.0, b["top_n"], 1e-9)
				assert.Equal(t, []any{"a", "b"}, b["documents"])
			},
		},
		{
			name: "voyage", cfg: Config{BaseURL: urlVoyage, Model: "rerank-3-lite", APIKey: "vk"},
			reply: `{"data":[{"index":1,"relevance_score":0.7}]}`,
			want:  []Score{{1, 0.7}}, apiKey: "vk",
			check: func(t *testing.T, b map[string]any) {
				t.Helper()
				assert.Equal(t, true, b["truncation"])
				assert.InDelta(t, 2.0, b["top_k"], 1e-9)
			},
		},
		{
			name: "cohere", cfg: Config{BaseURL: urlCohere, Model: "rerank-v4", APIKey: "ck"},
			reply: `{"results":[{"index":1,"relevance_score":0.5}]}`,
			want:  []Score{{1, 0.5}}, auth: "Bearer ck",
			check: func(t *testing.T, b map[string]any) {
				t.Helper()
				docs, _ := b["documents"].([]any)
				require.Len(t, docs, 2)
				assert.Equal(t, map[string]any{"text": "a"}, docs[0])
			},
		},
		{
			name: "TEI bare array", cfg: Config{BaseURL: "http://127.0.0.1:8080"},
			reply: `[{"index":0,"score":0.3}]`,
			want:  []Score{{0, 0.3}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := &recorded{reply: tc.reply}
			srv := httptest.NewServer(rec.handler(t))
			t.Cleanup(srv.Close)
			cfg := tc.cfg
			cfg.BaseURL = srv.URL + "/v1"
			if tc.cfg.API != "" {
				cfg.API = tc.cfg.API
			} else {
				cfg.API = APIForHost(tc.cfg.BaseURL) // the test server's host would read as generic
			}
			p, err := New(&cfg)
			require.NoError(t, err)
			scores, err := p.Rerank(context.Background(), "query", []string{"a", "b"})
			require.NoError(t, err)
			assert.Equal(t, tc.want, scores)
			assert.Equal(t, tc.auth, rec.auth)
			assert.Equal(t, tc.apiKey, rec.apiKey)
			assert.Equal(t, "query", rec.body["query"])
			if tc.check != nil {
				tc.check(t, rec.body)
			}
		})
	}
}

func TestErrorsAndEmpties(t *testing.T) {
	rec := &recorded{status: http.StatusBadGateway, reply: `upstream error`}
	srv := httptest.NewServer(rec.handler(t))
	t.Cleanup(srv.Close)
	p, err := New(&Config{BaseURL: srv.URL + "/v1", Model: "m"})
	require.NoError(t, err)

	_, err = p.Rerank(context.Background(), "q", []string{"a"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "status 502")
	assert.NotContains(t, err.Error(), "upstream error", "the endpoint's words are not capsa's")

	rec.status, rec.reply = 0, `{not json`
	_, err = p.Rerank(context.Background(), "q", []string{"a"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "malformed")

	rec.reply = `{"data":[]}`
	_, err = p.Rerank(context.Background(), "q", []string{"a"})
	require.Error(t, err, "no scores is an error, not an empty ranking")

	scores, err := p.Rerank(context.Background(), "q", nil)
	require.NoError(t, err)
	assert.Empty(t, scores, "nothing to rerank")

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	rec.status, rec.reply = 0, `{"data":[{"index":0,"relevance_score":1}]}`
	_, err = p.Rerank(cancelled, "q", []string{"a"})
	require.ErrorIs(t, err, context.Canceled, "the context bounds the call: %v", err)
}

// A call is bounded by the client: unset, thirty seconds (CAPSA_RERANK_TIMEOUT_SECONDS names it);
// a Config's Timeout is the client's. A provider slower than the bound fails the call.
func TestCallIsBoundedByTheTimeout(t *testing.T) {
	p, err := New(&Config{BaseURL: "http://127.0.0.1:8080/v1", Model: "m"})
	require.NoError(t, err)
	client, ok := p.(*httpProvider)
	require.True(t, ok, "an *httpProvider: %T", p)
	assert.Equal(t, DefaultTimeout, client.client.Timeout, "unset: thirty seconds")

	// The endpoint holds its answer longer than the bound; the client gives up first. The handler
	// waits on a channel the cleanup closes — CloseClientConnections before Close — so a request
	// left in flight ends when the test ends, and no sleep paces it. (A handler that waited on its
	// request's context alone would never see an HTTP/1.1 client go away while the body is unread,
	// and the server's Close would wait for it.)
	held := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		<-held
		_, _ = w.Write([]byte(`{"data":[{"index":0,"relevance_score":1}]}`))
	}))
	t.Cleanup(func() {
		close(held)
		slow.CloseClientConnections()
		slow.Close()
	})
	p, err = New(&Config{BaseURL: slow.URL + "/v1", Model: "m", Timeout: 200 * time.Millisecond})
	require.NoError(t, err)
	start := time.Now()
	_, err = p.Rerank(context.Background(), "q", []string{"a"})
	require.Error(t, err)
	assert.Less(t, time.Since(start), 5*time.Second, "the client's bound ended the call")
}

// What the client refuses: an answer it cannot read, a body it cannot parse, scores that are not scores.
func TestRerankFailureShapes(t *testing.T) {
	// A long error body is not in the error: the status is.
	rec := &recorded{status: http.StatusBadGateway, reply: strings.Repeat("upstream error; ", 30)}
	srv := httptest.NewServer(rec.handler(t))
	t.Cleanup(srv.Close)
	p, err := New(&Config{BaseURL: srv.URL + "/v1", Model: "m"})
	require.NoError(t, err)
	_, err = p.Rerank(t.Context(), "q", []string{"a"})
	require.Error(t, err)
	assert.Equal(t, "rerank: status 502", err.Error())

	// Scores without an index, or without a value, are not scores.
	for _, reply := range []string{
		`{"data":[{"relevance_score":0.9}]}`,
		`{"data":[{"index":0}]}`,
		`{"data":[{"index":null,"relevance_score":0.9}]}`,
		`{}`,
	} {
		rec.status, rec.reply = 0, reply
		_, err = p.Rerank(t.Context(), "q", []string{"a"})
		require.Error(t, err, reply)
		assert.Contains(t, err.Error(), "no scores in the response")
	}
	rec.reply = `not json at all`
	_, err = p.Rerank(t.Context(), "q", []string{"a"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "malformed response")

	// A score that names nothing the request sent is passed on as it is: the service drops it (rerank in service/search.go).
	rec.reply = `{"data":[{"index":7,"relevance_score":0.5}]}`
	scores, err := p.Rerank(t.Context(), "q", []string{"a"})
	require.NoError(t, err)
	assert.Equal(t, []Score{{7, 0.5}}, scores)

	// An answer cut midway.
	cut := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[`))
		w.(http.Flusher).Flush()
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Errorf("hijack the connection: %v", err)
			return
		}
		_ = conn.Close()
	}))
	t.Cleanup(cut.Close)
	p, err = New(&Config{BaseURL: cut.URL + "/v1", Model: "m"})
	require.NoError(t, err)
	_, err = p.Rerank(t.Context(), "q", []string{"a"})
	require.Error(t, err)
	assert.Equal(t, "rerank: transport error", err.Error(), "an answer cut midway: a class, and not the address")

	// Without a model the host is the name; an unknown host is generic.
	p, err = New(&Config{BaseURL: "http://tei.internal:8080/v1"})
	require.NoError(t, err)
	assert.Equal(t, "rerank:tei.internal", p.Name())
	assert.Empty(t, hostOf("http://[::1"), "a URL that does not parse has no host")
}

// IsDown names the classes time can change — an exchange that ran out of its time or did not complete, a 5xx — and
// leaves a 4xx, a caller's cancellation and capsa's verdict on an answer of 200 out: the same refusal comes back as
// long as the configuration stands. The status is a typed error whose text is the status alone, as it always was.
func TestIsDownNamesTheClassesTimeCanChange(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		down bool
	}{
		{"a timeout", &exchangeError{err: context.DeadlineExceeded, timeout: true}, true},
		{"a transport error", &exchangeError{err: errors.New("connection refused")}, true},
		{"a server error", &statusError{status: http.StatusBadGateway}, true},
		{"a refusal of the request", &statusError{status: http.StatusUnauthorized}, false},
		{"a caller's cancellation", &exchangeError{err: context.Canceled}, false},
		{"capsa's verdict on an answer of 200", errors.New("rerank: malformed response"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.down, IsDown(fmt.Errorf("rerank m: %w", tc.err)), "read through the service's wrapping")
		})
	}
	assert.Equal(t, "rerank: status 400", (&statusError{status: http.StatusBadRequest}).Error())
}
