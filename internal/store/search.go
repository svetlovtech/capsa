package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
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
	// Score is the cosine similarity for a vector search and the BM25 score
	// for a word search (SearchFTS); the two are not comparable.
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

// openHits reads what a search returns: the chunk texts and the concept's
// title and description. A value capsa 0.1.0 sealed is opened with the
// concept's or the chunk's AAD; anything else is read as it is.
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

// ftsQueryArgs is the search by words after the filter's six parameters: $7
// is the query's text and $8 the limit.
const ftsQuerySQL = `SELECT ` + hitColumns + `, pdb.score(k.id) AS score FROM ` + hitJoins +
	` WHERE k.text ||| $7 AND ` + filterSQL +
	` ORDER BY pdb.score(k.id) DESC, c.path, c.id, k.ord LIMIT $8`

// SearchFTS ranks the chunks by the words of the query with BM25, through
// pg_search (ParadeDB): `k.text ||| $7` tokenises the query with the indexed
// column's tokeniser — unicode_words, the default: word boundaries by UAX
// #29, lowercased — and matches a chunk carrying any of its terms;
// pdb.score(k.id) is the row's BM25 score over the installation's index. It
// is the fallback when no embedding provider answers, and the only search of
// an installation without one. Measured through the product on the benchmark
// corpus (75 questions over 5,758 chunks, 2026-12-04): docs/eval/fts_bm25.md
// and docs/eval/agentops_okf.md, beside the tsvector search it replaced (24 %
// R@5, docs/eval/fts_neutral.md).
//
// The text is a parameter and never interpolated: `|||` takes it as words to
// tokenise, so no syntax of ours reaches a query parser — unlike `@@@`,
// which parses. The match needs the ParadeDB index (database.SearchIndexName);
// without it the statement is an error ("does not contain a USING paradedb
// index"), never a scan — which is why the binary builds the index at every
// start (database.ensureSearchIndex), before any process searches. A query of
// no term (blank, or only punctuation) is asked of nothing: an empty answer.
//
// The order among equal scores is the statement's — the path, the concept,
// the chunk's place — so the answer does not depend on the plan: the scan
// hands back every match and a top-N sort cuts it, with or without the
// tie-breakers (EXPLAIN ANALYZE on a 3,000-row table of the query's shape:
// Limit → Sort (top-N heapsort) → Hash Join → Custom Scan (ParadeDB Base
// Scan) both ways, 2026-12-04).
func (r *Repo) SearchFTS(ctx context.Context, text string, f *Filter, limit int) ([]Hit, error) {
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	rows, err := r.conn().Query(ctx, ftsQuerySQL, append(filterArgs(f), text, limit)...)
	if err != nil {
		return nil, fmt.Errorf("word search: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[Hit])
	if err != nil {
		return nil, opErr("word search", err)
	}
	if err := r.openHits(out); err != nil {
		return nil, err
	}
	return out, nil
}
