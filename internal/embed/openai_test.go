package embed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type captured struct {
	body map[string]any
	auth string
}

// api stubs an OpenAI-compatible /embeddings endpoint: every text comes back
// as a vector [index, 0, 0]. The script maps a call number to a status code;
// 0 = 200.
func api(t *testing.T, script map[int]int) (*OpenAI, *captured, *atomic.Int32) {
	t.Helper()
	var (
		got     captured
		calls   atomic.Int32
		handler http.HandlerFunc
	)
	handler = func(w http.ResponseWriter, r *http.Request) {
		n := int(calls.Add(1))
		if status := script[n]; status != 0 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":{"message":"boom"}}`))
			return
		}
		raw, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.NoError(t, json.Unmarshal(raw, &got.body))
		got.auth = r.Header.Get("Authorization")
		var req struct {
			Input []string `json:"input"`
		}
		require.NoError(t, json.Unmarshal(raw, &req))
		// Answer out of order: the client must sort by index. A vector is
		// [10*call + index, 0, 0], so the caller can tell the texts apart
		// across batches.
		data := make([]map[string]any, 0, len(req.Input))
		for i := range slices.Backward(req.Input) {
			data = append(data, map[string]any{"index": i, "embedding": []float32{float32(i + 10*(n-1)), 0, 0}})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })
	p, err := NewOpenAI(&OpenAIConfig{
		BaseURL: srv.URL + "/v1/", APIKey: "k", Model: "m", Dim: 3, InputType: true,
		QueryPrefix: "Q:", DocPrefix: "D:", Batch: 2,
	})
	require.NoError(t, err)
	p.backoff = time.Millisecond
	return p, &got, &calls
}

func TestOpenAIEmbedSendsKindAndSortsByIndex(t *testing.T) {
	p, got, _ := api(t, nil)
	vecs, err := p.Embed(context.Background(), []string{"one", "two", "three"}, Query)
	require.NoError(t, err)
	require.Len(t, vecs, 3)
	assert.Equal(t, []float32{0, 0, 0}, vecs[0], "vectors come back in input order")
	assert.Equal(t, []float32{10, 0, 0}, vecs[2])
	assert.Equal(t, "m", got.body["model"])
	assert.Equal(t, float64(3), got.body["dimensions"])
	assert.Equal(t, "query", got.body["input_type"])
	assert.Equal(t, "Bearer k", got.auth)
	assert.Equal(t, []any{"Q:three"}, got.body["input"], "batch of 2: the second call carries the third text, with the query prefix")
}

func TestOpenAIEmbedDocumentPrefixAndEmpty(t *testing.T) {
	p, got, calls := api(t, nil)
	vecs, err := p.Embed(context.Background(), []string{"doc"}, Document)
	require.NoError(t, err)
	assert.Equal(t, []float32{0, 0, 0}, vecs[0])
	assert.Equal(t, "document", got.body["input_type"])
	assert.Equal(t, []any{"D:doc"}, got.body["input"])

	empty, _, calls2 := api(t, nil)
	out, err := empty.Embed(context.Background(), nil, Query)
	require.NoError(t, err)
	assert.Empty(t, out)
	assert.Equal(t, int32(0), calls2.Load(), "no request for no texts")
	assert.Equal(t, int32(1), calls.Load())
}

