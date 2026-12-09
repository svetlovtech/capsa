package store

import (
	"regexp"
	"strings"
)

// missingIndexLine is the engine's own line of `queries.missing_indexes`,
// "Episode.happened_at (node range): 18 queries, last seen 2 s ago": a label,
// the property the read filtered on, the kind of index it wanted.
var missingIndexLine = regexp.MustCompile(`^(\S+)\.(\S+) \(([^)]*)\): `)

// MissingIndex is one line of the engine's `queries.missing_indexes`.
type MissingIndex struct {
	// Label is the label the line names, "" when the line is of a shape this
	// cannot read.
	Label string
	// Property is the property the read filtered on.
	Property string
	// Kind is the index the engine says the read wanted, as it wrote it:
	// "node range".
	Kind string
	// Line is the engine's line, as it was written.
	Line string
}

// MissingIndexes reads the detail of the engine's `queries.missing_indexes`
// into what each line names: the engine's shape is known in one place.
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
