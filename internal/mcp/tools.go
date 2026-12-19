package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The keys the hit, the slim row and the listing row share by name alone.
const fieldPath = "path"

const fieldStatus = "status"

const fieldTitle = "title"

const fieldType = "type"

const fieldVersion = "version"

// changesTool is memory_changes: the feed of what changed, for a client that caches and
// refetches exactly what moved. A base named is read in its own log, wherever it lives — the home's, or the
// database of its own —: the cursor is that log's. A base named that was deleted finds none of its rows: they
// left the home's log with it, and its `bundle.delete` row answers a call that names no bundle.
var changesTool = &gomcp.Tool{
	Name: "memory_changes",
	Description: "To refetch what moved, list what changed since a cursor or since_time: concepts, tasks, imports. Identifiers only, never content. " +
		"path: one concept's rows. A feed naming a base reads its log, wherever it lives; a deleted base's `bundle.delete` row answers a call naming no bundle; naming the base finds none.",
	Annotations: &readOnly,
	InputSchema: json.RawMessage(changesSchema),
}

// A host may auto-approve a read; it asks before a write. The two write hints are meaningful only
// when readOnlyHint is false, so the reads carry none: the catalog pays for every byte.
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
	// edited is a section edit: a write that loses nothing (every change is a version), and not
	// idempotent until the service refuses a repeated append and answers a repeated replace as a no-op.
	edited = gomcp.ToolAnnotations{DestructiveHint: new(false), OpenWorldHint: new(false)}
	// destructive retires something; repeating it changes nothing more.
	destructive = gomcp.ToolAnnotations{
		IdempotentHint: true, DestructiveHint: new(true), OpenWorldHint: new(false),
	}
	// restored brings something back and loses nothing, as every write that makes a version; it is not
	// idempotent: a path that is live again answers the write's conflict.
	restored = gomcp.ToolAnnotations{DestructiveHint: new(false), OpenWorldHint: new(false)}
)

var (
	searchTool = &gomcp.Tool{
		Name: "memory_search",
		Description: "Call it first, at the start of any task: find concepts by meaning, in any language the embedding model covers; answers a listing (title, id, where it matched), passage only through fields: text; memory_get reads the one you need. " +
			"low_confidence=true: read before trusting. A reranker may reorder; reranker names it.",
		Annotations: &readOnly,
		InputSchema: json.RawMessage(searchSchema),
	}
	getTool = &gomcp.Tool{
		Name: "memory_get",
		Description: "Read one concept when a search names its path: its file, status, trust tier, version and linked concepts; near: true adds its three nearest; section reads one by its heading; version reads an earlier one; outline: headings alone. " +
			"Over the byte budget, content is trimmed — call again with offset=next_offset.",
		Annotations: &readOnly,
		InputSchema: json.RawMessage(getSchema),
	}
	// linksTool is memory_links: the graph's door, beside memory_get — what is linked to a concept, by
	// title and id, both ways.
	linksTool = &gomcp.Tool{
		Name: "memory_links",
		Description: "To walk the graph, list what is linked to a concept, by title and id, both ways: the links that leave it, then those that reach it, each with its kind; direction keeps one way. " +
			"One hop alone, no content — memory_get reads a linked one. Follow next_cursor.",
		Annotations: &readOnly,
		InputSchema: json.RawMessage(linksSchema),
	}
	listTool = &gomcp.Tool{
		Name: "memory_list",
		Description: "To see what a folder holds, list a bundle's concepts under a path prefix: path, type, title, description, status, version; fields keeps the named keys. " +
			"Over 50 rows without limit or fields: the slim five (slim: true). " +
			"Deprecated only with include_deprecated; tasks have task_list. " +
			"To curate: sort=use|opened|shown|last_read. Follow next_cursor.",
		Annotations: &readOnly,
		InputSchema: json.RawMessage(listSchema),
	}
	putTool = &gomcp.Tool{
		Name: "memory_store",
		Description: "Before a context is lost, store a concept as OKF (frontmatter, then markdown) to find later; " +
			"items stores up to 16, all or nothing. " +
			"A new path creates it and answers near, its nearest concepts: update one unless apart; changed content is a new version. " +
			"Section edits: memory_edit.",
		Annotations: &versionedAdditive,
		InputSchema: json.RawMessage(putSchema),
	}
	deprecateTool = &gomcp.Tool{
		Name:        "memory_deprecate",
		Description: "When a concept is wrong or replaced, retire it: status deprecated, with superseded_by. Nothing is deleted; it leaves search results.",
		Annotations: &destructive,
		InputSchema: json.RawMessage(deprecateSchema),
	}
	restoreTool = &gomcp.Tool{
		Name: "memory_restore",
		Description: "When a concept was deleted by mistake, bring it back from the trash: live again, its version grown by one. A live path answers a conflict. " +
			"It answers no content — memory_get reads the concept. Nothing else comes back: not another concept, not an old version.",
		Annotations: &restored,
		InputSchema: json.RawMessage(restoreSchema),
	}
	whoamiTool = &gomcp.Tool{
		Name:        "memory_whoami",
		Description: "To learn the bundles this token reaches and the rights it holds now: its name, scopes, tool groups, its account's login, the server's version and catalog_hash. Reads no concept.",
		Annotations: &readOnly,
		InputSchema: json.RawMessage(whoamiSchema),
	}

	// editTool is memory_edit: the section-level write, next to memory_store.
	editTool = &gomcp.Tool{
		Name: "memory_edit",
		Description: "When one section changes and the rest stays: replace, append, delete or rename it as a new version; the frontmatter stays. " +
			"Does not edit a task (task_update) or the frontmatter (memory_store). expected_version, when given, must be the current version.",
		Annotations: &edited,
		InputSchema: json.RawMessage(editSchema),
	}
)

// whereBounds bound a search's `where`: the schema names them and the SDK holds a client to them; the handlers ask
// again, so nothing past them reaches a statement. A key's own length the schema does not name: the handler does.
const (
	maxWhereKeys  = 16
	maxWhereValue = 256
)

// whereRefused names a where past its bounds: more keys than maxWhereKeys, a key or a value longer than
// maxWhereValue — in characters, as the schema counts a string. A value over the bound is refused before
// the SDK reads the call (refuseOverBound), whose word a client meets first; this is the tool's own, and
// the only one for a key, whose length the schema does not name. A client's text is echoed nowhere.
func whereRefused(tool string, where map[string]string) *gomcp.CallToolResult {
	if len(where) > maxWhereKeys {
		return invalid(tool, "where: at most %d keys", maxWhereKeys)
	}
	for key, value := range where {
		if utf8.RuneCountInString(key) > maxWhereValue || utf8.RuneCountInString(value) > maxWhereValue {
			return invalid(tool, "where: a key and a value are at most %d characters", maxWhereValue)
		}
	}
	return nil
}

// pathAndSourceRefused names the excluded paths and the source past where's bounds — the schema names them and
// the handlers ask again, so nothing past them reaches a statement. An exclusion is one to maxWhereValue
// characters and at most maxWhereKeys of them; the source is one to maxWhereValue. A client's text is echoed nowhere.
func pathAndSourceRefused(tool string, exclude []string, source *string) *gomcp.CallToolResult {
	if len(exclude) > maxWhereKeys {
		return invalid(tool, "exclude_path_prefixes: at most %d", maxWhereKeys)
	}
	for _, prefix := range exclude {
		if n := utf8.RuneCountInString(prefix); n == 0 || n > maxWhereValue {
			return invalid(tool, "exclude_path_prefixes: each is 1 to %d characters", maxWhereValue)
		}
	}
	if source != nil && (utf8.RuneCountInString(*source) == 0 || utf8.RuneCountInString(*source) > maxWhereValue) {
		return invalid(tool, "source: 1 to %d characters", maxWhereValue)
	}
	return nil
}

// sourceOf is the source a search names: absent is "" — every source. A source given is read after its bounds were asked.
func sourceOf(given *string) string {
	if given == nil {
		return ""
	}
	return *given
}

// oneBound reads one time bound of a search, as createdRange reads its four: absent is the zero — that side
// is open — and a string given, empty or not, is read or refused.
func oneBound(tool, name string, given *string) (time.Time, *gomcp.CallToolResult) {
	if given == nil {
		return time.Time{}, nil
	}
	at, err := service.ParseTimeBound(*given)
	if err != nil {
		return time.Time{}, invalid(tool, "%s: %v", name, err)
	}
	return at, nil
}

