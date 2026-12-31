package service

// The legs of the search and their fusion: the words, the vectors, and the two together.

import (
	"context"
	"errors"
	"slices"
	"sync"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/store"
)

// union is the lists of the states — the one leg picks from each — in one state of the mode given: the hits merge
// by score, the vector leg's cosines are one map, the fallback is the first named — never the reason of an answer
// of the plain index, which is named when the union answers by it alone —, and every hit keeps the registry's row
// of the database it was read from, by its base. A database whose legs found no row may have answered by the words
// as written or by its nearest words: they stand in the union while no database found a row — by any leg, whatever
// leg the union answers by —, the words as written before the nearest words, and the union keeps their mark; a row
// found anywhere sends them back to nothing, as in one database, where they are not asked then.
func union(mode string, states []searchState, rows []store.BundleDatabase, leg func(*searchState) []store.Hit) searchState {
	out := searchState{mode: mode, stores: make(map[string]*store.BundleDatabase)}
	var found, nearest, plain []store.Hit
	regular := false
	for i := range states {
		st := &states[i]
		// The reason of an answer of the plain index is the union's only when the union answers by it: a row found by
		// a leg in another database answers alone, and names no fallback of a database that found none.
		if out.fallback == "" && !st.asWritten {
			out.fallback, out.fallbackClass = st.fallback, st.fallbackClass
		}
		for k, v := range st.vecScore {
			if out.vecScore == nil {
				out.vecScore = make(map[hitKey]float32, len(st.vecScore)*len(states))
			}
			out.vecScore[k] = v
		}
		// The chunks the words answered stand in the union as they did in each database: the snippet of a hit
		// among them is the window around its terms (wordMatched), whatever leg the union answers by.
		out.words = append(out.words, st.words...)
		row := rows[i]
		for j := range st.hits {
			out.stores[st.hits[j].BundleID] = &row
		}
		switch {
		case st.similar:
			nearest = append(nearest, st.hits...)
		case st.asWritten:
			// An answer of the plain index stands while no database found a row: its score is never merged with
			// another index's, and in one database it is not asked beside a found row.
			plain = append(plain, st.hits...)
		default:
			found = append(found, leg(st)...)
			regular = regular || len(st.hits) > 0
		}
	}
	out.hits = found
	if len(found) == 0 && !regular {
		switch {
		case len(plain) > 0:
			out.hits, out.asWritten = plain, true
			out.fallback, out.fallbackClass = fallbackAsWrittenReason, fallbackAsWritten
		case len(nearest) > 0:
			out.hits, out.similar = nearest, true
		}
	}
	slices.SortStableFunc(out.hits, byScoreThenPath)
	return out
}

// searchLeg is the leg that answers a search and how the answer will name it: the hybrid —
// both legs at once, fused — unless the caller asked for one by name (ModeVector, ModeWord).
// One leg of the hybrid failing leaves the other to answer; each fall is named in Fallback.
// Only the vector leg names the identity whose chunks are ranked. Each leg reads as wide as
// its own reranker decision needs (candidateWidth).
func (s *search) searchLeg(ctx context.Context, repo store.Store, text string, filter *store.Filter, q *Query, limit int, qv *queryVector) (searchState, error) {
	switch q.Mode {
	case ModeWord:
		// The caller asked for the words: not a fallback, so no reason is named.
		return s.wordLeg(ctx, repo, text, filter, q, limit, "", "")
	case ModeVector:
		return s.vectorLeg(ctx, repo, text, filter, q, limit, qv)
	default:
		return s.hybridLeg(ctx, repo, text, filter, q, limit, qv)
	}
}

