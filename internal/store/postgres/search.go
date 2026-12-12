package postgres

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/pgvector/pgvector-go"

	"github.com/svetlovtech/capsa/internal/store"
)

// The two searches. Each is one statement over the chunks of the concepts the filter keeps, and the ranking is the
// index's: the vector search asks the index of the configured width, the word search the BM25 index. Neither calls
// a model. The order among equal scores is Go's: the engine's tie is not an answer.

// wordsIndex is the word search's index, over a chunk's text: the migration 0002 builds it with the schema.
const wordsIndex = "chunks_by_words"

// SearchVector ranks the chunks whose vector the configured model made — and, at the first width, those of no
// recorded model — by cosine similarity to the query vector. A vector another model left is never ranked, and one of
// another width is not a candidate. Everything the filter names stands before the ranking. The query vector is the
// store's width; another is refused before anything is sent. The score is 1 − the cosine distance.
func (s *Store) SearchVector(ctx context.Context, query []float32, f *store.Filter, limit int) ([]store.Hit, error) {
	if s.dim <= 0 {
		return nil, errors.New("vector search needs the width of the configured model: this store has none")
	}
	if len(query) != s.dim {
		return nil, fmt.Errorf("query vector has %d dimensions, want %d", len(query), s.dim)
	}
	if !s.usableVector(query) {
		return nil, errors.New("query vector is unusable: NaN, Inf or all zero")
	}
	if f.EmbeddingModel == "" {
		return nil, errors.New("vector search needs the model the query vector was made with: without it a chunk of another model would be ranked beside it")
	}
	allowed, ok := allowedBundles(f)
	if !ok || limit <= 0 {
		return nil, nil // a bundle outside the token's restriction, or nothing asked: no statement
	}
	hits, err := s.searchVectors(ctx, query, f, allowed, limit)
	if err != nil {
		return nil, err
	}
	orderHits(hits)
	return hits, nil
}

// What the vector search's transaction sets: how wide the index's list of candidates is, the scan that goes on past
// the first candidates until the filter is satisfied — in the exact order of the distance — and where that scan
// ends, so a filter that keeps nothing does not walk the whole index. The end is of tuples visited: a filter that
// keeps a small part of the chunks can answer fewer rows than the limit, when the nearest ones are not its own.
const (
	vectorEFSearch       = `SET LOCAL hnsw.ef_search = 100`
	vectorIterativeScan  = `SET LOCAL hnsw.iterative_scan = strict_order`
	vectorMaxScanTuples  = `SET LOCAL hnsw.max_scan_tuples = 20000`
	vectorCastExpression = `k.embedding::vector(%d)`
)

// searchVectors runs the statement of the vector search in a transaction of its own, so the settings hold for its
// statements alone.
func (s *Store) searchVectors(ctx context.Context, query []float32, f *store.Filter, allowed []string, limit int) ([]store.Hit, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("vector search: %w", mapErr(err))
	}
	defer func() { _ = tx.Rollback() }()
	if err := setVectorSettings(ctx, tx); err != nil {
		return nil, fmt.Errorf("vector search: %w", err)
	}
	hits, err := s.vectorStatement(query, f, allowed, limit).hits(ctx, tx, "vector search")
	if err != nil {
		return nil, err
	}
	return hits, mapErr(tx.Commit())
}

