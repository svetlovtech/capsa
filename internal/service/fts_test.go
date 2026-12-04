package service

import (
	"io"
	"log/slog"
	"strconv"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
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
		"备份":       "notes/unspaced", // two characters of the run: two terms under the tokeniser, both there
		"创建备份":     "notes/unspaced",
		"احتياطية": "notes/rtl",
	}
}

// The word search names no language: with no provider at all, a word in four
// scripts is found the same way — in fts mode, one hit, its own concept —
// and an absent word finds nothing. (Until the word search moved to pg_search
// this was the tsvector fallback's fixture: the same four scripts, another
// tokeniser — docs/eval/fts_neutral.md and docs/eval/fts_bm25.md.)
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
		assert.Greater(t, res.Hits[0].Score, float32(0), query, "a BM25 score")
		assert.False(t, res.LowConfidence, query)
	}
	res, err := plain.Search(t.Context(), writer, &Query{Text: "trmlpqx", Bundle: "kb"})
	require.NoError(t, err)
	assert.Empty(t, res.Hits)
	assert.False(t, res.LowConfidence, "confidence is a vector-mode signal")
}

// Terms keeps a combining mark with its word: in the scripts written with
// vowel signs and tone marks the mark is a character of the word.
func TestTermsKeepMarksInsideWords(t *testing.T) {
	assert.Equal(t, []string{"เก็บข้อมูล", "पुनर्स्थापना", "backup", "コピー"}, Terms("เก็บข้อมูล पुनर्स्थापना backup, コピー!"))
	assert.Equal(t, []string{"create", "backup2"}, Terms("*.create backup2"))
	assert.Empty(t, Terms("a 1 ——"))
}

// seedChunks puts single-chunk concepts in a bundle of that slug, numbered
// first to first+n-1 under "notes/", each carrying text with its number in
// it (text is a SQL format, %s the number) — straight into the tables, one
// statement each, for a fixture of thousands.
func seedChunks(t *testing.T, pool *pgxpool.Pool, slug, title string, first, n int, text string) {
	t.Helper()
	ctx := t.Context()
	var bundleID string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO memory_bundles (slug, title) VALUES ($1, $2) ON CONFLICT (slug) DO UPDATE SET title = EXCLUDED.title RETURNING id`, slug, title).Scan(&bundleID))
	// frontmatter is NOT NULL and has no default: an empty document.
	tag, err := pool.Exec(ctx, `INSERT INTO memory_concepts (bundle_id, path, type, title, body, content, content_hash, created_by, frontmatter)
		SELECT $1, 'notes/' || g, 'Note', 'note ' || g, b.text, b.text::text, md5(b.text), 'test', '{}'::jsonb
		FROM generate_series($2::int, $3::int) AS g, LATERAL (SELECT format($4, g) AS text) AS b`, bundleID, first, first+n-1, text)
	require.NoError(t, err)
	require.Equal(t, int64(n), tag.RowsAffected())
	_, err = pool.Exec(ctx, `INSERT INTO memory_chunks (concept_id, ord, heading, text)
		SELECT c.id, 0, '', c.body FROM memory_concepts c WHERE c.bundle_id = $1 AND NOT EXISTS (
			SELECT 1 FROM memory_chunks k WHERE k.concept_id = c.id)`, bundleID)
	require.NoError(t, err)
}

// The word search is BM25 over one index — the installation's, not a
// bundle's — so the bundle restriction of a token is what keeps another
// bundle's rows out of an answer, exactly as in the vector search: one
// filterSQL, both modes. Three thousand chunks carrying the query's words in
// another bundle: a token of the first bundle sees only its rows, a token of
// the decoys sees decoys, and neither needs the request to name a bundle.
// What the decoys do change is the score: the words grew common in the
// installation, and BM25 weighs them less. The statistics are the index's
// ([journal 023](../../docs/journal/023-2026-12-04-word-search-is-bm25-through-pg-search.md)):
// an installation whose bundles share vocabulary ranks each bundle a little
// flatter, and that is BM25 working as designed.
func TestWordSearchHoldsTheBundleRestrictionAgainstDecoys(t *testing.T) {
	pool := testdb.New(t)
	plain := New(store.New(pool), nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	ctx := t.Context()
	// The knowledge base: twenty concepts, one of which carries the words.
	seedChunks(t, pool, "kb", "the knowledge base", 1, 1, "Деплой идёт через ansible, заметка %s.")
	seedChunks(t, pool, "kb", "the knowledge base", 2, 19, "Заметка %s о резервном копировании и восстановлении.")
	kbToken := restrictedToken(t, plain, "kb", []string{"kb"})
	res, err := plain.Search(ctx, kbToken, &Query{Text: "деплой ansible"})
	require.NoError(t, err)
	require.Len(t, res.Hits, 1, "one concept of the knowledge base carries the words")
	assert.Equal(t, "kb", res.Hits[0].Bundle)
	before := res.Hits[0].Score
	require.Greater(t, before, float32(1), "a rare word in a small installation weighs a lot")

	// Three thousand decoys in another bundle, every one carrying the words.
	seedChunks(t, pool, "decoys", "the decoys", 1, 3000, "деплой ansible decoy %s")

	res, err = plain.Search(ctx, kbToken, &Query{Text: "деплой ansible", Limit: 50})
	require.NoError(t, err)
	require.NotEmpty(t, res.Hits)
	for _, h := range res.Hits {
		assert.Equal(t, "kb", h.Bundle, "%s: a token of the knowledge base sees none of the decoys", h.Path)
	}
	require.Len(t, res.Hits, 1)
	assert.Less(t, res.Hits[0].Score, before/10, "the words grew common in the installation: the same row, weighed less")

	res, err = plain.Search(ctx, kbToken, &Query{Text: "деплой ansible", Bundle: "kb", Limit: 50})
	require.NoError(t, err)
	for _, h := range res.Hits {
		assert.Equal(t, "kb", h.Bundle)
	}

	// A token of the decoys sees decoys, and the answer is cut to the limit.
	decoyToken := restrictedToken(t, plain, "decoys", []string{"decoys"})
	res, err = plain.Search(ctx, decoyToken, &Query{Text: "деплой ansible"})
	require.NoError(t, err)
	assert.Equal(t, "fts", res.Mode)
	require.Len(t, res.Hits, 8, "the default limit")
	for _, h := range res.Hits {
		assert.Equal(t, "decoys", h.Bundle, "and nothing of the knowledge base")
	}
	res, err = plain.Search(ctx, decoyToken, &Query{Text: "деплой ansible", Limit: 1})
	require.NoError(t, err)
	require.Len(t, res.Hits, 1)

	// Naming the other bundle is refused, as on any read: a foreign bundle
	// reads like an unknown one.
	_, err = plain.Search(ctx, decoyToken, &Query{Text: "деплой ansible", Bundle: "kb"})
	require.Error(t, err)
}

// restrictedToken mints a read token restricted to the bundles of slugs.
func restrictedToken(t *testing.T, svc *Service, name string, slugs []string) *store.Token {
	t.Helper()
	tokenSeq++
	_, tok, err := svc.CreateToken(t.Context(), "test", name+"-"+strconv.Itoa(tokenSeq), []string{store.ScopeRead}, slugs)
	require.NoError(t, err)
	return tok
}
