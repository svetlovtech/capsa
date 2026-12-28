package embed

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	msgDoesNotParse = "does not parse"
	urlX            = "http://x"
	keyIndex        = "index"
)

type captured struct {
	body map[string]any
	auth string
}

// api stubs an OpenAI-compatible /embeddings endpoint: every text comes back as a vector [index, 0, 0]. The
// script maps a call number to a status code; 0 = 200.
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
		assert.NoError(t, json.Unmarshal(raw, &req))
		// Answer out of order: the client must sort by index. A vector is [10*call + index, 0, 0], so the caller can
		// tell the texts apart across batches.
		data := make([]map[string]any, 0, len(req.Input))
		for i := range slices.Backward(req.Input) {
			data = append(data, map[string]any{keyIndex: i, fieldEmbedding: []float32{float32(i + 10*(n-1)), 0, 0}})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{fieldData: data})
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
	vecs, err := p.Embed(context.Background(), []string{textOne, "two", "three"}, Query)
	require.NoError(t, err)
	require.Len(t, vecs, 3)
	assert.Equal(t, []float32{0, 0, 0}, vecs[0], "vectors come back in input order")
	assert.Equal(t, []float32{10, 0, 0}, vecs[2])
	assert.Equal(t, "m", got.body["model"])
	assert.InDelta(t, float64(3), got.body["dimensions"], 1e-9)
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

// OpenRouter's provider.data_collection "deny" goes into the body of every call exactly when it is configured
// and never otherwise: the field is opt-in by setting, and "deny" is the one value.
func TestOpenAISendsDataCollectionOnlyWhenSet(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		var body map[string]any
		assert.NoError(t, json.Unmarshal(raw, &body))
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

	// 401 is a client error: returned at once, no retry, and the key never appears in the error.
	p, _, calls = api(t, map[int]int{1: 401})
	_, err = p.Embed(context.Background(), []string{"x"}, Query)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "status 401")
	assert.NotContains(t, err.Error(), "boom", "the endpoint's words are not capsa's")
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

// A call under OneAttempt asks the provider once: a failure that can change is not tried again, and the error is
// the attempt's. The same client without the mark keeps its attempts.
func TestOneAttemptAsksTheProviderOnce(t *testing.T) {
	p, _, calls := api(t, map[int]int{1: 503, 2: 503, 3: 503, 4: 503})
	_, err := p.Embed(OneAttempt(context.Background()), []string{"x"}, Query)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "status 503")
	assert.Equal(t, int32(1), calls.Load(), "the marked call asked once")
	_, err = p.Embed(context.Background(), []string{"x"}, Query)
	require.Error(t, err)
	assert.Equal(t, int32(4), calls.Load(), "the client's attempts stand: three more")
	// The mark is answered by an answer: a 200 under it is returned as any other.
	p, _, calls = api(t, nil)
	vecs, err := p.Embed(OneAttempt(context.Background()), []string{"x"}, Query)
	require.NoError(t, err)
	require.Len(t, vecs, 1)
	assert.Equal(t, int32(1), calls.Load())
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
	assert.Contains(t, err.Error(), "the answer carries an error", "capsa's sentence, and not the endpoint's")
	assert.NotContains(t, err.Error(), "no credits")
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

