package service

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The statistics count the blobs of the databases, how many and their bytes, beside the chunks. A blob nothing cites
// stays, and the second write of one content adds no row and no byte.
func TestStatsCountBlobs(t *testing.T) {
	svc, repo, _ := faultService(t)
	st, err := svc.Stats(t.Context())
	require.NoError(t, err)
	assert.Zero(t, st.Blobs.Count, "no blob yet")
	assert.Zero(t, st.Blobs.Bytes)

	b, err := repo.UpsertBundle(t.Context(), "files", "files", "", "1", nil)
	require.NoError(t, err)
	var size int64
	for _, content := range [][]byte{bytes.Repeat([]byte("a"), 1000), bytes.Repeat([]byte("b"), 2500)} {
		sum := sha256.Sum256(content)
		for range 2 {
			_, err := repo.PutBlob(t.Context(), b, hex.EncodeToString(sum[:]), int64(len(content)), "application/octet-stream",
				bytes.NewReader(content), nil)
			require.NoError(t, err)
		}
		size += int64(len(content))
	}

	st, err = svc.Stats(t.Context())
	require.NoError(t, err)
	assert.EqualValues(t, 2, st.Blobs.Count, "two contents, each written twice")
	assert.Equal(t, size, st.Blobs.Bytes)
}
