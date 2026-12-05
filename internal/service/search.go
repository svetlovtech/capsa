package service

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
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
	"github.com/svetlovtech/capsa/okf"
)

// ErrInvalidQuery marks an empty search.
var ErrInvalidQuery = errors.New("capsa: query is empty")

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
}

// Search ranks the chunks of the allowed bundles against the query. Every
// call is logged: the query log is what the experiment is measured by.
func (s *Service) Search(ctx context.Context, tok *store.Token, q *Query) (*Result, error) {
	start := time.Now()
	text := strings.TrimSpace(q.Text)
	if text == "" {
		return nil, ErrInvalidQuery
	}
	limit := s.answerLimit(q.Limit)
	// A token restricted to some bundles searches only those, whether or not
	// the request names a bundle: the restriction belongs to the one filter
	// both search modes share, not to the branch that resolves a bundle name.
	filter := store.Filter{Type: q.Type, Tags: q.Tags, IncludeNotCurrent: q.IncludeNotCurrent, BundleIDs: tok.BundleIDs}
	if q.Bundle != "" {
		b, err := s.bundle(ctx, q.Bundle)
		if err != nil {
			return nil, err
		}
		if err := visible(tok, b); err != nil {
			return nil, err
		}
		filter.BundleID = b.ID
	}

	var (
		hits     []store.Hit
		err      error
		mode     = "vector"
		fallback string
	)
	switch s.embed {
	case nil:
		// The words alone answer: the word search index has every chunk
		// (database.ensureSearchIndex, at every start), and the reason names
		// what is off. (Until 0.2.0 a second case was flagged here — a
		// repository holding a key, whose sealed rows had no vector to find;
		// no process but `capsa decrypt` holds one now.)
		mode, fallback = "fts", "no embedding provider configured"
	default:
		vecs, e := s.embed.Embed(ctx, []string{text}, embed.Query)
		if e != nil {
			mode, fallback = "fts", "embedding provider failed: "+shortErr(e)
			s.logger.Warn("capsa: embedding provider failed, searching by words", "error", e)
		} else {
			// Chunks this identity — the model and the recipe — made, and
			// those of no recorded model, are the candidates: a vector another
			// left is refused, never mixed (Filter.EmbeddingModel).
			filter.EmbeddingModel = s.chunkIdentity()
			hits, err = s.repo.SearchVector(ctx, vecs[0], &filter, s.candidateWidth(limit))
			err = wrap("vector search", err)
		}
	}
	if mode == "fts" {
		// The word search ranks no vector: a chunk waiting for one, or made
		// by another model, is still found by its words. The query goes as
		// it is: the index's tokeniser splits it (store.SearchFTS).
		filter.EmbeddingModel = ""
		hits, err = s.repo.SearchFTS(ctx, text, &filter, s.candidateWidth(limit))
		err = wrap("word search", err)
	}
	if err != nil {
		return nil, err
	}
	// The reranker sees the best candidates before anything is cut to the
	// limit; when it fails, the cheap lexical pass stands and the answer
	// says so.
	if s.cfg.Reranker != nil && len(hits) > 1 {
		reranked, rerr := s.rerank(ctx, text, hits)
		if rerr != nil {
			fallback = "reranker failed: " + shortErr(rerr)
			s.logger.Warn("capsa: reranker failed, keeping the search order", "error", rerr)
		} else {
			mode, hits = mode+"+rerank", reranked
		}
	}
	if !strings.HasSuffix(mode, "+rerank") && mode == "vector" {
		// The provider's order, with the lexical tweaks on top of it.
		hits = lexOrder(hits, Terms(text))
	}
	// In the word search BM25 is a ranking by the words themselves: the
	// key-term boost is a vector-mode correction on a cosine's scale (+0.02 a
	// term), and on a BM25 score it would reorder by hand what the score
	// already weighs. The signals without a model and the diversity rule are
	// all that is applied to that order, to the reranker's and to this one.
	hits = s.rankSignals(ctx, hits, start)
	hits = diversify(hits, limit)
	res := &Result{Mode: mode, Hits: make([]Hit, 0, len(hits)), Fallback: fallback, Reranker: s.cfg.RerankerName()}
	for i := range hits {
		h := &hits[i]
		res.Hits = append(res.Hits, Hit{Bundle: h.BundleSlug, Path: h.Path, Type: h.Type, Title: h.Title,
			Description: h.Description, Status: h.Status, TrustTier: h.TrustTier,
			Stale:   staleAt(h, start),
			Heading: h.Heading, Text: h.Text, Score: h.Score, Version: h.Version})
	}
	res.LowConfidence = mode == "vector" && lowConfidence(hits)

	var top *float32
	if len(hits) > 0 {
		top = &hits[0].Score
	}
	// Two writes end a search: the row of the query log goes unawaited, and
	// the token's touch — awaited — makes it durable with it. A request sent
	// alone is never unawaited; these two always go together.
	_ = s.repo.QueryLog(ctx, tok.ID, "memory_search", text, filter.BundleID, mode, time.Since(start), len(res.Hits), top, store.Unawaited())
	_ = s.repo.TouchToken(ctx, tok.ID)
	return res, nil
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
// vector order sit within its first hundred chunks (docs/eval/rerank.md).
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
	maxPerConcept   = 2 // chunks of one concept among the first results
	diversityWindow = 5
)

