package mcp

import (
	"encoding/json"
	"maps"
)

// The input schemas of the tools, JSON Schema 2020-12 as the clients see them. Each tool's arguments are
// validated against its schema before the handler runs, then unmarshaled into the tool's input type
// (tools.go): the two must agree on every property. additionalProperties is false on purpose: a
// misspelled argument is an error, not a silently ignored one.
//
// Output schemas are not written here: the SDK derives them from each handler's output type, so they
// cannot drift from the code. A path is a concept id: the bundle-relative file path without ".md".

const searchSchema = `{
  "type": "object",
  "properties": {
    "query": {"type": "string", "minLength": 1, "description": "Any language the embedding model covers; longer than 8192 characters is searched as its first 8192"},
    "bundle": {"type": "string", "description": "Omit: every bundle this token may read"},
    "type": {"type": "string", "description": "An OKF type, e.g. Service; case-sensitive"},
    "tags": {"type": "array", "items": {"type": "string"}, "description": "Any of these tags"},
    "tags_match": {"type": "string", "enum": ["any", "all"], "description": "all: a concept must carry every tag of tags; any, the default: one of them is enough"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 50, "description": "Chunks, 1 to 50; default 20"},
    "mode": {"type": "string", "enum": ["hybrid", "vector", "word"], "description": "hybrid, the default: both searches at once, fused by reciprocal rank; vector: meaning only, needs the embeddings model; word: BM25 over the words, no model"},
    "include_deprecated": {"type": "boolean"},
    "path_prefix": {"type": "string", "minLength": 1, "description": "Only the concepts whose path starts with it, e.g. facts/"},
    "stale": {"type": "string", "enum": ["any", "only", "exclude"], "description": "only: concepts whose stale_after has passed or is malformed; exclude: none of those; any, the default"},
    "created_after": {"type": "string", "description": "Only concepts first written in the store at or after this time: RFC 3339 with an offset, or a full date, its midnight UTC"},
    "created_before": {"type": "string", "description": "Only concepts first written in the store at or before this time: the same two shapes"},
    "updated_after": {"type": "string", "description": "Only concepts last changed in the store at or after this time: the store's time of the concept's last write, never a document's own date; the same two shapes as created_after"},
    "updated_before": {"type": "string", "description": "Only concepts last changed in the store at or before this time: the same two shapes"},
    "exclude_path_prefixes": {"type": "array", "items": {"type": "string", "minLength": 1, "maxLength": 256}, "maxItems": 16, "description": "Never the concepts whose path starts with any of them, at most 16 of 256 characters; with path_prefix both hold: inside the one, outside the others"},
    "source": {"type": "string", "minLength": 1, "maxLength": 256, "description": "Only the concepts with a sources entry whose resource starts with it, as path_prefix stands to a path; a concept with no entry is left out"},
    "generated_after": {"type": "string", "description": "Only the documents whose frontmatter carries generated.at at or after this time: the document's own date, not the store's; the same two shapes as created_after. A concept without the stamp is left out"},
    "generated_before": {"type": "string", "description": "Only the documents whose generated.at is at or before this time: the same two shapes"},
    "where": {"type": "object", "additionalProperties": {"type": "string", "maxLength": 256}, "maxProperties": 16, "description": "Only concepts whose frontmatter carries every key with the value as its scalar text (at most 16 keys of 256 characters), e.g. {\"status\": \"active\"}; a key whose stored value is not a scalar never matches"},
    "fields": {"type": "array", "items": {"type": "string", "enum": ["bundle", "path", "type", "title", "description", "status", "trust_tier", "stale", "heading", "text", "score", "version", "snippet", "links", "tags", "updated"]}, "uniqueItems": true, "minItems": 1, "description": "Only these keys of each hit; absent: every key but text — with a snippet of the match, the links both ways, the tags and the time of the last change. text brings the passage; path and score is the search-then-get pattern"}
  },
  "required": ["query"],
  "additionalProperties": false
}`

const getSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"},
    "path": {"type": "string"},
    "near": {"type": "boolean", "description": "Also answer the concept's three nearest by their vectors"},
    "offset": {"type": "integer", "minimum": 0, "description": "Byte offset; next_offset of a trimmed answer"},
    "limit": {"type": "integer", "minimum": 1, "description": "Max content bytes"},
    "section": {"type": "string", "minLength": 1, "description": "One section by its heading, e.g. Rollback, or Parent > Child; offset and limit are the section's"},
    "version": {"type": "integer", "minimum": 1, "description": "The file as this version wrote it, under the concept's fields as they stand; the answer adds latest_version and current"},
    "inspect": {"type": "boolean", "description": "A look, not a use: the reads are answered as they stand, no opening is counted and the journal keeps no row — a curation's read"},
    "outline": {"type": "boolean", "description": "The headings in their order, each {heading, level, bytes}, and no content; with section, the headings under it alone. Takes neither offset nor limit"},
    "paths": {"type": "array", "items": {"type": "string", "minLength": 1}, "minItems": 1, "maxItems": 20, "description": "Up to 20 paths of the bundle in place of path: documents, one entry per path as path alone answers, one that cannot be read with error. Takes neither offset nor limit, and not sections"},
    "sections": {"type": "array", "items": {"type": "string", "minLength": 1}, "minItems": 1, "maxItems": 20, "description": "Up to 20 headings of path in place of section: the same list, one entry per heading as path with section answers"}
  },
  "required": ["bundle"],
  "additionalProperties": false
}`

// linksSchema is memory_links' input: a concept by its bundle and path, the way of its links — those that
// leave it, those that reach it, or both — and a page. The page's bounds are the tool's: a hundred links.
const linksSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"},
    "path": {"type": "string"},
    "direction": {"type": "string", "enum": ["out", "in", "both"], "description": "out: the links the concept makes; in: the links that reach it; both, the default"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 100, "description": "Links per page, 1 to 100; default 20"},
    "cursor": {"type": "string", "description": "The previous page's next_cursor; absent: from the first link"}
  },
  "required": ["bundle", "path"],
  "additionalProperties": false
}`

