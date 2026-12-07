package store

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"unicode"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// SearchVector ranks the embedded chunks by cosine similarity to the query
// vector. The candidates are the chunks whose vector the query's model made
// and the chunks of no recorded model (Filter.EmbeddingModel); a vector
// another model left is never ranked, and a chunk with no vector is no
// candidate. Everything Filter names is a prefilter — the token's bundle
// restriction, the type, the tags, the current statuses — on the walk from
// the concepts to their chunks, before the ranking: never a filter after a
// whole-index search, where an excluded hit would still consume the limit.
// The engine cuts to limit and orders by the distance alone; the order among
// equal scores is set here (orderHits), so the answer does not depend on the
// index. Score is the cosine similarity. The query vector is the
// repository's width (NewDim); another is refused before anything is sent.
func (r *Repo) SearchVector(ctx context.Context, query []float32, f *Filter, limit int) ([]Hit, error) {
	if r.dim <= 0 {
		return nil, errors.New("vector search needs the width of the configured model: this store has none")
	}
	if len(query) != r.dim {
		return nil, fmt.Errorf("query vector has %d dimensions, want %d", len(query), r.dim)
	}
	if !validVector(query, r.dim) {
		return nil, errors.New("query vector is unusable: NaN, Inf or all zero")
	}
	if f.EmbeddingModel == "" {
		return nil, errors.New("vector search needs the model the query vector was made with: without it a chunk of another model would be ranked beside it")
	}
	return r.search(ctx, f, limit, r.vectorMode(f.EmbeddingModel, query), "vector search")
}

// SearchFTS ranks the chunks by the words of the query with BM25, over the
// same prefilter as the vector search. It is the fallback when no embedding
// provider answers, and the only search of an installation without one: it
// ranks no vector, so a chunk waiting for one is still found by its words.
//
// The word search names no language. The index's tokeniser is the engine's:
// lowercased runs of Unicode letters and digits, everything else separating
// terms — `_` and `-` split an identifier, an apostrophe splits a word, a
// run of Han or kana characters is one term — with no stemming and no
// prefix; the terms are ORed; the heading is not matched; the statistics
// are the installation's. The text is a parameter: no syntax of ours
// reaches a query parser. A query with no letter or digit is asked of
// nothing: an empty answer.
func (r *Repo) SearchFTS(ctx context.Context, text string, f *Filter, limit int) ([]Hit, error) {
	if !hasTerm(text) {
		return nil, nil
	}
	if r.norm {
		// The opt-in normalisation (CAPSA_FTS_NORM=1): the chunks' `text_norm`
		// is ranked, the query made by the same normaliser (fts_norm.go).
		return r.search(ctx, f, limit, wordsMode(normWords(text), PropTextNorm), "word search")
	}
	return r.search(ctx, f, limit, wordsMode(text, propText), "word search")
}

// searchMode is how one search ranks the candidate chunks: the property the
// score is read from, the chunks that are ranked (keep; nil: every chunk),
// and the search step itself.
type searchMode struct {
	score string
	keep  func(q *helix.ReadQueryBuilder) helix.Predicate
	rank  func(chunks *helix.Traversal, q *helix.ReadQueryBuilder, k helix.ParamRef) *helix.Traversal
}

// vectorMode is the vector search: a chunk is ranked when it has a vector
// made by the configured model, or one of no recorded model — made before
// the model was kept, the very model still configured in the common case,
// which the worker makes again with its model recorded. An unrecorded vector
// is ranked only at the first width (FirstVectorDim): no identity was
// recorded while it was the only width there was, so an unrecorded vector is
// that wide — at another width it is another width's vector, and is never
// ranked beside the configured one (it is pending, and made again).
func (r *Repo) vectorMode(model string, query []float32) searchMode {
	return searchMode{
		score: "$distance",
		keep: func(q *helix.ReadQueryBuilder) helix.Predicate {
			fresh := helix.PredEq("embedding_model", q.ParamString("model", model))
			if r.dim == FirstVectorDim {
				fresh = helix.PredOr(helix.PredIsNull("embedding_model"), fresh)
			}
			return helix.PredAnd(helix.PredIsNotNull("embedding"), fresh)
		},
		rank: func(chunks *helix.Traversal, q *helix.ReadQueryBuilder, k helix.ParamRef) *helix.Traversal {
			return chunks.VectorSearchNodesWithin(helixdb.LabelChunk, "embedding", q.ParamArray("vec", query, helix.ParamTypeF32()), k)
		},
	}
}

