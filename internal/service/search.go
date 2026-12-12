package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/svetlovtech/capsa/internal/embed"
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

// searchDatabases is the one filter both legs of a search read through, and the stores the search asks, one after
// another. A token restricted to some bundles searches only those, whether or not the request names a bundle: the
// restriction belongs to the filter — BundleIDs is the token's in every database asked —, never to a branch that
// resolves a bundle name.
func (s *Service) searchDatabases(ctx context.Context, tok *store.Token, q *Query) (store.Filter, everyBase, error) {
	filter := store.Filter{
		Type: q.Type, Tags: q.Tags, TagsAll: q.TagsAll, IncludeNotCurrent: q.IncludeNotCurrent, BundleIDs: tok.BundleIDs,
		PathPrefix: q.PathPrefix, Stale: q.Stale, CreatedAfter: q.CreatedAfter, CreatedBefore: q.CreatedBefore,
		UpdatedAfter: q.UpdatedAfter, UpdatedBefore: q.UpdatedBefore, Where: q.Where,
	}
	if !q.Stale.Valid() {
		return filter, everyBase{}, ErrInvalidStale
	}
	if q.Bundle == "" {
		// With the setting off every base is the home's: the search reads the home's, as it always did.
		if s.baseStores == nil {
			return filter, homeAlone(s.repo), nil
		}
		dbs, err := s.storesOfEveryBase(ctx, tok)
		return filter, dbs, err
	}
	b, err := s.bundle(ctx, q.Bundle)
	if err != nil {
		return filter, everyBase{}, err
	}
	if err := visible(tok, b); err != nil {
		return filter, everyBase{}, err
	}
	repo, done, err := s.holdStore(ctx, b)
	if err != nil {
		return filter, everyBase{}, err
	}
	filter.BundleID = b.ID
	return filter, everyBase{repos: []store.Store{repo}, holds: []func(){done}}, nil
}

// everyBase is the databases a read asks, each once. A read that names a base holds its one store from its first use to
// its last (repos, holds). A read that names no base carries the registry's rows (rows) — a database once, with a base of
// the caller's in it — and holds their stores a batch at a time, never all at once: the registry keeps sixteen open
// and closes the least recently used for a seventeenth, and a read that held every one would hold the pool's
// connections before it asked the first. home says the home's is among the rows: a base of the caller's lives there.
// homeAlone answers the home's store alone, as a read with the setting off always did.
type everyBase struct {
	repos []store.Store
	rows  []store.BundleDatabase
	home  bool
	holds []func()
}

// homeAlone is the databases of a read that asks the home's store alone.
func homeAlone(home store.Store) everyBase {
	return everyBase{repos: []store.Store{home}, home: true}
}

// release lets go of the holds that keep the stores open: the read is over.
func (d *everyBase) release() {
	for _, done := range d.holds {
		done()
	}
}

// databasesPage is how many databases one page of the discovery asks the registry for (BundleDatabases).
const databasesPage = 100

// storesOfEveryBase is the databases of a read that names no base, with the setting on. The registry is read by its
// databases — in the home, a page at a time behind a cursor, and never through the listing, which computes a count
// of every base and refuses past its bound —, and every row, a database with a base of the caller's in it, is kept
// as it came: one database once, whatever bases of the caller's live in it. A base the caller may not read asks for
// none, whatever database it lives in. No store is held here — the read holds them a batch at a time (holdRows). No
// base of the caller's is in the registry: the home's store alone, asked as it always was.
func (s *Service) storesOfEveryBase(ctx context.Context, tok *store.Token) (everyBase, error) {
	rows, err := s.registryDatabases(ctx, tok.BundleIDs)
	if err != nil {
		return everyBase{}, err
	}
	dbs := everyBase{}
	for i := range rows {
		if tok.AllowsBundle(rows[i].Bundle.ID) {
			dbs.rows = append(dbs.rows, rows[i])
			dbs.home = dbs.home || rows[i].Database == ""
		}
	}
	if len(dbs.rows) == 0 {
		return homeAlone(s.repo), nil
	}
	return dbs, nil
}

