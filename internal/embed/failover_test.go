package embed

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	fieldEmbedding = "embedding"
	fieldData      = "data"
	textOne        = "one"
	modelTheModel  = "the-model"
)

// endpoint is an embeddings server that records what it was asked: how many times, with which model, texts and key. status 0 answers 200.
type endpoint struct {
	*httptest.Server
	status int
	mu     sync.Mutex
	calls  int
	models []string
	inputs [][]string
	keys   []string
}

func newEndpoint(t *testing.T, status int) *endpoint {
	t.Helper()
	e := &endpoint{status: status}
	e.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		raw := new(bytes.Buffer)
		_, _ = raw.ReadFrom(r.Body)
		assert.NoError(t, json.Unmarshal(raw.Bytes(), &req))
		e.mu.Lock()
		e.calls++
		e.models = append(e.models, req.Model)
		e.inputs = append(e.inputs, req.Input)
		e.keys = append(e.keys, r.Header.Get("Authorization"))
		e.mu.Unlock()
		if e.status != 0 {
			w.WriteHeader(e.status)
			_, _ = w.Write([]byte(`{"error":{"message":"no"}}`))
			return
		}
		data := make([]map[string]any, 0, len(req.Input))
		for i := range req.Input {
			data = append(data, map[string]any{keyIndex: i, fieldEmbedding: []float32{1, 0, 0}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{fieldData: data})
	}))
	t.Cleanup(e.Close)
	return e
}

// asked is how many calls the endpoint had, and the model names and keys it was sent, comma-joined.
func (e *endpoint) asked() (calls int, models, keys string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.calls, strings.Join(e.models, ","), strings.Join(e.keys, ",")
}

// clients builds the two clients of a failover the way the configuration does: one model, dimensions and flags; the
// second with its own key and a single attempt. backoff is short so the retries do not slow the tests.
func clients(t *testing.T, primary, secondary *endpoint, primaryStatus int) (fo *Failover, told *[]string) {
	t.Helper()
	primary.status = primaryStatus
	first, err := NewOpenAI(&OpenAIConfig{BaseURL: primary.URL, APIKey: "primary-key", Model: modelTheModel, Dim: 3})
	require.NoError(t, err)
	first.backoff = time.Millisecond
	second, err := NewOpenAI(&OpenAIConfig{BaseURL: secondary.URL, APIKey: "mirror-key", Model: modelTheModel, Dim: 3, Attempts: 1})
	require.NoError(t, err)
	second.backoff = time.Millisecond
	fo = NewFailover(first, second, "mirror.example")
	told = &[]string{}
	fo.OnFallback = func(host string) { *told = append(*told, host) }
	return fo, told
}

// The primary is down: the fallback answers, with the same model and texts and under its own key, and says so by host.
func TestFailoverAnswersWhenThePrimaryIsDown(t *testing.T) {
	down := newEndpoint(t, 0)
	down.Close() // nothing listens: a connection error, retryable
	mirror := newEndpoint(t, 0)
	fo, told := clients(t, down, mirror, 0)

	vecs, err := fo.Embed(t.Context(), []string{textOne, "two"}, Query)
	require.NoError(t, err)
	require.Len(t, vecs, 2)
	assert.Equal(t, modelTheModel, fo.Name(), "the primary's model: the only one sent anywhere")
	assert.Equal(t, 3, fo.Dim())
	calls, models, keys := mirror.asked()
	assert.Equal(t, 1, calls, "the fallback is asked once")
	assert.Equal(t, modelTheModel, models)
	assert.Equal(t, "Bearer mirror-key", keys, "under its own key")
	assert.Equal(t, []string{"mirror.example"}, *told, "the log line's identifier is the host")
}

// The second endpoint is announced as it is asked — its texts went out to it whatever comes back — and said to have
// answered only when it did: a fallback that refuses the batch was asked, and the texts reached it all the same.
func TestFailoverTellsWhenTheFallbackIsAsked(t *testing.T) {
	down := newEndpoint(t, 0)
	down.Close() // nothing listens: a connection error, retryable
	mirror := newEndpoint(t, http.StatusInternalServerError)
	fo, told := clients(t, down, mirror, 0)
	var asked []string
	fo.OnAsk = func(host string) { asked = append(asked, host) }

	_, err := fo.Embed(t.Context(), []string{textOne, "two"}, Document)
	require.Error(t, err, "the fallback refused the batch")
	assert.Contains(t, err.Error(), "status 500", "the fallback's error")
	calls, _, _ := mirror.asked()
	assert.Equal(t, 1, calls, "the texts reached the fallback")
	assert.Equal(t, []string{"mirror.example"}, asked, "asked: said as the call is made, whatever comes back")
	assert.Empty(t, *told, "answered: not said of a refusal")

	// The fallback answers the next call: asked once more, and answered once.
	mirror.status = 0
	_, err = fo.Embed(t.Context(), []string{textOne}, Document)
	require.NoError(t, err)
	assert.Equal(t, []string{"mirror.example", "mirror.example"}, asked)
	assert.Equal(t, []string{"mirror.example"}, *told)

	// A primary that answers: the fallback is asked for nothing and says nothing.
	up := newEndpoint(t, 0)
	fo, told = clients(t, up, mirror, 0)
	asked = nil
	fo.OnAsk = func(host string) { asked = append(asked, host) }
	_, err = fo.Embed(t.Context(), []string{textOne}, Document)
	require.NoError(t, err)
	assert.Empty(t, asked)
	assert.Empty(t, *told)
}

