package capsa

import (
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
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
// stands outside any fenced block of the page the link resolves to — the
// anchor a swallowed heading would have made is the red the links see.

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

// readmeAnchorSlugs answers the anchors a page's headings make — the headings
// that stand outside every fenced block of it.
func readmeAnchorSlugs(lines []string) map[string]bool {
	fenced, _, _, _ := readmeFenceWalk(lines)
	anchors := map[string]bool{}
	for i, line := range lines {
		if fenced[i] {
			continue
		}
		if m := readmeHeadingLine.FindStringSubmatch(line); m != nil {
			anchors[readmeAnchorSlug(m[1])] = true
		}
	}
	return anchors
}

// readmeReadmeLinkFaults reads the repository's markdown — a page's path to
// its lines — and answers, a fault a string, every README.md#anchor link
// that is broken, and how many such links it read. The page a link names is
// the one in the directory of the page that carries the link: README.md
// written in docs/ is docs/README.md — another page, held to its own
// headings, or no page at all — never the root's README. A link to a page
// the tree does not hold is a fault; so is one whose anchor is made by no
// heading of the page it names outside a fenced block. The faults come in
// the pages' order.
func readmeReadmeLinkFaults(pages map[string][]string) (faults []string, checked int) {
	for _, page := range slices.Sorted(maps.Keys(pages)) {
		fenced, _, _, _ := readmeFenceWalk(pages[page])
		for i, line := range pages[page] {
			if fenced[i] {
				continue // an example of a link is not one
			}
			for _, link := range readmeInlineLink.FindAllStringSubmatch(line, -1) {
				target := link[2]
				if strings.Contains(target, "://") {
					continue
				}
				file, anchor, linked := strings.Cut(target, "#")
				if !linked || path.Base(file) != "README.md" {
					continue
				}
				checked++
				named := path.Join(path.Dir(page), file)
				namedLines, held := pages[named]
				if !held {
					faults = append(faults, fmt.Sprintf("%s:%d: the link %s names %s, and the tree holds no such page", page, i+1, target, named))
					continue
				}
				if !readmeAnchorSlugs(namedLines)[anchor] {
					faults = append(faults, fmt.Sprintf("%s:%d: the link %s names the anchor #%s, made by no heading of %s outside a fenced block", page, i+1, target, anchor, named))
				}
			}
		}
	}
	return faults, checked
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

	pages := map[string][]string{}
	for _, file := range treeFiles(t) {
		if !strings.HasSuffix(file, ".md") {
			continue
		}
		raw, err := os.ReadFile(file)
		require.NoError(t, err)
		pages[filepath.ToSlash(file)] = strings.Split(string(raw), "\n")
	}
	faults, checked := readmeReadmeLinkFaults(pages)
	for _, fault := range faults {
		t.Error(fault)
	}
	require.NotZero(t, checked, "the repository's markdown links README.md#anchor at least once")
}

// The page a README.md#anchor link names is read from the directory of the
// page that carries the link, never from the root README whatever the link
// says: the same link written in docs/ without its ../ names docs/README.md,
// a page the tree does not hold; one written beside a README of its own is
// held to that README's headings — the root's would have answered.
func TestReadmeLinkFaultsReadThePageFromItsOwnDirectory(t *testing.T) {
	pages := map[string][]string{
		"README.md": {
			"# How many bundles", "",
			"[the section](#how-many-bundles)",
		},
		"docs/glossary.md": {
			"[the root](../README.md#how-many-bundles)",
			"[a page of docs](README.md#how-many-bundles)",
		},
		"internal/filetext/README.md": {
			"# Limits", "",
			"[the root](../../README.md#how-many-bundles)",
			"[as if it were the root's](README.md#how-many-bundles)",
		},
	}
	faults, checked := readmeReadmeLinkFaults(pages)
	require.Equal(t, 4, checked, "a link with an anchor and README.md for its file, whole or read from its page")
	require.Equal(t, []string{
		"docs/glossary.md:2: the link README.md#how-many-bundles names docs/README.md, and the tree holds no such page",
		"internal/filetext/README.md:4: the link README.md#how-many-bundles names the anchor #how-many-bundles, made by no heading of internal/filetext/README.md outside a fenced block",
	}, faults)
}