// OpenRouter's provider.data_collection "deny" goes into the body of every
// call exactly when it is configured, and nothing goes in otherwise — the
// field is opt-in by setting, since another endpoint may refuse a key it
// does not know. "deny" is the one value; "allow" is OpenRouter's default
// and is not capsa's to send.
func TestOpenAISendsDataCollectionOnlyWhenSet(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		var body map[string]any
		require.NoError(t, json.Unmarshal(raw, &body))
		bodies = append(bodies, body)
		_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[1,0,0]}]}`))
	}))
	t.Cleanup(srv.Close)
	for name, dc := range map[string]string{"deny": DenyDataCollection, "empty": ""} {
		p, err := NewOpenAI(&OpenAIConfig{BaseURL: srv.URL, Model: "m", Dim: 3, DataCollection: dc})
		require.NoError(t, err, name)
		_, err = p.Embed(t.Context(), []string{"one text"}, Document)
		require.NoError(t, err, name)
		require.NotEmpty(t, bodies, name)
		body := bodies[len(bodies)-1]
		raw, err := json.Marshal(body)
		require.NoError(t, err, name)
		if dc == "" {
			assert.NotContains(t, string(raw), `"provider"`, "%s: nothing is sent", name)
			continue
		}
		assert.Equal(t, map[string]any{"data_collection": "deny"}, body["provider"], name)
		assert.JSONEq(t, `{"data_collection":"deny"}`, mustRaw(t, body["provider"]), "%s: the field exactly", name)
	}
	_, err := NewOpenAI(&OpenAIConfig{BaseURL: srv.URL, Model: "m", Dim: 3, DataCollection: "allow"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), `"deny" or empty`)
}

func mustRaw(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	return string(raw)
}

func TestOpenAIRetriesAndFails(t *testing.T) {
	// 500, 429, then 200: retried, answer returned.
	p, _, calls := api(t, map[int]int{1: 500, 2: 429})
	vecs, err := p.Embed(context.Background(), []string{"x"}, Query)
	require.NoError(t, err)
	require.Len(t, vecs, 1)
	assert.Equal(t, int32(3), calls.Load())

	// 401 is a client error: returned at once, no retry, and the key never
	// appears in the error.
	p, _, calls = api(t, map[int]int{1: 401})
	_, err = p.Embed(context.Background(), []string{"x"}, Query)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "status 401")
	assert.Contains(t, err.Error(), "boom")
	assert.NotContains(t, err.Error(), "Bearer k")
	assert.Equal(t, int32(1), calls.Load())

	// Still failing after the retries: the last error is returned.
	p, _, calls = api(t, map[int]int{1: 503, 2: 503, 3: 503})
	_, err = p.Embed(context.Background(), []string{"x"}, Query)
	require.Error(t, err)
	assert.Equal(t, int32(3), calls.Load())

	// A cancelled context stops the retry loop.
	p, _, _ = api(t, map[int]int{1: 503})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = p.Embed(ctx, []string{"x"}, Query)
	assert.ErrorIs(t, err, context.Canceled)
}

func TestOpenAIRejectsBadAnswers(t *testing.T) {
	// Wrong dimension: the model ignored `dimensions`.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[1,2]}]}`))
	}))
	t.Cleanup(srv.Close)
	p, err := NewOpenAI(&OpenAIConfig{BaseURL: srv.URL, Model: "m", Dim: 3})
	require.NoError(t, err)
	p.backoff = time.Millisecond
	_, err = p.Embed(context.Background(), []string{"x"}, Query)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "2 dimensions, want 3")

	// Missing vectors with a 200 (a flaky provider): retried, then an error.
	var empty atomic.Int32
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if empty.Add(1) == 1 {
			_, _ = w.Write([]byte(`{"data":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[1,0,0]}]}`))
	}))
	t.Cleanup(srv2.Close)
	p2, err := NewOpenAI(&OpenAIConfig{BaseURL: srv2.URL, Model: "m", Dim: 3})
	require.NoError(t, err)
	p2.backoff = time.Millisecond
	vecs2, err := p2.Embed(context.Background(), []string{"x"}, Query)
	require.NoError(t, err)
	require.Len(t, vecs2, 1)
	assert.Equal(t, int32(2), empty.Load(), "the empty answer was retried, not returned")
	srvEmpty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	t.Cleanup(srvEmpty.Close)
	p, err = NewOpenAI(&OpenAIConfig{BaseURL: srvEmpty.URL, Model: "m", Dim: 3})
	require.NoError(t, err)
	p.backoff = time.Millisecond
	_, err = p.Embed(context.Background(), []string{"x"}, Query)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "0 vectors for 1 texts")

	// 200 with an error body.
	srv3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"error":{"message":"no credits"}}`))
	}))
	t.Cleanup(srv3.Close)
	p, err = NewOpenAI(&OpenAIConfig{BaseURL: srv3.URL, Model: "m", Dim: 3})
	require.NoError(t, err)
	_, err = p.Embed(context.Background(), []string{"x"}, Query)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no credits")
}

// stub is an endpoint with one fixed answer, counting its calls.
func stub(t *testing.T, answer string, status int) (*OpenAI, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		if status != 0 {
			w.WriteHeader(status)
		}
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(srv.Close)
	p, err := NewOpenAI(&OpenAIConfig{BaseURL: srv.URL, Model: "m", Dim: 3})
	require.NoError(t, err)
	p.backoff = time.Millisecond
	return p, &calls
}

// An answer that will not change by asking again fails at once, after one
// request: a wrong dimension, an index twice, a body that does not parse, a
// client error, a 200 that carries an error. Retrying these cost three
// backoffs per failure and never changed the outcome.
func TestOpenAIFinalAnswersAreNotRetried(t *testing.T) {
	cases := map[string]struct {
		answer string
		status int
		texts  int // the texts asked for (0: one)
		want   string
	}{
		"wrong dimension":   {answer: `{"data":[{"index":0,"embedding":[1,2]}]}`, want: "2 dimensions, want 3"},
		"index twice":       {answer: `{"data":[{"index":0,"embedding":[1,0,0]},{"index":0,"embedding":[0,1,0]}]}`, texts: 2, want: "returned index 0 twice"},
		"does not parse":    {answer: `{"data":[{"index":0,"embedding":"nope"}]}`, want: "does not parse"},
		"not JSON at all":   {answer: `<html>gateway</html>`, want: "does not parse"},
		"client error":      {answer: `{"error":{"message":"bad key"}}`, status: 401, want: "status 401"},
		"error in a 200":    {answer: `{"error":{"message":"no credits"}}`, want: "no credits"},
		"forbidden":         {answer: `no`, status: 403, want: "status 403"},
		"payload too large": {answer: `no`, status: 413, want: "status 413"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			p, calls := stub(t, tc.answer, tc.status)
			texts := []string{"x"}
			if tc.texts == 2 {
				texts = append(texts, "y")
			}
			_, err := p.Embed(t.Context(), texts, Query)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
			assert.Equal(t, int32(1), calls.Load(), "a final answer is not asked for again")
		})
	}
	// A base URL that is not one is final too.
	p, err := NewOpenAI(&OpenAIConfig{BaseURL: "http://x y", Model: "m", Dim: 3})
	require.NoError(t, err)
	p.backoff = time.Millisecond
	_, err = p.Embed(t.Context(), []string{"x"}, Query)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "build request:")
}

// What can change by asking again is asked for again: a server error, a rate
// limit, an answer that was cut on the way.
func TestOpenAIRetriesWhatCanChange(t *testing.T) {
	// 503, 429, then the answer.
	p, _, calls := api(t, map[int]int{1: 503, 2: 429})
	vecs, err := p.Embed(t.Context(), []string{"x"}, Query)
	require.NoError(t, err)
	require.Len(t, vecs, 1)
	assert.Equal(t, int32(3), calls.Load())

	// A cut answer, then a whole one.
	var cut atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if cut.Add(1) > 1 {
			_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[1,0,0]}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"index":0,"emb`))
		w.(http.Flusher).Flush()
		conn, _, err := w.(http.Hijacker).Hijack()
		require.NoError(t, err)
		_ = conn.Close()
	}))
	t.Cleanup(srv.Close)
	p, err = NewOpenAI(&OpenAIConfig{BaseURL: srv.URL, Model: "m", Dim: 3})
	require.NoError(t, err)
	p.backoff = time.Millisecond
	vecs, err = p.Embed(t.Context(), []string{"x"}, Query)
	require.NoError(t, err, "the exchange failed, not the answer: the next attempt is worth making")
	require.Len(t, vecs, 1)
	assert.Equal(t, int32(2), cut.Load())
}

