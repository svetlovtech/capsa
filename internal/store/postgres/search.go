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
	"unicode"

	"github.com/pgvector/pgvector-go"

	"github.com/svetlovtech/capsa/internal/store"
)

// The two searches. Each is one statement over the chunks of the concepts the filter keeps, and the ranking is the
// index's: the vector search asks the index of the configured width, the word search the BM25 index. Neither calls
// a model. Every statement orders by its score and then by theRowKey, and the Go orderings end with the same key
// (byPath): the order of equals is the path's — the bundle's slug, the concept's path, the chunk's place.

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
// keeps a small part of the chunks can answer fewer rows than the limit, when the nearest ones are not its own —
// and so can the index itself, whose graph is not always whole from its entry point. An answer shorter than the
// limit is completed by the exact statement (vectorExactStatement) when a count says the filter keeps more chunks
// than were answered — in that case alone.
const (
	vectorEFSearch      = `SET LOCAL hnsw.ef_search = 100`
	vectorIterativeScan = `SET LOCAL hnsw.iterative_scan = strict_order`
	vectorMaxScanTuples = `SET LOCAL hnsw.max_scan_tuples = 20000`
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
	if len(hits) >= limit {
		return hits, mapErr(tx.Commit())
	}
	// The index answered fewer rows than were asked for. Two things make an answer short: the filter keeps fewer
	// chunks than the limit — a type, a tag, a where — or the index's graph does not reach all it keeps: over sixty
	// near-identical vectors its scan answers 33 to 36 of them where two hundred are asked, whatever the width of
	// its candidate list (2026-12-17; the tests beside). A count decides between the two before anything dearer runs:
	// it keeps no more than were answered, the answer is complete and nothing more runs — a search whose filter keeps
	// few stays one index scan and one count; it keeps more, the exact statement runs, certain, in that case alone.
	//
	// The count reads plain columns alone and asks the width of no vector: a vector is read whole for its width, and
	// a count that asked it of every chunk walked the base. So it may count one chunk more than a search ranks — one
	// of another width, which the search's predicate keeps out — never one less; the exact statement keeps its whole
	// predicate and answers without that chunk. By the store's benchmarks, with the fake's vectors (2026-12-17),
	// p50: over two thousand chunks the count took 1 to 5 ms by the filter — 9 to 17 ms while it read the width —
	// and over fifty thousand, 11 to 29 ms under a type and a where that keep a thousand, 45 ms under no filter —
	// 364 to 474 ms before. A full answer pays none of it. The exact statement begins from the chunks: read from
	// the concepts the filter keeps, it is better by a sixth to a fifth under a filter that keeps a thousand and
	// worse by a fifth under none, over fifty thousand (docs/postgresql.md) — not taken.
	count := s.vectorCountStatement(f, allowed)
	var kept int64
	if err = tx.QueryRowContext(ctx, count.sql, count.args...).Scan(&kept); err != nil {
		return nil, fmt.Errorf("vector search: %w", mapErr(err))
	}
	if kept <= int64(len(hits)) {
		return hits, mapErr(tx.Commit())
	}
	if hits, err = s.vectorExactStatement(query, f, allowed, limit).hits(ctx, tx, "vector search"); err != nil {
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

// vectorStatement is the statement of the vector search: the index serves its order.
func (s *Store) vectorStatement(query []float32, f *store.Filter, allowed []string, limit int) *stmt {
	return s.vectorQuery(false, query, f, allowed, limit)
}

// vectorExactStatement is the statement that completes a short answer: the same question, read as an exact scan.
// Its distance is asked of the column as it stands against a query of the store's width — not of the column cast
// to the width, the expression the index holds — so no plan serves the order from the index: the chunks the
// filter keeps are read and sorted, and the nearest of them answer. The predicate keeps every vector as wide as
// the query, so the distance is the index statement's, to the digit.
func (s *Store) vectorExactStatement(query []float32, f *store.Filter, allowed []string, limit int) *stmt {
	return s.vectorQuery(true, query, f, allowed, limit)
}

// vectorQuery is the statement of the vector search, on the store's width: by the index (exact false), or as an
// exact scan (exact true). The index is over the expression the order names — the column cast to the index's type
// and width, `vector` to 2,000 dimensions and `halfvec` above and wherever the option is on, a unit vector first
// (vectorCast) — under the predicate the WHERE repeats: a vector stands, is as wide, and was made by the configured
// model — or, at the first width, by no recorded model. The query is cast the same way, so the operator is the
// index's own. The filter stands before the order, and the score is 1 − the cosine distance. Over halfvec the page
// is ordered again by the full vectors (vectorRerankQuery): the index's order is the candidates' alone.
func (s *Store) vectorQuery(exact bool, query []float32, f *store.Filter, allowed []string, limit int) *stmt {
	q := &stmt{}
	vector := q.param(pgvector.NewVector(query).String())
	kind := s.kind()
	asked := vector + fmt.Sprintf(`::vector(%d)`, s.dim)
	if kind == vectorHalf {
		asked = vectorCast(vector+"::vector", s.dim, kind)
	}
	distance := `(` + vectorCast("k.embedding", s.dim, kind) + ` <=> ` + asked + `)`
	if exact {
		distance = `(k.embedding <=> ` + vector + fmt.Sprintf(`::vector(%d))`, s.dim)
	} else if kind == vectorHalf {
		return s.vectorRerankQuery(q, vector, distance, f, allowed, limit)
	}
	q.sql = hitColumns + `1 - ` + distance + rankedFrom
	s.vectorPredicate(q, f, allowed, true)
	q.add(` ORDER BY ` + distance + `, ` + theRowKey + ` LIMIT ` + q.param(limit))
	return q
}

// vectorRerankWindow is how many candidates at the least the half-precision order gives the page that is ordered
// again by the full vectors; a page wider than a tenth of it asks ten times itself.
const vectorRerankWindow = 100

// vectorRerankQuery is the statement of the vector search over halfvec: the index's statement — the same order and
// the same predicate as over vector, the query cast the index's way — stands as the candidates, read in the index's
// own order up to the window, and the outer statement joins the candidates' chunks to their concepts and bundles,
// orders them by the distance of the column as it stands against the query of the store's width — the exact
// statement's distance — and answers the limit. The re-rank reads the full vector of the candidates alone, never of
// every chunk; the window is a hundred at the least, ten pages at the most — the count the half-precision order was
// measured with (docs/benchmark.md). The query's placeholder is named again, so no parameter is added for it.
func (s *Store) vectorRerankQuery(q *stmt, vector, indexed string, f *store.Filter, allowed []string, limit int) *stmt {
	full := `(k.embedding <=> ` + vector + fmt.Sprintf(`::vector(%d))`, s.dim)
	q.sql = `WITH candidates AS MATERIALIZED (SELECT k.concept_id, k.ord` + rankedFrom
	s.vectorPredicate(q, f, allowed, true)
	q.add(` ORDER BY ` + indexed + `, ` + theRowKey + ` LIMIT ` + q.param(max(vectorRerankWindow, 10*limit)) + `) `)
	q.add(hitColumns + `1 - ` + full)
	q.add(` FROM candidates n JOIN chunks k ON k.concept_id = n.concept_id AND k.ord = n.ord` + rankedJoins)
	q.add(` ORDER BY ` + full + `, ` + theRowKey + ` LIMIT ` + q.param(limit))
	return q
}

// vectorPredicate appends the WHERE of the vector search, shared by its three statements: a vector stands, was
// made by the configured model — or, at the first width, by no recorded model — and the filter stands before any
// order. With the width, a vector is as wide as the store's; the count alone leaves it out.
func (s *Store) vectorPredicate(q *stmt, f *store.Filter, allowed []string, width bool) {
	model := q.param(f.EmbeddingModel)
	q.add(` WHERE k.embedding IS NOT NULL`)
	if width {
		q.add(` AND vector_dims(k.embedding) = ` + strconv.Itoa(s.dim))
	}
	q.add(` AND (k.embedding_model = ` + model)
	if s.dim == store.FirstVectorDim {
		// A vector of the time before the model was kept is ranked at the first width alone.
		q.add(` OR k.embedding_model IS NULL`)
	}
	q.add(`)`)
	s.filter(q, f, allowed)
}

// vectorCountStatement is the count that decides whether a short answer is completed: how many chunks the filter
// keeps under count(*) — the WHERE of the vector search with the distance and the order left out, and the width
// left out alone: the width of a vector is read with the vector whole, and a count that asks it of every chunk
// walks the base. So the count reads plain columns — a vector stands, the model, the filter — and may count one
// chunk more than a search ranks: a vector of another width, which the search's predicate keeps out. It
// overcounts only upwards, never under: the exact statement, which keeps its whole predicate, answers without
// that chunk. Its join is the one the planner orders as it will.
func (s *Store) vectorCountStatement(f *store.Filter, allowed []string) *stmt {
	q := &stmt{sql: `SELECT count(*)` + hitFrom}
	s.vectorPredicate(q, f, allowed, false)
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
	return scored(hits), nil
}

// scored keeps the rows a match answered — a score over zero — in the index's order. The ordered scan of the index
// answers the matches alone; a plan that scores every row — the planner may prefer it on a small table — answers the
// rest at a score of zero, last: they are not hits. No row is nil.
func scored(hits []store.Hit) []store.Hit {
	hits = slices.DeleteFunc(hits, func(h store.Hit) bool { return h.Score <= 0 })
	if len(hits) == 0 {
		return nil
	}
	orderHits(hits)
	return hits
}

// errNormOff refuses a search that asks the normalised words' index where the words are not normalised.
var errNormOff = errors.New("the query grown by terms asks the normalised words' index: CAPSA_FTS_NORM is off")

// SearchFTSGrown is the word search asked with a query grown by terms that stand as the index's words already —
// the terms a pseudo-relevance feedback chooses, made by the index's normaliser (IndexWords): the text is
// normalised as every word search normalises it, and the terms join it as they stand, never normalised again — a stem
// cut a second time is another word (`databas` would be asked as `databa`), and the chunk that holds it is lost. The
// statement is the word search's own over the normalised words, on the same filter: the token's restriction stands
// from the first bound. Nil without a term, for a bundle outside the restriction or for nothing asked; an error
// where the normalisation is off.
func (s *Store) SearchFTSGrown(ctx context.Context, text string, terms []string, f *store.Filter, limit int) ([]store.Hit, error) {
	if !s.norm {
		return nil, errNormOff
	}
	if !hasTerm(text) || len(terms) == 0 {
		return nil, nil
	}
	allowed, ok := allowedBundles(f)
	if !ok || limit <= 0 {
		return nil, nil
	}
	if s.normErr != nil {
		return nil, s.normErr
	}
	asked := s.normWords(text) + " " + strings.Join(terms, " ")
	hits, err := s.wordsStatement(`k.text_norm`, normWordsIndex, asked, f, allowed, limit).hits(ctx, s.db, "grown word search")
	if err != nil {
		return nil, err
	}
	return scored(hits), nil
}

// SearchFTSAsWritten is the word search's standby, asked when SearchFTS answers no row: the plain index — BM25 over
// a chunk's text as written — with the text as written, over the same filter. The normaliser cuts a term where a
// capital stands or a digit meets a letter, so an identifier glued in lower case (memorylist) is one term here and
// the stem of nothing in the normalised words: the plain index finds it. No statement is sent when the answer would
// be the one the word search gave — the normalisation off, or a chunk waiting for its normalised words, the text
// being read then — nor when the text names no term or the filter keeps nothing allowed. Its score is the plain
// index's own, never merged with the normalised words': the two are not one measure. No row is nil, not an error.
func (s *Store) SearchFTSAsWritten(ctx context.Context, text string, f *store.Filter, limit int) ([]store.Hit, error) {
	if !s.norm || !hasTerm(text) {
		return nil, nil
	}
	allowed, ok := allowedBundles(f)
	if !ok || limit <= 0 {
		return nil, nil
	}
	if s.normErr != nil {
		return nil, s.normErr
	}
	if s.wordsReadText(ctx) {
		return nil, nil // the word search read the text as written: asked again, it would answer the same
	}
	hits, err := s.wordsStatement(`k.text`, wordsIndex, text, f, allowed, limit).hits(ctx, s.db, "word search as written")
	if err != nil {
		return nil, err
	}
	return scored(hits), nil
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
// one letter off a word. The query is made by the normaliser of the column it is read against, by the term's own
// form alone (normWordsOfTerm): the stems a term would gain beside its own in the word search are not
// alternatives here, and the index the migration 0017 builds over that column answers the <% operator. The
// normalisation off, the column stands empty and nothing is answered: the fallback reads no chunk's text and no
// index of it. A chunk that waits for its normalised words is not among the answers: one without words, and one
// whose words another rule made — the rule before an upgrade's, or the rule after a rollback's — whose words stand
// populated. The statement asks of the chunks of the store's rule alone, the rule the query is made by, as
// aChunkWaits counts a chunk of another rule as waiting. The score is the similarity, 0 to 1.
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
	query := q.param(s.normWordsOfTerm(text))
	similarity := `word_similarity(` + query + `, k.text_norm)`
	// The rule is a bound parameter, beside the operator: a chunk of another rule is never a candidate, whatever its
	// words hold — the query and the column's words must come from one normaliser.
	q.sql = hitColumns + similarity + rankedFrom + ` WHERE ` + query + ` <% k.text_norm AND k.norm_rule = ` + q.param(int16(s.normRule))
	s.filter(q, f, allowed)
	q.add(` ORDER BY ` + similarity + ` DESC, ` + theRowKey + ` LIMIT ` + strconv.Itoa(similarLimit))
	hits, err := s.similarStatement(ctx, q)
	if err != nil {
		return nil, err
	}
	if len(hits) == 0 {
		return nil, nil
	}
	orderHits(hits)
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
func (s *Store) wordsStatement(column, indexName, asked string, f *store.Filter, allowed []string, limit int) *stmt {
	q := &stmt{}
	query, index := q.param(asked), q.param(indexName)
	rank := column + ` <@> to_bm25query(` + query + `, ` + index + `)`
	q.sql = hitColumns + `-COALESCE(` + rank + `, 0)` + rankedFrom + ` WHERE true`
	s.filter(q, f, allowed)
	q.add(` ORDER BY ` + rank + `, ` + theRowKey + ` LIMIT ` + q.param(limit))
	return q
}

// theRowKey is the second key of every search's statement: among rows at one score — one distance, one rank, one
// similarity — the bundle's slug, then the concept's path, then the chunk's place, in bytes whatever the database's
// collation, as Go compares them (byPath). So a statement's page is the same rows whatever plan answered it, and the
// order Go reads from it is the statement's own.
const theRowKey = `b.slug COLLATE "C", c.path COLLATE "C", k.ord`

// hitColumns, hitFrom and rankedFrom are what a search reads of a hit — the chunk's, its concept's and its bundle's slug, the
// concept's body head and the join
// that gives it: a chunk, its concept (one in the trash is not joined) and its bundle. hitFrom is a join the planner orders as it will: the
// grep's, whose order no index serves. rankedFrom is for the searches an index orders — the vector search, the word search and the similar
// words: the chunk leads and its concept is read by its key behind it. Its subquery stands as one — OFFSET 0 keeps the planner from
// flattening it into a join it may turn around — because `deleted_at` is a column the statistics do not know until the table is analysed
// again: a live concept is estimated as one row, and the planner would begin from the concepts, read the chunks through their key and sort
// them, the index serving nothing of the order. The plan tests pin the vector search's walk of its index.
//
// hitHeader is the concept's data as a hit carries it: its header, without the source and the body, projected in one JSONB operation —
// the whole file of a long concept would otherwise travel to the service once for every matching chunk. What a hit reads of the data
// is its head (hits); the body's head is read beside it, from the column itself.
const (
	hitHeader  = `(c.data - ARRAY['content','body','frontmatter','tags','link_paths','created_by','superseded_by']::text[])`
	hitColumns = `SELECT k.ord, COALESCE(k.data->>'heading', ''), k.text, COALESCE(k.embedding_model, ''),
	c.id, c.bundle_id, b.slug, c.path, c.type, c.status, c.version, ` + hitHeader + `, ` + bodyHead + `, ` + contentBytes + `,`
	hitFrom = ` FROM chunks k JOIN concepts c ON c.id = k.concept_id JOIN bundles b ON b.id = c.bundle_id AND c.deleted_at IS NULL`
	// rankedJoins is a chunk's concept and bundle read by its key behind it — the halfvec page's re-rank joins them
	// to the candidates' chunks the same way.
	rankedJoins = ` JOIN LATERAL (SELECT ` + conceptColumns + ` FROM concepts c
		WHERE c.id = k.concept_id AND c.deleted_at IS NULL OFFSET 0) c ON true JOIN bundles b ON b.id = c.bundle_id`
	rankedFrom = ` FROM chunks k` + rankedJoins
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
			&h.ConceptID, &h.BundleID, &h.BundleSlug, &h.Path, &h.Type, &h.Status, &h.Version, &raw, &h.BodyHead, &h.Bytes, &score); err != nil {
			return nil, fmt.Errorf("%s: %w", op, mapErr(err))
		}
		var d conceptData
		if err := json.Unmarshal(raw, &d); err != nil {
			return nil, fmt.Errorf("%s: a concept's data: %w", op, err)
		}
		h.Title, h.Description, h.TrustTier, h.StaleAfter, h.StaleMalformed = d.head()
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

// orderHits puts a search's hits in the promised order: the best score first — the nearest for the vectors, the
// best rank for the words — and among equal scores theRowKey's order. The index returns equal scores in its own
// order, and the score Go reads is rounded to float32 where the statement's was wider.
func orderHits(hits []store.Hit) {
	slices.SortStableFunc(hits, func(a, b store.Hit) int {
		return cmp.Or(cmp.Compare(b.Score, a.Score), byPath(&a, &b))
	})
}

// byPath is the row's stable key: the bundle's slug, the concept's path, the chunk's place — the statements' second
// key, in bytes. Every Go ranking of a search ends with it.
func byPath(a, b *store.Hit) int {
	return cmp.Or(cmp.Compare(a.BundleSlug, b.BundleSlug), cmp.Compare(a.Path, b.Path), cmp.Compare(a.Ord, b.Ord))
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
