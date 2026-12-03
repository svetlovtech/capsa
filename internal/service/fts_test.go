package service

import (
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// fourScripts puts four concepts in a bundle, each holding one distinctive
// word — in a Latin-script language, in a Cyrillic-script one, inside a run
// written without spaces, and in a right-to-left script — and returns, for a
// query, the path of the one concept that holds its word.
func fourScripts(t *testing.T, svc *Service, slug string) map[string]string {
	t.Helper()
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	for path, body := range map[string]string{
		"notes/latin":    "# Before the upgrade\n\nTake a backup of the database first.\n",
		"notes/cyrillic": "# Оновлення\n\nПеред оновленням зробіть резервну копію бази даних.\n",
		"notes/unspaced": "# 升级\n\n创建备份之前先停止服务\n",
		"notes/rtl":      "# الترقية\n\nأنشئ نسخة احتياطية قبل الترقية\n",
	} {
		_, _, err := svc.PutConcept(t.Context(), writer, slug, path, "---\ntype: Note\n---\n"+body)
		require.NoError(t, err, path)
	}
	return map[string]string{
		"backup":   "notes/latin",
		"копію":    "notes/cyrillic",
		"备份":       "notes/unspaced",
		"创建备份":     "notes/unspaced",
		"احتياطية": "notes/rtl",
	}
}

// The full-text fallback names no language: with no provider at all, a word
// in four scripts is found the same way — in fts mode, one hit, its own
// concept — and an absent word finds nothing.
func TestFullTextFallbackMatchesEveryScriptTheSameWay(t *testing.T) {
	plain, _ := newService(t, nil)
	writer := token(t, plain, store.ScopeRead, store.ScopeWrite)
	for query, path := range fourScripts(t, plain, "kb") {
		res, err := plain.Search(t.Context(), writer, &Query{Text: query, Bundle: "kb"})
		require.NoError(t, err, query)
		assert.Equal(t, "fts", res.Mode, query)
		assert.Equal(t, "no embedding provider configured", res.Fallback, query)
		require.Len(t, res.Hits, 1, "%q finds exactly its concept", query)
		assert.Equal(t, path, res.Hits[0].Path, query)
		assert.Greater(t, res.Hits[0].Score, float32(0), query)
		assert.False(t, res.LowConfidence, query)
	}
	res, err := plain.Search(t.Context(), writer, &Query{Text: "trmlpqx", Bundle: "kb"})
	require.NoError(t, err)
	assert.Empty(t, res.Hits)
	assert.False(t, res.LowConfidence, "confidence is a vector-mode signal")

	// With a key nothing is found: a sealed row has no vector in any leg,
	// and the answer says so.
	sealed, _, pool := sealedService(t, nil)
	swriter := token(t, sealed, store.ScopeRead, store.ScopeWrite)
	for query := range fourScripts(t, sealed, "sealed") {
		res, err := sealed.Search(t.Context(), swriter, &Query{Text: query, Bundle: "sealed"})
		require.NoError(t, err, query)
		assert.Equal(t, "fts", res.Mode, query)
		assert.Empty(t, res.Hits, query)
		assert.True(t, res.LowConfidence, query)
		assert.Contains(t, res.Fallback, "sealed content has no full-text index", query)
	}
	assertNoPlaintext(t, pool, "备份")
}

// Terms keeps a combining mark with its word: in the scripts written with
// vowel signs and tone marks the mark is a character of the word.
func TestTermsKeepMarksInsideWords(t *testing.T) {
	assert.Equal(t, []string{"เก็บข้อมูล", "पुनर्स्थापना", "backup", "コピー"}, Terms("เก็บข้อมูล पुनर्स्थापना backup, コピー!"))
	assert.Equal(t, []string{"create", "backup2"}, Terms("*.create backup2"))
	assert.Empty(t, Terms("a 1 ——"))
}

// The backfill needs no embeddings provider, where IndexPending stops.
func TestBackfillFTSNeedsNoProvider(t *testing.T) {
	f := newServiceFixture(t)
	plain := New(f.repo, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	writer := token(t, plain, store.ScopeRead, store.ScopeWrite)
	_, _, err := plain.PutConcept(t.Context(), writer, f.slug, "notes/han", "---\ntype: Note\n---\n# 升级\n\n创建备份之前先停止服务\n")
	require.NoError(t, err)
	// What an upgrade leaves.
	_, err = f.pool.Exec(t.Context(), `UPDATE memory_chunks SET tsv_version = 0`)
	require.NoError(t, err)
	n, err := plain.BackfillFTS(t.Context(), 10)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	n, err = plain.BackfillFTS(t.Context(), 10)
	require.NoError(t, err)
	assert.Zero(t, n)
	_, err = plain.IndexPending(t.Context(), 10)
	assert.ErrorIs(t, err, ErrNoEmbeddings)
}
