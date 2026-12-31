package service

// The second stage of the search and its view: the reranker, the cut to the limit, the answer.

import (
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/svetlovtech/capsa/internal/rerank"
	"github.com/svetlovtech/capsa/internal/store"
)

// rerankStage lets the reranker order the best candidates before anything is cut to the limit; its
// scores replace the leg's, which are kept by the chunk they belong to. It runs when the request and
// the switch of the mode that answered agree it does (rerankWanted). When the reranker fails, the
// order stands and the answer says so; while the reranker's breaker stands open it is not asked, and
// the answer says that instead.
func (s *search) rerankStage(ctx context.Context, text string, st *searchState, q *Query, limit int) {
	// The reranker judges the vectors' candidates: an answer of the nearest words is its own order.
	if st.similar || !s.rerankWanted(st.mode, q) || len(st.hits) <= 1 {
		return
	}
	st.before = make(map[hitKey]float32, len(st.hits))
	for i := range st.hits {
		st.before[keyOf(&st.hits[i])] = st.hits[i].Score
	}
	// The reranker's breaker stands over its call as the embeddings' over the provider's: open, the reranker is not
	// asked, the leg's order answers at once and the reason is the pause's.
	ctx, skip, _ := s.rerankBreaker.ask(ctx)
	if skip != nil {
		st.fallback, st.fallbackClass = skip.Error(), fallbackRerankerSkipped
		return
	}
	reranked, cached, err := s.rerank(ctx, text, st.hits, limit)
	// A cached answer is no call: the breaker records what the reranker answered, never what the cache did.
	if !cached {
		s.rerankBreaker.record(err)
	}
	if err != nil {
		st.fallback, st.fallbackClass = "reranker failed: "+shortErr(err), fallbackRerankerFailed
		s.logger.Warn("capsa: reranker failed, keeping the search order", "error", err)
		return
	}
	st.mode, st.hits = st.mode+rerankSuffix, reranked
}

// rerankWanted says whether the configured reranker runs over the answer of a mode: never when none
// is configured or the request leaves it out (SkipRerank), always when the request asks for it
// (RerankOn); otherwise the switch of the leg that answered decides — the words' when the word
// search answered, the vectors' when the vector order or the fused hybrid did.
func (s *search) rerankWanted(mode string, q *Query) bool {
	switch {
	case s.reranker == nil, q.SkipRerank:
		return false
	case q.RerankOn:
		return true
	case mode == ModeVector, mode == modeHybrid:
		return s.rerankVector
	default:
		return s.rerankWords
	}
}

// order cuts a leg's answer to the limit the way of its mode: the provider's order with the lexical
// tweaks on top of it, or the diversity rule alone under BM25. A reranked order is final.
func (st *searchState) order(text string, limit int) {
	switch {
	case strings.HasSuffix(st.mode, rerankSuffix):
		return
	case st.mode == ModeVector:
		st.vecScore = vectorScores(st.hits)
		st.hits = lexRerank(st.hits, terms(text), limit)
	default:
		// BM25 is a ranking by the words themselves: the key-term boost is a vector-mode correction on a
		// cosine's scale, and on a BM25 score it would reorder what the score already weighs.
		st.hits = diversify(st.hits, limit)
	}
}

