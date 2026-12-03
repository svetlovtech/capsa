package mcp

// The input schemas of the tools, JSON Schema 2020-12 as the clients see
// them. Each tool's arguments are validated against its schema before the
// handler runs, then unmarshaled into the tool's input type (tools.go): the
// two must agree on every property. additionalProperties is false on purpose:
// a misspelled argument is an error, not a silently ignored one.
//
// Output schemas are not written here: the SDK derives them from each
// handler's output type, so they cannot drift from the code.

const whoamiSchema = `{
  "type": "object",
  "properties": {},
  "additionalProperties": false
}`
