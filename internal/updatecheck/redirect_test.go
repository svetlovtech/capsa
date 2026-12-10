package updatecheck

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A redirect is not followed: the second listener stays empty, and the failure is of the class status — whoever
// built the client.
func TestACheckFollowsNoRedirect(t *testing.T) {
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		elsewhere.Add(1)
	}))
	t.Cleanup(other.Close)
	var redirects atomic.Int32
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirects.Add(1)
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(redirect.Close)

	for name, c := range map[string]*Checker{
		"the client capsa builds": New("1.0.0", true, At(redirect.URL)),
		"an injected client":      New("1.0.0", true, At(redirect.URL), WithClient(&http.Client{})),
	} {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, c.Check(t.Context()))
			assert.Equal(t, FailureStatus, c.State().Failure)
			assert.Nil(t, c.Latest())
		})
	}
	assert.Equal(t, int32(2), redirects.Load(), "one request a check, none asked for again")
	assert.Zero(t, elsewhere.Load(), "the second listener stays empty")
}