// lexOrder applies the cheap, measured tweak on top of the provider's order
// (the vector search): a small boost for chunks that literally contain query
// terms (identifiers and numbers stay findable whatever the model makes of
// them). The cut to the limit — and the per-concept diversity rule with it —
// is made after the ranking signals, in Search (rankSignals).
func lexOrder(hits []store.Hit, terms []string) []store.Hit {
	long := make([]string, 0, len(terms))
	for _, t := range terms {
		if utf8.RuneCountInString(t) >= 4 {
			long = append(long, t)
		}
	}
	if len(long) == 0 {
		return hits
	}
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
	return boosted
}

// staleAt says whether a hit is stale at a time: its `stale_after` did not
// parse, or has passed.
func staleAt(h *store.Hit, now time.Time) bool {
	return h.StaleMalformed || (h.StaleAfter != nil && !now.Before(*h.StaleAfter))
}

// rankBand is how far above a hit a less preferred neighbour may sit and
// still go below it (rankSignals): a signal re-orders neighbours, it never
// promotes a far hit. It is absolute on the score's own scale — a cosine for
// the vectors, the reranker's unit after it — and three times the key boost
// of one term (keyBoostPerTerm): under it two candidates read as equally
// close (lowConfidence).
const rankBand = 0.03

// rankSignals re-orders a search's hits before the cut, without a model, as
// the switches ask (CAPSA_RANK_TRUST, CAPSA_RANK_FRESH, CAPSA_RANK_TYPE); all
// off, the order is the search's own. On: a hit rises, in the search's order,
// past the hits before it that it is preferred to — a higher trust tier, then
// a type earlier in its bundle's `rank_types` — while their score is less than
// rankBand above its own (an insertion pass: stable between equals, a bounded
// number of swaps a hit, no comparator that would not order strictly); then a
// stale concept goes below every fresh one of the search. A bundle whose
// settings cannot be read orders nothing.
func (s *Service) rankSignals(ctx context.Context, hits []store.Hit, now time.Time) []store.Hit {
	trust := s.cfg.RankTrust
	types := s.cfg.RankType
	if len(hits) < 2 || !(trust || types || s.cfg.RankFresh) {
		return hits
	}
	var orders map[string]typeOrder
	if types {
		orders = s.typeOrders(ctx, hits)
	}
	return signalOrder(hits, now, signalConfig{trust: trust, types: types, fresh: s.cfg.RankFresh}, orders)
}

// signalConfig is the switches of one re-order.
type signalConfig struct {
	trust, types, fresh bool
}

// signalOrder is rankSignals over resolved input: the bundles' type orders by
// bundle id (a bundle absent from the map orders nothing).
func signalOrder(hits []store.Hit, now time.Time, cfg signalConfig, orders map[string]typeOrder) []store.Hit {
	out := slices.Clone(hits)
	if cfg.trust || cfg.types {
		for i := 1; i < len(out); i++ {
			for j := i; j > 0 && preferred(out[j], out[j-1], cfg, orders) && out[j-1].Score-out[j].Score < rankBand; j-- {
				out[j-1], out[j] = out[j], out[j-1]
			}
		}
	}
	if cfg.fresh {
		fresh := make([]store.Hit, 0, len(out))
		stale := make([]store.Hit, 0)
		for i := range out {
			if staleAt(&out[i], now) {
				stale = append(stale, out[i])
			} else {
				fresh = append(fresh, out[i])
			}
		}
		out = append(fresh, stale...)
	}
	return out
}

