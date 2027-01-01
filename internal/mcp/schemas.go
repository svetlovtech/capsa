package mcp

import (
	"encoding/json"
	"maps"
	"slices"
)

// The input schemas of the tools, JSON Schema 2020-12 as the clients see them. Each tool's arguments are
// validated against its schema before the handler runs, then unmarshaled into the tool's input type
// (tools.go): the two must agree on every property. additionalProperties is false on purpose: a
// misspelled argument is an error, not a silently ignored one.
//
// Output schemas are not written here: the SDK derives them from each handler's output type, so they
// cannot drift from the code. A path is a concept id: the bundle-relative file path without ".md".
//
// A description enters every session's context with the catalog, so it is short: it keeps what a caller needs
// to choose a value — a unit, an enum's meaning, what absent or zero means — and leaves its bounds to the
// schema, which carries them beside the property; a bounded limit is the exception, and says its range too: the
// SDK's refusal of a wrong one names no tool. A property more than one tool takes has one description, a
// constant below, wherever it means the same. The properties that choose concepts are spelled in full in
// memory_search alone — the first tool that takes them, and one every catalog lists; another tool's copy of
// one says so (asSearch) and repeats nothing: docs/mcp.md §6 is where the rest is read.

// The descriptions of the properties tools share.
const (
	// descBundleOptional is a bundle a call may leave out.
	descBundleOptional = `Omit: every bundle this token may read`
	// descCursor opens the page after the one that answered it.
	descCursor = `The previous page's next_cursor`
	// descOffset is where a cut answer continues.
	descOffset = `Byte offset; next_offset of a trimmed answer`
	// descInspect is a read that counts as none.
	descInspect = `A look, not a use: nothing is counted and no log keeps a row`
	// descSection is one section of a body by its heading; a tool adds what is its own.
	descSection = `A section by its heading, e.g. Rollback, or Parent > Child`
	// descExpectedVersion is the check every write takes; memory_store's is its own, with 0 (expectedVersion).
	descExpectedVersion = `Must be the stored version; absent: no check`
	// asSearchDesc stands where a tool carries one of memory_search's choosing properties.
	asSearchDesc = `As memory_search's`
)

const searchSchema = `{
  "type": "object",
  "properties": {
    "query": {"type": "string", "minLength": 1, "description": "Any language; longer than 8192 characters is searched as its first 8192. One query, or queries for several in one call"},
    "queries": {"type": "array", "items": {"type": "string", "minLength": 1}, "minItems": 1, "maxItems": 5, "description": "Several queries in one call, 1 to 5: the other arguments apply to each, and groups answers one a query, in their order, within one byte budget — the last hits of the last groups go first. Never with query"},
    "facets": {"type": "boolean", "description": "Also answer facets: the candidates counted by type and by the first folder of the path, over the first 200 of the order after the filters — where the answer lives before a second call"},
    "bundle": {"type": "string", "maxLength": 100, "description": "` + descBundleOptional + `"},
    "type": {"type": "string", "description": "An OKF type, e.g. Service; case-sensitive"},
    "tags": {"type": "array", "items": {"type": "string"}, "description": "Any of these tags"},
    "tags_match": {"type": "string", "enum": ["any", "all"], "description": "all: a concept carries every tag; any, the default: one is enough"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 50, "description": "Chunks, 1 to 50; default 10"},
    "mode": {"type": "string", "enum": ["hybrid", "vector", "word"], "description": "hybrid, the default: both legs fused; vector: meaning only, needs the embeddings model; word: BM25, no model"},
    "include_deprecated": {"type": "boolean"},
    "path_prefix": {"type": "string", "minLength": 1, "description": "Only paths starting with it, e.g. facts/"},
    "stale": {"type": "string", "enum": ["any", "only", "exclude"], "description": "only: stale_after passed or malformed; exclude: none of those; any, the default"},
    "created_after": {"type": "string", "description": "First written in the store at or after this time: RFC 3339 with an offset, or a full date, its midnight UTC"},
    "created_before": {"type": "string", "description": "First written at or before; the same two shapes"},
    "updated_after": {"type": "string", "description": "Last changed in the store at or after, never a document's own date; the two shapes of created_after"},
    "updated_before": {"type": "string", "description": "Last changed at or before; the same two shapes"},
    "exclude_path_prefixes": {"type": "array", "items": {"type": "string", "minLength": 1, "maxLength": 256}, "maxItems": 16, "description": "Paths starting with any of them are left out; with path_prefix both hold"},
    "source": {"type": "string", "minLength": 1, "maxLength": 256, "description": "Only concepts with a sources entry whose resource starts with it; no entry: left out"},
    "generated_after": {"type": "string", "description": "Frontmatter generated.at at or after: the document's own date, not the store's; the shapes of created_after. No stamp: left out"},
    "generated_before": {"type": "string", "description": "generated.at at or before; the same two shapes"},
    "where": {"type": "object", "additionalProperties": {"type": "string", "maxLength": 256}, "maxProperties": 16, "description": "Only concepts whose frontmatter carries every key with this scalar value, e.g. {\"status\": \"active\"}; a non-scalar value never matches"},
    "fields": {"type": "array", "items": {"type": "string", "enum": ["bundle", "path", "type", "title", "description", "status", "trust_tier", "stale", "heading", "text", "score", "version", "snippet", "links", "tags", "updated", "bytes"]}, "uniqueItems": true, "minItems": 1, "description": "Keys of each hit; absent: path, title, heading, score, snippet, and bundle when none is given. text: the passage; path and score: the search-then-get pattern; bytes: the content's size, as memory_get's content_bytes"},
    "open": {"type": "integer", "minimum": 0, "maximum": 5, "description": "Opens the first n hits in this answer: each document under documents, from its start, and opened on its hit. 0, the default: none"},
    "open_bytes": {"type": "integer", "minimum": 1, "maximum": 65536, "description": "Bytes of each opened document; default 4000. A longer one carries truncated and next_offset, as memory_get answers them"}
  },
  "anyOf": [{"required": ["query"]}, {"required": ["queries"]}],
  "additionalProperties": false
}`

