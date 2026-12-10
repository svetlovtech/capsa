package helixdb

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	helix "github.com/helixdb/helix-db/sdks/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A redirect from the server is not followed, on the SDK's route and on the client's own: the statement and its
// values reach the server named and no other, so the second listener stays empty.
func TestAClientFollowsNoRedirect(t *testing.T) {
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body) // whatever reached it is read here and dropped; nothing should
		elsewhere.Add(1)
	}))
	t.Cleanup(other.Close)
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(redirect.Close)

	for name, c := range map[string]*Client{
		"the client capsa builds": newClient(t, redirect.URL),
		"an injected client":      newClient(t, redirect.URL, WithHTTPClient(&http.Client{})),
	} {
		t.Run(name, func(t *testing.T) {
			t.Cleanup(func() { _ = c.Close() })

			_, err := c.Diagnostics(t.Context())
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrUnreachable)
			assert.Contains(t, err.Error(), "answered 307")

			_, err = c.Ensure(t.Context(), 3)
			require.Error(t, err)
		})
	}
	assert.Zero(t, elsewhere.Load(), "the second listener stays empty")
}

func newClient(t *testing.T, url string, opts ...Option) *Client {
	t.Helper()
	c, err := New(url, opts...)
	require.NoError(t, err)
	return c
}

// Go's own transport error carries the address whole, a key in its user info included. capsa's names the class.
func TestATransportFailureNamesItsClassAndNoAddress(t *testing.T) {
	refused := closedPort(t)
	c, err := New("http://user:" + marker + "@" + refused)
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Close() })

	_, err = c.Reach(t.Context())
	require.Error(t, err)
	assert.Equal(t, "helixdb: GET /healthz: transport error", err.Error())

	// The statement routes too: the address reaches no error and no log line.
	err = c.Exec(t.Context(), helix.ReadQuery("nothing").Returning(), nil)
	require.Error(t, err)
	assert.Equal(t, "helixdb: transport error", err.Error())
	assert.Empty(t, CodeOf(err), "not the server's own answer")
	_, err = c.Cypher(t.Context(), "probe", "MATCH (c:Concept) RETURN c", nil)
	require.Error(t, err)
	assert.Equal(t, "helixdb: probe: transport error", err.Error())
}

// marker stands for what must never leave the server: the key in the address's user info.
const marker = "MARKER-what-was-sent"

// closedPort is a loopback address nothing listens on.
func closedPort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := l.Addr().String()
	require.NoError(t, l.Close())
	return addr
}