type searchInput struct {
	Query  string   `json:"query"`
	Bundle string   `json:"bundle"`
	Type   string   `json:"type"`
	Tags   []string `json:"tags"`
	// TagsMatch names how Tags keeps: all — every tag of the list; absent
	// or any — one of them is enough.
	TagsMatch         string `json:"tags_match"`
	Limit             int    `json:"limit"`
	IncludeDeprecated bool   `json:"include_deprecated"`
	// PathPrefix narrows the search to the concepts whose path starts with it; empty is every path.
	PathPrefix string `json:"path_prefix"`
	// Stale keeps the stale hits (only), leaves them out (exclude) or either (any, the default).
	Stale store.StaleFilter `json:"stale"`
	// Mode names the leg the search asks for: hybrid, the default, asks both and fuses
	// them; vector and word ask one. Empty is the default.
	Mode string `json:"mode"`
	// CreatedAfter and CreatedBefore narrow the search to the concepts first written in the store at or
	// after the one and at or before the other; absent is that side open.
	CreatedAfter  *string `json:"created_after"`
	CreatedBefore *string `json:"created_before"`
	// UpdatedAfter and UpdatedBefore narrow the search to the concepts last written in the store at
	// or after the one and at or before the other; absent is that side open.
	UpdatedAfter  *string `json:"updated_after"`
	UpdatedBefore *string `json:"updated_before"`
	// ExcludePathPrefixes keeps out the concepts whose path starts with any of them; with PathPrefix both
	// hold: inside the one and outside the others. Absent: nothing is excluded.
	ExcludePathPrefixes []string `json:"exclude_path_prefixes"`
	// Source keeps the concepts with a `sources` entry whose `resource` starts with it; absent is every source.
	Source *string `json:"source"`
	// GeneratedAfter and GeneratedBefore narrow the search to the documents whose frontmatter carries
	// `generated.at` at or after the one and at or before the other — the document's own date; absent is that side open.
	GeneratedAfter  *string `json:"generated_after"`
	GeneratedBefore *string `json:"generated_before"`
	// Where keeps the concepts whose frontmatter carries every named key with the value as its
	// scalar text; absent is no filter.
	Where map[string]string `json:"where"`
	// Fields projects each hit to the named keys; empty is the listing — every key but the passage.
	Fields []string `json:"fields"`
}

// hitView is a search hit as the answer carries it: the service's hit, whole or projected to the
// keys the caller named (project). The derived output schema stays the full hit: a partial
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
var hitKeys = []string{"bundle", fieldPath, fieldType, fieldTitle, "description", fieldStatus, "trust_tier", "stale", "heading", fieldText, "score", fieldVersion,
	fieldSnippet, fieldLinks, fieldTags, fieldUpdated}

// fieldText is a hit's passage: the chunk the search matched.
const fieldText = "text"

// The four keys beside the passage: a line or two of the chunk about the match (snippet), the concept's links both
// ways (links), its tags (tags) and the time of its last change (updated).
const (
	fieldSnippet = "snippet"
	fieldLinks   = "links"
	fieldTags    = "tags"
	fieldUpdated = "updated"
)

// listingKeys are a hit's keys but the passage. A search asked for no `fields` answers them: an
// agent chooses among the titles, the ids and where the match is, then reads the concepts it
// needs — one memory_get each — instead of paying for eight passages to read two.
var listingKeys = slices.DeleteFunc(slices.Clone(hitKeys), func(key string) bool { return key == fieldText })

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

// searchOutput is the service's answer, declared field for field in its order, plus the budget's
// word: shortened chunk texts, and — when even their metadata was too much — the hits left out,
// counted.
type searchOutput struct {
	Mode          string    `json:"mode"`
	Hits          []hitView `json:"hits"`
	LowConfidence bool      `json:"low_confidence"`
	Fallback      string    `json:"fallback_reason,omitempty"`
	// Similar names the fallback that answered, "similar": the word search found no row and the
	// chunks nearest to the query answer in their place. Absent when a search answered.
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
}

