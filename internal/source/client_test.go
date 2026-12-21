package source

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The client a source builds waits for the headers and never cuts a body: no Client.Timeout, which covers
// the reading of the body too, and a ResponseHeaderTimeout on a transport of its own.
func TestNewClientWaitsForTheHeadersAndNeverCutsABody(t *testing.T) {
	c := NewClient()
	assert.Zero(t, c.Timeout, "no Client.Timeout: the stream is bounded by its context alone")
	tr, ok := c.Transport.(*http.Transport)
	require.True(t, ok)
	assert.Equal(t, 30*time.Second, tr.ResponseHeaderTimeout)
	assert.NotSame(t, http.DefaultTransport, tr, "a clone: a setting changed on it is not the default's")
	assert.Zero(t, http.DefaultTransport.(*http.Transport).ResponseHeaderTimeout, "the default is left alone")
}