// wordsMode is the word search: every chunk is a candidate, ranked by the
// property named — a chunk's `text`, or its `text_norm` under the opt-in
// normalisation.
func wordsMode(text, prop string) searchMode {
	return searchMode{
		score: "$score",
		rank: func(chunks *helix.Traversal, q *helix.ReadQueryBuilder, k helix.ParamRef) *helix.Traversal {
			return chunks.TextSearchNodesWithin(helixdb.LabelChunk, prop, q.ParamString("q", text), k)
		},
	}
}

// search is one read request of either mode: the allowed bundles' concepts
// (under the type and the status filters), their chunks (under the mode's),
// the ranking, and each hit with its chunk, its concept and the score.
func (r *Repo) search(ctx context.Context, f *Filter, limit int, m searchMode, op string) ([]Hit, error) {
	allowed, ok := allowedBundles(f)
	if !ok || limit <= 0 {
		return nil, nil // a bundle outside the token's restriction, or nothing asked: no request
	}
	q := searchQuery(f, limit, m, allowed)
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("hits"), &out); err != nil {
		return nil, opErr(op, codedError{err})
	}
	return searchHits(out["hits"], m, op)
}

// searchQuery is the request of either mode: the allowed bundles' concepts
// (under the type and the status filters), their chunks (under the mode's),
// the ranking, and each hit with its chunk, its concept and the score.
func searchQuery(f *Filter, limit int, m searchMode, allowed []string) *helix.ReadQueryBuilder {
	q := helix.ReadQuery("search")
	k := q.ParamI64("k", int64(limit))
	concepts := allowedConcepts(q, f, allowed)
	if f.Type != "" {
		concepts = concepts.Where(helix.PredEq(propType, q.ParamString(propType, f.Type)))
	}
	if !f.IncludeNotCurrent {
		concepts = concepts.Where(helix.PredIsIn(propStatus, currentStatuses))
	}
	chunks := concepts.Out(helixdb.EdgeHasChunk)
	if m.keep != nil {
		chunks = chunks.Where(m.keep(q))
	}
	q.VarAs("hits", m.rank(chunks, q, k).
		Bind("hit").
		In(helixdb.EdgeHasChunk).
		ProjectBindings(
			helix.ProjectNamedBinding("hit", m.score, "score"),
			helix.ProjectNamedBinding("hit", "ord", "ord"),
			helix.ProjectNamedBinding("hit", "heading", "heading"),
			helix.ProjectNamedBinding("hit", propText, propText),
			helix.ProjectNamedBinding("hit", "embedding_model", "embedding_model"),
			helix.ProjectCurrentBinding(propID, "concept_id"),
			helix.ProjectCurrentBinding(propPath, propPath),
			helix.ProjectCurrentBinding(propType, propType),
			helix.ProjectCurrentBinding(propTitle, propTitle),
			helix.ProjectCurrentBinding(propDescription, propDescription),
			helix.ProjectCurrentBinding(propStatus, propStatus),
			helix.ProjectCurrentBinding("trust_tier", "trust_tier"),
			helix.ProjectCurrentBinding("stale_after", "stale_after"),
			helix.ProjectCurrentBinding("stale_malformed", "stale_malformed"),
			helix.ProjectCurrentBinding(propVersion, propVersion),
			helix.ProjectCurrentBinding("bundle", "bundle"),
			helix.ProjectCurrentBinding("bundle_id", "bundle_id"),
		))
	return q
}

// searchHits is the answer of either mode: each row a hit, and the order of
// the mode — the vectors by the score once cosine's distance is made a score
// again, the words by BM25.
func searchHits(raw json.RawMessage, m searchMode, op string) ([]Hit, error) {
	rows, err := Rows(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	hits := make([]Hit, 0, len(rows))
	for i := range rows {
		h, err := hitOf(&rows[i])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", op, err)
		}
		hits = append(hits, h)
	}
	if m.score == "$distance" {
		// cosine `$distance` is (1 − cos) / 2.
		for i := range hits {
			hits[i].Score = 1 - 2*hits[i].Score
		}
		orderHits(hits)
	} else {
		orderWords(hits)
	}
	return hits, nil
}

