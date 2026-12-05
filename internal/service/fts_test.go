package service

import (
	"crypto/rand"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// fourScripts puts four concepts in a bundle, each holding one distinctive
// word — in a Latin-script language, in a Cyrillic-script one, in a run
// written without spaces, and in a right-to-left script — and returns the
// word or run each is to be found by. The engine's rule for the unspaced
// one (docs/helixdb.md §5): a run of Han characters is one term, so no part
// of it is a word, and only the whole run is found.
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
		"backup":      "notes/latin",
		"копію":       "notes/cyrillic",
		"备份":          "",               // a run of Han is one term: no part of it is a word
		"创建备份":        "",               // and no middle of it either
		"创建备份之前先停止服务": "notes/unspaced", // the whole run is the one term there is
		"احتياطية":    "notes/rtl",
	}
}

// The word search names no language: with no provider at all, a word in
// three scripts is found the same way — in fts mode, one hit, its own
// concept — an absent word finds nothing, and the engine's tokeniser decides
// what a word is: a run of Han characters is one term, and no part of the
// run finds the note that holds it.
func TestFullTextFallbackMatchesEveryScriptTheSameWay(t *testing.T) {
	plain, _ := newService(t, nil)
	writer := token(t, plain, store.ScopeRead, store.ScopeWrite)
	for query, path := range fourScripts(t, plain, "kb") {
		res, err := plain.Search(t.Context(), writer, &Query{Text: query, Bundle: "kb"})
		require.NoError(t, err, query)
		assert.Equal(t, "fts", res.Mode, query)
		assert.Equal(t, "no embedding provider configured", res.Fallback, query)
		if path == "" {
			assert.Empty(t, res.Hits, "%q is no term of the index: a run of Han is found whole, not in parts", query)
			continue
		}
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

// seedUUID is a bundle id for the fixture's own bundle: a uuid of the shape
// the writes mint (internal/store's newUUID is theirs).
func seedUUID(t *testing.T) string {
	t.Helper()
	var b [16]byte
	_, err := rand.Read(b[:])
	require.NoError(t, err)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// seedBatch is how many concepts one seedChunks statement makes: a row is a
// concept and its one chunk and the edge between them, and the text index's
// queued work is a batch's to hold (docs/helixdb.md §4).
const seedBatch = 500

// seedChunks puts single-chunk concepts in a bundle of that slug, numbered
// first to first+n-1 under "notes/", each carrying text with its number in
// it (text is a format string, %s the number) — straight onto the graph,
// one UNWIND statement per batch of seedBatch, for a fixture of thousands.
// What they carry is what the search reads of a concept and a chunk: the
// key, the bundle, the current status, and the chunk's text under
// HAS_CHUNK. No bundle edge, no version, no audit row: a fixture, not a
// write.
func seedChunks(t *testing.T, client *helixdb.Client, slug, title string, first, n int, text string) {
	t.Helper()
	ctx := t.Context()
	// The bundle is looked up, and made when it is not there: the helper is
	// called again for a bundle it made before, and there is no MERGE.
	var bundleID string
	res, err := client.Cypher(ctx, "seed_bundle", "MATCH (b:Bundle {slug: $slug}) RETURN b.id AS id", map[string]any{"slug": slug})
	require.NoError(t, err)
	if len(res.Rows) == 0 {
		bundleID = seedUUID(t)
		_, err = client.Cypher(ctx, "seed_bundle_made",
			"CREATE (b:Bundle {id: $id, slug: $slug, title: $title, okf_version: '0.3', created_at: timestamp(), updated_at: timestamp()})",
			map[string]any{"id": bundleID, "slug": slug, "title": title})
		require.NoError(t, err)
	} else {
		id, ok := res.Rows[0][0].(string)
		require.True(t, ok, "the bundle's id came back as %T", res.Rows[0][0])
		require.NotEmpty(t, id)
		bundleID = id
	}
	for lo := 0; lo < n; lo += seedBatch {
		hi := min(lo+seedBatch, n)
		rows := make([]map[string]any, 0, hi-lo)
		for i := first + lo; i < first+hi; i++ {
			path := "notes/" + strconv.Itoa(i)
			body := fmt.Sprintf(text, i)
			rows = append(rows, map[string]any{
				"key": slug + "/" + path, "bundle": slug, "path": path,
				"title": "note " + strconv.Itoa(i), "text": body,
			})
		}
		_, err = client.Cypher(ctx, "seed_chunks",
			"UNWIND $rows AS r "+
				"CREATE (c:Concept {key: r.key, bundle: r.bundle, bundle_id: $bid, path: r.path, type: 'Note', status: 'stable', title: r.title, version: 1, created_at: timestamp(), updated_at: timestamp()}) "+
				"CREATE (k:Chunk {ord: 0, heading: '', text: r.text, pending: true}) "+
				"CREATE (c)-[:HAS_CHUNK]->(k)",
			map[string]any{"rows": rows, "bid": bundleID})
		require.NoError(t, err)
	}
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
// The word search is BM25 over one index — the installation's, not a
// bundle's — so the bundle restriction of a token is what keeps another
// bundle's rows out of an answer, exactly as in the vector search. Three
// thousand chunks carrying the query's words in another bundle: a token of
// the first bundle sees only its rows, a token of the decoys sees decoys,
// and neither needs the request to name a bundle. What the decoys do change
// is the score: the words grew common in the installation, and BM25 weighs
// them less. How much less is the engine's statistics, not a number of ours
// to pin: the same row is only ever weighed less.
func TestWordSearchHoldsTheBundleRestrictionAgainstDecoys(t *testing.T) {
	client := testdb.New(t)
	plain := New(store.New(client), nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	ctx := t.Context()
	// The knowledge base: twenty concepts, one of which carries the words.
	seedChunks(t, client, "kb", "the knowledge base", 1, 1, "Деплой идёт через ansible, заметка %s.")
	seedChunks(t, client, "kb", "the knowledge base", 2, 19, "Заметка %s о резервном копировании и восстановлении.")
	kbToken := restrictedToken(t, plain, "kb", []string{"kb"})
	res, err := plain.Search(ctx, kbToken, &Query{Text: "деплой ansible"})
	require.NoError(t, err)
	require.Len(t, res.Hits, 1, "one concept of the knowledge base carries the words")
	assert.Equal(t, "kb", res.Hits[0].Bundle)
	before := res.Hits[0].Score
	require.Greater(t, before, float32(0), "a rare word in a small installation weighs a lot")

	// Three thousand decoys in another bundle, every one carrying the words.
	seedChunks(t, client, "decoys", "the decoys", 1, 3000, "деплой ansible decoy %s")

	res, err = plain.Search(ctx, kbToken, &Query{Text: "деплой ansible", Limit: 50})
	require.NoError(t, err)
	require.NotEmpty(t, res.Hits)
	for _, h := range res.Hits {
		assert.Equal(t, "kb", h.Bundle, "%s: a token of the knowledge base sees none of the decoys", h.Path)
	}
	require.Len(t, res.Hits, 1)
	assert.Less(t, res.Hits[0].Score, before, "the words grew common in the installation: the same row, weighed less")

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