// openSchemaProperties are memory_search's two that memory_context does not take: they shape the answer, they
// choose nothing.
var openSchemaProperties = []string{"open", "open_bytes"}

// asSearch is one of memory_search's choosing properties as another tool carries it: the search's property, its
// bounds whole, its description a pointer — the full text stands in memory_search's alone, and is not repeated.
func asSearch(property json.RawMessage) json.RawMessage {
	var p map[string]json.RawMessage
	if err := json.Unmarshal(property, &p); err != nil {
		panic("memory_search's input schema: " + err.Error()) // a constant of this package
	}
	if _, described := p["description"]; described {
		p["description"] = json.RawMessage(`"` + asSearchDesc + `"`)
	}
	raw, err := json.Marshal(p)
	if err != nil {
		panic("memory_search's input schema: " + err.Error()) // the properties encode, as the search's did
	}
	return raw
}

// contextSchema is memory_context's input: the search's choosing arguments as memory_search's schema
// spells them — read from that schema, so a filter added there is the pack's too: never a second
// spelling — without the listing's limit, its fields the pack's own, and with the pack's own four. The
// properties are written in the name's order, so the bytes never depend on a map's.
func contextSchema() json.RawMessage {
	var search struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	if err := json.Unmarshal([]byte(searchSchema), &search); err != nil {
		panic("memory_search's input schema: " + err.Error()) // a constant of this package
	}
	for name, property := range search.Properties {
		search.Properties[name] = asSearch(property)
	}
	delete(search.Properties, "limit")
	search.Properties["fields"] = packFields
	// The listing's own and the opening's own: facets, several queries and the open pair are
	// memory_search's, not the pack's.
	delete(search.Properties, "facets")
	delete(search.Properties, "queries")
	for _, name := range openSchemaProperties {
		delete(search.Properties, name)
	}
	maps.Copy(search.Properties, packProperties)
	// The pack takes one query: memory_search's schema leaves query to the handler, which reads queries too.
	search.Required = []string{"query"}
	raw, err := json.Marshal(struct {
		Type                 string                     `json:"type"`
		Properties           map[string]json.RawMessage `json:"properties"`
		Required             []string                   `json:"required"`
		AdditionalProperties bool                       `json:"additionalProperties"`
	}{"object", search.Properties, search.Required, false})
	if err != nil {
		panic("memory_context's input schema: " + err.Error()) // the properties encode, as the search's did
	}
	return raw
}

