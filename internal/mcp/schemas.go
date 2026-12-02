package mcp

// Tool schemas of the memory MCP server, as MCP clients see them. Every tool
// answer is JSON text. Paths are OKF concept ids: the bundle-relative file
// path without ".md" (e.g. "services/chat").

const searchSchema = `{
  "name": "memory_search",
  "annotations": {"readOnlyHint": true},
  "description": "Semantic search over the agent memory (OKF knowledge bases). Finds concepts by meaning, across Russian and English, even when the query shares no keyword with the text. Returns the best-matching chunks with their concept path; call memory_get for a concept's full text. Low_confidence=true means the answer may have nothing behind it: read the chunks before trusting them, or rephrase the query.",
  "inputSchema": {
    "type": "object",
    "properties": {
      "query": {"type": "string", "description": "What to look for, in any language"},
      "bundle": {"type": "string", "description": "Knowledge base slug to search in; omit to search every bundle this token may read"},
      "type": {"type": "string", "description": "Only concepts of this OKF type (e.g. Host, Service, Playbook)"},
      "tags": {"type": "array", "items": {"type": "string"}, "description": "Only concepts carrying at least one of these tags"},
      "limit": {"type": "integer", "minimum": 1, "maximum": 50, "description": "Max chunks to return (default 8)"},
      "include_deprecated": {"type": "boolean", "description": "Also return deprecated concepts (default false)"}
    },
    "required": ["query"]
  }
}`

const getSchema = `{
  "name": "memory_get",
  "annotations": {"readOnlyHint": true},
  "description": "Read one concept of a knowledge base: its whole markdown file (frontmatter + body), its status, trust tier and staleness, and the concepts linked to it.",
  "inputSchema": {
    "type": "object",
    "properties": {
      "bundle": {"type": "string", "description": "Knowledge base slug"},
      "path": {"type": "string", "description": "Concept id: bundle-relative path without .md (e.g. services/chat)"}
    },
    "required": ["bundle", "path"]
  }
}`

const listSchema = `{
  "name": "memory_list",
  "annotations": {"readOnlyHint": true},
  "description": "List the concepts of a knowledge base (optionally under a path prefix): path, type, title, status. Use it to see what a bundle holds before searching.",
  "inputSchema": {
    "type": "object",
    "properties": {
      "bundle": {"type": "string", "description": "Knowledge base slug"},
      "prefix": {"type": "string", "description": "Only concepts whose path starts with this prefix (e.g. services/)"},
      "include_deprecated": {"type": "boolean", "description": "Also list deprecated concepts (default false)"}
    },
    "required": ["bundle"]
  }
}`

const rememberSchema = `{
  "name": "memory_remember",
  "annotations": {},
  "description": "Store a raw note in the bundle's episode log: what happened, what you tried, what the user prefers. Notes are an append-only log — memory_search does not search them, so for knowledge you want found later use memory_put. Good for session events and context.",
  "inputSchema": {
    "type": "object",
    "properties": {
      "bundle": {"type": "string", "description": "Knowledge base slug to attach the note to"},
      "text": {"type": "string", "description": "The note: a few sentences with the facts worth keeping (dates, names, outcomes)"}
    },
    "required": ["bundle", "text"]
  }
}`

const putSchema = `{
  "name": "memory_put",
  "annotations": {"idempotentHint": true},
  "description": "Write or update a concept as an OKF markdown file: YAML frontmatter with at least a non-empty type, then the markdown body. A new path creates the concept; the same path with changed content stores a new version (unchanged content is a no-op). Recommended frontmatter: type, title, description, tags, status (draft|stable), generated: { by, at }. Link other concepts with markdown links ([title](/path/to/concept.md)).",
  "inputSchema": {
    "type": "object",
    "properties": {
      "bundle": {"type": "string", "description": "Knowledge base slug"},
      "path": {"type": "string", "description": "Concept id: bundle-relative path without .md (e.g. howto/deploy-memory)"},
      "content": {"type": "string", "description": "The whole file: '---\\ntype: ...\\n---\\n' followed by markdown"}
    },
    "required": ["bundle", "path", "content"]
  }
}`

const deprecateSchema = `{
  "name": "memory_deprecate",
  "annotations": {"destructiveHint": true, "idempotentHint": true},
  "description": "Retire a concept: sets status: deprecated in its frontmatter (and superseded_by when a replacement exists). Deprecated concepts are kept for links and history and drop out of search results.",
  "inputSchema": {
    "type": "object",
    "properties": {
      "bundle": {"type": "string", "description": "Knowledge base slug"},
      "path": {"type": "string", "description": "Concept id to retire"},
      "superseded_by": {"type": "string", "description": "Concept id that replaces it, if any"}
    },
    "required": ["bundle", "path"]
  }
}`

const whoamiSchema = `{
  "name": "memory_whoami",
  "annotations": {"readOnlyHint": true},
  "description": "Show this token: its name, scopes and the bundles it may touch.",
  "inputSchema": {"type": "object", "properties": {}}
}`
