// Package searchshape is the shape of a search's answer: the document
// memory_search makes of the service's Result, and the projection of a row to
// the keys a caller named. Both doors read it — the MCP tool derives its
// output schema from Output, and the console's search page shows what Answer
// shapes — so one shaping is what an agent gets on either.
package searchshape

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The keys a hit, a slim row and a listing row share by name alone.
const (
	FieldPath    = "path"
	FieldStatus  = "status"
	FieldTitle   = "title"
	FieldType    = "type"
	FieldVersion = "version"
)

// FieldText is a hit's passage: the chunk the search matched.
const FieldText = "text"

// FieldBytes is the size of a concept's content in bytes — the file's, as memory_get answers it as content_bytes.
// A key that is asked for alone: no default answer carries it, a projection names it.
const FieldBytes = "bytes"

// FieldBundle is a hit's base: the bundle the concept is in.
const fieldBundle = "bundle"

// The four keys beside the passage: a line or two of the chunk about the match (snippet), the concept's links both
// ways (links), its tags (tags) and the time of its last change (updated).
const (
	FieldSnippet = "snippet"
	FieldLinks   = "links"
	FieldTags    = "tags"
	FieldUpdated = "updated"
)

// Hit is a search hit as the answer carries it: the service's hit, whole or
// projected to the keys the caller named (Projection). A derived output
// schema stays the full hit: a partial object validates because the schema of
// the catalog carries no `required`.
type Hit struct {
	service.Hit
	// Bytes is the content's size, taken from the service's hit by NewHit: written when the projection names
	// it alone — never by a default answer, whole or listing. It stands over the service's own, which no door
	// marshals with its hit.
	Bytes int `json:"bytes,omitempty"`
	keep  map[string]bool
	// Opened says the hit's document stands in the answer, under documents: an agent does not read
	// the path again. Set by the door that opened it, whatever the projection keeps.
	Opened bool `json:"opened,omitempty"`
}

// NewHit is the service's hit as the answer carries it — a copy, its score at two decimals, its size beside —,
// projected to the keys keep names; nil is the whole hit, and no whole hit carries the size.
func NewHit(h *service.Hit, keep map[string]bool) Hit {
	c := *h
	c.Score = TwoDecimals(c.Score)
	return Hit{Hit: c, Bytes: h.Bytes, keep: keep}
}

// TwoDecimals is a score as every answer writes it: rounded to two decimals — 0.82, 27.01 — a
// digit or two an agent reads and no more. The order of a listing is the array's, and a score's
// third decimal chose nothing: a listing's hits all carried the digits of a float (2026-12-30).
func TwoDecimals(score float32) float32 { return float32(math.Round(float64(score)*100) / 100) }

// Keeps says whether the hit's projection keeps a key: named by it, and kept
// when there is no projection at all.
func (h Hit) Keeps(key string) bool { //nolint:gocritic // a value receiver, as MarshalJSON: the answer holds hits by value
	return h.keep == nil || h.keep[key]
}

// MarshalJSON is the whole hit, or only the keys `fields` named — and opened last, when the hit's
// document stands in the answer: said whatever the projection keeps, as a document is not asked
// through fields. The size is written when the projection names it alone — never by a default
// answer, whole or listing.
func (h Hit) MarshalJSON() ([]byte, error) { //nolint:gocritic // a value receiver: json.Marshal must find it on a value, as the answer holds them
	if !Named(h.keep, FieldBytes) {
		h.Bytes = 0
	}
	opened := h.Opened
	h.Opened = false // the mark stands last, never where the type's field does
	raw, err := Project(hitJSON(h), HitKeys, h.keep)
	if err != nil || !opened {
		return raw, err
	}
	out := append([]byte(nil), raw[:len(raw)-1]...)
	if len(raw) > 2 { // an object with a key: a comma before the new one
		out = append(out, ',')
	}
	return append(out, `"opened":true}`...), nil
}

// hitJSON is a Hit as encoding/json reads its fields: the same type without the MarshalJSON above, which
// would answer again.
type hitJSON Hit

// Named says whether a projection names a key: nil names nothing of the keys that are asked for alone.
func Named(keep map[string]bool, key string) bool { return keep != nil && keep[key] }

