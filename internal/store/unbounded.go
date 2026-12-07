package store

import (
	"regexp"
	"slices"
	"strings"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// WholeLabelRead is a label whose every node a read of capsa's own reads,
// and the reason that read stands. The engine's own check
// `queries.unbounded_scans` names such a read by its label — «every Concept
// node: 20 queries, last seen 1 s ago» — and by the label alone: a line
// cannot say which request made it. So the reads that stand are listed
// here, once: `capsa doctor` reads this list to say of a line whether it is
// capsa's own, and the test of the product's paths reads it to fail on a
// line whose label is not here and on an entry no path names any more. A
// read that leaves — bounded, as the listings of the bundles and of the
// tokens are (listing.go) — leaves the list with its reason.
type WholeLabelRead struct {
	// Label is the graph's label, as the engine names it in its line.
	Label string
	// Reason is why the read stands: what the product's path does.
	Reason string
}

// wholeLabelReads is the list, in the order the doctor says it. Measured
// 2026-12-05 on v0.0.21: twenty such searches made «every Concept node:
// 20». Its fix is a search step's, if one is measured.
var wholeLabelReads = []WholeLabelRead{
	{helixdb.LabelConcept, "a search over every bundle with include_deprecated filters nothing — no bundle, no status"},
}

// WholeLabelReads answers the list of capsa's whole-label reads.
func WholeLabelReads() []WholeLabelRead {
	return slices.Clone(wholeLabelReads)
}

// unboundedLine is the engine's own line, as written on 2026-12-05 by
// HelixDB v0.0.21: "every Token node: 4 queries, last seen 14 s ago". The
// engine names a label, never a request.
var unboundedLine = regexp.MustCompile(`^every (\S+) node: `)

// UnboundedScan is one line of the engine's `queries.unbounded_scans`.
type UnboundedScan struct {
	// Label is the label the line names — "", when the line is not of the
	// shape the engine wrote on 2026-12-05: one this cannot read is nobody's.
	Label string
	// Line is the engine's line, as it was written.
	Line string
}

// UnboundedScans reads the detail of the engine's
// `queries.unbounded_scans` into what each of its lines names, the empty
// lines dropped. The doctor and the tests read the lines through here, so
// the engine's shape is known in one place.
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
