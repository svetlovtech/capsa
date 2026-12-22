package service

import (
	"database/sql"
	"fmt"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// fourScripts puts four concepts in a bundle, each holding one distinctive word — in a
// Latin-script language, in a Cyrillic-script one, in a run written without spaces, and in a
// right-to-left script — and returns the word or run each is to be found by. The word search's
// rule for the unspaced one (docs/postgresql.md): a run of Han characters is one term under the
// simple configuration, so only the whole run is found.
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

// The word search names no language: with no provider at all, a word in three scripts is found
// the same way — in fts mode, one hit, its own concept — an absent word finds nothing, and the
// database's parser decides what a word is: a run of Han characters is one term, and no part of
// it finds the note.
func TestFullTextFallbackMatchesEveryScriptTheSameWay(t *testing.T) {
	plain, _ := newService(t, nil)
	writer := token(t, plain, store.ScopeRead, store.ScopeWrite)
	for query, path := range fourScripts(t, plain, "kb") {
		res, err := plain.Search(t.Context(), writer, &Query{Text: query, Bundle: "kb"})
		require.NoError(t, err, query)
		assert.Equal(t, ftsMode, res.Mode, query)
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

// seedBatch is how many concepts one seedRows statement makes: one statement a batch keeps the
// fixture quick over three thousand rows.
const seedBatch = 500

// seedConcepts stores one batch of the fixture: the concepts and their one chunk each, keyed as
// the store keys them — the slug of the bundle, a slash, the path. The chunk is written pending,
// as a write without a provider leaves one, and the word index takes it from the insert. Every
// parameter stands once, as the server asks (SQLSTATE 42P18): the paths and the texts are bound
// twice for it.
const seedConcepts = `WITH ins AS (
	INSERT INTO concepts (bundle_id, path, key, type, status, version, content_hash, data, created_at, updated_at)
	SELECT $1, p.path, $1 || '/' || p.path, 'Note', 'stable', 1, md5(p.path || p.body),
	       jsonb_build_object('title', p.title), now(), now()
	FROM unnest($2::text[], $3::text[], $4::text[]) AS p(path, title, body)
	RETURNING id, path
)
INSERT INTO chunks (concept_id, ord, text, data, pending)
SELECT ins.id, 0, q.body, '{}'::jsonb, true
FROM ins JOIN unnest($5::text[], $6::text[]) AS q(path, body) ON ins.path = q.path`

// seedRows puts single-chunk concepts in a bundle of that slug, numbered first to first+n-1
// under "notes/", each carrying text with its number in it (text is a format string, %s the
// number) — straight onto the database over the store's own connection. No version, no audit
// row: a fixture, not a write.
func seedRows(t *testing.T, db *sql.DB, slug, title string, first, n int, text string) {
	t.Helper()
	// The bundle is looked up, and made when it is not there: the helper is
	// called again for a bundle it made before, and there is no upsert.
	var made int
	err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM bundles WHERE slug = $1`, slug).Scan(&made)
	require.NoError(t, err)
	if made == 0 {
		_, err = db.ExecContext(t.Context(),
			`INSERT INTO bundles (id, slug, data, created_at, updated_at)
			 VALUES ($1, $1, jsonb_build_object('title', $2::text), now(), now())`, slug, title)
		require.NoError(t, err)
	}
	for lo := 0; lo < n; lo += seedBatch {
		hi := min(lo+seedBatch, n)
		paths := make([]string, 0, hi-lo)
		titles := make([]string, 0, hi-lo)
		texts := make([]string, 0, hi-lo)
		for i := first + lo; i < first+hi; i++ {
			paths = append(paths, "notes/"+strconv.Itoa(i))
			titles = append(titles, "note "+strconv.Itoa(i))
			texts = append(texts, fmt.Sprintf(text, i))
		}
		_, err = db.ExecContext(t.Context(), seedConcepts, slug, paths, titles, texts, paths, texts)
		require.NoError(t, err)
	}
}

// restrictedToken mints a read token restricted to the bundles of slugs.
func restrictedToken(t *testing.T, svc *Service, name string, slugs []string) *store.Token {
	t.Helper()
	tokenSeq++
	_, tok, err := svc.tokens.CreateToken(t.Context(), "test", name+"-"+strconv.Itoa(tokenSeq), []string{store.ScopeRead}, slugs)
	require.NoError(t, err)
	return tok
}

// The word search is BM25 over one index — the installation's, not a bundle's — so the bundle
// restriction of a token is what keeps another bundle's rows out of an answer, as in the vector
// search. Three thousand chunks carrying the query's words in another bundle: a token of the
// first bundle sees only its rows, and neither needs the request to name a bundle. What the decoys
// do change is the score — the words grew common in the installation, and BM25 weighs them less.
func TestWordSearchHoldsTheBundleRestrictionAgainstDecoys(t *testing.T) {
	plain, _, db := faultService(t)
	ctx := t.Context()
	// The knowledge base: twenty concepts, one of which carries the words.
	seedRows(t, db, "kb", "the knowledge base", 1, 1, "Деплой идёт через ansible, заметка %s.")
	seedRows(t, db, "kb", "the knowledge base", 2, 19, "Заметка %s о резервном копировании и восстановлении.")
	kbToken := restrictedToken(t, plain, "kb", []string{"kb"})
	res, err := plain.Search(ctx, kbToken, &Query{Text: fixtureDeployAnsibleRu})
	require.NoError(t, err)
	require.Len(t, res.Hits, 1, "one concept of the knowledge base carries the words")
	assert.Equal(t, "kb", res.Hits[0].Bundle)
	before := res.Hits[0].Score
	require.Greater(t, before, float32(0), "a rare word in a small installation weighs a lot")

	// Three thousand decoys in another bundle, every one carrying the words.
	seedRows(t, db, "decoys", "the decoys", 1, 3000, "деплой ansible decoy %s")

	res, err = plain.Search(ctx, kbToken, &Query{Text: fixtureDeployAnsibleRu, Limit: 50})
	require.NoError(t, err)
	require.NotEmpty(t, res.Hits)
	for _, h := range res.Hits {
		assert.Equal(t, "kb", h.Bundle, "%s: a token of the knowledge base sees none of the decoys", h.Path)
	}
	require.Len(t, res.Hits, 1)
	assert.Less(t, res.Hits[0].Score, before, "the words grew common in the installation: the same row, weighed less")

	res, err = plain.Search(ctx, kbToken, &Query{Text: fixtureDeployAnsibleRu, Bundle: "kb", Limit: 50})
	require.NoError(t, err)
	for _, h := range res.Hits {
		assert.Equal(t, "kb", h.Bundle)
	}

	// A token of the decoys sees decoys, and the answer is cut to the limit.
	decoyToken := restrictedToken(t, plain, "decoys", []string{"decoys"})
	res, err = plain.Search(ctx, decoyToken, &Query{Text: fixtureDeployAnsibleRu})
	require.NoError(t, err)
	assert.Equal(t, ftsMode, res.Mode)
	require.Len(t, res.Hits, 8, "the default limit")
	for _, h := range res.Hits {
		assert.Equal(t, "decoys", h.Bundle, "and nothing of the knowledge base")
	}
	res, err = plain.Search(ctx, decoyToken, &Query{Text: fixtureDeployAnsibleRu, Limit: 1})
	require.NoError(t, err)
	require.Len(t, res.Hits, 1)

	// Naming the other bundle is refused, as on any read: a foreign bundle reads like an unknown one.
	_, err = plain.Search(ctx, decoyToken, &Query{Text: fixtureDeployAnsibleRu, Bundle: "kb"})
	require.Error(t, err)
}
