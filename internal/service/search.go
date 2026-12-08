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

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/store"
)

// ErrInvalidQuery marks an empty search.
var ErrInvalidQuery = errors.New("capsa: query is empty")

// ErrInvalidMode marks a mode that names no leg of the search.
var ErrInvalidMode = errors.New("capsa: unknown search mode (vector or word)")

// The legs a search has; Query.Mode names one, or "" for the server's choice.
const (
	ModeVector = "vector"
	ModeWord   = "word"
	// modeFTS is what an answer calls the word leg — Result.Mode and the
	// query log's row — whoever chose it: the caller, or a provider that
	// could not answer.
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
	// IncludeNotCurrent also returns deprecated concepts — the tool's
	// `include_deprecated`.
	IncludeNotCurrent bool `json:"include_deprecated"`
	// Limit is 0 for DefaultLimit.
	Limit int `json:"limit"`
	// Mode is the leg the caller asks for: "" is the server's choice — the
	// vector search when a provider answers, the word search otherwise;
	// "vector" and "word" name one. The tools send "" alone: the console's
	// playground is the one caller that names a leg, to set the legs side by
	// side. A vector asked for without a provider is answered by the words,
	// and Fallback says so.
	Mode string `json:"mode,omitempty"`
	// SkipRerank leaves a configured reranker out of this one search.
	SkipRerank bool `json:"skip_rerank,omitempty"`
	// Unlogged leaves the query log alone: a search the server made on its
	// own — the context of a claim, by the task's title — is not one an
	// agent asked for, and the call that made it is audited itself. No door
	// sets it: `json:"-"` keeps the log the measure it is.
	Unlogged bool `json:"-"`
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
	// Ord is the chunk's place in its concept, from 0; Source is the leg
	// that placed the hit ("vector" or "word"); SearchScore is the source's
	// score before a reranker ordered the hits. The three explain a hit to a
	// person and are the admin route's alone (internal/api): memory_search
	// answers none of them — `json:"-"` keeps the tool's answer as it was.
	Ord         int      `json:"-"`
	Source      string   `json:"-"`
	SearchScore *float32 `json:"-"`
	// EmbeddingModel is the model recorded with the chunk's vector ("" for
	// none recorded) and Pending says it is not the configured identity's —
	// no vector, another model's or one of no recorded model: the index pass
	// makes it again. The two explain a hit's place in the word leg — a
	// chunk found by its words while its vector waits. The admin route's
	// alone; the vector itself is read nowhere.
	EmbeddingModel string `json:"-"`
	Pending        bool   `json:"-"`
}

// Result is a search's answer. Mode is "vector", or "fts" when no embedding
// provider answered and the word search (BM25, over the chunks' words) answered
// instead, with "+rerank" appended when a reranker ordered the candidates.
// The scores of the modes are not comparable.
type Result struct {
	Mode          string `json:"mode"`
	Hits          []Hit  `json:"hits"`
	LowConfidence bool   `json:"low_confidence"`
	// Fallback says why the word search answered or the reranker was
	// skipped.
	Fallback string `json:"fallback_reason,omitempty"`
	Reranker string `json:"reranker,omitempty"`
	// LatencyMs is how long the search took, from its start to the answer:
	// the legs, the reranker included; the query log's row is written after.
	// It is the admin route's alone (`json:"-"`): the tool's answer is as it
	// was.
	LatencyMs int `json:"-"`
}

// searchState is a search between its stages: what the leg answered — the
// hits and the mode — and what the answer says of it: the fallback reason,
// and the leg's score of every chunk when a reranker ordered them.
type searchState struct {
	hits     []store.Hit
	mode     string
	fallback string
	before   map[[2]int64]float32
}

// Search ranks the chunks of the allowed bundles against the query. Every
// call is logged — the query log is what the experiment is measured by —
// but a search the server made on its own (Query.Unlogged): the context of a
// claim, which is audited as a claim. It
// is the stages in order, each a function that says one thing: the query
// read, the one filter, the leg that answers, the reranker's, the cut to
// the limit, the answer's view, the record of the call.
func (s *Service) Search(ctx context.Context, tok *store.Token, q *Query) (*Result, error) {
	start := time.Now()
	text, err := q.textOf()
	if err != nil {
		return nil, err
	}
	limit := s.answerLimit(q.Limit)
	filter, err := s.searchFilter(ctx, tok, q)
	if err != nil {
		return nil, err
	}
	st, err := s.searchLeg(ctx, text, &filter, q.Mode, limit)
	if err != nil {
		return nil, err
	}
	s.rerankStage(ctx, text, &st, q.SkipRerank, limit)
	st.order(text, limit)
	res := s.hitsView(st, start)
	if !q.Unlogged {
		s.logSearch(ctx, tok, text, filter.BundleID, st, len(res.Hits), start)
	}
	return res, nil
}

