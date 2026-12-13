package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/svetlovtech/capsa/internal/store"
)

// ErrInvalidQuery marks an empty search.
var ErrInvalidQuery = errors.New("capsa: query is empty")

// MaxQueryRunes bounds a search's query, in characters as the schema counted
// them when it carried the bound. A query over it is cut to its first
// MaxQueryRunes characters before anything is embedded: nothing longer
// reaches a provider.
const MaxQueryRunes = 8192

// ErrInvalidMode marks a mode that names no leg of the search.
var ErrInvalidMode = errors.New("capsa: unknown search mode (hybrid, vector or word)")

// ErrInvalidStale marks a stale filter that names none of its three values.
var ErrInvalidStale = errors.New("capsa: unknown stale filter (any, only or exclude)")

// ErrInvalidTime marks a created range's bound that is neither an RFC 3339
// stamp with its offset nor a full date.
var ErrInvalidTime = errors.New("capsa: a time must be RFC 3339 with its offset, as 2026-01-02T15:04:05+03:00, or a full date, as 2026-11-01")

// ParseTimeBound reads a created range's bound as memory_changes reads
// since_time: an RFC 3339 stamp with its offset; a full date is its midnight UTC.
func ParseTimeBound(s string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339, time.DateOnly} {
		if at, err := time.Parse(layout, s); err == nil {
			// The zero time is a filter's "this side is open": a bound that names it is refused, never
			// read as one that was not given.
			if at.IsZero() {
				return time.Time{}, ErrInvalidTime
			}
			return at, nil
		}
	}
	return time.Time{}, ErrInvalidTime
}

const (
	// ModeHybrid is the search's default: both legs asked at once, their answers fused by
	// reciprocal rank (FuseRRF, k = RRFK).
	ModeHybrid = "hybrid"
	ModeVector = "vector"
	ModeWord   = "word"
	// modeFTS is what an answer calls the word search — Result.Mode and the query log's row.
	modeFTS = "fts"
	// rerankSuffix closes the mode of an answer a reranker ordered.
	rerankSuffix = "+rerank"
)

// Query is one search.
type Query struct {
	Text string `json:"text"`
	// Bundle is a slug; "" searches every bundle the token may read.
	Bundle string   `json:"bundle"`
	Type   string   `json:"type"`
	Tags   []string `json:"tags"`
	// TagsAll makes Tags keep only the concepts that carry every tag of the
	// list; the default keeps those that carry any one of them.
	TagsAll bool `json:"tags_all,omitempty"`
	// IncludeNotCurrent also returns deprecated concepts — the tool's `include_deprecated`.
	IncludeNotCurrent bool `json:"include_deprecated"`
	// Limit is 0 for DefaultLimit.
	Limit int `json:"limit"`
	// Mode is the leg the caller asks for: "" and "hybrid" are the default — both legs at once,
	// fused; "vector" and "word" ask one leg. A vector asked for without a provider is answered
	// by the words; Fallback says so.
	Mode string `json:"mode,omitempty"`
	// SkipRerank leaves a configured reranker out of this one search, whatever the switch of the mode says.
	SkipRerank bool `json:"skip_rerank,omitempty"`
	// RerankOn asks a configured reranker for this one search, whatever the switch of the mode says.
	RerankOn bool `json:"rerank_on,omitempty"`
	// PathPrefix narrows the search to the concepts whose path starts with it ("" — any).
	PathPrefix string `json:"path_prefix,omitempty"`
	// Stale keeps the stale hits (only), leaves them out (exclude) or either ("" — any).
	Stale store.StaleFilter `json:"stale,omitempty"`
	// CreatedAfter and CreatedBefore narrow the search to the concepts first written at or after the one and at or
	// before the other: the store's time of a first write, never a document's own date. The zero leaves that side open.
	CreatedAfter  time.Time `json:"created_after,omitzero"`
	CreatedBefore time.Time `json:"created_before,omitzero"`
	// UpdatedAfter and UpdatedBefore narrow the search to the concepts last written at or after the one and at or
	// before the other: the store's time of a concept's last change, never a document's own date. The zero leaves
	// that side open.
	UpdatedAfter  time.Time `json:"updated_after,omitzero"`
	UpdatedBefore time.Time `json:"updated_before,omitzero"`
	// Where keeps the concepts whose frontmatter carries every named key with the value as its scalar
	// text; nil is no filter.
	Where map[string]string `json:"where,omitempty"`
	// Unlogged leaves the query log alone: a search the server made on its own is not one an agent asked
	// for. No transport sets it.
	Unlogged bool `json:"-"`
	// Door is the transport the search came through, for its count: one of DoorMCP, DoorAdmin and DoorAPI — a name of
	// the code, never of a request. No transport reads it from one.
	Door string `json:"-"`
}