// preferred says whether a is preferred to b: the trust tier first, then the
// type's place in a's and b's bundles' orders.
func preferred(a, b store.Hit, cfg signalConfig, orders map[string]typeOrder) bool {
	if cfg.trust {
		if ta, tb := trustRank(a.TrustTier), trustRank(b.TrustTier); ta != tb {
			return ta > tb
		}
	}
	return cfg.types && orders[a.BundleID].rank(a.Type) > orders[b.BundleID].rank(b.Type)
}

// trustRank orders the OKF trust tiers: human-reviewed above
// machine-confirmed above the rest.
func trustRank(tier string) int {
	switch tier {
	case okf.TrustHumanReviewed:
		return 2
	case okf.TrustMachineConfirmed:
		return 1
	default:
		return 0
	}
}

// typeOrder is a bundle's `rank_types`: a type's place, the most preferred
// first; a type not listed ranks below every listed one.
type typeOrder map[string]int

// typeOrderOf reads `rank_types` out of a bundle's settings; without the key,
// or unreadable, the order is empty and ranks nothing.
func typeOrderOf(settings json.RawMessage) typeOrder {
	var doc struct {
		RankTypes []string `json:"rank_types"`
	}
	if err := json.Unmarshal(settings, &doc); err != nil {
		return nil
	}
	order := make(typeOrder, len(doc.RankTypes))
	for i, t := range doc.RankTypes {
		if _, seen := order[t]; !seen {
			order[t] = len(doc.RankTypes) - i
		}
	}
	return order
}

// rank is a type's place in the order; 0 for a type not listed and for no
// order at all.
func (o typeOrder) rank(t string) int { return o[t] }

// typeOrders reads, once a search, the type order of every bundle its hits
// come from. A bundle that cannot be read is left out: its hits keep the
// search's order.
func (s *Service) typeOrders(ctx context.Context, hits []store.Hit) map[string]typeOrder {
	orders := make(map[string]typeOrder)
	seen := make(map[string]bool, len(hits))
	for i := range hits {
		slug := hits[i].BundleSlug
		if slug == "" || seen[slug] {
			continue
		}
		seen[slug] = true
		b, err := s.bundle(ctx, slug)
		if err != nil {
			s.logger.Warn("capsa: ranking by type: a bundle's settings were not read", "bundle", slug, "error", err)
			continue
		}
		orders[b.ID] = typeOrderOf(b.Settings)
	}
	return orders
}

// rerank lets the configured reranker order the candidates: the best chunk of
// each of the first RerankCandidates concepts goes to it with its heading
// (onePerConcept), its scores replace the search's, hits under RerankMinScore
// are dropped, and the cut to the limit is made in Search after the ranking
// signals, with the per-concept diversity rule.
func (s *Service) rerank(ctx context.Context, query string, hits []store.Hit) ([]store.Hit, error) {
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
	out := make([]store.Hit, 0, len(scores))
	for _, sc := range scores {
		if sc.Index < 0 || sc.Index >= n || sc.Value < s.cfg.RerankMinScore || math.IsNaN(float64(sc.Value)) {
			continue
		}
		h := cand[sc.Index]
		h.Score = sc.Value
		out = append(out, h)
	}
	slices.SortStableFunc(out, func(a, b store.Hit) int { return cmp.Compare(b.Score, a.Score) })
	return out, nil
}

// onePerConcept keeps, of a search's chunks in their order, the best chunk of
// each concept — the first n concepts. The reranker is shown documents, not
// chunks: the first twenty chunks of a vector order are some thirteen
// concepts, and a file outside them could not be judged at all (measured
// through the product on the benchmark corpus, 2026-12-04: docs/eval/rerank.md).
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
// first results, so one long document cannot fill the whole answer.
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