// packFields is the pack's `fields`: the search's keys of a hit but its passage — the listing's, the
// same fifteen names, read from the search's constant — and the search's default set when absent. The
// passage is the pack's own (passage_bytes), and a hit's size is no document's. The property is encoded
// from its parts, never written as a text: a name is never spliced into a literal.
var packFields = func() json.RawMessage {
	var search struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal([]byte(searchSchema), &search); err != nil {
		panic("memory_search's input schema: " + err.Error()) // a constant of this package
	}
	var fields struct {
		Type  string `json:"type"`
		Items struct {
			Type string   `json:"type"`
			Enum []string `json:"enum"`
		} `json:"items"`
		UniqueItems bool   `json:"uniqueItems"`
		MinItems    int    `json:"minItems"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal(search.Properties["fields"], &fields); err != nil {
		panic("memory_search's input schema: fields: " + err.Error()) // a constant of this package
	}
	fields.Items.Enum = slices.Clone(listingKeys)
	fields.Description = "Keys of each document of a hit's but the passage, which the pack always carries; absent: path, title, heading, score, snippet, and bundle when none is given"
	raw, err := json.Marshal(fields)
	if err != nil {
		panic("memory_context's fields: " + err.Error()) // the parts encode, as the search's did
	}
	return raw
}()

// packProperties are the pack's own four arguments, each a bound the schema names.
var packProperties = map[string]json.RawMessage{
	"limit":         json.RawMessage(`{"type":"integer","minimum":1,"maximum":20,"description":"Hits, 1 to 20; default 5"}`),
	"passage_bytes": json.RawMessage(`{"type":"integer","minimum":0,"maximum":4000,"description":"Bytes of each hit's passage; default 800; 0: no passage"}`),
	"hops":          json.RawMessage(`{"type":"integer","minimum":0,"maximum":2,"description":"Links walked from each hit; default 0: no neighbour; at most 20 neighbours a hop"}`),
	"inspect":       json.RawMessage(`{"type":"boolean","description":"` + descInspect + `"}`),
}

const getSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "maxLength": 100, "description": "Required: one bundle's slug, as a search's hit or memory_whoami names it"},
    "path": {"type": "string"},
    "near": {"type": "boolean", "description": "Also answer the concept's three nearest by their vectors"},
    "offset": {"type": "integer", "minimum": 0, "description": "` + descOffset + `"},
    "limit": {"type": "integer", "minimum": 1, "description": "Max content bytes"},
    "section": {"type": "string", "minLength": 1, "maxLength": 4096, "description": "` + descSection + `; offset and limit are the section's"},
    "version": {"type": "integer", "minimum": 1, "description": "The file as this version wrote it, under the concept's fields as they stand; adds latest_version and current"},
    "inspect": {"type": "boolean", "description": "` + descInspect + `"},
    "force": {"type": "boolean", "description": "Answer the whole file although this token read this version within CAPSA_MCP_UNCHANGED_MIN: never the unchanged marker; path alone"},
    "outline": {"type": "boolean", "description": "The headings in their order and no content; with section, those under it alone. Takes neither offset nor limit"},
    "paths": {"type": "array", "items": {"type": "string", "minLength": 1}, "minItems": 1, "maxItems": 20, "description": "Paths in place of path: under documents, one entry per path as path alone answers, one that cannot be read with error. Takes neither offset nor limit, nor sections"},
    "sections": {"type": "array", "items": {"type": "string", "minLength": 1}, "minItems": 1, "maxItems": 20, "description": "Headings in place of section: under documents, one entry per heading as path with section answers"},
    "items": {"type": "array", "minItems": 1, "maxItems": 20, "items": {"type": "object", "properties": {"path": {"type": "string", "minLength": 1}, "section": {"type": "string", "minLength": 1, "maxLength": 4096, "description": "` + descSection + `"}, "offset": {"type": "integer", "minimum": 0, "description": "` + descOffset + `"}, "limit": {"type": "integer", "minimum": 1, "description": "Max content bytes of this item"}}, "required": ["path"], "additionalProperties": false}, "description": "In place of path, a mixed batch, e.g. [{path: runbooks/restore, section: Rollback}, {path: runbooks/rollback, limit: 800}]: under documents, one entry per item as path with its section, offset and limit answers it, one that cannot be read with error; those the byte budget left whole out come back under next_items. Takes neither path, paths, sections nor offset and limit of its own"},
    "frontmatter": {"type": "boolean", "description": "false: the body alone, the frontmatter block left out, under path, title, status and version"},
    "keys": {"type": "array", "items": {"type": "string", "enum": ["bundle", "path", "type", "title", "description", "status", "trust_tier", "stale", "stale_after", "superseded_by", "version", "tags", "neighbors", "reads", "near"]}, "uniqueItems": true, "minItems": 1, "description": "Keys of the answer that stay, as fields names a search hit's; path, status and version always stay"},
    "prefix": {"type": "string", "minLength": 1, "description": "In place of path: the whole files under a path prefix, in path order, under documents — as many as the byte budget holds; has_more says the folder goes on and next_cursor is the next call's cursor. A task is answered as any concept. Takes neither section, near, outline, version, offset nor limit"},
    "cursor": {"type": "string", "description": "` + descCursor + ` — one a call with prefix answered"},
    "include_deprecated": {"type": "boolean", "description": "With prefix: deprecated concepts and tasks too; default false"}
  },
  "required": ["bundle"],
  "additionalProperties": false
}`

// linksSchema is memory_links' input: a concept by its bundle and path, the way of its links — those that
// leave it, those that reach it, or both — and a page. The page's bounds are the tool's: a hundred links.
const linksSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "maxLength": 100},
    "path": {"type": "string"},
    "direction": {"type": "string", "enum": ["out", "in", "both"], "description": "out: links the concept makes; in: links reaching it; both, the default"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 100, "description": "Links, 1 to 100; default 20"},
    "cursor": {"type": "string", "description": "` + descCursor + `"}
  },
  "required": ["bundle", "path"],
  "additionalProperties": false
}`

const listSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "maxLength": 100},
    "prefix": {"type": "string", "description": "A path prefix, e.g. services/"},
    "include_deprecated": {"type": "boolean"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 500, "description": "Rows, 1 to 500; default 100"},
    "cursor": {"type": "string", "description": "` + descCursor + `"},
    "where": {"type": "object", "additionalProperties": {"type": "string", "maxLength": 256}, "maxProperties": 16, "description": "` + asSearchDesc + `"},
    "fields": {"type": "array", "items": {"type": "string", "enum": ["bundle_id", "path", "type", "title", "description", "status", "version", "updated_at", "reads", "bytes"]}, "uniqueItems": true, "minItems": 1, "description": "Keys of each row (reads: counts of use, zeros when never read; bytes: the content's size, as memory_get's content_bytes); absent: every key, or the slim five on a default page of over 50 rows"},
    "sort": {"type": "string", "enum": ["path", "use", "opened", "shown", "last_read"], "description": "path, the default; use: reads plus shows weighed by place; opened: direct reads; shown: both legs; last_read: the later stamp, never read the oldest. A figure answers each row's reads"},
    "order": {"type": "string", "enum": ["asc", "desc"], "description": "asc for path and last_read, desc for the others, by default"},
    "unopened": {"type": "boolean", "description": "Only the concepts never read directly (memory_get)"},
    "unshown": {"type": "boolean", "description": "Only the concepts never in a search's answer"}
  },
  "required": ["bundle"],
  "additionalProperties": false
}`