// contextSchema is memory_context's input: the search's choosing arguments as memory_search's schema
// spells them — read from that schema, so a filter added there is the pack's too: never a second
// spelling — without the listing's limit and fields, and with the pack's own four. The properties are
// written in the name's order, so the bytes never depend on a map's.
func contextSchema() json.RawMessage {
	var search struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	if err := json.Unmarshal([]byte(searchSchema), &search); err != nil {
		panic("memory_search's input schema: " + err.Error()) // a constant of this package
	}
	delete(search.Properties, "limit")
	delete(search.Properties, "fields")
	maps.Copy(search.Properties, packProperties)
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

// packProperties are the pack's own four arguments, described as memory_get describes inspect: each a
// bound the schema names.
var packProperties = map[string]json.RawMessage{
	"limit":         json.RawMessage(`{"type":"integer","minimum":1,"maximum":20,"description":"Hits the pack holds, 1 to 20; default 5"}`),
	"passage_bytes": json.RawMessage(`{"type":"integer","minimum":0,"maximum":4000,"description":"Bytes of each hit's passage, 0 to 4000; default 800; 0: no passage — titles, ids and links alone"}`),
	"hops":          json.RawMessage(`{"type":"integer","minimum":0,"maximum":2,"description":"How far the links are walked from each hit, 0 to 2; default 1; 0: no neighbour. A hop holds at most 20 neighbours"}`),
	"inspect":       json.RawMessage(`{"type":"boolean","description":"A look, not a use: no show is counted, the query log keeps no row and the journal none"}`),
}

const listSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"},
    "prefix": {"type": "string", "description": "A path prefix, e.g. services/"},
    "include_deprecated": {"type": "boolean"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 500, "description": "Rows per page, 1 to 500; default 100"},
    "cursor": {"type": "string", "description": "The previous page's next_cursor"},
    "where": {"type": "object", "additionalProperties": {"type": "string", "maxLength": 256}, "maxProperties": 16, "description": "Only concepts whose frontmatter carries every key with the value as its scalar text (at most 16 keys of 256 characters); a key whose stored value is not a scalar never matches"},
    "fields": {"type": "array", "items": {"type": "string", "enum": ["bundle_id", "path", "type", "title", "description", "status", "version", "updated_at", "reads"]}, "uniqueItems": true, "minItems": 1, "description": "Only these keys of each row (reads: its counts of use, zeros when never read); absent: every key — and reads on a listing by reads — the slim five on a default page of over 50 rows"},
    "sort": {"type": "string", "enum": ["path", "use", "opened", "shown", "last_read"], "description": "path, the default; use: the direct reads plus the shows weighed by their place; opened: the direct reads; shown: both legs; last_read: the later stamp, never read the oldest. A listing by a figure answers each row's reads"},
    "order": {"type": "string", "enum": ["asc", "desc"], "description": "asc for path and last_read, desc for the others, by default"},
    "unopened": {"type": "boolean", "description": "Only the concepts never read directly (memory_get)"},
    "unshown": {"type": "boolean", "description": "Only the concepts never in a search's answer"}
  },
  "required": ["bundle"],
  "additionalProperties": false
}`

// contentProperty is memory_store's `content`, the single shape's and an item's of the list: the whole file.
const contentProperty = `{"type": "string", "minLength": 1, "description": "The whole file: ---, frontmatter with a type, ---, markdown"}`

// putSchema is memory_store's input, in one of two shapes: a concept — `path`, `content` and an optional
// `expected_version` — or `items`, 1 to 16 concepts each with the same three. The conditional schema says a
// call gives one shape or the other, and a concept missing its content is refused naming it; the handler
// refuses what the schema could not.
const putSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"},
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
// answered it — with the window of a text the byte budget cut.
const fileSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "description": "The bundle the file was stored in"},
    "path": {"type": "string", "minLength": 1, "description": "The asset's path in the bundle, as memory_attach answered it: the file's name with .md in place of its extension, .md itself left out"},
    "offset": {"type": "integer", "minimum": 0, "description": "Byte offset into the text; next_offset of a truncated answer"},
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
    "bundle": {"type": "string"},
    "url": {"type": "string", "minLength": 1, "description": "The file's address, http or https, on the public Internet: at most three redirects, thirty seconds the whole, CAPSA_FILE_MAX_MB the size; private addresses are refused unless CAPSA_FETCH_ALLOW names them"},
    "path": {"type": "string", "minLength": 1, "description": "Without content_base64: the file's absolute path under a root of CAPSA_FILE_ROOTS. With content_base64: required, the file's name under the bundle — the asset's concept is it with .md in place of its extension"},
    "content_base64": {"type": "string", "minLength": 1, "description": "The file's bytes as base64, at most the base64 of CAPSA_FILE_MAX_MB: stored as an asset — its bytes in the file store CAPSA_FILES_DIR, its text a concept of the type Asset. Takes no url"},
    "mime_type": {"type": "string", "description": "With content_base64: the mime type the client says of the bytes; absent or empty: the bytes decide"},
    "title": {"type": "string", "description": "The Document's or the asset's title; absent or empty: the file's name"}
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
		"bundle":           json.RawMessage(`{"type":"string"}`),
		"path":             json.RawMessage(`{"type":"string"}`),
		"superseded_by":    json.RawMessage(`{"type":"string","description":"The replacing concept, if any: one concept's form alone"}`),
		"expected_version": json.RawMessage(`{"type":"integer","minimum":1,"description":"Must be the stored version; absent: no check. One concept's form alone: by a filter the version is read as each concept stands"}`),
		"confirm":          json.RawMessage(`{"type":"boolean","description":"With a filter: absent is a dry run — the count and the first 20 paths, nothing written; true deprecates every concept the filter keeps, each its own version — at most 200 in one call"}`),
	}
	for _, name := range deprecateChoosing {
		properties[name] = search.Properties[name]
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
    "bundle": {"type": "string"},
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
    "bundle": {"type": "string"},
    "path": {"type": "string"},
    "to": {"type": "string"},
    "expected_version": {"type": "integer", "minimum": 1, "description": "Must be the old path's stored version; absent: no check"}
  },
  "required": ["bundle", "path", "to"],
  "additionalProperties": false
}`

