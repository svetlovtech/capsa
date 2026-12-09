package mcp

import (
	"encoding/json"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// The consolidation queue (the `consolidate` group): an agent turns the notes memory_remember appended
// into knowledge, and capsa proposes, records and files as it is — no model is called by capsa.
// memory_inbox lists what waits, each group next to the concepts it is nearest to (suggestions, not
// decisions) and with its triage; memory_consolidate marks a page handled or files it. A concept an
// agent writes goes through memory_store and memory_edit with derived_from (docs/mcp.md §6b).

var (
	inboxTool = &gomcp.Tool{
		Name: "memory_inbox",
		Description: "List a bundle's unconsolidated episodes (memory_remember), oldest first, grouped by similarity, with their nearest concepts as candidates (suggestions, not decisions), duplicates folded; q: waiting episodes by words. " +
			"Reads only: does not consolidate, search concepts or mark; memory_consolidate marks or files. Follow next_cursor; a truncated episode continues with episode and offset=next_offset.",
		Annotations: &readOnly,
		InputSchema: json.RawMessage(inboxSchema),
	}
	consolidateTool = &gomcp.Tool{
		Name: "memory_consolidate",
		Description: "Mark episodes consolidated: applied (concepts were written), noop (nothing to add), review (a task holds it) or file (stores each episode's text as it is, under the nearest concept's Notes or as a new draft; no model). " +
			"Only file writes a concept, with derived_from. A repeated id is under already.",
		// Idempotent, and it loses nothing: a retried mark reports the ids
		// under already, and a repeated file writes nothing more.
		Annotations: &versionedAdditive,
		InputSchema: json.RawMessage(consolidateSchema),
	}
)