// textOf is a query's text, trimmed, once the query is one: ErrInvalidQuery
// when nothing is left of the text, ErrInvalidMode for a mode that names no
// leg of the search.
func (q *Query) textOf() (string, error) {
	text := strings.TrimSpace(q.Text)
	if text == "" {
		return "", ErrInvalidQuery
	}
	if q.Mode != "" && q.Mode != ModeVector && q.Mode != ModeWord {
		return "", ErrInvalidMode
	}
	return text, nil
}

// searchFilter is the one filter both legs of a search read through. A
// token restricted to some bundles searches only those, whether or not the
// request names a bundle: the restriction belongs to the filter, not to the
// branch that resolves a bundle name. A bundle named narrows it to that
// bundle, which the token must be allowed to read.
func (s *Service) searchFilter(ctx context.Context, tok *store.Token, q *Query) (store.Filter, error) {
	filter := store.Filter{Type: q.Type, Tags: q.Tags, IncludeNotCurrent: q.IncludeNotCurrent, BundleIDs: tok.BundleIDs}
	if q.Bundle == "" {
		return filter, nil
	}
	b, err := s.bundle(ctx, q.Bundle)
	if err != nil {
		return filter, err
	}
	if err := visible(tok, b); err != nil {
		return filter, err
	}
	filter.BundleID = b.ID
	return filter, nil
}

// searchLeg is the leg that answers a search, and how the answer will name
// it: the words when the caller asked for them, and when no provider is
// configured — the reason names what is off; the vectors otherwise, falling
// to the words when the provider fails. Only the vector leg names the
// identity whose chunks are ranked.
func (s *Service) searchLeg(ctx context.Context, text string, filter *store.Filter, asked string, limit int) (searchState, error) {
	var st searchState
	switch {
	case asked == ModeWord:
		// The caller asked for the words: not a fallback, so no reason is
		// named. The word search needs no vector, with a provider or without.
		st.mode = modeFTS
	case s.embed == nil:
		// The words alone answer: the word search index has every chunk
		// (helixdb.Ensure, at every start), and the reason names what is
		// off. (Until 0.2.0 a second case was flagged here — a repository
		// holding a key, whose sealed rows had no vector to find.)
		st.mode, st.fallback = modeFTS, "no embedding provider configured"
	default:
		vecs, err := s.embed.Embed(ctx, []string{text}, embed.Query)
		if err == nil {
			// Chunks this identity — the model and the recipe — made, and
			// those of no recorded model, are the candidates: a vector another
			// left is refused, never mixed (Filter.EmbeddingModel).
			filter.EmbeddingModel = s.chunkIdentity()
			st.mode = ModeVector
			st.hits, err = s.repo.SearchVector(ctx, vecs[0], filter, s.candidateWidth(limit))
			return st, wrap("vector search", err)
		}
		st.mode, st.fallback = modeFTS, "embedding provider failed: "+shortErr(err)
		s.logger.Warn("capsa: embedding provider failed, searching by words", "error", err)
	}
	// The word search ranks no vector: a chunk waiting for one, or made
	// by another model, is still found by its words. The query goes as
	// it is: the index's tokeniser splits it (store.SearchFTS).
	filter.EmbeddingModel = ""
	hits, err := s.repo.SearchFTS(ctx, text, filter, s.candidateWidth(limit))
	st.hits = hits
	return st, wrap("word search", err)
}

// rerankStage is the reranker's: it sees the best candidates before anything
// is cut to the limit, and its scores replace the leg's — the mode gains
// "+rerank". The leg's scores are kept by the chunk they belong to — a
// concept and the chunk's place in it — so a reranked hit shows both. With
// no reranker configured, one candidate alone or the stage skipped, the
// order stands as it is; when the reranker fails, the cheap lexical pass
// stands and the answer says so.
func (s *Service) rerankStage(ctx context.Context, text string, st *searchState, skip bool, limit int) {
	if s.cfg.Reranker == nil || len(st.hits) <= 1 || skip {
		return
	}
	st.before = make(map[[2]int64]float32, len(st.hits))
	for i := range st.hits {
		st.before[[2]int64{st.hits[i].ConceptID, int64(st.hits[i].Ord)}] = st.hits[i].Score
	}
	reranked, err := s.rerank(ctx, text, st.hits, limit)
	if err != nil {
		st.fallback = "reranker failed: " + shortErr(err)
		s.logger.Warn("capsa: reranker failed, keeping the search order", "error", err)
		return
	}
	st.mode, st.hits = st.mode+rerankSuffix, reranked
}

