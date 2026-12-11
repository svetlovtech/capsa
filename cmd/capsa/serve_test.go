package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// readinessProbePrefix is what a failed probe's error starts with.
const readinessProbePrefix = "readiness probe:"

func TestReadinessCheck(t *testing.T) {
	clearSettings(t)
	closed := closedPort(t)
	_, port, err := net.SplitHostPort(closed)
	require.NoError(t, err)

	// The address of the configuration is a host:port; only loopback is probed.
	tests := []struct {
		name string
		addr string
		want string
	}{
		{"not loopback", "db.internal:8116", "must target localhost: db.internal"},
		{"a name that is no address", "bogus", "must target localhost: bogus"},
		{"a port that is not one", "127.0.0.1:99999", "invalid port"},
		{"a control character", "127.0.0.1:8116\t", "invalid readiness address"},
		{"nothing listens", closed, readinessProbePrefix},
		{"a wildcard bind is reached on loopback", ":" + port, readinessProbePrefix},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := readinessCheck(tt.addr)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
		})
	}

	// READINESS_ADDR is a URL, validated the same way before anything is probed.
	urls := []struct {
		name, url, want string
	}{
		{"another scheme", "ftp://127.0.0.1/readyz", "must use http or https scheme"},
		{"not loopback", "http://db.internal/readyz", "must target localhost: db.internal"},
		{"nothing listens", "http://" + closed + "/healthz", readinessProbePrefix},
	}
	for _, tt := range urls {
		t.Run("READINESS_ADDR: "+tt.name, func(t *testing.T) {
			t.Setenv("READINESS_ADDR", tt.url)
			err := readinessCheck(addrLoopback8116)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
		})
	}
}

// The probe's own failure is a class, and the address is in none of it: READINESS_ADDR may hold a path, a query
// or a user name.
func TestReadinessProbeNamesAClassAndNoAddress(t *testing.T) {
	clearSettings(t)
	t.Setenv("READINESS_ADDR", "http://"+closedPort(t)+"/MARKER-what-was-sent?q=MARKER-what-was-sent")

	err := readinessCheck(addrLoopback8116)

	assert.Equal(t, "readiness probe: transport error", err.Error())
}

// The class keeps the cause: a caller that asks errors.Is or errors.As of a failed probe is answered as before the
// class was named, and the text stays the class alone.
func TestReadinessProbeClassKeepsItsCause(t *testing.T) {
	clearSettings(t)
	t.Setenv("READINESS_ADDR", "http://"+closedPort(t)+"/readyz")

	err := readinessCheck(addrLoopback8116)

	assert.Equal(t, "readiness probe: transport error", err.Error())
	var opErr *net.OpError
	assert.ErrorAs(t, err, &opErr, "the exchange's own error stays in the chain")

	// A deadline is asked of probeClass alone: no test waits a timeout out.
	slow := probeClass(context.DeadlineExceeded)
	assert.Equal(t, "timeout", slow.Error())
	assert.ErrorIs(t, slow, context.DeadlineExceeded)
}

// The healthcheck follows the server's answer: 200 is ready, anything else is not.
func TestReadyCommand(t *testing.T) {
	clearSettings(t)
	var status atomic.Int32
	status.Store(http.StatusOK)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(int(status.Load()))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("READINESS_ADDR", srv.URL+"/readyz")
	t.Setenv(envDatabaseURL, "postgres://capsa@127.0.0.1:5432/capsa") // the configuration is validated before any command

	code, out := runArgs(t, "ready")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, "ok\n", out.stdout)

	status.Store(http.StatusServiceUnavailable)
	code, out = runArgs(t, "ready")
	assert.Equal(t, exitFail, code)
	assert.Empty(t, out.stdout)
	assert.Contains(t, out.stderr, "ready: readiness check failed: status 503")

	code, _ = runArgs(t, "ready", argExtra)
	assert.Equal(t, exitUsage, code)
}

// The server's failure is the command's: an address it cannot listen on ends
// `capsa serve` with exit 1, after the line about the console's loopback is written.
func TestServeCommandFailsOnItsAddress(t *testing.T) {
	clearSettings(t)
	scratch(t) // the database is ready first: the failure below is the address's
	t.Setenv(envHTTPAddr, "bogus")
	code, out := runArgs(t, "serve")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "error: serve:")
	assert.Empty(t, out.stdout)
	line := "capsa: the console and the login answer a loopback peer under a loopback name alone"
	if i, j := strings.Index(out.stderr, line), strings.Index(out.stderr, "error: serve:"); assert.NotEqual(t, -1, i, out.stderr) {
		assert.Less(t, i, j, "read before the failure to listen")
	}
	assert.Contains(t, out.stderr, " addr=bogus")
	assert.Contains(t, out.stderr, "the console and the login answer a loopback peer under a loopback name alone")
}
