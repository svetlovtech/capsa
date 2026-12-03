package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// Filter narrows a search.
type Filter struct {
	// BundleID limits to one bundle ("" = every bundle).
	BundleID string
	// Type limits to one concept type ("" = any).
	Type string
	// Tags limits to concepts carrying at least one of the tags.
	Tags []string
	// IncludeNotCurrent also returns deprecated concepts and concepts of an
	// unknown status; current knowledge is draft and stable (OKF §5.4).
	IncludeNotCurrent bool
	// BundleIDs limits to these bundles regardless of BundleID: the bundle
	// restriction of the calling token, which must hold in every search mode
	// whether or not the request names a bundle. nil means no restriction.
	BundleIDs []string
	// EmbeddingModel is the model the query vector was made with: a chunk
	// whose vector another model made is never mixed into the ranking. A
	// vector of no recorded model — made before the identity was kept — is a
	// candidate for every model: the mixing this prevents is a vector of
	// another known model, and in the common case an unrecorded one is the
	// very model still configured. It is ranked, and pending: the worker and
	// `capsa index` make it again with the model recorded. The vector search
	// requires a model; the full-text search leaves it empty (no
	// restriction: a chunk waiting for its vector is still found by its words).
	EmbeddingModel string
}

// Hit is one chunk a search returned.
type Hit struct {
	ConceptID      int64      `db:"concept_id"`
	BundleID       string     `db:"bundle_id"`
	BundleSlug     string     `db:"bundle_slug"`
	Path           string     `db:"path"`
	Type           string     `db:"type"`
	Title          string     `db:"title"`
	Description    string     `db:"description"`
	Status         string     `db:"status"`
	TrustTier      string     `db:"trust_tier"`
	StaleAfter     *time.Time `db:"stale_after"`
	StaleMalformed bool       `db:"stale_malformed"`
	Ord            int        `db:"ord"`
	Heading        string     `db:"heading"`
	Text           string     `db:"text"`
	Version        int        `db:"version"`
	// Score is the cosine similarity for a vector search and ts_rank_cd for
	// a full-text one; the two are not comparable.
	Score float32 `db:"score"`
}

const hitColumns = `c.id AS concept_id, c.bundle_id AS bundle_id, b.slug AS bundle_slug, c.path AS path,
	c.type AS type, c.title AS title, c.description AS description, c.status AS status,
	c.trust_tier AS trust_tier, c.stale_after AS stale_after, c.stale_malformed AS stale_malformed,
	k.ord AS ord, k.heading AS heading, k.text AS text, c.version AS version`

// filterSQL is the WHERE clause of both searches; its parameters are $1..$6.
const filterSQL = `($1::uuid IS NULL OR c.bundle_id = $1::uuid)
	AND (cardinality($5::uuid[]) = 0 OR c.bundle_id = ANY($5::uuid[]))
	AND ($2::text IS NULL OR c.type = $2::text)
	AND (cardinality($3::text[]) = 0 OR c.tags && $3::text[])
	AND ($4::boolean OR c.status IN ('draft', 'stable'))
	AND ($6::text IS NULL OR k.embedding_model IS NULL OR k.embedding_model = $6::text)`

const hitJoins = `memory_chunks k
	JOIN memory_concepts c ON c.id = k.concept_id
	JOIN memory_bundles b ON b.id = c.bundle_id`

func filterArgs(f *Filter) []any {
	var bundleID, typ, model any
	if f.BundleID != "" {
		bundleID = f.BundleID
	}
	if f.Type != "" {
		typ = f.Type
	}
	if f.EmbeddingModel != "" {
		model = f.EmbeddingModel
	}
	return []any{bundleID, typ, toArray(f.Tags), f.IncludeNotCurrent, toArray(f.BundleIDs), model}
}

