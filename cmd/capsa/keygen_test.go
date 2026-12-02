package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// keygen needs no configuration and no database: a key is made before there
// is anything to configure, and the key it prints is one the store accepts.
func TestKeygen(t *testing.T) {
	clearSettings(t)
	code, out := runArgs(t, "keygen")
	require.Equal(t, exitOK, code, out.stderr)
	got := mustJSON(t, out)
	key, ok := got["CAPSA_CONTENT_KEY"].(string)
	require.True(t, ok, out.stdout)
	raw, err := store.ParseKey(key)
	require.NoError(t, err)
	assert.Len(t, raw, 32, "AES-256")
	box, err := store.NewBox(raw)
	require.NoError(t, err, "a real key, not a placeholder")
	assert.True(t, box.Enabled())
	assert.Contains(t, got["note"], "password manager")

	code, _ = runArgs(t, "keygen", "extra")
	assert.Equal(t, exitUsage, code)
}