// ---------------------------------------------------------------------------
// Episodes
// ---------------------------------------------------------------------------

// Remember stores a raw memory of an agent; a later phase consolidates
// episodes into concepts.
func (s *Service) Remember(ctx context.Context, tok *store.Token, slug, text string) (int64, error) {
	text = strings.TrimSpace(text)
	switch {
	case text == "":
		return 0, errors.New("capsa: episode text is empty")
	case len(text) > 64<<10:
		return 0, errors.New("capsa: episode text exceeds 64 KiB")
	}
	if err := mayWrite(tok); err != nil {
		return 0, err
	}
	b, err := s.bundleForWrite(ctx, tok, slug)
	if err != nil {
		return 0, err
	}
	if fresh(b) {
		// The episode hangs under its bundle: a bundle that is not there is
		// stored first, one request of its own — what the concept write does
		// in its own. A refused episode leaves the empty bundle, as a refused
		// concept leaves the one its request created.
		if _, err := s.repo.UpsertBundle(ctx, slug, "", "", "0.3", s.bundleSettings()); err != nil {
			return 0, fmt.Errorf("ensure bundle %s: %w", slug, err)
		}
		b, err = s.bundle(ctx, slug)
		if err != nil {
			return 0, err
		}
	}
	// The row is written in the episode's transaction.
	id, err := s.repo.InsertEpisode(ctx, b.ID, text, tok.Name, &store.AuditRow{TokenID: tok.ID, Actor: tok.Name, Action: "episode.remember"})
	if err != nil {
		return 0, wrap("remember", err)
	}
	return id, nil
}

// ListEpisodes returns the newest episodes of a bundle.
func (s *Service) ListEpisodes(ctx context.Context, tok *store.Token, slug string, limit int) ([]store.Episode, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	episodes, err := s.repo.ListEpisodes(ctx, b.ID, min(max(limit, 20), 200))
	return episodes, wrap("list episodes", err)
}

// ---------------------------------------------------------------------------
// Tokens
// ---------------------------------------------------------------------------

var allScopes = []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin, store.ScopeSkills}

// CreateToken issues a bearer token and returns its plaintext once.
func (s *Service) CreateToken(ctx context.Context, actor, name string, scopes, bundles []string) (string, *store.Token, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 100 {
		return "", nil, fmt.Errorf("token name must be 1..100 characters, got %q", name)
	}
	if len(scopes) == 0 {
		scopes = []string{store.ScopeRead}
	}
	slices.Sort(scopes)
	scopes = slices.Compact(scopes)
	for _, sc := range scopes {
		if !slices.Contains(allScopes, sc) {
			return "", nil, fmt.Errorf("%w: %q", ErrInvalidScope, sc)
		}
	}
	ids := make([]string, 0, len(bundles))
	for _, slug := range bundles {
		b, err := s.bundle(ctx, slug)
		if err != nil {
			return "", nil, err
		}
		ids = append(ids, b.ID)
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, fmt.Errorf("token randomness: %w", err)
	}
	plaintext := "mem_" + base64.RawURLEncoding.EncodeToString(raw)
	// The row is written in the token's transaction; the plaintext exists
	// once, so a token that could not be recorded is not minted at all.
	tok, err := s.repo.CreateToken(ctx, name, hashToken(plaintext), plaintext[:12], scopes, ids,
		&store.AuditRow{Actor: actor, Action: "token.create", Extra: map[string]any{"scopes": scopes, "bundles": ids}})
	if err != nil {
		return "", nil, wrap("create token", err)
	}
	return plaintext, tok, nil
}

// Authenticate resolves a bearer token; an unknown token is store.ErrNotFound
// and a revoked one ErrForbidden.
func (s *Service) Authenticate(ctx context.Context, plaintext string) (*store.Token, error) {
	plaintext = strings.TrimSpace(plaintext)
	if plaintext == "" {
		return nil, store.ErrNotFound
	}
	tok, err := s.repo.GetTokenByHash(ctx, hashToken(plaintext))
	if err != nil {
		return nil, wrap("authenticate", err)
	}
	if !tok.Active() {
		return nil, fmt.Errorf("%w: token %s is revoked", ErrForbidden, tok.Name)
	}
	return tok, nil
}