// An answer that will not change by asking again fails at once, after one request: a wrong dimension, an index
// twice, a body that does not parse, a client error, a 200 that carries an error.
func TestOpenAIFinalAnswersAreNotRetried(t *testing.T) {
	cases := map[string]struct {
		answer string
		status int
		texts  int // the texts asked for (0: one)
		want   string
	}{
		"wrong dimension":   {answer: `{"data":[{"index":0,"embedding":[1,2]}]}`, want: "2 dimensions, want 3"},
		"index twice":       {answer: `{"data":[{"index":0,"embedding":[1,0,0]},{"index":0,"embedding":[0,1,0]}]}`, texts: 2, want: "returned index 0 twice"},
		msgDoesNotParse:     {answer: `{"data":[{"index":0,"embedding":"nope"}]}`, want: msgDoesNotParse},
		"not JSON at all":   {answer: `<html>gateway</html>`, want: msgDoesNotParse},
		"client error":      {answer: `{"error":{"message":"bad key"}}`, status: 401, want: "status 401"},
		"error in a 200":    {answer: `{"error":{"message":"no credits"}}`, want: "the answer carries an error"},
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

// What can change by asking again is asked for again: a server error, a rate limit, an answer that was cut on the way.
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
		assert.NoError(t, err)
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
	require.Error(t, err)
	_, err = NewOpenAI(&OpenAIConfig{BaseURL: urlX, Dim: 3})
	require.Error(t, err)
	_, err = NewOpenAI(&OpenAIConfig{BaseURL: urlX, Model: "m"})
	require.Error(t, err)
	p, err := NewOpenAI(&OpenAIConfig{BaseURL: "http://x/", Model: " m ", Dim: 3})
	require.NoError(t, err)
	assert.Equal(t, "m", p.Name())
	assert.Equal(t, 3, p.Dim())
	assert.Equal(t, defaultBatch, p.cfg.Batch)
	assert.Equal(t, DefaultTimeout, p.cfg.Client.Timeout)
	assert.Equal(t, DefaultTimeout, p.Timeout())
	assert.Equal(t, urlX, p.cfg.BaseURL, "the trailing slash is trimmed")
	p, err = NewOpenAI(&OpenAIConfig{BaseURL: urlX, Model: "m", Dim: 3, Timeout: 45 * time.Second})
	require.NoError(t, err)
	assert.Equal(t, 45*time.Second, p.Timeout(), "a time given is the time a request gets")
	assert.Equal(t, 45*time.Second, p.cfg.Client.Timeout, "and the client's")
}

// sized is an endpoint that answers at once, but only a few texts at once: a request with more than max texts
// ends with the timeout a slow model causes. It never waits, so the client's split is exercised without a clock.
// A vector names its text: the vector of "t<N>" is [N, 0, 0]. With status set, every request is answered with that
// status instead. asked holds the size of every request, in order.
type sized struct {
	max    int
	status int
	asked  []int
}

func (s *sized) RoundTrip(r *http.Request) (*http.Response, error) {
	// A transport answers the request's context first, as the real one does: a caller out of time has nothing sent.
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	var req struct {
		Input []string `json:"input"`
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, err
	}
	s.asked = append(s.asked, len(req.Input))
	if s.status != 0 {
		return &http.Response{StatusCode: s.status, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(`{"error":{"message":"boom"}}`)), Request: r}, nil
	}
	if len(req.Input) > s.max {
		return nil, context.DeadlineExceeded
	}
	data := make([]map[string]any, 0, len(req.Input))
	for _, text := range req.Input {
		n, err := strconv.Atoi(strings.TrimPrefix(text, "t"))
		if err != nil {
			return nil, fmt.Errorf("a text is t<N>, got %q", text)
		}
		data = append(data, map[string]any{keyIndex: len(data), fieldEmbedding: []float32{float32(n), 0, 0}})
	}
	payload, err := json.Marshal(map[string]any{fieldData: data})
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(bytes.NewReader(payload)), Request: r}, nil
}

// stubbed is a provider over an endpoint that answers without a network: no client timeout, so a deadline comes
// from the endpoint alone, and the short backoff of the other tests.
func stubbed(t *testing.T, endpoint http.RoundTripper, batch int) *OpenAI {
	t.Helper()
	p, err := NewOpenAI(&OpenAIConfig{BaseURL: "http://stub/v1", Model: "m", Dim: 3, Batch: batch, Client: &http.Client{Transport: endpoint}})
	require.NoError(t, err)
	p.backoff = time.Millisecond
	return p
}