// wordLeg runs the word search and names its mode. The word search ranks no vector: a chunk
// waiting for one is still found by its words. reason is the fall already known — its text, and its class for
// the count — "" when the caller asked for the words.
func (s *search) wordLeg(ctx context.Context, repo store.Store, text string, filter *store.Filter, q *Query, limit int, reason, class string) (searchState, error) {
	var st searchState
	st.mode, st.fallback, st.fallbackClass = modeFTS, reason, class
	filter.EmbeddingModel = ""
	hits, err := repo.SearchFTS(ctx, text, filter, s.candidateWidth(modeFTS, q, limit))
	st.hits, st.words = hits, hits
	if err != nil {
		return st, wrap("word search", err)
	}
	s.withSimilar(ctx, repo, text, filter, q, limit, &st)
	return st, nil
}

// withSimilar is the state given, and when its legs answered no row, another answer in their place: the words as
// written first — the plain index, asked of the store the legs read (asWrittenLeg) — and where they answer no row
// too, the nearest words'. The answer says which of them answered. The nearest words are asked in the store the
// legs read — a base's own when the base lives in a database of its own.
func (s *search) withSimilar(ctx context.Context, repo store.Store, text string, filter *store.Filter, q *Query, limit int, st *searchState) {
	if len(st.hits) > 0 {
		return
	}
	if s.asWrittenLeg(ctx, repo, text, filter, s.candidateWidth(modeFTS, q, limit), st) {
		return
	}
	st.hits = s.similarLeg(ctx, repo, text, filter)
	st.similar = len(st.hits) > 0
}

// asWrittenLeg is the first fallback of an empty answer: the plain index asked with the text as written, over the
// same filter and in the store the search read — the store sends no statement under its normalisation off, the plain
// index being the search itself then. A word the normaliser cannot cut is found here: an identifier glued in lower
// case. It is asked once for any query after an empty answer, and it answers alone: its rows stand as the answer
// and the fallback is named apart — the two BM25 indexes are not one measure, so its score is merged with no
// normalised one, judged by no line of a base and kept by no history. It is a fallback, as the nearest words are,
// and leaves the state's mode to the legs: they answered in the database and found nothing, and a state's mode is
// the merge's contract (mergeStates) — another database's vectors then stand in the union, where a mode set here
// sent the union to the words alone. The answer's mode is the word search's, named where the single answer is built
// (answered). ok is false when it answered no row, or failed: its failure leaves the empty answer and is never the
// search's error.
func (s *search) asWrittenLeg(ctx context.Context, repo store.Store, text string, filter *store.Filter, width int, st *searchState) bool {
	hits, err := repo.SearchFTSAsWritten(ctx, text, filter, width)
	if err != nil {
		s.logger.Warn("capsa: the fallback of the words as written failed, asking the nearest words", "error", err)
		return false
	}
	if len(hits) == 0 {
		return false
	}
	st.hits, st.words, st.asWritten = hits, hits, true
	st.fallback, st.fallbackClass = fallbackAsWrittenReason, fallbackAsWritten
	return true
}

// similarLeg is the fallback of an empty answer: the chunks nearest to the query by trigram similarity, over
// the normalised words and the same filter, in the store the search read. It is asked when a search answered no
// row and failed not — a search that found something is ranked by its words, and nothing forgives a letter then.
// Its own failure leaves the empty answer and is never the search's error.
func (s *search) similarLeg(ctx context.Context, repo store.Search, text string, filter *store.Filter) []store.Hit {
	hits, err := repo.SearchSimilar(ctx, text, filter)
	if err != nil {
		s.logger.Warn("capsa: the fallback of the nearest words failed, answering nothing", "error", err)
		return nil
	}
	return hits
}

// vectorLeg runs the vector leg by name: chunks this identity made, and those of no recorded
// model, are the candidates (Filter.EmbeddingModel). A provider that fails — or that the breaker
// keeps from being asked — is the word search's answer, named in Fallback, and it fails for the
// whole search (queryVector).
func (s *search) vectorLeg(ctx context.Context, repo store.Store, text string, filter *store.Filter, q *Query, limit int, qv *queryVector) (searchState, error) {
	if s.providers.embedProvider() == nil {
		// No provider is configured: the word search index has every chunk (it is there from the chunk's write).
		return s.wordLeg(ctx, repo, text, filter, q, limit, "no embedding provider configured", fallbackNoProvider)
	}
	hits, err := s.vectorHits(ctx, repo, text, filter, q, limit, qv)
	if err == nil {
		return searchState{mode: ModeVector, hits: hits, vectors: hits}, nil
	}
	if reason, class, ok := providerFall(err); ok {
		return s.wordLeg(ctx, repo, text, filter, q, limit, reason, class)
	}
	// The store's vector search failed: its error is answered, as it always did. Only the
	// provider's failure is the word search's to stand in for.
	return searchState{}, err
}

