package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// changesTool is memory_changes: the feed of what changed, for a client that
// caches and refetches exactly what moved. Registered once the service has
// Changes.
var changesTool = &gomcp.Tool{
	Name: "memory_changes",
	Description: "List what changed since a cursor — concepts put, edited, deprecated or removed, tasks that changed state, " +
		"skills and their files, imports — oldest first, each with its cursor (monotonic), time, kind, bundle, path and version: identifiers only, never content. " +
		"Refetch a changed concept by path and compare the version with what you cached. absent since means the newest changes; follow next_cursor while has_more. " +
		"Does not push: call it when you need to know. Example: memory_changes({since:\"1724\"})",
	Annotations: &readOnly,
	InputSchema: json.RawMessage(changesSchema),
}

// Annotations. A host may auto-approve a read; it asks before a write.
// capsa's world is closed: nothing here talks to the open web.
var (
	readOnly = gomcp.ToolAnnotations{
		ReadOnlyHint: true, IdempotentHint: true,
		DestructiveHint: new(false), OpenWorldHint: new(false),
	}
	// additive is a write that loses nothing: every change is a new version.
	additive = gomcp.ToolAnnotations{
		DestructiveHint: new(false), OpenWorldHint: new(false),
	}
	// versionedAdditive is additive and a no-op when repeated unchanged.
	versionedAdditive = gomcp.ToolAnnotations{
		IdempotentHint: true, DestructiveHint: new(false), OpenWorldHint: new(false),
	}
	// destructive retires something; repeating it changes nothing more.
	destructive = gomcp.ToolAnnotations{
		IdempotentHint: true, DestructiveHint: new(true), OpenWorldHint: new(false),
	}
)