func (s *search) hitsView(st *searchState, start time.Time) *Result {
	res := &Result{Mode: st.mode, Hits: make([]Hit, 0, len(st.hits)), Fallback: st.fallback, Reranker: s.rerankerOf(st.mode), Filtered: st.filtered}
	// placed is the leg that set a hit: one leg's answer names it whole; the hybrid's names
	// each hit by the vector leg's cosines — a chunk of that map the vectors placed.
	placed := func(h *store.Hit) string {
		switch strings.TrimSuffix(st.mode, rerankSuffix) {
		case ModeVector:
			return ModeVector
		case modeHybrid:
			if _, byVector := st.vecScore[keyOf(h)]; byVector {
				return ModeVector
			}
		}
		return ModeWord
	}
	// identity is the configured model's: a chunk whose vector another identity
	// made — or none — is pending. Without a provider nothing is pending.
	identity := s.identity.chunkIdentity()
	for i := range st.hits {
		h := &st.hits[i]
		var searchScore, cosine *float32
		if sc, ok := st.before[keyOf(h)]; ok {
			searchScore = &sc
		}
		// A reranked answer carries no cosine, as it carries no confidence: the reranker's hits are its own order.
		if sc, ok := st.vecScore[keyOf(h)]; ok && !strings.HasSuffix(st.mode, rerankSuffix) {
			cosine = &sc
		}
		res.Hits = append(res.Hits, Hit{Bundle: h.BundleSlug, Path: h.Path, Type: h.Type, Title: h.Title,
			Description: shownDescription(h.Description, h.BodyHead), Status: h.Status, TrustTier: h.TrustTier,
			Stale:          h.StaleAt(start),
			Heading:        h.Heading,
			Text:           h.Text,
			Score:          h.Score,
			Version:        h.Version,
			Bytes:          h.Bytes,
			Ord:            h.Ord,
			Source:         placed(h),
			SearchScore:    searchScore,
			Cosine:         cosine,
			EmbeddingModel: h.EmbeddingModel,
			Pending:        identity != "" && h.EmbeddingModel != identity,
		})
		h.BodyHead = "" // the head is content: cleared once its line of prose is shown
	}
	res.LowConfidence = lowConfidenceOf(st)
	if st.similar {
		res.Similar = FallbackSimilar
		// The nearest words say where to look and nothing of what is there: the answer is short (nearestOnly).
		for i := range res.Hits {
			res.Hits[i].Description, res.Hits[i].Heading, res.Hits[i].Text = "", "", ""
		}
	}
	res.LatencyMs = int(time.Since(start).Milliseconds())
	return res
}

// maxSimilarHits is how many of the nearest words an answer names when they alone answered: three, the most
// similar. They are a guess at a letter — no word was found — and a listing of twenty of them, with the
// description and the snippet, read as an answer: on the repository's own measure each of five negatives got
// one of 16.0 KB on average (docs/benchmark.md).
const maxSimilarHits = 3

// nearestOnly cuts an answer of the nearest words to maxSimilarHits: the most similar, in the order the
// store answered them; a search's answer is left as long as its limit made it. The cut comes before the view,
// so the page, its reads and the query log's row count the same hits.
func (st *searchState) nearestOnly() {
	if !st.similar {
		return
	}
	st.hits = st.hits[:min(len(st.hits), maxSimilarHits)]
}

// rerankerOf is the reranker's name when it ordered an answer of this mode, "" when it did not run:
// not configured, left out by the request or by the switch of the mode, or failed.
func (s *search) rerankerOf(mode string) string {
	if strings.HasSuffix(mode, rerankSuffix) && s.reranker != nil {
		return s.reranker.Name()
	}
	return ""
}

// keepStale applies the stale filter to the candidates a search read, before the reranker chooses
// its documents and before the answer is cut: a hit the filter refuses never takes a place among
// them. A full pool still may contain too few matches. Count each rejected chunk
// once, after the legs have been merged.
func (st *searchState) keepStale(keep store.StaleFilter, now time.Time) {
	if keep.None() {
		return
	}
	kept := make([]store.Hit, 0, len(st.hits))
	for i := range st.hits {
		if st.hits[i].StaleAt(now) == (keep == store.StaleOnly) {
			kept = append(kept, st.hits[i])
		}
	}
	st.filtered, st.hits = len(st.hits)-len(kept), kept
	if len(st.hits) == 0 {
		// The mark follows the hits: an answer of the nearest words that the filter empties is an empty answer.
		st.similar = false
	}
}

// lowConfidence flags a vector answer that may have nothing behind it: no hit, a weak best score,
// or two equally close candidates. It is an advisory signal: a threshold cannot replace reading the chunks.
func lowConfidence(scores []float32) bool {
	switch {
	case len(scores) == 0, scores[0] < 0.3:
		return true
	case len(scores) > 1 && scores[0]-scores[1] < 0.01:
		return true
	default:
		return false
	}
}

