//go:build unix

package main

import (
	"context"
	"io"
	"net/http"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/usage"
)

// answers reports whether the server at url answers /healthz with 200. The client carries a Timeout: a
// server that takes the connection and never answers makes the call return false inside the minute, where
// without a bound it would hang until the suite's timeout ended the binary, naming no test.
func answers(url string) bool {
	resp, err := (&http.Client{Timeout: time.Minute}).Get(url)
	if err != nil {
		return false
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// `capsa serve` runs until SIGTERM and then exits 0: what a container's stop does.
func TestServeRunsUntilASignal(t *testing.T) {
	c := loadedCLI(t)
	c.cfg.HTTPAddr = closedPort(t) // a port that is free now
	c.cfg.IndexInterval = time.Hour
	health := "http://" + c.cfg.HTTPAddr + "/healthz"

	done := make(chan error, 1)
	go func() { done <- serve(context.Background(), c) }()
	require.Eventually(t, func() bool { return answers(health) },
		10*time.Second, 20*time.Millisecond, "the server comes up and answers /healthz")

	require.NoError(t, syscall.Kill(os.Getpid(), syscall.SIGTERM))
	select {
	case err := <-done:
		require.NoError(t, err, "a signal is a clean stop")
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not stop on SIGTERM")
	}
	assert.False(t, answers(health), "the listener is gone")
}

// A server stopped by the context's cancel ends as a shutdown does: the meter's last flush goes through the store,
// which stays open until after it. The store is the cli's: open when serve has returned, closed at the command's
// end. One call is reported as the server answers and the stop follows at once, so the meter's close is the flush
// that writes it, sooner than the runner's: through a closed store it writes nothing and the row is held again.
func TestServeFlushesTheMeterBeforeTheStoreCloses(t *testing.T) {
	c := loadedCLI(t)
	c.cfg.HTTPAddr = closedPort(t)
	c.cfg.IndexInterval = time.Hour
	health := "http://" + c.cfg.HTTPAddr + "/healthz"

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- serve(ctx, c) }()
	require.Eventually(t, func() bool { return answers(health) },
		10*time.Second, 20*time.Millisecond, "the server comes up and answers /healthz")
	c.cfg.Meter.Report(usage.Call{Role: usage.RoleEmbeddings, Kind: usage.KindQuery, Model: "test-model", Host: "provider.invalid"})
	rows, calls := c.cfg.Meter.Held()
	require.Equal(t, int64(1), rows, "the call is held: the stop comes with one row in the meter")
	require.Equal(t, int64(1), calls)
	cancel()
	select {
	case err := <-done:
		require.NoError(t, err, "the context's cancel is a clean stop")
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not stop on the context's cancel")
	}
	assert.False(t, answers(health), "the listener is gone")
	require.NotNil(t, c.st, "the server's store is the cli's")
	require.NoError(t, c.st.Ping(t.Context()), "open once serve has returned: the cli closes it, not the server")
	c.close() // what the root runs at a command's end

	assert.Error(t, c.st.Ping(t.Context()), "closed at the command's end")
	rows, calls = c.cfg.Meter.Held()
	assert.Zero(t, rows, "the last flush wrote through the store: no row is held again")
	assert.Zero(t, calls)
}
