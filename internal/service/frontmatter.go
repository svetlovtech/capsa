package service

// The line edits of a concept's file, its frontmatter and its body: a key set or removed, a value as the
// YAML encoder writes it, a section replaced or appended — line by line, so what did not change is not
// written again.

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/svetlovtech/capsa/okf"
)

// removedLine stands in for the line of a key that was removed: it is
// dropped, never stored.
const removedLine = "\x00"

// setFrontmatterKeys returns the content with the top-level frontmatter keys
// set, rewriting only the lines that change so a diff stays small (§4:
// a producer should not re-serialize what it did not change). An empty value
// removes the key. Everything else stays byte for byte.
func setFrontmatterKeys(content string, kv map[string]string) (string, error) {
	return editFrontmatter(content, func(lines []string, nl string) []string {
		lines, missing := setKeyLines(lines, kv)
		return insertKeyLines(lines, missing, nl)
	})
}

// setKeyLines rewrites the lines of the keys that are already there, and
// answers the lines without the removed ones and the keys that are missing
// — `key: value`, to be inserted by insertKeyLines. What stands under a
// key's line goes with it: the indented lines of a block value or of a
// quoted scalar, the items of an indentless sequence — left standing, they
// would read as the value of the key above.
func setKeyLines(lines []string, kv map[string]string) (out, missing []string) {
	for _, key := range slices.Sorted(maps.Keys(kv)) {
		val, found := kv[key], false
		for i, line := range lines {
			if !strings.HasPrefix(line, key+":") {
				continue
			}
			found = true
			if val == "" {
				lines[i] = removedLine
			} else {
				lines[i] = key + ": " + val + lineBreak(line)
			}
			for j := i + 1; j < len(lines) && isItem(lines[j]); j++ {
				lines[j] = removedLine
			}
		}
		if !found && val != "" {
			missing = append(missing, key+": "+val)
		}
	}
	out = make([]string, 0, len(lines))
	for _, line := range lines {
		if line != removedLine {
			out = append(out, line)
		}
	}
	return out, missing
}

// insertKeyLines puts the missing keys right after `type:`, else at the end
// of the block, each with the line break of the line it follows.
func insertKeyLines(out, missing []string, nl string) []string {
	at, br := len(out), nl
	for i, line := range out {
		if strings.HasPrefix(line, "type:") {
			at, br = i+1, lineBreak(line)
			break
		}
	}
	if at == len(out) && len(out) > 0 {
		br = lineBreak(out[len(out)-1])
	}
	for i, l := range missing {
		out = slices.Insert(out, at+i, l+br)
	}
	return out
}

// editFrontmatter returns the content with the lines of its frontmatter
// rewritten by fn. The delimiters, a byte order mark, the body and every
// line fn leaves alone stay byte for byte, so a CRLF file stays CRLF. fn
// receives the lines between the delimiters, each with its own line break,
// and nl, the file's line break. A file that is not a concept is
// ErrInvalidConcept.
func editFrontmatter(content string, fn func(lines []string, nl string) []string) (string, error) {
	front, body, ok := okf.SplitFrontmatter(content)
	if !ok {
		return "", ErrInvalidConcept
	}
	front.Lines = fn(front.Lines, lineBreak(front.Open))
	return front.String() + body, nil
}

// lineBreak is how a line ends: "\r\n" or "\n". A line without either
// (the last line of a file) is taken to end like the others, with "\n".
func lineBreak(line string) string {
	if strings.HasSuffix(line, "\r\n") {
		return "\r\n"
	}
	return "\n"
}

// writeYAML writes `key: value` with the value as the YAML encoder forms it.
func writeYAML(b *strings.Builder, key, value string) {
	fmt.Fprintf(b, "%s: %s\n", key, yamlValue(value))
}

// yamlValue is a string as the YAML encoder writes it: quoted whenever a plain scalar would not
// read back as the same string.
func yamlValue(value string) string {
	raw, _ := yaml.Marshal(value) //nolint:errchkjson // a string always encodes
	return strings.TrimRight(string(raw), "\n")
}

// writeBody closes the frontmatter and writes the body after a blank line.
func writeBody(b *strings.Builder, closing, body string) {
	b.WriteString(closing)
	if body = strings.TrimSpace(body); body != "" {
		b.WriteString("\n" + body + "\n")
	}
}