// lowConfidenceOf names the doubt of an answer by the leg that answered it. The word leg reads its best
// BM25 score against the base's threshold (wordDoubt). A vector answer and a hybrid one compare the original
// cosines of the hits that reached the page — their displayed order may differ after the lexical boost,
// fusion or a hybrid rerank. A reranked vector answer has no confidence signal.
func lowConfidenceOf(st *searchState) bool {
	if st.similar {
		// Only the nearest words answered: nothing was found, and every hit is a guess at a letter.
		return true
	}
	if wordAnswered(st) {
		return wordDoubt(st)
	}
	if st.mode != ModeVector && strings.TrimSuffix(st.mode, rerankSuffix) != modeHybrid {
		return false
	}
	cosines := make([]float32, 0, len(st.hits))
	for i := range st.hits {
		if sc, ok := st.vecScore[keyOf(&st.hits[i])]; ok {
			cosines = append(cosines, sc)
		}
	}
	slices.SortFunc(cosines, func(a, b float32) int { return cmp.Compare(b, a) })
	return lowConfidence(cosines)
}

const (
	keyBoostPerTerm = 0.02
	keyBoostMax     = 0.06
	// maxPerConcept is how many chunks of one concept diversify lets among the first diversityWindow
	// hits: one, so a default page of eight hits holds eight distinct files whenever the answer has them.
	maxPerConcept   = 1
	diversityWindow = 8
)

// lexRerank applies the cheap tweaks on top of the provider's order: a small boost for chunks that
// literally contain query terms (identifiers and numbers stay findable whatever the model makes of them).
func lexRerank(hits []store.Hit, terms []string, limit int) []store.Hit {
	long := make([]string, 0, len(terms))
	for _, t := range terms {
		if utf8.RuneCountInString(t) >= 4 {
			long = append(long, t)
		}
	}
	if len(long) > 0 {
		boosted := slices.Clone(hits)
		for i := range boosted {
			text := strings.ToLower(boosted[i].Heading + " " + boosted[i].Text)
			boost := 0.0
			for _, t := range long {
				if strings.Contains(text, t) {
					boost += keyBoostPerTerm
				}
			}
			boosted[i].Score += float32(min(boost, keyBoostMax))
		}
		slices.SortStableFunc(boosted, byScoreThenPath)
		hits = boosted
	}
	return diversify(hits, limit)
}

// byScoreThenPath is the comparator of every Go ranking of a search: the best score first and, at one score, the
// row's stable key (byRowKey) — the bundle's slug, the concept's path, the chunk's place: the second key of the
// store's statements, so a leg's order and an order made of it agree, and no map's order and no unstable sort
// reaches an answer.
func byScoreThenPath(a, b store.Hit) int { //nolint:gocritic // hugeParam: slices.SortStableFunc takes a comparator's elements by value, as the closures it replaces did
	return cmp.Or(cmp.Compare(b.Score, a.Score), byRowKey(&a, &b))
}

// byRowKey compares two rows by their stable key: the bundle's slug, the concept's path, the chunk's place.
func byRowKey(a, b *store.Hit) int {
	return cmp.Or(cmp.Compare(a.BundleSlug, b.BundleSlug), cmp.Compare(a.Path, b.Path), cmp.Compare(a.Ord, b.Ord))
}

// rerank lets the configured reranker order the candidates: the best chunk of each of the first
// RerankCandidates concepts goes to it with its heading; hits under RerankMinScore are dropped, and the
// diversity rule still applies. The hits it keeps are made with the capacity of the reranker's scores —
// a score adds one hit at most — and never with the limit asked for: a request sizes no allocation here,
// and the limit cuts the answer in diversify alone. The scores are asked of the cache first: a hit answers
// what the call would and says so, and nothing else is read from it.
func (s *search) rerank(ctx context.Context, query string, hits []store.Hit, limit int) (out []store.Hit, cached bool, err error) {
	cand := onePerConcept(hits, s.rerankCandidates)
	n := len(cand)
	var key [sha256.Size]byte
	if s.rerankCache != nil {
		key = rerankKey(s.reranker.Name(), query, cand)
		if scores, ok := s.rerankCache.get(key); ok {
			return s.rerankOrdered(scores, cand, limit), true, nil
		}
	}
	texts := make([]string, n)
	for i := range n {
		if cand[i].Heading != "" {
			texts[i] = cand[i].Heading + "\n" + cand[i].Text
		} else {
			texts[i] = cand[i].Text
		}
	}
	scores, err := s.reranker.Rerank(ctx, query, texts)
	if err != nil {
		return nil, false, fmt.Errorf("rerank %s: %w", s.reranker.Name(), err)
	}
	if s.rerankCache != nil {
		s.rerankCache.put(key, scores)
	}
	return s.rerankOrdered(scores, cand, limit), false, nil
}