var (
	searchTool = &gomcp.Tool{
		Name: "memory_search",
		Description: "Semantic search over the agent memory (OKF knowledge bases): finds concepts by meaning, across Russian and English, " +
			"even when the query shares no keyword with the text. Returns the best-matching chunks with their concept path; call memory_get for a concept's whole file. " +
			"Does not search the episode log (memory_remember). low_confidence=true means the answer may have nothing behind it: read the chunks before trusting them, or rephrase the query. " +
			"Example: memory_search({query:\"how does a deployed instance register with the fleet\", bundle:\"ops\", limit:5})",
		Annotations: &readOnly,
		InputSchema: json.RawMessage(searchSchema),
	}
	getTool = &gomcp.Tool{
		Name: "memory_get",
		Description: "Read one concept: its markdown file (frontmatter and body), status, trust tier, staleness, version and the concepts linked to it. " +
			"Does not search: memory_search does. A file longer than the byte budget comes back trimmed, with truncated=true and next_offset: call again with that offset for the rest. " +
			"Example: memory_get({bundle:\"ops\", path:\"hosts/contabo-main\"})",
		Annotations: &readOnly,
		InputSchema: json.RawMessage(getSchema),
	}
	listTool = &gomcp.Tool{
		Name: "memory_list",
		Description: "List the concepts of a bundle, optionally under a path prefix: path, type, title, description, status, version. " +
			"Use it to see what a bundle holds before searching. Deprecated concepts are left out unless include_deprecated; tasks have their own listing (task_list). " +
			"Read-only; pages of 100 by default, follow next_cursor. Example: memory_list({bundle:\"ops\", prefix:\"services/\"})",
		Annotations: &readOnly,
		InputSchema: json.RawMessage(listSchema),
	}
	rememberTool = &gomcp.Tool{
		Name:        "memory_remember",
		Description: "Store a raw note in the bundle's episode log: what happened, what you tried, what the user prefers. Notes are an append-only log — memory_search does not search them, so for knowledge you want found later use memory_put. Good for session events and context. Example: memory_remember({bundle:\"ops\", text:\"2026-12-03: the deploy to canary failed on the migration; rolled back\"})",
		Annotations: &additive,
		InputSchema: json.RawMessage(rememberSchema),
	}
	putTool = &gomcp.Tool{
		Name: "memory_put",
		Description: "Write or update a concept as an OKF markdown file: YAML frontmatter with at least a non-empty type, then the markdown body. " +
			"A new path creates the concept; the same path with changed content stores a new version (unchanged content is a no-op). The tool for knowledge the agent must find later. " +
			"Does not edit one section (memory_edit) and does not append to the episode log (memory_remember). A type: Skill concept needs the skills scope. " +
			"Recommended frontmatter: type, title, description, tags, status (draft|stable), generated: { by, at }. Link concepts with markdown links ([title](/path/to/concept.md)). " +
			"Example: memory_put({bundle:\"ops\", path:\"howto/deploy-memory\", content:\"---\\ntype: How-to\\n---\\n...\"})",
		Annotations: &versionedAdditive,
		InputSchema: json.RawMessage(putSchema),
	}
	deprecateTool = &gomcp.Tool{
		Name: "memory_deprecate",
		Description: "Retire a concept: sets status: deprecated in its frontmatter (and superseded_by when a replacement exists). " +
			"Deprecated concepts are kept for links and history and drop out of search results; nothing is deleted. " +
			"Example: memory_deprecate({bundle:\"ops\", path:\"hosts/old-main\", superseded_by:\"hosts/contabo-main\"})",
		Annotations: &destructive,
		InputSchema: json.RawMessage(deprecateSchema),
	}
	whoamiTool = &gomcp.Tool{
		Name:        "memory_whoami",
		Description: "Show this token: its name, its scopes, and the bundles it may touch (all of them, or a list of slugs). Does not read or write any concept. Call it first when unsure what the token may do. Example: memory_whoami({})",
		Annotations: &readOnly,
		InputSchema: json.RawMessage(whoamiSchema),
	}

	// editTool is memory_edit, registered once the service has EditConcept.
	editTool = &gomcp.Tool{
		Name: "memory_edit",
		Description: "Edit one section of a concept's body — the text under the heading `section` — and store the result as a new version: " +
			"the section's text is replaced, or appended to with append=true. The frontmatter and every other section stay as they are. " +
			"expected_version, when given, must be the concept's current version; another version is a conflict and nothing changes. " +
			"Does not write the frontmatter: memory_put for that. Example: memory_edit({bundle:\"ops\", path:\"runbooks/restore\", section:\"Rollback\", content:\"...\", expected_version:3})",
		Annotations: &versionedAdditive,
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
}

// searchOutput is the service's answer, plus the budget's word: shortened
// chunk texts, and — when even their metadata was too much — the hits left
// out, counted. The full text is a memory_get away.
type searchOutput struct {
	service.Result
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

// conceptOutput is a concept as the service returns it, with the content
// window the byte budget may have cut.
type conceptOutput struct {
	service.ConceptView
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

type listInput struct {
	Bundle            string `json:"bundle"`
	Prefix            string `json:"prefix"`
	IncludeDeprecated bool   `json:"include_deprecated"`
	Limit             int    `json:"limit"`
	Cursor            string `json:"cursor"`
}

type listOutput struct {
	Concepts   []store.ConceptSummary `json:"concepts"`
	NextCursor string                 `json:"next_cursor,omitempty"`
}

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
}

type putOutput struct {
	Bundle    string `json:"bundle"`
	Path      string `json:"path"`
	Version   int    `json:"version"`
	Created   bool   `json:"created"`
	Status    string `json:"status"`
	TrustTier string `json:"trust_tier"`
}

type deprecateInput struct {
	Bundle       string `json:"bundle"`
	Path         string `json:"path"`
	SupersededBy string `json:"superseded_by"`
}

type deprecateOutput struct {
	Bundle       string `json:"bundle"`
	Path         string `json:"path"`
	Status       string `json:"status"`
	SupersededBy string `json:"superseded_by"`
	Version      int    `json:"version"`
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
	// server's version, its instructions and its tool groups — for telling a
	// changed catalog (CAPSA_TOOLS edited, an upgrade) from the one a client
	// cached, without fetching tools/list again.
	CatalogHash string `json:"catalog_hash"`
}

// change is one line of the feed: identifiers and a version, never content.
// A client refetches the concept by path and compares the version with what
// it cached.
type change struct {
	Cursor  int64     `json:"cursor"`
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"`
	Bundle  string    `json:"bundle"`
	Path    string    `json:"path"`
	Version int       `json:"version"`
}

type changesInput struct {
	Since  string `json:"since"`
	Limit  int    `json:"limit"`
	Bundle string `json:"bundle"`
}

// changesOutput is a page of the feed, oldest first. next_cursor is the
// last change's cursor; absent with has_more false, the feed is exhausted.
type changesOutput struct {
	Changes    []change `json:"changes"`
	NextCursor int64    `json:"next_cursor,omitempty"`
	HasMore    bool     `json:"has_more"`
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
		return fail("search", err), out, nil
	}
	out.Result = *r
	if out.Hits == nil {
		out.Hits = []service.Hit{}
	}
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
		c.Hits = append([]service.Hit(nil), out.Hits...)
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
	kept := fitRows(s, out.Hits, func(rows []service.Hit) any {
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
		return fail("get", err), out, nil
	}
	if in.Offset > len(v.Content) {
		return invalid("get", "offset %d is past the end of the file (%d bytes)", in.Offset, len(v.Content)), out, nil
	}
	out = s.concept(v, in.Offset, in.Limit)
	return nil, out, nil
}

// concept prepares a concept view for an answer: the content from offset as
// a window of the byte budget, and — when even an empty window leaves the
// answer too large — fewer neighbours.
func (s *Server) concept(v *service.ConceptView, offset, limit int) conceptOutput {
	// The overhead is the answer with no content and the widest window
	// fields: the budget leaves the window what is left.
	probe := conceptOutput{ConceptView: *v, Truncated: true, NextOffset: 1 << 30, ContentBytes: 1 << 31}
	probe.Content = ""
	w := s.cut(v.Content, offset, limit, s.opts.MaxResultBytes-jsonBytes(probe))
	out := probe
	out.Truncated = w.more
	out.NextOffset, out.ContentBytes = 0, 0
	if w.more {
		out.NextOffset, out.ContentBytes = w.next, w.size
	}
	out.Content = w.part
	if !s.fits(&out) && len(out.Neighbors) > 0 {
		out.NeighborsTotal = len(out.Neighbors)
		out.Neighbors = fitRows(s, out.Neighbors, func(rows []store.Neighbor) any {
			c := out
			c.Neighbors = rows
			return &c
		})
		out.Truncated = true
	}
	return out
}

func (s *Server) list(ctx context.Context, _ *gomcp.CallToolRequest, in listInput) (*gomcp.CallToolResult, listOutput, error) {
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
			return invalid("list", "the cursor belongs to another listing (another bundle, prefix or include_deprecated); start again without it"), out, nil
		}
		after = c.After
	}
	rows, err := s.svc.ListConcepts(ctx, tok, in.Bundle, in.Prefix, in.IncludeDeprecated)
	if err != nil {
		return fail("list", err), out, nil
	}
	if rows == nil {
		rows = []store.ConceptSummary{}
	}
	// The service lists a whole bundle; the page is cut here, from the first
	// path after the cursor, to the limit and to the byte budget.
	start := 0
	for start < len(rows) && rows[start].Path <= after {
		start++
	}
	rows = rows[start:]
	limit := max(in.Limit, defaultListPage)
	page, more := rows, false
	if len(rows) > limit {
		page, more = rows[:limit], true
	}
	// The page as answered, cursor included: what the budget must fit.
	pageOf := func(rows []store.ConceptSummary) *listOutput {
		o := listOutput{Concepts: rows}
		if len(rows) > 0 {
			o.NextCursor = encodeCursor(cursor{Bundle: in.Bundle, Prefix: in.Prefix, All: in.IncludeDeprecated, After: rows[len(rows)-1].Path})
		}
		return &o
	}
	kept := fitRows(s, page, func(rows []store.ConceptSummary) any { return pageOf(rows) })
	out = *pageOf(kept)
	if len(kept) == len(page) && !more {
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
		return fail("remember", err), out, nil
	}
	out.EpisodeID = id
	return nil, out, nil
}