func TestNewOpenAIValidatesConfig(t *testing.T) {
	_, err := NewOpenAI(&OpenAIConfig{Model: "m", Dim: 3})
	assert.Error(t, err)
	_, err = NewOpenAI(&OpenAIConfig{BaseURL: "http://x", Dim: 3})
	assert.Error(t, err)
	_, err = NewOpenAI(&OpenAIConfig{BaseURL: "http://x", Model: "m"})
	assert.Error(t, err)
	p, err := NewOpenAI(&OpenAIConfig{BaseURL: "http://x/", Model: " m ", Dim: 3})
	require.NoError(t, err)
	assert.Equal(t, "m", p.Name())
	assert.Equal(t, 3, p.Dim())
	assert.Equal(t, defaultBatch, p.cfg.Batch)
	assert.Equal(t, defaultTimeout, p.cfg.Client.Timeout)
	assert.Equal(t, "http://x", p.cfg.BaseURL, "the trailing slash is trimmed")
}

func TestFakeIsDeterministicAndUnit(t *testing.T) {
	f := NewFake(1024)
	vecs, err := f.Embed(context.Background(), []string{"деплой через ansible", "Деплоится ansible'ом", "ананасы по двести"}, Query)
	require.NoError(t, err)
	cos := func(a, b []float32) float64 {
		var dot, na, nb float64
		for i := range a {
			dot += float64(a[i]) * float64(b[i])
			na += float64(a[i]) * float64(a[i])
			nb += float64(b[i]) * float64(b[i])
		}
		return dot / (math.Sqrt(na) * math.Sqrt(nb))
	}
	assert.Greater(t, cos(vecs[0], vecs[1]), 0.6, "a shared stem brings the texts together")
	assert.Less(t, cos(vecs[0], vecs[2]), 0.1, "no shared word, no similarity")
	for _, v := range vecs {
		var n float64
		for _, x := range v {
			n += float64(x) * float64(x)
		}
		assert.InDelta(t, 1.0, n, 1e-5, "unit vectors")
	}
	again, _ := f.Embed(context.Background(), []string{"деплой через ansible"}, Document)
	assert.Equal(t, vecs[0], again[0], "deterministic across kinds")

	f.Err = errors.New("provider down")
	_, err = f.Embed(context.Background(), []string{"x"}, Query)
	assert.ErrorIs(t, err, f.Err)
	assert.Equal(t, "fake", f.Name())
	assert.Equal(t, 1024, f.Dim())
	assert.Equal(t, 64, NewFake(0).Dim())
}