type getInput struct {
	Bundle string `json:"bundle"`
	Path   string `json:"path"`
	Near   bool   `json:"near"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
	// Section is a heading of the body, as memory_edit names one; empty: the whole file. Offset and
	// limit are within the section then.
	Section string `json:"section"`
	// Version is the version of the file read; 0 is the latest.
	Version int `json:"version"`
	// Inspect is a look, not a use: the reads are answered as they stand, no opening is counted and
	// the journal keeps no row of the call.
	Inspect bool `json:"inspect"`
	// Outline asks for the headings in the place of the content — the file's, or of the section
	// named. It takes neither offset nor limit.
	Outline bool `json:"outline"`
}

// conceptOutput is a concept as the service returns it, with the content window of the byte budget.
// The fields are declared here and not embedded from the service's view: the neighbours are a
// view of this package, and a store type placed in an answer serializes with Go field names.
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
	// Reads is the concept's counts of use — shown by each leg, opened directly, and when each last
	// happened. They rank nothing: a key to curate by, never a verdict.
	Reads *service.Reads `json:"reads,omitempty"`
	// Near is the concept's nearest by their vectors, the nearest first: what
	// near: true asks for, from the edges the worker's pass made.
	Near []nearEdgeView `json:"near,omitempty"`
	// NearPending says the near edges are not made yet.
	NearPending bool `json:"near_pending,omitempty"`
	// Truncated says the content continues after this window, or that the
	// linked concepts were cut (neighbors_total says how many there are), or
	// that the near edges were, or that an outline was (outline_total says how
	// many headings it has).
	Truncated bool `json:"truncated"`
	// NextOffset is where the rest of the content starts: memory_get with
	// this offset.
	NextOffset int `json:"next_offset,omitempty"`
	// ContentBytes is the whole file's length — of the section's text, when a section is named.
	ContentBytes int `json:"content_bytes,omitempty"`
	// Section is the heading read, as the file writes it, when the call named one; NextSection is the
	// heading that follows it, absent at the last.
	Section     string `json:"section,omitempty"`
	NextSection string `json:"next_section,omitempty"`
	// LatestVersion is the concept's version as it stands, and Current says whether the content shown
	// is that version's. Both only when the call named a version.
	LatestVersion int   `json:"latest_version,omitempty"`
	Current       *bool `json:"current,omitempty"`
	// NeighborsTotal is how many concepts are linked, when the list was cut.
	NeighborsTotal int `json:"neighbors_total,omitempty"`
	// Outline is the headings in their order, each with its level and the size of its section's text, in
	// the place of the content — what outline: true asks; under a section named, the headings under that
	// section alone. Nil when the call asked for none, the key with it; a body without a heading
	// answers an empty list.
	Outline []service.OutlineEntry `json:"outline,omitzero"`
	// OutlineTotal is how many headings the outline has, when it was cut — at maxOutlineHeadings, or
	// by the byte budget.
	OutlineTotal int `json:"outline_total,omitempty"`
}

// nearEdgeView is one of a concept's nearest concepts, by their vectors: its
// path, title and the cosine of the two.
type nearEdgeView struct {
	Path  string  `json:"path"`
	Title string  `json:"title"`
	Score float32 `json:"score"`
}

// neighborView is a concept one link away: its path, title and type, the link's kind, and whether the
// link leaves this concept (out true) or enters it.
type neighborView struct {
	Path  string `json:"path"`
	Title string `json:"title"`
	Type  string `json:"type"`
	Kind  string `json:"kind"`
	Out   bool   `json:"out"`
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
		neighbors = append(neighbors, neighborView{Path: n.Path, Title: titleOf(n.Title, n.Path), Type: n.Type, Kind: n.Kind, Out: n.Out})
	}
	if v.Neighbors == nil {
		neighbors = nil
	}
	return conceptOutput{Bundle: v.Bundle, Path: v.Path, Type: v.Type, Title: titleOf(v.Title, v.Path), Description: v.Description, Tags: v.Tags,
		Status: v.Status, TrustTier: v.TrustTier, Stale: v.Stale, StaleAfter: v.StaleAfter, SupersededBy: v.SupersededBy,
		Version: v.Version, Content: v.Content, Neighbors: neighbors, Reads: v.Reads}
}

type listInput struct {
	Bundle            string `json:"bundle"`
	Prefix            string `json:"prefix"`
	IncludeDeprecated bool   `json:"include_deprecated"`
	Limit             int    `json:"limit"`
	Cursor            string `json:"cursor"`
	// Where keeps the concepts whose frontmatter carries every named key with the value as its
	// scalar text; absent is no filter.
	Where map[string]string `json:"where"`
	// Fields projects each row to the named keys; empty is every key, or
	// the slim five on a long default page (slimAbove).
	Fields []string `json:"fields"`
	// Sort orders the page: the path, or a figure of the concepts' reads — the four lists an agent
	// curates by. Order is the way, asc or desc. Unopened and Unshown keep the concepts never read
	// directly and never in a search's answer. A listing by reads answers each row's.
	Sort     string `json:"sort"`
	Order    string `json:"order"`
	Unopened bool   `json:"unopened"`
	Unshown  bool   `json:"unshown"`
}

type listOutput struct {
	Concepts   []rowView `json:"concepts"`
	NextCursor string    `json:"next_cursor,omitempty"`
	// Slim says each row carries path, type, title, status and version alone: the default page's
	// projection when it holds more than slimAbove rows.
	Slim bool `json:"slim,omitempty"`
}

// A whole row was the dearest default answer of the catalog (19.3 KB for 100 rows on 120 short
// notes), and the agents it was measured with read the first page whole, then narrowed. So a
// page called with neither limit nor fields carries slim keys a row above this many rows; a short
// page, and every page asked for by limit or fields, is what it was.
const slimAbove = 50

// slimKeys are a slim row's keys.
var slimKeys = []string{fieldPath, fieldType, fieldTitle, fieldStatus, fieldVersion}

// rowView is a concept of a listing, whole or projected to the keys
// `fields` named — the same view as a search hit — with its reads where the
// listing answers them.
type rowView struct {
	rowBody
	keep map[string]bool
	// next is where the page continues after this row, at the listing's own order.
	next store.ReadCursor
}

// rowBody is a listing row as it is written: the summary, and the reads — a concept's counts of use, zeros
// when it was never read — on the listings by reads and wherever fields names them.
type rowBody struct {
	store.ConceptSummary
	Reads *service.Reads `json:"reads,omitempty"`
}

// MarshalJSON is the whole row, or only the keys `fields` named.
func (r rowView) MarshalJSON() ([]byte, error) { //nolint:gocritic // a value receiver: json.Marshal must find it on a value, as the answer holds them
	return project(r.rowBody, rowKeys, r.keep)
}

// fieldReads is a listing row's reads, as fields names them.
const fieldReads = "reads"

// rowKeys are a listing row's keys.
var rowKeys = []string{"bundle_id", fieldPath, fieldType, fieldTitle, "description", fieldStatus, fieldVersion, "updated_at", fieldReads}

type putInput struct {
	Bundle  string `json:"bundle"`
	Path    string `json:"path"`
	Content string `json:"content"`
	// ExpectedVersion is nil when absent (no check), 0 for create-only, n for
	// the stored version the write expects.
	ExpectedVersion *int `json:"expected_version"`
	// Items is the list: up to maxStoreItems concepts stored in one request, all or nothing. Nil when
	// absent — a call gives the list or the single shape, never both.
	Items []putItemInput `json:"items"`
}

// putItemInput is one concept of memory_store's list, named as the single shape names one.
type putItemInput struct {
	Path            string `json:"path"`
	Content         string `json:"content"`
	ExpectedVersion *int   `json:"expected_version"`
}

// putStored is one stored concept as memory_store answers its write: the single shape's answer, and — the
// bundle said once for the list — an item of a list's.
type putStored struct {
	Path      string `json:"path"`
	Version   int    `json:"version"`
	Created   bool   `json:"created"`
	Status    string `json:"status"`
	TrustTier string `json:"trust_tier"`
	// Changed is false when the write stored nothing — the same content put again, a retried write
	// whose answer was lost: a success, not a conflict.
	Changed bool `json:"changed"`
	// Lint counts what the linter found in what was stored, errors and warnings; absent when it found
	// neither. A warning costs the write nothing.
	Lint *service.LintCounts `json:"lint,omitempty"`
	// Near is the mirror of a create: the concepts of the bundle nearest to the new one, so a writer
	// updates one instead of writing beside it. Absent when the write updated, when the bundle holds
	// nothing near, and never on a write that changed nothing.
	Near *nearView `json:"near,omitempty"`
}

type putOutput struct {
	Bundle string `json:"bundle"`
	putStored
	// Stored is the answer of a list: each concept as the single write answers one. Absent on the single
	// shape, whose answer is as it was.
	Stored []putStored `json:"stored,omitempty"`
	// Truncated says the byte budget left the last items of a list's answer out: every item is stored,
	// and memory_get names the version of one the answer does not.
	Truncated bool `json:"truncated,omitempty"`
}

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

type restoreInput struct {
	Bundle string `json:"bundle"`
	Path   string `json:"path"`
}

// restoreOutput is the concept as it stands after the restore. It carries no content: the tool answers the
// fact, and memory_get reads the concept.
type restoreOutput struct {
	Bundle  string `json:"bundle"`
	Path    string `json:"path"`
	Status  string `json:"status"`
	Version int    `json:"version"`
}

type whoamiInput struct{}

type whoamiOutput struct {
	Name       string   `json:"name"`
	Scopes     []string `json:"scopes"`
	Bundles    []string `json:"bundles"`
	AllBundles bool     `json:"all_bundles"`
	// ToolGroups is what the catalog this token is shown holds, as read at this request: the
	// installation's groups met with the token's own, which follow the token's account.
	ToolGroups []string `json:"tool_groups"`
	// UserLogin is the login of the account the token is made for; absent on the installation's token.
	UserLogin string `json:"user_login,omitempty"`
	// ExpiresAt is when this token runs out; absent when it lives until it is revoked.
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	// Version is the server's: a client tells an upgrade from it.
	Version string `json:"version"`
	// CatalogHash covers what decides the catalog this token is shown, for telling a changed catalog
	// (CAPSA_TOOLS edited, an upgrade) from the one a client cached, without fetching tools/list again.
	CatalogHash string `json:"catalog_hash"`
}

// changesInput is the feed's arguments: since nil is a baseline at the head, 0 the beginning, n the
// cursor a page answered over one log; cursor is the cursor a page answered over several logs — the feed
// says which in next_cursor's type. Two ways of opening — since, cursor and since_time — are refused by
// the service: the schema cannot say that one property excludes another.
type changesInput struct {
	Since     *int64  `json:"since"`
	SinceTime *string `json:"since_time"`
	Cursor    string  `json:"cursor"`
	Limit     int     `json:"limit"`
	Bundle    string  `json:"bundle"`
	// Path narrows the feed to one concept of the bundle; empty is every concept's.
	Path string `json:"path"`
}

// feedNext is memory_changes' next_cursor: a log's number over one log, the position's text over several —
// the feed says which by its type, and the client passes a text back as cursor. A type that marshals itself
// derives no schema of its own: outputSchemas gives it one of the two.
type feedNext struct {
	number int64
	text   string
}

func (c feedNext) MarshalJSON() ([]byte, error) {
	raw, err := json.Marshal(c.number)
	if c.text != "" {
		raw, err = json.Marshal(c.text)
	}
	if err != nil {
		return nil, fmt.Errorf("the feed's cursor: %w", err)
	}
	return raw, nil
}

// changesOutput is a page of the feed, oldest first; a row is the store's Change, defined once.
// A page ends at the head of the log when nothing more follows, so a client that polls moves
// past the rows the feed does not show.
type changesOutput struct {
	Changes    []service.Change `json:"changes"`
	NextCursor feedNext         `json:"next_cursor"`
	HasMore    bool             `json:"has_more"`
}

func (s *Server) search(ctx context.Context, _ *gomcp.CallToolRequest, in searchInput) (*gomcp.CallToolResult, searchOutput, error) { //nolint:gocritic // the SDK's handler takes the input by value
	var out searchOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	after, before, updAfter, updBefore, res := createdRange("memory_search", in.CreatedAfter, in.CreatedBefore, in.UpdatedAfter, in.UpdatedBefore)
	if res != nil {
		return res, out, nil
	}
	if in.TagsMatch != "" && in.TagsMatch != "any" && in.TagsMatch != "all" {
		return invalid("memory_search", "tags_match: any or all"), out, nil
	}
	if res := whereRefused("memory_search", in.Where); res != nil {
		return res, out, nil
	}
	if res := pathAndSourceRefused("memory_search", in.ExcludePathPrefixes, in.Source); res != nil {
		return res, out, nil
	}
	generatedAfter, res := oneBound("memory_search", "generated_after", in.GeneratedAfter)
	if res != nil {
		return res, out, nil
	}
	generatedBefore, res := oneBound("memory_search", "generated_before", in.GeneratedBefore)
	if res != nil {
		return res, out, nil
	}
	r, err := s.svc.Search(ctx, tok, &service.Query{
		Door: service.DoorMCP, Text: in.Query, Bundle: in.Bundle, Type: in.Type, Tags: in.Tags, TagsAll: in.TagsMatch == "all",
		IncludeNotCurrent: in.IncludeDeprecated, Limit: searchLimit(in.Limit), PathPrefix: in.PathPrefix, Stale: in.Stale,
		Mode: in.Mode, CreatedAfter: after, CreatedBefore: before, UpdatedAfter: updAfter, UpdatedBefore: updBefore,
		ExcludePathPrefixes: in.ExcludePathPrefixes, Source: sourceOf(in.Source), GeneratedAfter: generatedAfter, GeneratedBefore: generatedBefore,
		Where: in.Where,
	})
	if err != nil {
		return fail("memory_search", err), out, nil
	}
	out = shapedSearch(r, in.Fields)
	// The projection shrinks each hit before the budget is applied: more
	// hits fit, and a hit cut by the budget keeps the keys it was asked for.
	s.fitSearch(&out)
	return nil, out, nil
}

// searchDefaultLimit is how many hits memory_search answers with no limit: the tool's own default. A
// search answers a listing, so twenty cost what eight passages did; the service's default is the HTTP
// doors' and capsa eval names its own, and neither moves with this.
const searchDefaultLimit = 20

// searchLimit is the limit the service is asked with: the one given, or the tool's default when none is.
func searchLimit(given int) int {
	if given == 0 {
		return searchDefaultLimit
	}
	return given
}

// SearchAnswer is a search's answer as memory_search shapes it, before the
// byte budget: the service's result as the tool's document — the listing by
// default (every key of a hit but the passage), the keys fields names when
// they are given, and a title that is never empty. The console's copy of what
// the agent gets is made by it too: one shaping, two doors.
func SearchAnswer(r *service.Result, fields []string) any { return shapedSearch(r, fields) }

// shapedSearch is the one shaping of a search's answer. No fields named is
// the listing: every key but the passage, which comes when fields names text.
func shapedSearch(r *service.Result, fields []string) searchOutput {
	out := searchOutput{Mode: r.Mode, Hits: make([]hitView, 0, len(r.Hits)), LowConfidence: r.LowConfidence, Fallback: r.Fallback, Similar: r.Similar, Reranker: r.Reranker, Filtered: r.Filtered, QueryRunes: r.QueryRunes}
	keep := projection(fields)
	if keep == nil {
		keep = projection(listingKeys)
	}
	out.Hits = hitViews(r.Hits, keep)
	return out
}

// createdRange reads a search's four bounds, created_after, created_before, updated_after and
// updated_before. Absent is the zero — that side is open — and a string given, empty or not, is read
// or refused before anything is: the schema describes the shapes and enforces none of them.
func createdRange(tool string, after, before, updatedAfter, updatedBefore *string) (from, to, updFrom, updTo time.Time, refused *gomcp.CallToolResult) {
	for _, b := range []struct {
		name  string
		given *string
		at    *time.Time
	}{{"created_after", after, &from}, {"created_before", before, &to},
		{"updated_after", updatedAfter, &updFrom}, {"updated_before", updatedBefore, &updTo}} {
		if b.given == nil {
			continue
		}
		at, err := service.ParseTimeBound(*b.given)
		if err != nil {
			return from, to, updFrom, updTo, invalid(tool, "%s: %v", b.name, err)
		}
		*b.at = at
	}
	return from, to, updFrom, updTo, nil
}

// fitSearch brings a search answer within the byte budget: first every chunk text is shortened,
// all to the same number of bytes, so every hit stays with its path and score; then hits go from
// the end, counted in hits_dropped. A shortened text ends with a marker saying how many bytes
// were left out, so a cut is never read for the end of a chunk. A listing over the budget loses its
// snippets' length first — clipped, all to one cap of characters, never under one —; its hits go from
// the end when the listing alone is over it.
func (s *Server) fitSearch(out *searchOutput) {
	if s.fits(out) {
		return
	}
	out.Truncated = true
	if carriesText(out.Hits) {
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
	}
	// A listing over the budget loses its snippets' length before its hits: every snippet longer than one cap
	// in characters is clipped to it, all to the same cap — the longest that fits, so a hit that has room
	// keeps its two hundred — and a clipped snippet ends with an ellipsis, as a cut one does. The cap is never
	// under one character: a hit keeps its key.
	if carriesSnippet(out.Hits) {
		longest := 0
		for i := range out.Hits {
			longest = max(longest, utf8.RuneCountInString(out.Hits[i].Snippet))
		}
		shortened := func(n int) *searchOutput {
			c := *out
			c.Hits = append([]hitView(nil), out.Hits...)
			for i := range c.Hits {
				if utf8.RuneCountInString(c.Hits[i].Snippet) > n {
					c.Hits[i].Snippet = service.ClipSnippet(c.Hits[i].Snippet, n)
				}
			}
			return &c
		}
		// The longest cap that fits, read from the largest down to one: a clip's size does not grow with its
		// cap — a cut text ends in an ellipsis of three bytes and a whole one does not — so a search by halves
		// could step over the cap that fits and cut more than the budget asks. At most SnippetMaxRunes
		// candidates, and the first that fits ends the search.
		capThatFits := 1
		for n := longest; n >= 1; n-- {
			if s.fits(shortened(n)) {
				capThatFits = n
				break
			}
		}
		*out = *shortened(capThatFits)
		if s.fits(out) {
			return
		}
	}
	kept := fitRows(s, out.Hits, func(rows []hitView) any {
		c := *out
		c.Hits = rows
		return &c
	})
	out.HitsDropped = len(out.Hits) - len(kept)
	out.Hits = kept
}

// carriesSnippet says whether the answer's hits carry a snippet: a projection
// that keeps it, and a hit whose chunk gave one.
func carriesSnippet(hits []hitView) bool {
	for i := range hits {
		if (hits[i].keep == nil || hits[i].keep[fieldSnippet]) && hits[i].Snippet != "" {
			return true
		}
	}
	return false
}

// hitViews is the service's hits as the answer carries them: each with a
// title that is never empty, projected to the keys keep names.
func hitViews(hits []service.Hit, keep map[string]bool) []hitView {
	out := make([]hitView, 0, len(hits))
	for i := range hits {
		h := hits[i]
		h.Title = titleOf(h.Title, h.Path)
		if h.Tags == nil {
			h.Tags = []string{} // an answer's tags are an array, empty when the concept has none
		}
		out = append(out, hitView{Hit: h, keep: keep})
	}
	return out
}

// carriesText says whether the answer's hits carry the passage: a projection
// that keeps text — or no projection at all, the whole hit.
func carriesText(hits []hitView) bool {
	for i := range hits {
		if hits[i].keep == nil || hits[i].keep[fieldText] {
			return true
		}
	}
	return false
}

// titleOf is a concept's title as an answer carries it: the frontmatter's,
// else the last segment of the path — a title is never empty in an answer of
// memory_search, memory_get and memory_list. The store's title is untouched.
func titleOf(title, path string) string {
	if notBlank(title) {
		return title
	}
	return path[strings.LastIndex(path, "/")+1:]
}

// cutMarker ends a shortened text, saying how many bytes were left out.
func cutMarker(left int) string { return fmt.Sprintf(" …(+%d bytes)", left) }

func (s *Server) get(ctx context.Context, _ *gomcp.CallToolRequest, in getInput) (*gomcp.CallToolResult, conceptOutput, error) {
	var out conceptOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	if in.Inspect {
		markUnjournaled(ctx) // after the scope's gate: its refusal is a row, an inspected call leaves none
	}
	if in.Section != "" && !notBlank(in.Section) {
		return invalid("memory_get", "section is a heading of the file, as it is written"), out, nil
	}
	if in.Outline && (in.Offset > 0 || in.Limit > 0) {
		return invalid("memory_get", "outline takes neither offset nor limit: the headings under one section are asked with section"), out, nil
	}
	v, sec, outline, res := s.readFile(ctx, tok, &in)
	if res != nil {
		return res, out, nil
	}
	text, part := v.Content, "file"
	if sec != nil {
		text, part = sec.Content, "section"
	}
	if in.Offset > len(text) {
		return invalid("memory_get", "offset %d is past the end of the %s (%d bytes)", in.Offset, part, len(text)), out, nil
	}
	base := newView(v)
	base.Content = text
	if sec != nil {
		base.Section, base.NextSection = sec.Heading, sec.Next
	}
	if in.Version > 0 {
		current := in.Version == v.Version
		base.Version, base.LatestVersion, base.Current = in.Version, v.Version, &current
	}
	if in.Near {
		edges, pending, err := s.svc.NearEdges(ctx, v)
		if err != nil {
			return fail("memory_get", err), out, nil
		}
		base.Near, base.NearPending = nearViews(edges), pending
	}
	// Every check is made and the call is answered: its opening is counted here and nowhere earlier,
	// so an offset past the end and a failed near pass count nothing. An inspected call counts none:
	// its reads are answered as they stand.
	if in.Inspect {
		s.svc.Inspected(ctx, v)
	} else {
		s.svc.Opened(ctx, v)
	}
	base.Reads = v.Reads
	if in.Outline {
		out = s.outlineAnswer(base, text, outline)
		return nil, out, nil
	}
	out = s.concept(base, text, in.Offset, in.Limit)
	return nil, out, nil
}

// maxOutlineHeadings is how many headings an outline answers at most; a body with more answers this
// many, truncated, and outline_total says how many it has.
const maxOutlineHeadings = 200

// outlineAnswer is a concept answer whose content is an outline: no body — content_bytes is the size
// of the text not shown, the file's or the section's — and the headings in their order, at most
// maxOutlineHeadings. The outline stands where the content stands: over the byte budget, the
// neighbours go first and the near edges after them, and the headings that fit remain. A cut answer
// says truncated, and outline_total is the count of headings it has.
func (s *Server) outlineAnswer(base *conceptOutput, text string, headings []service.OutlineEntry) conceptOutput {
	out := *base
	out.Content, out.ContentBytes, out.Truncated, out.NextOffset = "", len(text), false, 0
	rows := headings
	if len(rows) > maxOutlineHeadings {
		rows = rows[:maxOutlineHeadings]
	}
	if rows == nil {
		rows = []service.OutlineEntry{} // a body without a heading answers [], not an absent key
	}
	out.Outline = rows
	// A cut answer says so before anything is measured against the budget: what it will carry is
	// counted while the rows that fit are found.
	if len(rows) < len(headings) {
		out.Truncated, out.OutlineTotal = true, len(headings)
	}
	if !s.fits(&out) && len(out.Neighbors) > 0 {
		out.NeighborsTotal = len(out.Neighbors)
		out.Neighbors = fitRows(s, out.Neighbors, func(kept []neighborView) any {
			c := out
			c.Neighbors = kept
			return &c
		})
		out.Truncated = true
	}
	if !s.fits(&out) && len(out.Near) > 0 {
		out.Near = fitRows(s, out.Near, func(kept []nearEdgeView) any {
			c := out
			c.Near = kept
			return &c
		})
		out.Truncated = true
	}
	if !s.fits(&out) {
		out.Truncated, out.OutlineTotal = true, len(headings)
		out.Outline = fitRows(s, rows, func(kept []service.OutlineEntry) any {
			c := out
			c.Outline = kept
			return &c
		})
	}
	return out
}

// readFile is the read a call asks for — the file, the file of one version, or a section of either,
// and the outline of any of them when outline is set — and the answer when it gives none: nil then.
// A call that names a section is read whole first, at the version it names, and the section is taken
// from that file. Without a section the file is read once: at a version through ConceptAtVersion, as
// it stands through GetConcept. The outline is nil when the call asked for none. The read counts
// nothing: get counts the opening once the call is one it answers. The concept
// a read found is the journal's key, whatever the call goes on to answer.
func (s *Server) readFile(ctx context.Context, tok *store.Token, in *getInput) (*service.ConceptView, *service.SectionView, []service.OutlineEntry, *gomcp.CallToolResult) {
	if in.Outline {
		v, sec, outline, err := s.svc.ConceptOutline(ctx, tok, in.Bundle, in.Path, in.Section, in.Version)
		readFound(ctx, v)
		return v, sec, outline, s.readFailure(ctx, in, sec, err)
	}
	if notBlank(in.Section) {
		v, sec, err := s.svc.ConceptSection(ctx, tok, in.Bundle, in.Path, in.Section, in.Version)
		readFound(ctx, v)
		return v, sec, nil, s.readFailure(ctx, in, sec, err)
	}
	if in.Version > 0 {
		v, err := s.svc.ConceptAtVersion(ctx, tok, in.Bundle, in.Path, in.Version)
		readFound(ctx, v)
		return v, nil, nil, s.readFailure(ctx, in, nil, err)
	}
	v, err := s.svc.GetConcept(ctx, tok, in.Bundle, in.Path)
	readFound(ctx, v)
	return v, nil, nil, s.readFailure(ctx, in, nil, err)
}

// readFailure is the answer to a read that gives no file: a concept not there for this token, a
// version the concept never had, a heading its body does not have — the body's headings are named,
// as many as the byte budget holds — and a name that addresses several sections. Nil when the read
// gives a file.
func (s *Server) readFailure(ctx context.Context, in *getInput, sec *service.SectionView, err error) *gomcp.CallToolResult {
	var nv *service.NoVersionError
	switch {
	case err == nil && sec != nil && !sec.Found:
		return s.noHeading(in.Path, in.Section, sec.Headings)
	case errors.As(err, &nv):
		return invalid("memory_get", "%s/%s has no version %d; its latest is %d", in.Bundle, service.NormalizePath(in.Path), nv.Asked, nv.Latest)
	case errors.Is(err, store.ErrNotFound):
		return s.notFound(ctx, "memory_get", in.Bundle, in.Path, "memory_search or memory_list shows the paths of "+in.Bundle, err)
	case err != nil:
		return fail("memory_get", err)
	}
	return nil
}

// noHeading is the answer to a heading the file does not have: its headings, as many as the byte
// budget holds, the rest counted.
func (s *Server) noHeading(rawPath, name string, headings []string) *gomcp.CallToolResult {
	answer := func(shown []string) *gomcp.CallToolResult {
		text := fmt.Sprintf("no heading %q in %s", name, service.NormalizePath(rawPath))
		if len(shown) > 0 {
			text += "; its headings: " + strings.Join(shown, ", ")
		} else {
			text += "; it has no headings"
		}
		if more := len(headings) - len(shown); more > 0 {
			text += fmt.Sprintf(" (and %d more)", more)
		}
		return invalid("memory_get", "%s", text)
	}
	return answer(fitRows(s, headings, func(rows []string) any { return answer(rows) }))
}

// nearViews is a concept's near edges as memory_get answers them.
func nearViews(edges []store.NearEdge) []nearEdgeView {
	if len(edges) == 0 {
		return nil
	}
	near := make([]nearEdgeView, 0, len(edges))
	for _, e := range edges {
		near = append(near, nearEdgeView{Path: e.Path, Title: e.Title, Score: e.Score})
	}
	return near
}

// concept prepares a concept answer: its content, a file's or a section's, as
// a window of the byte budget, and — when no content fits while there is
// more, or when even an empty window leaves the answer too large — fewer
// neighbours, then fewer near edges, the farthest first. The rows are cut
// against the widest window, and the window is made again after each cut: the
// bytes a cut frees go to the content.
func (s *Server) concept(base *conceptOutput, content string, offset, limit int) conceptOutput {
	out := s.window(base, content, offset, limit)
	if s.starved(&out) && len(out.Neighbors) > 0 {
		out.NeighborsTotal = len(out.Neighbors)
		wide := widest(&out)
		out.Neighbors = fitRows(s, out.Neighbors, func(rows []neighborView) any {
			c := wide
			c.Neighbors = rows
			return &c
		})
		out = s.window(&out, content, offset, limit)
		out.Truncated = true
	}
	if s.starved(&out) && len(out.Near) > 0 {
		wide := widest(&out)
		out.Near = fitRows(s, out.Near, func(rows []nearEdgeView) any {
			c := wide
			c.Near = rows
			return &c
		})
		out = s.window(&out, content, offset, limit)
		out.Truncated = true
	}
	return out
}

// starved says the rows of a concept answer give way: the answer is over the
// byte budget, or it holds no content and says there is more.
func (s *Server) starved(out *conceptOutput) bool {
	return !s.fits(out) || (out.Content == "" && out.Truncated)
}

// window fills a concept answer's content with a window of text: from offset, at most limit bytes,
// within what the byte budget leaves once the answer's own fields are counted. base is the answer
// with every other field set and its content ignored.
func (s *Server) window(base *conceptOutput, content string, offset, limit int) conceptOutput {
	w := s.cut(content, offset, limit, s.opts.MaxResultBytes-jsonBytes(widest(base)))
	out := *base
	out.Content, out.Truncated, out.NextOffset, out.ContentBytes = w.part, w.more, 0, 0
	if w.more {
		out.NextOffset, out.ContentBytes = w.next, w.size
	}
	return out
}

// widest is an answer with no content and the widest window fields: what the byte budget leaves
// to a window, and what a cut of rows is measured against — what it leaves is the window's.
func widest(c *conceptOutput) conceptOutput {
	w := *c
	w.Truncated, w.NextOffset, w.ContentBytes, w.Content = true, 1<<30, 1<<31, ""
	return w
}

func (s *Server) list(ctx context.Context, _ *gomcp.CallToolRequest, in listInput) (*gomcp.CallToolResult, listOutput, error) { //nolint:gocritic // the SDK's handler takes the input by value
	var out listOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	after, res := listAfter(&in)
	if res != nil {
		return res, out, nil
	}
	limit := in.Limit
	if limit <= 0 {
		limit = defaultListPage
	}
	if res := whereRefused("memory_list", in.Where); res != nil {
		return res, out, nil
	}
	q, res := readQueryOf(&in)
	if res != nil {
		return res, out, nil
	}
	page, err := s.svc.ListConceptsByReads(ctx, tok, in.Bundle, q, after, limit)
	if err != nil {
		return fail("memory_list", err), out, nil
	}
	return nil, *listPage(s, &in, page), nil
}

// readQueryOf is the listing as the store takes it: memory_list's four inputs — the sort, with the path
// for none given, the way, and the two filters — beside the prefix.
func readQueryOf(in *listInput) (store.ReadQuery, *gomcp.CallToolResult) {
	q, err := service.ReadQueryOf(in.Prefix, in.Sort, in.Order, in.Unopened, in.Unshown, in.IncludeDeprecated, in.Where)
	if err != nil {
		return q, invalid("memory_list", "%v", err)
	}
	return q, nil
}

// byReads says whether the listing's rows carry their reads: one ordered by a figure of them or filtered by
// them — the lists an agent curates by — and one whose fields names reads.
func byReads(q store.ReadQuery, fields []string) bool {
	return q.Sort != store.ReadByPath || q.Unopened || q.Unshown || slices.Contains(fields, fieldReads)
}

// listAfter is where the page starts: after the row its cursor names when the
// cursor is this listing's own, the start of the listing without a cursor —
// and a cursor of another listing is refused, not ignored.
func listAfter(in *listInput) (store.ReadCursor, *gomcp.CallToolResult) {
	q, res := readQueryOf(in)
	if res != nil {
		return store.ReadCursor{}, res
	}
	if in.Cursor == "" {
		return store.ReadCursor{}, nil
	}
	c, err := decodeCursor(in.Cursor)
	// A cursor made before the sort was carried names none: it is the path listing's, then the default
	// and now.
	if err == nil && c.Sort == "" {
		c.Sort = string(store.ReadByPath)
	}
	same := err == nil && c.Bundle == in.Bundle && c.Prefix == in.Prefix && c.Status == "" && c.All == in.IncludeDeprecated &&
		c.Where == whereOf(in.Where) && c.Sort == string(q.Sort) && c.Desc == q.Desc && c.Unopened == q.Unopened && c.Unshown == q.Unshown
	if !same {
		return store.ReadCursor{}, invalid("memory_list", "the cursor belongs to another listing (another bundle, prefix, sort, order, unopened, unshown, include_deprecated or where); start again without it")
	}
	after := store.ReadCursor{Path: c.After, N: c.N}
	if c.At != "" {
		at, err := time.Parse(time.RFC3339Nano, c.At)
		if err != nil {
			return store.ReadCursor{}, invalid("memory_list", "%v", errBadCursor)
		}
		after.At = at
	}
	return after, nil
}

// listPage is the listing's answer for the service's page: each row as the call's fields name them
// — slim when neither limit nor fields came and the page is long, the reads beside the slim five on a
// listing by reads; decided on the service's page, so the answer says it even when the budget cuts rows —
// then cut to the byte budget, the cursor following the last row kept.
func listPage(s *Server, in *listInput, page *service.ReadPage) *listOutput {
	q, _ := readQueryOf(in)
	reads := byReads(q, in.Fields)
	keep := projection(in.Fields)
	slim := in.Limit <= 0 && len(in.Fields) == 0 && len(page.Concepts) > slimAbove
	if slim {
		keep = projection(slimKeys)
		if reads {
			keep[fieldReads] = true
		}
	}
	rows := make([]rowView, 0, len(page.Concepts))
	for i := range page.Concepts {
		body := rowBody{ConceptSummary: page.Concepts[i].ConceptSummary}
		body.Title = titleOf(body.Title, body.Path)
		r := rowView{rowBody: body, keep: keep, next: page.Concepts[i].Cursor(q.Sort)}
		if reads {
			shown := page.Concepts[i].Reads
			r.Reads = &shown
		}
		rows = append(rows, r)
	}
	// The service pages by the limit; the byte budget may cut the page
	// shorter, and the cursor follows the last row kept.
	pageOf := func(rows []rowView) *listOutput {
		o := listOutput{Concepts: rows, Slim: slim}
		if len(rows) > 0 {
			last := rows[len(rows)-1]
			c := &cursor{Bundle: in.Bundle, Prefix: in.Prefix, All: in.IncludeDeprecated, Where: whereOf(in.Where),
				After: last.Path, Sort: string(q.Sort), Desc: q.Desc, Unopened: q.Unopened, Unshown: q.Unshown, N: last.next.N}
			if !last.next.At.IsZero() {
				c.At = last.next.At.Format(time.RFC3339Nano)
			}
			o.NextCursor = encodeCursor(c)
		}
		return &o
	}
	kept := fitRows(s, rows, func(rows []rowView) any { return pageOf(rows) })
	out := *pageOf(kept)
	if len(kept) == len(rows) && page.Next.Path == "" {
		out.NextCursor = ""
	}
	return &out
}

const defaultListPage = 100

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

// maxStoreItems is how many concepts memory_store's list takes: one request, all or nothing.
const maxStoreItems = 16

// put is memory_store: one concept, or a list of them — the single shape's answer is as it was.
func (s *Server) put(ctx context.Context, _ *gomcp.CallToolRequest, in putInput) (*gomcp.CallToolResult, putOutput, error) { //nolint:gocritic // the SDK's handler takes the input by value
	var out putOutput
	tok, res := s.require(ctx, store.ScopeWrite)
	if res != nil {
		return res, out, nil
	}
	if in.Items == nil {
		return s.putOne(ctx, tok, &in)
	}
	return s.putMany(ctx, tok, &in)
}

// putOne is memory_store's single shape.
func (s *Server) putOne(ctx context.Context, tok *store.Token, in *putInput) (*gomcp.CallToolResult, putOutput, error) {
	var out putOutput
	opts, err := writeOptions(in.ExpectedVersion)
	if err != nil {
		return invalid("memory_store", "%v", err), out, nil
	}
	v, created, err := s.svc.PutConcept(ctx, tok, in.Bundle, in.Path, in.Content, opts...)
	if err != nil {
		return orFail(s.missingVersion(ctx, in, err), "memory_store", s.conflict(in.Path, err)), out, nil
	}
	out = putOutput{Bundle: v.Bundle, putStored: s.storedOf(ctx, tok, v, created)}
	return nil, out, nil
}

// putMany is memory_store's list: each concept prepared as the single write prepares one, all of them
// stored in ONE request — a refused item stores none. The refusal names the item's place in the list
// and its path, and words its reason as the single write words the same one: never a content.
func (s *Server) putMany(ctx context.Context, tok *store.Token, in *putInput) (*gomcp.CallToolResult, putOutput, error) {
	var out putOutput
	switch {
	case in.Path != "" || in.Content != "" || in.ExpectedVersion != nil:
		return invalid("memory_store", "items takes the list alone: a concept's path, content and expected_version go in its item"), out, nil
	case len(in.Items) == 0 || len(in.Items) > maxStoreItems:
		return invalid("memory_store", "items takes 1 to %d concepts, not %d", maxStoreItems, len(in.Items)), out, nil
	}
	list := make([]service.ConceptWrite, 0, len(in.Items))
	for i := range in.Items {
		it := &in.Items[i]
		opts, err := writeOptions(it.ExpectedVersion)
		if err != nil {
			return invalid("memory_store", "item %d of %d (%s): %v", i+1, len(in.Items), it.Path, err), out, nil
		}
		list = append(list, service.ConceptWrite{Path: it.Path, Content: it.Content, Opts: opts})
	}
	views, err := s.svc.PutConcepts(ctx, tok, in.Bundle, list)
	if err != nil {
		return fail("memory_store", s.itemRefusal(len(list), err)), out, nil
	}
	out = putOutput{Bundle: views[0].Bundle, Stored: make([]putStored, 0, len(views))}
	for _, v := range views {
		out.Stored = append(out.Stored, s.storedOf(ctx, tok, v, v.Created))
	}
	s.fitList(&out)
	return nil, out, nil
}

// nearCutReason is what near says when the byte budget took its hits: the concepts are stored.
const nearCutReason = "cut by the byte budget"

// fitList brings a list's answer within the byte budget: near goes first, from the last item that has
// one — a mirror of a create, never the write's own answer — and under a budget no list of that size
// fits, the items from the end, which truncated says.
func (s *Server) fitList(out *putOutput) {
	for i := len(out.Stored) - 1; i >= 0 && !s.fits(out); i-- {
		if n := out.Stored[i].Near; n != nil && len(n.Related) > 0 {
			*out.Stored[i].Near = nearView{Mode: n.Mode, Fallback: nearCutReason, Related: []nearHit{}}
		}
	}
	if !s.fits(out) {
		whole := out.Stored
		out.Stored = fitRows(s, whole, func(kept []putStored) any { c := *out; c.Stored = kept; return &c })
		out.Truncated = len(out.Stored) < len(whole)
	}
}

// itemRefusal words the refusal of one item of a list: its place in the list (the first is 1) and its
// path, then the reason as the single write words the same refusal. An error no item owns is the list's own.
func (s *Server) itemRefusal(of int, err error) error {
	var item *service.ItemError
	if !errors.As(err, &item) || item.Index < 0 || item.Index >= of {
		return err
	}
	reason := s.conflict(item.Path, item.Err)
	if strings.HasPrefix(reason.Error(), item.Path+" ") {
		return fmt.Errorf("item %d of %d: %w", item.Index+1, of, reason) // the reason names the path itself
	}
	return fmt.Errorf("item %d of %d (%s): %w", item.Index+1, of, item.Path, reason)
}

// storedOf is one stored concept as memory_store answers it: the view, the lint counts, and near on a
// created path.
func (s *Server) storedOf(ctx context.Context, tok *store.Token, v *service.ConceptView, created bool) putStored {
	st := putStored{Path: v.Path, Version: v.Version, Created: created, Status: v.Status, TrustTier: v.TrustTier, Changed: v.Changed}
	st.Lint = s.lintCounts(v)
	if created {
		st.Near = s.storeNear(ctx, tok, v)
	}
	return st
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
		return orFail(s.notFound(ctx, "memory_deprecate", in.Bundle, in.Path, "memory_search or memory_list shows the paths of "+in.Bundle, err), "memory_deprecate", s.conflict(in.Path, err)), out, nil
	}
	out = deprecateOutput{Bundle: v.Bundle, Path: v.Path, Status: v.Status, SupersededBy: v.SupersededBy, Version: v.Version, Changed: v.Changed}
	return nil, out, nil
}

// restore brings a concept back from the trash by the service's door, which writes the audit row itself:
// the tool adds none. A path not in the trash is as an unknown one, and a base the token may not write
// as an unknown one. A path that is live is the write's conflict, in the words a restore leaves room for:
// there is nothing to bring back.
func (s *Server) restore(ctx context.Context, _ *gomcp.CallToolRequest, in restoreInput) (*gomcp.CallToolResult, restoreOutput, error) {
	var out restoreOutput
	tok, res := s.require(ctx, store.ScopeWrite)
	if res != nil {
		return res, out, nil
	}
	v, err := s.svc.RestoreConcept(ctx, tok, in.Bundle, in.Path)
	if err != nil {
		if res := s.notFound(ctx, "memory_restore", in.Bundle, in.Path, "the trash holds what a delete took; memory_search or memory_list shows the paths of "+in.Bundle, err); res != nil {
			return res, out, nil
		}
		if stored, expected, ok := service.StoredVersion(err); ok && expected == 0 {
			return fail("memory_restore", fmt.Errorf("%s is live, at version %d: nothing to bring back — memory_get reads it", service.NormalizePath(in.Path), stored)), out, nil
		}
		return fail("memory_restore", err), out, nil
	}
	out = restoreOutput{Bundle: v.Bundle, Path: v.Path, Status: v.Status, Version: v.Version}
	return nil, out, nil
}

// edit replaces, appends, deletes or renames one section. The combinations the schema cannot
// refuse are refused here, before anything is read.
func (s *Server) edit(ctx context.Context, _ *gomcp.CallToolRequest, in editInput) (*gomcp.CallToolResult, editOutput, error) { //nolint:gocritic // the SDK's handler takes the input by value
	var out editOutput
	tok, res := s.require(ctx, store.ScopeWrite)
	if res != nil {
		return res, out, nil
	}
	if res := refuseEdit(&in); res != nil {
		return res, out, nil
	}
	opts, err := writeOptions(in.ExpectedVersion)
	if err != nil {
		return invalid("memory_edit", "%v", err), out, nil
	}
	v, _, err := s.svc.EditConcept(ctx, tok, in.Bundle, in.Path, &service.Edit{
		Section: in.Section, Content: in.Content, Append: in.Append, Delete: in.Delete, Rename: in.Rename,
	}, opts...)
	if res := s.editFailure(ctx, &in, err); res != nil {
		return res, out, nil
	}
	out = editOutput{Bundle: v.Bundle, Path: v.Path, Version: v.Version, Changed: v.Changed}
	out.Lint = s.lintCounts(v)
	out.Op = editOperation(&in)
	return nil, out, nil
}

// notBlank says whether a string says something: not empty, not spaces only.
func notBlank(s string) bool { return strings.TrimSpace(s) != "" }

// refuseEdit is the answer to an edit the schema cannot refuse — two operations at once, or text
// where there must be none and none where there must be text; nil for an edit that says one thing.
func refuseEdit(in *editInput) *gomcp.CallToolResult {
	if res := refuseEditOps(in); res != nil {
		return res
	}
	return refuseEditText(in)
}

// refuseEditOps refuses an edit that carries two operations at once: a
// delete that is a rename too, an append beside a delete or a rename.
func refuseEditOps(in *editInput) *gomcp.CallToolResult {
	renames := notBlank(in.Rename)
	switch {
	case in.Delete && renames:
		return invalid("memory_edit", "a section is deleted or renamed, not both")
	case in.Append && (in.Delete || renames):
		return invalid("memory_edit", "append takes a heading and text, nothing else")
	}
	return nil
}

// refuseEditText refuses an edit whose content is wrong for its one
// operation: a delete or a rename that carries text, an append or a replace
// without it.
func refuseEditText(in *editInput) *gomcp.CallToolResult {
	text := notBlank(in.Content)
	renames := notBlank(in.Rename)
	switch {
	case (in.Delete || renames) && text:
		return invalid("memory_edit", "a delete or a rename takes no content")
	case in.Append && !text:
		return invalid("memory_edit", "an append needs the new section's text in content")
	case !in.Append && !in.Delete && !renames && !text:
		return invalid("memory_edit", "a replace needs the section's new text in content")
	}
	return nil
}

// editFailure is the answer to an edit the service refused — a task's body, a concept not there for
// this token, a version conflict in the words the caller needs; nil when the edit was made.
func (s *Server) editFailure(ctx context.Context, in *editInput, err error) *gomcp.CallToolResult {
	switch {
	case errors.Is(err, service.ErrTaskBody):
		return invalid("memory_edit", "%s is a task: its body is written by the task tools (task_update; task_create), not memory_edit", in.Path)
	case errors.Is(err, store.ErrNotFound):
		return s.notFound(ctx, "memory_edit", in.Bundle, in.Path, "memory_search or memory_list shows the paths of "+in.Bundle, err)
	case err != nil:
		return fail("memory_edit", s.conflict(in.Path, err))
	}
	return nil
}

// editOperation names what the edit did, for the answer: an append, a
// delete, a rename — and a replace, which carries no flag of its own.
func editOperation(in *editInput) string {
	switch {
	case in.Append:
		return "append"
	case in.Delete:
		return "delete"
	case notBlank(in.Rename):
		return "rename"
	default:
		return "replace"
	}
}

// feedTime is the shape of since_time: an RFC 3339 stamp with its offset — a time without one is
// not a moment and is refused.
const feedTime = time.RFC3339

// openFeed is the page the arguments ask for: after a cursor or a position, from a time, or the baseline
// at the head. since and since_time together are refused here, as to-day; a cursor beside either, and a
// cursor that does not decode, are refused by the service. A since_time that is not a stamp with an
// offset is the tool's own refusal: the schema describes the shape and enforces none of it. since_time is
// a pointer: a string given, empty or not, is not an absent one. A path narrows either page to one
// concept; it needs the bundle, which the service refuses.
func (s *Server) openFeed(ctx context.Context, tok *store.Token, in changesInput) (*gomcp.CallToolResult, *service.ChangePage) {
	if in.Since != nil && in.SinceTime != nil {
		return invalid("memory_changes", "since and since_time are both given: one opens the feed — a cursor or a time"), nil
	}
	if in.SinceTime == nil {
		page, res := s.feedFrom(ctx, tok, in, nil)
		return res, page
	}
	at, err := time.Parse(feedTime, *in.SinceTime)
	if err != nil {
		return invalid("memory_changes", "since_time must be a time in RFC 3339 with its offset, as 2026-01-02T15:04:05+03:00"), nil
	}
	page, res := s.feedFrom(ctx, tok, in, &at)
	return res, page
}

// feedFrom is the service's page — from a time when one is given, else after a cursor or a position or the
// baseline — or the tool's refusal. A path named is one concept's rows, and takes no cursor: a cursor is a
// position of the feed that names no base. A cursor beside since_time is refused on every branch, as beside
// since.
func (s *Server) feedFrom(ctx context.Context, tok *store.Token, in changesInput, at *time.Time) (*service.ChangePage, *gomcp.CallToolResult) {
	var (
		page *service.ChangePage
		err  error
	)
	switch {
	case in.Path != "" && in.Cursor != "":
		err = service.ErrFeedPathCursor
	case at != nil && in.Cursor != "":
		err = service.ErrFeedTimeCursor
	case at != nil && in.Path != "":
		page, err = s.svc.ChangesAtOf(ctx, tok, *at, in.Bundle, in.Path, in.Limit)
	case at != nil:
		page, err = s.svc.ChangesAtCursor(ctx, tok, *at, in.Cursor, in.Bundle, "", in.Limit)
	case in.Path != "":
		page, err = s.svc.ChangesOf(ctx, tok, in.Since, in.Bundle, in.Path, in.Limit)
	default:
		page, err = s.svc.ChangesCursor(ctx, tok, in.Since, in.Cursor, in.Bundle, "", in.Limit)
	}
	if err != nil {
		return nil, fail("memory_changes", err)
	}
	return page, nil
}

// changes is the feed: a page after a cursor, from a time, or a baseline at the head, cut to the byte
// budget like any list. A budget that cannot hold one row is refused, not answered with an empty
// page a client would read as "nothing changed".
func (s *Server) changes(ctx context.Context, _ *gomcp.CallToolRequest, in changesInput) (*gomcp.CallToolResult, changesOutput, error) {
	var out changesOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	res, page := s.openFeed(ctx, tok, in)
	if res != nil {
		return res, out, nil
	}
	rows := page.Changes
	if rows == nil {
		rows = []service.Change{}
	}
	fitted, err := s.feedFitted(page, rows)
	if err != nil {
		return fail("memory_changes", err), out, nil
	}
	return nil, *fitted, nil
}

// feedFitted is the page as the byte budget holds it: whole when it fits, else the longest prefix of its rows
// that does. A prefix carries its own continuation, never the whole page's: over many logs the whole page's
// cursor outgrows the budget, and under it no row fits. A budget that cannot hold one row is an error, not an
// empty page a client would read as "nothing changed".
func (s *Server) feedFitted(page *service.ChangePage, rows []service.Change) (*changesOutput, error) {
	// The page as answered: the service's cursor and has_more for the rows shown — next_cursor a number
	// over one log, the position's text over several.
	next := feedNext{number: page.Next}
	if page.NextCursor != "" {
		next = feedNext{text: page.NextCursor}
	}
	whole := changesOutput{NextCursor: next, HasMore: page.HasMore}
	// An error of a continuation is answered before the page is cut — nothing is fitted on a cursor that was
	// not made.
	var buildErr error
	build := func(rows []service.Change) any {
		out, err := feedPrefix(page, whole, rows)
		if err != nil {
			buildErr = err
		}
		return out
	}
	kept := fitRows(s, rows, build)
	if buildErr != nil {
		return nil, buildErr
	}
	if len(kept) == 0 && len(rows) > 0 {
		return nil, fmt.Errorf("the byte budget (%d bytes) cannot hold one change's row; raise CAPSA_MCP_MAX_RESULT_BYTES", s.opts.MaxResultBytes)
	}
	return build(kept).(*changesOutput), nil
}

// feedPrefix is the page as an answer for its first rows: whole — the service's own cursor and has_more; a
// prefix of it — its own continuation, the number of its last row over one log and the position advanced
// through its rows over several, with has_more true.
func feedPrefix(page *service.ChangePage, whole changesOutput, rows []service.Change) (*changesOutput, error) {
	out := whole
	out.Changes = rows
	if len(rows) == len(page.Changes) || len(rows) == 0 {
		return &out, nil
	}
	// Cut by the budget: the next page starts right after the last row
	// kept, not where the whole page ended, and more follows. Over several
	// logs that is the position moved past the rows kept.
	out.NextCursor, out.HasMore = feedNext{number: rows[len(rows)-1].Cursor}, true
	after, err := page.CursorAfter(len(rows))
	if err != nil {
		return nil, fmt.Errorf("memory_changes: the page's continuation: %w", err)
	}
	if after != "" {
		out.NextCursor = feedNext{text: after}
	}
	return &out, nil
}

func (s *Server) whoami(ctx context.Context, _ *gomcp.CallToolRequest, _ whoamiInput) (*gomcp.CallToolResult, whoamiOutput, error) {
	var out whoamiOutput
	tok := s.token(ctx)
	if tok == nil {
		return fail("memory_whoami", errNoToken), out, nil
	}
	out.Name, out.Scopes, out.AllBundles, out.ExpiresAt = tok.Name, tok.Scopes, tok.BundleIDs == nil, tok.ExpiresAt
	out.Bundles, out.Version = []string{}, s.opts.Version
	// The rights as read at this request: the token comes cut to its account's, and the groups are
	// those of the catalog it is shown — no group whose plugin is off among them. The plugins' state is
	// held in memory and never read for a request: no context is the request's to pass.
	out.ToolGroups, out.UserLogin = []string(s.effective(tok)), tok.UserLogin //nolint:contextcheck // held in memory, as the line above says
	out.CatalogHash = s.catalogHash(tok)
	// A restricted token is shown slugs, which are what the tools take; the
	// stored restriction is a list of ids.
	bundles, err := s.svc.ListBundles(ctx)
	if err != nil {
		return fail("memory_whoami", err), out, nil
	}
	for i := range bundles {
		if tok.AllowsBundle(bundles[i].ID) {
			out.Bundles = append(out.Bundles, bundles[i].Slug)
		}
	}
	return nil, out, nil
}

// catalogHash is what decides the catalog a token is shown: the server's version, its instructions,
// its tool groups and the token's own. For one token the hash moves between server starts and when
// a plugin is turned.
func (s *Server) catalogHash(tok *store.Token) string {
	met := strings.Join(s.effective(tok), ",")
	sum := sha256.Sum256([]byte(s.opts.Version + "\x00" + s.opts.Instructions + "\x00" + strings.Join(s.groups, ",") + "\x00" + met))
	return hex.EncodeToString(sum[:8])
}

// effective is the catalog's group set of a token: the installation's met with the token's own,
// then less every group whose plugin is off. The plugins' door stands after the meet: a token
// given the tasks group is shown none of it while the tasks plugin is off.
func (s *Server) effective(tok *store.Token) groups {
	eff := s.groups.met(toolGroupsOf(tok))
	if s.svc == nil {
		return eff // a server without a service, as a test reads a catalog: no plugin is off
	}
	out := slices.DeleteFunc(slices.Clone(eff), func(group string) bool { return !s.svc.GroupOn(group) })
	if len(out) == 0 {
		return groups{GroupCore}
	}
	return out
}

// lintCounts is what the linter found in what a write stored, as an import counts it: errors and
// warnings, never the infos. Nil when there are neither.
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