// HitKeys are a hit's keys: the schema's enum and what a projection may name.
var HitKeys = []string{"bundle", FieldPath, FieldType, FieldTitle, "description", FieldStatus, "trust_tier", "stale", "heading", FieldText, "score", FieldVersion,
	FieldSnippet, FieldLinks, FieldTags, FieldUpdated, FieldBytes}

// ListingKeys are a hit's keys but the passage and the size: what `fields` names to have of
// a hit all that is not the chunk's text. The default answer carries fewer
// (DefaultKeys): fifteen keys at twenty hits weighed what the passage they
// left out did. The size stays out: it is asked for by name (Named), and a set that keeps every
// key would carry it.
var ListingKeys = slices.DeleteFunc(slices.Clone(HitKeys), func(key string) bool { return key == FieldText || key == FieldBytes })

// DefaultKeys are what a search asked for no `fields` answers of a hit —
// what an agent chooses by: where the concept is (path), what it is (title),
// where the match is (heading, snippet) and how well it matched (score). The
// rest of a hit is asked through `fields`: its description, its type, whether
// it is current, its links, its tags, the time of its last change and, among
// them, the passage.
var DefaultKeys = []string{FieldPath, FieldTitle, "heading", "score", FieldSnippet}

// Projection is the `fields` argument turned into a set: nil for every key.
func Projection(fields []string) map[string]bool {
	if len(fields) == 0 {
		return nil
	}
	keep := make(map[string]bool, len(fields))
	for _, key := range fields {
		keep[key] = true
	}
	return keep
}

// Project encodes v whole when keep is nil, else as the object of only its
// named keys — in the order of keys, which is the type's own.
func Project(v any, keys []string, keep map[string]bool) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("project: %w", err)
	}
	if keep == nil {
		return raw, nil
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, fmt.Errorf("project: %w", err)
	}
	var b strings.Builder
	b.WriteByte('{')
	first := true
	for _, key := range keys {
		value, there := all[key]
		if !there || !keep[key] {
			continue // a key the type left out (omitempty) is left out here too
		}
		if !first {
			b.WriteByte(',')
		}
		first = false
		b.WriteString(strconv.Quote(key))
		b.WriteByte(':')
		b.Write(value)
	}
	b.WriteByte('}')
	return []byte(b.String()), nil
}

// Output is the service's answer, declared field for field in its order,
// plus the budget's word: shortened chunk texts, and — when even their
// metadata was too much — the hits left out, counted.
type Output struct {
	Mode          string `json:"mode"`
	Hits          []Hit  `json:"hits"`
	LowConfidence bool   `json:"low_confidence"`
	Fallback      string `json:"fallback_reason,omitempty"`
	// Similar names the fallback that answered, "similar": the word search found no row and the
	// chunks nearest to the query answer in their place — at most three, each where the concept is,
	// and low_confidence true. Absent when a search answered.
	Similar  string `json:"fallback,omitempty"`
	Reranker string `json:"reranker,omitempty"`
	// Truncated says the answer was cut to fit the byte budget.
	Truncated bool `json:"truncated,omitempty"`
	// HitsDropped is how many of the lowest-ranked hits were left out; a
	// shortened text ends with a marker saying how many bytes were cut.
	HitsDropped int `json:"hits_dropped,omitempty"`
	// Filtered is how many candidates the stale filter took out before the answer was chosen:
	// a short answer after many is the candidate pool's end.
	Filtered int `json:"filtered,omitempty"`
	// QueryRunes is how many characters the query had when it was over the bound and was cut to
	// its first MaxQueryRunes before the search; absent when it was searched whole.
	QueryRunes int `json:"query_runes,omitempty" jsonschema:"how many characters the query had when it was over the server's bound and was searched as its first ones; absent when it was searched whole"`
	// Facets are the candidates counted by their type and by the first folder of their path, over the first two
	// hundred of the order after the filters: where the answer lives, read before a second call narrows to it.
	// Present when the search asked for them.
	Facets *service.Facets `json:"facets,omitempty" jsonschema:"the candidates counted by their type and by the first folder of their path, over the first two hundred of the order after the filters; present when facets was true"`
	// NearPrefixes is the hint of a path_prefix no path starts with: the folders of the bundle nearest to it,
	// at most three, each with the number of concepts under it — identifiers and counts alone. Absent when the
	// prefix was left out, when a path starts with it, and when the search named no bundle: its hits may span
	// bundles then, and no one trie is theirs. The prefix is the call's, so in an answer of several queries the
	// hint stands once, here, and in no group.
	NearPrefixes []store.NearPrefix `json:"near_prefixes,omitempty"`
	// Groups is the answer of several queries in one call, one a query, in their order. Then Hits is empty and each
	// group carries what one search's answer carries. Present when the call gave queries.
	Groups []Group `json:"groups,omitempty" jsonschema:"the answer of several queries, one a query, in their order; present when the call gave queries — then hits is empty and each group carries what one search's answer carries"`
}

