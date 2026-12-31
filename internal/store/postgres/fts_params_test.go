package postgres

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

// Two chunks whose order BM25's parameters decide: the long one carries the term five times among thirty others, and
// the short one is the term alone. With the length counting for nothing (b 0) the long one is ahead — its count of
// the term is five; with the length counting whole (b 1) the short one is ahead — the long one is long.
var (
	bm25Long  = strings.Repeat("alpha ", 5) + strings.Repeat("beta ", 30)
	bm25Short = "alpha"
	bm25Query = "alpha"
)

// openAt opens the store on the database at the pair given — nil is a store as it was, asking no pair.
func openAt(t *testing.T, db *sql.DB, k1, b *float64) *Store {
	t.Helper()
	s, err := NewDimWith(t.Context(), db, store.VectorDim, Options{WordK1: k1, WordB: b})
	require.NoError(t, err)
	return s
}

func wordsIndexDefinition(t *testing.T, db *sql.DB, name string) string {
	t.Helper()
	var def string
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT indexdef FROM pg_indexes WHERE indexname = $1`, name).Scan(&def))
	return def
}

func wordsIndexOID(t *testing.T, db *sql.DB, name string) int64 {
	t.Helper()
	var oid int64
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT oid FROM pg_class WHERE relname = $1 AND relkind = 'i'`, name).Scan(&oid))
	return oid
}

// bm25Fixture stores the two chunks in a bundle and answers the filter of it.
func bm25Fixture(t *testing.T, s *Store) *store.Filter {
	t.Helper()
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	for path, text := range map[string]string{"notes/long": bm25Long, "notes/short": bm25Short} {
		sum := sha256.Sum256([]byte(text))
		_, err := s.UpsertConceptIn(ctx, &store.Concept{BundleID: b.ID, Path: path, Type: "Note", Status: okf.StatusStable,
			Frontmatter: json.RawMessage(`{"type":"Note"}`), Content: "---\ntype: Note\n---\n" + text + "\n",
			ContentHash: hex.EncodeToString(sum[:])}, b, "ann", store.WriteOptions{Chunks: []store.ChunkInput{{Ord: 0, Text: text}}})
		require.NoError(t, err)
	}
	return &store.Filter{BundleID: b.ID}
}

// wordScores is the word search's answer for the fixture: a chunk's path by its score, best first.
func wordScores(t *testing.T, s *Store, f *store.Filter) [][2]any {
	t.Helper()
	hits, err := s.SearchFTS(t.Context(), bm25Query, f, 10)
	require.NoError(t, err)
	require.Len(t, hits, 2, "both chunks carry the term")
	out := make([][2]any, 0, 2)
	for i := range hits {
		out = append(out, [2]any{hits[i].Path, hits[i].Score})
	}
	return out
}

