package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// changesTool is memory_changes: the feed of what changed, for a client that
// caches and refetches exactly what moved.
var changesTool = &gomcp.Tool{
	Name: "memory_changes",
	Description: "List what changed since a cursor — concepts put, edited, deprecated, removed; tasks, skills, imports — oldest first: cursor, time, kind, actor, bundle, path, version. " +
		"Identifiers only, never content; nothing is pushed. Absent since: a baseline at the head.",
	Annotations: &readOnly,
	InputSchema: json.RawMessage(changesSchema),
}

// Annotations. A host may auto-approve a read; it asks before a write.
// capsa's world is closed: nothing here talks to the open web. The two write
// hints are meaningful only when readOnlyHint is false (the specification),
// so the reads carry none: the catalog pays for every byte.
var (
	readOnly = gomcp.ToolAnnotations{
		ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: new(false),
	}
	// additive is a write that loses nothing: every change is a new version.
	additive = gomcp.ToolAnnotations{
		DestructiveHint: new(false), OpenWorldHint: new(false),
	}
	// versionedAdditive is additive and a no-op when repeated unchanged.
	versionedAdditive = gomcp.ToolAnnotations{
		IdempotentHint: true, DestructiveHint: new(false), OpenWorldHint: new(false),
	}
	// edited is a section edit: a write that loses nothing (every change is a
	// version — the house definition of destructiveHint: false), and not
	// idempotent until the service refuses a repeated append and answers a
	// repeated replace as a no-op for every operation.
	edited = gomcp.ToolAnnotations{DestructiveHint: new(false), OpenWorldHint: new(false)}
	// destructive retires something; repeating it changes nothing more.
	destructive = gomcp.ToolAnnotations{
		IdempotentHint: true, DestructiveHint: new(true), OpenWorldHint: new(false),
	}
)

var (
	searchTool = &gomcp.Tool{
		Name: "memory_search",
		Description: "Find concepts by meaning, in any language the embedding model covers; returns matching chunks with their path — memory_get reads the whole file. " +
			"fields keeps only the named keys of each hit. Does not search the episode log (memory_remember). low_confidence=true: read the chunks before trusting them.",
		Annotations: &readOnly,
		InputSchema: json.RawMessage(searchSchema),
	}
	getTool = &gomcp.Tool{
		Name:        "memory_get",
		Description: "Read one concept: its file, status, trust tier, version and linked concepts. Over the byte budget, content is trimmed — call again with offset=next_offset.",
		Annotations: &readOnly,
		InputSchema: json.RawMessage(getSchema),
	}
	listTool = &gomcp.Tool{
		Name: "memory_list",
		Description: "List a bundle's concepts under a path prefix: path, type, title, description, status, version; fields keeps only the named keys. " +
			"Over 50 rows without limit or fields: path, type, title, status, version (slim: true). " +
			"Deprecated only with include_deprecated; tasks have task_list. Follow next_cursor.",
		Annotations: &readOnly,
		InputSchema: json.RawMessage(listSchema),
	}
	rememberTool = &gomcp.Tool{
		Name:        "memory_remember",
		Description: "Append a raw note to the bundle's episode log — a session event, a preference. Append-only, and memory_search does not search it: knowledge to find later goes through memory_store.",
		Annotations: &additive,
		InputSchema: json.RawMessage(rememberSchema),
	}
	putTool = &gomcp.Tool{
		Name: "memory_store",
		Description: "Store a concept as an OKF file: YAML frontmatter with at least a type, then markdown. A new path creates it, changed content is a new version. " +
			"For knowledge that must be found later; does not edit one section (memory_edit). A type: Skill needs the skills scope.",
		Annotations: &versionedAdditive,
		InputSchema: json.RawMessage(putSchema),
	}
	deprecateTool = &gomcp.Tool{
		Name:        "memory_deprecate",
		Description: "Retire a concept: status deprecated, with superseded_by when a replacement exists. Nothing is deleted; it leaves search results.",
		Annotations: &destructive,
		InputSchema: json.RawMessage(deprecateSchema),
	}
	whoamiTool = &gomcp.Tool{
		Name:        "memory_whoami",
		Description: "Show this token: name, scopes, the bundles it may touch, the server's version and catalog_hash. Reads no concept.",
		Annotations: &readOnly,
		InputSchema: json.RawMessage(whoamiSchema),
	}

	// editTool is memory_edit: the section-level write, next to memory_store.
	editTool = &gomcp.Tool{
		Name: "memory_edit",
		Description: "Replace, append, delete or rename one section of a concept's body — addressed by its heading — as a new version; the frontmatter stays (derived_from adds x-capsa-derived-from). " +
			"Does not edit a task (task_update) or the frontmatter (memory_store). expected_version, when given, must be the current version.",
		Annotations: &edited,
		InputSchema: json.RawMessage(editSchema),
	}
)

// ---------------------------------------------------------------------------
// Inputs and outputs
// ---------------------------------------------------------------------------

