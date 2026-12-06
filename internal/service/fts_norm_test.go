package service

import (
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/store"
)

// The pass over the chunks a write left without `text_norm` — the word
// search's normalisation (CAPSA_FTS_NORM) turned on after them. Off, it does
// nothing and writes nothing; on, it makes the property page by page behind
// a cursor and answers how many it made; a second pass finds nothing left.
func TestNormalisedWordsPass(t *testing.T) {
	svc, repo := newService(t, embed.NewFake(store.VectorDim))
	seedMany(t, svc, 5)
	n, err := svc.NormalisedWordsPass(t.Context(), 2)
	require.NoError(t, err)
	assert.Zero(t, n, "off: the setting is not on this service")
	assert.Equal(t, 5, chunksWithoutNorm(t, repo), "off: nothing was written")

	on := New(repo, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{NormalisedWords: true})
	n, err = on.NormalisedWordsPass(t.Context(), 2)
	require.NoError(t, err)
	assert.Equal(t, 5, n, "pages of two: two, two and one")
	assert.Zero(t, chunksWithoutNorm(t, repo))
	n, err = on.NormalisedWordsPass(t.Context(), 2)
	require.NoError(t, err)
	assert.Zero(t, n, "nothing left")
	// A page of nothing is the default's.
	n, err = on.NormalisedWordsPass(t.Context(), 0)
	require.NoError(t, err)
	assert.Zero(t, n)
}

// chunksWithoutNorm counts the graph's chunks that carry no `text_norm`.
func chunksWithoutNorm(t *testing.T, repo *store.Repo) int {
	t.Helper()
	rows, err := repo.Rows(t.Context(), store.NewPage(helixdb.LabelChunk).Asc("$id").Limit(50).Props(store.PropTextNorm))
	require.NoError(t, err)
	n := 0
	for i := range rows {
		require.NoError(t, rows[i].Err())
		if !rows[i].Has(store.PropTextNorm) {
			n++
		}
	}
	return n
}