// holdRows holds the stores of one batch of the registry's rows — eight at most — for a read that names no base:
// each database's store, the home's for a base that lives there, held to the batch's last use; repos and rows answer
// together, a store for the row it was opened for. A database that cannot be opened is left out: the read goes on
// without that base, and the log names it. Another error lets the holds taken go. The read names itself for that line.
func (s *Service) holdRows(ctx context.Context, rows []store.BundleDatabase, read string) (everyBase, error) {
	batch := everyBase{}
	for i := range rows {
		b := &rows[i].Bundle
		repo, done, err := s.holdStore(ctx, b)
		if errors.Is(err, ErrBaseDatabase) {
			s.logger.Warn("capsa: the database of a base cannot be opened, the read over every base goes on without it", "read", read, "base", b.Slug)
			continue
		}
		if err != nil {
			batch.release()
			return everyBase{}, err
		}
		batch.repos = append(batch.repos, repo)
		batch.rows = append(batch.rows, rows[i])
		batch.holds = append(batch.holds, done)
	}
	return batch, nil
}

// searchEvery is the search over the databases asked, one after another — never together: each is a load on one
// server. One database — the home's alone, or a base the request names — answers as it always did. Several: their
// stores are held, asked and let go eight at a time, so no request holds the registry's sixteen; each is asked for
// the candidate width, never the limit, with the one filter, and their answers merge into one state (mergeStates)
// before anything is cut. A database whose search fails ends the search with its error, as one database's does. The
// query's vector is the search's one (queryVector): every database is asked by it, and the provider's failure is
// every database's.
func (s *Service) searchEvery(ctx context.Context, dbs *everyBase, text string, filter *store.Filter, q *Query, limit int) (searchState, error) {
	if len(dbs.rows) == 0 {
		st, err := s.searchLeg(ctx, dbs.repos[0], text, filter, q, limit, &queryVector{})
		if err != nil {
			return searchState{}, err
		}
		st.repo = dbs.repos[0]
		return st, nil
	}
	qv := &queryVector{}
	var states []searchState
	var rows []store.BundleDatabase
	for start := 0; start < len(dbs.rows); start += maxHeldStores {
		batch, err := s.holdRows(ctx, dbs.rows[start:min(start+maxHeldStores, len(dbs.rows))], "search")
		if err != nil {
			return searchState{}, err
		}
		for i, repo := range batch.repos {
			other, err := s.searchLeg(ctx, repo, text, filter, q, limit, qv)
			if err != nil {
				batch.release()
				return searchState{}, err
			}
			states = append(states, other)
			rows = append(rows, batch.rows[i])
		}
		batch.release()
	}
	if len(states) == 0 {
		// Every database was left out: the home's store alone answers, as when no base of the caller's is registered.
		home := homeAlone(s.repo)
		return s.searchEvery(ctx, &home, text, filter, q, limit)
	}
	return mergeStates(states, rows)
}

// mergeStates is the answer of several databases as one state. The lists merge by the score of the mode that
// answered — the cosines, the words' figures or the fused shares —, best first, a tie keeping the earlier database's
// hit; they are cut once, after this. BM25's figure is each database's own: the order of the words is honest only
// where their statistics are alike. When one leg failed in a database and not in another the answers are of two
// modes, whose scores compare no better than the legs' do: the union answers by the leg that answered in every
// database, as one database answers by the leg that answered in it. A database that lost its vectors and another its
// words is an error, as both legs failing in one database is. rows is the registry's row of each state's database.
func mergeStates(states []searchState, rows []store.BundleDatabase) (searchState, error) {
	for i := 1; i < len(states); i++ {
		if states[i].mode != states[0].mode {
			return byTheLegThatAnsweredEverywhere(states, rows)
		}
	}
	return union(states[0].mode, states, rows, func(st *searchState) []store.Hit { return st.hits }), nil
}

// byTheLegThatAnsweredEverywhere is mergeStates for answers of two modes: the words' when every database answered
// them — a fused answer carries its word leg — and else the vectors'; the reason of the leg that failed is the
// union's.
func byTheLegThatAnsweredEverywhere(states []searchState, rows []store.BundleDatabase) (searchState, error) {
	words, vectors := true, true
	var lostVector, lostWord string
	for i := range states {
		switch states[i].mode {
		case modeFTS:
			vectors = false
			if lostVector == "" {
				lostVector = states[i].fallback
			}
		case ModeVector:
			words = false
			if lostWord == "" {
				lostWord = states[i].fallback
			}
		}
	}
	switch {
	case words:
		return union(modeFTS, states, rows, func(st *searchState) []store.Hit { return st.words }), nil
	case vectors:
		return union(ModeVector, states, rows, func(st *searchState) []store.Hit { return st.vectors }), nil
	}
	return searchState{}, fmt.Errorf("search over several databases: %s; %s", lostVector, lostWord)
}