// The word search's index is brought to the pair the options name: one at another pair is built again, a second open
// changes nothing, a store opened without a pair touches nothing, and the engine's own pair — left unspoken by an
// index — scores as 1.2 and 0.75 spelled.
func TestTheWordsIndexIsBroughtToTheConfiguredPair(t *testing.T) {
	db := testdb.NewPG(t).DB(t)
	for _, extension := range []string{"vector", "pg_textsearch"} {
		_, err := db.ExecContext(t.Context(), `CREATE EXTENSION IF NOT EXISTS `+extension)
		require.NoError(t, err)
	}
	one, zero, whole, own := 1.2, 0.0, 1.0, 0.75
	path, score := func(row [2]any) string { return row[0].(string) }, func(row [2]any) float32 { return row[1].(float32) }

	// The store as it was: the migration's index, the parameters unspoken.
	s := openAt(t, db, nil, nil)
	require.Equal(t, engineK1, s.k1)
	require.Equal(t, engineB, s.b)
	require.False(t, s.kbNamed)
	require.NotContains(t, wordsIndexDefinition(t, db, wordsIndex), "k1=")
	f := bm25Fixture(t, s)
	unspoken := wordScores(t, s, f)

	// The engine's own pair spelled: the same scores — so 1.2 and 0.75 are what the engine keeps. Another b: another
	// score for the long chunk, whose length counts.
	_, err := db.ExecContext(t.Context(), `DROP INDEX `+wordsIndex)
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), `CREATE INDEX `+wordsIndex+` ON chunks USING bm25 (text) WITH (text_config = 'simple', k1 = 1.2, b = 0.75)`)
	require.NoError(t, err)
	spoken := wordScores(t, s, f)
	require.Equal(t, path(unspoken[0]), path(spoken[0]))
	for i := range unspoken {
		require.InDelta(t, score(unspoken[i]), score(spoken[i]), 1e-5, "%s", path(unspoken[i]))
	}
	_, err = db.ExecContext(t.Context(), `DROP INDEX `+wordsIndex)
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), `CREATE INDEX `+wordsIndex+` ON chunks USING bm25 (text) WITH (text_config = 'simple', k1 = 1.2, b = 0.8)`)
	require.NoError(t, err)
	other := score(wordScores(t, s, f)[0])
	require.GreaterOrEqual(t, math.Abs(float64(score(unspoken[0])-other)), 1e-3, "another b scores another: %v against %v", score(unspoken[0]), other)

	// k1 1.2 and b 0, named by the options: the index stands at another pair and is built again, and the long chunk
	// is ahead — five counts of the term, and the length counts for nothing.
	s = openAt(t, db, &one, &zero)
	def := wordsIndexDefinition(t, db, wordsIndex)
	require.Contains(t, def, "k1='1.2'")
	require.Contains(t, def, "b='0'")
	ordered := wordScores(t, s, f)
	require.Equal(t, "notes/long", path(ordered[0]), "%v", ordered)
	oid := wordsIndexOID(t, db, wordsIndex)

	// The same pair again: the index is the one.
	openAt(t, db, &one, &zero)
	require.Equal(t, oid, wordsIndexOID(t, db, wordsIndex), "a second open changes nothing")

	// A store opened without a pair leaves the index where it stands.
	openAt(t, db, nil, nil)
	require.Equal(t, oid, wordsIndexOID(t, db, wordsIndex), "a store without a pair touches nothing")
	require.Equal(t, def, wordsIndexDefinition(t, db, wordsIndex))

	// b 1: the length counts whole, and the short chunk is ahead.
	s = openAt(t, db, &one, &whole)
	require.Contains(t, wordsIndexDefinition(t, db, wordsIndex), "b='1'")
	ordered = wordScores(t, s, f)
	require.Equal(t, "notes/short", path(ordered[0]), "%v", ordered)

	// The engine's pair: built again, the parameters unspoken, as the migration wrote it.
	openAt(t, db, &one, &own)
	def = wordsIndexDefinition(t, db, wordsIndex)
	require.NotContains(t, def, "k1=")
	require.Contains(t, def, "text_config=simple")

	// The index of the normalised words follows the pair the same way, where it stands.
	s = openAt(t, db, &one, &zero)
	s.SetNormalisedWords(true)
	require.NoError(t, s.normErr)
	require.Contains(t, wordsIndexDefinition(t, db, normWordsIndex), "b='0'")
	normOid := wordsIndexOID(t, db, normWordsIndex)
	s = openAt(t, db, nil, nil)
	s.SetNormalisedWords(true)
	require.NoError(t, s.normErr)
	require.Equal(t, normOid, wordsIndexOID(t, db, normWordsIndex), "a store without a pair touches nothing")
	s = openAt(t, db, &one, &own)
	s.SetNormalisedWords(true)
	require.NoError(t, s.normErr)
	require.NotEqual(t, normOid, wordsIndexOID(t, db, normWordsIndex), "the engine's pair builds it again")
	require.NotContains(t, wordsIndexDefinition(t, db, normWordsIndex), "k1=")
}