// SearchVector ranks the embedded chunks by cosine similarity to the query
// vector. The candidates are the chunks whose vector the query's model made
// and the chunks of no recorded model (Filter.EmbeddingModel); a vector
// another model left is never ranked.
//
// The SQL orders by the distance alone: that is the one form the HNSW index
// can answer (pgvector: the ORDER BY must be the distance operator). With
// the tie-breakers in the statement — `ORDER BY distance, c.id, k.ord`, as
// it was — the planner could not use the index at all, forced to it or not,
// and took the concept b-tree and a sort instead (measured on this box,
// scratch pgvector 0.8.7, 2026-12-03). The order among equal distances is
// set here instead (orderHits), so the answer reads the same as it did.
// Until the index exists (database.VectorIndexMinRows) the scan is exact.
func (r *Repo) SearchVector(ctx context.Context, query []float32, f *Filter, limit int) ([]Hit, error) {
	if len(query) != VectorDim {
		return nil, fmt.Errorf("query vector has %d dimensions, want %d", len(query), VectorDim)
	}
	if !validVector(query) {
		return nil, errors.New("query vector is unusable: NaN, Inf or all zero")
	}
	if f.EmbeddingModel == "" {
		return nil, errors.New("vector search needs the model the query vector was made with: without it a chunk of another model would be ranked beside it")
	}
	q := vectorLiteral(query)
	rows, err := r.conn().Query(ctx, `SELECT `+hitColumns+`, 1 - (k.embedding <=> $7::halfvec) AS score FROM `+hitJoins+
		` WHERE k.embedding IS NOT NULL AND `+filterSQL+
		` ORDER BY k.embedding <=> $7::halfvec LIMIT $8`,
		append(filterArgs(f), q, limit)...)
	if err != nil {
		return nil, fmt.Errorf("vector search: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[Hit])
	if err != nil {
		return nil, opErr("vector search", err)
	}
	if err := r.openHits(out); err != nil {
		return nil, err
	}
	orderHits(out)
	return out, nil
}

// orderHits puts a vector search's candidates in the order the answer
// promises: the nearest first, and among equal distances the older concept
// first, then the chunk's place. The database returns equal distances in
// any order (the exact scan's top-N sort is not stable, and the index's is
// the graph's); the answer must not depend on it.
func orderHits(hits []Hit) {
	slices.SortStableFunc(hits, func(a, b Hit) int {
		if c := cmp.Compare(b.Score, a.Score); c != 0 {
			return c
		}
		if c := cmp.Compare(a.ConceptID, b.ConceptID); c != 0 {
			return c
		}
		return cmp.Compare(a.Ord, b.Ord)
	})
}

// openHits opens what a search returns: the chunk texts (the reranker and
// the agent read plaintext; only the database holds it sealed) and the
// concept's title and description, sealed by the row write with the concept's
// AAD — the same factories UpsertConcept seals them with (store.go).
func (r *Repo) openHits(hits []Hit) error {
	for i := range hits {
		chunk := chunkAAD(hits[i].ConceptID, hits[i].Ord)
		concept := conceptAAD(hits[i].BundleID, hits[i].Path)
		var err error
		if hits[i].Heading, err = r.open(hits[i].Heading, chunk+"heading"); err != nil {
			return err
		}
		if hits[i].Text, err = r.open(hits[i].Text, chunk+"text"); err != nil {
			return err
		}
		if hits[i].Title, err = r.open(hits[i].Title, concept+"title"); err != nil {
			return err
		}
		if hits[i].Description, err = r.open(hits[i].Description, concept+"description"); err != nil {
			return err
		}
	}
	return nil
}

// SearchFTS ranks the chunks by full-text relevance. The terms come from
// the service; ftsQuery splits them: a word goes through the configured
// text-search configuration and is matched as a prefix, a term of an
// unspaced script by its bigrams (fts.go). It is the fallback when no
// embedding provider answered, and the weaker signal of the three: measured
// through the product on the benchmark corpus (75 questions over 5,758
// chunks, 2026-12-03) it found 24 % R@5, where the benchmark's grep over the
// files found 37 % and the vectors 91–93 % — docs/eval/fts_neutral.md and
// docs/eval/models_strict.md. It does not beat grepping the files.
func (r *Repo) SearchFTS(ctx context.Context, terms []string, f *Filter, limit int) ([]Hit, error) {
	words, fragments := ftsQuery(terms, r.configName() == noDictionary)
	if len(words) == 0 && len(fragments) == 0 {
		return nil, nil
	}
	rows, err := r.conn().Query(ctx, `WITH lex AS (
		SELECT DISTINCT l AS lexeme
		FROM unnest($7::text[]) AS t(word),
		LATERAL unnest(tsvector_to_array(to_tsvector('`+r.configName()+`', t.word))) AS l(lexeme)
	), q AS (
		SELECT to_tsquery('simple', NULLIF(array_to_string(ARRAY[
			(SELECT string_agg(quote_literal(lexeme) || ':*', ' | ') FROM lex),
			(SELECT string_agg(fragment, ' | ') FROM unnest($9::text[]) AS b(fragment))
		], ' | '), '')) AS tsq
	)
	SELECT `+hitColumns+`, ts_rank_cd(k.tsv, q.tsq, 1) AS score FROM q, `+hitJoins+
		` WHERE q.tsq IS NOT NULL AND k.tsv @@ q.tsq AND `+filterSQL+
		` ORDER BY score DESC, c.path, k.ord LIMIT $8`,
		append(filterArgs(f), toArray(words), limit, toArray(fragments))...)
	if err != nil {
		return nil, fmt.Errorf("full-text search: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[Hit])
	if err != nil {
		return nil, opErr("full-text search", err)
	}
	if err := r.openHits(out); err != nil {
		return nil, err
	}
	return out, nil
}