// order cuts a leg's answer to the limit the way of its mode: the
// provider's order with the lexical tweaks on top of it, or — BM25 being a
// ranking by the words themselves — the diversity rule alone. A reranked
// order is final.
func (st *searchState) order(text string, limit int) {
	switch {
	case strings.HasSuffix(st.mode, rerankSuffix):
		return
	case st.mode == ModeVector:
		// The provider's order, with the lexical tweaks on top of it.
		st.hits = lexRerank(st.hits, Terms(text), limit)
	default:
		// BM25 is a ranking by the words themselves: the key-term boost
		// is a vector-mode correction on a cosine's scale (+0.02 a
		// term), and on a BM25 score it would reorder by hand what the
		// score already weighs. The diversity rule is all that is
		// applied here.
		st.hits = diversify(st.hits, limit)
	}
}

// hitsView is the answer's hits: one Hit per chunk in the final order, with
// what explains a hit's place — the leg that placed it, the leg's score
// before a reranker ordered it, the model that made its vector and whether
// that vector waits to be made again.
func (s *Service) hitsView(st searchState, start time.Time) *Result {
	res := &Result{Mode: st.mode, Hits: make([]Hit, 0, len(st.hits)), Fallback: st.fallback, Reranker: s.cfg.RerankerName()}
	source := ModeWord
	if strings.TrimSuffix(st.mode, rerankSuffix) == ModeVector {
		source = ModeVector
	}
	// identity is the configured model's: a chunk whose vector another
	// identity made — or none, or an unrecorded one — is pending. Without a
	// provider nothing is pending: there is no identity to make it again.
	identity := s.chunkIdentity()
	for i := range st.hits {
		h := &st.hits[i]
		var search *float32
		if sc, ok := st.before[[2]int64{h.ConceptID, int64(h.Ord)}]; ok {
			search = &sc
		}
		res.Hits = append(res.Hits, Hit{Bundle: h.BundleSlug, Path: h.Path, Type: h.Type, Title: h.Title,
			Description: h.Description, Status: h.Status, TrustTier: h.TrustTier,
			Stale:          h.StaleMalformed || (h.StaleAfter != nil && !start.Before(*h.StaleAfter)),
			Heading:        h.Heading,
			Text:           h.Text,
			Score:          h.Score,
			Version:        h.Version,
			Ord:            h.Ord,
			Source:         source,
			SearchScore:    search,
			EmbeddingModel: h.EmbeddingModel,
			Pending:        identity != "" && h.EmbeddingModel != identity,
		})
	}
	res.LowConfidence = st.mode == ModeVector && lowConfidence(st.hits)
	res.LatencyMs = int(time.Since(start).Milliseconds())
	return res
}

// logSearch writes what ends a search — a row of the query log and the
// token's `last_used_at` — and both record use, so neither is awaited: a
// flush of the write-ahead log on every search cost 78.5 ms p50 against 12.9
// (2026-12-05, a durable server at the engine's default interval). The
// answer is final; the record is in the log's buffer when the call returns
// (store/doc.go, "A sequence of requests"). Nothing reads either back to
// decide anything.
func (s *Service) logSearch(ctx context.Context, tok *store.Token, text, bundleID string, st searchState, answered int, start time.Time) {
	var top *float32
	if len(st.hits) > 0 {
		top = &st.hits[0].Score
	}
	_ = s.repo.QueryLog(ctx, tok.ID, "memory_search", text, bundleID, st.mode, time.Since(start), answered, top, hitKeys(st.hits), store.Unawaited())
	_ = s.repo.TouchToken(ctx, tok.ID)
}

// hitKeys are the concepts a search answered — the keys (`slug/path`) of the
// first store.QueryLogHits hits of its answer, a concept once, in the
// answer's order: what its row of the query log keeps, so that a picture of
// the log lights what a search found without running it again. Identifiers
// alone: a hit's text is never among them, and the order says the rank.
func hitKeys(hits []store.Hit) []string {
	if len(hits) > store.QueryLogHits {
		hits = hits[:store.QueryLogHits]
	}
	seen := make(map[int64]struct{}, len(hits))
	out := make([]string, 0, len(hits))
	for i := range hits {
		if _, twice := seen[hits[i].ConceptID]; twice {
			continue
		}
		seen[hits[i].ConceptID] = struct{}{}
		out = append(out, hits[i].BundleSlug+"/"+hits[i].Path)
	}
	return out
}

// answerLimit is how many hits a search answers with: the limit asked for,
// where 0 means the default, and nothing above MaxLimit (the tool schema
// promises 1–50). Only the answer is cut to it — the candidate pool the
// reranker and the lexical pass work on has its own width.
func (s *Service) answerLimit(n int) int {
	if n == 0 {
		return s.cfg.DefaultLimit
	}
	return min(max(n, 1), s.cfg.MaxLimit)
}

