package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/searchshape"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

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
	// Force asks for the file again although this token read this version inside the window: the answer
	// is the file, never the unchanged marker.
	Force bool `json:"force"`
	// Outline asks for the headings in the place of the content — the file's, or of the section
	// named. It takes neither offset nor limit.
	Outline bool `json:"outline"`
	// Paths is several documents of the one bundle in one call, standing for Path: the answer is a
	// list, one entry per path, each what one call with Path answers — under the batch's envelope when keys
	// names nothing: no type, trust_tier, tags or reads. It takes neither offset nor
	// limit, and is not asked with Sections.
	Paths []string `json:"paths"`
	// Sections is several headings of the one Path in one call, standing for Section: the same list,
	// one entry per heading, each what one call with Path and Section answers.
	Sections []string `json:"sections"`
	// Items is a mixed batch in one call: up to maxGetItems of a path with the window one call asks of it
	// — a heading, and offset and limit within the file or the heading — standing for Path. The same
	// list, each entry what one call with that path, section, offset and limit answers.
	Items []getItem `json:"items"`
	// Frontmatter says whether the content carries the file's frontmatter block: absent or true — the file as
	// it stands; false — the body alone. A section's text and an outline have none: the flag changes nothing there.
	Frontmatter *bool `json:"frontmatter"`
	// Keys names the keys of the answer that stay, as the search's fields name a hit's; path, status and
	// version always stay, and the content with them. Empty: every key — or, with Frontmatter false, the thin
	// form: those three and title.
	Keys []string `json:"keys"`
	// Prefix stands for path: the whole files under a path prefix, in path order, a page of the byte
	// budget — the stream a folder is read by. Cursor continues it: the previous page's next_cursor.
	// IncludeDeprecated says whether deprecated concepts — and tasks, never current knowledge — are
	// in the stream.
	Prefix            string `json:"prefix"`
	Cursor            string `json:"cursor"`
	IncludeDeprecated bool   `json:"include_deprecated"`
}

// bodyOnly says whether the call asks for the body alone: frontmatter false.
func (in *getInput) bodyOnly() bool { return in.Frontmatter != nil && !*in.Frontmatter }

// readKeys are the keys a read adds to a concept whatever keys names: the content, and those that say what
// the read did — a window, a version, an outline, a cut.
var readKeys = []string{"content", "truncated", "next_offset", "content_bytes", "section", "next_section", "latest_version", "current",
	"near_pending", "neighbors_total", "outline", "outline_total"}

// alwaysKeys are the keys a projected answer keeps whatever keys names: the rules of the version and of a
// lease read them.
var alwaysKeys = []string{fieldPath, fieldStatus, fieldVersion}

// batchKeys are the keys an entry of a list answers only when keys names them: a batch's envelope is
// thin by default — the type, the tier and the tags were in the hit that named the path, and the reads
// are a key to curate by. path, status and version stay always.
var batchKeys = []string{fieldType, "trust_tier", fieldTags, fieldReads}

// projection is the keys that stay in a document's answer: nil — every key, as the default answers it; else
// the read's own keys, path, status and version, and those Keys names — with title alone when Frontmatter is
// false and Keys is empty: the thin form, which thin says — there truncated stands only when it is true. An
// entry of a list with neither keeps every key but batchKeys.
func (in *getInput) projection(many bool) (keep map[string]bool, thin bool) {
	if len(in.Keys) == 0 && !in.bodyOnly() {
		if !many {
			return nil, false
		}
		keep = projection(conceptKeys)
		for _, key := range batchKeys {
			delete(keep, key)
		}
		return keep, false
	}
	keep = projection(slices.Concat(alwaysKeys, readKeys, in.Keys))
	if thin = in.bodyOnly() && len(in.Keys) == 0; thin {
		keep[fieldTitle] = true
	}
	return keep, thin
}