// union is the lists of the states — the one leg picks from each — in one state of the mode given: the hits merge
// by score, the vector leg's cosines are one map, the fallback is the first named, and every hit keeps the registry's
// row of the database it was read from, by its base. A database whose legs found no row may have answered by its
// nearest words: they stand in the union while no database found a row — by any leg, whatever leg the union answers
// by —, and the union keeps their mark; a row found anywhere sends them back to nothing, as in one database, where
// they are not asked then.
func union(mode string, states []searchState, rows []store.BundleDatabase, leg func(*searchState) []store.Hit) searchState {
	out := searchState{mode: mode, stores: make(map[string]*store.BundleDatabase)}
	var found, nearest []store.Hit
	regular := false
	for i := range states {
		st := &states[i]
		if out.fallback == "" {
			out.fallback, out.fallbackClass = st.fallback, st.fallbackClass
		}
		for k, v := range st.vecScore {
			if out.vecScore == nil {
				out.vecScore = make(map[hitKey]float32, len(st.vecScore)*len(states))
			}
			out.vecScore[k] = v
		}
		row := rows[i]
		for j := range st.hits {
			out.stores[st.hits[j].BundleID] = &row
		}
		if st.similar {
			nearest = append(nearest, st.hits...)
		} else {
			found = append(found, leg(st)...)
			regular = regular || len(st.hits) > 0
		}
	}
	out.hits = found
	if len(found) == 0 && !regular {
		out.hits, out.similar = nearest, len(nearest) > 0
	}
	slices.SortStableFunc(out.hits, func(a, b store.Hit) int { return cmp.Compare(b.Score, a.Score) })
	return out
}

