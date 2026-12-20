package service

// The generation stamp: a file capsa changed in the body gets a new generated.at, written line by line

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/okf"
)

// renewGenerated stamps generated.at on a file that carries verification
// events: capsa changed the body, so the write is a new generation, and a
// verification from before it is no longer current (OKF §5.3). The stamp is
// newStamp's — a whole second, one past the latest verification's when the
// change shares that second, so the badge drops though the seconds read
// equal. Only the `generated` lines change — the frontmatter is edited line
// by line, never re-marshalled — and a file without `verified` is returned
// untouched. The result is read back before it is returned.
func renewGenerated(content, by string) (string, error) {
	c, err := okf.ParseConcept("", "", []byte(content))
	if err != nil {
		return content, fmt.Errorf("stamp generation: read: %w", err)
	}
	if len(c.Verified) == 0 {
		return content, nil
	}
	if c.Generated != nil && c.Generated.By != "" {
		by = c.Generated.By
	}
	stamp := newStamp(time.Now(), c.Verified)
	edited, err := editFrontmatter(content, func(lines []string, nl string) []string {
		return stampGenerated(lines, by, stamp, nl)
	})
	if err != nil {
		return "", err
	}
	if err := checkStamp(edited, by, stamp); err != nil {
		return "", err
	}
	return edited, nil
}

// newStamp is the stamp a write takes: the later of the current second and one
// second after the latest verification's second. A verification that shares
// its second with the change stands before the stamp — no longer current,
// though the seconds read equal; one of an earlier second was never current;
// a verification written after the stamp keeps the new version current again.
// An event without `at` is not read.
func newStamp(now time.Time, events []okf.Event) string {
	stamp := now.UTC().Truncate(time.Second)
	for _, e := range events {
		if !e.HasAt {
			continue
		}
		if after := e.At.UTC().Truncate(time.Second).Add(time.Second); after.After(stamp) {
			stamp = after
		}
	}
	return stamp.Format(time.RFC3339)
}

// stampGenerated rewrites the `generated` line of a frontmatter with the new
// generation. A one-line mapping keeps its other entries and takes the
// stamp; a block mapping has its `at:` line stamped, a missing `at:` or
// `by:` line added; anything else on the line is replaced by a new
// one-line record. A frontmatter without the key gets the line right after
// `type:`, else at the end of the block.
func stampGenerated(lines []string, by, stamp, nl string) []string {
	i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "generated:") })
	if i < 0 {
		return slices.Insert(lines, afterType(lines), "generated: "+generatedFlow(by, stamp)+nl)
	}
	value := strings.TrimSuffix(strings.TrimPrefix(lines[i], "generated:"), nl)
	switch {
	case strings.HasPrefix(value, "{"):
		lines[i] = "generated: " + stampFlow(value, by, stamp) + nl
	case strings.TrimSpace(value) != "":
		lines[i] = "generated: " + generatedFlow(by, stamp) + nl // not a mapping: a new record takes the line
	case i+1 < len(lines) && indented(lines[i+1]):
		return stampBlock(lines, i, by, stamp, nl)
	default:
		lines[i] = "generated: " + generatedFlow(by, stamp) + nl // an empty value
	}
	return lines
}

// afterType is where a frontmatter's new line goes: right after `type:`,
// else at the end of the block.
func afterType(lines []string) int {
	for j, l := range lines {
		if strings.HasPrefix(l, "type:") {
			return j + 1
		}
	}
	return len(lines)
}

// checkStamp reads an edited file back: its generation must be the one just
// written — the stamp, with its author — or the file is refused.
func checkStamp(content, by, stamp string) error {
	after, err := okf.ParseConcept("", "", []byte(content))
	if err != nil || after.Generated == nil || !after.Generated.HasAt || after.Generated.At.Format(time.RFC3339) != stamp || after.Generated.By != by {
		return fmt.Errorf("%w: generated.at could not be stamped", ErrInvalidConcept)
	}
	return nil
}

// generatedFlow is a one-line generation record.
func generatedFlow(by, stamp string) string {
	return "{ by: " + strconv.Quote(by) + ", at: " + stamp + " }"
}

// flowEntry finds a key of a one-line `{ … }` mapping: the key's value
// starts at group 2. A quoted value is taken whole; a plain one ends at the
// next comma or the closing brace.
func flowEntry(mapping, key string) []int {
	return regexp.MustCompile(`[{,]\s*` + key + `:\s*("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|[^,}]*)`).FindStringSubmatchIndex(mapping)
}

// stampFlow sets the `at` of a one-line `generated: { … }` mapping, keeping
// every other entry and a comment after the brace. A missing `by` or `at`
// is added in front.
func stampFlow(mapping, by, stamp string) string {
	if m := flowEntry(mapping, "at"); m != nil {
		return mapping[:m[2]] + stamp + mapping[m[3]:]
	}
	added := " at: " + stamp + ","
	if flowEntry(mapping, "by") == nil {
		added = " by: " + strconv.Quote(by) + "," + added
	}
	return "{" + added + mapping[len("{"):]
}

// stampBlock stamps a block `generated:` mapping — the indented lines after
// i. Its `at:` line gets the stamp; a missing `at:` or `by:` line is added
// at the mapping's own indentation, `by` first.
func stampBlock(lines []string, i int, by, stamp, nl string) []string {
	indent := indentation(lines[i+1])
	at, hasBy := -1, false
	for j := i + 1; j < len(lines) && indentation(lines[j]) == indent; j++ {
		switch key := strings.TrimPrefix(lines[j], indent); {
		case strings.HasPrefix(key, "at:"):
			at = j
		case strings.HasPrefix(key, "by:"):
			hasBy = true
		}
	}
	if at >= 0 {
		lines[at] = indent + "at: " + stamp + nl
	} else {
		lines = slices.Insert(lines, i+1, indent+"at: "+stamp+nl)
	}
	if !hasBy {
		lines = slices.Insert(lines, i+1, indent+"by: "+strconv.Quote(by)+nl)
	}
	return lines
}

// indentation is the white space a frontmatter line starts with.
func indentation(line string) string {
	return line[:len(line)-len(strings.TrimLeft(line, " \t"))]
}

func indented(line string) bool {
	return strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")
}