// candidateWidth is how many chunks a search fetches: the pool the reranker
// and the lexical pass work on, before the answer is cut to the limit. With a
// reranker the pool is five candidates wide: the reranker judges the best
// chunk of each concept (onePerConcept), and the first twenty concepts of a
// vector order sit within its first hundred chunks (the benchmark corpus, 2026-12-04).
func (s *Service) candidateWidth(limit int) int {
	if s.cfg.Reranker == nil {
		return max(limit*4, s.cfg.RerankCandidates)
	}
	return max(limit*4, 5*s.cfg.RerankCandidates)
}

// lowConfidence flags a vector answer that may have nothing behind it: no
// hit, a weak best score, or two candidates that are equally close. It is an
// advisory signal — the cosine of an unanswerable question overlaps that of
// an answerable one, so a threshold cannot replace reading the chunks.
func lowConfidence(hits []store.Hit) bool {
	switch {
	case len(hits) == 0, hits[0].Score < 0.3:
		return true
	case len(hits) > 1 && hits[0].Score-hits[1].Score < 0.01:
		return true
	default:
		return false
	}
}

const (
	keyBoostPerTerm = 0.02
	keyBoostMax     = 0.06
	// maxPerConcept is how many chunks of one concept diversify lets
	// among the first diversityWindow hits of an answer: one, so the page
	// the tool answers by default (eight hits) holds eight distinct files
	// whenever the answer has them. The answer is of files — a hit is a
	// chunk, and the whole file is a memory_get away — and the benchmark
	// reads the eighth distinct file of an answer of fifty hits — a wider
	// pool than a page of eight asks, so not the default page's own cut.
	maxPerConcept   = 1
	diversityWindow = 8
)

// lexRerank applies the cheap, measured tweaks on top of the provider's order
// (the vector search): a small boost for chunks that literally contain query
// terms (identifiers and numbers stay findable whatever the model makes of
// them), then one chunk per concept among the first eight results, so one
// long document cannot fill the whole answer.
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

// rerank lets the configured reranker order the candidates: the best chunk of
// each of the first RerankCandidates concepts goes to it with its heading
// (onePerConcept), its scores replace the search's, hits under RerankMinScore
// are dropped, and the per-concept diversity rule still applies to the final
// order.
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

// onePerConcept keeps, of a search's chunks in their order, the best chunk of
// each concept — the first n concepts. The reranker is shown documents, not
// chunks: the first twenty chunks of a vector order are some thirteen
// concepts, and a file outside them could not be judged at all (measured
// through the product on the benchmark corpus, 2026-12-04).
func onePerConcept(hits []store.Hit, n int) []store.Hit {
	out := make([]store.Hit, 0, min(n, len(hits)))
	seen := make(map[int64]struct{}, min(n, len(hits)))
	for i := range hits {
		if _, ok := seen[hits[i].ConceptID]; ok {
			continue
		}
		seen[hits[i].ConceptID] = struct{}{}
		out = append(out, hits[i])
		if len(out) == n {
			break
		}
	}
	return out
}

// diversify keeps at most maxPerConcept chunks of one concept among the
// first diversityWindow hits of an answer, so one long document cannot fill
// the whole answer: a page of eight hits holds eight distinct files whenever
// the answer has them, and a ninth hit may repeat a concept. A hit that is
// the first of its concept is never skipped, so the files of an answer stand
// in the order the search ranked them, at every limit — the rank of a file
// among the distinct ones is the search's own. Fewer distinct concepts than
// the window end shorter than the limit: one hit a concept, at any limit.
func diversify(hits []store.Hit, limit int) []store.Hit {
	out := make([]store.Hit, 0, min(limit, len(hits)))
	perConcept := map[int64]int{}
	for i := range hits {
		if len(out) >= limit {
			break
		}
		h := &hits[i]
		if len(out) < diversityWindow {
			if perConcept[h.ConceptID] >= maxPerConcept {
				continue
			}
			perConcept[h.ConceptID]++
		}
		out = append(out, *h)
	}
	return out
}

// Terms splits a text into the words the key boost of the vector search
// uses (lexRerank): lowercase runs of letters, digits and combining marks of
// at least two characters, at most 32. A mark belongs to its word: in the
// scripts written with vowel signs and tone marks the mark is a character of
// the word, and a split there would cut the word in pieces. It is not what
// the word search matches: that takes the query's text whole, and the index's
// tokeniser splits it (store.SearchFTS).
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

// wrap adds the operation to an error of the repository layer; the sentinel
// errors stay reachable through errors.Is.
func wrap(op string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", op, err)
}