// readSchema is memory_read's input: the documents by their paths in one bundle, the question each is read
// by, the bytes of a passage and a section. The bounds are the tool's: twenty paths, 8192 characters, 4000
// bytes of a passage.
const readSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "maxLength": 100, "description": "Required: one bundle's slug, as a search's hit or memory_whoami names it"},
    "paths": {"type": "array", "items": {"type": "string", "minLength": 1}, "minItems": 1, "maxItems": 20, "description": "The documents to read, 1 to 20; each is answered in this order, a wrong one with its error"},
    "query": {"type": "string", "minLength": 1, "maxLength": 8192, "description": "The question each document is read by"},
    "passage_bytes": {"type": "integer", "minimum": 0, "maximum": 4000, "description": "Bytes of each passage; default 800, 0 none"},
    "section": {"type": "string", "maxLength": 4096, "description": "A heading, as it is written or as the last of its breadcrumb: only the chunks under it are read"},
    "inspect": {"type": "boolean", "description": "` + descInspect + `"}
  },
  "required": ["bundle", "paths", "query"],
  "additionalProperties": false
}`

// contentProperty is memory_store's `content`, the single shape's and an item's of the list: the whole file.
// The YAML sentence teaches the one mistake a hand-written frontmatter makes: a colon-space read as a mapping.
const contentProperty = `{"type": "string", "minLength": 1, "description": "The whole file: ---, frontmatter with a type, ---, markdown. YAML: a value with a colon-space or a space-hash is quoted"}`

// putSchema is memory_store's input, in one of two shapes: a concept — `path`, `content` and an optional
// `expected_version` — or `items`, 1 to 16 concepts each with the same three. The conditional schema says a
// call gives one shape or the other, and a concept missing its content is refused naming it; the handler
// refuses what the schema could not.
const putSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "maxLength": 100},
    "path": {"type": "string"},
    "content": ` + contentProperty + expectedVersion + `,
    "items": {"type": "array", "minItems": 1, "maxItems": 16, "items": {
      "type": "object",
      "properties": {
        "path": {"type": "string"},
        "content": ` + contentProperty + expectedVersion + `
      },
      "required": ["path", "content"],
      "additionalProperties": false
    }}
  },
  "required": ["bundle"],
  "additionalProperties": false,
  "allOf": [{"if": {"required": ["items"]}, "then": {
    "properties": {"path": false, "content": false, "expected_version": false}
  }, "else": {"required": ["path", "content"], "properties": {"items": false}}}]
}`

