package postgres

import (
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// indexesNamed is how many indexes of a name stand on the table of chunks.
func indexesNamed(t *testing.T, db *sql.DB, name string) int {
	t.Helper()
	var n int
	require.NoError(t, db.QueryRowContext(t.Context(),
		`SELECT count(*) FROM pg_indexes WHERE tablename = 'chunks' AND indexname = $1`, name).Scan(&n))
	return n
}

// The dual index is the arm's alone: the ledger built neither the column nor the index, EnsureDualWords makes them
// once and a second call changes nothing; the fill makes every chunk's dual words once — a second pass sets none —
// and the search over them answers through the word search's own statement: a chunk is found by a word's surface,
// the restriction by base holds as on every search, and no audit row is written by any of it. The terms' document
// frequency answers the indexed chunks and each term's own.
func TestTheDualIndexIsMadeByTheArmAndReadByItsSearchAlone(t *testing.T) {
	s, db := wordsStore(t)
	ctx := t.Context()
	s.SetNormalisedWords(true)
	b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	writeNorm(t, s, b, "notes/one", "Running", "Running services restart quickly")
	writeNorm(t, s, b, "notes/two", "Archive", "The archive service keeps logs")
	var before int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM audit_log`).Scan(&before))
	require.Zero(t, indexesNamed(t, db, dualWordsIndex), "the ledger builds no index an installation may never read")

	for range 2 {
		require.NoError(t, s.EnsureDualWords(ctx))
	}
	require.Equal(t, 1, indexesNamed(t, db, dualWordsIndex), "the index stands once, however often the arm asks")

	n, err := s.FillDualWords(ctx)
	require.NoError(t, err)
	require.Equal(t, 2, n, "every chunk takes its dual words")
	n, err = s.FillDualWords(ctx)
	require.NoError(t, err)
	require.Zero(t, n, "a chunk done is not made again")

	hits, err := s.SearchFTSDual(ctx, "running", &store.Filter{}, 10)
	require.NoError(t, err)
	require.Len(t, hits, 1, "one chunk carries the word")
	require.Equal(t, "notes/one", hits[0].Path)
	require.Positive(t, hits[0].Score)
	// The terms are ORed, as the word search's own: a query of two words answers the chunk of the second alone
	// too, after the chunk that carries both.
	hits, err = s.SearchFTSDual(ctx, "running services", &store.Filter{}, 10)
	require.NoError(t, err)
	require.Len(t, hits, 2)
	require.Equal(t, "notes/one", hits[0].Path, "the chunk of both words first")
	// The restriction holds in the store's own statement: a bundle the token was not given answers as an unknown one.
	foreign := store.Filter{BundleID: b.ID, BundleIDs: []string{"another token's bundle"}}
	hits, err = s.SearchFTSDual(ctx, "running", &foreign, 10)
	require.NoError(t, err)
	require.Empty(t, hits)
	hits, err = s.SearchFTSDual(ctx, "running", &store.Filter{BundleID: b.ID, BundleIDs: []string{b.ID}}, 10)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	hits, err = s.SearchFTSDual(ctx, "   ", &store.Filter{}, 10)
	require.NoError(t, err)
	require.Empty(t, hits, "a query that names no term asks nothing")

	archive, service := s.IndexWords("archive")[0], s.IndexWords("services")[0]
	indexed, docs, err := s.TermDocs(ctx, []string{archive, service, "nobody"})
	require.NoError(t, err)
	require.Equal(t, 2, indexed)
	require.Equal(t, map[string]int{archive: 1, service: 2}, docs, "a term of nobody is absent")
	var after int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM audit_log`).Scan(&after))
	require.Equal(t, before, after, "the arm writes no audit row")
}

// The grown query asks the word search with terms that stand as the index's words already: a stem the index's
// normaliser made of a chunk's word finds that chunk, and is not cut again by the normaliser of a query — the text
// alone is normalised as every word search normalises it. The filter holds as on every search, and no term asks
// nothing.
func TestTheGrownQueryAsksTheTermsAsTheIndexMadeThem(t *testing.T) {
	s, _ := wordsStore(t)
	ctx := t.Context()
	s.SetNormalisedWords(true)
	b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	writeNorm(t, s, b, "notes/one", "Storage", "Databases keep the rows of every service")
	writeNorm(t, s, b, "notes/two", "Archive", "The archive keeps logs")
	stem := s.IndexWords("databases")[0]
	require.NotEqual(t, "databases", stem, "the index's word is the stem")

	hits, err := s.SearchFTSGrown(ctx, "logs", []string{stem}, &store.Filter{}, 10)
	require.NoError(t, err)
	require.Len(t, hits, 2, "the chunk of the stem, beside the chunk of the text")
	require.Equal(t, "notes/one", hits[1].Path, "found by the term alone")
	foreign := store.Filter{BundleID: b.ID, BundleIDs: []string{"another token's bundle"}}
	hits, err = s.SearchFTSGrown(ctx, "logs", []string{stem}, &foreign, 10)
	require.NoError(t, err)
	require.Empty(t, hits, "the restriction holds in the grown query's statement")
	hits, err = s.SearchFTSGrown(ctx, "logs", nil, &store.Filter{}, 10)
	require.NoError(t, err)
	require.Empty(t, hits, "no term asks nothing")
}

