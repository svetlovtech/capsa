package mcp

import (
	"encoding/json"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// The consolidation queue (the `consolidate` group): an agent turns the notes memory_remember appended
// into knowledge, and capsa proposes and records — no model is called by capsa. memory_inbox lists what
// waits, each group next to the concepts it is nearest to (suggestions, not decisions), and
// memory_consolidate marks a page handled; the writes are memory_store and memory_edit with derived_from
// (docs/mcp.md §6b).

var (
	inboxTool = &gomcp.Tool{
		Name: "memory_inbox",
		Description: "List a bundle's unconsolidated episodes (memory_remember), oldest first, grouped by similarity, each with its nearest concepts as candidates (suggestions, not decisions), duplicates folded; q: waiting episodes by words. " +
			"Reads only: does not consolidate, search concepts or mark; memory_consolidate marks. Follow next_cursor; a truncated episode continues with episode and offset=next_offset.",
		Annotations: &readOnly,
		InputSchema: json.RawMessage(inboxSchema),
	}
	consolidateTool = &gomcp.Tool{
		Name: "memory_consolidate",
		Description: "Mark episodes consolidated, so memory_inbox stops listing them: outcome applied (concepts written), noop (nothing to add) or review (a task holds it). " +
			"Changes no concept, deletes nothing; writes need memory_store or memory_edit with derived_from. An id already consolidated is reported under already.",
		// Idempotent, and it loses nothing: a retried mark reports the ids
		// under already and marks nothing more.
		Annotations: &versionedAdditive,
		InputSchema: json.RawMessage(consolidateSchema),
	}
)