// fileSchema is memory_file's input: a bundle and the path of an asset — the concept's, as memory_attach
// answered it, bare (docs/mcp.md §6: a parameter carries a description only for a call an agent got wrong;
// memory_get's bundle is the one an agent got wrong, and is the one described) — with the window of a text
// the byte budget cut.
const fileSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "maxLength": 100},
    "path": {"type": "string", "minLength": 1},
    "offset": {"type": "integer", "minimum": 0, "description": "` + descOffset + `"},
    "limit": {"type": "integer", "minimum": 1, "description": "Max bytes of text in this answer"}
  },
  "required": ["bundle", "path"],
  "additionalProperties": false
}`

// attachSchema is memory_attach's input: a bundle and one source of three — a URL, a path under the roots,
// or bytes — the handler refuses the two together, and none: what the schema could not. With bytes the path
// is required, and is the file's name under the bundle.
const attachSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "maxLength": 100},
    "url": {"type": "string", "minLength": 1, "description": "The file's address, http or https, on the public Internet: at most CAPSA_FILE_MAX_MB; private addresses are refused unless CAPSA_FETCH_ALLOW names them"},
    "path": {"type": "string", "minLength": 1, "description": "Without content_base64: the file's absolute path under a root of CAPSA_FILE_ROOTS. With it: required, the file's name under the bundle; the concept's path is it with .md for its extension"},
    "content_base64": {"type": "string", "minLength": 1, "description": "The file's bytes as base64: stored as an asset, its text a concept of type Asset. Takes no url"},
    "mime_type": {"type": "string", "description": "With content_base64: the mime type of the bytes; absent: the bytes decide"},
    "title": {"type": "string", "description": "Title; absent or empty: the file's name"}
  },
  "required": ["bundle"],
  "additionalProperties": false
}`

// deprecateChoosing are memory_search's arguments that choose concepts: the filter a retirement by a family reads, each
// with the search's own entry — the same name, the same bounds, the same meaning; never a second spelling.
var deprecateChoosing = []string{"type", "tags", "tags_match", "path_prefix", "stale", "created_after", "created_before", "updated_after",
	"updated_before", "exclude_path_prefixes", "source", "generated_after", "generated_before", "where"}

// deprecateSchema is memory_deprecate's input: two forms of one call. One concept — a bundle and its path, with
// superseded_by and expected_version; or a filter — the bundle and memory_search's choosing arguments, with confirm:
// absent, a dry run; true, the write. The schema requires the bundle alone: which form a call takes is the handler's to
// read, and its to refuse when the two are mixed. The properties are written in the name's order, as the pack's are.
var deprecateSchema = deprecateSchemaOf()

func deprecateSchemaOf() string {
	var search struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal([]byte(searchSchema), &search); err != nil {
		panic("memory_search's input schema: " + err.Error()) // a constant of this package
	}
	properties := map[string]json.RawMessage{
		"bundle":           json.RawMessage(`{"type":"string","maxLength":100}`),
		"path":             json.RawMessage(`{"type":"string"}`),
		"superseded_by":    json.RawMessage(`{"type":"string","description":"The replacing concept, if any: one concept's form alone"}`),
		"expected_version": json.RawMessage(`{"type":"integer","minimum":1,"description":"` + descExpectedVersion + `. One concept's form alone: by a filter the version is read as each concept stands"}`),
		"confirm":          json.RawMessage(`{"type":"boolean","description":"With a filter: absent is a dry run — the count and the first 20 paths, nothing written; true deprecates every concept the filter keeps, each its own version — at most 200 in one call"}`),
	}
	for _, name := range deprecateChoosing {
		properties[name] = asSearch(search.Properties[name])
	}
	raw, err := json.Marshal(struct {
		Type                 string                     `json:"type"`
		Properties           map[string]json.RawMessage `json:"properties"`
		Required             []string                   `json:"required"`
		AdditionalProperties bool                       `json:"additionalProperties"`
	}{"object", properties, []string{"bundle"}, false})
	if err != nil {
		panic("memory_deprecate's input schema: " + err.Error()) // the properties encode, as the search's did
	}
	return string(raw)
}