// numbered is n texts whose vectors name them: t0 … t<n-1>.
func numbered(n int) []string {
	texts := make([]string, n)
	for i := range texts {
		texts[i] = "t" + strconv.Itoa(i)
	}
	return texts
}

// A request that runs out of time is not asked again as it was, since the same texts take the same time: its
// batch is split in halves, each asked on its own, down to one text. The endpoint answers at once, a deadline error
// above a size and never a wait, so the split is exercised without a clock. Every text comes back with its own
// vector, in order; no request that failed is asked again at its size.
func TestOpenAISplitsABatchThatRunsOutOfTime(t *testing.T) {
	for name, tc := range map[string]struct {
		texts, max int
	}{
		"sixty-four, four at a time": {64, 4},
		"an odd count":               {7, 2},
		"one text too many":          {5, 4},
		"exactly the size":           {8, 8},
		"two batches":                {70, 8},
	} {
		t.Run(name, func(t *testing.T) {
			endpoint := &sized{max: tc.max}
			vecs, err := stubbed(t, endpoint, defaultBatch).Embed(t.Context(), numbered(tc.texts), Document)
			require.NoError(t, err)
			require.Len(t, vecs, tc.texts, "every text, none twice")
			for i, v := range vecs {
				assert.Equal(t, []float32{float32(i), 0, 0}, v, "the vector of text %d, in its place", i)
			}
			answered := 0
			for i, n := range endpoint.asked {
				if n <= tc.max {
					answered += n
					continue
				}
				assert.Less(t, endpoint.asked[i+1], n, "a request that ran out of time is followed by a smaller one, never the same again")
			}
			assert.Equal(t, tc.texts, answered, "the requests that were answered carry every text once")
		})
	}

	// The whole tree, depth first: sixty-four is halved to four, each half is asked on its own, and the right half comes after the left.
	endpoint := &sized{max: 4}
	_, err := stubbed(t, endpoint, defaultBatch).Embed(t.Context(), numbered(64), Document)
	require.NoError(t, err)
	assert.Equal(t, []int{64, 32, 16, 8, 4, 4, 8, 4, 4, 16, 8, 4, 4, 8, 4, 4,
		32, 16, 8, 4, 4, 8, 4, 4, 16, 8, 4, 4, 8, 4, 4}, endpoint.asked)
}

// Down to one text, and no further. A text that still runs out of time keeps the retries of any exchange that
// did not complete. A caller whose own time is over gets the error at once, since every smaller request would fail
// alike. Only a deadline splits: a server error is retried as the whole batch.
func TestOpenAISplitsDownToOneText(t *testing.T) {
	endpoint := &sized{max: 0}
	p := stubbed(t, endpoint, defaultBatch)
	_, err := p.Embed(t.Context(), numbered(64), Document)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Contains(t, err.Error(), "embed 0..64 of 64 with m")
	assert.Equal(t, []int{64, 32, 16, 8, 4, 2, 1, 1, 1}, endpoint.asked, "halved to one text, which is asked the three attempts; then the call fails")

	endpoint.asked = nil
	_, err = p.Embed(t.Context(), numbered(1), Document)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Equal(t, []int{1, 1, 1}, endpoint.asked, "one text is retried like any exchange that did not complete")

	// The caller's deadline has passed: one request, no halves, no retry.
	endpoint.asked = nil
	expired, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	_, err = p.Embed(expired, numbered(64), Document)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Contains(t, err.Error(), "embeddings cancelled")
	assert.Empty(t, endpoint.asked, "nothing was sent: the caller's time is over")

	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = p.Embed(cancelled, numbered(64), Document)
	require.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, endpoint.asked)

	// A server error is no timeout: the batch is asked again whole.
	endpoint = &sized{status: http.StatusServiceUnavailable}
	_, err = stubbed(t, endpoint, 2).Embed(t.Context(), numbered(2), Query)
	require.Error(t, err)
	require.NotErrorIs(t, err, context.DeadlineExceeded, "a status is no deadline")
	assert.Equal(t, []int{2, 2, 2}, endpoint.asked, "the same batch, three attempts")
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
	require.ErrorIs(t, err, f.Err)
	assert.Equal(t, "fake", f.Name())
	assert.Equal(t, 1024, f.Dim())
	assert.Equal(t, 64, NewFake(0).Dim())
}

