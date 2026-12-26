package rerank

import (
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

// marker stands for what must never leave the endpoint: the query, a text, the key.
const marker = "MARKER-what-was-sent"

// echoing answers with what it was sent: the body, the bearer token and the x-api-key, on the status asked.
func echoing(status int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(r.Header.Get("Authorization") + r.Header.Get("x-api-key") + string(body)))
	}
}

// A provider that answers 400 with what it was sent, the key among it: the error names the status and no byte of it.
func TestAnEchoedAnswerIsNotInTheError(t *testing.T) {
	srv := httptest.NewServer(echoing(http.StatusBadRequest))
	t.Cleanup(srv.Close)
	for name, cfg := range map[string]*Config{
		"generic": {BaseURL: srv.URL + "/v1", APIKey: marker, Model: "m", API: APIGeneric},
		"voyage":  {BaseURL: srv.URL + "/v1", APIKey: marker, Model: "m", API: APIVoyage},
		"cohere":  {BaseURL: srv.URL + "/v1", APIKey: marker, Model: "m", API: APICohere},
	} {
		t.Run(name, func(t *testing.T) {
			p, err := New(cfg)
			require.NoError(t, err)

			_, err = p.Rerank(t.Context(), marker, []string{marker})
			require.Error(t, err)
			assert.Equal(t, "rerank: status 400", err.Error())
		})
	}
}

// A 200 that capsa cannot read is capsa's own sentence: a byte of the answer is not in it.
func TestAnUnreadableAnswerIsNotInTheError(t *testing.T) {
	for name, reply := range map[string]string{
		"malformed": `{"data":[{"index":0,"score":` + marker,
		"no scores": `{"data":[{"score":` + marker + `}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(reply))
			}))
			t.Cleanup(srv.Close)
			p, err := New(&Config{BaseURL: srv.URL + "/v1", Model: "m"})
			require.NoError(t, err)

			_, err = p.Rerank(t.Context(), marker, []string{marker})
			require.Error(t, err)
			assert.NotContains(t, err.Error(), marker)
		})
	}
}

// An endpoint that answers with a redirect is a refused one: the Location is never followed, so the query, the texts
// and the key — the Voyage's included, which Go would carry to another host name — reach no second listener.
func TestARedirectIsNotFollowed(t *testing.T) {
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		elsewhere.Add(1)
	}))
	t.Cleanup(other.Close)
	var redirects atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		redirects.Add(1)
		http.Redirect(w, r, other.URL+r.URL.Path+"?"+marker, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(srv.Close)
	for name, cfg := range map[string]*Config{
		"generic": {BaseURL: srv.URL + "/v1", APIKey: marker, Model: "m", API: APIGeneric},
		"voyage":  {BaseURL: srv.URL + "/v1", APIKey: marker, Model: "m", API: APIVoyage},
	} {
		t.Run(name, func(t *testing.T) {
			p, err := New(cfg)
			require.NoError(t, err)

			_, err = p.Rerank(t.Context(), marker, []string{marker})
			require.Error(t, err)
			assert.Equal(t, "rerank: status 307", err.Error())
		})
	}
	assert.Equal(t, int32(2), redirects.Load(), "one answer per shape, none asked for again")
	assert.Zero(t, elsewhere.Load(), "the second listener stays empty")
}

// Go's own transport error carries the address whole, a key in its user info included. capsa's names the class.
func TestATransportFailureNamesItsClassAndNoAddress(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	refused := l.Addr().String()
	require.NoError(t, l.Close()) // closed: nothing listens, so the connection is refused

	p, err := New(&Config{BaseURL: "http://user:" + marker + "@" + refused + "/" + marker, Model: "m"})
	require.NoError(t, err)

	_, err = p.Rerank(t.Context(), marker, []string{marker})
	require.Error(t, err)
	assert.Equal(t, "rerank: transport error", err.Error())
}

// An exchange that runs out of its time is the class timeout. The stub never answers before the
// client's bound; the assertion is the class and never a duration.
func TestATimeoutNamesItsClass(t *testing.T) {
	held := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		<-held
	}))
	t.Cleanup(func() {
		close(held)
		srv.CloseClientConnections()
		srv.Close()
	})
	p, err := New(&Config{BaseURL: srv.URL + "/v1", Model: "m", Timeout: 50 * time.Millisecond})
	require.NoError(t, err)

	_, err = p.Rerank(t.Context(), marker, []string{marker})
	require.Error(t, err)
	assert.Equal(t, "rerank: timeout", err.Error())
}