// restoreSchema is memory_restore's input: a bundle and the path of a concept in the trash — nothing else, as the
// service's door takes nothing else.
const restoreSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "maxLength": 100},
    "path": {"type": "string"}
  },
  "required": ["bundle", "path"],
  "additionalProperties": false
}`

// moveSchema is memory_move's input: a bundle, the concept's old path and its new one — named as memory_get
// names a path — and the old path's expected version, as every write takes one. The new path is the same
// bundle's: a slash-separated path, never a URL.
const moveSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "maxLength": 100},
    "path": {"type": "string"},
    "to": {"type": "string"},
    "expected_version": {"type": "integer", "minimum": 1, "description": "` + descExpectedVersion + `"}
  },
  "required": ["bundle", "path", "to"],
  "additionalProperties": false
}`

// mergeSchema is memory_merge's input: the single form as it was — a bundle and the two paths of one bundle's
// documents, the one kept and the one dropped, named as memory_get names a path, with the kept path's expected
// version, as every write takes one — or `items`, a batch of pairs, each one merge as the single form takes it.
const mergeSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "maxLength": 100},
    "keep": {"type": "string"},
    "drop": {"type": "string"},
    "expected_version": {"type": "integer", "minimum": 1, "description": "Must be the kept path's stored version; absent: no check"},
    "items": {"type": "array", "minItems": 1, "maxItems": 16, "description": "A batch, 1 to 16 pairs: each one merge as the single form takes it — keep and drop, the kept path's expected_version with it — made in the items' order, each its own sequence of writes and audit rows. A refused pair refuses itself alone and the others stand. Takes no keep, drop or expected_version of its own at the top level", "items": {
      "type": "object",
      "properties": {
        "keep": {"type": "string"},
        "drop": {"type": "string"},
        "expected_version": {"type": "integer", "minimum": 1, "description": "As the single form takes it"}
      },
      "required": ["keep", "drop"],
      "additionalProperties": false
    }}
  },
  "required": ["bundle"],
  "additionalProperties": false,
  "allOf": [{"if": {"required": ["items"]}, "then": {
    "properties": {"keep": false, "drop": false, "expected_version": false}
  }, "else": {"required": ["keep", "drop"], "properties": {"items": false}}}]
}`

// expectedVersion is memory_store's `expected_version` property: absent is no check, 0 is create-only,
// n must be the stored version. A deprecation or an edit makes no sense for a concept that does not
// exist, so their properties have a minimum of 1.
const expectedVersion = `,"expected_version": {"type": "integer", "minimum": 0, "description": "Absent: no check. 0: the concept must not exist. n: the stored version the write expects"}`

// digestSchema is memory_digest's input: the opening of memory_changes — since, cursor or since_time — the
// bundle, and a page of at most a hundred changes, each costing the read of two versions.
const digestSchema = `{
  "type": "object",
  "properties": {
    "since": {"type": "integer", "minimum": 0, "description": "The last page's next_cursor; 0 is the beginning; absent: a baseline at the head"},
    "cursor": {"type": "string", "maxLength": 8192, "description": "next_cursor when a text: a feed over several logs. Not with since or since_time"},
    "since_time": {"type": "string", "description": "Instead of since, RFC 3339 with an offset: from the first change at or after it; none: the baseline's page. Not with since"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 100, "description": "Changes, 1 to 100; default 100"},
    "bundle": {"type": "string", "maxLength": 100, "description": "` + descBundleOptional + `"}
  },
  "additionalProperties": false
}`

// diffSchema is memory_diff's input: the bundle, the path, the two versions — from 0 the one before to, to 0
// the latest — and the cursor a page answered with.
const diffSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "maxLength": 100, "description": "Required: one bundle's slug, as a search's hit or memory_whoami names it"},
    "path": {"type": "string", "maxLength": 4096, "description": "Required: the concept's path"},
    "from": {"type": "integer", "minimum": 0, "description": "The older version; 0: the one before to — nothing, for a first version"},
    "to": {"type": "integer", "minimum": 0, "description": "The newer version; 0: the latest"},
    "cursor": {"type": "string", "maxLength": 8192, "description": "next_cursor when has_more: the rest of the sections, asked with the same bundle, path, from and to"}
  },
  "additionalProperties": false
}`

// changesSchema is memory_changes' input: the feed of what changed, oldest first, from a cursor — an
// integer over one log, or the position's text (cursor) over several — or from a time (since_time, for a
// client that kept no cursor). None given is a baseline at the head; two are refused by the service, as is a
// time that does not parse: the schema names the shape and enforces none of it.
const changesSchema = `{
  "type": "object",
  "properties": {
    "since": {"type": "integer", "minimum": 0, "description": "The last page's next_cursor; 0 is the beginning; absent: a baseline at the head"},
    "cursor": {"type": "string", "maxLength": 8192, "description": "next_cursor when a text: a feed over several logs. Not with since or since_time"},
    "since_time": {"type": "string", "description": "Instead of since, RFC 3339 with an offset: from the first change at or after it; none: the baseline's page. Not with since"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 500, "description": "Changes, 1 to 500; default 100"},
    "bundle": {"type": "string", "maxLength": 100, "description": "` + descBundleOptional + `"},
    "path": {"type": "string", "minLength": 1, "description": "One concept's rows; bundle with it"}
  },
  "additionalProperties": false
}`