// A batch of 64 vectors of 1024 floats is more than 1 MiB of JSON; a cap of 1 MiB would read the cut JSON as "0 vectors".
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

	// An answer that does not parse is an error naming the cause, never an empty success.
	srvBad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":"nope"}]}`))
	}))
	t.Cleanup(srvBad.Close)
	p, err = NewOpenAI(&OpenAIConfig{BaseURL: srvBad.URL, Model: "m", Dim: 3})
	require.NoError(t, err)
	p.backoff = time.Millisecond
	_, err = p.Embed(context.Background(), []string{"x"}, Query)
	require.Error(t, err)
	assert.Contains(t, err.Error(), msgDoesNotParse)
}

// The wait is the backoff doubled by the attempt, and never under a Retry-After the endpoint named: at most ten
// seconds of it.
func TestRetryWaitNeverUnderARetryAfter(t *testing.T) {
	unavailable := &statusError{status: http.StatusServiceUnavailable, retryable: true}
	for _, tc := range []struct {
		name    string
		lastErr error
		backoff time.Duration
		attempt int
		want    time.Duration
	}{
		{"the backoff at the first retry", unavailable, time.Second, 1, time.Second},
		{"the backoff doubled by the attempt", unavailable, time.Second, 3, 4 * time.Second},
		{"a Retry-After under the backoff", rateLimited(time.Second), time.Second, 2, 2 * time.Second},
		{"a backoff shorter than the Retry-After", rateLimited(3 * time.Second), time.Millisecond, 1, 3 * time.Second},
		{"a Retry-After of sixty seconds, capped at ten", rateLimited(60 * time.Second), time.Millisecond, 1, 10 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, retryWait(tc.lastErr, tc.backoff, tc.attempt))
		})
	}
}

// rateLimited stands for an answer of 429 with its Retry-After.
func rateLimited(after time.Duration) error {
	return &statusError{status: http.StatusTooManyRequests, retryable: true, retryAfter: after}
}