// Hit is one result.
type Hit struct {
	Bundle      string  `json:"bundle"`
	Path        string  `json:"path"`
	Type        string  `json:"type"`
	Title       string  `json:"title"`
	Description string  `json:"description,omitempty"`
	Status      string  `json:"status"`
	TrustTier   string  `json:"trust_tier"`
	Stale       bool    `json:"stale"`
	Heading     string  `json:"heading,omitempty"`
	Text        string  `json:"text"`
	Score       float32 `json:"score"`
	Version     int     `json:"version"`
	// Ord is the chunk's place in its concept, from 0; Source is the leg that placed the hit ("vector" or
	// "word"); SearchScore is the source's score before a reranker ordered the hits. The admin route's alone.
	Ord         int      `json:"-"`
	Source      string   `json:"-"`
	SearchScore *float32 `json:"-"`
	// EmbeddingModel is the model recorded with the chunk's vector ("" for none recorded); Pending says
	// it is not the configured identity's. The admin route's alone; the vector itself is read nowhere.
	EmbeddingModel string `json:"-"`
	Pending        bool   `json:"-"`
}

// Result is a search's answer. Mode is "vector", or "fts" when the word search answered instead,
// with "+rerank" appended when a reranker ordered the candidates, and Reranker naming it then. The
// scores of the modes are not comparable.
type Result struct {
	Mode          string `json:"mode"`
	Hits          []Hit  `json:"hits"`
	LowConfidence bool   `json:"low_confidence"`
	// Fallback says why the word search answered or the reranker was skipped.
	Fallback string `json:"fallback_reason,omitempty"`
	// Similar names the fallback that answered, and does so only then: FallbackSimilar when the word search
	// found no row and the chunks nearest to the query stand in their place.
	Similar  string `json:"fallback,omitempty"`
	Reranker string `json:"reranker,omitempty"`
	// LatencyMs is how long the search took, the reranker included. The admin route's alone (`json:"-"`).
	LatencyMs int `json:"-"`
	// Filtered is how many candidates the stale filter (Query.Stale) took out of the pool before the
	// answer was chosen. A short answer after many is the pool's end, not the bundle's.
	Filtered int `json:"filtered,omitempty"`
	// QueryRunes is the query's length in characters when it was over MaxQueryRunes and was cut to
	// its first MaxQueryRunes before both legs were asked; absent when the query was searched whole.
	QueryRunes int `json:"query_runes,omitempty"`
}

// hitKey is a chunk of a search's state: its base, its concept and its place in the concept. A concept's id is
// its database's alone — each counts from its own sequence, so the first concept of every base is id 1 — and the
// base is a part of the key: two concepts of two bases never read as one.
type hitKey struct {
	bundle  string
	concept int64
	ord     int
}

// keyOf is the hit's key in a search's state.
func keyOf(h *store.Hit) hitKey {
	return hitKey{bundle: h.BundleID, concept: h.ConceptID, ord: h.Ord}
}

// conceptKey is a concept of a search's state by its base and its id.
type conceptKey struct {
	bundle  string
	concept int64
}

// conceptOf is the hit's concept in a search's state.
func conceptOf(h *store.Hit) conceptKey {
	return conceptKey{bundle: h.BundleID, concept: h.ConceptID}
}

type searchState struct {
	hits     []store.Hit
	mode     string
	fallback string
	// fallbackClass is the fallback's class — a value of a fixed set, for the count — while fallback is the
	// answer's text.
	fallbackClass string
	before        map[hitKey]float32
	filtered      int
	// vecScore is the vector leg's cosine by the chunk, the hybrid's alone: low_confidence
	// reads it, and the view names the leg that placed a hit by it.
	vecScore map[hitKey]float32
	// similar says the nearest words answered: no leg found a row.
	similar bool
	// vectors and words are the legs' answers as they came from a store, before any fusion: read when one leg
	// failed in one database and not in another (mergeStates).
	vectors, words []store.Hit
	// repo is the store one database answered from. stores stands beside it when several did — by the base of each
	// hit, which is the same in the registry and in the base's database —: the registry's row of the database the hit
	// was read from, by which its reads are grown with that database's store held again (countShown) — never the store,
	// which a later batch may have closed. Nothing resolves a store from a concept's id.
	repo   store.Store
	stores map[string]*store.BundleDatabase
}