type searchInput struct {
	Query             string   `json:"query"`
	Bundle            string   `json:"bundle"`
	Type              string   `json:"type"`
	Tags              []string `json:"tags"`
	Limit             int      `json:"limit"`
	IncludeDeprecated bool     `json:"include_deprecated"`
	// Fields projects each hit to the named keys; empty is every key.
	Fields []string `json:"fields"`
}

// hitView is a search hit as the answer carries it: the service's hit, whole
// by default — byte for byte what it was before `fields` — or projected to
// the keys the caller named (project). The projection is a view over the
// same values: the derived output schema stays the full hit, and a partial
// object validates because the schema of the catalog carries no `required`.
type hitView struct {
	service.Hit
	keep map[string]bool
}

// MarshalJSON is the whole hit, or only the keys `fields` named.
func (h hitView) MarshalJSON() ([]byte, error) { //nolint:gocritic // a value receiver: json.Marshal must find it on a value, as the answer holds them
	return project(h.Hit, hitKeys, h.keep)
}

// hitKeys are a hit's keys: the schema's enum and what a projection may name.
var hitKeys = []string{"bundle", "path", "type", "title", "description", "status", "trust_tier", "stale", "heading", "text", "score", "version"}

// projection is the `fields` argument turned into a set: nil for every key.
func projection(fields []string) map[string]bool {
	if len(fields) == 0 {
		return nil
	}
	keep := make(map[string]bool, len(fields))
	for _, key := range fields {
		keep[key] = true
	}
	return keep
}

