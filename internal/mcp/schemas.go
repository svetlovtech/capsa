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
    "query": {"type": "string", "minLength": 1, "description": "What to look for, in any language"},
    "bundle": {"type": "string", "description": "Bundle slug to search in; omit to search every bundle this token may read"},
    "type": {"type": "string", "description": "Only concepts of this OKF type (e.g. Host, Service, Playbook)"},
    "tags": {"type": "array", "items": {"type": "string"}, "description": "Only concepts carrying at least one of these tags"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 50, "description": "Max chunks to return (default 8)"},
    "include_deprecated": {"type": "boolean", "description": "Also return deprecated concepts (default false)"}
  },
  "required": ["query"],
  "additionalProperties": false
}`

const getSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "description": "Bundle slug"},
    "path": {"type": "string", "description": "Concept id (e.g. services/chat)"},
    "offset": {"type": "integer", "minimum": 0, "description": "Byte offset into the file where content starts (default 0): the next_offset of a truncated answer"},
    "limit": {"type": "integer", "minimum": 1, "description": "Max bytes of content to return (default: the whole file, within the byte budget)"}
  },
  "required": ["bundle", "path"],
  "additionalProperties": false
}`

const listSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "description": "Bundle slug"},
    "prefix": {"type": "string", "description": "Only concepts whose path starts with this prefix (e.g. services/)"},
    "include_deprecated": {"type": "boolean", "description": "Also list deprecated concepts (default false)"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 500, "description": "Max concepts in one page (default 100)"},
    "cursor": {"type": "string", "description": "The next_cursor of the previous page"}
  },
  "required": ["bundle"],
  "additionalProperties": false
}`

const rememberSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "description": "Bundle slug to attach the note to"},
    "text": {"type": "string", "minLength": 1, "maxLength": 65536, "description": "The note: a few sentences with the facts worth keeping (dates, names, outcomes)"}
  },
  "required": ["bundle", "text"],
  "additionalProperties": false
}`

const putSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "description": "Bundle slug"},
    "path": {"type": "string", "description": "Concept id (e.g. howto/deploy-memory)"},
    "content": {"type": "string", "minLength": 1, "description": "The whole file: '---', YAML frontmatter with at least a type, '---', then the markdown body"}
  },
  "required": ["bundle", "path", "content"],
  "additionalProperties": false
}`

const deprecateSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "description": "Bundle slug"},
    "path": {"type": "string", "description": "Concept id to retire"},
    "superseded_by": {"type": "string", "description": "Concept id that replaces it, if any"}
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
    "bundle": {"type": "string", "description": "Bundle slug"},
    "path": {"type": "string", "description": "Concept id"},
    "section": {"type": "string", "description": "The heading text of the section to edit, without its #'s (e.g. Rollback)"},
    "content": {"type": "string", "description": "The section's new text (markdown), or the text to append"},
    "append": {"type": "boolean", "description": "Append the text to the section instead of replacing it (default false)"},
    "expected_version": {"type": "integer", "minimum": 1, "description": "The version the concept must be at; another version is a conflict and nothing changes"}
  },
  "required": ["bundle", "path", "section", "content"],
  "additionalProperties": false
}`

const lintSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "description": "Bundle slug: lint the stored bundle"},
    "path": {"type": "string", "description": "With bundle: lint that concept only. With content: the draft's concept id"},
    "content": {"type": "string", "description": "A draft OKF file to check before memory_put: the rules of one file run, not those that need the bundle"},
    "fix": {"type": "string", "enum": ["none", "dry_run", "apply"], "description": "none (default): the report. dry_run: what apply would change. apply: store the safe fixes as new versions (needs the write scope; a bundle only, no path)"}
  },
  "anyOf": [{"required": ["bundle"]}, {"required": ["content"]}],
  "additionalProperties": false
}`

const taskCreateSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "description": "Bundle slug"},
    "title": {"type": "string", "minLength": 1, "description": "What has to happen, in one line"},
    "description": {"type": "string", "description": "One sentence on what the task is"},
    "path": {"type": "string", "description": "Concept id; omit for tasks/<slug of the title>"},
    "depends_on": {"type": "array", "items": {"type": "string"}, "description": "Concept ids of tasks that must be done before this one can be claimed"},
    "body": {"type": "string", "description": "The work, as markdown: what to do, in which order, what done means"}
  },
  "required": ["bundle", "title"],
  "additionalProperties": false
}`

const taskListSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "description": "Bundle slug"},
    "status": {"type": "string", "enum": ["open", "in_progress", "done", "failed", "cancelled"], "description": "Only tasks in this status"},
    "prefix": {"type": "string", "description": "Only tasks whose path starts with this prefix"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 200, "description": "Max tasks in one page (default 50)"},
    "cursor": {"type": "string", "description": "The next_cursor of the previous page"}
  },
  "required": ["bundle"],
  "additionalProperties": false
}`

const taskClaimSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "description": "Bundle slug"},
    "path": {"type": "string", "description": "Claim this task (renewed when this token already holds it)"},
    "next": {"type": "boolean", "description": "Claim the next ready task under prefix instead of path"},
    "prefix": {"type": "string", "description": "With next: only tasks whose path starts with this prefix"},
    "holder": {"type": "string", "maxLength": 100, "description": "A name for the lease, shown in listings (default: the token's name)"}
  },
  "required": ["bundle"],
  "oneOf": [{"required": ["path"]}, {"required": ["next"]}],
  "additionalProperties": false
}`

const taskUpdateSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "description": "Bundle slug"},
    "path": {"type": "string", "description": "The claimed task"},
    "action": {"type": "string", "enum": ["complete", "fail", "release"], "description": "complete: done. fail: failed, with reason. release: back to open"},
    "reason": {"type": "string", "description": "With fail: why, stored under ## Outcome in the body"}
  },
  "required": ["bundle", "path", "action"],
  "additionalProperties": false
}`

const skillListSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "description": "Bundle slug"}
  },
  "required": ["bundle"],
  "additionalProperties": false
}`

const skillGetSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "description": "Bundle slug"},
    "name": {"type": "string", "description": "Skill name (or a concept id, for a skill stored under another path)"},
    "offset": {"type": "integer", "minimum": 0, "description": "Byte offset into the file where content starts (default 0)"},
    "limit": {"type": "integer", "minimum": 1, "description": "Max bytes of content to return (default: the whole file, within the byte budget)"}
  },
  "required": ["bundle", "name"],
  "additionalProperties": false
}`

const skillPutSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "description": "Bundle slug"},
    "name": {"type": "string", "pattern": "^[a-z0-9-]{1,64}$", "description": "Skill name: 1..64 characters of a-z, 0-9 and -"},
    "description": {"type": "string", "minLength": 1, "description": "One sentence: when to use the skill"},
    "body": {"type": "string", "description": "The instruction text an agent follows, as markdown"},
    "expected_version": {"type": "integer", "minimum": 0, "description": "The stored version an update expects; omit (0) for no check. Another version is a conflict and nothing changes"}
  },
  "required": ["bundle", "name", "description", "body"],
  "additionalProperties": false
}`

const skillDeprecateSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "description": "Bundle slug"},
    "name": {"type": "string", "description": "Skill name"},
    "superseded_by": {"type": "string", "description": "What replaces it, if anything"}
  },
  "required": ["bundle", "name"],
  "additionalProperties": false
}`
