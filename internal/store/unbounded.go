package store

import (
	"regexp"
	"slices"
	"strings"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// WholeLabelRead is a label whose every node a read of capsa's own reads,
// and why that read stands. The engine's `queries.unbounded_scans` names such
// a read by its label alone, so the reads that stand are listed here once:
// `capsa doctor` reads the list, and the test of the product's paths fails on
// a line whose label is not here and on an entry no path names. A read that
// is bounded leaves the list with its reason (listing.go).
type WholeLabelRead struct {
	// Label is the graph's label, as the engine names it in its line.
	Label string
	// Reason is why the read stands: what the product's path does.
	Reason string
}

// wholeLabelReads is the list, in the order the doctor says it.
var wholeLabelReads = []WholeLabelRead{
	{helixdb.LabelConcept, "a search over every bundle with include_deprecated filters nothing — no bundle, no status"},
}

// WholeLabelReads answers the list of capsa's whole-label reads.
func WholeLabelReads() []WholeLabelRead {
	return slices.Clone(wholeLabelReads)
}

// unboundedLine is the engine's own line, "every Token node: 4 queries,
// last seen 14 s ago": the engine names a label, never a request.
var unboundedLine = regexp.MustCompile(`^every (\S+) node: `)

// UnboundedScan is one line of the engine's `queries.unbounded_scans`.
type UnboundedScan struct {
	// Label is the label the line names, "" when the line is of a shape this
	// cannot read.
	Label string
	// Line is the engine's line, as it was written.
	Line string
}

// UnboundedScans reads the detail of the engine's `queries.unbounded_scans`
// into what each line names: the engine's shape is known in one place.
func UnboundedScans(detail string) []UnboundedScan {
	var out []UnboundedScan
	for line := range strings.Lines(detail) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		scan := UnboundedScan{Line: line}
		if m := unboundedLine.FindStringSubmatch(line); m != nil {
			scan.Label = m[1]
		}
		out = append(out, scan)
	}
	return out
}
