package service

// The line edits of a concept's frontmatter: a key set or removed without re-serialising the file

import (
	"maps"
	"slices"
	"strings"

	"github.com/svetlovtech/capsa/okf"
)

// removedLine stands in for the line of a key that was removed: it is
// dropped, never stored.
const removedLine = "\x00"

// setFrontmatterKeys returns the content with the top-level frontmatter keys
// set, rewriting only the lines that change so a diff stays small (§4:
// a producer should not re-serialize what it did not change). An empty value
// removes the key. Everything else — the delimiters, the body, the line
// endings, a byte order mark — stays byte for byte.
func setFrontmatterKeys(content string, kv map[string]string) (string, error) {
	return editFrontmatter(content, func(lines []string, nl string) []string {
		lines, missing := setKeyLines(lines, kv)
		return insertKeyLines(lines, missing, nl)
	})
}

// setKeyLines rewrites the lines of the keys that are already there, in a
// fixed order, and answers the lines without the removed ones and the keys
// that are missing — `key: value`, to be inserted by insertKeyLines.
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
// and nl, the file's line break; it returns the lines to store in their
// place. A file that is not a concept is ErrInvalidConcept.
func editFrontmatter(content string, fn func(lines []string, nl string) []string) (string, error) {
	front, body, ok := okf.SplitFrontmatter(content)
	if !ok {
		return "", ErrInvalidConcept
	}
	front.Lines = fn(front.Lines, lineBreak(front.Open))
	return front.String() + body, nil
}

// lineBreak is how a line ends: "\r\n" or "\n". A line without either (the
// last line of a file) is taken to end like the others, with "\n".
func lineBreak(line string) string {
	if strings.HasSuffix(line, "\r\n") {
		return "\r\n"
	}
	return "\n"
}