// A chunk reused by a write keeps the dual words the fill made, and the fill makes them again when the inputs it
// reads have changed — a title re-imported, a chunk moved to or from the first place — though its rule is current:
// the hash of the inputs is kept beside the words. An unchanged fill writes nothing.
func TestTheDualWordsAreMadeAgainWhenTheTitleChanges(t *testing.T) {
	s, _ := wordsStore(t)
	ctx := t.Context()
	s.SetNormalisedWords(true)
	require.NoError(t, s.EnsureDualWords(ctx))
	b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	write := func(title string) {
		t.Helper()
		c := &store.Concept{BundleID: b.ID, Path: "notes/one", Type: "Note", Status: "stable", Title: title, Content: "notes/one " + title, ContentHash: "notes/one " + title}
		chunks := []store.ChunkInput{{Ord: 0, Heading: "Storage", Text: "Rows are kept here"}}
		_, err := s.UpsertConceptIn(ctx, c, b, "cli", store.WriteOptions{Imported: true, Chunks: chunks})
		require.NoError(t, err)
	}
	write("Harbor")
	n, err := s.FillDualWords(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	hits, err := s.SearchFTSDual(ctx, "harbor", &store.Filter{}, 10)
	require.NoError(t, err)
	require.Len(t, hits, 1, "the title's word is among the first chunk's dual words")

	write("Lighthouse") // the same chunk under another title: the concept's title alone changed
	n, err = s.FillDualWords(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, n, "the chunk is made again: its inputs changed, though its rule is current")
	n, err = s.FillDualWords(ctx)
	require.NoError(t, err)
	require.Zero(t, n, "an unchanged fill writes nothing")
	hits, err = s.SearchFTSDual(ctx, "lighthouse", &store.Filter{}, 10)
	require.NoError(t, err)
	require.Len(t, hits, 1, "the new title is found")
	hits, err = s.SearchFTSDual(ctx, "harbor", &store.Filter{}, 10)
	require.NoError(t, err)
	require.Empty(t, hits, "and the old one no more")
}

// The dual index is brought to the pair the options name, as the word search's own is at a start: one made by a store
// at a pair is kept by a store at the same pair, built again by a store at another — it is another index, and its
// definition names the new pair — and a store opened without a pair leaves it where it stands.
func TestTheDualIndexIsBroughtToTheConfiguredPair(t *testing.T) {
	db := testdb.NewPG(t).DB(t)
	one, zero, whole := 1.2, 0.0, 1.0
	ensure := func(k1, b *float64) {
		t.Helper()
		s := openAt(t, db, k1, b)
		s.SetNormalisedWords(true)
		require.NoError(t, s.EnsureDualWords(t.Context()))
	}
	ensure(&one, &zero)
	def := wordsIndexDefinition(t, db, dualWordsIndex)
	require.Contains(t, def, "k1='1.2'")
	require.Contains(t, def, "b='0'")
	oid := wordsIndexOID(t, db, dualWordsIndex)

	// The same pair again: the index is the one.
	ensure(&one, &zero)
	require.Equal(t, oid, wordsIndexOID(t, db, dualWordsIndex), "a second run at the same pair changes nothing")
	require.Equal(t, def, wordsIndexDefinition(t, db, dualWordsIndex))

	// Another pair, named by the options: the index is built again, at it.
	ensure(&one, &whole)
	require.NotEqual(t, oid, wordsIndexOID(t, db, dualWordsIndex), "the index at another pair is built again")
	def = wordsIndexDefinition(t, db, dualWordsIndex)
	require.Contains(t, def, "b='1'", def)
	require.Equal(t, 1, indexesNamed(t, db, dualWordsIndex), "the index stands once")

	// A store opened without a pair leaves the index where it stands.
	oid = wordsIndexOID(t, db, dualWordsIndex)
	ensure(nil, nil)
	require.Equal(t, oid, wordsIndexOID(t, db, dualWordsIndex), "a store without a pair touches nothing")
	require.Equal(t, def, wordsIndexDefinition(t, db, dualWordsIndex))
}