// keysRefused is the answer to keys the schema could not refuse: an empty list, or a name that is no key of a
// read's answer.
func (in *getInput) keysRefused() *gomcp.CallToolResult {
	if in.Keys != nil && len(in.Keys) == 0 {
		return invalid("memory_get", "an empty keys keeps nothing: name at least one key")
	}
	for _, key := range in.Keys {
		if !slices.Contains(namedKeys, key) {
			return invalid("memory_get", "keys: %q is no key of a read's answer", key)
		}
	}
	return nil
}

// namedKeys are what the argument keys may name: a read's answer's keys that stand for the concept — the
// search's fields spell the shared ones the same — the schema's enum and what a projection may keep beyond the
// read's own.
var namedKeys = []string{"bundle", fieldPath, fieldType, fieldTitle, "description", fieldStatus, "trust_tier", "stale", "stale_after",
	"superseded_by", fieldVersion, fieldTags, "neighbors", fieldReads, "near"}

// getItem is one entry of items: a path, the heading of a section of it, and the window of its content.
// It is spelled in an answer too, under next_items: the items a call goes on with, as they were asked.
type getItem struct {
	Path    string `json:"path"`
	Section string `json:"section,omitzero"`
	Offset  int    `json:"offset,omitzero"`
	Limit   int    `json:"limit,omitzero"`
}

// maxGetPaths, maxGetSections and maxGetItems bound the lists memory_get takes in one call: a longer
// one is refused.
const (
	maxGetPaths    = 20
	maxGetSections = 20
	maxGetItems    = 20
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
	// Unchanged says the file is not in the answer: this token read this version inside the window
	// (CAPSA_MCP_UNCHANGED_MIN) and did not ask for it again with force; ReadAt is when it was read and
	// ContentBytes what it weighs. The marker stands alone: no other key is written with it.
	Unchanged bool       `json:"unchanged,omitzero"`
	ReadAt    *time.Time `json:"read_at,omitzero"`
	// keep names the keys that stay when keys projects the answer, nil for every key; thin says the thin form
	// of frontmatter false, where truncated stands only when it is true. Neither is a key.
	keep map[string]bool
	thin bool
}

// conceptBody is conceptOutput as its type declares it, without the projection: what a concept is marshaled
// as before any key is chosen.
type conceptBody conceptOutput

// conceptKeys are a concept's keys as the type declares them, in its order: what a projection may keep and
// the order it writes them in.
var conceptKeys = []string{"bundle", fieldPath, fieldType, fieldTitle, "description", fieldTags, fieldStatus, "trust_tier", "stale",
	"stale_after", "superseded_by", fieldVersion, "content", "neighbors", fieldReads, "near", "near_pending", "truncated",
	"next_offset", "content_bytes", "section", "next_section", "latest_version", "current", "neighbors_total", "outline", "outline_total", "unchanged", "read_at"}

// kept is the keys the concept is written with: every one when nothing projects it; else those keep names — and
// in the thin form truncated only when it is true, as next_offset and content_bytes stand only when they say
// something.
func (c *conceptOutput) kept() map[string]bool {
	if c.keep == nil || !c.thin || c.Truncated {
		return c.keep
	}
	keep := maps.Clone(c.keep)
	delete(keep, "truncated")
	return keep
}

// MarshalJSON is the whole concept, or only the keys that stay.
func (c conceptOutput) MarshalJSON() ([]byte, error) { //nolint:gocritic // a value receiver: json.Marshal must find it on a value
	return project(conceptBody(c), conceptKeys, c.kept())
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
	// NextItems stands beside Dropped for items alone: the entries the byte budget left out, as they
	// were asked, in their order — the items of the call that goes on. Absent when every entry stands.
	NextItems []getItem `json:"next_items,omitzero"`
	// NextCursor is where a folder's page goes on — the prefix's stream alone — and HasMore says the
	// folder goes on: concepts stand after the last document answered. Absent on a last page; a
	// prefix with nothing under it answers an empty documents and neither.
	NextCursor string `json:"next_cursor,omitzero"`
	HasMore    bool   `json:"has_more,omitzero"`
}

