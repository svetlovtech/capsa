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
)

// answers reports whether the server at url answers /healthz with 200.
func answers(url string) bool {
	resp, err := http.Get(url)
	if err != nil {
		return false
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// `capsa serve` runs until SIGTERM and then exits 0: what a container's
// stop does.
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