// A client error from the primary is final: the error is the primary's, and the second endpoint is not asked the same impossible thing.
func TestFailoverDoesNotRetryAClientError(t *testing.T) {
	primary := newEndpoint(t, http.StatusBadRequest)
	mirror := newEndpoint(t, 0)
	fo, told := clients(t, primary, mirror, http.StatusBadRequest)

	_, err := fo.Embed(t.Context(), []string{textOne}, Document)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "status 400", "the primary's error, as it is")
	calls, _, _ := primary.asked()
	assert.Equal(t, 1, calls, "a client error is not retried at the primary either")
	calls, _, _ = mirror.asked()
	assert.Zero(t, calls, "and not elsewhere")
	assert.Empty(t, *told)
	// So for a wrong model name, a bad key, a body the endpoint refuses.
	for _, status := range []int{http.StatusUnauthorized, http.StatusNotFound, http.StatusUnprocessableEntity} {
		primary.status = status
		_, err = fo.Embed(t.Context(), []string{textOne}, Query)
		require.Error(t, err)
	}
	calls, _, _ = mirror.asked()
	assert.Zero(t, calls)
}

// A rate limit and a server error are worth a second endpoint, after the primary's own retries, which the primary still makes.
func TestFailoverAfterARateLimitOrAServerError(t *testing.T) {
	for name, status := range map[string]int{"429": http.StatusTooManyRequests, "503": http.StatusServiceUnavailable, "500": http.StatusInternalServerError} {
		primary := newEndpoint(t, status)
		mirror := newEndpoint(t, 0)
		fo, told := clients(t, primary, mirror, status)
		vecs, err := fo.Embed(t.Context(), []string{textOne}, Query)
		require.NoError(t, err, name)
		require.Len(t, vecs, 1, name)
		calls, _, _ := primary.asked()
		assert.Equal(t, 3, calls, "%s: the primary's own retries come first", name)
		calls, _, _ = mirror.asked()
		assert.Equal(t, 1, calls, name)
		assert.Equal(t, []string{"mirror.example"}, *told, name)
	}
}

// The fallback is the one more try, not a second client with its own retries: asked once, and when it fails too its error is the answer.
func TestFailoverIsOneTry(t *testing.T) {
	primary := newEndpoint(t, 503)
	mirror := newEndpoint(t, 500)
	fo, told := clients(t, primary, mirror, 503)
	_, err := fo.Embed(t.Context(), []string{textOne}, Query)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "status 500", "the fallback's error")
	calls, _, _ := primary.asked()
	assert.Equal(t, 3, calls)
	calls, _, _ = mirror.asked()
	assert.Equal(t, 1, calls, "once")
	assert.Empty(t, *told)
	// The next call starts with the primary again.
	mirror.status = 0
	_, err = fo.Embed(t.Context(), []string{textOne}, Query)
	require.NoError(t, err)
	calls, _, _ = primary.asked()
	assert.Equal(t, 6, calls, "the primary first, every call")
}

// Both endpoints are sent the same request, model, texts and dimensions, and each its own key: a mirror that served
// another model would be the only way to mix vectors, and the chunk identity catches that.
func TestFailoverSendsTheSameRequest(t *testing.T) {
	primary := newEndpoint(t, 503)
	mirror := newEndpoint(t, 0)
	fo, _ := clients(t, primary, mirror, 503)
	first := fo.primary.(*OpenAI)
	first.cfg.InputType = true
	second := fo.secondary.(*OpenAI)
	second.cfg.InputType = true
	_, err := fo.Embed(t.Context(), []string{"alpha", "beta"}, Query)
	require.NoError(t, err)
	// The primary was asked three times (a 503 is retried) and said no each time; the mirror answered.
	_, models, keys := primary.asked()
	assert.Equal(t, strings.Repeat("the-model,", 2)+modelTheModel, models)
	assert.Equal(t, strings.Repeat("Bearer primary-key,", 2)+"Bearer primary-key", keys)
	_, models, keys = mirror.asked()
	assert.Equal(t, modelTheModel, models, "the same model name at both")
	assert.Equal(t, "Bearer mirror-key", keys)
	require.NotEmpty(t, mirror.inputs)
	assert.Equal(t, primary.inputs[0], mirror.inputs[0], "the same texts at both")
	assert.Equal(t, [][]string{{"alpha", "beta"}}, mirror.inputs, "and the fallback once")
}

// Without a fallback the client is what it was: the primary's attempts, then its error; a single attempt only when configured so.
func TestNoFailoverIsToday(t *testing.T) {
	down := newEndpoint(t, 0)
	url := down.URL
	down.Close()
	p, err := NewOpenAI(&OpenAIConfig{BaseURL: url, Model: modelTheModel, Dim: 3})
	require.NoError(t, err)
	p.backoff = time.Millisecond
	assert.Equal(t, 3, p.attempts, "the default")
	_, err = p.Embed(t.Context(), []string{textOne}, Query)
	require.Error(t, err)
	assert.True(t, Retryable(err), "a connection error can change")
	once, err := NewOpenAI(&OpenAIConfig{BaseURL: url, Model: modelTheModel, Dim: 3, Attempts: 1})
	require.NoError(t, err)
	once.backoff = time.Millisecond
	assert.Equal(t, 1, once.attempts)
	// A client error is not retryable; a 200 with too few vectors is.
	assert.False(t, Retryable(errors.New("anything else")))
}