// mapSchema is memory_map's input: a bundle's slug. The depth is the tool's own, two — nothing to choose.
const mapSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "maxLength": 100}
  },
  "required": ["bundle"],
  "additionalProperties": false
}`

const whoamiSchema = `{
  "type": "object",
  "properties": {},
  "additionalProperties": false
}`

// startSchema is memory_start's input: the bundles whose maps are answered — or nothing, for every bundle the
// token reads, the first five — and whether the queue and the health are asked.
const startSchema = `{
  "type": "object",
  "properties": {
    "bundles": {"type": "array", "items": {"type": "string", "minLength": 1}, "minItems": 1, "maxItems": 5, "uniqueItems": true, "description": "The bundles whose maps are answered; absent: every bundle this token may read, the first five"},
    "queue": {"type": "boolean", "description": "Answer my queue too: the tasks addressed to me and the ready ones addressed to nobody, with the counts; needs the task tools"},
    "health": {"type": "boolean", "description": "Answer the embeddings provider's state and, a bundle with errors or warnings, their counts; needs memory_health"}
  },
  "additionalProperties": false
}`

// healthSchema is memory_health's input: a bundle's slug — or nothing, for
// a line of figures a bundle, of every bundle the token may read — and, with
// a bundle, a review: one reason of it or all, a page at a time — and a fix
// of one of its two mechanical reasons, planned or written.
const healthSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "maxLength": 100, "description": "` + descBundleOptional + `"},
    "review": {"type": "string", "enum": ["stale", "shared_title", "superseded_loop", "links_to_deprecated", "island", "dangling_link", "all"], "description": "A bundle's review: the candidates of one reason, or all for every reason; needs bundle"},
    "detail": {"type": "boolean", "description": "With a bundle, add the heavy parts to the counts: most_wanted, keys, by_folder, by_type, by_writer; default false"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 100, "description": "Candidates, 1 to 100; with fix, concepts, 1 to 50; default 50"},
    "cursor": {"type": "string", "description": "` + descCursor + `"},
    "fix": {"type": "string", "enum": ["dry-run", "apply"], "description": "Apply the review's mechanical reason — links_to_deprecated (a link to a deprecated concept that names its replacement points at it) or dangling_link (the link leaves, its text stands): dry-run answers the edits, apply writes them with confirm; takes no cursor"},
    "confirm": {"type": "boolean", "description": "fix: apply needs confirm: true; nothing is written without it"}
  },
  "additionalProperties": false
}`

// grepSchema is memory_grep's input: a bundle, a needle as written, and how
// its lines are shown. The bounds are the service's: 256 characters in a
// needle, five lines of context, a hundred lines a page. The choosing
// properties are memory_search's, pointing at its descriptions.
const grepSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "maxLength": 100, "description": "The bundle's slug"},
    "needle": {"type": "string", "minLength": 1, "maxLength": 256, "description": "The string to find exactly as written, on one line — never a pattern: a.b, ( and * match themselves"},
    "ignore_case": {"type": "boolean", "description": "Fold the case of both sides; default true"},
    "context": {"type": "integer", "minimum": 0, "maximum": 5, "description": "Lines before and after each match; default 2"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 100, "description": "Lines, 1 to 100; default 20"},
    "cursor": {"type": "string", "description": "` + descCursor + `"},
    "path_prefix": {"type": "string", "minLength": 1, "description": "` + asSearchDesc + `"},
    "stale": {"type": "string", "enum": ["any", "only", "exclude"], "description": "` + asSearchDesc + `"},
    "created_after": {"type": "string", "description": "` + asSearchDesc + `"},
    "created_before": {"type": "string", "description": "` + asSearchDesc + `"}
  },
  "required": ["bundle", "needle"],
  "additionalProperties": false
}`

// editItemProperties is the same edit as an item of `items` takes it: the same types and the same bounds, and
// a description that sends to the single form's — the catalog is read on every turn, and pays for every byte.
const editItemProperties = `
    "path": {"type": "string"},
    "section": {"type": "string", "maxLength": 4096, "description": "As the single form takes it"},
    "content": {"type": "string", "description": "As the single form takes it"},
    "append": {"type": "boolean", "description": "As the single form takes it"},
    "delete": {"type": "boolean", "description": "As the single form takes it"},
    "rename": {"type": "string", "description": "As the single form takes it"},
    "find": {"type": "string", "minLength": 1, "maxLength": 4096, "description": "As the single form takes it"},
    "replace_with": {"type": "string", "maxLength": 4194304, "description": "As the single form takes it"},
    "all": {"type": "boolean", "description": "As the single form takes it"},
    "set": {"type": "object", "minProperties": 1, "maxProperties": 1, "additionalProperties": {"type": "string", "maxLength": 4194304}, "description": "As the single form takes it"},
    "clear": {"type": "string", "minLength": 1, "maxLength": 256, "description": "As the single form takes it"},
    "move": {"type": "string", "enum": ["up", "down", "under"], "description": "As the single form takes it"},
    "under": {"type": "string", "description": "As the single form takes it"},
    "expected_version": {"type": "integer", "minimum": 1, "description": "As the single form takes it"}