// allowedConcepts is where the walk to the chunks starts: the concepts of
// the allowed bundles — the token's restriction is the traversal's start,
// read from the `bundle_id` index — or, with tags, the concepts that carry
// one of them, a tag being an edge to a Tag node (the engine has no
// predicate of membership over an array); the restriction is then a
// predicate on the concepts reached.
func allowedConcepts(q *helix.ReadQueryBuilder, f *Filter, allowed []string) *helix.Traversal {
	bundles := func() helix.ParamRef { return q.ParamArray("bundles", allowed, helix.ParamTypeString()) }
	if len(f.Tags) > 0 {
		tags := q.ParamArray("tags", f.Tags, helix.ParamTypeString())
		concepts := helix.G().NWithLabelWhere(helixdb.LabelTag, helix.SourceIsIn(propName, tags)).In(helixdb.EdgeHasTag).Dedup()
		if len(allowed) > 0 {
			return concepts.Where(helix.PredIsIn("bundle_id", bundles()))
		}
		return concepts
	}
	if len(allowed) > 0 {
		return helix.G().NWithLabelWhere(helixdb.LabelConcept, helix.SourceIsIn("bundle_id", bundles()))
	}
	return helix.G().NWithLabel(helixdb.LabelConcept)
}

// allowedBundles is the ids of the bundles a search may read: the bundle
// asked for, inside the token's restriction. ok is false when that bundle is
// outside the restriction — no hits, and no request.
func allowedBundles(f *Filter) (ids []string, ok bool) {
	if len(f.BundleIDs) == 0 {
		if f.BundleID == "" {
			return nil, true
		}
		return []string{f.BundleID}, true
	}
	if f.BundleID == "" {
		return f.BundleIDs, true
	}
	// A bundle is named: it alone is searched, and only inside the
	// restriction — the service refuses a foreign one before, and this holds
	// with no service at all.
	return []string{f.BundleID}, slices.Contains(f.BundleIDs, f.BundleID)
}

// hitOf is one hit as the request answered it: the chunk's, the concept's
// and the score's properties. A property answered as null is an absent one.
func hitOf(row *Row) (Hit, error) {
	present := Row{props: make(map[string]json.RawMessage, len(row.props))}
	for _, key := range row.Keys() {
		if raw, _ := row.Raw(key); !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			present.props[key] = raw
		}
	}
	h := Hit{
		ConceptID:      present.Int64("concept_id"),
		BundleID:       present.Str("bundle_id"),
		BundleSlug:     present.Str("bundle"),
		Path:           present.Str(propPath),
		Type:           present.Str(propType),
		Title:          present.Str(propTitle),
		Description:    present.Str(propDescription),
		Status:         present.Str(propStatus),
		TrustTier:      present.Str("trust_tier"),
		StaleAfter:     present.TimePtr("stale_after"),
		StaleMalformed: present.Bool("stale_malformed"),
		Ord:            present.Int("ord"),
		Heading:        present.Str("heading"),
		Text:           present.Str(propText),
		Version:        present.Int(propVersion),
		Score:          present.Float32("score"),
		EmbeddingModel: present.Str("embedding_model"),
	}
	return h, errors.Join(row.Err(), present.Err())
}

// orderHits puts a vector search's candidates in the order the answer
// promises: the nearest first, and among equal scores the older concept
// first, then the chunk's place. The engine returns equal distances by node
// id; the answer must not depend on it.
func orderHits(hits []Hit) {
	slices.SortStableFunc(hits, func(a, b Hit) int {
		return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(a.ConceptID, b.ConceptID), cmp.Compare(a.Ord, b.Ord))
	})
}

// orderWords puts a word search's candidates in the order the old statement
// promised: the best score first, and among equal scores the path, the
// concept, the chunk's place.
func orderWords(hits []Hit) {
	slices.SortStableFunc(hits, func(a, b Hit) int {
		return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(a.Path, b.Path), cmp.Compare(a.ConceptID, b.ConceptID), cmp.Compare(a.Ord, b.Ord))
	})
}

// hasTerm reports whether the text has a word the index can find: a letter
// or a digit. Everything else separates terms, so a query of punctuation
// alone names none.
func hasTerm(text string) bool {
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

// codedError is a failed request's error with the server's message hidden
// behind its code. A search carries a query text as a parameter, and whether
// an error text echoes a parameter is unknown: content never reaches an
// error (AGENTS.md rule 1). The original stays reachable to errors.As; an
// error that is not the server's answer — the client's own — is worded as it
// was.
type codedError struct{ err error }

func (e codedError) Error() string {
	if code := helixdb.CodeOf(e.err); code != "" {
		return "helixdb: " + code
	}
	return e.err.Error()
}

func (e codedError) Unwrap() error { return e.err }
