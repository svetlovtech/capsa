package embed

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// marker stands for what must never leave the endpoint: a text that was sent, a key.
const marker = "MARKER-what-was-sent"

// secondListener counts what reaches it: nothing should, since no redirect is followed.
func secondListener(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		hits.Add(1)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

// counting is a provider that counts its calls: the mirror, asked or not.
type counting struct {
	Provider
	calls atomic.Int32
}

func (c *counting) Embed(ctx context.Context, texts []string, kind Kind) ([][]float32, error) {
	c.calls.Add(1)
	return c.Provider.Embed(ctx, texts, kind)
}

// A provider that answers 400 with what it was sent, the key among it: the error names the status and no byte of it.
func TestAnEchoedAnswerIsNotInTheError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(r.Header.Get("Authorization") + string(body)))
	}))
	t.Cleanup(srv.Close)
	p, err := NewOpenAI(&OpenAIConfig{BaseURL: srv.URL, APIKey: marker + "-key", Model: "m", Dim: 3, Attempts: 1})
	require.NoError(t, err)

	_, err = p.Embed(t.Context(), []string{marker}, Query)
	require.Error(t, err)
	assert.Equal(t, "embed 0..1 of 1 with m: embeddings API status 400", err.Error())
	assert.Equal(t, ClassRefused, Classify(err))
}

// A 200 that capsa cannot use is capsa's own sentence: a byte of the answer is not in it.
func TestAnUnusableAnswerIsNotInTheError(t *testing.T) {
	for name, answer := range map[string]string{
		"does not parse":    `{"data":[{"index":0,"embedding":"` + marker + `"}]}`,
		"an error in a 200": `{"error":{"message":"` + marker + `"}}`,
		"cut JSON":          `{"data":[{"index":0,"embedding":[1,` + marker,
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(answer))
			}))
			t.Cleanup(srv.Close)
			p, err := NewOpenAI(&OpenAIConfig{BaseURL: srv.URL, Model: "m", Dim: 3, Attempts: 1})
			require.NoError(t, err)
			p.backoff = time.Millisecond

			_, err = p.Embed(t.Context(), []string{marker}, Query)
			require.Error(t, err)
			assert.NotContains(t, err.Error(), marker)
		})
	}
}

// An endpoint that answers with a redirect is a refused one: the Location is never followed, so the texts and the key
// reach no second listener — the same host name on another port here, where both would have gone. No retry, and the
// mirror is not asked.
func TestARedirectIsNotFollowed(t *testing.T) {
	other, elsewhere := secondListener(t)
	var redirects atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		redirects.Add(1)
		http.Redirect(w, r, other.URL+r.URL.Path+"?"+marker, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(srv.Close)
	p, err := NewOpenAI(&OpenAIConfig{BaseURL: srv.URL, APIKey: marker + "-key", Model: "m", Dim: 3, Attempts: 1})
	require.NoError(t, err)

	_, err = p.Embed(t.Context(), []string{marker}, Query)
	require.Error(t, err)
	assert.Equal(t, "embed 0..1 of 1 with m: embeddings API status 307", err.Error())
	assert.Equal(t, int32(1), redirects.Load(), "a redirect is final: not asked for again")
	assert.Zero(t, elsewhere.Load(), "the second listener stays empty")

	mirror := &counting{Provider: NewFake(3)}
	_, err = NewFailover(p, mirror, "m").Embed(t.Context(), []string{marker}, Query)
	require.Error(t, err)
	assert.Zero(t, mirror.calls.Load(), "the mirror is not asked")
	assert.Zero(t, elsewhere.Load(), "the second listener still stays empty")
}

// An injected client follows no redirect either.
func TestAnInjectedClientFollowsNoRedirect(t *testing.T) {
	other, elsewhere := secondListener(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(srv.Close)
	p, err := NewOpenAI(&OpenAIConfig{BaseURL: srv.URL, Model: "m", Dim: 3, Attempts: 1, Client: &http.Client{Timeout: time.Second}})
	require.NoError(t, err)

	_, err = p.Embed(t.Context(), []string{marker}, Query)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "status 307")
	assert.Zero(t, elsewhere.Load())
}

// Go's own transport error carries the address whole, a key in its user info included. capsa's names the class.
func TestATransportFailureNamesItsClassAndNoAddress(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	refused := l.Addr().String()
	require.NoError(t, l.Close()) // closed: nothing listens, so the connection is refused

	p, err := NewOpenAI(&OpenAIConfig{BaseURL: "http://user:" + marker + "@" + refused + "/" + marker, Model: "m", Dim: 3, Attempts: 1})
	require.NoError(t, err)

	_, err = p.Embed(t.Context(), []string{marker}, Query)
	require.Error(t, err)
	assert.Equal(t, "embed 0..1 of 1 with m: embeddings API: transport error", err.Error())
	assert.Equal(t, ClassUnreachable, Classify(err))
}

// A transport error keeps its cause: errors.As reaches what the client returned, so a caller tells a
// certificate no trusted root signed from a connection refused — the first is an image without the root
// certificates. The message stays a class: neither the address nor the cause is in it.
func TestATransportFailureKeepsItsCause(t *testing.T) {
	t.Run("a certificate no trusted root signed", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {}))
		t.Cleanup(srv.Close)
		// The client trusts another root than the server's test one: the machine's own store, and where the
		// machine has none an empty pool, which trusts nobody — the same answer either way.
		roots, err := x509.SystemCertPool()
		if err != nil {
			roots = x509.NewCertPool()
		}
		client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}}
		p, err := NewOpenAI(&OpenAIConfig{BaseURL: srv.URL, Model: "m", Dim: 3, Attempts: 1, Client: client})
		require.NoError(t, err)

		_, err = p.Embed(t.Context(), []string{marker}, Query)
		require.Error(t, err)
		assert.Equal(t, "embed 0..1 of 1 with m: embeddings API: transport error", err.Error())
		assert.Equal(t, ClassUnreachable, Classify(err))
		require.ErrorAs(t, err, &x509.UnknownAuthorityError{}, "the cause the client returned is reached through the transport error")
	})

	t.Run("a listener that refuses", func(t *testing.T) {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		refused := l.Addr().String()
		require.NoError(t, l.Close()) // closed: nothing listens, so the connection is refused
		p, err := NewOpenAI(&OpenAIConfig{BaseURL: "http://" + refused + "/", Model: "m", Dim: 3, Attempts: 1})
		require.NoError(t, err)

		_, err = p.Embed(t.Context(), []string{marker}, Query)
		require.Error(t, err)
		assert.Equal(t, ClassUnreachable, Classify(err))
		var dial *net.OpError
		require.ErrorAs(t, err, &dial, "the client's own error is reached through the transport error")
		assert.Equal(t, "dial", dial.Op)
	})
}

// An exchange that runs out of its time is the class timeout. The stub answers later than the client's bound; the
// assertion is the class and never a duration.
func TestATimeoutNamesItsClass(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		time.Sleep(200 * time.Millisecond) // longer than the client's bound, whatever the machine
	}))
	t.Cleanup(srv.Close)
	p, err := NewOpenAI(&OpenAIConfig{BaseURL: srv.URL, APIKey: marker, Model: "m", Dim: 3, Attempts: 1, Timeout: 50 * time.Millisecond})
	require.NoError(t, err)

	_, err = p.Embed(t.Context(), []string{marker}, Query)
	require.Error(t, err)
	assert.Equal(t, "embed 0..1 of 1 with m: embeddings API: timeout", err.Error())
	assert.Equal(t, ClassTimeout, Classify(err))
}
