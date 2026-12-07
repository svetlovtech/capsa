package service

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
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

// Search ranks the chunks of the allowed bundles against the query. Every
// call is logged: the query log is what the experiment is measured by.
func (s *Service) Search(ctx context.Context, tok *store.Token, q *Query) (*Result, error) {
	start := time.Now()
	text := strings.TrimSpace(q.Text)
	if text == "" {
		return nil, ErrInvalidQuery
	}
	limit := s.answerLimit(q.Limit)
	if q.Mode != "" && q.Mode != ModeVector && q.Mode != ModeWord {
		return nil, ErrInvalidMode
	}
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
	switch {
	case q.Mode == ModeWord:
		// The caller asked for the words: not a fallback, so no reason is
		// named. The word search needs no vector, with a provider or without.
		mode = "fts"
	case s.embed == nil:
		// The words alone answer: the word search index has every chunk
		// (helixdb.Ensure, at every start), and the reason names what is
		// off. (Until 0.2.0 a second case was flagged here — a repository
		// holding a key, whose sealed rows had no vector to find.)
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
	//
	// The source's scores are kept by the chunk they belong to — a concept
	// and the chunk's place in it — so a reranked hit shows both.
	var before map[[2]int64]float32
	if s.cfg.Reranker != nil && len(hits) > 1 && !q.SkipRerank {
		before = make(map[[2]int64]float32, len(hits))
		for i := range hits {
			before[[2]int64{hits[i].ConceptID, int64(hits[i].Ord)}] = hits[i].Score
		}
		reranked, rerr := s.rerank(ctx, text, hits, limit)
		if rerr != nil {
			fallback = "reranker failed: " + shortErr(rerr)
			s.logger.Warn("capsa: reranker failed, keeping the search order", "error", rerr)
		} else {
			mode, hits = mode+"+rerank", reranked
		}
	}
	if !strings.HasSuffix(mode, "+rerank") {
		if mode == "vector" {
			// The provider's order, with the lexical tweaks on top of it.
			hits = lexRerank(hits, Terms(text), limit)
		} else {
			// BM25 is a ranking by the words themselves: the key-term boost
			// is a vector-mode correction on a cosine's scale (+0.02 a
			// term), and on a BM25 score it would reorder by hand what the
			// score already weighs. The diversity rule is all that is
			// applied here.
			hits = diversify(hits, limit)
		}
	}
	res := &Result{Mode: mode, Hits: make([]Hit, 0, len(hits)), Fallback: fallback, Reranker: s.cfg.RerankerName()}
	source := ModeWord
	if strings.TrimSuffix(mode, "+rerank") == "vector" {
		source = ModeVector
	}
	// identity is the configured model's: a chunk whose vector another
	// identity made — or none, or an unrecorded one — is pending. Without a
	// provider nothing is pending: there is no identity to make it again.
	identity := s.chunkIdentity()
	for i := range hits {
		h := &hits[i]
		var search *float32
		if sc, ok := before[[2]int64{h.ConceptID, int64(h.Ord)}]; ok {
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
	res.LowConfidence = mode == "vector" && lowConfidence(hits)
	res.LatencyMs = int(time.Since(start).Milliseconds())

	var top *float32
	if len(hits) > 0 {
		top = &hits[0].Score
	}
	// Two writes end a search, and both record use — a row of the query
	// log and the token's `last_used_at` — so neither is awaited: a flush
	// of the write-ahead log on every search cost 78.5 ms p50 against 12.9
	// (2026-12-05, a durable server at the engine's default interval). The
	// answer is final; the record is in the log's buffer when the call
	// returns (store/doc.go, "A sequence of requests"). Nothing reads
	// either back to decide anything.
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

// lexRerank applies the cheap, measured tweaks on top of the provider's order
// (the vector search): a small boost for chunks that literally contain query
// terms (identifiers and numbers stay findable whatever the model makes of
// them), then at most two chunks per concept among the first results, so one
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

var allScopes = []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}

// removedScopeSkills is the scope of the Skill feature, which left capsa
// (CHANGELOG, «Removed»): refused by name, as removed. A token of a past
// build that carries it keeps working — the gate never asks for it.
const removedScopeSkills = "skills"

// CreateToken issues a bearer token and returns its plaintext once: a token
// of the installation's tool groups.
func (s *Service) CreateToken(ctx context.Context, actor, name string, scopes, bundles []string) (string, *store.Token, error) {
	return s.CreateTokenWithGroups(ctx, actor, name, scopes, bundles, nil)
}

// TokenGroups is every name a token's own tool groups may hold: the groups
// of CAPSA_TOOLS — the four that are on by default and `literal`, which is
// not — and `core`, the tools every agent needs (docs/mcp.md §3). The MCP
// package cannot be imported here — it imports this one — so a test there
// holds the two lists equal.
var TokenGroups = []string{"memory", "consolidate", "tasks", "lint", "core", "literal"}

// ErrInvalidToolGroup is a token's tool group that is no group's name.
var ErrInvalidToolGroup = errors.New("invalid tool group")

// CreateTokenWithGroups is CreateToken with the token's own tool groups
// (Token.ToolGroups, `token create --tools`): the catalog the token is
// shown is the installation's groups met with these. nil or empty is the
// installation's. The names are trimmed, sorted, deduplicated and each must
// be one of TokenGroups.
func (s *Service) CreateTokenWithGroups(ctx context.Context, actor, name string, scopes, bundles, tools []string) (string, *store.Token, error) {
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
		if sc == removedScopeSkills {
			return "", nil, fmt.Errorf("%w: %q (the skills scope was removed: Skills left capsa)", ErrInvalidScope, sc)
		}
		if !slices.Contains(allScopes, sc) {
			return "", nil, fmt.Errorf("%w: %q", ErrInvalidScope, sc)
		}
	}
	tools, err := normalizeToolGroups(tools)
	if err != nil {
		return "", nil, err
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
	extra := map[string]any{"scopes": scopes, "bundles": ids}
	if len(tools) > 0 {
		extra["tools"] = tools // the audit detail carries identifiers, never a secret
	}
	tok, err := s.repo.CreateTokenWithGroups(ctx, name, hashToken(plaintext), plaintext[:12], scopes, ids, tools,
		&store.AuditRow{Actor: actor, Action: "token.create", Extra: extra})
	if err != nil {
		return "", nil, wrap("create token", err)
	}
	return plaintext, tok, nil
}

// normalizeToolGroups reads a token's tool groups as given: trimmed, the
// empty names dropped, sorted and deduplicated; an empty list is none (nil).
// A name that is no group's is ErrInvalidToolGroup.
func normalizeToolGroups(tools []string) ([]string, error) {
	var out []string
	for _, name := range tools {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		out = append(out, name)
	}
	slices.Sort(out)
	out = slices.Compact(out)
	for _, name := range out {
		if !slices.Contains(TokenGroups, name) {
			return nil, fmt.Errorf("%w: %q (%s)", ErrInvalidToolGroup, name, strings.Join(TokenGroups, ", "))
		}
	}
	return out, nil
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
// turns it on), and so invisible to the normalised search — page by page,
// the concepts in key order (page of them at a time), until the end of them:
// `capsa index`'s, before the vectors. It answers how many it made. With the setting off it does nothing: no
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
	total, after := 0, ""
	for {
		made, last, more, err := s.repo.FillTextNorm(ctx, after, page)
		total += made
		if err != nil {
			return total, fmt.Errorf("fill the chunks' normalised words: %w", err)
		}
		if !more {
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
	// Resends is what this process's write sender counted: the requests it
	// took, the sends that followed a transaction conflict (another writer
	// grew the audit counter first), and the writes that ended in ErrConflict.
	// A counter of the process — the server's own through the admin API, a
	// command's own through `capsa stats` — never of the graph.
	Resends store.ResendStats `json:"resends"`
}

// Stats returns the aggregates. It folds a small page of the query log
// first (foldQueryLogAt), so the statistics are read off the counters.
func (s *Service) Stats(ctx context.Context) (*Stats, error) {
	bundles, err := s.ListBundles(ctx)
	if err != nil {
		return nil, err
	}
	s.foldQueryLogAt(ctx, time.Now())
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
	return &Stats{Bundles: bundles, Queries: queries, Tokens: len(tokens), StaleEmbeddings: stale, Resends: s.repo.Resends()}, nil
}

// Stats' fold of the query log: a page of statsFoldRows rows while a page
// comes back full, at most statsFoldPages. The janitor's pass folds the
// log's bulk (store.QueryLogFoldPage a pass); this one keeps the fold
// moving between two passes. It does not make a backlog cheap: the
// statistics walk every unfolded row — Stats is 5.3 s over 100,000 of them
// and 4.8 ms once they are folded (2026-12-05,
// BenchmarkH1StatsAfterFold) — so the janitor's pass is what clears one. A
// page of this size is 12.6 / 16.6 ms p50 / p95 behind 10,000 rows
// (BenchmarkH1FoldSmall): its requests more than its rows.
const (
	statsFoldRows  = 100
	statsFoldPages = 5
)

// FoldQueryLog folds at most limit rows of the query log into its counters
// and returns how many it took — the janitor's pass. Rows younger than the
// store's grace stay for the next page, and a page that landed already is
// 0 rows and no error.
func (s *Service) FoldQueryLog(ctx context.Context, limit int) (int, error) {
	n, err := s.repo.FoldQueryLog(ctx, limit, time.Now())
	if err != nil {
		return 0, wrap("the query log's fold", err)
	}
	return n, nil
}

// prunePages bounds a pass of the retention: pages of
// store.QueryLogPrunePage rows while one comes back full, at most this
// many — ten thousand rows a pass.
const prunePages = 10

// PruneQueryLog deletes the query log's rows older than before — folded
// rows only, the store's rule — and returns how many it deleted: the
// janitor's retention. A pass takes at most prunePages pages; the rest is
// the next pass's.
func (s *Service) PruneQueryLog(ctx context.Context, before time.Time) (int, error) {
	deleted := 0
	for range prunePages {
		n, err := s.repo.PruneQueryLog(ctx, before, store.QueryLogPrunePage)
		if err != nil {
			return deleted, wrap("the query log's prune", err)
		}
		deleted += n
		if n < store.QueryLogPrunePage {
			break
		}
	}
	return deleted, nil
}

// foldQueryLogAt is Stats' fold, on the clock it is given. It never fails
// Stats: with nothing folded the statistics are read off the unfolded tail,
// and a fold that fails is logged — by the error, which carries a code.
func (s *Service) foldQueryLogAt(ctx context.Context, now time.Time) {
	for page := range statsFoldPages {
		n, err := s.repo.FoldQueryLog(ctx, statsFoldRows, now)
		if err != nil {
			s.logger.Warn("capsa: the query log's fold failed", "page", page, "error", err)
			return
		}
		if n < statsFoldRows {
			return
		}
	}
}

// RecentQueries returns the newest logged searches (the admin log view).
func (s *Service) RecentQueries(ctx context.Context, limit int) ([]store.QueryLogEntry, error) {
	queries, err := s.repo.RecentQueries(ctx, min(max(limit, 1), 1000))
	return queries, wrap("recent queries", err)
}

// QueryPage is one page of the query log, newest first, with the cursor of
// the next page: the last row's id when more follow, 0 at the end.
type QueryPage struct {
	Queries []store.QueryLogEntry `json:"queries"`
	Next    int64                 `json:"next"`
	HasMore bool                  `json:"has_more"`
}

// Queries returns the newest logged searches, newest first — below the id
// before when it is above zero — of one tool and one mode when named. The
// log carries no bundle, so nothing filters by one. limit as on the feed.
func (s *Service) Queries(ctx context.Context, before int64, tool, mode string, limit int) (*QueryPage, error) {
	limit = feedLimit(limit)
	rows, err := s.repo.QueriesBefore(ctx, before, tool, mode, limit+1)
	if err != nil {
		return nil, wrap("queries", err)
	}
	page := &QueryPage{Queries: []store.QueryLogEntry{}}
	if len(rows) > limit {
		rows, page.HasMore = rows[:limit], true
	}
	page.Queries = rows
	if page.HasMore {
		page.Next = rows[len(rows)-1].ID
	}
	return page, nil
}

// QueryByID is one logged search by its id: what a history row re-runs
// from, read by its number. ErrNotFound when no row has the id.
func (s *Service) QueryByID(ctx context.Context, id int64) (store.QueryLogEntry, error) {
	entry, err := s.repo.QueryByID(ctx, id)
	return entry, wrap("query by id", err)
}

// RecentAudit returns the newest audit rows.
func (s *Service) RecentAudit(ctx context.Context, limit int) ([]store.AuditEntry, error) {
	audit, err := s.repo.RecentAudit(ctx, min(max(limit, 1), 1000))
	return audit, wrap("recent audit", err)
}