func (s *Server) put(ctx context.Context, _ *gomcp.CallToolRequest, in putInput) (*gomcp.CallToolResult, putOutput, error) {
	var out putOutput
	tok, res := s.require(ctx, store.ScopeWrite)
	if res != nil {
		return res, out, nil
	}
	v, created, err := s.svc.PutConcept(ctx, tok, in.Bundle, in.Path, in.Content)
	if err != nil {
		return fail("put", err), out, nil
	}
	out = putOutput{Bundle: v.Bundle, Path: v.Path, Version: v.Version, Created: created, Status: v.Status, TrustTier: v.TrustTier}
	return nil, out, nil
}

func (s *Server) deprecate(ctx context.Context, _ *gomcp.CallToolRequest, in deprecateInput) (*gomcp.CallToolResult, deprecateOutput, error) {
	var out deprecateOutput
	tok, res := s.require(ctx, store.ScopeWrite)
	if res != nil {
		return res, out, nil
	}
	v, err := s.svc.DeprecateConcept(ctx, tok, in.Bundle, in.Path, in.SupersededBy)
	if err != nil {
		return fail("deprecate", err), out, nil
	}
	out = deprecateOutput{Bundle: v.Bundle, Path: v.Path, Status: v.Status, SupersededBy: v.SupersededBy, Version: v.Version}
	return nil, out, nil
}

