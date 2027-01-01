package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/rerank"
	"github.com/svetlovtech/capsa/internal/store"
)

// ErrInvalidQuery marks an empty search.
var ErrInvalidQuery = errors.New("capsa: query is empty")

// MaxQueryRunes bounds a search's query, in characters as the schema counted
// them when it carried the bound. A query over it is cut to its first
// MaxQueryRunes characters before anything is embedded: nothing longer
// reaches a provider.
const MaxQueryRunes = 8192

// MaxFilterPrefixes and MaxFilterRunes bound the excluded paths and the source of a search's filter — and of a
// retirement by a filter — in characters as the schema counts a string: at most MaxFilterPrefixes prefixes, each
// one to MaxFilterRunes characters, and a source of at most MaxFilterRunes. The bounds are the service's: a door
// names them in its schema and its document and asks them in its own words, and the service asks them before any
// read, so a caller that reaches it with no door is refused too — the store reads a prefix as the start of a path,
// and an empty one would keep out every row.
const (
	MaxFilterPrefixes = 16
	MaxFilterRunes    = 256
)

// ErrInvalidMode marks a mode that names no leg of the search.
var ErrInvalidMode = errors.New("capsa: unknown search mode (hybrid, vector or word)")

// ErrInvalidStale marks a stale filter that names none of its three values.
var ErrInvalidStale = errors.New("capsa: unknown stale filter (any, only or exclude)")

// ErrInvalidTime marks a created range's bound that is neither an RFC 3339
// stamp with its offset nor a full date.
var ErrInvalidTime = errors.New("capsa: a time must be RFC 3339 with its offset, as 2026-01-02T15:04:05+03:00, or a full date, as 2026-11-01")

// ErrInvalidFilter marks a filter past its bounds: more excluded paths than MaxFilterPrefixes, one that is empty
// or over MaxFilterRunes characters, or a source over MaxFilterRunes.
var ErrInvalidFilter = errors.New("capsa: a filter is past its bounds")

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
	// reciprocal rank (FuseRRF, k = rRFK).
	modeHybrid = "hybrid"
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
	// ExcludePathPrefixes keeps out the concepts whose path starts with any of them; with PathPrefix both
	// hold: inside the one and outside the others. nil excludes nothing.
	ExcludePathPrefixes []string `json:"exclude_path_prefixes,omitempty"`
	// Source keeps the concepts with a `sources` entry whose `resource` starts with it, as PathPrefix
	// stands to a path ("" — every source).
	Source string `json:"source,omitempty"`
	// GeneratedAfter and GeneratedBefore narrow the search to the concepts whose frontmatter carries
	// `generated.at` at or after the one and at or before the other: the document's own date, never the
	// store's time of a write. The zero leaves that side open.
	GeneratedAfter  time.Time `json:"generated_after,omitzero"`
	GeneratedBefore time.Time `json:"generated_before,omitzero"`
	// Where keeps the concepts whose frontmatter carries every named key with the value as its scalar
	// text; nil is no filter.
	Where map[string]string `json:"where,omitempty"`
	// Facets asks for the counts of the candidates by type and by the first folder of their path beside the
	// hits — the first FacetsCandidates of the order, after the filters. The pool a search reads is then at
	// least that wide.
	Facets bool `json:"facets,omitempty"`
	// Unlogged leaves the query log alone and counts no show: a search the server made on its own is not
	// one an agent asked for, and a search asked with inspect=true over the HTTP API is a look, not a use.
	// No tool sets it.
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
	// Bytes is the content's size — the file's, as memory_get answers it as content_bytes. Never in an answer
	// as the service's hit is marshalled: the HTTP doors' answers are as they were, and a tool that answers it
	// — memory_search, memory_list — writes it from its own shape, when `fields` names `bytes`.
	Bytes int `json:"-"`
	// Snippet is the chunk about the match, made of the chunk's text by no model: a hit the word leg matched answers
	// the window around the densest run of the query's terms, a hit of the vectors alone the head; at most
	// SnippetMaxRunes characters, empty when the chunk is. The key is always in a hit, as links, tags and updated are.
	Snippet string `json:"snippet"`
	// Links is how many links the concept has in the link graph, both ways: 0 when it has none.
	Links int `json:"links"`
	// Tags is the concept's tags as its file names them; an empty list when it has none — never nil in an
	// answer, so the key is an array.
	Tags []string `json:"tags"`
	// Updated is the time of the concept's last change, RFC 3339 — the figure memory_list and the change feed
	// answer.
	Updated string `json:"updated"`
	// Ord is the chunk's place in its concept, from 0; Source is the leg that placed the hit ("vector" or
	// "word"); SearchScore is the source's score before a reranker ordered the hits. The admin route's alone.
	Ord         int      `json:"-"`
	Source      string   `json:"-"`
	SearchScore *float32 `json:"-"`
	// Cosine is the cosine the vector leg measured for the hit before the fusion or the lexical boost
	// changed Score; nil when the vector leg did not place the hit. It is never in an answer: the mirror of a
	// create reads it (service.NearOf).
	Cosine *float32 `json:"-"`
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
	// Facets are the candidates counted by type and by folder, when the query asked for them; nil otherwise.
	Facets *Facets `json:"facets,omitempty"`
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
	// vecScore keeps the original cosines when fusion or a lexical boost changes scores.
	vecScore map[hitKey]float32
	// similar says the nearest words answered: no leg found a row.
	similar bool
	// asWritten says the plain index answered: the normalised words found no row, and the text was asked as written.
	// Its score is another index's than the base's history: judged by no line and kept by no history.
	asWritten bool
	// threshold is the base's line for a word answer — the fifth percentile of its history (wordThreshold) —
	// and zero when the base has none: under it a best BM25 score is the answer's doubt.
	threshold float32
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