// Group is one query's answer inside a call of several queries: what Output carries of one search, and the
// query it answers.
type Group struct {
	Query         string          `json:"query"`
	Mode          string          `json:"mode"`
	Hits          []Hit           `json:"hits"`
	LowConfidence bool            `json:"low_confidence"`
	Fallback      string          `json:"fallback_reason,omitempty"`
	Similar       string          `json:"fallback,omitempty"`
	Reranker      string          `json:"reranker,omitempty"`
	Truncated     bool            `json:"truncated,omitempty"`
	HitsDropped   int             `json:"hits_dropped,omitempty"`
	Filtered      int             `json:"filtered,omitempty"`
	QueryRunes    int             `json:"query_runes,omitempty"`
	Facets        *service.Facets `json:"facets,omitempty"`
}

// GroupOf is one search's answer as a group carries it: the query beside what the answer holds.
func GroupOf(query string, o *Output) Group {
	return Group{Query: query, Mode: o.Mode, Hits: o.Hits, LowConfidence: o.LowConfidence, Fallback: o.Fallback, Similar: o.Similar,
		Reranker: o.Reranker, Truncated: o.Truncated, HitsDropped: o.HitsDropped, Filtered: o.Filtered, QueryRunes: o.QueryRunes, Facets: o.Facets}
}

// Answer is a search's answer as memory_search shapes it, before any byte
// budget: the service's result as the tool's document — the listing by
// default, the keys fields names when they are given, and a title that is
// never empty. The listing is DefaultKeys, and the hit's bundle beside them
// where the search named none: its hits may span bases then, and an agent
// that cannot tell a hit's base cannot read the concept. bundle is the base
// the search named, empty when it named none. An answer of the nearest words
// alone — Similar set — is short: each hit is SimilarKeys, whatever fields
// asked for, with the bundle beside them where the search named none. The
// console's copy of what the agent gets is made by it too: one shaping, two
// doors.
func Answer(r *service.Result, fields []string, bundle string) Output {
	out := Output{Mode: r.Mode, Hits: make([]Hit, 0, len(r.Hits)), LowConfidence: r.LowConfidence, Fallback: r.Fallback, Similar: r.Similar, Reranker: r.Reranker, Filtered: r.Filtered, QueryRunes: r.QueryRunes, Facets: r.Facets}
	var keep map[string]bool
	switch {
	case r.Similar != "":
		keep = Projection(SimilarKeys)
		if bundle == "" {
			keep[fieldBundle] = true
		}
	case len(fields) > 0:
		keep = Projection(fields)
	default:
		keep = Projection(DefaultKeys)
		if bundle == "" {
			keep[fieldBundle] = true
		}
	}
	out.Hits = Hits(r.Hits, keep)
	return out
}

// SimilarKeys are what a hit of the nearest words carries: where the concept
// is — its path and its title. No word was found, so the answer is no listing:
// it says where to look, and low_confidence says to read before trusting.
var SimilarKeys = []string{FieldPath, FieldTitle}

// Hits is the service's hits as the answer carries them: each with a title
// that is never empty, projected to the keys keep names.
func Hits(hits []service.Hit, keep map[string]bool) []Hit {
	out := make([]Hit, 0, len(hits))
	for i := range hits {
		h := hits[i]
		h.Title = TitleOf(h.Title, h.Path)
		if h.Tags == nil {
			h.Tags = []string{} // an answer's tags are an array, empty when the concept has none
		}
		out = append(out, NewHit(&h, keep))
	}
	return out
}

// TitleOf is a concept's title as an answer carries it: the frontmatter's,
// else the last segment of the path — a title is never empty in an answer of
// memory_search, memory_get and memory_list. The store's title is untouched.
func TitleOf(title, path string) string {
	if strings.TrimSpace(title) != "" {
		return title
	}
	return path[strings.LastIndex(path, "/")+1:]
}
