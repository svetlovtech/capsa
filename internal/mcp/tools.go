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
	// moved renames a document and loses nothing — the old path is in the trash, as a delete leaves it — and it is
	// not idempotent: a move made again finds no old path.
	moved = gomcp.ToolAnnotations{DestructiveHint: new(false), OpenWorldHint: new(false)}
	// merged joins two documents and loses nothing — the dropped one is deprecated, not deleted — and the kept one's
	// frontmatter is its own; it is not idempotent: a run that stopped is taken up by the same call.
	merged = gomcp.ToolAnnotations{DestructiveHint: new(false), OpenWorldHint: new(false)}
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
		Description: "Before a context is lost, store a concept as OKF (frontmatter, markdown) to find later; " +
			"items stores up to 16, all or nothing. " +
			"A new path creates it and answers its nearest concepts: update one unless apart; changed content is a new version. " +
			"A linter error refuses. Section edits: memory_edit.",
		Annotations: &versionedAdditive,
		InputSchema: json.RawMessage(putSchema),
	}
	deprecateTool = &gomcp.Tool{
		Name: "memory_deprecate",
		Description: "When a concept is wrong or replaced, retire it: status deprecated, with superseded_by. Nothing is deleted; it leaves search results. " +
			"By a filter (memory_search's own narrowing arguments, no path): a dry run counts and names paths; confirm with a filter alone retires each, at most 200. " +
			"A path takes neither.",
		Annotations: &destructive,
		InputSchema: json.RawMessage(deprecateSchema),
	}
	moveTool = &gomcp.Tool{
		Name: "memory_move",
		Description: "When a document is renamed, name its old path and the new one: it is written there and every link, " +
			"superseded_by or task dependency naming the old path is rewritten, each its own version. The old path goes to the trash. " +
			"A standing target or a Task is refused.",
		Annotations: &moved,
		InputSchema: json.RawMessage(moveSchema),
	}
	mergeTool = &gomcp.Tool{
		Name: "memory_merge",
		Description: "Two documents say the same thing: name the kept and the dropped one. " +
			"It takes the dropped one's sections it lacks; every link, superseded_by or task dependency naming the dropped path is rewritten. " +
			"The dropped one is deprecated, not deleted. A Task is refused; a frontmatter is never merged.",
		Annotations: &merged,
		InputSchema: json.RawMessage(mergeSchema),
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
		Description: "When one section changes and the rest stays: replace, append, delete or rename it as a new version, or substitute one literal text inside it (find, replace_with); or set or clear one frontmatter key (set, clear). " +
			"Does not edit a task (task_update). expected_version, when given, must be the current version.",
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
	// Paths is several documents of the one bundle in one call, standing for Path: the answer is a
	// list, one entry per path, each what one call with Path answers. It takes neither offset nor
	// limit, and is not asked with Sections.
	Paths []string `json:"paths"`
	// Sections is several headings of the one Path in one call, standing for Section: the same list,
	// one entry per heading, each what one call with Path and Section answers.
	Sections []string `json:"sections"`
}

// maxGetPaths and maxGetSections bound the lists memory_get takes in one call: a longer one is refused.
const (
	maxGetPaths    = 20
	maxGetSections = 20
)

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

// getOutput is memory_get's answer, in its two shapes: one document — the keys of conceptOutput, each as
// one call with path answers it — or, when paths or sections are asked, a list under documents. The one
// type serves both, so the output schema is one and every key is optional in it: a list leaves the
// single-document keys empty but bundle, the one asked, and truncated, which says entries were dropped.
type getOutput struct {
	conceptOutput
	// Documents is the list paths or sections answers: one entry per path or heading, in the order
	// asked — the first that the byte budget cut last among those that stand, the rest absent.
	Documents []documentOutput `json:"documents,omitzero"`
	// Dropped is how many entries the byte budget left out — a cut one that fits nowhere among them —
	// and DroppedPaths names them in order: a path, or path#heading when sections were asked. Absent
	// when every entry stands.
	Dropped      int      `json:"dropped,omitzero"`
	DroppedPaths []string `json:"dropped_paths,omitzero"`
}

// documentOutput is one entry of the list. A document stands as one call with path answers it — every
// key of conceptOutput, bundle and path first. One that could not be read stands with its bundle, its
// path, its section when one was asked and error, the refusal's text, and no document under it: the
// keys of a document are the embedded concept's, absent when there is none.
type documentOutput struct {
	*conceptOutput
	Bundle  string `json:"bundle"`
	Path    string `json:"path"`
	Section string `json:"section,omitzero"`
	Error   string `json:"error,omitzero"`
}

// newDocument is a document's answer as an entry of the list.
func newDocument(c *conceptOutput) documentOutput {
	return documentOutput{conceptOutput: c, Bundle: c.Bundle, Path: c.Path, Section: c.Section}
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
	// Warning stands beside near when a concept of it is at the bound of a near-duplicate or closer in the vector
	// mode alone: the ids and the scores of those, the nearest first, and a sentence. A warning, never a refusal:
	// the write is stored.
	Warning *storeWarning `json:"warning,omitempty"`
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
	// Find substitutes a literal text inside the section; it takes ReplaceWith alone.
	Find string `json:"find"`
	// ReplaceWith is nil when absent — refused beside Find; an empty string removes the text.
	ReplaceWith *string `json:"replace_with"`
	// All replaces every occurrence of Find.
	All bool `json:"all"`
	// Set gives one key of the frontmatter its value, as the caller wrote it; nil when absent.
	Set map[string]string `json:"set"`
	// Clear removes the key of the frontmatter it names; empty: absent.
	Clear string `json:"clear"`
	// Move carries the section's block up, down or — with Under — under another parent; empty: absent.
	Move string `json:"move"`
	// Under is the new parent's heading, as Section names one; it goes with Move "under" alone; empty: absent.
	Under string `json:"under"`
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
	// Op is what was done: replace, append, delete, rename, substitute, frontmatter or move.
	Op string `json:"op"`
	// Replaced is how many occurrences a substitute changed, one or more; absent on the other operations.
	Replaced int `json:"replaced,omitempty"`
	// Renamed is what a move answered: the heading paths that changed, the moved section first and its
	// subsections after; absent on the other operations and on a move that changed no path.
	Renamed []service.RenamedPath `json:"renamed,omitempty"`
	// Key is the frontmatter's key a set or a clear addressed; absent on the other operations.
	Key string `json:"key,omitempty"`
	// Lint is as on memory_store: what the linter found in the file as the
	// edit left it, absent when nothing.
	Lint *service.LintCounts `json:"lint,omitempty"`
}