// FallbackSimilar is what Result.Similar says when the nearest words answered.
const FallbackSimilar = "similar"

// Search ranks the chunks of the allowed bundles against the query. Every
// call is logged but a search the server made on its own (Query.Unlogged).
func (s *Service) Search(ctx context.Context, tok *store.Token, q *Query) (*Result, error) {
	start := time.Now()
	text, cutFrom, err := q.textOf()
	if err != nil {
		return nil, err
	}
	limit := s.answerLimit(q.Limit)
	filter, dbs, err := s.searchDatabases(ctx, tok, q)
	if err != nil {
		return nil, err
	}
	// A base the request names holds its store to the last use of the search; a search that names no base holds its
	// stores a batch at a time, in the search and in the counts of its show (countShown).
	defer dbs.release()
	st, err := s.searchEvery(ctx, &dbs, text, &filter, q, limit)
	if err != nil {
		return nil, err
	}
	st.keepStale(filter.Stale, start)
	s.rerankStage(ctx, text, &st, q, limit)
	st.order(text, limit)
	res := s.hitsView(st, start)
	res.QueryRunes = cutFrom
	if !q.Unlogged {
		s.logSearch(ctx, tok, text, filter.BundleID, &st, len(res.Hits), res.LowConfidence, start)
		s.countShown(ctx, shownBatches(&st, res))
		s.countSearch(q.Door, st.mode, st.fallbackClass)
	}
	return res, nil
}

// textOf reads the query a search is asked with: the spaces at its edges
// trimmed, and the whole query cut to its first MaxQueryRunes characters when
// it is longer — the cut is the bound's answer, never a refusal. cutFrom is
// the query's length in characters when it was cut, 0 when it was searched
// whole. A query of nothing but space is refused.
func (q *Query) textOf() (text string, cutFrom int, err error) {
	// Counted and cut before trimming, as the schema counted the argument it is given.
	n := utf8.RuneCountInString(q.Text)
	body := q.Text
	if n > MaxQueryRunes {
		body = cutToRunes(q.Text, MaxQueryRunes)
		cutFrom = n
	}
	text = strings.TrimSpace(body)
	if text == "" {
		return "", 0, ErrInvalidQuery
	}
	if q.Mode != "" && q.Mode != ModeHybrid && q.Mode != ModeVector && q.Mode != ModeWord {
		return "", 0, ErrInvalidMode
	}
	return text, cutFrom, nil
}

// cutToRunes is s's first n characters, never inside one.
func cutToRunes(s string, n int) string {
	count := 0
	for i := range s {
		if count == n {
			return s[:i]
		}
		count++
	}
	return s
}

