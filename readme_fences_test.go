package capsa

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode"

	"github.com/stretchr/testify/require"
)

// The README is the page a visitor reads on github.com, and github.com renders
// it by the fences: a fenced block runs from its opening fence to the fence
// that closes it — the same marks alone on the line close it, marks with an
// info string never do. A fence written where the author meant the block to
// end, one line late, opens a block of its own that steals the next block's
// closing fence: the prose after it — headings among them — renders as one
// code block, and the headings' anchors die for every link that names them.
//
// Two facts hold here. Every fenced block of README.md closes before the next
// fence opens — a fence standing inside a fenced block is the red. And every
// README.md#anchor link of the repository's markdown names a heading that
// stands outside any fenced block — the anchor a swallowed heading would have
// made is the red the links see.

// readmeFenceMarks are the marks a fenced block opens and closes by.
var readmeFenceMarks = regexp.MustCompile("^(`{3,}|~{3,})")

// readmeHeadingLine is an ATX heading line: one to six #s, a space, the text.
var readmeHeadingLine = regexp.MustCompile(`^#{1,6} (.+)$`)

// readmeInlineLink is an inline markdown link: the text and the target.
var readmeInlineLink = regexp.MustCompile(`\[([^]]*)\]\(([^)\s]+)\)`)

// readmeFenceWalk walks the lines as github.com's markdown does. It answers,
// a line a row: whether the line stands inside a fenced block; the line the
// block around it was opened at (0 when it stands outside); whether the line
// is a fence that opens standing inside a fenced block — the same marks long
// enough to close, never alone enough to; and the line of a block still open
// at the walk's end (0 when every block is closed).
func readmeFenceWalk(lines []string) (fenced []bool, openedAt []int, strayOpen []bool, openAtEnd int) {
	fenced = make([]bool, len(lines))
	openedAt = make([]int, len(lines))
	strayOpen = make([]bool, len(lines))
	var marks byte
	length, at := 0, 0
	for i, line := range lines {
		if marks == 0 {
			if m := readmeFenceMarks.FindString(line); m != "" {
				marks, length, at = m[0], len(m), i+1
				fenced[i], openedAt[i] = true, i+1
			}
			continue
		}
		fenced[i], openedAt[i] = true, at
		if m := readmeFenceMarks.FindString(line); m != "" && m[0] == marks && len(m) >= length {
			if strings.TrimSpace(line[len(m):]) == "" {
				marks = 0 // the marks alone close the block
				continue
			}
			strayOpen[i] = true // an info string can never close
		}
	}
	if marks != 0 {
		openAtEnd = at
	}
	return fenced, openedAt, strayOpen, openAtEnd
}

// readmeAnchorSlug is the anchor github.com makes of a heading's text: lower
// case, every letter and digit kept, a space a hyphen, the rest gone.
func readmeAnchorSlug(text string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(text) {
		switch {
		case r == ' ':
			b.WriteByte('-')
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_':
			b.WriteRune(r)
		}
	}
	return b.String()
}

func TestReadmeFencesCloseBeforeTheirHeadings(t *testing.T) {
	raw, err := os.ReadFile("README.md")
	require.NoError(t, err)
	lines := strings.Split(string(raw), "\n")
	fenced, openedAt, strayOpen, openAtEnd := readmeFenceWalk(lines)

	headings, blocks := 0, 0
	for i, line := range lines {
		if fenced[i] {
			if strayOpen[i] {
				t.Errorf("README.md:%d: a fence that opens (%q) stands inside the fenced block opened at line %d: a fence written late has swallowed the lines after it into one code block on github.com", i+1, line, openedAt[i])
			}
			if openedAt[i] == i+1 {
				blocks++ // the line that opened its own block
			}
			continue
		}
		if readmeHeadingLine.MatchString(line) {
			headings++
		}
	}
	if openAtEnd != 0 {
		t.Errorf("README.md:%d: the fenced block opened at line %d is never closed", openAtEnd, openAtEnd)
	}
	require.NotZero(t, blocks, "the README holds a fenced block")
	require.NotZero(t, headings, "the README holds an ATX heading")

	anchors := map[string]bool{}
	for i, line := range lines {
		if fenced[i] {
			continue
		}
		if m := readmeHeadingLine.FindStringSubmatch(line); m != nil {
			anchors[readmeAnchorSlug(m[1])] = true
		}
	}

	checked := 0
	for _, path := range treeFiles(t) {
		if !strings.HasSuffix(path, ".md") {
			continue
		}
		raw, err := os.ReadFile(path)
		require.NoError(t, err)
		pageFenced, _, _, _ := readmeFenceWalk(strings.Split(string(raw), "\n"))
		for i, line := range strings.Split(string(raw), "\n") {
			if pageFenced[i] {
				continue // an example of a link is not one
			}
			for _, link := range readmeInlineLink.FindAllStringSubmatch(line, -1) {
				target := link[2]
				if strings.Contains(target, "://") {
					continue
				}
				file, anchor, linked := strings.Cut(target, "#")
				if !linked || filepath.Base(file) != "README.md" {
					continue
				}
				checked++
				if !anchors[anchor] {
					t.Errorf("%s:%d: the link %s names the anchor #%s, made by no heading of README.md outside a fenced block", path, i+1, target, anchor)
				}
			}
		}
	}
	require.NotZero(t, checked, "the repository's markdown links README.md#anchor at least once")
}