// A batch of 64 vectors of 1024 floats is more than 1 MiB of JSON; the
// client used to cap the answer at 1 MiB and read the cut JSON as "0
// vectors" (the first import of a real bundle).
func TestOpenAIReadsLargeAnswers(t *testing.T) {
	var payload strings.Builder
	payload.WriteString(`{"data":[`)
	long := strings.TrimSuffix(strings.Repeat("0.0123456789012345,", 1024), ",")
	for i := range 64 {
		if i > 0 {
			payload.WriteByte(',')
		}
		fmt.Fprintf(&payload, `{"index":%d,"embedding":[%s]}`, i, long)
	}
	payload.WriteString(`]}`)
	require.Greater(t, payload.Len(), 1<<20, "the answer must exceed the old 1 MiB cap")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(payload.String()))
	}))
	t.Cleanup(srv.Close)
	p, err := NewOpenAI(&OpenAIConfig{BaseURL: srv.URL, Model: "m", Dim: 1024, Batch: 64})
	require.NoError(t, err)
	vecs, err := p.Embed(context.Background(), make([]string, 64), Query)
	require.NoError(t, err)
	require.Len(t, vecs, 64)
	assert.Len(t, vecs[63], 1024)

	// An answer that does not parse is an error naming the cause, never
	// an empty success.
	srvBad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":"nope"}]}`))
	}))
	t.Cleanup(srvBad.Close)
	p, err = NewOpenAI(&OpenAIConfig{BaseURL: srvBad.URL, Model: "m", Dim: 3})
	require.NoError(t, err)
	p.backoff = time.Millisecond
	_, err = p.Embed(context.Background(), []string{"x"}, Query)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "does not parse")
}