// answered names the answer's mode where the single answer is built, after the merge: the word search's where the
// words as written are what answered — their rows stand under `fts` — and the state's elsewhere. A state's mode is
// the merge's contract, the legs that answered in its database, which a fallback of an empty answer leaves as it
// found it; the answer's mode is what Result.Mode names, what the reranker's switch reads and the query log's row
// keeps.
func (st *searchState) answered() {
	if st.asWritten {
		st.mode = modeFTS
	}
}

// FallbackSimilar is what Result.Similar says when the nearest words answered.
const FallbackSimilar = "similar"

// search is the search: its twenty methods stand on it — the legs and their fusion, the reranker and the view —
// and it holds what they read: the home's store, the logger, the seven settings as New made them, the bases'
// setting, and the calls that cross into other families, each behind a one-method interface. Nothing of it is
// *Service: the provider is read through providerSource at the call, as the indexing reads the service's.
type search struct {
	repo   store.Store
	logger *slog.Logger
	// maxLimit, defaultLimit, rerankCandidates, rerankMinScore, rerankWords and rerankVector are the settings the
	// search reads, as New normalized them; reranker is the configured reranker, nil when there is none.
	maxLimit         int
	defaultLimit     int
	rerankCandidates int
	rerankMinScore   float32
	rerankWords      bool
	rerankVector     bool
	reranker         rerank.Provider
	// perBase says the bases live in a database of their own: a search that names no base asks every base's.
	perBase bool
	// The crosses: one method each, satisfied by *Service as New feeds them.
	providers providerSource
	bundles   bundleResolver
	bases     everyBaseLister
	batches   batchHolder
	stores    storeHolder
	identity  vectorIdentity
	shown     shownCounter
	counted   searchCounter
	// breakers is the provider's breaker: the failures that time can change, and the pause they open.
	breakers *breaker
	// rerankBreaker is the reranker's own — the same states, pauses and probe over its one call: a dead reranker is
	// not a dead embeddings provider, and one does not open the other.
	rerankBreaker *breaker
	// rerankCache keeps the scores the reranker gave a query over its candidates; nil when the cache is off.
	rerankCache *rerankCache
	// thresholds are the bases' lines for a word answer, by the id of the base ("" the searches of every base),
	// read from the query log at thresholdsAt and standing wordThresholdSpan: a search inside the span reads the
	// memory alone. thresholdsMu keeps the two. now is the clock they are read by.
	thresholdsMu sync.Mutex
	thresholds   map[string]float32
	thresholdsAt time.Time
	now          func() time.Time
}

// shownCounter grows the reads of the concepts a search showed: the service's countShown. The search asks for that
// one method.
type shownCounter interface {
	countShown(ctx context.Context, batches []readBatch)
}

// searchCounter counts one answered search: the service's countSearch. The search asks for that one method.
type searchCounter interface {
	countSearch(door, mode, fallbackClass string)
}

// newSearch makes the search over what its methods read: the settings as New normalized them, and the service
// behind the eight interfaces of the crosses.
func newSearch(repo store.Store, logger *slog.Logger, maxLimit, defaultLimit, rerankCandidates int, rerankMinScore float32,
	rerankWords, rerankVector bool, reranker rerank.Provider, rerankCacheTTL time.Duration, perBase bool, providers providerSource, bundles bundleResolver,
	bases everyBaseLister, batches batchHolder, stores storeHolder, identity vectorIdentity, shown shownCounter,
	counted searchCounter) *search {
	s := &search{repo: repo, logger: logger, maxLimit: maxLimit, defaultLimit: defaultLimit,
		rerankCandidates: rerankCandidates, rerankMinScore: rerankMinScore, rerankWords: rerankWords,
		rerankVector: rerankVector, reranker: reranker, perBase: perBase, providers: providers, bundles: bundles,
		bases: bases, batches: batches, stores: stores, identity: identity, shown: shown, counted: counted,
		breakers: newBreaker("embedding provider", "provider", embed.IsDown), now: time.Now,
		rerankBreaker: newBreaker("reranker", "reranker", rerank.IsDown)}
	// The cache keeps what a configured reranker answered: with none there is nothing to keep, whatever the span.
	if reranker != nil && rerankCacheTTL > 0 {
		s.rerankCache = newRerankCache(rerankCacheTTL)
		s.rerankCache.now = s.now
	}
	return s
}