// sectionText is the text of an edit as the body will hold it: trimmed, with the body's own line break.
func sectionText(text, nl string) string {
	return strings.ReplaceAll(strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n")), "\n", nl)
}

// bodyLineBreak is the line break a body is written with: CRLF when it has one, a line feed otherwise.
func bodyLineBreak(body string) string {
	if strings.Contains(body, "\r\n") {
		return "\r\n"
	}
	return "\n"
}

// spliceSection replaces the text of section i, from past its heading line to end, with text. The
// heading line stays as written; a blank line separates the new text from what comes after it.
func spliceSection(body string, o *okf.Outline, i, end int, text, nl string) string {
	sec := o.At(i)
	out := body[:sec.Start+sec.HeadingLen]
	if text != "" {
		out += nl + text + nl // a blank line after the heading
	}
	if end < len(body) {
		out += nl // and one before what follows
	}
	return out + body[end:]
}

// appendSection adds a section at the end of the body, after a blank line (one line break when the
// body is empty). A heading written with its hashes ("### Notes") takes that level; a bare name takes
// okf.Outline.DocumentLevel.
func appendSection(body string, o *okf.Outline, heading, text, nl string) (string, error) {
	level, title, err := appendedHeading(heading, o)
	if err != nil {
		return "", err
	}
	return appendedBody(body, level, title, text, nl), nil
}

// appendedBody is the body with a section at its end: its heading line, then its text after a blank
// line — after a blank line too, or one line break when the body is empty.
func appendedBody(body string, level int, title, text, nl string) string {
	out := strings.TrimRight(body, "\r\n")
	if out == "" {
		out = nl // an empty body: one line break after the frontmatter
	} else {
		out += nl + nl // a blank line before the new section
	}
	out += strings.Repeat("#", level) + " " + title + nl
	if text != "" {
		out += nl + text + nl
	}
	return out
}

func dependsOnLines(content string, deps []string) (string, error) {
	return editFrontmatter(content, func(lines []string, nl string) []string {
		return withDependsOn(lines, dependsOnBlock(deps, nl))
	})
}

// dependsOnBlock is the dependencies' block as the YAML encoder writes a list of strings, each line
// with the file's line break; nothing when there are no dependencies.
func dependsOnBlock(deps []string, nl string) []string {
	if len(deps) == 0 {
		return nil
	}
	raw, _ := yaml.Marshal(deps) //nolint:errchkjson // a list of strings
	block := []string{okf.DependsOnKey + ":" + nl}
	for item := range strings.SplitSeq(strings.TrimRight(string(raw), "\n"), "\n") {
		block = append(block, item+nl)
	}
	return block
}

// withDependsOn is the frontmatter's lines with the dependencies' block in place of the old one; a
// task without the key gets it right after `type:`, as a new task does.
func withDependsOn(lines, block []string) []string {
	out := make([]string, 0, len(lines)+len(block))
	placed := false
	// put writes the block once, at the first place met.
	put := func() {
		if !placed && len(block) > 0 {
			out = append(out, block...)
			placed = true
		}
	}
	inBlock := false
	for _, line := range lines {
		if inBlock {
			if isItem(line) {
				continue
			}
			inBlock = false
		}
		if strings.HasPrefix(line, okf.DependsOnKey+":") {
			inBlock = true
			put()
			continue
		}
		out = append(out, line)
		if strings.HasPrefix(line, "type:") {
			put()
		}
	}
	put()
	return out
}

// isItem says a frontmatter line is an item of the list above it: indented, or a dash at the key's own column.
func isItem(line string) bool {
	return strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "- ")
}

// editTaskBody replaces the work: the frontmatter as it is, then the body given, trimmed. The body
// may carry one `## Outcome` section; two are refused.
func editTaskBody(content, body string) (string, error) {
	front, oldBody, ok := okf.SplitFrontmatter(content)
	if !ok {
		return "", ErrInvalidConcept
	}
	body = strings.TrimSpace(body)
	if n := len(okf.SplitSections(body).FindAll(outcomeName)); n > 1 {
		return "", refuseTwoOutcomes(n)
	}
	if body == "" {
		return front.String(), nil
	}
	return front.String() + bodyLineBreak(oldBody) + body + bodyLineBreak(oldBody), nil
}

// outcomeHeading is the body section a failure writes, with its hashes as it is appended.
const (
	outcomeName    = "Outcome"
	outcomeHeading = "## " + outcomeName
)

// refuseTwoOutcomes is the refusal of a body with more than one `## Outcome` section, by their
// count: a reason written under the first would be a guess.
func refuseTwoOutcomes(n int) error {
	return fmt.Errorf("%w: the body has %d sections named %s", ErrInvalidTask, n, outcomeName)
}

// setOutcome returns the content with text under the `## Outcome` section of its body: the
// section is replaced when the body has one, else appended at the end. A body with two Outcome
// headings is refused: writing the reason under the first would be a guess.
func setOutcome(content, text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return content, nil
	}
	front, body, ok := okf.SplitFrontmatter(content)
	if !ok {
		return "", ErrInvalidConcept
	}
	o := okf.SplitSections(body)
	nl := bodyLineBreak(body)
	text = sectionText(text, nl)
	matches := o.FindAll(outcomeName)
	switch len(matches) {
	case 1:
		return front.String() + spliceSection(body, o, matches[0], o.SubtreeEnd(matches[0]), text, nl), nil
	case 0:
		out, err := appendSection(body, o, outcomeHeading, text, nl)
		return front.String() + out, err
	default:
		return "", refuseTwoOutcomes(len(matches))
	}
}