func (s *Server) whoami(ctx context.Context, _ *gomcp.CallToolRequest, _ whoamiInput) (*gomcp.CallToolResult, whoamiOutput, error) {
	var out whoamiOutput
	tok := s.token(ctx)
	if tok == nil {
		return fail("whoami", errNoToken), out, nil
	}
	out.Name, out.Scopes, out.AllBundles = tok.Name, tok.Scopes, tok.BundleIDs == nil
	out.Bundles, out.Version = []string{}, s.opts.Version
	out.CatalogHash = s.catalogHash()
	// A restricted token is shown slugs, which are what the tools take; the
	// stored restriction is a list of ids.
	bundles, err := s.svc.ListBundles(ctx)
	if err != nil {
		return fail("whoami", err), out, nil
	}
	for _, b := range bundles {
		if tok.AllowsBundle(b.ID) {
			out.Bundles = append(out.Bundles, b.Slug)
		}
	}
	return nil, out, nil
}

// catalogHash is what decides the catalog a token is shown: the server's
// version, its instructions and its tool groups. A token's scopes do not
// change, so for one token the hash moves only between server starts.
func (s *Server) catalogHash() string {
	sum := sha256.Sum256([]byte(s.opts.Version + "\x00" + s.opts.Instructions + "\x00" + strings.Join(s.groups, ",")))
	return hex.EncodeToString(sum[:8])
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
// the cause, and nothing else — no transport failure, no partial result.
func fail(tool string, err error) *gomcp.CallToolResult {
	res := &gomcp.CallToolResult{}
	res.SetError(err)
	text := "Error: " + err.Error()
	if tool != "" {
		text = "Error: " + tool + ": " + err.Error()
	}
	res.Content = []gomcp.Content{&gomcp.TextContent{Text: text}}
	return res
}

// invalid is the isError answer for arguments the schema could not refuse:
// a combination that makes no sense.
func invalid(tool, format string, args ...any) *gomcp.CallToolResult {
	return fail(tool, fmt.Errorf(format, args...))
}