// The retry waits for the provider's Retry-After (capped at 10 s) when that
// is longer than the backoff; a context that ends first ends the wait.
func TestOpenAIHonoursRetryAfter(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"slow down"}}`))
	}))
	t.Cleanup(srv.Close)
	p, err := NewOpenAI(&OpenAIConfig{BaseURL: srv.URL, Model: "m", Dim: 3})
	require.NoError(t, err)
	p.backoff = time.Millisecond

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	_, err = p.Embed(ctx, []string{"x"}, Query)
	require.Error(t, err)
	assert.ErrorIs(t, err, context.DeadlineExceeded, "the wait for the retry outlived the context, which ended it")
	assert.Equal(t, int32(1), calls.Load(), "no retry before the wait was over")
}

// What the client refuses in an answer, and what it says of a failure that
// is not an answer at all.
func TestOpenAIFailureShapes(t *testing.T) {
	// A 429 whose body is not JSON: the body is the message, cut short.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(strings.Repeat("rate limited; ", 40)))
	}))
	t.Cleanup(srv.Close)
	p, err := NewOpenAI(&OpenAIConfig{BaseURL: srv.URL, Model: "m", Dim: 3})
	require.NoError(t, err)
	p.backoff = time.Millisecond
	_, err = p.Embed(t.Context(), []string{"x"}, Query)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "status 429")
	assert.Contains(t, err.Error(), "rate limited")
	assert.Contains(t, err.Error(), "…", "a long body is cut")

	// The same index twice.
	twice := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[1,0,0]},{"index":0,"embedding":[0,1,0]}]}`))
	}))
	t.Cleanup(twice.Close)
	p, err = NewOpenAI(&OpenAIConfig{BaseURL: twice.URL, Model: "m", Dim: 3})
	require.NoError(t, err)
	p.backoff = time.Millisecond
	_, err = p.Embed(t.Context(), []string{"x", "y"}, Query)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "returned index 0 twice")

	// A base URL that is not one.
	p, err = NewOpenAI(&OpenAIConfig{BaseURL: "http://x y", Model: "m", Dim: 3})
	require.NoError(t, err, "the base URL is not validated at construction")
	p.backoff = time.Millisecond
	_, err = p.Embed(t.Context(), []string{"x"}, Query)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "build request:")

	// An answer cut midway.
	cut := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[`))
		w.(http.Flusher).Flush()
		conn, _, err := w.(http.Hijacker).Hijack()
		require.NoError(t, err)
		_ = conn.Close()
	}))
	t.Cleanup(cut.Close)
	p, err = NewOpenAI(&OpenAIConfig{BaseURL: cut.URL, Model: "m", Dim: 3})
	require.NoError(t, err)
	p.backoff = time.Millisecond
	_, err = p.Embed(t.Context(), []string{"x"}, Query)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "embed 0..1 of 1 with m")
	assert.NotContains(t, err.Error(), "Bearer", "the key is never in an error")
}

func TestTruncate(t *testing.T) {
	assert.Equal(t, "short", truncate("short", 10))
	assert.Equal(t, strings.Repeat("y", 10)+"…", truncate(strings.Repeat("y", 11), 10))
}

func TestStatusErrorMessage(t *testing.T) {
	assert.Equal(t, "embeddings API: no credits", (&statusError{status: http.StatusOK, message: "no credits"}).Error())
	assert.Equal(t, "embeddings API status 503: boom", (&statusError{status: http.StatusServiceUnavailable, message: "boom"}).Error())
}

func TestKindIsAnEnum(t *testing.T) {
	assert.Equal(t, Query, Kind(0), "a zero Kind is a query")
	assert.NotEqual(t, Query, Document)
}
