package main

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A readiness probe that is answered with a redirect fails: the probe follows no Location, and nothing reaches the
// second listener.
func TestReadinessProbeFollowsNoRedirect(t *testing.T) {
	clearSettings(t)
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		elsewhere.Add(1)
	}))
	t.Cleanup(other.Close)
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/readyz", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(redirect.Close)

	err := readinessCheck(redirect.Listener.Addr().String())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "readiness check failed: status 307")
	assert.Zero(t, elsewhere.Load(), "the second listener stays empty")
}
