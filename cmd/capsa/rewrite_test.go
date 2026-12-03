package main

import (
	"crypto/sha256"
	"encoding/base64"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// contentKey is a base64 content key of the bytes of s.
func contentKey(s string) string {
	sum := sha256.Sum256([]byte(s))
	return base64.StdEncoding.EncodeToString(sum[:])
}

// encrypt and decrypt say what they would change and exit 1 without --yes;
// --dry-run exits 0; --yes rewrites. A key that does not open the stored
// content stops them before anything is written.
func TestEncryptDecryptCommands(t *testing.T) {
	clearSettings(t)
	smoke := smokeBundle(t)
	scratch(t)
	code, out := runArgs(t, "import", "--dir", smoke, "--slug", "smoke", "--index=false")
	require.Equal(t, exitOK, code, out.stderr)

	// Plaintext rows, no key.
	code, out = runArgs(t, "encrypt", "--dry-run")
	require.Equal(t, exitOK, code, out.stderr)
	got := mustJSON(t, out)
	assert.Equal(t, true, got["dry_run"])
	assert.Equal(t, "encrypt", got["operation"])
	assert.Greater(t, got["values_to_change"], float64(0))
	assert.EqualValues(t, 0, got["sealed_values"])
	assert.Contains(t, got["note"], "rerun with --yes to seal them")

	code, out = runArgs(t, "encrypt")
	assert.Equal(t, exitFail, code, "asked for a rewrite without --yes: a script must notice")
	assert.Equal(t, true, mustJSON(t, out)["dry_run"], "the count is still printed")
	assert.Contains(t, out.stderr, "encrypt changed nothing: rerun with --yes to seal them")

	code, out = runArgs(t, "decrypt", "--yes")
	require.Equal(t, exitOK, code, out.stderr)
	assert.EqualValues(t, 0, mustJSON(t, out)["values_changed"], "nothing is sealed: nothing to open")

	// With the key.
	t.Setenv("CAPSA_CONTENT_KEY", contentKey("cli key"))
	code, out = runArgs(t, "encrypt", "--yes")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Greater(t, mustJSON(t, out)["values_changed"], float64(0))
	code, out = runArgs(t, "encrypt", "--dry-run")
	require.Equal(t, exitOK, code, out.stderr)
	assert.EqualValues(t, 0, mustJSON(t, out)["values_to_change"], "re-running finds nothing left")
	code, _ = runArgs(t, "encrypt")
	assert.Equal(t, exitFail, code, "even with nothing to change, the flag is required")

	// Sealed content without a key stops both commands before a count.
	t.Setenv("CAPSA_CONTENT_KEY", "")
	code, out = runArgs(t, "encrypt", "--dry-run")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "encrypt refused:")
	assert.Contains(t, out.stderr, "no content key is configured")
	assert.Empty(t, out.stdout)
	code, out = runArgs(t, "decrypt", "--yes")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "decrypt refused:")

	// A key that did not seal the content is refused as well.
	t.Setenv("CAPSA_CONTENT_KEY", contentKey("another key"))
	code, out = runArgs(t, "decrypt", "--yes")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "decrypt refused:")
	assert.Contains(t, out.stderr, "does not open")

	t.Setenv("CAPSA_CONTENT_KEY", contentKey("cli key"))
	code, out = runArgs(t, "decrypt", "--yes")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Greater(t, mustJSON(t, out)["values_changed"], float64(0))
	assert.Contains(t, mustJSON(t, out)["next"], "remove CAPSA_CONTENT_KEY and CAPSA_CONTENT_KEY_FILE", "turning encryption off is the decrypt and then the key gone")
	code, out = runArgs(t, "decrypt")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "decrypt changed nothing: rerun with --yes to put plaintext back into every sealed row")
	code, out = runArgs(t, "decrypt", "--dry-run")
	require.Equal(t, exitOK, code, out.stderr)
	assert.EqualValues(t, 0, mustJSON(t, out)["values_to_change"])
}

func TestVerb(t *testing.T) {
	assert.Equal(t, "seal them", verb(true))
	assert.Equal(t, "put plaintext back into every sealed row", verb(false))
}
