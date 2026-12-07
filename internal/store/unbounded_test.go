package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The engine's line, as its check wrote it on 2026-12-07 (v0.0.21): a label
// and a count, never a request. The parser is what the doctor and the tests
// read the lines through.
func TestUnboundedScansReadTheEnginesLines(t *testing.T) {
	const detail = "every Bundle node: 5 queries, last seen 2 min ago\nevery Token node: 1 query, last seen 7 min ago\n"
	assert.Equal(t, []UnboundedScan{
		{"Bundle", "every Bundle node: 5 queries, last seen 2 min ago"},
		{"Token", "every Token node: 1 query, last seen 7 min ago"},
	}, UnboundedScans(detail))

	// A line of another shape is nobody's: its label is empty, and the
	// doctor reads it as a line that is not capsa's own.
	assert.Equal(t, []UnboundedScan{{"", "read 12 labels whole"}},
		UnboundedScans("\n  read 12 labels whole  \n\n"))
	assert.Empty(t, UnboundedScans(""))
}

// The list says a label and its reason, each label once, and answers a copy:
// what the test of the product's paths makes of it is its own. That every
// entry is named by a path, and every path's label is an entry, is held
// there — against the engine.
func TestTheWholeLabelReadsAnswerACopy(t *testing.T) {
	reads := WholeLabelReads()
	require.NotEmpty(t, reads)
	seen := map[string]bool{}
	for _, read := range reads {
		assert.NotEmpty(t, read.Label)
		assert.NotEmpty(t, read.Reason, "%q carries its reason", read.Label)
		assert.False(t, seen[read.Label], "%q is listed once", read.Label)
		seen[read.Label] = true
	}
	reads[0].Label = "changed"
	assert.NotEqual(t, "changed", WholeLabelReads()[0].Label)
}