// getBody is getOutput without the projection, as its type declares it.
type getBody struct {
	conceptBody
	Documents    []documentOutput `json:"documents,omitzero"`
	Dropped      int              `json:"dropped,omitzero"`
	DroppedPaths []string         `json:"dropped_paths,omitzero"`
	NextItems    []getItem        `json:"next_items,omitzero"`
	NextCursor   string           `json:"next_cursor,omitzero"`
	HasMore      bool             `json:"has_more,omitzero"`
}

// getKeys are the answer's keys: the concept's, then the list's own.
var getKeys = slices.Concat(conceptKeys, []string{"documents", "dropped", "dropped_paths", "next_items", "next_cursor", "has_more"})

// MarshalJSON is the whole answer, or — for one document under keys — only the keys that stay. The method is
// the type's own, not the embedded concept's: a list answers its documents and its dropped keys whatever a
// document keeps.
func (o getOutput) MarshalJSON() ([]byte, error) { //nolint:gocritic // a value receiver: json.Marshal must find it on a value
	if o.Unchanged {
		return json.Marshal(unchangedMarker{Bundle: o.Bundle, Path: o.Path, Version: o.Version, Unchanged: true, ReadAt: *o.ReadAt, ContentBytes: o.ContentBytes}) //nolint:wrapcheck // the marshaller's own error of a value the answer holds
	}
	return project(getBody{conceptBody: conceptBody(o.conceptOutput), Documents: o.Documents, Dropped: o.Dropped, DroppedPaths: o.DroppedPaths,
		NextItems: o.NextItems, NextCursor: o.NextCursor, HasMore: o.HasMore}, getKeys, o.kept())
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

// documentBody is documentOutput without the projection, as its type declares it.
type documentBody struct {
	*conceptBody
	Bundle  string `json:"bundle"`
	Path    string `json:"path"`
	Section string `json:"section,omitzero"`
	Error   string `json:"error,omitzero"`
}

// documentKeys are an entry's keys as a projection writes them: the concept's under its name and path, then
// the list's own — error alone, section being a key of the concept. Unprojected, an entry is written as its
// type declares it.
var documentKeys = slices.Concat([]string{"bundle", fieldPath}, slices.DeleteFunc(slices.Clone(conceptKeys),
	func(key string) bool { return key == "bundle" || key == fieldPath }), []string{"error"})

// MarshalJSON is the whole entry, or only the keys that stay — the concept's under its name and path.
func (d documentOutput) MarshalJSON() ([]byte, error) {
	body, keep := documentBody{Bundle: d.Bundle, Path: d.Path, Section: d.Section, Error: d.Error}, map[string]bool(nil)
	if d.conceptOutput != nil {
		body.conceptBody, keep = (*conceptBody)(d.conceptOutput), d.kept()
	}
	return project(body, documentKeys, keep)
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

// get reads one document, or several when paths or sections are asked — each through the one reader of a
// document, each entry what one call answers, the list held by the byte budget in the order asked — or a
// folder, when a prefix is: getFolder.
func (s *Server) get(ctx context.Context, _ *gomcp.CallToolRequest, in getInput) (*gomcp.CallToolResult, getOutput, error) { //nolint:gocritic // the SDK's handler takes the input by value
	var out getOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	in.Inspect = in.Inspect || inspected(ctx) // a transport of a measurement's: every call is a look
	if in.Inspect {
		markUnjournaled(ctx) // after the scope's gate: its refusal is a row, an inspected call leaves none
	}
	if res := in.listRefused(); res != nil {
		return res, out, nil
	}
	if res := in.keysRefused(); res != nil {
		return res, out, nil
	}
	if in.Section != "" && !notBlank(in.Section) {
		return invalid("memory_get", "section is a heading of the file, as it is written"), out, nil
	}
	if in.Outline && (in.Offset > 0 || in.Limit > 0) {
		return invalid("memory_get", "outline takes neither offset nor limit: the headings under one section are asked with section"), out, nil
	}
	if in.Force && (in.Path == "" || !in.wholeFile()) {
		return invalid("memory_get", "force stands with path alone, the whole file as it stands: it takes none of section, outline, offset, limit, version, near, frontmatter, keys or inspect"), out, nil
	}
	if len(in.Paths) > 0 || len(in.Sections) > 0 || len(in.Items) > 0 {
		list, res := s.getMany(ctx, tok, &in)
		return res, list, nil
	}
	if in.Prefix != "" {
		folder, res := s.getFolder(ctx, tok, &in)
		return res, folder, nil
	}
	d, res, _ := s.readDocument(ctx, tok, &in, false)
	if res != nil {
		return res, out, nil
	}
	// Every check is made and the call is answered: its opening is counted here and nowhere earlier,
	// so an offset past the end and a failed near pass count nothing. An inspected call counts none:
	// its reads are answered as they stand.
	if marker, ok := s.unchangedAnswer(tok, &in, d); ok {
		return nil, marker, nil
	}
	s.countRead(ctx, &in, d)
	s.rememberRead(tok, &in, d)
	out.conceptOutput = answer(s, s.opts.MaxResultBytes, d)
	return nil, out, nil
}

// listRefused is the answer to the arguments of a list the schema could not refuse: paths with path,
// paths with section, sections with section, the two lists together, offset or limit with either, sections
// without a path, items with any of the other ways of naming a document, an item's window asked of an
// outline,
// a call that names no document — neither path nor paths, an empty path among them, refused before
// any read —, a list over its bound, an empty list and an empty or blank name in one. Nil when the
// arguments stand.
func (in *getInput) listRefused() *gomcp.CallToolResult {
	switch {
	case in.Prefix != "" && !notBlank(in.Prefix):
		return invalid("memory_get", "prefix is a path prefix, as notes/ or runbooks")
	case in.Prefix != "" && (in.Path != "" || len(in.Paths) > 0 || len(in.Sections) > 0 || len(in.Items) > 0):
		return invalid("memory_get", "prefix stands for path and paths: ask the one or the other")
	case in.Prefix != "" && (in.Section != "" || in.Near || in.Outline || in.Version > 0 || in.Offset > 0 || in.Limit > 0):
		return invalid("memory_get", "prefix answers whole files: it takes neither section, near, outline, version, offset nor limit")
	case in.Cursor != "" && in.Prefix == "":
		return invalid("memory_get", "cursor continues the page a prefix answered: name that prefix beside it")
	case len(in.Paths) > 0 && in.Path != "":
		return invalid("memory_get", "paths stands for path: ask the one or the other")
	case len(in.Paths) > 0 && in.Section != "":
		return invalid("memory_get", "section is asked with path alone: paths answer whole documents; sections of one document are asked with sections")
	case len(in.Sections) > 0 && in.Section != "":
		return invalid("memory_get", "sections stands for section: ask the one or the other")
	case len(in.Paths) > 0 && len(in.Sections) > 0:
		return invalid("memory_get", "paths and sections are asked one at a time")
	case len(in.Items) > 0 && (in.Path != "" || len(in.Paths) > 0 || len(in.Sections) > 0):
		return invalid("memory_get", "items stands for path and paths: ask the one or the other")
	case len(in.Items) > 0 && in.Section != "":
		return invalid("memory_get", "section is asked inside an item: name the item's path and section together")
	case len(in.Paths) > maxGetPaths:
		return invalid("memory_get", "at most %d paths in one call; ask the rest in another", maxGetPaths)
	case len(in.Sections) > maxGetSections:
		return invalid("memory_get", "at most %d sections in one call; ask the rest in another", maxGetSections)
	case len(in.Items) > maxGetItems:
		return invalid("memory_get", "at most %d items in one call; ask the rest in another", maxGetItems)
	case (in.Offset > 0 || in.Limit > 0) && (len(in.Paths) > 0 || len(in.Sections) > 0):
		return invalid("memory_get", "offset and limit are the window of one document: ask it with path alone")
	case (in.Offset > 0 || in.Limit > 0) && len(in.Items) > 0:
		return invalid("memory_get", "offset and limit are the window of one item: ask them inside the item")
	case len(in.Sections) > 0 && in.Path == "":
		return invalid("memory_get", "sections are headings of one document: name it in path")
	case in.Path == "" && len(in.Paths) == 0 && len(in.Items) == 0 && in.Prefix == "":
		return invalid("memory_get", "path, paths, items or prefix names the document: ask one of them")
	case in.Outline && in.itemWindow():
		return invalid("memory_get", "outline takes neither offset nor limit: the headings under one section are asked with section")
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
	if in.Items != nil && len(in.Items) == 0 {
		return invalid("memory_get", "an empty items names nothing")
	}
	for _, it := range in.Items {
		if !notBlank(it.Path) || (it.Section != "" && !notBlank(it.Section)) {
			return invalid("memory_get", "an item names a path, and a section that is not blank")
		}
	}
	return nil
}

// itemWindow says whether an item asks a window of its content: an offset or a limit.
func (in *getInput) itemWindow() bool {
	for _, it := range in.Items {
		if it.Offset > 0 || it.Limit > 0 {
			return true
		}
	}
	return false
}

// getAsk is one entry a list asks for: a path, a heading of the one path when sections are asked, and
// the window of its content when an item names one.
type getAsk struct {
	path, section string
	offset, limit int
}

// name is the entry's name in dropped_paths: its path, or path#heading for a section.
func (a getAsk) name() string {
	if a.section == "" {
		return service.NormalizePath(a.path)
	}
	return service.NormalizePath(a.path) + "#" + a.section
}

// item is the entry as items spell it: what next_items answers, the call that goes on asking it as it
// was asked. The path is the caller's own, never normalized: a normalized once is not normalized again
// — `notes/a.md.md` would come back as another document — and the read of the call that goes on
// normalizes it as this one did.
func (a getAsk) item() getItem {
	return getItem{Path: a.path, Section: a.section, Offset: a.offset, Limit: a.limit}
}

// listAsks is the entries a call asks for, in the order asked, each once at its first place: a path named
// twice is read once — under either of its spellings, `notes/a` and `notes/a.md` are one document — a
// heading twice, and an item twice; two items of one path are two when their windows differ.
func (in *getInput) listAsks() []getAsk {
	seen := make(map[getAsk]bool, len(in.Paths)+len(in.Sections)+len(in.Items))
	asks := make([]getAsk, 0, len(in.Paths)+len(in.Sections)+len(in.Items))
	add := func(a getAsk) {
		key := a
		key.path = service.NormalizePath(a.path)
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
	for _, it := range in.Items {
		add(getAsk{path: it.Path, section: it.Section, offset: it.Offset, limit: it.Limit})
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
// refusal (an entry) from the bundle's and the server's (the call's). An entry of a list — many — answers
// the batch's envelope.
func (s *Server) readDocument(ctx context.Context, tok *store.Token, in *getInput, many bool) (*readDoc, *gomcp.CallToolResult, error) {
	v, sec, outline, res, err := s.readFile(ctx, tok, in)
	if res != nil {
		return nil, res, err
	}
	text, part := v.Content, "file"
	if sec != nil {
		text, part = sec.Content, "section"
	} else if in.bodyOnly() && !in.Outline {
		// The body alone: the block is left out where the file declares it ends. A file whose block does not
		// close is answered as it stands — the outline's content_bytes stays the file's.
		if _, body, ok := okf.SplitFrontmatter(v.Content); ok {
			text = body
		}
	}
	if in.Offset > len(text) {
		return nil, invalid("memory_get", "offset %d is past the end of the %s (%d bytes)", in.Offset, part, len(text)), nil
	}
	base := newView(v)
	base.Content = text
	base.keep, base.thin = in.projection(many)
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

// keepsReads says whether the answer carries the concept's reads: an unprojected one, or one whose keys
// name them. An entry measured without them asks no read of the counts — its opening is counted all the same.
func (d *readDoc) keepsReads() bool { return d.base.keep == nil || d.base.keep[fieldReads] }

// measureRead sets the reads an entry of a list is measured with. An inspected call answers them as they
// stand and counts none. Otherwise the counts are read as they stand and the opening is added by hand —
// the numbers the count will write — so the entry is measured at the size it will be answered: countKept
// counts the opening once the list is final, and the entry's reads are the view's after it. A view whose
// counts could not be read answers none, as the count would.
func (s *Server) measureRead(ctx context.Context, in *getInput, d *readDoc) {
	if !d.keepsReads() {
		return
	}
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
// budget dropped counts nothing, and a call that failed before this counts nothing either. Each entry that
// keeps its reads then answers them as its opening left them; one measured without them counts its opening
// alone and asks no read of the counts, which the answer would leave out. The reads were measured with the
// opening added by hand and a stamp as wide as one answers, so they are never wider than measured — but for
// an opening another call counted in between: then the reads are left out together, and the answer stands
// within its budget. An inspected call brings nothing here.
func (s *Server) countKept(ctx context.Context, out *getOutput, standing []standingRead) {
	for _, k := range standing {
		if k.d.keepsReads() {
			s.svc.Opened(ctx, k.d.view)
			out.Documents[k.i].Reads = k.d.view.Reads
			continue
		}
		s.svc.CountOpened(ctx, k.d.view)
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
	return errors.Is(err, service.ErrNotFound) || errors.Is(err, service.ErrInvalidSection)
}

// getMany is the answer to paths, sections or items: one entry per path, heading or item, in the order
// asked, each what one call answers. The byte budget holds the list in that order: an entry that fits
// whole stands whole, and the first that does not — under paths and sections — is cut as a single call
// cuts it, under the budget less what the rest of the answer takes, and cut to nowhere it is dropped
// with every entry after it, counted under dropped and named under dropped_paths. Under items no entry
// is cut: the first that does not fit whole stands under next_items with every entry after it, as they
// were asked, and dropped counts them — the call that goes on takes that list as it stands. Two rules
// keep that way on an end. The first entry of a page that holds nothing else, when even alone it does
// not stand, is answered as one call answers it when one call cuts it — cut, under the room beside
// next_items — and with error when one call answers it whole: deferred, it would come back under
// next_items from every call that goes on. And a page that answers no entry while items remain is
// refused — the first fits nowhere beside the items after it, or the items name more bytes than one
// answer holds: nothing of a list is ever lost, and the caller asks fewer items. Each entry
// is measured with the names of the entries after it
// reserved, as the answer names them when they are dropped: the answer that stands is never larger than
// the one measured. An entry that cannot be read stands in its place with error, and counts no opening
// — nor does one the budget drops: the openings are counted when the list is final, for the entries
// that stand alone. The journal's row is the documents the answer holds alone: the keys a read adds are
// kept for an entry that stands, and taken back for one that stands with an error and for one dropped.
func (s *Server) getMany(ctx context.Context, tok *store.Token, in *getInput) (getOutput, *gomcp.CallToolResult) {
	out := getOutput{Bundle: in.Bundle}
	asks := in.listAsks()
	kept := make([]documentOutput, 0, len(asks))
	standing := make([]standingRead, 0, len(asks))
	for i, ask := range asks {
		rest := asks[i+1:]
		one := *in
		one.Path, one.Section, one.Offset, one.Limit, one.Paths, one.Sections, one.Items = ask.path, ask.section, ask.offset, ask.limit, nil, nil, nil
		mark := readMark(ctx) // what this read adds to the row's keys is kept for a document the answer holds alone
		d, res, err := s.readDocument(ctx, tok, &one, true)
		if err != nil && !refusedRead(err) {
			return out, fail("memory_get", err)
		}
		if res != nil {
			readSince(ctx, mark) // an entry with an error and no document
			entry := documentOutput{Bundle: in.Bundle, Path: service.NormalizePath(ask.path), Section: ask.section, Error: resText(res)}
			if s.fits(s.listAnswer(in, kept, entry, rest)) {
				kept = append(kept, entry)
				continue
			}
			readSince(ctx, mark)
			out.Dropped, out.Truncated = len(asks)-i, true
			restKeys(&out, in, asks[i:])
			break
		}
		s.measureRead(ctx, in, d)
		whole := answer(s, s.opts.MaxResultBytes, d)
		entry := newDocument(&whole)
		// An outline the byte budget cut does not fit whole, though a single call's cut leaves room the
		// list's keys take: it is cut again below, and the entries after it are dropped. A cut by the
		// count of headings alone stands as it is — a single call answers it so.
		byteCut := outlineCutByBytes(d, &whole)
		if !byteCut && s.fits(s.listAnswer(in, kept, entry, rest)) {
			kept = append(kept, entry)
			if !in.Inspect {
				standing = append(standing, standingRead{len(kept) - 1, d})
			}
			continue
		}
		// Items are cut by whole entries alone: the first that does not fit whole is not cut — it stands
		// under next_items with every entry after it, as they were asked, and the call that goes on
		// asks for that list. The first of a page that holds nothing else is the one exception, below.
		if len(in.Items) > 0 {
			// The first of a page that holds nothing else fits whole nowhere when even alone it does not
			// stand. One call cuts it too — a window, an outline, by bytes — and it stands cut as one
			// call cuts it, under the room beside next_items. One call answers it whole, and it stands
			// with error, naming the way to read it: the answer holds no document of it. Alone it
			// stands, and the items after it are what it does not fit beside: it is deferred, and the
			// page answers nothing — refused below.
			if len(kept) == 0 && !s.fits(s.listAnswer(in, nil, entry, nil)) {
				if outlineCutByBytes(d, &whole) || windowCutByBytes(d, &whole) {
					if room := s.opts.MaxResultBytes - s.listRest(in, nil, rest); room > 0 {
						if cut, stands := s.firstCut(in, rest, room, d); stands {
							kept = append(kept, cut)
							if !in.Inspect {
								standing = append(standing, standingRead{len(kept) - 1, d})
							}
							out.Dropped, out.Truncated = len(rest), true
							restKeys(&out, in, rest)
							break
						}
					}
				}
				tooLarge := documentOutput{Bundle: in.Bundle, Path: service.NormalizePath(ask.path), Section: ask.section,
					Error: resText(invalid("memory_get", "%s/%s does not fit one entry of %d bytes: ask less of it — a limit, an offset or a section — or read it with path alone",
						in.Bundle, service.NormalizePath(ask.path), s.opts.MaxResultBytes))}
				if s.fits(s.listAnswer(in, kept, tooLarge, rest)) {
					readSince(ctx, mark) // an entry with an error and no document
					kept = append(kept, tooLarge)
					continue
				}
			}
			readSince(ctx, mark)
			out.Dropped, out.Truncated = len(asks)-i, true
			restKeys(&out, in, asks[i:])
			break
		}
		// Nothing whole fits: what is left of the budget, once the entries kept and the dropped keys are
		// counted, is this entry's own budget — the same cut a single call makes under a smaller one.
		if room := s.opts.MaxResultBytes - s.listRest(in, kept, rest); room > 0 {
			cut := answer(s, room, d)
			entry := newDocument(&cut)
			if !emptied(entry.conceptOutput) && s.fits(s.listAnswer(in, kept, entry, rest)) {
				kept = append(kept, entry)
				if !in.Inspect {
					standing = append(standing, standingRead{len(kept) - 1, d})
				}
				out.Dropped, out.DroppedPaths, out.Truncated = len(rest), namesOf(rest), true
				break
			}
		}
		readSince(ctx, mark)
		out.Dropped, out.DroppedPaths, out.Truncated = len(asks)-i, namesOf(asks[i:]), true
		break
	}
	out.Documents = kept
	// A name longer than the room left is left out of dropped_paths: dropped keeps the count, and the
	// caller knows the names it asked. The answer is fitted as it will be sent — the list's key among
	// its bytes, empty as it stands.
	if len(out.DroppedPaths) > 0 && !s.fits(out) {
		out.DroppedPaths = fitRows(s, out.DroppedPaths, func(rows []string) any {
			c := out
			c.DroppedPaths = rows
			return &c
		})
	}
	// next_items is never fitted: a list cut from its end would lose the items after the cut, and the
	// call that goes on would skip them. A page that names items and answers no entry — the first fits
	// nowhere beside the items after it, or the items name more bytes than one answer holds — is
	// refused, and the caller asks fewer of them.
	if len(out.NextItems) > 0 && (len(kept) == 0 || !s.fits(out)) {
		return out, invalid("memory_get", "the first item's answer and the %d items after it do not fit one answer of %d bytes: ask fewer items in one call",
			len(out.NextItems)-1, s.opts.MaxResultBytes)
	}
	s.countKept(ctx, &out, standing)
	return out, nil
}

// firstCut is the first entry of all under items, cut as one call cuts it to the room the page leaves
// beside the items after it: a window of the content — truncated, with next_offset — or an outline cut
// again by bytes. False when the cut holds nothing of what was asked, or still does not stand beside
// the items after it: the item is answered with error, or the call is refused.
func (s *Server) firstCut(in *getInput, rest []getAsk, room int, d *readDoc) (documentOutput, bool) {
	cut := answer(s, room, d)
	entry := newDocument(&cut)
	if emptied(entry.conceptOutput) || !s.fits(s.listAnswer(in, nil, entry, rest)) {
		return documentOutput{}, false
	}
	return entry, true
}

// restKeys names in out the entries after the one measured, in their order: dropped_paths by name
// when paths or sections are asked, next_items as they were asked when items are — the list the call
// that goes on takes as it stands.
func restKeys(out *getOutput, in *getInput, rest []getAsk) {
	if len(in.Items) > 0 {
		out.NextItems = itemsOf(rest)
		return
	}
	out.DroppedPaths = namesOf(rest)
}

// itemsOf is the entries as items spell them, in their order.
func itemsOf(asks []getAsk) []getItem {
	if len(asks) == 0 {
		return nil
	}
	items := make([]getItem, 0, len(asks))
	for _, a := range asks {
		items = append(items, a.item())
	}
	return items
}

// windowCutByBytes says whether the byte budget cut the window one call answers: the content shown is
// shorter than the limit asked and than the rest of the text.
func windowCutByBytes(d *readDoc, whole *conceptOutput) bool {
	want := len(d.text) - d.offset
	if d.limit > 0 && d.limit < want {
		want = d.limit
	}
	return max(want, 0) > len(whole.Content)
}

// outlineCutByBytes says whether an outline answer holds fewer headings than a single call answers whole
// of the document: the byte budget cut it. A document with more headings than maxOutlineHeadings keeps
// that many and is cut by the count alone — not by bytes.
func outlineCutByBytes(d *readDoc, whole *conceptOutput) bool {
	return d.outline && whole.Outline != nil && len(whole.Outline) < min(len(d.headings), maxOutlineHeadings)
}

// listAnswer is the list as it would stand: the entries kept, entry at their end, and the keys naming
// the entries after it.
func (s *Server) listAnswer(in *getInput, kept []documentOutput, entry documentOutput, rest []getAsk) getOutput {
	out := getOutput{Bundle: in.Bundle, Truncated: len(rest) > 0, Documents: make([]documentOutput, 0, len(kept)+1)}
	out.Documents = append(out.Documents, kept...)
	out.Documents = append(out.Documents, entry)
	out.Dropped = len(rest)
	restKeys(&out, in, rest)
	return out
}

// listRest is what the answer takes without the entry being measured: its keys, the entries kept and
// the keys naming the entries after it — dropped_paths, or next_items under items — and the byte of the
// comma the entry will need.
func (s *Server) listRest(in *getInput, kept []documentOutput, rest []getAsk) int {
	if kept == nil {
		kept = []documentOutput{} // the list's key stands, empty as it will with the entry measured
	}
	out := getOutput{Bundle: in.Bundle, Truncated: true, Documents: kept, Dropped: len(rest)}
	restKeys(&out, in, rest)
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
// nothing: readDocument counts the opening once the call is one it answers. A concept
// a read found is a key of the call's journal row; a list takes the key back when its answer keeps no
// document of that read.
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
	case errors.Is(err, service.ErrNotFound):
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
		near = append(near, nearEdgeView{Path: e.Path, Title: e.Title, Score: searchshape.TwoDecimals(e.Score)})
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
