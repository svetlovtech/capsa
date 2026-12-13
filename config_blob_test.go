package capsa

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// CAPSA_FILE_MAX_MB is the store's bound. openDatabase is the one door every database of an installation goes
// through — the home, the template, a base's own — and the store it answers stores a blob at the bound whole, and
// refuses one over it by its count, before a byte is written: the error says the size and the bound.
func TestTheFileBoundIsTheStores(t *testing.T) {
	p := doorDatabase(t)
	cfg := doorConfig(p.URL)
	cfg.FileMaxMB = 1
	home, _, _, err := cfg.NewStore(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = home.Close() })
	b, err := home.UpsertBundle(t.Context(), "files", "files", "", "1", nil)
	require.NoError(t, err)
	put := func(content []byte) error {
		sum := sha256.Sum256(content)
		_, err := home.PutBlob(t.Context(), b, hex.EncodeToString(sum[:]), int64(len(content)), "application/octet-stream",
			bytes.NewReader(content), nil)
		return err
	}

	require.NoError(t, put(bytes.Repeat([]byte("a"), 1<<20)), "one megabyte: at the bound, stored")

	var tooLarge *store.BlobTooLargeError
	err = put(bytes.Repeat([]byte("a"), (1<<20)+1))
	require.ErrorAs(t, err, &tooLarge)
	assert.EqualValues(t, (1<<20)+1, tooLarge.Size)
	assert.EqualValues(t, 1<<20, tooLarge.Max)
	n, err := home.CountBlobs(t.Context())
	require.NoError(t, err)
	assert.EqualValues(t, 1, n.Count, "nothing of the refused blob was written")
	assert.EqualValues(t, 1<<20, n.Bytes)
}

// A Config built by hand names no bound: zero is the default, as a timeout's zero is, and Validate passes it — the
// setting's own zero is refused at its read (TestFileMaxConfig). Out of the bounds, a hand's value is refused alike.
func TestAConfigBuiltByHandNeedsNoFileBound(t *testing.T) {
	withDatabase(t)
	cfg, err := LoadConfig("")
	require.NoError(t, err)

	cfg.FileMaxMB = 0
	require.NoError(t, cfg.Validate())
	assert.EqualValues(t, 0, cfg.FileMaxBytes(), "zero of the bytes: the store's own default stands for it")

	for _, mb := range []int{-1, maxFileMaxMB + 1} {
		cfg.FileMaxMB = mb
		require.ErrorContains(t, cfg.Validate(), "CAPSA_FILE_MAX_MB must be from 1 to")
	}
}
