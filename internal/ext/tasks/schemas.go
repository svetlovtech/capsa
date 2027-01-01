package tasks

// The five tools' input schemas: closed objects, every property described, every bound written — the door's
// rule for a schema (internal/mcp/schemas.go), and the same bytes as before the rows were the plugin's.

const taskCreateSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "maxLength": 100},
    "title": {"type": "string", "minLength": 1, "description": "One line"},
    "description": {"type": "string", "description": "One sentence: what it is; the work goes in body"},
    "path": {"type": "string", "description": "Omit: tasks/<slug of the title>"},
    "depends_on": {"type": "array", "items": {"type": "string"}, "description": "Tasks to finish first, by id"},
    "body": {"type": "string", "description": "The work, as markdown"},
    "assign": {"type": "string", "minLength": 1, "maxLength": 64, "pattern": "^[A-Za-z0-9._@-]{1,64}$", "description": "The addressee: the login of an account of this installation given the bundle — an administrator on any; leave out for whoever asks"}
  },
  "required": ["bundle", "title"],
  "additionalProperties": false
}`

const taskListSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "maxLength": 100, "description": "The bundle to list; leave out only with assignee"},
    "assignee": {"type": "string", "minLength": 1, "maxLength": 64, "pattern": "^[A-Za-z0-9._@-]{1,64}$", "description": "The account the tasks are addressed to: a login, or mine for the account your token was made for; unassigned: the tasks addressed to nobody. With it, and no bundle: every bundle you read, by slug"},
    "status": {"type": "string", "enum": ["open", "in_progress", "done", "failed", "cancelled", "all"], "description": "Default: open"},
    "prefix": {"type": "string", "description": "A path prefix"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 200, "description": "Tasks per page, 1 to 200; default 50"},
    "cursor": {"type": "string", "description": "The previous page's next_cursor"},
    "fields": {"type": "array", "items": {"type": "string", "enum": ["bundle", "path", "title", "status", "version", "depends_on", "blocked_by", "ready", "lease", "notes", "rank", "assign", "receipt", "receipt_reason"]}, "description": "The keys each row answers; leave out for the whole row"},
    "view": {"type": "string", "enum": ["board"], "description": "board: the board's ready tasks alone, the first of them in path order — the scope's readiness, any addressee: a ready task addressed to another account stands there and task_claim next passes it; counts are in every answer"}
  },
  "anyOf": [{"required": ["bundle"]}, {"required": ["assignee"]}],
  "additionalProperties": false
}`

const taskClaimSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "maxLength": 100},
    "path": {"type": "string", "description": "This task (renews when this token holds it)"},
    "next": {"type": "boolean", "description": "The next ready task under prefix, instead of path"},
    "prefix": {"type": "string", "description": "A path prefix"},
    "holder": {"type": "string", "maxLength": 100, "description": "A lease name; default the token's name"},
    "session": {"type": "string", "maxLength": 100, "pattern": "^[A-Za-z0-9._@:-]{1,100}$", "description": "Your session's id, if your shell showed it (OPENCODE_SESSION_ID); else leave out"},
    "harness": {"type": "string", "maxLength": 100, "pattern": "^[A-Za-z0-9._@:-]{1,100}$", "description": "The agent you run as, if you know it; the client's own name wins"},
    "machine": {"type": "string", "maxLength": 100, "pattern": "^[A-Za-z0-9._@:-]{1,100}$", "description": "This machine's name, if your shell showed it (hostname); else leave out"},
    "context": {"type": "boolean", "description": "Also answer what the memory holds on the task: the concepts nearest to its title, each with the passage the search matched, and its dependencies (one search)"}
  },
  "required": ["bundle"],
  "additionalProperties": false
}`

const taskUpdateSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "maxLength": 100},
    "path": {"type": "string"},
    "action": {"type": "string", "enum": ["complete", "fail", "cancel", "assign", "seen", "declined", "release", "reopen"]},
    "assign": {"type": "string", "maxLength": 64, "pattern": "^[A-Za-z0-9._@-]{0,64}$", "description": "With assign: the addressee's login, an account of this installation given the bundle; an empty string clears the addressee"},
    "reason": {"type": "string", "description": "With fail: why (stored under ## Outcome); with declined: why you decline, required — 1 to 2000 characters after trimming (stored under x-capsa-receipt-reason)"},
    "note": {"type": "string", "minLength": 1, "maxLength": 2000, "description": "With complete or fail: the task's last note, as task_note writes it, before the transition (1 to 2000 characters after trimming)"},
    "handoff": {"type": "string", "minLength": 1, "maxLength": 2000, "description": "With release alone: where you stopped and what is next, a note the next holder reads on the claim (1 to 2000 characters after trimming)"}
  },
  "required": ["bundle", "path", "action"],
  "additionalProperties": false
}`

const taskNoteSchema = `{
  "type": "object",
  "properties": {
    "bundle": {"type": "string", "maxLength": 100},
    "path": {"type": "string"},
    "text": {"type": "string", "minLength": 1, "maxLength": 2000, "description": "Where you stopped, for the next holder: 1 to 2000 characters after trimming"}
  },
  "required": ["bundle", "path", "text"],
  "additionalProperties": false
}`