// providerFall is the word search's reason and class for a failure of the vector leg that was the provider's:
// the breaker's when it stood open and the provider was not asked, the provider's own when it failed. ok is
// false when neither — the store's failure is answered as it is.
func providerFall(err error) (reason, class string, ok bool) {
	if skip, skipped := errors.AsType[*breakerError](err); skipped {
		return skip.Error(), fallbackProviderSkipped, true
	}
	if _, failed := errors.AsType[providerError](err); failed {
		return "embedding provider failed: " + shortErr(err), fallbackProviderFailed, true
	}
	return "", "", false
}

// providerError is the embeddings provider's failure to make the query's vector: the one failure of the
// vector leg the word search stands in for when the vector search is asked by name. Its text is the
// provider's error's own: the answer's fallback_reason was always the provider's failure in capsa's words.
type providerError struct{ err error }

func (e providerError) Error() string { return e.err.Error() }

func (e providerError) Unwrap() error { return e.err }

// vectorIdentity is the configured model's identity, the one a ranked chunk's vector was made by: the service's
// chunkIdentity. The search asks for that one method.
type vectorIdentity interface {
	chunkIdentity() string
}

// providerSource is the embeddings provider, read at the call: the service's. No product path writes the service's
// provider after New, and a test's line that sets it is read by the search as the indexing reads it.
type providerSource interface {
	embedProvider() embed.Provider
}

// queryVector is the query's vector made once for a search, whatever databases it asks: one call of the provider.
// The first leg that needs it makes it and every other waits for the same outcome — the vector is every store's, and
// the provider's failure is every store's too, the word search answering in each as it does in one. A provider that
// fails once and answers again cannot give one database the vectors and another the words.
type queryVector struct {
	once sync.Once
	vec  []float32
	err  error // a providerError when the provider failed
}

// of answers the query's vector, making it at its first ask. A search by the words alone, or with no provider
// configured, makes none: both answer an empty vector and no failure, and no leg asks them for it.
func (q *queryVector) of(ctx context.Context, s *search, text string) ([]float32, error) {
	q.once.Do(func() {
		p := s.providers.embedProvider()
		if p == nil {
			return
		}
		ctx, skip, _ := s.breakers.ask(ctx)
		if skip != nil {
			// The breaker stands open: the provider failed inside the pause, is not asked, and the words answer.
			q.err = skip
			return
		}
		vecs, err := p.Embed(ctx, []string{text}, embed.Query)
		s.breakers.record(err)
		if err != nil {
			q.err = providerError{err}
			s.logger.Warn("capsa: embedding provider failed, searching by words", "error", err)
			return
		}
		q.vec = vecs[0]
	})
	return q.vec, q.err
}

// vectorHits reads the vector leg with the query's vector — the search's one (queryVector.of).
func (s *search) vectorHits(ctx context.Context, repo store.Search, text string, filter *store.Filter, q *Query, limit int, qv *queryVector) ([]store.Hit, error) {
	vec, err := qv.of(ctx, s, text)
	if err != nil {
		return nil, err
	}
	f := *filter
	f.EmbeddingModel = s.identity.chunkIdentity()
	hits, err := repo.SearchVector(ctx, vec, &f, s.candidateWidth(ModeVector, q, limit))
	return hits, wrap("vector search", err)
}