`

// editProperties is memory_edit's one edit, the service's Edit model field by field: at the top level the single
// form takes it, and an item of `items` takes the same, the bundle said once for the batch.
const editProperties = `
    "path": {"type": "string"},
    "section": {"type": "string", "maxLength": 4096, "description": "` + descSection + `; with append, the heading to add"},
    "content": {"type": "string", "description": "The section's new text; not with delete or rename"},
    "append": {"type": "boolean", "description": "A new section with this heading at the end of the body; the heading must not exist"},
    "delete": {"type": "boolean", "description": "Remove the section with everything under it"},
    "rename": {"type": "string", "description": "A new heading text; the section's text stays"},
    "find": {"type": "string", "minLength": 1, "maxLength": 4096, "description": "A literal text to replace in the section named by section: bytes, case-sensitive, across lines; never the heading or frontmatter. Takes replace_with and a section"},
    "replace_with": {"type": "string", "maxLength": 4194304, "description": "What find becomes; \"\" removes it. find must stand once in the section, else name all"},
    "all": {"type": "boolean", "description": "Every occurrence of find; without it find must stand exactly once"},
    "set": {"type": "object", "minProperties": 1, "maxProperties": 1, "additionalProperties": {"type": "string", "maxLength": 4194304}, "description": "Set one frontmatter key, a plain name — one key of at most 256 characters: {key: value}; the value is one line as you write it, and capsa quotes nothing. An existing key's line is replaced, a new one added last. Alone: no section operation"},
    "clear": {"type": "string", "minLength": 1, "maxLength": 256, "description": "Remove this frontmatter key and the lines of its block value; the key must exist. Alone: no section operation"},
    "move": {"type": "string", "enum": ["up", "down", "under"], "description": "Move the section's block, subsections included: up or down, trading places with a sibling; under: the last child of the heading in under. Relative: up twice moves twice. Alone: no other operation"},
    "under": {"type": "string", "description": "With move under: the new parent's heading, as section names one; the moved heading takes its level plus one"},
    "expected_version": {"type": "integer", "minimum": 1, "description": "` + descExpectedVersion + `"}
`

// editSchema is memory_edit's input: the single form as it was, or `items` — a batch of edits, each one edit as
// the single form takes it (docs/mcp.md §6).
const editSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "maxLength": 100},
` + editProperties + `,
    "items": {"type": "array", "minItems": 1, "maxItems": 16, "description": "A batch, 1 to 16: each item one edit exactly as the single form takes it, its path with it, made in the items' order — each its own write, its own audit row, its own expected_version. A refused item refuses itself alone and the others stand. Takes no edit of its own at the top level", "items": {
      "type": "object",
      "properties": {
` + editItemProperties + `
      },
      "required": ["path"],
      "additionalProperties": false
    }}
  },
  "required": ["bundle"],
  "additionalProperties": false,
  "allOf": [{"if": {"required": ["items"]}, "then": {
    "properties": {"path": false, "section": false, "content": false, "append": false, "delete": false, "rename": false, "find": false, "replace_with": false, "all": false, "set": false, "clear": false, "move": false, "under": false, "expected_version": false}
  }, "else": {"required": ["path"], "properties": {"items": false}}}]
}`

const lintSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "maxLength": 100, "description": "A stored bundle; never together with content"},
    "path": {"type": "string", "description": "With bundle: that concept only; with content: the draft's id"},
    "content": {"type": "string", "description": "A draft file; one file's rules only"},
    "fix": {"type": "string", "enum": ["none", "dry_run", "apply"], "description": "dry_run shows the safe fixes; apply stores them (write scope, a whole bundle)"}
  },
  "anyOf": [{"required": ["bundle"]}, {"required": ["content"]}],
  "additionalProperties": false
}`
