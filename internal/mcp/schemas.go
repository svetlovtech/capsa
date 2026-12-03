package mcp

// The input schemas of the tools, JSON Schema 2020-12 as the clients see
// them. Each tool's arguments are validated against its schema before the
// handler runs, then unmarshaled into the tool's input type (tools.go): the
// two must agree on every property. additionalProperties is false on purpose:
// a misspelled argument is an error, not a silently ignored one.
//
// Output schemas are not written here: the SDK derives them from each
// handler's output type, so they cannot drift from the code.
//
// A path is a concept id: the bundle-relative file path without ".md".

const searchSchema = `{
  "type": "object",
  "properties": {
    "query": {"type": "string", "minLength": 1, "description": "Any language"},
    "bundle": {"type": "string", "description": "Omit to search every bundle this token may read"},
    "type": {"type": "string", "description": "OKF type, e.g. Service"},
    "tags": {"type": "array", "items": {"type": "string"}, "description": "Any of these tags"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 50, "description": "Chunks; default 8"},
    "include_deprecated": {"type": "boolean"}
  },
  "required": ["query"],
  "additionalProperties": false
}`

const getSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"},
    "path": {"type": "string"},
    "offset": {"type": "integer", "minimum": 0, "description": "Byte offset; the next_offset of a truncated answer"},
    "limit": {"type": "integer", "minimum": 1, "description": "Max bytes of content"}
  },
  "required": ["bundle", "path"],
  "additionalProperties": false
}`

const listSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"},
    "prefix": {"type": "string", "description": "e.g. services/"},
    "include_deprecated": {"type": "boolean"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 500, "description": "Default 100"},
    "cursor": {"type": "string", "description": "The previous page's next_cursor"}
  },
  "required": ["bundle"],
  "additionalProperties": false
}`

const rememberSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"},
    "text": {"type": "string", "minLength": 1, "maxLength": 65536, "description": "A few sentences: dates, names, outcomes"}
  },
  "required": ["bundle", "text"],
  "additionalProperties": false
}`

const putSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"},
    "path": {"type": "string"},
    "content": {"type": "string", "minLength": 1, "description": "The whole file: ---, frontmatter with a type, ---, markdown"}
  },
  "required": ["bundle", "path", "content"],
  "additionalProperties": false
}`

const deprecateSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"},
    "path": {"type": "string"},
    "superseded_by": {"type": "string", "description": "The concept that replaces it, if any"}
  },
  "required": ["bundle", "path"],
  "additionalProperties": false
}`

// expectedVersion is the property memory_put and memory_deprecate gain with
// the service's version check. Registered with it, not before: an argument a
// tool takes and ignores would be a promise broken.
const expectedVersion = `,"expected_version": {"type": "integer", "minimum": 0, "description": "The version the concept must be at (0: it must not exist yet); another version is a conflict and nothing changes"}`

// changesSchema is memory_changes' input: the feed of what changed, oldest
// first, from a cursor. The tool is registered once the service has Changes.
const changesSchema = `{
  "type": "object",
  "properties": {
    "since": {"type": "string", "description": "The next_cursor of the last page read; absent: the newest changes"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 500, "description": "Max changes in one page (default 100)"},
    "bundle": {"type": "string", "description": "Only the changes of this bundle slug"}
  },
  "additionalProperties": false
}`

const whoamiSchema = `{
  "type": "object",
  "properties": {},
  "additionalProperties": false
}`

// editSchema is memory_edit's input: the service's Edit model field by field.
// The tool is registered once the service has EditConcept.
const editSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"},
    "path": {"type": "string"},
    "section": {"type": "string", "description": "Heading text without its #s, e.g. Rollback"},
    "content": {"type": "string", "description": "The section's new markdown"},
    "append": {"type": "boolean", "description": "Append to the section instead of replacing it"},
    "expected_version": {"type": "integer", "minimum": 1, "description": "Must be the current version, or nothing changes"}
  },
  "required": ["bundle", "path", "section", "content"],
  "additionalProperties": false
}`

const lintSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "description": "Lint this stored bundle"},
    "path": {"type": "string", "description": "With bundle: that concept only. With content: the draft's id"},
    "content": {"type": "string", "description": "A draft to check before memory_put: one file's rules only"},
    "fix": {"type": "string", "enum": ["none", "dry_run", "apply"], "description": "apply stores the safe fixes as new versions (write scope, a whole bundle); dry_run shows them"}
  },
  "anyOf": [{"required": ["bundle"]}, {"required": ["content"]}],
  "additionalProperties": false
}`

const taskCreateSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"},
    "title": {"type": "string", "minLength": 1, "description": "One line"},
    "description": {"type": "string", "description": "One sentence"},
    "path": {"type": "string", "description": "Omit for tasks/<slug of the title>"},
    "depends_on": {"type": "array", "items": {"type": "string"}, "description": "Tasks that must be done before this one can be claimed"},
    "body": {"type": "string", "description": "The work, as markdown"}
  },
  "required": ["bundle", "title"],
  "additionalProperties": false
}`

const taskListSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"},
    "status": {"type": "string", "enum": ["open", "in_progress", "done", "failed", "cancelled"]},
    "prefix": {"type": "string", "description": "A path prefix"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 200, "description": "Default 50"},
    "cursor": {"type": "string", "description": "The previous page's next_cursor"}
  },
  "required": ["bundle"],
  "additionalProperties": false
}`

const taskClaimSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"},
    "path": {"type": "string", "description": "This task; renewed when this token already holds it"},
    "next": {"type": "boolean", "description": "The next ready task under prefix, instead of path"},
    "prefix": {"type": "string", "description": "A path prefix"},
    "holder": {"type": "string", "maxLength": 100, "description": "A name for the lease; default the token's name"}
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
    "action": {"type": "string", "enum": ["complete", "fail", "release"]},
    "reason": {"type": "string", "description": "With fail: why, stored under ## Outcome"}
  },
  "required": ["bundle", "path", "action"],
  "additionalProperties": false
}`

const skillListSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"}
  },
  "required": ["bundle"],
  "additionalProperties": false
}`

const skillGetSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"},
    "name": {"type": "string", "description": "Skill name, or a concept id"},
    "offset": {"type": "integer", "minimum": 0, "description": "Byte offset; the next_offset of a truncated answer"},
    "limit": {"type": "integer", "minimum": 1, "description": "Max bytes of content"}
  },
  "required": ["bundle", "name"],
  "additionalProperties": false
}`

const skillPutSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"},
    "name": {"type": "string", "pattern": "^[a-z0-9-]{1,64}$"},
    "description": {"type": "string", "minLength": 1, "description": "One sentence: when to use it"},
    "body": {"type": "string", "description": "The instructions, as markdown"},
    "expected_version": {"type": "integer", "minimum": 0, "description": "The stored version an update expects; 0 or omit: no check"}
  },
  "required": ["bundle", "name", "description", "body"],
  "additionalProperties": false
}`

const skillDeprecateSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string"},
    "name": {"type": "string"},
    "superseded_by": {"type": "string", "description": "What replaces it, if any"}
  },
  "required": ["bundle", "name"],
  "additionalProperties": false
}`