// searchLeg is the leg that answers a search and how the answer will name it: the hybrid —
// both legs at once, fused — unless the caller asked for one by name (ModeVector, ModeWord).
// One leg of the hybrid failing leaves the other to answer; each fall is named in Fallback.
// Only the vector leg names the identity whose chunks are ranked. Each leg reads as wide as
// its own reranker decision needs (candidateWidth).
func (s *Service) searchLeg(ctx context.Context, repo store.Store, text string, filter *store.Filter, q *Query, limit int, qv *queryVector) (searchState, error) {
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
func (s *Service) wordLeg(ctx context.Context, repo store.Store, text string, filter *store.Filter, q *Query, limit int, reason, class string) (searchState, error) {
	var st searchState
	st.mode, st.fallback, st.fallbackClass = modeFTS, reason, class
	filter.EmbeddingModel = ""
	hits, err := repo.SearchFTS(ctx, text, filter, s.candidateWidth(modeFTS, q, limit))
	st.hits, st.words = hits, hits
	if err != nil {
		return st, wrap("word search", err)
	}
	s.withSimilar(ctx, repo, text, filter, &st)
	return st, nil
}

// withSimilar is the state given, and when its legs answered no row, the nearest words' answer in their place:
// the mode and the reason stand, and the answer says the fallback answered. The nearest words are asked of the
// store the legs read — a base's own when the base lives in a database of its own.
func (s *Service) withSimilar(ctx context.Context, repo store.Store, text string, filter *store.Filter, st *searchState) {
	if len(st.hits) > 0 {
		return
	}
	st.hits = s.similarLeg(ctx, repo, text, filter)
	st.similar = len(st.hits) > 0
}

// similarLeg is the fallback of an empty answer: the chunks nearest to the query by trigram similarity, over
// the normalised words and the same filter, in the store the search read. It is asked when a search answered no
// row and failed not — a search that found something is ranked by its words, and nothing forgives a letter then.
// Its own failure leaves the empty answer and is never the search's error.
func (s *Service) similarLeg(ctx context.Context, repo store.Store, text string, filter *store.Filter) []store.Hit {
	hits, err := repo.SearchSimilar(ctx, text, filter)
	if err != nil {
		s.logger.Warn("capsa: the fallback of the nearest words failed, answering nothing", "error", err)
		return nil
	}
	return hits
}

// vectorLeg runs the vector leg by name: chunks this identity made, and those of no recorded
// model, are the candidates (Filter.EmbeddingModel). A provider that fails is the word
// search's answer, named in Fallback — and it fails for the whole search (queryVector).
func (s *Service) vectorLeg(ctx context.Context, repo store.Store, text string, filter *store.Filter, q *Query, limit int, qv *queryVector) (searchState, error) {
	if s.embed == nil {
		// No provider is configured: the word search index has every chunk (it is there from the chunk's write).
		return s.wordLeg(ctx, repo, text, filter, q, limit, "no embedding provider configured", fallbackNoProvider)
	}
	hits, err := s.vectorHits(ctx, repo, text, filter, q, limit, qv)
	if err == nil {
		return searchState{mode: ModeVector, hits: hits, vectors: hits}, nil
	}
	if _, ok := errors.AsType[providerError](err); !ok {
		// The store's vector search failed: its error is answered, as it always did. Only the
		// provider's failure is the word search's to stand in for.
		return searchState{}, err
	}
	reason := "embedding provider failed: " + shortErr(err)
	return s.wordLeg(ctx, repo, text, filter, q, limit, reason, fallbackProviderFailed)
}

// providerError is the embeddings provider's failure to make the query's vector: the one failure of the
// vector leg the word search stands in for when the vector search is asked by name. Its text is the
// provider's error's own: the answer's fallback_reason was always the provider's failure in capsa's words.
type providerError struct{ err error }

func (e providerError) Error() string { return e.err.Error() }

func (e providerError) Unwrap() error { return e.err }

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
func (q *queryVector) of(ctx context.Context, s *Service, text string) ([]float32, error) {
	q.once.Do(func() {
		if s.embed == nil {
			return
		}
		vecs, err := s.embed.Embed(ctx, []string{text}, embed.Query)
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
func (s *Service) vectorHits(ctx context.Context, repo store.Store, text string, filter *store.Filter, q *Query, limit int, qv *queryVector) ([]store.Hit, error) {
	vec, err := qv.of(ctx, s, text)
	if err != nil {
		return nil, err
	}
	f := *filter
	f.EmbeddingModel = s.chunkIdentity()
	hits, err := repo.SearchVector(ctx, vec, &f, s.candidateWidth(ModeVector, q, limit))
	return hits, wrap("vector search", err)
}

// hybridLeg asks both legs at once, with the one filter, and fuses their answers by reciprocal
// rank (FuseRRF). One leg failing leaves the other to answer and the reason says which: the
// vector leg's failure — the provider's or the store's, each named as itself — is the word search's
// answer, the word search's failure is the vectors'
// order with the lexical pass on it. Both failing is the error. No provider is the words
// alone: nothing new fails.
func (s *Service) hybridLeg(ctx context.Context, repo store.Store, text string, filter *store.Filter, q *Query, limit int, qv *queryVector) (searchState, error) {
	if s.embed == nil {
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
		if _, ok := errors.AsType[providerError](vecErr); ok {
			// The provider failed, not the store: the reason names the provider, as it always did.
			reason, class = "embedding provider failed: "+shortErr(vecErr), fallbackProviderFailed
		}
		st := searchState{mode: modeFTS, hits: wh, words: wh, fallback: reason, fallbackClass: class}
		s.withSimilar(ctx, repo, text, filter, &st)
		return st, nil
	case woErr != nil:
		// The words failed alone: the vectors' order answers as the vector mode's does, and
		// the reason says which leg did not.
		return searchState{mode: ModeVector, hits: vh, vectors: vh, fallback: "word search failed: " + shortErr(woErr), fallbackClass: fallbackWordFailed}, nil //nolint:nilerr // one leg failing leaves the other to answer
	}
	if len(vh) == 0 && len(wh) == 0 {
		// Both legs answered no row: the nearest words answer once, for the two.
		st := searchState{mode: ModeHybrid, vectors: vh, words: wh}
		s.withSimilar(ctx, repo, text, filter, &st)
		return st, nil
	}
	fused, scores := FuseRRF(vh, wh, keyOf)
	for i := range fused {
		fused[i].Score = float32(scores[i])
	}
	vecScore := make(map[hitKey]float32, len(vh))
	for i := range vh {
		vecScore[keyOf(&vh[i])] = vh[i].Score
	}
	return searchState{mode: ModeHybrid, hits: fused, vecScore: vecScore, vectors: vh, words: wh}, nil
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

// candidateWidth is how many chunks a search fetches: the pool the reranker and the lexical pass work
// on. Under a reranker that will order this leg's answer the pool is five candidates wide: the first
// twenty concepts of a vector order sit within its first hundred chunks (the benchmark corpus,
// 2026-12-04). Without one — none configured, or left out of this search — the pool is as wide as
// RerankCandidates and never under four times the limit: the answer is then the one of a server
// that has no reranker.
func (s *Service) candidateWidth(mode string, q *Query, limit int) int {
	if !s.rerankWanted(mode, q) {
		return max(limit*4, s.cfg.RerankCandidates)
	}
	return max(limit*4, 5*s.cfg.RerankCandidates)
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