// hybridLeg asks both legs at once, with the one filter, and fuses their answers by reciprocal
// rank (FuseRRF). One leg failing leaves the other to answer and the reason says which: the
// vector leg's failure — the provider's or the store's, each named as itself — is the word search's
// answer, the word search's failure is the vectors'
// order with the lexical pass on it. Both failing is the error. No provider is the words
// alone: nothing new fails.
func (s *search) hybridLeg(ctx context.Context, repo store.Store, text string, filter *store.Filter, q *Query, limit int, qv *queryVector) (searchState, error) {
	if s.providers.embedProvider() == nil {
		return s.wordLeg(ctx, repo, text, filter, q, limit, "no embedding provider configured", fallbackNoProvider)
	}
	var (
		vh, wh        []store.Hit
		vecErr, woErr error
	)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		vh, vecErr = s.vectorHits(ctx, repo, text, filter, q, limit, qv)
	}()
	go func() {
		defer wg.Done()
		f := *filter
		f.EmbeddingModel = ""
		wh, woErr = repo.SearchFTS(ctx, text, &f, s.candidateWidth(modeFTS, q, limit))
	}()
	wg.Wait()
	switch {
	case vecErr != nil && woErr != nil:
		return searchState{}, errors.Join(vecErr, woErr)
	case vecErr != nil:
		reason, class := "vector search failed: "+shortErr(vecErr), fallbackVectorFailed
		if r, c, ok := providerFall(vecErr); ok {
			// The provider failed or was not asked, not the store: the reason names it, as it always did.
			reason, class = r, c
		}
		st := searchState{mode: modeFTS, hits: wh, words: wh, fallback: reason, fallbackClass: class}
		s.withSimilar(ctx, repo, text, filter, q, limit, &st)
		return st, nil
	case woErr != nil:
		// The words failed alone: the vectors' order answers as the vector mode's does, and
		// the reason says which leg did not.
		return searchState{mode: ModeVector, hits: vh, vectors: vh, fallback: "word search failed: " + shortErr(woErr), fallbackClass: fallbackWordFailed}, nil //nolint:nilerr // one leg failing leaves the other to answer
	}
	if len(vh) == 0 && len(wh) == 0 {
		// Both legs answered no row: the words as written answer first and the nearest words after them, once
		// for the two.
		st := searchState{mode: modeHybrid, vectors: vh, words: wh}
		s.withSimilar(ctx, repo, text, filter, q, limit, &st)
		return st, nil
	}
	fused, scores := FuseRRF(vh, wh, keyOf)
	for i := range fused {
		fused[i].Score = float32(scores[i])
	}
	return searchState{mode: modeHybrid, hits: fused, vecScore: vectorScores(vh), vectors: vh, words: wh}, nil
}

func vectorScores(hits []store.Hit) map[hitKey]float32 {
	scores := make(map[hitKey]float32, len(hits))
	for i := range hits {
		scores[keyOf(&hits[i])] = hits[i].Score
	}
	return scores
}

// candidateWidth is how many chunks a search fetches: the pool the reranker and the lexical pass work
// on. Under a reranker that will order this leg's answer the pool is five candidates wide: the first
// twenty concepts of a vector order sit within its first hundred chunks (the benchmark corpus,
// 2026-12-04). Without one — none configured, or left out of this search — the pool is as wide as
// RerankCandidates and never under four times the limit: the answer is then the one of a server
// that has no reranker. Under a stale filter the limit is the widest page's: staleness is read after the store
// answered, and a small page must not hide the matches the widest one finds.
func (s *search) candidateWidth(mode string, q *Query, limit int) int {
	if !q.Stale.None() {
		limit = s.maxLimit
	}
	if !s.rerankWanted(mode, q) {
		return max(limit*4, s.rerankCandidates, facetsWidth(q))
	}
	return max(limit*4, 5*s.rerankCandidates, facetsWidth(q))
}

// facetsWidth is the least pool a search asked for its facets reads: the candidates they are counted over.
func facetsWidth(q *Query) int {
	if q.Facets {
		return FacetsCandidates
	}
	return 0
}