// rerankStage lets the reranker order the best candidates before anything is cut to the limit; its
// scores replace the leg's, which are kept by the chunk they belong to. It runs when the request and
// the switch of the mode that answered agree it does (rerankWanted). When the reranker fails, the
// order stands and the answer says so.
func (s *Service) rerankStage(ctx context.Context, text string, st *searchState, q *Query, limit int) {
	// The reranker judges the vectors' candidates: an answer of the nearest words is its own order.
	if st.similar || !s.rerankWanted(st.mode, q) || len(st.hits) <= 1 {
		return
	}
	st.before = make(map[hitKey]float32, len(st.hits))
	for i := range st.hits {
		st.before[keyOf(&st.hits[i])] = st.hits[i].Score
	}
	reranked, err := s.rerank(ctx, text, st.hits, limit)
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
func (s *Service) rerankWanted(mode string, q *Query) bool {
	switch {
	case s.cfg.Reranker == nil, q.SkipRerank:
		return false
	case q.RerankOn:
		return true
	case mode == ModeVector, mode == ModeHybrid:
		return s.cfg.RerankVector
	default:
		return s.cfg.RerankWords
	}
}

// order cuts a leg's answer to the limit the way of its mode: the provider's order with the lexical
// tweaks on top of it, or the diversity rule alone under BM25. A reranked order is final.
func (st *searchState) order(text string, limit int) {
	switch {
	case strings.HasSuffix(st.mode, rerankSuffix):
		return
	case st.mode == ModeVector:
		st.hits = lexRerank(st.hits, Terms(text), limit)
	default:
		// BM25 is a ranking by the words themselves: the key-term boost is a vector-mode correction on a
		// cosine's scale, and on a BM25 score it would reorder what the score already weighs.
		st.hits = diversify(st.hits, limit)
	}
}

func (s *Service) hitsView(st searchState, start time.Time) *Result {
	res := &Result{Mode: st.mode, Hits: make([]Hit, 0, len(st.hits)), Fallback: st.fallback, Reranker: s.rerankerOf(st.mode), Filtered: st.filtered}
	// placed is the leg that set a hit: one leg's answer names it whole; the hybrid's names
	// each hit by the vector leg's cosines — a chunk of that map the vectors placed.
	placed := func(h *store.Hit) string {
		switch strings.TrimSuffix(st.mode, rerankSuffix) {
		case ModeVector:
			return ModeVector
		case ModeHybrid:
			if _, byVector := st.vecScore[keyOf(h)]; byVector {
				return ModeVector
			}
		}
		return ModeWord
	}
	// identity is the configured model's: a chunk whose vector another identity
	// made — or none — is pending. Without a provider nothing is pending.
	identity := s.chunkIdentity()
	for i := range st.hits {
		h := &st.hits[i]
		var search *float32
		if sc, ok := st.before[keyOf(h)]; ok {
			search = &sc
		}
		res.Hits = append(res.Hits, Hit{Bundle: h.BundleSlug, Path: h.Path, Type: h.Type, Title: h.Title,
			Description: h.Description, Status: h.Status, TrustTier: h.TrustTier,
			Stale:          h.StaleAt(start),
			Heading:        h.Heading,
			Text:           h.Text,
			Score:          h.Score,
			Version:        h.Version,
			Ord:            h.Ord,
			Source:         placed(h),
			SearchScore:    search,
			EmbeddingModel: h.EmbeddingModel,
			Pending:        identity != "" && h.EmbeddingModel != identity,
		})
	}
	res.LowConfidence = lowConfidenceOf(&st)
	if st.similar {
		res.Similar = FallbackSimilar
	}
	res.LatencyMs = int(time.Since(start).Milliseconds())
	return res
}

// logSearch writes what ends a search — a row of the query log and the token's `last_used_at` —
// and neither is awaited: a flush of the write-ahead log on every search cost 78.5 ms p50 against
// 12.9 (2026-12-05). Nothing reads either back to decide anything.
func (s *Service) logSearch(ctx context.Context, tok *store.Token, text, bundleID string, st *searchState, answered int, low bool, start time.Time) {
	var top *float32
	if len(st.hits) > 0 {
		top = &st.hits[0].Score
	}
	// The row keeps the search's own signal: low with a result, and never without one. A reader of what
	// the agents did not find takes a line for weak from this key alone.
	weak := answered > 0 && low
	_ = s.repo.QueryLog(ctx, tok.ID, "memory_search", text, bundleID, st.mode, time.Since(start), answered, top, hitKeys(st.hits), &weak, store.Unawaited())
	// The token's last use is the journal's note (TokenUsed): once a minute for a token, never a write a search.
}

// hitKeys are the concepts a search answered — the keys (`slug/path`) of its first
// store.QueryLogHits hits, a concept once, in the answer's order: identifiers alone. A concept is its base's
// and its id's: the first concept of two bases are two.
func hitKeys(hits []store.Hit) []string {
	if len(hits) > store.QueryLogHits {
		hits = hits[:store.QueryLogHits]
	}
	seen := make(map[conceptKey]struct{}, len(hits))
	out := make([]string, 0, len(hits))
	for i := range hits {
		if _, twice := seen[conceptOf(&hits[i])]; twice {
			continue
		}
		seen[conceptOf(&hits[i])] = struct{}{}
		out = append(out, hits[i].BundleSlug+"/"+hits[i].Path)
	}
	return out
}

// answerLimit is how many hits a search answers with: the limit asked for, 0 the default, nothing above MaxLimit.
func (s *Service) answerLimit(n int) int {
	if n == 0 {
		return s.cfg.DefaultLimit
	}
	return min(max(n, 1), s.cfg.MaxLimit)
}

// rerankerOf is the reranker's name when it ordered an answer of this mode, "" when it did not run:
// not configured, left out by the request or by the switch of the mode, or failed.
func (s *Service) rerankerOf(mode string) string {
	if strings.HasSuffix(mode, rerankSuffix) {
		return s.cfg.RerankerName()
	}
	return ""
}

// keepStale applies the stale filter to the candidates a search read, before the reranker chooses
// its documents and before the answer is cut: a hit the filter refuses never takes a place among
// them. The pool is read four times the limit wide, so the answer keeps its length while every
// fourth candidate or fewer is refused; past that it comes short, and filtered says how many went.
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

// lowConfidenceOf reads the answer's advisory signal where the cosines are: the vector mode's
// order is their order (a reranked answer carries the reranker's scores, and is not low); the
// hybrid reads them from the vector leg of the hits kept, best first —
// a hit the vectors did not return is not low by itself. A word answer has no cosine to read.
func lowConfidenceOf(st *searchState) bool {
	var cosines []float32
	switch strings.TrimSuffix(st.mode, rerankSuffix) {
	case ModeVector:
		if strings.HasSuffix(st.mode, rerankSuffix) {
			// The reranker's scores stand where the cosines were: nothing is read from them.
			return false
		}
		cosines = make([]float32, len(st.hits))
		for i := range st.hits {
			cosines[i] = st.hits[i].Score
		}
	case ModeHybrid:
		for i := range st.hits {
			if sc, byVector := st.vecScore[keyOf(&st.hits[i])]; byVector {
				cosines = append(cosines, sc)
			}
		}
		slices.SortFunc(cosines, func(a, b float32) int { return cmp.Compare(b, a) })
	default:
		return false
	}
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
		slices.SortStableFunc(boosted, func(a, b store.Hit) int { return cmp.Compare(b.Score, a.Score) })
		hits = boosted
	}
	return diversify(hits, limit)
}

