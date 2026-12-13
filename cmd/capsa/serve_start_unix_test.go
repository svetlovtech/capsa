//go:build unix

package main

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The system tells a process by its start: this one's is read twice alike, and a pid no process has is an
// error. This runs on every system the build names, macOS among them.
func TestProcStartOfThisProcess(t *testing.T) {
	first, err := procStart(os.Getpid())
	require.NoError(t, err)
	assert.Greater(t, first, 0)
	again, err := procStart(os.Getpid())
	require.NoError(t, err)
	assert.Equal(t, first, again)

	_, err = procStart(2147483647)
	assert.Error(t, err, "a pid above every system's last")
}