// ListTokens returns every token.
func (s *Service) ListTokens(ctx context.Context) ([]store.Token, error) {
	tokens, err := s.repo.ListTokens(ctx)
	return tokens, wrap("list tokens", err)
}

// RevokeToken revokes a token.
func (s *Service) RevokeToken(ctx context.Context, actor, id string) error {
	return wrap("revoke token", s.repo.RevokeToken(ctx, id, &store.AuditRow{Actor: actor, Action: "token.revoke"}))
}

// RevokeTokenByName revokes the token with that name.
func (s *Service) RevokeTokenByName(ctx context.Context, actor, name string) error {
	tok, err := s.repo.GetTokenByName(ctx, name)
	if err != nil {
		return wrap("revoke token", err)
	}
	return s.RevokeToken(ctx, actor, tok.ID)
}

func hashToken(plaintext string) string {
	h := sha256.Sum256([]byte(plaintext))
	return hex.EncodeToString(h[:])
}

// ---------------------------------------------------------------------------
// Indexing and logs
// ---------------------------------------------------------------------------

// indexProbe is how many chunks one by one a failed batch is retried before
// the provider is taken for down — the episodes queue's rule
// (embedEpisodeProbe). It is what tells one text a model cannot take from a
// model that cannot take any: the first texts alone are tried, and if none
// is stored the provider is down and the rest are not tried, since against
// an endpoint that times out every text alone would cost three timeouts.
const indexProbe = embedEpisodeProbe

// IndexResult is what an attempt to embed the pending chunks did. A chunk
// the provider refused is not an error of the attempt: it stays pending, as
// an unembedded chunk does, and the next pass tries it again.
type IndexResult struct {
	// Embedded is how many chunks were stored.
	Embedded int `json:"embedded"`
	// Failed is how many chunks the provider refused — each tried alone,
	// once its batch failed — and First says why the first of them was. When
	// the attempt gave up on the provider, these are the ones it had tried
	// alone before it did: a fact the error does not carry.
	Failed int   `json:"failed,omitempty"`
	First  error `json:"-"`
	// FailedPaths are the concepts whose chunks were refused, each once, in
	// the listing's order: identifiers for a log line, never a text.
	FailedPaths []string `json:"-"`
}

// refuse counts a chunk the provider would not take.
func (r *IndexResult) refuse(c *store.PendingChunk, err error) {
	r.Failed++
	if r.First == nil {
		r.First = err
	}
	// The listing is in concept order, so a concept's refused chunks are
	// neighbours: the path is named once.
	if n := len(r.FailedPaths); n == 0 || r.FailedPaths[n-1] != c.Path {
		r.FailedPaths = append(r.FailedPaths, c.Path)
	}
}

// add sums another step's outcome into r.
func (r *IndexResult) add(o IndexResult) {
	r.Embedded += o.Embedded
	r.Failed += o.Failed
	if r.First == nil {
		r.First = o.First
	}
	// A concept's chunks can straddle two batches: its path once.
	if n := len(r.FailedPaths); n > 0 && len(o.FailedPaths) > 0 && r.FailedPaths[n-1] == o.FailedPaths[0] {
		o.FailedPaths = o.FailedPaths[1:]
	}
	r.FailedPaths = append(r.FailedPaths, o.FailedPaths...)
}

// IndexPending embeds up to batch chunks that still have no embedding, the
// first in order — one step of IndexPass, and the worker's and the CLI's way
// to finish what a write or an import left pending. A batch the provider
// refuses is tried again one chunk at a time, at most indexProbe before the
// provider is taken for down: a chunk the model cannot embed — alone, after
// the client's split narrowed the batch to it — does not hold the others
// back. They are stored, it stays pending, and the result counts it under
// Failed. The error is nil unless the attempt ended before the batch was
// through: no provider, the provider not embedding (nothing stored once
// indexProbe texts were tried alone), the caller's context over, or a store
// failure; the refused chunks are still counted and named.
func (s *Service) IndexPending(ctx context.Context, batch int) (IndexResult, error) {
	step, err := s.indexBatch(ctx, batch, store.ChunkKey{})
	return step.result, err
}