// Search is the search's method, reached through the service: it ranks the chunks of the allowed bundles against
// the query, and every call is logged but a search the server made on its own (Query.Unlogged).
func (s *Service) Search(ctx context.Context, tok *store.Token, q *Query) (*Result, error) {
	return s.search.Search(ctx, tok, q)
}

// Search ranks the chunks of the allowed bundles against the query: the legs, their fusion, the reranker, the cut
// to the limit and the listing. Every call is logged but a search the server made on its own (Query.Unlogged).
func (s *search) Search(ctx context.Context, tok *store.Token, q *Query) (*Result, error) {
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
	st.answered()
	// The line of the base the words are judged by: read once for the answer, whatever leg gave it — only a
	// word answer is judged (wordDoubt).
	st.threshold = s.baseThreshold(ctx, filter.BundleID)
	st.keepStale(filter.Stale, start)
	// The facets count the order as the legs fused it, after the filters and before a reranker and the cut
	// to the limit choose from it.
	var facets *Facets
	if q.Facets {
		facets = facetsOf(st.hits)
	}
	s.rerankStage(ctx, text, &st, q, limit)
	st.order(text, limit)
	st.nearestOnly()
	res := s.hitsView(&st, start)
	res.Facets = facets
	if err := s.listing(ctx, &st, res, text); err != nil {
		return nil, err
	}
	res.QueryRunes = cutFrom
	if !q.Unlogged {
		s.logSearch(ctx, tok, text, filter.BundleID, &st, len(res.Hits), res.LowConfidence, start)
		s.shown.countShown(ctx, shownBatches(&st, res))
		s.counted.countSearch(q.Door, st.mode, st.fallbackClass)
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
	if q.Mode != "" && q.Mode != modeHybrid && q.Mode != ModeVector && q.Mode != ModeWord {
		return "", 0, ErrInvalidMode
	}
	return text, cutFrom, nil
}

// filterRefused names the first of the excluded paths and the source past their bounds — the parameter and its
// bound, never a value — or none. It is asked before any read: a door refuses in its own words first, and the
// search and a retirement by a filter ask it for a caller that reaches the service with no door.
func (q *Query) filterRefused() error {
	if len(q.ExcludePathPrefixes) > MaxFilterPrefixes {
		return fmt.Errorf("%w: exclude_path_prefixes: at most %d", ErrInvalidFilter, MaxFilterPrefixes)
	}
	for _, prefix := range q.ExcludePathPrefixes {
		if n := utf8.RuneCountInString(prefix); n == 0 || n > MaxFilterRunes {
			return fmt.Errorf("%w: exclude_path_prefixes: each is 1 to %d characters", ErrInvalidFilter, MaxFilterRunes)
		}
	}
	if utf8.RuneCountInString(q.Source) > MaxFilterRunes {
		return fmt.Errorf("%w: source: at most %d characters", ErrInvalidFilter, MaxFilterRunes)
	}
	return nil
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

// logSearch writes what ends a search — a row of the query log and the token's `last_used_at` —
// and neither is awaited: a flush of the write-ahead log on every search cost 78.5 ms p50 against
// 12.9 (2026-12-05). Nothing reads either back to decide anything.
func (s *search) logSearch(ctx context.Context, tok *store.Token, text, bundleID string, st *searchState, answered int, low bool, start time.Time) {
	var top *float32
	// An answer of the plain index keeps no best score: its BM25 is another index's, and a base's line is read from
	// the normalised words' scores alone — the two are not one measure.
	if len(st.hits) > 0 && !st.asWritten {
		top = &st.hits[0].Score
	}
	// The row keeps the search's own signal: low with a result, and never without one. A reader of what
	// the agents did not find takes a line for weak from this key alone. The nearest words are kept apart:
	// an answer of them alone found nothing, and it is no base's history of what its words find.
	weak := answered > 0 && low
	_ = s.repo.QueryLog(ctx, tok.ID, "memory_search", text, bundleID, st.mode, time.Since(start), answered, top, hitKeys(st.hits),
		&store.QueryLogMarks{LowConfidence: weak, Similar: st.similar}, store.Unawaited())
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
func (s *search) answerLimit(n int) int {
	if n == 0 {
		return s.defaultLimit
	}
	return min(max(n, 1), s.maxLimit)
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