// deprecateInput is the tool's two forms: one concept — path, with superseded_by and expected_version — or a filter,
// memory_search's choosing arguments under their own names, with confirm. The handler reads which form a call takes.
type deprecateInput struct {
	Bundle       string `json:"bundle"`
	Path         string `json:"path"`
	SupersededBy string `json:"superseded_by"`
	// ExpectedVersion is nil when absent; the schema's minimum is 1.
	ExpectedVersion *int     `json:"expected_version"`
	Type            string   `json:"type"`
	Tags            []string `json:"tags"`
	// TagsMatch names how Tags keeps: all — every tag of the list; absent or any — one of them is enough.
	TagsMatch       string            `json:"tags_match"`
	PathPrefix      string            `json:"path_prefix"`
	Stale           store.StaleFilter `json:"stale"`
	CreatedAfter    *string           `json:"created_after"`
	CreatedBefore   *string           `json:"created_before"`
	UpdatedAfter    *string           `json:"updated_after"`
	UpdatedBefore   *string           `json:"updated_before"`
	ExcludePrefixes []string          `json:"exclude_path_prefixes"`
	Source          *string           `json:"source"`
	GeneratedAfter  *string           `json:"generated_after"`
	GeneratedBefore *string           `json:"generated_before"`
	Where           map[string]string `json:"where"`
	Confirm         bool              `json:"confirm"`
}

// deprecateOneOutput is the one-concept form's answer, as it always was.
type deprecateOneOutput struct {
	Path         string `json:"path"`
	Status       string `json:"status"`
	SupersededBy string `json:"superseded_by"`
	Version      int    `json:"version"`
	// Changed is false when the concept was deprecated already.
	Changed bool `json:"changed"`
}