// indexStep is one step of a pass: what it did, how many chunks it was
// given, and where the pass resumes.
type indexStep struct {
	result IndexResult
	// listed is how many chunks the step was given: fewer than the batch is
	// the end of the pending chunks.
	listed int
	// last is the key of the last chunk listed.
	last store.ChunkKey
}

// IndexPass is one pass over the pending chunks — the worker's, at start and
// at every interval, and `capsa index`'s: IndexPending batch by batch in the
// listing's order, until the end of them. A chunk the provider refused is
// still pending and sits behind the pass, which does not come back to it:
// the next pass tries it again. So one slow chunk costs its pass one attempt
// in one batch, not every batch after it. The error is nil unless the pass
// ended before the end — the provider down, the caller's context over, or a
// store failure — and then the result holds what the pass had done, the
// chunks refused alone counted and named.
func (s *Service) IndexPass(ctx context.Context, batch int) (IndexResult, error) {
	if batch <= 0 {
		batch = 256
	}
	var (
		total IndexResult
		after store.ChunkKey
	)
	for {
		step, err := s.indexBatch(ctx, batch, after)
		total.add(step.result)
		if step.result.Embedded > 0 {
			s.logger.Info("capsa: embedded pending chunks", "count", step.result.Embedded)
		}
		if err != nil || step.listed < batch {
			return total, err
		}
		after = step.last
	}
}

// NormalisedWordsPass is one pass over the chunks that have no `text_norm`
// — written while the word search's normalisation was off (CAPSA_FTS_NORM=1
// turns it on), and so invisible to the normalised search — page by page
// in `$id` order until the end of them: `capsa index`'s, before the vectors.
// It answers how many it made. With the setting off it does nothing: no
// property is written. The error is nil unless the pass ended before the
// end — the caller's context over, or a store failure — and then the count
// is what it had made. Every page's write is awaited, as any request: the
// command that runs the pass may exit right after it.
func (s *Service) NormalisedWordsPass(ctx context.Context, page int) (int, error) {
	if !s.cfg.NormalisedWords {
		return 0, nil
	}
	if page <= 0 {
		page = 256
	}
	total, after := 0, int64(0)
	for {
		made, last, err := s.repo.FillTextNorm(ctx, after, page)
		total += made
		if err != nil {
			return total, fmt.Errorf("fill the chunks' normalised words: %w", err)
		}
		if made < page {
			return total, nil
		}
		after = last
	}
}

// indexBatch is one step of a pass: the batch of pending chunks after
// after, in the listing's order.
func (s *Service) indexBatch(ctx context.Context, batch int, after store.ChunkKey) (indexStep, error) {
	if s.embed == nil {
		return indexStep{}, ErrNoEmbeddings
	}
	if batch <= 0 {
		batch = 256
	}
	pending, err := s.repo.ListPendingChunksAfter(ctx, batch, s.chunkIdentity(), after)
	if err != nil {
		return indexStep{}, wrap("list pending chunks", err)
	}
	step := indexStep{listed: len(pending)}
	if len(pending) == 0 {
		return step, nil
	}
	last := pending[len(pending)-1]
	step.last = store.ChunkKey{ConceptID: last.ConceptID, Ord: last.Ord}
	texts := make([]string, len(pending))
	for i := range pending {
		texts[i] = s.chunkInput(&pending[i])
	}
	vecs, batchErr := s.embed.Embed(ctx, texts, embed.Document)
	if batchErr == nil {
		n, err := s.storeVectors(ctx, pending, vecs)
		step.result.Embedded = n
		return step, err
	}
	if ctx.Err() != nil {
		// The caller's own time is over: nothing more is tried.
		return step, fmt.Errorf("embed pending chunks: %w", ctx.Err())
	}
	if len(pending) == 1 {
		// The batch was that one text, and it failed: tried alone already.
		// This is the steady state of a chunk the model cannot take, once all
		// the others have their vectors — every pass finds it, alone, and
		// refuses it once, not twice.
		step.result.refuse(&pending[0], batchErr)
		return step, fmt.Errorf("embed pending chunks: %w", batchErr)
	}
	// The batch failed and the caller has time: one chunk at a time. A
	// provider that is down fails the first few too, and the pass gives up
	// on it; one that answers stores what it takes, and the rest are refused.
	for i := range pending {
		if i >= indexProbe && step.result.Embedded == 0 {
			return step, fmt.Errorf("embed pending chunks: %w", batchErr)
		}
		one, err := s.embed.Embed(ctx, []string{texts[i]}, embed.Document)
		if ctx.Err() != nil {
			return step, fmt.Errorf("embed pending chunks: %w", ctx.Err())
		}
		if err != nil {
			step.result.refuse(&pending[i], err)
			continue
		}
		n, err := s.storeVectors(ctx, pending[i:i+1], one)
		if err != nil {
			return step, err
		}
		step.result.Embedded += n
	}
	if step.result.Embedded == 0 {
		// Nothing was stored, one by one either: the provider is not
		// embedding, whatever it said. What it refused alone stays counted.
		return step, fmt.Errorf("embed pending chunks: %w", batchErr)
	}
	return step, nil
}