// rerank lets the configured reranker order the candidates: the best chunk of each of the first
// RerankCandidates concepts goes to it with its heading; hits under RerankMinScore are dropped, and the
// diversity rule still applies.
func (s *Service) rerank(ctx context.Context, query string, hits []store.Hit, limit int) ([]store.Hit, error) {
	cand := onePerConcept(hits, s.cfg.RerankCandidates)
	n := len(cand)
	texts := make([]string, n)
	for i := range n {
		if cand[i].Heading != "" {
			texts[i] = cand[i].Heading + "\n" + cand[i].Text
		} else {
			texts[i] = cand[i].Text
		}
	}
	scores, err := s.cfg.Reranker.Rerank(ctx, query, texts)
	if err != nil {
		return nil, fmt.Errorf("rerank %s: %w", s.cfg.Reranker.Name(), err)
	}
	out := make([]store.Hit, 0, min(limit, len(scores)))
	for _, sc := range scores {
		if sc.Index < 0 || sc.Index >= n || sc.Value < s.cfg.RerankMinScore || math.IsNaN(float64(sc.Value)) {
			continue
		}
		h := cand[sc.Index]
		h.Score = sc.Value
		out = append(out, h)
	}
	slices.SortStableFunc(out, func(a, b store.Hit) int { return cmp.Compare(b.Score, a.Score) })
	return diversify(out, limit), nil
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

// diversify keeps at most maxPerConcept chunks of one concept among the first diversityWindow
// hits, so one long document cannot fill the whole answer. A hit that is the first of its concept is
// never skipped. A limit of zero or less answers no hit and makes nothing, and the slice is made
// with the capacity the answer needs at most: the number of the hits the limit names, taken from
// the hits and never from the limit alone.
func diversify(hits []store.Hit, limit int) []store.Hit {
	if limit <= 0 {
		return nil
	}
	named := hits
	if limit < len(hits) {
		named = hits[:limit]
	}
	out := make([]store.Hit, 0, len(named))
	perConcept := map[conceptKey]int{}
	for i := range hits {
		if len(out) >= limit {
			break
		}
		h := &hits[i]
		if len(out) < diversityWindow {
			c := conceptOf(h)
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
func Terms(text string) []string {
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

// shortErr keeps a provider error to one short line for logs and results.
func shortErr(err error) string {
	s := err.Error()
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s[:min(len(s), 160)]
}

// wrap adds the operation to an error of the repository layer; the sentinel errors stay reachable through errors.Is.
func wrap(op string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", op, err)
}

// RefreshSearchStatistics makes the searches' statistics fresh through the store — in the home and in every base's
// database of the registry, one after another, as every pass of a command that changes content —: the two commands
// that change content — `capsa import` and `capsa index` — end with it, and nothing on the server calls it
// (autovacuum is the database's own there). A role that may not run it is store.ErrAnalyzeDenied, in whichever
// database it was refused; a database that cannot be opened is named and left out.
func (s *Service) RefreshSearchStatistics(ctx context.Context) error {
	return wrap("refresh the search statistics", s.walkDatabases(ctx, "refresh_search_statistics", func(ctx context.Context, repo store.Store, _ string) error {
		return repo.RefreshSearchStatistics(ctx)
	}))
}