// mergeSchema is memory_merge's input: a bundle and the two paths of one bundle's documents — the one kept and the one
// dropped, named as memory_get names a path — and the kept path's expected version, as every write takes one.
const mergeSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"},
    "keep": {"type": "string"},
    "drop": {"type": "string"},
    "expected_version": {"type": "integer", "minimum": 1, "description": "Must be the kept path's stored version; absent: no check"}
  },
  "required": ["bundle", "keep", "drop"],
  "additionalProperties": false
}`

// expectedVersion is memory_store's `expected_version` property: absent is no check, 0 is create-only,
// n must be the stored version. A deprecation or an edit makes no sense for a concept that does not
// exist, so their properties have a minimum of 1.
const expectedVersion = `,"expected_version": {"type": "integer", "minimum": 0, "description": "Absent: no check. 0: the concept must not exist. n: the stored version the write expects"}`

// changesSchema is memory_changes' input: the feed of what changed, oldest first, from a cursor — an
// integer over one log, or the position's text (cursor) over several — or from a time (since_time, for a
// client that kept no cursor). None given is a baseline at the head; two are refused by the service, as is a
// time that does not parse: the schema names the shape and enforces none of it.
const changesSchema = `{
  "type": "object",
  "properties": {
    "since": {"type": "integer", "minimum": 0, "description": "The last page's next_cursor; 0 is the beginning; absent: a baseline at the head (no changes, next_cursor = the head)"},
    "cursor": {"type": "string", "maxLength": 8192, "description": "The last page's next_cursor when it is a text: a feed over several logs. Not with since or since_time"},
    "since_time": {"type": "string", "description": "A time instead of since, RFC 3339 with an offset: the feed opens at its first change at or after it; no change is: the baseline's page. Not with since"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 500, "description": "Changes per page, 1 to 500; default 100"},
    "bundle": {"type": "string", "description": "Only the changes of this bundle slug"},
    "path": {"type": "string", "minLength": 1, "description": "Only one concept's rows; bundle is named with it"}
  },
  "additionalProperties": false
}`

const whoamiSchema = `{
  "type": "object",
  "properties": {},
  "additionalProperties": false
}`

// healthSchema is memory_health's input: a bundle's slug — or nothing, for
// a line of figures a bundle, of every bundle the token may read — and, with
// a bundle, a review: one reason of it or all, a page at a time.
const healthSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "description": "The bundle's slug; absent: one line of figures a bundle, for every bundle this token may read"},
    "review": {"type": "string", "enum": ["stale", "shared_title", "superseded_loop", "links_to_deprecated", "island", "dangling_link", "all"], "description": "A bundle's review: the candidates of one reason, or all for every reason; needs bundle"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 100, "description": "Candidates per page, 1 to 100; default 50"},
    "cursor": {"type": "string", "description": "The last page's next_cursor; absent: from the start"}
  },
  "additionalProperties": false
}`

// grepSchema is memory_grep's input: a bundle, a needle as written, and how
// its lines are shown. The bounds are the service's: 256 characters in a
// needle, five lines of context, a hundred lines a page.
const grepSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "description": "The bundle's slug"},
    "needle": {"type": "string", "minLength": 1, "maxLength": 256, "description": "The string to find exactly as written, on one line — never a pattern: a.b, ( and * match themselves"},
    "ignore_case": {"type": "boolean", "description": "Fold the case of both sides; default true"},
    "context": {"type": "integer", "minimum": 0, "maximum": 5, "description": "Lines before and after each match; default 2"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 100, "description": "Lines per page, 1 to 100; default 20"},
    "cursor": {"type": "string", "description": "The last page's next_cursor; absent: from the start"},
    "path_prefix": {"type": "string", "minLength": 1, "description": "Only the concepts whose path starts with it, e.g. facts/"},
    "stale": {"type": "string", "enum": ["any", "only", "exclude"], "description": "only: concepts whose stale_after has passed or is malformed; exclude: none of those; any, the default"},
    "created_after": {"type": "string", "description": "Only concepts first written in the store at or after this time: RFC 3339 with an offset, or a full date, its midnight UTC"},
    "created_before": {"type": "string", "description": "Only concepts first written in the store at or before this time: the same two shapes"}
  },
  "required": ["bundle", "needle"],
  "additionalProperties": false
}`

// editSchema is memory_edit's input: the service's Edit model field by field.
const editSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"},
    "path": {"type": "string"},
    "section": {"type": "string", "description": "The section's heading text, e.g. Rollback, or Parent > Child; with append, the heading to add"},
    "content": {"type": "string", "description": "The section's new text; not with delete or rename"},
    "append": {"type": "boolean", "description": "Add a new section with this heading at the end of the body; the heading must not exist yet"},
    "delete": {"type": "boolean", "description": "Remove the section with everything under it"},
    "rename": {"type": "string", "description": "A new heading text; the section's text stays"},
    "find": {"type": "string", "minLength": 1, "maxLength": 4096, "description": "Replace a literal text inside the section: as bytes, case-sensitive, across lines; never the heading or the frontmatter. Takes replace_with, nothing else"},
    "replace_with": {"type": "string", "maxLength": 4194304, "description": "What find becomes, up to 4194304 bytes — the bound of a request; \"\" removes it. find must stand once in the section, else name all"},
    "all": {"type": "boolean", "description": "Replace every occurrence of find in the section; without it find must stand exactly once"},
    "set": {"type": "object", "minProperties": 1, "maxProperties": 1, "additionalProperties": {"type": "string", "maxLength": 4194304}, "description": "Set one key of the frontmatter: {key: value}, one key of at most 256 characters, a plain name; the value is one line as you write it and capsa quotes nothing. An existing key's line is replaced, a new key is added as the last line. Alone: no section operation"},
    "clear": {"type": "string", "minLength": 1, "maxLength": 256, "description": "Remove this key of the frontmatter with the lines of its block value; the key must exist. Alone: no section operation"},
    "move": {"type": "string", "enum": ["up", "down", "under"], "description": "Move the section's block — its heading, its text and its subsections — up or down: it trades places with the previous or the next sibling; under: it becomes the last child of the heading in under. Relative: up twice moves twice. Alone: no other operation argument"},
    "under": {"type": "string", "description": "With move under: the new parent's heading, as section names one; the moved heading takes the parent's level plus one"},
    "expected_version": {"type": "integer", "minimum": 1, "description": "Must be the stored version; absent: no check"}` + `
  },
  "required": ["bundle", "path"],
  "additionalProperties": false
}`

const lintSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "description": "A stored bundle; never together with content"},
    "path": {"type": "string", "description": "With bundle: that concept only; with content: the draft's id"},
    "content": {"type": "string", "description": "A draft file; one file's rules only"},
    "fix": {"type": "string", "enum": ["none", "dry_run", "apply"], "description": "dry_run shows the safe fixes; apply stores them (write scope, a whole bundle)"}
  },
  "anyOf": [{"required": ["bundle"]}, {"required": ["content"]}],
  "additionalProperties": false
}`

const taskCreateSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"},
    "title": {"type": "string", "minLength": 1, "description": "One line"},
    "description": {"type": "string", "description": "One sentence: what it is; the work goes in body"},
    "path": {"type": "string", "description": "Omit: tasks/<slug of the title>"},
    "depends_on": {"type": "array", "items": {"type": "string"}, "description": "Tasks to finish first, by id"},
    "body": {"type": "string", "description": "The work, as markdown"}
  },
  "required": ["bundle", "title"],
  "additionalProperties": false
}`

const taskListSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"},
    "status": {"type": "string", "enum": ["open", "in_progress", "done", "failed", "cancelled", "all"], "description": "Default: open"},
    "prefix": {"type": "string", "description": "A path prefix"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 200, "description": "Tasks per page, 1 to 200; default 50"},
    "cursor": {"type": "string", "description": "The previous page's next_cursor"}
  },
  "required": ["bundle"],
  "additionalProperties": false
}`

const taskClaimSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"},
    "path": {"type": "string", "description": "This task (renews when this token holds it)"},
    "next": {"type": "boolean", "description": "The next ready task under prefix, instead of path"},
    "prefix": {"type": "string", "description": "A path prefix"},
    "holder": {"type": "string", "maxLength": 100, "description": "A lease name; default the token's name"},
    "session": {"type": "string", "maxLength": 100, "pattern": "^[A-Za-z0-9._@:-]{1,100}$", "description": "Your session's id, if your shell showed it (OPENCODE_SESSION_ID); else leave out"},
    "harness": {"type": "string", "maxLength": 100, "pattern": "^[A-Za-z0-9._@:-]{1,100}$", "description": "The agent you run as, if you know it; the client's own name wins"},
    "machine": {"type": "string", "maxLength": 100, "pattern": "^[A-Za-z0-9._@:-]{1,100}$", "description": "This machine's name, if your shell showed it (hostname); else leave out"},
    "context": {"type": "boolean", "description": "Also answer what the memory holds on the task: the concepts nearest to its title and its dependencies (one search)"}
  },
  "required": ["bundle"],
  "oneOf": [{"required": ["path"]}, {"required": ["next"]}],
  "additionalProperties": false
}`

const taskUpdateSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"},
    "path": {"type": "string"},
    "action": {"type": "string", "enum": ["complete", "fail", "cancel", "release", "reopen"]},
    "reason": {"type": "string", "description": "With fail: why (stored under ## Outcome)"},
    "handoff": {"type": "string", "minLength": 1, "maxLength": 2000, "description": "With release alone: where you stopped and what is next, a note the next holder reads on the claim (1 to 2000 characters after trimming)"}
  },
  "required": ["bundle", "path", "action"],
  "additionalProperties": false
}`

const taskNoteSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"},
    "path": {"type": "string"},
    "text": {"type": "string", "minLength": 1, "maxLength": 2000, "description": "Where you stopped, for the next holder: 1 to 2000 characters after trimming"}
  },
  "required": ["bundle", "path", "text"],
  "additionalProperties": false
}`