// project encodes v whole when keep is nil, else as the object of only its
// named keys — in the order of keys, which is the type's own.
func project(v any, keys []string, keep map[string]bool) ([]byte, error) {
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

// searchOutput is the service's answer, declared field for field in its
// order (so the default answer is byte for byte what it was), plus the
// budget's word: shortened chunk texts, and — when even their metadata was
// too much — the hits left out, counted. The full text is a memory_get away.
type searchOutput struct {
	Mode          string    `json:"mode"`
	Hits          []hitView `json:"hits"`
	LowConfidence bool      `json:"low_confidence"`
	Fallback      string    `json:"fallback_reason,omitempty"`
	Reranker      string    `json:"reranker,omitempty"`
	// Truncated says the answer was cut to fit the byte budget.
	Truncated bool `json:"truncated,omitempty"`
	// HitsDropped is how many of the lowest-ranked hits were left out; a
	// shortened text ends with a marker saying how many bytes were cut.
	HitsDropped int `json:"hits_dropped,omitempty"`
}

type getInput struct {
	Bundle string `json:"bundle"`
	Path   string `json:"path"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
}

// conceptOutput is a concept as the service returns it — its fields, named
// as the contract names them — with the content window of the byte budget.
// The fields are declared here rather than embedded from the service's view
// because the neighbours are a view of this package: the store's type carries
// database tags only, and placed as it is into an answer it serialized with
// Go field names (Path, Kind, Out) — a byte-level contract bug.
type conceptOutput struct {
	Bundle       string         `json:"bundle"`
	Path         string         `json:"path"`
	Type         string         `json:"type"`
	Title        string         `json:"title"`
	Description  string         `json:"description"`
	Tags         []string       `json:"tags,omitempty"`
	Status       string         `json:"status"`
	TrustTier    string         `json:"trust_tier"`
	Stale        bool           `json:"stale"`
	StaleAfter   *time.Time     `json:"stale_after,omitempty"`
	SupersededBy string         `json:"superseded_by,omitempty"`
	Version      int            `json:"version"`
	Content      string         `json:"content"`
	Neighbors    []neighborView `json:"neighbors,omitempty"`
	// Truncated says the content continues after this window, or that the
	// linked concepts were cut (neighbors_total says how many there are).
	Truncated bool `json:"truncated"`
	// NextOffset is where the rest of the content starts: memory_get with
	// this offset.
	NextOffset int `json:"next_offset,omitempty"`
	// ContentBytes is the whole file's length.
	ContentBytes int `json:"content_bytes,omitempty"`
	// NeighborsTotal is how many concepts are linked, when the list was cut.
	NeighborsTotal int `json:"neighbors_total,omitempty"`
}

// neighborView is a concept one link away: its path, the link's kind, and
// whether the link leaves this concept (out true) or enters it.
type neighborView struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
	Out  bool   `json:"out"`
}

// newView is viewOf's value behind a pointer, for window.
func newView(v *service.ConceptView) *conceptOutput {
	out := viewOf(v)
	return &out
}

// viewOf is the concept as an answer carries it, content included.
func viewOf(v *service.ConceptView) conceptOutput {
	neighbors := make([]neighborView, 0, len(v.Neighbors))
	for _, n := range v.Neighbors {
		neighbors = append(neighbors, neighborView{Path: n.Path, Kind: n.Kind, Out: n.Out})
	}
	if v.Neighbors == nil {
		neighbors = nil
	}
	return conceptOutput{Bundle: v.Bundle, Path: v.Path, Type: v.Type, Title: v.Title, Description: v.Description, Tags: v.Tags,
		Status: v.Status, TrustTier: v.TrustTier, Stale: v.Stale, StaleAfter: v.StaleAfter, SupersededBy: v.SupersededBy,
		Version: v.Version, Content: v.Content, Neighbors: neighbors}
}

type listInput struct {
	Bundle            string `json:"bundle"`
	Prefix            string `json:"prefix"`
	IncludeDeprecated bool   `json:"include_deprecated"`
	Limit             int    `json:"limit"`
	Cursor            string `json:"cursor"`
	// Fields projects each row to the named keys; empty is every key, or
	// the slim five on a long default page (slimAbove).
	Fields []string `json:"fields"`
}

type listOutput struct {
	Concepts   []rowView `json:"concepts"`
	NextCursor string    `json:"next_cursor,omitempty"`
	// Slim says each row carries path, type, title, status and version
	// alone: the default page's projection when it holds more than
	// slimAbove rows. The rest of a row — description, updated_at,
	// bundle_id — is `fields` away, the whole row `limit` away.
	Slim bool `json:"slim,omitempty"`
}

// The default page's projection. A whole row was the dearest default answer
// of the catalog — 19.3 KB for 100 rows on 120 short notes, `bundle_id` one
// value on every row — and the agents it was measured with read the first
// page whole and then narrowed. So the page keeps its 100 rows and, called
// with neither limit nor fields, a page of more than slimAbove rows carries
// slimKeys a row and says so: slim. A short page, and every page asked for
// by limit or fields, is what it was (journal 034).
const slimAbove = 50

// slimKeys are a slim row's keys.
var slimKeys = []string{"path", "type", "title", "status", "version"}

// rowView is a concept of a listing, whole or projected to the keys
// `fields` named — the same view as a search hit.
type rowView struct {
	store.ConceptSummary
	keep map[string]bool
}

// MarshalJSON is the whole row, or only the keys `fields` named.
func (r rowView) MarshalJSON() ([]byte, error) { //nolint:gocritic // a value receiver: json.Marshal must find it on a value, as the answer holds them
	return project(r.ConceptSummary, rowKeys, r.keep)
}

// rowKeys are a listing row's keys.
var rowKeys = []string{"bundle_id", "path", "type", "title", "description", "status", "version", "updated_at"}

type rememberInput struct {
	Bundle string `json:"bundle"`
	Text   string `json:"text"`
}

type rememberOutput struct {
	EpisodeID int64 `json:"episode_id"`
}

type putInput struct {
	Bundle  string `json:"bundle"`
	Path    string `json:"path"`
	Content string `json:"content"`
	// DerivedFrom cites the episodes the write consolidates; empty: none.
	DerivedFrom []int64 `json:"derived_from"`
	// ExpectedVersion is nil when absent (no check), 0 for create-only, n for
	// the stored version the write expects.
	ExpectedVersion *int `json:"expected_version"`
}

type putOutput struct {
	Bundle    string `json:"bundle"`
	Path      string `json:"path"`
	Version   int    `json:"version"`
	Created   bool   `json:"created"`
	Status    string `json:"status"`
	TrustTier string `json:"trust_tier"`
	// Changed is false when the write stored nothing — the same content put
	// again, a retried write whose answer was lost: a success, not a
	// conflict.
	Changed bool `json:"changed"`
	// Lint counts what the linter found in what was stored — errors and
	// warnings, as an import counts them — and is absent when it found
	// neither: a clean write answers as it always did. A warning costs
	// the write nothing; okf_lint shows the findings.
	Lint *service.LintCounts `json:"lint,omitempty"`
	// Candidates are at most storeCandidates concepts of the same bundle
	// whose words meet the stored title's — neighbours to link, never
	// duplicates: the server judges nothing and writes no link, the agent
	// does (memory_edit, or the body). Absent when the title has no word or
	// the search found none (linkCandidates).
	Candidates []linkCandidate `json:"candidates,omitempty"`
}

// linkCandidate is a concept a write may be linked to: its path and title.
type linkCandidate struct {
	Path  string `json:"path"`
	Title string `json:"title"`
}

// storeCandidates is how many concepts a write's answer proposes to link.
const storeCandidates = 3

// candidateTitleBytes is how much of a candidate's title the answer carries;
// a path is whole, it is the handle the agent writes.
const candidateTitleBytes = 120

// editInput mirrors the service's Edit field by field, in snake_case.
type editInput struct {
	Bundle  string `json:"bundle"`
	Path    string `json:"path"`
	Section string `json:"section"`
	Content string `json:"content"`
	Append  bool   `json:"append"`
	Delete  bool   `json:"delete"`
	Rename  string `json:"rename"`
	// ExpectedVersion is nil when absent; the schema's minimum is 1.
	ExpectedVersion *int `json:"expected_version"`
	// DerivedFrom cites the episodes the edit consolidates; empty: none.
	DerivedFrom []int64 `json:"derived_from"`
}

// editOutput is what an edit answers: where it landed, the version after
// it, and whether anything changed — an edit that re-applies the text
// already there writes nothing and says so.
type editOutput struct {
	Bundle  string `json:"bundle"`
	Path    string `json:"path"`
	Version int    `json:"version"`
	Changed bool   `json:"changed"`
	// Op is what was done: replace, append, delete or rename.
	Op string `json:"op"`
	// Lint is as on memory_store: what the linter found in the file as the
	// edit left it, absent when nothing.
	Lint *service.LintCounts `json:"lint,omitempty"`
}

type deprecateInput struct {
	Bundle       string `json:"bundle"`
	Path         string `json:"path"`
	SupersededBy string `json:"superseded_by"`
	// ExpectedVersion is nil when absent; the schema's minimum is 1.
	ExpectedVersion *int `json:"expected_version"`
}

type deprecateOutput struct {
	Bundle       string `json:"bundle"`
	Path         string `json:"path"`
	Status       string `json:"status"`
	SupersededBy string `json:"superseded_by"`
	Version      int    `json:"version"`
	// Changed is false when the concept was deprecated already.
	Changed bool `json:"changed"`
}

type whoamiInput struct{}

type whoamiOutput struct {
	Name       string   `json:"name"`
	Scopes     []string `json:"scopes"`
	Bundles    []string `json:"bundles"`
	AllBundles bool     `json:"all_bundles"`
	// Version is the server's: a client tells an upgrade from it.
	Version string `json:"version"`
	// CatalogHash covers what decides the catalog this token is shown — the
	// server's version, its instructions, its tool groups and the token's
	// own — for telling a changed catalog (CAPSA_TOOLS edited, an upgrade)
	// from the one a client cached, without fetching tools/list again.
	CatalogHash string `json:"catalog_hash"`
}

// changesInput is the feed's arguments: since nil is a baseline at the head,
// 0 the beginning, n the cursor a page answered (an int64: the audit id).
type changesInput struct {
	Since  *int64 `json:"since"`
	Limit  int    `json:"limit"`
	Bundle string `json:"bundle"`
}

// changesOutput is a page of the feed, oldest first. A row is the store's
// Change — cursor, at, kind, actor, bundle, path, version — defined once.
// next_cursor is where the next page starts; has_more says whether one
// follows. A page ends at the head of the log when nothing more follows, so
// a client that polls moves past the rows the feed does not show.
type changesOutput struct {
	Changes    []service.Change `json:"changes"`
	NextCursor int64            `json:"next_cursor"`
	HasMore    bool             `json:"has_more"`
}

// ---------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------

func (s *Server) search(ctx context.Context, _ *gomcp.CallToolRequest, in searchInput) (*gomcp.CallToolResult, searchOutput, error) { //nolint:gocritic // the SDK's handler takes the input by value
	var out searchOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	r, err := s.svc.Search(ctx, tok, &service.Query{
		Text: in.Query, Bundle: in.Bundle, Type: in.Type, Tags: in.Tags,
		IncludeNotCurrent: in.IncludeDeprecated, Limit: in.Limit,
	})
	if err != nil {
		return fail("memory_search", err), out, nil
	}
	out = searchOutput{Mode: r.Mode, Hits: make([]hitView, 0, len(r.Hits)), LowConfidence: r.LowConfidence, Fallback: r.Fallback, Reranker: r.Reranker}
	keep := projection(in.Fields)
	for i := range r.Hits {
		out.Hits = append(out.Hits, hitView{Hit: r.Hits[i], keep: keep})
	}
	// The projection shrinks each hit before the budget is applied: more
	// hits fit, and a hit cut by the budget keeps the keys it was asked for.
	s.fitSearch(&out)
	return nil, out, nil
}

// fitSearch brings a search answer within the byte budget in two steps:
// first every chunk text is shortened, all to the same number of bytes, so
// every hit stays with its path and score — the ranking is what a search
// sells, and the whole file is a memory_get away; then, when even the hits'
// metadata does not fit, hits go from the end and hits_dropped says how many.
// A shortened text ends with a marker saying how many bytes were left out, so
// a cut is never read for the end of a chunk.
func (s *Server) fitSearch(out *searchOutput) {
	if s.fits(out) {
		return
	}
	out.Truncated = true
	longest := 0
	for i := range out.Hits {
		longest = max(longest, len(out.Hits[i].Text))
	}
	shortened := func(n int) *searchOutput {
		c := *out
		c.Hits = append([]hitView(nil), out.Hits...)
		for i := range c.Hits {
			if left := len(c.Hits[i].Text) - n; left > 0 {
				c.Hits[i].Text = cutMarker(left)
			}
		}
		return &c
	}
	// The longest cap that fits: the answer only grows with it.
	lo, hi := 0, longest
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if s.fits(shortened(mid)) {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	*out = *shortened(lo)
	if s.fits(out) {
		return
	}
	kept := fitRows(s, out.Hits, func(rows []hitView) any {
		c := *out
		c.Hits = rows
		return &c
	})
	out.HitsDropped = len(out.Hits) - len(kept)
	out.Hits = kept
}

// cutMarker ends a shortened text, saying how many bytes were left out.
func cutMarker(left int) string { return fmt.Sprintf(" …(+%d bytes)", left) }

func (s *Server) get(ctx context.Context, _ *gomcp.CallToolRequest, in getInput) (*gomcp.CallToolResult, conceptOutput, error) {
	var out conceptOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	v, err := s.svc.GetConcept(ctx, tok, in.Bundle, in.Path)
	if err != nil {
		return orFail(notFound("memory_get", in.Bundle, in.Path, "memory_search or memory_list shows the paths of "+in.Bundle, err), "memory_get", err), out, nil
	}
	if in.Offset > len(v.Content) {
		return invalid("memory_get", "offset %d is past the end of the file (%d bytes)", in.Offset, len(v.Content)), out, nil
	}
	out = s.concept(v, in.Offset, in.Limit)
	return nil, out, nil
}

// concept prepares a concept view for an answer: its content as a window of
// the byte budget, and — when even an empty window leaves the answer too
// large — fewer neighbours.
func (s *Server) concept(v *service.ConceptView, offset, limit int) conceptOutput {
	out := s.window(newView(v), v.Content, offset, limit)
	if !s.fits(&out) && len(out.Neighbors) > 0 {
		out.NeighborsTotal = len(out.Neighbors)
		out.Neighbors = fitRows(s, out.Neighbors, func(rows []neighborView) any {
			c := out
			c.Neighbors = rows
			return &c
		})
		out.Truncated = true
	}
	return out
}

// window fills a concept answer's content with a window of text: from
// offset, at most limit bytes, within what the byte budget leaves once the
// answer's own fields are counted. A window that stops short says so. base
// is the answer with every other field set and its content ignored.
func (s *Server) window(base *conceptOutput, content string, offset, limit int) conceptOutput {
	// The overhead is the answer with no content and the widest window
	// fields: the budget leaves the window what is left.
	probe := *base
	probe.Truncated, probe.NextOffset, probe.ContentBytes = true, 1<<30, 1<<31
	probe.Content = ""
	w := s.cut(content, offset, limit, s.opts.MaxResultBytes-jsonBytes(probe))
	out := *base
	out.Content, out.Truncated, out.NextOffset, out.ContentBytes = w.part, w.more, 0, 0
	if w.more {
		out.NextOffset, out.ContentBytes = w.next, w.size
	}
	return out
}

func (s *Server) list(ctx context.Context, _ *gomcp.CallToolRequest, in listInput) (*gomcp.CallToolResult, listOutput, error) { //nolint:gocritic // the SDK's handler takes the input by value
	var out listOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	after := ""
	if in.Cursor != "" {
		c, err := decodeCursor(in.Cursor)
		same := err == nil && c.Bundle == in.Bundle && c.Prefix == in.Prefix && c.Status == "" && c.All == in.IncludeDeprecated
		if !same {
			return invalid("memory_list", "the cursor belongs to another listing (another bundle, prefix or include_deprecated); start again without it"), out, nil
		}
		after = c.After
	}
	limit := in.Limit
	if limit <= 0 {
		limit = defaultListPage
	}
	page, err := s.svc.ListConceptsPage(ctx, tok, in.Bundle, in.Prefix, after, limit, in.IncludeDeprecated)
	if err != nil {
		return fail("memory_list", err), out, nil
	}
	keep := projection(in.Fields)
	// Neither limit nor fields, and a long page: slim. Decided on the
	// service's page, so the answer says it even when the budget cuts rows.
	slim := in.Limit <= 0 && len(in.Fields) == 0 && len(page.Concepts) > slimAbove
	if slim {
		keep = projection(slimKeys)
	}
	rows := make([]rowView, 0, len(page.Concepts))
	for i := range page.Concepts {
		rows = append(rows, rowView{ConceptSummary: page.Concepts[i], keep: keep})
	}
	// The service pages by the limit; the byte budget may cut the page
	// shorter, and the cursor follows the last row kept.
	pageOf := func(rows []rowView) *listOutput {
		o := listOutput{Concepts: rows, Slim: slim}
		if len(rows) > 0 {
			o.NextCursor = encodeCursor(&cursor{Bundle: in.Bundle, Prefix: in.Prefix, All: in.IncludeDeprecated, After: rows[len(rows)-1].Path})
		}
		return &o
	}
	kept := fitRows(s, rows, func(rows []rowView) any { return pageOf(rows) })
	out = *pageOf(kept)
	if len(kept) == len(rows) && page.NextCursor == "" {
		out.NextCursor = ""
	}
	return nil, out, nil
}

const defaultListPage = 100

func (s *Server) remember(ctx context.Context, _ *gomcp.CallToolRequest, in rememberInput) (*gomcp.CallToolResult, rememberOutput, error) {
	var out rememberOutput
	tok, res := s.require(ctx, store.ScopeWrite)
	if res != nil {
		return res, out, nil
	}
	id, err := s.svc.Remember(ctx, tok, in.Bundle, in.Text)
	if err != nil {
		return fail("memory_remember", err), out, nil
	}
	out.EpisodeID = id
	return nil, out, nil
}

// writeOptions is a write's expected_version in the service's terms: absent
// is no check, 0 creates only, n must be the stored version.
func writeOptions(expected *int) ([]service.WriteOption, error) {
	switch {
	case expected == nil:
		return nil, nil
	case *expected < 0:
		return nil, fmt.Errorf("%w: %d; 0 creates only, a stored version is 1 or more", service.ErrInvalidVersion, *expected)
	case *expected == 0:
		return []service.WriteOption{service.MustNotExist()}, nil
	}
	return []service.WriteOption{service.ExpectVersion(*expected)}, nil
}

func (s *Server) put(ctx context.Context, _ *gomcp.CallToolRequest, in putInput) (*gomcp.CallToolResult, putOutput, error) { //nolint:gocritic // the SDK's handler takes the input by value
	var out putOutput
	tok, res := s.require(ctx, store.ScopeWrite)
	if res != nil {
		return res, out, nil
	}
	opts, err := writeOptions(in.ExpectedVersion)
	if err != nil {
		return invalid("memory_store", "%v", err), out, nil
	}
	opts = append(opts, derivedFrom(in.DerivedFrom)...)
	v, created, err := s.svc.PutConcept(ctx, tok, in.Bundle, in.Path, in.Content, opts...)
	if err != nil {
		return fail("memory_store", s.conflict(in.Path, err)), out, nil
	}
	out = putOutput{Bundle: v.Bundle, Path: v.Path, Version: v.Version, Created: created, Status: v.Status, TrustTier: v.TrustTier, Changed: v.Changed}
	out.Lint = s.lintCounts(v)
	out.Candidates = s.linkCandidates(ctx, tok, v)
	// Over the byte budget, the candidates go first, from the end.
	for !s.fits(&out) && len(out.Candidates) > 0 {
		out.Candidates = out.Candidates[:len(out.Candidates)-1]
	}
	return nil, out, nil
}

// linkCandidates are the concepts a stored concept may be linked to: at most
// storeCandidates of its bundle, found by the words of its title (linkTitle:
// the frontmatter's, else its first heading) on the
// word leg of the service's Search — the exported door, never the store —
// under the token's bundle restriction as every search, and in the query
// log as every search: a write that answers with candidates costs one word
// search. The server judges nothing and writes no link, and the concept
// just written is never its own candidate. A search that fails, or finds
// nothing, costs the candidates and nothing else: the write is stored and
// its answer says what it always said.
func (s *Server) linkCandidates(ctx context.Context, tok *store.Token, v *service.ConceptView) []linkCandidate {
	title := linkTitle(v)
	if title == "" {
		return nil
	}
	res, err := s.svc.Search(ctx, tok, &service.Query{Text: title, Bundle: v.Bundle, Mode: service.ModeWord, Limit: 2 * storeCandidates})
	if err != nil {
		return nil
	}
	var out []linkCandidate
	seen := make(map[string]bool, storeCandidates)
	for i := range res.Hits {
		h := &res.Hits[i]
		if h.Path == v.Path || h.Bundle != v.Bundle || seen[h.Path] {
			continue
		}
		seen[h.Path] = true
		out = append(out, linkCandidate{Path: h.Path, Title: clipRunes(h.Title, candidateTitleBytes)})
		if len(out) == storeCandidates {
			break
		}
	}
	return out
}

// linkTitle is the text whose words look for a write's candidates: the
// frontmatter's title, else the first heading of the body. A concept titled
// by its heading alone — no title in the frontmatter, which is how the
// agents of the stand wrote every store — is searched by that: the service
// names an untitled concept by its file, whose words say nothing about it.
// One with neither has no candidates and costs no search.
func linkTitle(v *service.ConceptView) string {
	if t := strings.TrimSpace(v.Title); t != "" && t != path.Base(v.Path) {
		return t
	}
	o := okf.SplitSections(conceptBody(v.Content))
	for i := range o.Len() {
		if sec := o.At(i); sec.Level > 0 {
			return strings.TrimSpace(sec.Title)
		}
	}
	return ""
}

// conceptBody is a concept's content without its frontmatter: a `#` inside
// the frontmatter is a YAML comment, not a heading. A frontmatter that does
// not end leaves no body.
func conceptBody(content string) string {
	lines := strings.Split(content, "\n")
	if strings.TrimRight(lines[0], "\r") != "---" {
		return content
	}
	for i := 1; i < len(lines); i++ {
		if d := strings.TrimRight(lines[i], "\r"); d == "---" || d == "..." {
			return strings.Join(lines[i+1:], "\n")
		}
	}
	return ""
}

// clipRunes is s cut to at most limit bytes, ending at a character's edge.
func clipRunes(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	end := limit
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}

func (s *Server) deprecate(ctx context.Context, _ *gomcp.CallToolRequest, in deprecateInput) (*gomcp.CallToolResult, deprecateOutput, error) {
	var out deprecateOutput
	tok, res := s.require(ctx, store.ScopeWrite)
	if res != nil {
		return res, out, nil
	}
	opts, err := writeOptions(in.ExpectedVersion)
	if err != nil {
		return invalid("memory_deprecate", "%v", err), out, nil
	}
	v, err := s.svc.DeprecateConcept(ctx, tok, in.Bundle, in.Path, in.SupersededBy, opts...)
	if err != nil {
		return orFail(notFound("memory_deprecate", in.Bundle, in.Path, "memory_search or memory_list shows the paths of "+in.Bundle, err), "memory_deprecate", s.conflict(in.Path, err)), out, nil
	}
	out = deprecateOutput{Bundle: v.Bundle, Path: v.Path, Status: v.Status, SupersededBy: v.SupersededBy, Version: v.Version, Changed: v.Changed}
	return nil, out, nil
}

// edit replaces, appends, deletes or renames one section. The combinations
// the schema cannot refuse are refused here, before anything is read: a
// replace with no text, an append with none, a delete or a rename that
// carries text, two operations at once.
func (s *Server) edit(ctx context.Context, _ *gomcp.CallToolRequest, in editInput) (*gomcp.CallToolResult, editOutput, error) { //nolint:gocritic // the SDK's handler takes the input by value
	var out editOutput
	tok, res := s.require(ctx, store.ScopeWrite)
	if res != nil {
		return res, out, nil
	}
	renames := strings.TrimSpace(in.Rename) != ""
	text := strings.TrimSpace(in.Content) != ""
	switch {
	case in.Delete && renames:
		return invalid("memory_edit", "a section is deleted or renamed, not both"), out, nil
	case in.Append && (in.Delete || renames):
		return invalid("memory_edit", "append takes a heading and text, nothing else"), out, nil
	case (in.Delete || renames) && text:
		return invalid("memory_edit", "a delete or a rename takes no content"), out, nil
	case in.Append && !text:
		return invalid("memory_edit", "an append needs the new section's text in content"), out, nil
	case !in.Append && !in.Delete && !renames && !text:
		return invalid("memory_edit", "a replace needs the section's new text in content"), out, nil
	}
	opts, err := writeOptions(in.ExpectedVersion)
	if err != nil {
		return invalid("memory_edit", "%v", err), out, nil
	}
	opts = append(opts, derivedFrom(in.DerivedFrom)...)
	v, _, err := s.svc.EditConcept(ctx, tok, in.Bundle, in.Path, &service.Edit{
		Section: in.Section, Content: in.Content, Append: in.Append, Delete: in.Delete, Rename: in.Rename,
	}, opts...)
	switch {
	case errors.Is(err, service.ErrTaskBody):
		return invalid("memory_edit", "%s is a task: its body is written by the task tools (task_update; task_create), not memory_edit", in.Path), out, nil
	case errors.Is(err, store.ErrNotFound):
		return notFound("memory_edit", in.Bundle, in.Path, "memory_search or memory_list shows the paths of "+in.Bundle, err), out, nil
	case err != nil:
		return fail("memory_edit", s.conflict(in.Path, err)), out, nil
	}
	out = editOutput{Bundle: v.Bundle, Path: v.Path, Version: v.Version, Changed: v.Changed}
	out.Lint = s.lintCounts(v)
	switch {
	case in.Append:
		out.Op = "append"
	case in.Delete:
		out.Op = "delete"
	case renames:
		out.Op = "rename"
	default:
		out.Op = "replace"
	}
	return nil, out, nil
}

// changes is the feed: a page after a cursor, or a baseline at the head.
// The page is cut to the byte budget like any list; the cursor follows the
// last row kept. A budget that cannot hold one row is refused, not answered
// with an empty page a client would read as "nothing changed".
func (s *Server) changes(ctx context.Context, _ *gomcp.CallToolRequest, in changesInput) (*gomcp.CallToolResult, changesOutput, error) {
	var out changesOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	page, err := s.svc.Changes(ctx, tok, in.Since, in.Bundle, in.Limit)
	if err != nil {
		return fail("memory_changes", err), out, nil
	}
	rows := page.Changes
	if rows == nil {
		rows = []service.Change{}
	}
	// The page as answered: the service's cursor and has_more for the rows shown.
	pageOf := func(rows []service.Change) *changesOutput {
		return &changesOutput{Changes: rows, NextCursor: page.Next, HasMore: page.HasMore}
	}
	kept := fitRows(s, rows, func(rows []service.Change) any { return pageOf(rows) })
	switch {
	case len(kept) == len(rows):
		out = *pageOf(kept)
	case len(kept) == 0:
		return fail("memory_changes", fmt.Errorf("the byte budget (%d bytes) cannot hold one change's row; raise CAPSA_MCP_MAX_RESULT_BYTES", s.opts.MaxResultBytes)), out, nil
	default:
		// Cut by the budget: the next page starts right after the last row
		// kept, not where the whole page ended, and more follows.
		out = *pageOf(kept)
		out.NextCursor, out.HasMore = kept[len(kept)-1].Cursor, true
	}
	return nil, out, nil
}

func (s *Server) whoami(ctx context.Context, _ *gomcp.CallToolRequest, _ whoamiInput) (*gomcp.CallToolResult, whoamiOutput, error) {
	var out whoamiOutput
	tok := s.token(ctx)
	if tok == nil {
		return fail("memory_whoami", errNoToken), out, nil
	}
	out.Name, out.Scopes, out.AllBundles = tok.Name, tok.Scopes, tok.BundleIDs == nil
	out.Bundles, out.Version = []string{}, s.opts.Version
	out.CatalogHash = s.catalogHash(tok)
	// A restricted token is shown slugs, which are what the tools take; the
	// stored restriction is a list of ids.
	bundles, err := s.svc.ListBundles(ctx)
	if err != nil {
		return fail("memory_whoami", err), out, nil
	}
	for _, b := range bundles {
		if tok.AllowsBundle(b.ID) {
			out.Bundles = append(out.Bundles, b.Slug)
		}
	}
	return nil, out, nil
}

// catalogHash is what decides the catalog a token is shown: the server's
// version, its instructions, its tool groups and the token's own — the groups
// its catalog is met with. A token's scopes and groups do not change, so for
// one token the hash moves only between server starts.
func (s *Server) catalogHash(tok *store.Token) string {
	met := strings.Join(s.groups.met(toolGroupsOf(tok)), ",")
	sum := sha256.Sum256([]byte(s.opts.Version + "\x00" + s.opts.Instructions + "\x00" + strings.Join(s.groups, ",") + "\x00" + met))
	return hex.EncodeToString(sum[:8])
}

// conflict words a version conflict for the tool's answer: the stored and
// the expected version from the service's error, and what to do next. A
// create-only refusal (expected 0) says the concept exists.
func (s *Server) conflict(path string, err error) error {
	stored, expected, ok := service.StoredVersion(err)
	if !ok {
		return err
	}
	switch {
	case expected == 0:
		return fmt.Errorf("%s exists, at version %d; memory_get it, then put with expected_version %d — or another path", path, stored, stored)
	case stored == 0:
		return fmt.Errorf("%s does not exist; expected version %d — put without expected_version, or 0, to create it", path, expected)
	}
	return fmt.Errorf("%s is at version %d, not %d; memory_get it, then write with expected_version %d", path, stored, expected, stored)
}

// ---------------------------------------------------------------------------
// Errors and the scope check
// ---------------------------------------------------------------------------

// errNoToken is the answer when no token reached the handler: the gate let a
// request through without one, which is a wiring mistake, never a user error.
var errNoToken = errors.New("no token in context")

// require returns the token when it carries the scope, else the error result
// the caller answers as is: a service call is never made without the scope.
func (s *Server) require(ctx context.Context, scope string) (*store.Token, *gomcp.CallToolResult) {
	tok := s.token(ctx)
	if tok == nil {
		return nil, fail("", errNoToken)
	}
	if !tok.HasScope(scope) {
		return nil, fail("", fmt.Errorf("this token (%s) has no %q scope", tok.Name, scope))
	}
	return tok, nil
}

// fail is the isError answer for a service error: its text names the tool and
// the cause, and nothing else — no transport failure, no partial result. A
// bundle that is unknown, or one the token may not read (the two answer
// alike, rule 3), ends with where a slug comes from: the one reading that
// lists them.
func fail(tool string, err error) *gomcp.CallToolResult {
	if errors.Is(err, service.ErrNoBundle) {
		err = fmt.Errorf("%w; memory_whoami lists the bundles this token may read", err)
	}
	res := &gomcp.CallToolResult{}
	res.SetError(err)
	text := "Error: " + err.Error()
	if tool != "" {
		text = "Error: " + tool + ": " + err.Error()
	}
	res.Content = []gomcp.Content{&gomcp.TextContent{Text: text}}
	return res
}

// notFound words a not-found error the way a wrong call needs (MCP1a: it said
// neither what was looked for nor the next step): the bundle and the path
// asked — the path as it was looked up, without .md — and where a path comes
// from, in hint. A slug and a path only: never content. Any other error is
// nil, and orFail answers it as it is.
func notFound(tool, slug, rawPath, hint string, err error) *gomcp.CallToolResult {
	if !errors.Is(err, store.ErrNotFound) {
		return nil
	}
	return fail(tool, fmt.Errorf("not found: %s/%s; %s", slug, service.NormalizePath(rawPath), hint))
}

// orFail is the not-found answer when there is one, else the error's own.
func orFail(res *gomcp.CallToolResult, tool string, err error) *gomcp.CallToolResult {
	if res != nil {
		return res
	}
	return fail(tool, err)
}

// lintCounts is what the linter found in what a write stored, as an import
// counts it: the rules of the one file, without the bundle; errors and
// warnings, never the infos. Nil when there are neither, so the answer of a
// clean write carries nothing.
func (s *Server) lintCounts(v *service.ConceptView) *service.LintCounts {
	var c service.LintCounts
	for _, f := range s.svc.LintContent(v.Path, v.Content, okf.LintOptions{}) {
		switch f.Severity {
		case okf.SeverityError:
			c.Errors++
		case okf.SeverityWarning:
			c.Warnings++
		case okf.SeverityInfo:
			// Worth knowing, not worth a write's answer saying so.
		}
	}
	if c.Errors == 0 && c.Warnings == 0 {
		return nil
	}
	return &c
}

// invalid is the isError answer for arguments the schema could not refuse:
// a combination that makes no sense.
func invalid(tool, format string, args ...any) *gomcp.CallToolResult {
	return fail(tool, fmt.Errorf(format, args...))
}