// storeVectors stores the vectors of the chunks, per concept: its ords with
// their vectors, and the version its chunks were cut from — the store takes
// a vector only under that version. Returns how many were stored.
func (s *Service) storeVectors(ctx context.Context, pending []store.PendingChunk, vecs [][]float32) (int, error) {
	if len(vecs) != len(pending) {
		// A provider answers one vector per text or an error (Provider); one
		// that answers less is refused here, not read past its end.
		return 0, fmt.Errorf("store embeddings: %d vectors for %d chunks", len(vecs), len(pending))
	}
	byConcept := map[int64][]int{}
	vecsBy := map[int64][][]float32{}
	versionBy := map[int64]int{}
	for i, p := range pending {
		byConcept[p.ConceptID] = append(byConcept[p.ConceptID], p.Ord)
		vecsBy[p.ConceptID] = append(vecsBy[p.ConceptID], vecs[i])
		versionBy[p.ConceptID] = p.Version
	}
	n := 0
	for conceptID, ords := range byConcept {
		stored, err := s.repo.SetChunkEmbeddings(ctx, conceptID, versionBy[conceptID], s.chunkIdentity(), ords, vecsBy[conceptID])
		if err != nil {
			return n, fmt.Errorf("store embeddings: %w", err)
		}
		n += stored // a concept written again meanwhile kept its old vectors out: those chunks are the new write's to embed
	}
	return n, nil
}

// Stats is the experiment's dashboard: bundles and their indexing state, the
// query log aggregates, and the token count.
type Stats struct {
	Bundles []BundleInfo       `json:"bundles"`
	Queries []store.QueryStats `json:"queries"`
	Tokens  int                `json:"tokens"`
	// StaleEmbeddings counts the chunks whose vector the configured model
	// did not make — another model's (not ranked), or of no recorded model
	// (ranked as if the configured model made it) — waiting to be made again
	// by the worker or `capsa index`. Zero without a provider.
	StaleEmbeddings int `json:"stale_embeddings"`
}

// Stats returns the aggregates.
func (s *Service) Stats(ctx context.Context) (*Stats, error) {
	bundles, err := s.ListBundles(ctx)
	if err != nil {
		return nil, err
	}
	queries, err := s.repo.QueryStats(ctx)
	if err != nil {
		return nil, wrap("query stats", err)
	}
	tokens, err := s.ListTokens(ctx)
	if err != nil {
		return nil, err
	}
	stale, err := s.StaleEmbeddings(ctx)
	if err != nil {
		return nil, err
	}
	return &Stats{Bundles: bundles, Queries: queries, Tokens: len(tokens), StaleEmbeddings: stale}, nil
}

// RecentQueries returns the newest logged searches (the admin log view).
func (s *Service) RecentQueries(ctx context.Context, limit int) ([]store.QueryLogEntry, error) {
	queries, err := s.repo.RecentQueries(ctx, min(max(limit, 1), 1000))
	return queries, wrap("recent queries", err)
}

// RecentAudit returns the newest audit rows.
func (s *Service) RecentAudit(ctx context.Context, limit int) ([]store.AuditEntry, error) {
	audit, err := s.repo.RecentAudit(ctx, min(max(limit, 1), 1000))
	return audit, wrap("recent audit", err)
}