// rerankOrdered makes the reranker's answer of its scores: the hits under the floor are dropped, the rest
// stand by the scores and the row's key, and the diversity rule cuts them to the limit.
func (s *search) rerankOrdered(scores []rerank.Score, cand []store.Hit, limit int) []store.Hit {
	n := len(cand)
	out := make([]store.Hit, 0, len(scores))
	for _, sc := range scores {
		if sc.Index < 0 || sc.Index >= n || sc.Value < s.rerankMinScore || math.IsNaN(float64(sc.Value)) {
			continue
		}
		h := cand[sc.Index]
		h.Score = sc.Value
		out = append(out, h)
	}
	slices.SortStableFunc(out, byScoreThenPath)
	return diversify(out, limit)
}

// onePerConcept keeps, of a search's chunks in their order, the best chunk of each of the first n
// concepts: the reranker is shown documents, not chunks (2026-12-04).
func onePerConcept(hits []store.Hit, n int) []store.Hit {
	out := make([]store.Hit, 0, min(n, len(hits)))
	seen := make(map[conceptKey]struct{}, min(n, len(hits)))
	for i := range hits {
		if _, ok := seen[conceptOf(&hits[i])]; ok {
			continue
		}
		seen[conceptOf(&hits[i])] = struct{}{}
		out = append(out, hits[i])
		if len(out) == n {
			break
		}
	}
	return out
}

// diversify is the diversity rule over a leg's hits, a concept being the hit's base and its concept's id.
func diversify(hits []store.Hit, limit int) []store.Hit {
	return diversifyBy(hits, limit, conceptOf)
}

// conceptOfView is a concept of an answer's hits, as a caller outside the search reads them: the base's slug and
// the concept's path.
type conceptOfView struct{ bundle, path string }

// DiversifyAnswer is the diversity rule for a caller that ranks chunks of its own over the store and answers them as a
// search does — an arm of `capsa eval run` beside the product's own arm: the rule is the search's own, diversifyBy,
// to the letter, a concept being the hit's base and path. The hits come in their order, best first; a limit of zero
// or less answers no hit.
func DiversifyAnswer(hits []Hit, limit int) []Hit {
	return diversifyBy(hits, limit, func(h *Hit) conceptOfView { return conceptOfView{h.Bundle, h.Path} })
}

// diversifyBy is the diversity rule itself: it keeps at most maxPerConcept chunks of one concept among the first
// diversityWindow hits, so one long document cannot fill the whole answer. A hit that is the first of its concept is
// never skipped. A limit of zero or less answers no hit and makes nothing, and the slice is made with the capacity
// the answer needs at most: the number of the hits the limit names, taken from the hits and never from the limit
// alone. concept is the key of a hit's concept.
func diversifyBy[H any, K comparable](hits []H, limit int, concept func(*H) K) []H {
	if limit <= 0 {
		return nil
	}
	named := hits
	if limit < len(hits) {
		named = hits[:limit]
	}
	out := make([]H, 0, len(named))
	perConcept := map[K]int{}
	for i := range hits {
		if len(out) >= limit {
			break
		}
		h := &hits[i]
		if len(out) < diversityWindow {
			c := concept(h)
			if perConcept[c] >= maxPerConcept {
				continue
			}
			perConcept[c]++
		}
		out = append(out, *h)
	}
	return out
}

// Terms splits a text into the words the key boost of the vector search uses: lowercase runs of
// letters, digits and combining marks of at least two characters, at most 32. It is not what the word
// search matches (store.SearchFTS).
func terms(text string) []string {
	var out []string
	seen := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r)
	}) {
		if utf8.RuneCountInString(w) >= 2 && !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
		if len(out) == 32 {
			break
		}
	}
	return out
}
