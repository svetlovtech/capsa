package storetest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// theHashesCited: what a row of the database cites in the file store is answered by one statement — an asset's
// hash and a Document's source moved to the store, each once and in the order of the hashes, and neither a source
// still in the column nor a hash nothing names; an empty list is an empty answer. A base's own hashes are its
// rows' alone, and a hash of another base is cited there and here alike.
//
//nolint:thelper // a case of the suite, run as the body of its own subtest
func theHashesCitedAreAnswered(t *testing.T, newStore factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	other := seedBundle(t, r, "other")
	for _, base := range []*store.Bundle{b, other} {
		_, err := r.UpsertConceptIn(ctx, assetConcept(base.ID, "notes/one", "a"), base, "tok",
			store.WriteOptions{Asset: upload("notes/one", assetSum(1), 1, store.AssetRead)})
		require.NoError(t, err)
	}
	_, err := r.UpsertConceptIn(ctx, assetConcept(b.ID, "notes/two", "b"), b, "tok",
		store.WriteOptions{Asset: upload("notes/two", assetSum(2), 2, store.AssetRead)})
	require.NoError(t, err)
	// A source still in the column cites nothing in the file store; one written under a file store does.
	_, err = r.PutBlob(ctx, b, blobSum("abcd"), 4, "text/plain", strings.NewReader("abcd"), nil)
	require.NoError(t, err)
	files := &memoryFiles{held: map[string]string{}}
	r.SetFileStore(files)
	t.Cleanup(func() { r.SetFileStore(nil) })
	_, err = r.PutBlob(ctx, b, blobSum("abc"), 3, "text/plain", strings.NewReader("abc"), nil)
	require.NoError(t, err)

	cited, err := r.CitedHashes(ctx, []string{assetSum(9), blobSum("abc"), assetSum(1), blobSum("abcd")})
	require.NoError(t, err)
	assert.Equal(t, sortedSums(assetSum(1), blobSum("abc")), cited, "the asset's and the moved source's, and neither the column's nor an unknown one's")

	cited, err = r.CitedHashes(ctx, nil)
	require.NoError(t, err)
	assert.Empty(t, cited, "an empty list is an empty answer")

	all, err := r.HashesOfBase(ctx, b)
	require.NoError(t, err)
	assert.Equal(t, sortedSums(assetSum(1), assetSum(2), blobSum("abc")), all, "every hash the base's rows cite, in the file store alone")
	all, err = r.HashesOfBase(ctx, other)
	require.NoError(t, err)
	assert.Equal(t, []string{assetSum(1)}, all, "the other base's: the hash it shares and nothing more")
}

// blobSum is the SHA-256 of a source's bytes, as a blob's write checks it.
func blobSum(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// sortedSums is the hashes in the order the store answers them.
func sortedSums(sums ...string) []string { return slices.Sorted(slices.Values(sums)) }

// memoryFiles is a file store of the tests: what was put is held by its hash.
type memoryFiles struct {
	held map[string]string
}

func (m *memoryFiles) Put(_ context.Context, sum string, _ int64, r io.Reader) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return fmt.Errorf("read the stream: %w", err)
	}
	m.held[sum] = string(b)
	return nil
}

func (m *memoryFiles) Open(_ context.Context, sum string) (io.ReadCloser, error) {
	b, ok := m.held[sum]
	if !ok {
		return nil, store.ErrNotFound
	}
	return io.NopCloser(strings.NewReader(b)), nil
}

func (m *memoryFiles) Stat(_ context.Context, sum string) (int64, error) {
	b, ok := m.held[sum]
	if !ok {
		return 0, store.ErrNotFound
	}
	return int64(len(b)), nil
}

func (m *memoryFiles) Delete(_ context.Context, sum string) error {
	if _, ok := m.held[sum]; !ok {
		return store.ErrNotFound
	}
	delete(m.held, sum)
	return nil
}

var _ store.BlobFileStore = (*memoryFiles)(nil)