// deprecateOutput is the tool's answer: one concept's — the embedded form, its keys after the bundle — or, by a filter,
// the dry run's (count, the first paths, truncated, cap) or the confirm's (deprecated, already, the first paths written,
// stopped when a write failed). The filter form's keys are pointers: absent in the one-concept form's bytes, and present
// at zero in its own.
type deprecateOutput struct {
	Bundle string `json:"bundle"`
	*deprecateOneOutput
	Count      *int                   `json:"count,omitempty"`
	Paths      *[]string              `json:"paths,omitempty"`
	Truncated  *bool                  `json:"truncated,omitempty"`
	Cap        *int                   `json:"cap,omitempty"`
	Deprecated *int                   `json:"deprecated,omitempty"`
	Already    *int                   `json:"already,omitempty"`
	Stopped    *service.DeprecateStop `json:"stopped,omitempty"`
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

// moveInput is memory_move's input: the bundle, the concept's old path and its new one.
type moveInput struct {
	Bundle string `json:"bundle"`
	Path   string `json:"path"`
	To     string `json:"to"`
	// ExpectedVersion is nil when absent; the schema's minimum is 1.
	ExpectedVersion *int `json:"expected_version"`
}

// moveOutput is what a move answers: the old and the new path, the new path's version, and how many other
// documents were written to name the new path.
type moveOutput struct {
	Bundle   string `json:"bundle"`
	From     string `json:"from"`
	To       string `json:"to"`
	Version  int    `json:"version"`
	Relinked int    `json:"relinked"`
	// Lint is as on memory_store: what the linter found in the moved file, absent when nothing.
	Lint *service.LintCounts `json:"lint,omitempty"`
}

// mergeInput is memory_merge's input: the bundle, the path kept and the path dropped.
type mergeInput struct {
	Bundle string `json:"bundle"`
	Keep   string `json:"keep"`
	Drop   string `json:"drop"`
	// ExpectedVersion is nil when absent; the schema's minimum is 1.
	ExpectedVersion *int `json:"expected_version"`
}

// mergeOutput is what a merge answers: the two paths, the kept path's version, how many blocks it took, the heading
// paths it already had, and how many other documents were written to name the kept path.
type mergeOutput struct {
	Bundle   string   `json:"bundle"`
	Keep     string   `json:"keep"`
	Drop     string   `json:"drop"`
	Version  int      `json:"version"`
	Sections int      `json:"sections"`
	Standing []string `json:"standing"`
	Relinked int      `json:"relinked"`
	// Lint is as on memory_store: what the linter found in the kept file, absent when nothing.
	Lint *service.LintCounts `json:"lint,omitempty"`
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
	q, res := searchQuery("memory_search", &in, searchLimit(in.Limit))
	if res != nil {
		return res, out, nil
	}
	r, err := s.svc.Search(ctx, tok, q)
	if err != nil {
		return fail("memory_search", err), out, nil
	}
	out = shapedSearch(r, in.Fields)
	// The projection shrinks each hit before the budget is applied: more
	// hits fit, and a hit cut by the budget keeps the keys it was asked for.
	s.fitSearch(&out)
	return nil, out, nil
}

// searchQuery is the search's choosing arguments as the service reads them — every bound asked again,
// as the schema describes the shapes and enforces none — the one reading of them: memory_search's and
// memory_context's, each with its own limit. A refusal names the tool given.
func searchQuery(tool string, in *searchInput, limit int) (*service.Query, *gomcp.CallToolResult) {
	after, before, updAfter, updBefore, res := createdRange(tool, in.CreatedAfter, in.CreatedBefore, in.UpdatedAfter, in.UpdatedBefore)
	if res != nil {
		return nil, res
	}
	if in.TagsMatch != "" && in.TagsMatch != "any" && in.TagsMatch != "all" {
		return nil, invalid(tool, "tags_match: any or all")
	}
	if res := whereRefused(tool, in.Where); res != nil {
		return nil, res
	}
	if res := pathAndSourceRefused(tool, in.ExcludePathPrefixes, in.Source); res != nil {
		return nil, res
	}
	generatedAfter, res := oneBound(tool, "generated_after", in.GeneratedAfter)
	if res != nil {
		return nil, res
	}
	generatedBefore, res := oneBound(tool, "generated_before", in.GeneratedBefore)
	if res != nil {
		return nil, res
	}
	return &service.Query{
		Door: service.DoorMCP, Text: in.Query, Bundle: in.Bundle, Type: in.Type, Tags: in.Tags, TagsAll: in.TagsMatch == "all",
		IncludeNotCurrent: in.IncludeDeprecated, Limit: limit, PathPrefix: in.PathPrefix, Stale: in.Stale,
		Mode: in.Mode, CreatedAfter: after, CreatedBefore: before, UpdatedAfter: updAfter, UpdatedBefore: updBefore,
		ExcludePathPrefixes: in.ExcludePathPrefixes, Source: sourceOf(in.Source), GeneratedAfter: generatedAfter, GeneratedBefore: generatedBefore,
		Where: in.Where,
	}, nil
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

// get reads one document, or several when paths or sections are asked: each through the one reader of a
// document, each entry what one call answers, the list held by the byte budget in the order asked.
func (s *Server) get(ctx context.Context, _ *gomcp.CallToolRequest, in getInput) (*gomcp.CallToolResult, getOutput, error) { //nolint:gocritic // the SDK's handler takes the input by value
	var out getOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	if in.Inspect {
		markUnjournaled(ctx) // after the scope's gate: its refusal is a row, an inspected call leaves none
	}
	if res := in.listRefused(); res != nil {
		return res, out, nil
	}
	if in.Section != "" && !notBlank(in.Section) {
		return invalid("memory_get", "section is a heading of the file, as it is written"), out, nil
	}
	if in.Outline && (in.Offset > 0 || in.Limit > 0) {
		return invalid("memory_get", "outline takes neither offset nor limit: the headings under one section are asked with section"), out, nil
	}
	if len(in.Paths) > 0 || len(in.Sections) > 0 {
		list, res := s.getMany(ctx, tok, &in)
		return res, list, nil
	}
	d, res, _ := s.readDocument(ctx, tok, &in)
	if res != nil {
		return res, out, nil
	}
	// Every check is made and the call is answered: its opening is counted here and nowhere earlier,
	// so an offset past the end and a failed near pass count nothing. An inspected call counts none:
	// its reads are answered as they stand.
	s.countRead(ctx, &in, d)
	out.conceptOutput = answer(s, s.opts.MaxResultBytes, d)
	return nil, out, nil
}

// listRefused is the answer to the arguments of a list the schema could not refuse: paths with path,
// paths with section, sections with section, the two lists together, offset or limit with either, sections
// without a path,
// a call that names no document — neither path nor paths, an empty path among them, refused before
// any read —, a list over its bound, an empty list and an empty or blank name in one. Nil when the
// arguments stand.
func (in *getInput) listRefused() *gomcp.CallToolResult {
	switch {
	case len(in.Paths) > 0 && in.Path != "":
		return invalid("memory_get", "paths stands for path: ask the one or the other")
	case len(in.Paths) > 0 && in.Section != "":
		return invalid("memory_get", "section is asked with path alone: paths answer whole documents; sections of one document are asked with sections")
	case len(in.Sections) > 0 && in.Section != "":
		return invalid("memory_get", "sections stands for section: ask the one or the other")
	case len(in.Paths) > 0 && len(in.Sections) > 0:
		return invalid("memory_get", "paths and sections are asked one at a time")
	case len(in.Paths) > maxGetPaths:
		return invalid("memory_get", "at most %d paths in one call; ask the rest in another", maxGetPaths)
	case len(in.Sections) > maxGetSections:
		return invalid("memory_get", "at most %d sections in one call; ask the rest in another", maxGetSections)
	case (in.Offset > 0 || in.Limit > 0) && (len(in.Paths) > 0 || len(in.Sections) > 0):
		return invalid("memory_get", "offset and limit are the window of one document: ask it with path alone")
	case len(in.Sections) > 0 && in.Path == "":
		return invalid("memory_get", "sections are headings of one document: name it in path")
	case in.Path == "" && len(in.Paths) == 0:
		return invalid("memory_get", "path or paths names the document: ask one of them")
	}
	for _, list := range []struct {
		names []string
		word  string
	}{{in.Paths, "path"}, {in.Sections, "section"}} {
		if list.names != nil && len(list.names) == 0 {
			return invalid("memory_get", "an empty %ss names nothing", list.word)
		}
		for _, name := range list.names {
			if !notBlank(name) {
				return invalid("memory_get", "a %s in %ss is not empty", list.word, list.word)
			}
		}
	}
	return nil
}

// getAsk is one entry a list asks for: a path, and a heading of the one path when sections are asked.
type getAsk struct{ path, section string }

// name is the entry's name in dropped_paths: its path, or path#heading for a section.
func (a getAsk) name() string {
	if a.section == "" {
		return service.NormalizePath(a.path)
	}
	return service.NormalizePath(a.path) + "#" + a.section
}

// listAsks is the entries a call asks for, in the order asked, each once at its first place: a path named
// twice is read once — under either of its spellings, `notes/a` and `notes/a.md` are one document — and a
// heading twice.
func (in *getInput) listAsks() []getAsk {
	seen := make(map[getAsk]bool, len(in.Paths)+len(in.Sections))
	asks := make([]getAsk, 0, len(in.Paths)+len(in.Sections))
	add := func(a getAsk) {
		key := a
		if a.section == "" {
			key.path = service.NormalizePath(a.path)
		}
		if a.path != "" && !seen[key] {
			seen[key] = true
			asks = append(asks, a)
		}
	}
	for _, p := range in.Paths {
		add(getAsk{path: p})
	}
	for _, h := range in.Sections {
		add(getAsk{path: in.Path, section: h})
	}
	return asks
}

// readDoc is one document as a call read it: the answer's every field but the content window and the
// outline, the text they are made of, and the concept for the count of its opening.
type readDoc struct {
	base     conceptOutput
	text     string
	headings []service.OutlineEntry
	offset   int
	limit    int
	outline  bool
	view     *service.ConceptView
}

// readDocument is the one reader of a document: the checks of to-day's call, the read, the version's
// fields and the near edges — everything of an entry but its window, its outline and its count. res is
// the answer when the read gives no document; err is the read's error, for a list to tell a document's
// refusal (an entry) from the bundle's and the server's (the call's).
func (s *Server) readDocument(ctx context.Context, tok *store.Token, in *getInput) (*readDoc, *gomcp.CallToolResult, error) {
	v, sec, outline, res, err := s.readFile(ctx, tok, in)
	if res != nil {
		return nil, res, err
	}
	text, part := v.Content, "file"
	if sec != nil {
		text, part = sec.Content, "section"
	}
	if in.Offset > len(text) {
		return nil, invalid("memory_get", "offset %d is past the end of the %s (%d bytes)", in.Offset, part, len(text)), nil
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
			return nil, fail("memory_get", err), err
		}
		base.Near, base.NearPending = nearViews(edges), pending
	}
	return &readDoc{base: *base, text: text, headings: outline, offset: in.Offset, limit: in.Limit, outline: in.Outline, view: v}, nil, nil
}

// countRead counts the opening of one document's call — the call is one it answers. An inspected call
// counts none: its reads are answered as they stand. A list counts by measureRead and countKept: its
// entries are measured first and counted when the list is final.
func (s *Server) countRead(ctx context.Context, in *getInput, d *readDoc) {
	if in.Inspect {
		s.svc.Inspected(ctx, d.view)
	} else {
		s.svc.Opened(ctx, d.view)
	}
	d.base.Reads = d.view.Reads
}

// answer is the document's answer under a byte budget: the outline when one is asked, the content window
// otherwise — the server's own budget, or what it leaves to a list's entry. The budget is the readers'
// whole state, so the server is made anew with it: a copy of the server would carry its lock.
func answer(s *Server, budget int, d *readDoc) conceptOutput {
	if budget != s.opts.MaxResultBytes {
		small := &Server{opts: s.opts}
		small.opts.MaxResultBytes = budget
		s = small
	}
	if d.outline {
		return s.outlineAnswer(&d.base, d.text, d.headings)
	}
	return s.concept(&d.base, d.text, d.offset, d.limit)
}

// measureRead sets the reads an entry of a list is measured with. An inspected call answers them as they
// stand and counts none. Otherwise the counts are read as they stand and the opening is added by hand —
// the numbers the count will write — so the entry is measured at the size it will be answered: countKept
// counts the opening once the list is final, and the entry's reads are the view's after it. A view whose
// counts could not be read answers none, as the count would.
func (s *Server) measureRead(ctx context.Context, in *getInput, d *readDoc) {
	s.svc.Inspected(ctx, d.view)
	d.base.Reads = d.view.Reads
	if !in.Inspect {
		d.base.Reads = openedReads(d.view.Reads)
	}
}

// widestStamp is a stamp as wide as one answers: every digit of a second, and an offset. The reads
// measured with it are at least the bytes of the reads answered, whose stamp is the server's.
var widestStamp = time.Date(2026, time.December, 19, 2, 11, 18, 123456789, time.FixedZone("", 3*60*60))

// openedReads is the reads as one opening will leave them: one opening more and the use that follows —
// rank_weight is of the shows alone — with a stamp where the count writes one. Nil stays nil.
func openedReads(r *service.Reads) *service.Reads {
	if r == nil {
		return nil
	}
	out := *r
	out.Opened++
	out.Use++
	out.LastOpenedAt = &widestStamp
	return &out
}

// standingRead is an entry of a list that stands — by its place among the entries kept — and the
// document it answers.
type standingRead struct {
	i int
	d *readDoc
}

// countKept counts the opening of every entry that stands, once the list is final: an entry the byte
// budget dropped counts nothing, and a call that failed before this counts nothing either. Each entry
// then answers its reads as its opening left them. They were measured with the opening added by hand
// and a stamp as wide as one answers, so they are never wider than measured — but for an opening
// another call counted in between: then the reads are left out together, and the answer stands within
// its budget. An inspected call brings nothing here.
func (s *Server) countKept(ctx context.Context, out *getOutput, standing []standingRead) {
	for _, k := range standing {
		s.svc.Opened(ctx, k.d.view)
		out.Documents[k.i].Reads = k.d.view.Reads
	}
	if len(standing) > 0 && !s.fits(out) {
		for _, k := range standing {
			out.Documents[k.i].Reads = nil
		}
	}
}

// refusedRead says whether a read's error is the document's — not there for this token, a version it
// never had, a name that addresses several sections — and so an entry's; the bundle's and the server's
// are the call's, as on one read.
func refusedRead(err error) bool {
	return errors.Is(err, store.ErrNotFound) || errors.Is(err, service.ErrInvalidSection)
}

// getMany is the answer to paths or sections: one entry per path or heading, in the order asked, each
// what one call answers. The byte budget holds the list in that order: an entry that fits whole stands
// whole, the first that does not is cut as a single call cuts it — under the budget less what the rest
// of the answer takes — and cut to nowhere it is dropped with every entry after it, counted under
// dropped and named under dropped_paths. Each entry is measured with the names of the entries after it
// reserved, as the answer names them when they are dropped: the answer that stands is never larger than
// the one measured. An entry that cannot be read stands in its place with error, and counts no opening
// — nor does one the budget drops: the openings are counted when the list is final, for the entries
// that stand alone.
func (s *Server) getMany(ctx context.Context, tok *store.Token, in *getInput) (getOutput, *gomcp.CallToolResult) {
	out := getOutput{Bundle: in.Bundle}
	asks := in.listAsks()
	kept := make([]documentOutput, 0, len(asks))
	standing := make([]standingRead, 0, len(asks))
	for i, ask := range asks {
		rest, dropped := asks[i+1:], namesOf(asks[i+1:])
		one := *in
		one.Path, one.Section, one.Paths, one.Sections = ask.path, ask.section, nil, nil
		d, res, err := s.readDocument(ctx, tok, &one)
		if err != nil && !refusedRead(err) {
			return out, fail("memory_get", err)
		}
		if res != nil {
			entry := documentOutput{Bundle: in.Bundle, Path: service.NormalizePath(ask.path), Section: ask.section, Error: resText(res)}
			if s.fits(s.listAnswer(in, kept, entry, dropped)) {
				kept = append(kept, entry)
				continue
			}
			out.Dropped, out.DroppedPaths, out.Truncated = len(asks)-i, namesOf(asks[i:]), true
			break
		}
		s.measureRead(ctx, in, d)
		whole := answer(s, s.opts.MaxResultBytes, d)
		// An outline the byte budget cut does not fit whole, though a single call's cut leaves room the
		// list's keys take: it is cut again below, and the entries after it are dropped. A cut by the
		// count of headings alone stands as it is — a single call answers it so.
		if entry := newDocument(&whole); !outlineCutByBytes(d, &whole) && s.fits(s.listAnswer(in, kept, entry, dropped)) {
			kept = append(kept, entry)
			if !in.Inspect {
				standing = append(standing, standingRead{len(kept) - 1, d})
			}
			continue
		}
		// Nothing whole fits: what is left of the budget, once the entries kept and the dropped keys are
		// counted, is this entry's own budget — the same cut a single call makes under a smaller one.
		if room := s.opts.MaxResultBytes - s.listRest(in, kept, rest); room > 0 {
			cut := answer(s, room, d)
			entry := newDocument(&cut)
			if !emptied(entry.conceptOutput) && s.fits(s.listAnswer(in, kept, entry, dropped)) {
				kept = append(kept, entry)
				if !in.Inspect {
					standing = append(standing, standingRead{len(kept) - 1, d})
				}
				out.Truncated = true
				out.Dropped, out.DroppedPaths = len(rest), dropped
				break
			}
		}
		out.Dropped, out.DroppedPaths, out.Truncated = len(asks)-i, namesOf(asks[i:]), true
		break
	}
	out.Documents = kept
	// A name longer than the room left is left out of dropped_paths: dropped keeps the count. The
	// answer is fitted as it will be sent — the list's key among its bytes, empty as it stands.
	if len(out.DroppedPaths) > 0 && !s.fits(out) {
		out.DroppedPaths = fitRows(s, out.DroppedPaths, func(rows []string) any {
			c := out
			c.DroppedPaths = rows
			return &c
		})
	}
	s.countKept(ctx, &out, standing)
	return out, nil
}

// outlineCutByBytes says whether an outline answer holds fewer headings than a single call answers whole
// of the document: the byte budget cut it. A document with more headings than maxOutlineHeadings keeps
// that many and is cut by the count alone — not by bytes.
func outlineCutByBytes(d *readDoc, whole *conceptOutput) bool {
	return d.outline && whole.Outline != nil && len(whole.Outline) < min(len(d.headings), maxOutlineHeadings)
}

// listAnswer is the list as it would stand: the entries kept, entry at their end, and the dropped keys.
func (s *Server) listAnswer(in *getInput, kept []documentOutput, entry documentOutput, dropped []string) getOutput {
	out := getOutput{Bundle: in.Bundle, Truncated: len(dropped) > 0, Documents: make([]documentOutput, 0, len(kept)+1)}
	out.Documents = append(out.Documents, kept...)
	out.Documents = append(out.Documents, entry)
	out.Dropped, out.DroppedPaths = len(dropped), dropped
	return out
}

// listRest is what the answer takes without the entry being measured: its keys, the entries kept and
// the dropped keys naming the entries after it — and the byte of the comma the entry will need.
func (s *Server) listRest(in *getInput, kept []documentOutput, rest []getAsk) int {
	out := getOutput{Bundle: in.Bundle, Truncated: true, Documents: kept, Dropped: len(rest), DroppedPaths: namesOf(rest)}
	return jsonBytes(out) + min(1, len(kept))
}

// namesOf is the entries' names, in their order.
func namesOf(asks []getAsk) []string {
	if len(asks) == 0 {
		return nil
	}
	names := make([]string, 0, len(asks))
	for _, a := range asks {
		names = append(names, a.name())
	}
	return names
}

// emptied says a cut entry holds nothing of what was asked: no byte of its content, no heading of its
// outline — it is dropped, as the entries after it.
func emptied(c *conceptOutput) bool {
	if c.Outline != nil {
		return len(c.Outline) == 0 && c.Truncated
	}
	return c.Content == "" && c.Truncated
}

// resText is the text a refusal carries, as the client reads it.
func resText(res *gomcp.CallToolResult) string {
	if text, ok := res.Content[0].(*gomcp.TextContent); ok {
		return text.Text
	}
	return ""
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
// nothing: readDocument counts the opening once the call is one it answers. The concept
// a read found is the journal's key, whatever the call goes on to answer — the last one of a list.
// The error is answered beside the answer: a list tells a document's refusal from the call's by it.
func (s *Server) readFile(ctx context.Context, tok *store.Token, in *getInput) (*service.ConceptView, *service.SectionView, []service.OutlineEntry, *gomcp.CallToolResult, error) {
	if in.Outline {
		v, sec, outline, err := s.svc.ConceptOutline(ctx, tok, in.Bundle, in.Path, in.Section, in.Version)
		readFound(ctx, v)
		return v, sec, outline, s.readFailure(ctx, in, sec, err), err
	}
	if notBlank(in.Section) {
		v, sec, err := s.svc.ConceptSection(ctx, tok, in.Bundle, in.Path, in.Section, in.Version)
		readFound(ctx, v)
		return v, sec, nil, s.readFailure(ctx, in, sec, err), err
	}
	if in.Version > 0 {
		v, err := s.svc.ConceptAtVersion(ctx, tok, in.Bundle, in.Path, in.Version)
		readFound(ctx, v)
		return v, nil, nil, s.readFailure(ctx, in, nil, err), err
	}
	v, err := s.svc.GetConcept(ctx, tok, in.Bundle, in.Path)
	readFound(ctx, v)
	return v, nil, nil, s.readFailure(ctx, in, nil, err), err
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
	if errs := s.lintErrors(in.Path, in.Content); len(errs) > 0 {
		return s.lintRefusal(service.NormalizePath(in.Path), errs, 0, 0), out, nil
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
	var where string // the first item the linter refuses, as itemRefusal words an item
	switch {
	case in.Path != "" || in.Content != "" || in.ExpectedVersion != nil:
		return invalid("memory_store", "items takes the list alone: a concept's path, content and expected_version go in its item"), out, nil
	case len(in.Items) == 0 || len(in.Items) > maxStoreItems:
		return invalid("memory_store", "items takes 1 to %d concepts, not %d", maxStoreItems, len(in.Items)), out, nil
	}
	// The first item the linter answers with an error refuses the list; the errors of the items after it
	// are counted in the refusal and never printed.
	var firstErrs []okf.Finding
	elsewhere, elsewhereN := 0, 0
	list := make([]service.ConceptWrite, 0, len(in.Items))
	for i := range in.Items {
		it := &in.Items[i]
		opts, err := writeOptions(it.ExpectedVersion)
		if err != nil {
			return invalid("memory_store", "item %d of %d (%s): %v", i+1, len(in.Items), it.Path, err), out, nil
		}
		if errs := s.lintErrors(it.Path, it.Content); len(errs) > 0 {
			if firstErrs == nil {
				firstErrs = errs
				where = fmt.Sprintf("item %d of %d (%s)", i+1, len(in.Items), service.NormalizePath(it.Path))
			} else {
				elsewhere, elsewhereN = elsewhere+len(errs), elsewhereN+1
			}
		}
		list = append(list, service.ConceptWrite{Path: it.Path, Content: it.Content, Opts: opts})
	}
	if firstErrs != nil {
		return s.lintRefusal(where, firstErrs, elsewhere, elsewhereN), out, nil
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
			out.Stored[i].Warning = nil // the warning is the mirror's: it goes with the hits it was read from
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
		st.Near, st.Warning = s.storeNear(ctx, tok, v)
	}
	return st
}

func (s *Server) deprecate(ctx context.Context, req *gomcp.CallToolRequest, in deprecateInput) (*gomcp.CallToolResult, deprecateOutput, error) { //nolint:gocritic // the SDK's handler takes the input by value
	var out deprecateOutput
	tok, res := s.require(ctx, store.ScopeWrite)
	if res != nil {
		return res, out, nil
	}
	keys := suppliedOf(req)
	if res := deprecateFormRefused(keys); res != nil {
		return res, out, nil
	}
	if !keys["path"] {
		return s.deprecateByFilter(ctx, tok, &in)
	}
	opts, err := writeOptions(in.ExpectedVersion)
	if err != nil {
		return invalid("memory_deprecate", "%v", err), out, nil
	}
	v, err := s.svc.DeprecateConcept(ctx, tok, in.Bundle, in.Path, in.SupersededBy, opts...)
	if err != nil {
		return orFail(s.notFound(ctx, "memory_deprecate", in.Bundle, in.Path, "memory_search or memory_list shows the paths of "+in.Bundle, err), "memory_deprecate", s.conflict(in.Path, err)), out, nil
	}
	out = deprecateOutput{Bundle: v.Bundle, deprecateOneOutput: &deprecateOneOutput{Path: v.Path, Status: v.Status, SupersededBy: v.SupersededBy, Version: v.Version, Changed: v.Changed}}
	return nil, out, nil
}

// suppliedOf names the arguments a call carries, whatever their values: a form is told by presence — the arguments
// as they were sent, read before anything else. Arguments that cannot be read name none: the call is then the
// filter form without a filter, refused before any write.
func suppliedOf(req *gomcp.CallToolRequest) map[string]bool {
	keys := map[string]bool{}
	if req == nil || req.Params == nil {
		return keys
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(req.Params.Arguments, &raw) != nil {
		return keys
	}
	for name := range raw {
		keys[name] = true
	}
	return keys
}

// deprecateFormRefused says whether a call is neither of the tool's forms, by the keys it supplies and never by
// their values: a concept's path with any argument of the filter or with confirm — true or false —, or the filter
// with a replacement or a version, one concept's alone, an empty string as much as a name. Each is refused before
// anything is read, naming no value. A filter argument whose value narrows nothing is read by the service as no
// filter, and refused there before the listing.
func deprecateFormRefused(keys map[string]bool) *gomcp.CallToolResult {
	if keys["path"] {
		for _, name := range deprecateChoosing {
			if keys[name] {
				return invalid("memory_deprecate", "path takes no filter argument: name one concept, or a filter without a path")
			}
		}
		if keys["confirm"] {
			return invalid("memory_deprecate", "confirm goes with a filter; one concept is deprecated as it is named")
		}
		return nil
	}
	if keys["superseded_by"] || keys["expected_version"] {
		return invalid("memory_deprecate", "a replacement is one concept's; the version is read as each concept stands")
	}
	return nil
}

// deprecateFilter is the filter form's choosing arguments as memory_search's input spells them, so the one reading
// of the search's bounds — searchQuery — reads them: every bound asked again, as the schema enforces none.
func deprecateFilter(in *deprecateInput) searchInput {
	return searchInput{Bundle: in.Bundle, Type: in.Type, Tags: in.Tags, TagsMatch: in.TagsMatch, PathPrefix: in.PathPrefix, Stale: in.Stale,
		CreatedAfter: in.CreatedAfter, CreatedBefore: in.CreatedBefore, UpdatedAfter: in.UpdatedAfter, UpdatedBefore: in.UpdatedBefore,
		ExcludePathPrefixes: in.ExcludePrefixes, Source: in.Source, GeneratedAfter: in.GeneratedAfter, GeneratedBefore: in.GeneratedBefore, Where: in.Where}
}

// deprecateByFilter is the filter form: a dry run, or the confirm's sequence of writes, through the service; the
// refusals are the service's, in its own words. Both answers fit the byte budget on paths — the longest prefix
// whose whole answer fits: the dry run keeps the count, the cap and truncated, true when a path was dropped by the
// twenty or by the budget; the confirm keeps deprecated, already and stopped.
func (s *Server) deprecateByFilter(ctx context.Context, tok *store.Token, in *deprecateInput) (*gomcp.CallToolResult, deprecateOutput, error) {
	var out deprecateOutput
	f := deprecateFilter(in)
	q, res := searchQuery("memory_deprecate", &f, 0)
	if res != nil {
		return res, out, nil
	}
	r, err := s.svc.DeprecateMany(ctx, tok, q, in.Confirm)
	if err != nil {
		return fail("memory_deprecate", err), out, nil
	}
	paths := r.Paths
	if paths == nil {
		paths = []string{}
	}
	out.Bundle = r.Bundle
	if !in.Confirm {
		truncated := true
		kept := fitRows(s, paths, func(rows []string) any {
			return deprecateOutput{Bundle: r.Bundle, Count: &r.Count, Paths: &rows, Truncated: &truncated, Cap: &r.Cap}
		})
		cut := r.Truncated || len(kept) < len(paths)
		out.Count, out.Paths, out.Truncated, out.Cap = &r.Count, &kept, &cut, &r.Cap
		return nil, out, nil
	}
	kept := fitRows(s, paths, func(rows []string) any {
		return deprecateOutput{Bundle: r.Bundle, Deprecated: &r.Deprecated, Already: &r.Already, Paths: &rows, Stopped: r.Stopped}
	})
	out.Deprecated, out.Already, out.Paths, out.Stopped = &r.Deprecated, &r.Already, &kept, r.Stopped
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

// move renames a concept by the service's door, which writes every audit row itself: the tool adds none. The old
// path not there is as an unknown one; a version conflict is worded as every write's — the target standing with
// another content as a creation refused; every other refusal is the service's own words: a path that is not a
// concept's, a Task, a document naming the concept by a field a move does not rewrite. A run that stopped after it
// changed something is the service's error too, and the same call again takes the move up.
func (s *Server) move(ctx context.Context, _ *gomcp.CallToolRequest, in moveInput) (*gomcp.CallToolResult, moveOutput, error) {
	var out moveOutput
	tok, res := s.require(ctx, store.ScopeWrite)
	if res != nil {
		return res, out, nil
	}
	opts, err := writeOptions(in.ExpectedVersion)
	if err != nil {
		return invalid("memory_move", "%v", err), out, nil
	}
	r, err := s.svc.MoveConcept(ctx, tok, in.Bundle, in.Path, in.To, opts...)
	if err != nil {
		if res := s.notFound(ctx, "memory_move", in.Bundle, in.Path, "memory_search or memory_list shows the paths of "+in.Bundle, err); res != nil {
			return res, out, nil
		}
		return fail("memory_move", s.moveConflict(in.Path, in.To, err)), out, nil
	}
	out = moveOutput{Bundle: r.Bundle, From: r.From, To: r.To, Version: r.Version, Relinked: r.Relinked}
	out.Lint = s.lintCounts(&service.ConceptView{Path: r.To, Content: r.Content})
	return nil, out, nil
}

// moveConflict words a move's two version conflicts: the old path's as every write's, and the target's — the
// target stands with another content, and memory_get reads it before another path is chosen. Any other error is
// answered as it is.
func (s *Server) moveConflict(from, to string, err error) error {
	conflict, ok := errors.AsType[*store.VersionConflictError](err)
	if !ok {
		return err
	}
	if conflict.MustNotExist {
		return fmt.Errorf("the target %s stands, at version %d; memory_get reads it — name another path", service.NormalizePath(to), conflict.Stored)
	}
	return s.conflict(from, err)
}

// merge joins two documents by the service's door, which writes every audit row itself: the tool adds none. A path
// not there is as an unknown one — the one the service names, read again; a version conflict is worded as every write's;
// every other refusal is the service's own words: a path that is not a concept's, a Task as either side, a document
// naming the dropped concept by a field a merge does not rewrite. A run that stopped after it changed something is the
// service's error too, and the same call again takes the merge up.
func (s *Server) merge(ctx context.Context, _ *gomcp.CallToolRequest, in mergeInput) (*gomcp.CallToolResult, mergeOutput, error) {
	var out mergeOutput
	tok, res := s.require(ctx, store.ScopeWrite)
	if res != nil {
		return res, out, nil
	}
	opts, err := writeOptions(in.ExpectedVersion)
	if err != nil {
		return invalid("memory_merge", "%v", err), out, nil
	}
	r, err := s.svc.MergeConcept(ctx, tok, in.Bundle, in.Keep, in.Drop, opts...)
	if err != nil {
		if res := s.mergeNotFound(ctx, in, err); res != nil {
			return res, out, nil
		}
		return fail("memory_merge", s.conflict(service.NormalizePath(in.Keep), err)), out, nil
	}
	out = mergeOutput{Bundle: r.Bundle, Keep: r.Keep, Drop: r.Drop, Version: r.Version, Sections: r.Sections, Standing: r.Standing, Relinked: r.Relinked}
	if out.Standing == nil {
		out.Standing = []string{}
	}
	out.Lint = s.lintCounts(&service.ConceptView{Path: r.Keep, Content: r.Content})
	return nil, out, nil
}

// mergeNotFound words a merge's not-found: the dropped path is read again when the service's error is a not-found, so
// the path that is not there is the one named — the kept one when both stand. Any other error answers nil.
func (s *Server) mergeNotFound(ctx context.Context, in mergeInput, err error) *gomcp.CallToolResult {
	if !errors.Is(err, store.ErrNotFound) {
		return nil
	}
	missing := in.Keep
	if _, readErr := s.svc.GetConcept(ctx, s.token(ctx), in.Bundle, in.Drop); readErr != nil && errors.Is(readErr, store.ErrNotFound) {
		missing = in.Drop
	}
	return s.notFound(ctx, "memory_merge", in.Bundle, missing, "memory_search or memory_list shows the paths of "+in.Bundle, err)
}

// edit replaces, appends, deletes, renames — or substitutes a text inside — one section, moves its block up,
// down or under another parent, or sets or clears one key of the frontmatter. The combinations the schema cannot refuse are refused here, before anything is read.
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
	ed := &service.Edit{
		Section: in.Section, Content: in.Content, Append: in.Append, Delete: in.Delete, Rename: in.Rename,
		Find: in.Find, ReplaceWith: in.ReplaceWith, All: in.All, Set: in.Set, Clear: in.Clear,
		Move: in.Move, Under: in.Under,
	}
	v, _, err := s.svc.EditConcept(ctx, tok, in.Bundle, in.Path, ed, opts...)
	if res := s.editFailure(ctx, &in, err); res != nil {
		return res, out, nil
	}
	out = editOutput{Bundle: v.Bundle, Path: v.Path, Version: v.Version, Changed: v.Changed, Replaced: ed.Replaced, Key: ed.Key, Renamed: ed.Renamed}
	out.Lint = s.lintCounts(v)
	out.Op = editOperation(&in)
	return nil, out, nil
}

// notBlank says whether a string says something: not empty, not spaces only.
func notBlank(s string) bool { return strings.TrimSpace(s) != "" }

// refuseEdit is the answer to an edit the schema cannot refuse — two operations at once, or text
// where there must be none and none where there must be text; nil for an edit that says one thing.
func refuseEdit(in *editInput) *gomcp.CallToolResult {
	if in.moveOp() {
		return refuseEditMove(in)
	}
	if in.frontmatterOp() {
		return refuseEditFrontmatter(in)
	}
	if res := refuseEditOps(in); res != nil {
		return res
	}
	if in.Find != "" {
		return refuseEditFind(in)
	}
	if in.All {
		return invalid("memory_edit", "capsa: invalid section: all replaces every occurrence of a text: name it in find")
	}
	return refuseEditText(in)
}

// frontmatterOp says whether the call carries the frontmatter's operation: a set or a clear.
func (in *editInput) frontmatterOp() bool { return in.Set != nil || in.Clear != "" }

// moveOp says whether the call carries a move: a move or a new parent.
func (in *editInput) moveOp() bool { return in.Move != "" || in.Under != "" }

// refuseEditMove refuses a move the schema cannot refuse — the texts are the service's, so one call answers
// alike on every door: a move without its section, a move that is not one of the three, a new parent beside up
// or down and none beside under, and a move beside the argument of another operation. Nothing is read first.
func refuseEditMove(in *editInput) *gomcp.CallToolResult {
	switch {
	case !notBlank(in.Section):
		return invalid("memory_edit", "capsa: invalid section: a move needs the section's heading in section")
	case in.Move == "":
		return invalid("memory_edit", `capsa: invalid section: under names the parent of move "under": name move`)
	case in.Move != "up" && in.Move != "down" && in.Move != "under":
		return invalid("memory_edit", "capsa: invalid section: move is up, down or under")
	case in.Move != "under" && strings.TrimSpace(in.Under) != "":
		return invalid("memory_edit", `capsa: invalid section: up and down take no under — it names the parent of move "under"`)
	case in.Move == "under" && strings.TrimSpace(in.Under) == "":
		return invalid("memory_edit", `capsa: invalid section: move "under" needs the new parent's heading in under`)
	case notBlank(in.Content) || in.Append || in.Delete || notBlank(in.Rename) || in.Find != "" || in.ReplaceWith != nil || in.All || in.Set != nil || in.Clear != "":
		return invalid("memory_edit", "capsa: invalid section: a move takes no content, append, delete, rename, find, replace_with, set or clear")
	}
	return nil
}

// refuseEditFrontmatter refuses a set or a clear the schema cannot refuse — set and clear together, beside the
// text or the flag of a section's operation, a set with no key or with two, a key that is not a plain name and a
// value of more than one line. The texts are the service's, so one call answers alike on every door, and a value
// is echoed nowhere; a key is named only when its quoted form is short: the answer stays inside the byte budget. The
// model's keys and a key the frontmatter lacks are read first: the service refuses them.
func refuseEditFrontmatter(in *editInput) *gomcp.CallToolResult {
	switch {
	case notBlank(in.Clear) && in.Set != nil:
		return invalid("memory_edit", "capsa: invalid section: set and clear take one key each, not both")
	case notBlank(in.Section) || notBlank(in.Content) || in.Append || in.Delete || notBlank(in.Rename) || in.Find != "" || in.ReplaceWith != nil || in.All:
		return invalid("memory_edit", "capsa: invalid section: set or clear changes one key of the frontmatter: it takes no section, content, append, delete, rename, find, replace_with or all")
	case in.Set != nil && len(in.Set) != 1:
		return invalid("memory_edit", "capsa: invalid section: set takes exactly one key of the frontmatter")
	}
	key, value := in.Clear, ""
	if in.Set != nil {
		for k, v := range in.Set {
			key, value = k, v
		}
	}
	if !isPlainKey(key) {
		named := ""
		if quoted := strconv.Quote(key); key != "" && len(quoted) <= maxKeyBytes {
			named = " — " + quoted + " is not one"
		}
		return invalid("memory_edit", "capsa: invalid section: %s%s", plainKeyRule, named)
	}
	if strings.ContainsAny(value, lineBreaks) {
		return invalid("memory_edit", "capsa: invalid section: the value of %s is one line, as you write it; a block is memory_store's", key)
	}
	return nil
}

// maxKeyBytes, plainKeyRule, lineBreaks and isPlainKey are the service's checkFrontmatter's, word for word: the
// bound of a key of the frontmatter, the rule a refusal names, the characters YAML reads as a line break, and the
// plain name a key is — not empty, at most 256 characters, ASCII letters, digits, `_`, `-` and `.` alone, its
// first a letter, a digit or `_`.
const (
	maxKeyBytes  = 256
	plainKeyRule = "a key of the frontmatter is a plain name: letters, digits, underscore, hyphen and dot, its first a letter, a digit or an underscore, at most 256 characters"
	lineBreaks   = "\r\n\u0085\u2028\u2029"
)

func isPlainKey(key string) bool {
	if key == "" || len(key) > maxKeyBytes {
		return false
	}
	for i := range len(key) {
		word := key[i] >= 'a' && key[i] <= 'z' || key[i] >= 'A' && key[i] <= 'Z' || key[i] >= '0' && key[i] <= '9' || key[i] == '_'
		if !word && (key[i] != '-' && key[i] != '.' || i == 0) {
			return false
		}
	}
	return true
}

// refuseEditFind refuses a substitute the schema cannot refuse — the texts are the service's, so one call answers
// alike on every door: find beside the text or the flag of another operation, find without its replacement, and a
// replacement that is the text itself. Nothing is read first.
func refuseEditFind(in *editInput) *gomcp.CallToolResult {
	switch {
	case in.Append || in.Delete || notBlank(in.Content) || notBlank(in.Rename):
		return invalid("memory_edit", "capsa: invalid section: find replaces a text inside the section: it takes replace_with, not content, append, delete or rename")
	case in.ReplaceWith == nil:
		return invalid("memory_edit", "capsa: invalid section: find needs replace_with — an empty string removes the text, an absent key is no edit")
	case *in.ReplaceWith == in.Find:
		return invalid("memory_edit", "capsa: invalid section: the replacement is the text itself")
	}
	return nil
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
		if in.frontmatterOp() {
			return invalid("memory_edit", "%s is a task: its frontmatter is written by the task tools (task_update; task_create), not memory_edit", in.Path)
		}
		return invalid("memory_edit", "%s is a task: its body is written by the task tools (task_update; task_create), not memory_edit", in.Path)
	case errors.Is(err, store.ErrNotFound):
		return s.notFound(ctx, "memory_edit", in.Bundle, in.Path, "memory_search or memory_list shows the paths of "+in.Bundle, err)
	case err != nil:
		return fail("memory_edit", s.conflict(in.Path, err))
	}
	return nil
}

// editOperation names what the edit did, for the answer: an append, a
// delete, a rename, a substitute, a frontmatter operation, a move — and a replace, which carries no flag of its own.
func editOperation(in *editInput) string {
	switch {
	case in.moveOp():
		return "move"
	case in.frontmatterOp():
		return "frontmatter"
	case in.Append:
		return "append"
	case in.Delete:
		return "delete"
	case notBlank(in.Rename):
		return "rename"
	case in.Find != "":
		return "substitute"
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

// lintErrors is what the linter refuses a write for: the findings of the severity error in a content as it
// would be stored, by the rules of one file — read as the counts of a stored write read them. Nil when
// there is none: a warning and an info cost a write nothing.
func (s *Server) lintErrors(path, content string) []okf.Finding {
	var errs []okf.Finding
	for _, f := range s.svc.LintContent(path, content, okf.LintOptions{}) {
		if f.Severity == okf.SeverityError {
			errs = append(errs, f)
		}
	}
	return errs
}

// lintRefusal is the answer to a content the linter answers with an error: nothing is written. where is
// the path, or an item of a list as itemRefusal words one. The text says the count of the errors, then
// the findings — each its id, its line and its sentence — as many as the byte budget holds; the rest are
// counted, with the errors the list's other items carry (elsewhere in elsewhereN items), which are
// never printed. A sentence is the linter's own: it may name a key or a heading, never the content.
func (s *Server) lintRefusal(where string, findings []okf.Finding, elsewhere, elsewhereN int) *gomcp.CallToolResult {
	answer := func(shown []okf.Finding) *gomcp.CallToolResult {
		text := fmt.Sprintf("%s: %d error%s of the linter, nothing stored", where, len(findings), plural(len(findings)))
		if parts := findingLines(shown); len(parts) > 0 {
			text += ": " + strings.Join(parts, "; ")
		}
		if more := len(findings) - len(shown); more > 0 {
			text += fmt.Sprintf(" (and %d more)", more)
		}
		if elsewhere > 0 {
			text += fmt.Sprintf("; %d error%s in %d other item%s, not printed", elsewhere, plural(elsewhere), elsewhereN, plural(elsewhereN))
		}
		return invalid("memory_store", "%s", text)
	}
	return answer(fitRows(s, findings, func(rows []okf.Finding) any { return answer(rows) }))
}

// findingLines is the findings as a refusal prints them: the rule's id, its line (the file as a whole
// has none), and its sentence.
func findingLines(findings []okf.Finding) []string {
	lines := make([]string, 0, len(findings))
	for _, f := range findings {
		line := f.Rule
		if f.Line > 0 {
			line += fmt.Sprintf(" line %d", f.Line)
		}
		lines = append(lines, line+": "+f.Message)
	}
	return lines
}

// plural is "" for one and "s" for any other count.
func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