// setVectorSettings sets the three in the transaction given, so they hold for its statements alone.
func setVectorSettings(ctx context.Context, tx *sql.Tx) error {
	for _, setting := range []string{vectorEFSearch, vectorIterativeScan, vectorMaxScanTuples} {
		if _, err := tx.ExecContext(ctx, setting); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

// vectorStatement is the statement of the vector search, on the store's width. The index is over the expression the
// order names, under the predicate the WHERE repeats: a vector stands, is as wide, and was made by the configured
// model — or, at the first width, by no recorded model. The filter stands before the order, and the score is
// 1 − the cosine distance.
func (s *Store) vectorStatement(query []float32, f *store.Filter, allowed []string, limit int) *stmt {
	q := &stmt{}
	distance := fmt.Sprintf(`(`+vectorCastExpression+` <=> %s::vector)`, s.dim, q.param(pgvector.NewVector(query).String()))
	score := `1 - ` + distance
	model := q.param(f.EmbeddingModel)
	q.sql = hitColumns + score + hitFrom + ` WHERE k.embedding IS NOT NULL AND vector_dims(k.embedding) = ` + strconv.Itoa(s.dim) +
		` AND (k.embedding_model = ` + model
	if s.dim == store.FirstVectorDim {
		// A vector of the time before the model was kept is ranked at the first width alone.
		q.add(` OR k.embedding_model IS NULL`)
	}
	q.add(`)`)
	q.filter(f, allowed)
	q.add(` ORDER BY ` + distance + ` LIMIT ` + q.param(limit))
	return q
}

// SearchFTS ranks the chunks by the words of the query with BM25, over the same filter: the fallback when no
// embedding provider answers. The word search names no language: the index is under PostgreSQL's own parser and the
// configuration that lower-cases alone, the terms of the query are ORed, and the heading is not matched. The text
// is a parameter: no syntax reaches a parser, and the index is named, as a prepared statement must name it. With
// the normalisation on, the column read is text_norm and the query is made by the same normaliser (fts_norm.go) —
// from the moment no chunk of the database waits for its column; until then the text is read, as with the setting
// off, and a chunk the pass has not reached is found as it was.
func (s *Store) SearchFTS(ctx context.Context, text string, f *store.Filter, limit int) ([]store.Hit, error) {
	if !hasTerm(text) {
		return nil, nil
	}
	allowed, ok := allowedBundles(f)
	if !ok || limit <= 0 {
		return nil, nil
	}
	column, indexName, asked := `k.text`, wordsIndex, text
	if s.norm {
		if s.normErr != nil {
			return nil, s.normErr
		}
		if !s.wordsReadText(ctx) {
			column, indexName, asked = `k.text_norm`, normWordsIndex, s.normWords(text)
		}
	}
	hits, err := s.wordsStatement(column, indexName, asked, f, allowed, limit).hits(ctx, s.db, "word search")
	if err != nil {
		return nil, err
	}
	// The ordered scan of the index answers the matches alone. A plan that scores every row — the planner may
	// prefer it on a small table — answers the rest at a score of zero, last: they are not hits.
	hits = slices.DeleteFunc(hits, func(h store.Hit) bool { return h.Score <= 0 })
	if len(hits) == 0 {
		return nil, nil
	}
	orderWords(hits)
	return hits, nil
}

// The similar-words fallback: the chunks nearest to the query by trigram similarity, over the normalised words and
// the filter the two searches share. The threshold and the limit are constants here: a setting is made of neither.
//
// The measure is word_similarity(): the similarity of the query to the nearest extent of a chunk, not to the whole
// chunk. A query is short and a chunk is long, and similarity() of the one against the other is small for every
// chunk — a word one letter off against the chunk that carries it is 0.25 — so its threshold separates the nearest
// from the rest by nothing.
const (
	similarThreshold = `SET LOCAL pg_trgm.word_similarity_threshold = 0.6`
	similarLimit     = 20
)

// SearchSimilar answers the chunks nearest to the text by trigram similarity, most similar first, over the
// normalised words and the filter the two searches share. It runs when the word search answers no row: a query
// one letter off a word. The query is made by the normaliser of the column it is read against, and the index the
// migration 0017 builds over that column answers the <% operator. The normalisation off, the column stands empty
// and nothing is answered: the fallback reads no chunk's text and no index of it. A chunk that waits for its
// normalised words is not among the answers. The score is the similarity, 0 to 1.
func (s *Store) SearchSimilar(ctx context.Context, text string, f *store.Filter) ([]store.Hit, error) {
	if !s.norm || !hasTerm(text) {
		return nil, nil
	}
	allowed, ok := allowedBundles(f)
	if !ok {
		return nil, nil
	}
	if s.normErr != nil {
		return nil, s.normErr
	}
	q := &stmt{}
	query := q.param(s.normWords(text))
	similarity := `word_similarity(` + query + `, k.text_norm)`
	q.sql = hitColumns + similarity + hitFrom + ` WHERE ` + query + ` <% k.text_norm`
	q.filter(f, allowed)
	q.add(` ORDER BY ` + similarity + ` DESC LIMIT ` + strconv.Itoa(similarLimit))
	hits, err := s.similarStatement(ctx, q)
	if err != nil {
		return nil, err
	}
	if len(hits) == 0 {
		return nil, nil
	}
	orderWords(hits)
	return hits, nil
}

// similarStatement runs the fallback in a transaction of its own, read-only: the threshold holds for its statement
// alone.
func (s *Store) similarStatement(ctx context.Context, q *stmt) ([]store.Hit, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("similar words: %w", mapErr(err))
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, similarThreshold); err != nil {
		return nil, fmt.Errorf("similar words: %w", mapErr(err))
	}
	hits, err := q.hits(ctx, tx, "similar words")
	if err != nil {
		return nil, err
	}
	if len(hits) == 0 {
		return nil, nil
	}
	return hits, mapErr(tx.Commit())
}

// wordsStatement is the statement of the word search over one column, text or text_norm, through the index over it.
// The score is the negative BM25, so the best rows come first; a row without the column scores NULL, not zero.
func (*Store) wordsStatement(column, indexName, asked string, f *store.Filter, allowed []string, limit int) *stmt {
	q := &stmt{}
	query, index := q.param(asked), q.param(indexName)
	rank := column + ` <@> to_bm25query(` + query + `, ` + index + `)`
	q.sql = hitColumns + `-COALESCE(` + rank + `, 0)` + hitFrom + ` WHERE true`
	q.filter(f, allowed)
	q.add(` ORDER BY ` + rank + ` LIMIT ` + q.param(limit))
	return q
}

// hitColumns and hitFrom are what each search reads of a hit: the chunk's, its concept's and its bundle's slug.
const (
	hitColumns = `SELECT k.ord, COALESCE(k.data->>'heading', ''), k.text, COALESCE(k.embedding_model, ''),
	c.id, c.bundle_id, b.slug, c.path, c.type, c.status, c.version, c.data, `
	hitFrom = ` FROM chunks k JOIN concepts c ON c.id = k.concept_id JOIN bundles b ON b.id = c.bundle_id`
)

// hits runs the statement, whose last column is the score, and reads one hit a row.
func (b *stmt) hits(ctx context.Context, q querier, op string) ([]store.Hit, error) {
	rows, err := q.QueryContext(ctx, b.sql, b.args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	hits := make([]store.Hit, 0)
	for rows.Next() {
		var (
			h     store.Hit
			score float64
			raw   []byte
		)
		if err := rows.Scan(&h.Ord, &h.Heading, &h.Text, &h.EmbeddingModel,
			&h.ConceptID, &h.BundleID, &h.BundleSlug, &h.Path, &h.Type, &h.Status, &h.Version, &raw, &score); err != nil {
			return nil, fmt.Errorf("%s: %w", op, mapErr(err))
		}
		var d conceptData
		if err := json.Unmarshal(raw, &d); err != nil {
			return nil, fmt.Errorf("%s: a concept's data: %w", op, err)
		}
		h.Title, h.Description, h.TrustTier = d.Title, d.Description, d.TrustTier
		if d.StaleAfter != nil {
			at := time.UnixMilli(*d.StaleAfter).UTC()
			h.StaleAfter = &at
		}
		h.StaleMalformed = d.StaleMalformed
		h.Score = float32(score)
		hits = append(hits, h)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	if len(hits) == 0 {
		return nil, nil
	}
	return hits, nil
}

// orderHits puts a vector search's hits in the promised order: the nearest first, among equal scores the older
// concept first, then the chunk's place. The index returns equal distances in its own order.
func orderHits(hits []store.Hit) {
	slices.SortStableFunc(hits, func(a, b store.Hit) int {
		return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(a.ConceptID, b.ConceptID), cmp.Compare(a.Ord, b.Ord))
	})
}

// orderWords puts a word search's hits in the promised order: the best score first, among equal scores the path,
// the concept, the chunk's place.
func orderWords(hits []store.Hit) {
	slices.SortStableFunc(hits, func(a, b store.Hit) int {
		return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(a.Path, b.Path), cmp.Compare(a.ConceptID, b.ConceptID), cmp.Compare(a.Ord, b.Ord))
	})
}

// hasTerm reports whether the text has a letter or a digit: a query of anything else names no term.
func hasTerm(text string) bool {
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

// insufficientPrivilege is the SQLSTATE class of a statement the role may not run (PostgreSQL 17,
// read 2026-12-11). ANALYZE of a named table the role may not take is not one: the server skips it
// with a warning and the statement answers whole — whether the server skipped it is read from the
// catalog before the statement, never from the statistics.
const insufficientPrivilege = "42501"

// searchTables are the tables whose statistics the plans of the two searches read. chunks and concepts
// are the ranking's join and order (hitFrom above); bundles carries the prefilter's restriction, tags
// and concept_tags its frontmatter and tag conditions — the tables the plan tests name
// (TestThePrefiltersConditionsKeepTheSearchesOnTheirIndexes). Nothing outside the searches reads them
// by their statistics: the audit's, the tokens' and the sessions' plans are none of a search's.
var searchTables = [...]string{"chunks", "concepts", "bundles", "tags", "concept_tags"}

// RefreshSearchStatistics makes the searches' statistics fresh: one ANALYZE a table, awaited. A big
// import or an indexing pass leaves the planner on statistics of before, where the word search is
// scored whole and sorted instead of walking its index (docs/postgresql.md §5, The plans); the
// commands that change content end with this, and autovacuum does the rest.
//
// A role that owns no table and is no member of pg_maintain is not refused: the server skips its
// ANALYZE with a warning and the statement answers. So the role's right on each table is read first,
// and a table it may not take is ErrAnalyzeDenied at the end. The five statements run whatever the
// statistics say: with track_counts off a successful ANALYZE moves nothing in them. The caller says
// so once, and what it wrote stands.
func (s *Store) RefreshSearchStatistics(ctx context.Context) error {
	var denied []string
	for _, table := range searchTables {
		may, err := s.mayAnalyze(ctx, table)
		if err != nil {
			return fmt.Errorf("analyze %s: %w", table, err)
		}
		if _, err := s.db.ExecContext(ctx, `ANALYZE `+table); err != nil {
			err = mapErr(err)
			if e, ok := errors.AsType[*Error](err); ok && e.SQLState == insufficientPrivilege {
				return fmt.Errorf("%w: %w", store.ErrAnalyzeDenied, err)
			}
			return fmt.Errorf("analyze %s: %w", table, err)
		}
		if !may {
			// The statement answered: the server skipped it with a warning.
			denied = append(denied, table)
		}
	}
	if len(denied) > 0 {
		return fmt.Errorf("%w: the server skipped %s — the role needs MAINTAIN on them or a membership of pg_maintain",
			store.ErrAnalyzeDenied, strings.Join(denied, ", "))
	}
	return nil
}

// mayAnalyze is whether the role may ANALYZE the table: PostgreSQL 17's MAINTAIN privilege, which
// has_table_privilege answers true for the table's owner, a superuser and a member of pg_maintain,
// directly or through a role (read 2026-12-11 on 17.12). The relation is the one ANALYZE takes —
// to_regclass resolves the name as the statement does — and never a row of pg_stat_user_tables
// picked by its name: a table of the same name in another schema is not the store's. A name that
// resolves to nothing may not be analyzed, and its statement refuses it by its own error.
func (s *Store) mayAnalyze(ctx context.Context, table string) (bool, error) {
	var may bool
	err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(has_table_privilege(to_regclass($1)::oid, 'MAINTAIN'), false)`, table).Scan(&may)
	return may, mapErr(err)
}
