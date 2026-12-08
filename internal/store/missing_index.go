package store

import (
	"regexp"
	"strings"
)

// missingIndexLine is the engine's own line of `queries.missing_indexes`, as
// its check wrote it on 2026-12-08 by HelixDB v0.0.21: "Episode.happened_at
// (node range): 18 queries, last seen 2 s ago" — a label, the property the
// read filtered on, the kind of index it wanted, and never a request.
var missingIndexLine = regexp.MustCompile(`^(\S+)\.(\S+) \(([^)]*)\): `)

// MissingIndex is one line of the engine's `queries.missing_indexes`.
type MissingIndex struct {
	// Label is the label the line names — "", when the line is not of the
	// shape the engine wrote on 2026-12-08: one this cannot read is nobody's.
	Label string
	// Property is the property the read filtered on.
	Property string
	// Kind is the index the engine says the read wanted, as it wrote it:
	// "node range".
	Kind string
	// Line is the engine's line, as it was written.
	Line string
}

// MissingIndexes reads the detail of the engine's
// `queries.missing_indexes` into what each of its lines names, the empty
// lines dropped. The doctor and the tests read the lines through here, so
// the engine's shape is known in one place.
func MissingIndexes(detail string) []MissingIndex {
	var out []MissingIndex
	for line := range strings.Lines(detail) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		missing := MissingIndex{Line: line}
		if m := missingIndexLine.FindStringSubmatch(line); m != nil {
			missing.Label, missing.Property, missing.Kind = m[1], m[2], m[3]
		}
		out = append(out, missing)
	}
	return out
}