// The retry waits for the provider's Retry-After (capped at 10 s) when that is longer than the backoff, on a clock
// the test holds: a context that ends first ends the wait, and a clock that fires lets the retry go. No timer, no
// sleep: the count of the calls never stands on the speed of the machine.
func TestOpenAIHonoursRetryAfter(t *testing.T) {
	// limited stands for the endpoint: the first call is answered 429 with the Retry-After, the second with a vector.
	limited := func(t *testing.T, retryAfter string) (*OpenAI, *atomic.Int32) {
		t.Helper()
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if calls.Add(1) == 1 {
				w.Header().Set("Retry-After", retryAfter)
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"error":{"message":"slow down"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[1,0,0]}]}`))
		}))
		t.Cleanup(srv.Close)
		p, err := NewOpenAI(&OpenAIConfig{BaseURL: srv.URL, Model: "m", Dim: 3})
		require.NoError(t, err)
		p.backoff = time.Millisecond // under every Retry-After below
		return p, &calls
	}

	t.Run("a context that ends first ends the wait", func(t *testing.T) {
		p, calls := limited(t, "1")
		waiting := make(chan time.Duration, 1)
		p.after = func(wait time.Duration) <-chan time.Time {
			waiting <- wait
			return nil // the clock does not fire
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := p.Embed(ctx, []string{"x"}, Query)
			done <- err
		}()
		select {
		case wait := <-waiting:
			assert.Equal(t, time.Second, wait, "the wait asked of the clock is the Retry-After's")
		case err := <-done:
			t.Fatalf("the call ended before it waited: %v", err)
		}
		cancel()
		err := <-done
		require.ErrorIs(t, err, context.Canceled, "the caller's cancel ended the wait")
		assert.Contains(t, err.Error(), "embeddings cancelled")
		assert.Equal(t, int32(1), calls.Load(), "no retry before the wait was over")
	})

	for _, tc := range []struct {
		name       string
		retryAfter string
		want       time.Duration
	}{
		{"the wait is the Retry-After's", "1", time.Second},
		{"a Retry-After above ten seconds waits ten", "60", 10 * time.Second},
	} {
		t.Run("the clock fires: "+tc.name, func(t *testing.T) {
			p, calls := limited(t, tc.retryAfter)
			var waits []time.Duration
			p.after = func(wait time.Duration) <-chan time.Time {
				waits = append(waits, wait)
				fired := make(chan time.Time, 1)
				fired <- time.Time{}
				return fired
			}
			vecs, err := p.Embed(t.Context(), []string{"x"}, Query)
			require.NoError(t, err)
			assert.Equal(t, [][]float32{{1, 0, 0}}, vecs, "the retry's answer is the call's")
			assert.Equal(t, []time.Duration{tc.want}, waits, "the wait asked of the clock")
			assert.Equal(t, int32(2), calls.Load(), "the retry went")
		})
	}
}

// What the client refuses in an answer, and what it says of a failure that is not an answer at all.
func TestOpenAIFailureShapes(t *testing.T) {
	// A 429 whose body is not JSON: the status is the message, and no byte of the body.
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
	assert.NotContains(t, err.Error(), "rate limited", "the endpoint's words are not capsa's")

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
		assert.NoError(t, err)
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

// A call the caller cancelled is not a failure of the provider: the exchange comes back as a transport error,
// which IsDown counted and the breaker opened on. IsDown answers false for it and the class stays the caller's
// (ClassOther); a timeout beside it stays down.
func TestACallTheCallerCancelledIsNotDown(t *testing.T) {
	arrived := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		close(arrived)
		<-t.Context().Done() // hang: no answer while the test stands
	}))
	t.Cleanup(srv.Close)
	p, err := NewOpenAI(&OpenAIConfig{BaseURL: srv.URL, Model: "m", Dim: 3, Timeout: 30 * time.Second})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errc := make(chan error, 1)
	go func() {
		_, err := p.Embed(OneAttempt(ctx), []string{"x"}, Query)
		errc <- err
	}()
	select {
	case <-arrived:
	case <-time.After(10 * time.Second):
		t.Fatal("the exchange never reached the server")
	}
	cancel() // the caller gives up while the server hangs
	select {
	case err := <-errc:
		require.Error(t, err)
		assert.ErrorIs(t, err, context.Canceled)
		assert.False(t, IsDown(err), "a call the caller cancelled does not open the breaker")
		assert.Equal(t, ClassOther, Classify(err))
	case <-time.After(10 * time.Second):
		t.Fatal("Embed did not answer the cancellation")
	}

	// A deadline beside it: the exchange ran out of its time, and that is down, the class the timeout's.
	assert.True(t, IsDown(&transportError{err: context.DeadlineExceeded, timeout: true}))
	assert.Equal(t, ClassTimeout, Classify(&transportError{err: context.DeadlineExceeded, timeout: true}))
}

// A status that is not 200 names the status alone, whatever message stands beside it: the answer's words are the provider's.
func TestStatusErrorNamesTheStatusAlone(t *testing.T) {
	assert.Equal(t, "embeddings API: the answer carries an error", (&statusError{status: http.StatusOK, message: "the answer carries an error"}).Error())
	assert.Equal(t, "embeddings API status 503", (&statusError{status: http.StatusServiceUnavailable, message: "boom"}).Error())
	assert.Equal(t, "embeddings API status 400", (&statusError{status: http.StatusBadRequest}).Error())
}

func TestKindIsAnEnum(t *testing.T) {
	assert.Equal(t, Query, Kind(0), "a zero Kind is a query")
	assert.NotEqual(t, Query, Document)
}
