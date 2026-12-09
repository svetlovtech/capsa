package mcp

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
    "query": {"type": "string", "minLength": 1, "description": "Any language the embedding model covers"},
    "bundle": {"type": "string", "description": "Omit: every bundle this token may read"},
    "type": {"type": "string", "description": "An OKF type, e.g. Service; case-sensitive"},
    "tags": {"type": "array", "items": {"type": "string"}, "description": "Any of these tags"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 50, "description": "Chunks, 1 to 50; default 8"},
    "include_deprecated": {"type": "boolean"},
    "path_prefix": {"type": "string", "minLength": 1, "description": "Only the concepts whose path starts with it, e.g. facts/"},
    "stale": {"type": "string", "enum": ["any", "only", "exclude"], "description": "only: concepts whose stale_after has passed or is malformed; exclude: none of those; any, the default"},
    "fields": {"type": "array", "items": {"type": "string", "enum": ["bundle", "path", "type", "title", "description", "status", "trust_tier", "stale", "heading", "text", "score", "version"]}, "uniqueItems": true, "minItems": 1, "description": "Only these keys of each hit; absent: every key. path and score is the search-then-get pattern"}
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
    "version": {"type": "integer", "minimum": 1, "description": "The file as this version wrote it, under the concept's fields as they stand; the answer adds latest_version and current"}
  },
  "required": ["bundle", "path"],
  "additionalProperties": false
}`

const listSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"},
    "prefix": {"type": "string", "description": "A path prefix, e.g. services/"},
    "include_deprecated": {"type": "boolean"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 500, "description": "Rows per page, 1 to 500; default 100"},
    "cursor": {"type": "string", "description": "The previous page's next_cursor"},
    "fields": {"type": "array", "items": {"type": "string", "enum": ["bundle_id", "path", "type", "title", "description", "status", "version", "updated_at"]}, "uniqueItems": true, "minItems": 1, "description": "Only these keys of each row; absent: every key, the slim five on a default page of over 50 rows"}
  },
  "required": ["bundle"],
  "additionalProperties": false
}`

const rememberSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"},
    "text": {"type": "string", "minLength": 1, "maxLength": 65536, "description": "The note, in a few sentences"}
  },
  "required": ["bundle", "text"],
  "additionalProperties": false
}`

const putSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"},
    "path": {"type": "string"},
    "content": {"type": "string", "minLength": 1, "description": "The whole file: ---, frontmatter with a type, ---, markdown"}` + expectedVersion + derivedFromProperty + `
  },
  "required": ["bundle", "path", "content"],
  "additionalProperties": false
}`

const deprecateSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"},
    "path": {"type": "string"},
    "superseded_by": {"type": "string", "description": "The replacing concept, if any"},
    "expected_version": {"type": "integer", "minimum": 1, "description": "Must be the stored version; absent: no check"}
  },
  "required": ["bundle", "path"],
  "additionalProperties": false
}`

// expectedVersion is memory_store's `expected_version` property: absent is no check, 0 is create-only,
// n must be the stored version. A deprecation or an edit makes no sense for a concept that does not
// exist, so their properties have a minimum of 1.
const expectedVersion = `,"expected_version": {"type": "integer", "minimum": 0, "description": "Absent: no check. 0: the concept must not exist. n: the stored version the write expects"}`

// changesSchema is memory_changes' input: the feed of what changed, oldest first, from a cursor (an
// integer, the audit row's id) or from a time (since_time, for a client that kept no cursor). Neither
// given is a baseline at the head; both is refused by the tool, as is a time that does not parse: the
// schema names the shape and enforces none of it.
const changesSchema = `{
  "type": "object",
  "properties": {
    "since": {"type": "integer", "minimum": 0, "description": "The last page's next_cursor; 0 is the beginning; absent: a baseline at the head (no changes, next_cursor = the head)"},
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
// a line of figures a bundle, of every bundle the token may read.
const healthSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "description": "The bundle's slug; absent: one line of figures a bundle, for every bundle this token may read"}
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
    "stale": {"type": "string", "enum": ["any", "only", "exclude"], "description": "only: concepts whose stale_after has passed or is malformed; exclude: none of those; any, the default"}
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
    "expected_version": {"type": "integer", "minimum": 1, "description": "Must be the stored version; absent: no check"}` + derivedFromProperty + `
  },
  "required": ["bundle", "path", "section"],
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
    "body": {"type": "string", "description": "The work, as markdown"},
    "derived_from": {"type": "array", "items": {"type": "integer", "minimum": 1}, "minItems": 1, "maxItems": 200, "description": "Episodes this task comes from; cited on it as x-capsa-derived-from"}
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

// The consolidation queue (the `consolidate` group). capsa proposes and records, the agent decides:
// the inbox lists what waits next to what it is nearest to, the mark records the outcome. No schema
// here has a free-text field — an audit row carries identifiers only.

// inboxSchema is memory_inbox's input: a page of the queue (bundle, limit,
// cursor), the waiting episodes found by words (bundle, q, limit), or one
// episode in a window (episode, offset, limit_bytes). The forms are told
// apart by q and episode; the handler refuses the mixes the schema cannot.
const inboxSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 100, "description": "Episodes per page, 1 to 100; default 50"},
    "cursor": {"type": "string", "description": "The previous page's next_cursor"},
    "episode": {"type": "integer", "minimum": 1, "description": "One episode by its id instead of a page: the rest of a truncated one"},
    "offset": {"type": "integer", "minimum": 0, "description": "With episode: where the text starts (a truncated episode's next_offset)"},
    "limit_bytes": {"type": "integer", "minimum": 1, "maximum": 65536, "description": "With episode: the most text to return"},
    "q": {"type": "string", "minLength": 1, "maxLength": 200, "description": "Words to find among the waiting episodes (BM25, nothing embedded): one page of the best limit hits, best first, no cursor — narrow the words to see others"}
  },
  "required": ["bundle"],
  "additionalProperties": false
}`

// consolidateSchema is memory_consolidate's input. The cross-field rules —
// paths with applied, task with review, neither with noop — are the
// handler's: a schema cannot say them.
const consolidateSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"},
    "episodes": {"type": "array", "items": {"type": "integer", "minimum": 1}, "minItems": 1, "maxItems": 200, "uniqueItems": true, "description": "The episode ids this outcome is for"},
    "outcome": {"type": "string", "enum": ["applied", "noop", "review"], "description": "applied: concepts were written (paths). noop: nothing to add. review: a task holds it (task)"},
    "paths": {"type": "array", "items": {"type": "string", "minLength": 1}, "maxItems": 200, "uniqueItems": true, "description": "The concepts written for these episodes; required with applied"},
    "task": {"type": "string", "minLength": 1, "description": "The review task's path; required with review"}
  },
  "required": ["bundle", "episodes", "outcome"],
  "additionalProperties": false
}`

// derivedFromProperty is `derived_from` on memory_store and memory_edit: the episodes a write
// consolidates, stored in the file as x-capsa-derived-from — the service's DerivedFrom.
const derivedFromProperty = `,"derived_from": {"type": "array", "items": {"type": "integer", "minimum": 1}, "minItems": 1, "maxItems": 200, "description": "Episodes this write consolidates; stored as x-capsa-derived-from"}`
