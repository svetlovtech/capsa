package okf

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

const sample = `---
type: Playbook
title: Deploy a split service
description: How a split Go service reaches production.
tags: [deploy, ansible]
status: deprecated
superseded_by: /conventions/deploy.md
stale_after: "2026-09-23T00:00:00Z"
generated: { by: reference_agent/gemini-2.5-pro, at: 2026-06-20T22:53:05Z }
verified: { by: "human:ahormati", at: "2026-06-25T09:00:00Z" }
sources:
  - id: runbook
    resource: https://example.com/runbook
    title: Runbook
x-acme-owner: team-a
---

# Deploy

Run the playbook.[^runbook] See [the layout](/conventions/monorepo-layout.md)
and [a relative one](./neighbors/joy.md); a broken one is fine ([missing](/nope.md)).

[^runbook]: Runbook
`

func TestParseConcept(t *testing.T) {
	c, err := ParseConcept("operations/deploy", "operations", []byte(sample))
	require.NoError(t, err)
	assert.Equal(t, "operations/deploy", c.ID)
	assert.Equal(t, "operations", c.Dir)
	assert.Equal(t, playbookType, c.Type)
	assert.Equal(t, "Deploy a split service", c.Title)
	assert.Equal(t, []string{skillDeploy, "ansible"}, c.Tags)
	assert.Equal(t, StatusDeprecated, c.Status)
	assert.Equal(t, "/conventions/deploy.md", c.SupersededBy)
	assert.Equal(t, "team-a", c.Frontmatter["x-acme-owner"], "unknown keys are kept")
	require.NotNil(t, c.StaleAfter)
	assert.True(t, c.StaleAfter.Equal(time.Date(2026, 9, 23, 0, 0, 0, 0, time.UTC)))
	require.NotNil(t, c.Generated)
	assert.Equal(t, "reference_agent/gemini-2.5-pro", c.Generated.By)
	assert.Len(t, c.Verified, 1, "a bare mapping is one event")
	assert.Equal(t, "human:ahormati", c.Verified[0].By)
	assert.Equal(t, Source{Resource: "https://example.com/runbook", ID: "runbook", Title: "Runbook"}, c.Sources[0])
	assert.Equal(t, []string{"/conventions/monorepo-layout.md", "./neighbors/joy.md", "/nope.md"}, c.Links)
	assert.True(t, strings.HasPrefix(c.Body, "\n# Deploy"), "the body starts after the closing delimiter")
	assert.Equal(t, sample, c.Content, "the whole file is kept for export")
}

func TestParseConceptRules(t *testing.T) {
	now := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)

	notConcepts := map[string]string{
		noFrontmatter: "# Just a README\n",
		"unclosed":    "---\ntype: Playbook\n",
		"no type":     "---\ntitle: x\n---\nbody\n",
		"empty type":  "---\ntype: \"\"\n---\nbody\n",
	}
	for name, content := range notConcepts {
		_, err := ParseConcept("readme", "", []byte(content))
		require.ErrorIs(t, err, ErrNotConcept, name)
	}

	// A YAML-native timestamp and a date-only value parse too (§5).
	c, err := ParseConcept("a", "", []byte("---\ntype: x\nstale_after: 2026-09-23\n---\nb"))
	require.NoError(t, err)
	require.NotNil(t, c.StaleAfter)
	assert.True(t, c.StaleAfter.Equal(time.Date(2026, 9, 23, 0, 0, 0, 0, time.UTC)))

	// An unparsable stale_after is never fresh; absent and empty are the same.
	c, err = ParseConcept("b", "", []byte("---\ntype: x\nstale_after: soon\n---\nb"))
	require.NoError(t, err)
	assert.True(t, c.StaleMalformed)
	assert.Nil(t, c.StaleAfter)
	assert.True(t, c.IsStale(now))
	c, err = ParseConcept("c", "", []byte("---\ntype: x\nstale_after: \"\"\n---\nb"))
	require.NoError(t, err)
	assert.Nil(t, c.StaleAfter)
	assert.False(t, c.IsStale(now))

	// Status: absent and empty are stable; unknown values are kept raw and are not current.
	for _, fm := range []string{fmTypeX, "type: x\nstatus: \"\"\n", "type: x\nstatus: stable\n"} {
		c, err = ParseConcept("d", "", []byte(fmOpen+fm+"---\nb"))
		require.NoError(t, err)
		assert.Equal(t, StatusStable, c.Status)
		assert.True(t, c.IsCurrent())
	}
	c, err = ParseConcept("e", "", []byte("---\ntype: x\nstatus: archived\n---\nb"))
	require.NoError(t, err)
	assert.Equal(t, "archived", c.Status)
	assert.False(t, c.IsCurrent())
	c, err = ParseConcept("f", "", []byte("---\ntype: x\nstatus: deprecated\n---\nb"))
	require.NoError(t, err)
	assert.False(t, c.IsCurrent())

	// A scalar tag is one tag, never split at commas (§11.2 rule 2).
	c, err = ParseConcept("g", "", []byte("---\ntype: x\ntags: a, b\n---\n"))
	require.NoError(t, err)
	assert.Equal(t, []string{"a, b"}, c.Tags)

	// An event without both keys is ignored.
	c, err = ParseConcept("h", "", []byte("---\ntype: x\nverified:\n  - { by: human:a }\n  - { at: 2026-01-01T00:00:00Z }\n  - { by: human:b, at: 2026-01-01T00:00:00Z }\n---\n"))
	require.NoError(t, err)
	assert.Len(t, c.Verified, 1)

	// Duplicate keys are refused (a consumer MAY reject them, §4).
	_, err = ParseConcept("i", "", []byte("---\ntype: x\ntype: y\n---\n"))
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrNotConcept)

	// A BOM and CRLF line endings do not make a concept unparseable.
	c, err = ParseConcept("j", "", []byte("\ufeff---\r\ntype: x\r\n---\r\nbody\r\n"))
	require.NoError(t, err)
	assert.Equal(t, "x", c.Type)
}

func TestTrustTier(t *testing.T) {
	parse := func(fm string) *Concept {
		c, err := ParseConcept("t", "", []byte("---\ntype: x\n"+fm+fmOpen))
		require.NoError(t, err)
		return c
	}
	assert.Equal(t, TrustUnverified, parse("").TrustTier(), "no verified key")
	assert.Equal(t, TrustMachineConfirmed, parse("verified: { by: process:nightly, at: 2026-06-25T09:00:00Z }\n").TrustTier())
	assert.Equal(t, TrustHumanReviewed, parse("verified: { by: human:a, at: 2026-06-25T09:00:00Z }\n").TrustTier())
	// An agent rewrote the concept after the human review: not human-reviewed any more (§5.3).
	assert.Equal(t, TrustUnverified, parse(`generated: { by: agent/1, at: 2026-06-26T00:00:00Z }
verified: { by: human:a, at: 2026-06-25T09:00:00Z }
`).TrustTier(), "the review predates the last change")
	// An event at the same instant as generated.at is current.
	assert.Equal(t, TrustHumanReviewed, parse(`generated: { by: agent/1, at: 2026-06-25T09:00:00Z }
verified: { by: human:a, at: 2026-06-25T09:00:00Z }
`).TrustTier())
	// Several events: the human one counts, the older machine one is history.
	assert.Equal(t, TrustHumanReviewed, parse(`generated: { by: agent/1, at: 2026-06-24T00:00:00Z }
verified:
  - { by: process:nightly, at: 2026-06-23T00:00:00Z }
  - { by: human:a, at: 2026-06-25T09:00:00Z }
`).TrustTier())
}

func TestIsConceptFileAndID(t *testing.T) {
	assert.True(t, IsConceptFile("services/chat.md"))
	assert.True(t, IsConceptFile("a/b/c.MD"))
	assert.False(t, IsConceptFile(indexName), "reserved")
	assert.False(t, IsConceptFile("sub/log.md"), "reserved at any level")
	assert.False(t, IsConceptFile(".hidden/a.md"), "dot-paths are not part of the bundle")
	assert.False(t, IsConceptFile("a/.b.md"))
	assert.False(t, IsConceptFile("image.png"))
	assert.Equal(t, chatPath, ConceptID("services/chat.md"))
	assert.Empty(t, ConceptID("../outside.md"))
	assert.Empty(t, ConceptID("/abs.md"))
}

func TestResolvePath(t *testing.T) {
	for _, tc := range []struct {
		dir, target, want string
		in                bool
	}{
		{dir: servicesDir, target: "/tables/users.md", want: "tables/users.md", in: true},
		{dir: servicesDir, target: "./joy.md", want: joyPath, in: true},
		{dir: servicesDir, target: "../joy.md", want: joyName, in: true},
		{dir: servicesDir, target: "sub/../joy.md", want: joyPath, in: true},
		{dir: "", target: joyName, want: joyName, in: true},
		{dir: servicesDir, target: "/joy.md#links", want: joyName, in: true},
		{dir: servicesDir, target: pctName, want: "services/my concept.md", in: true},
		{dir: servicesDir, target: "https://example.com/x.md", in: false},
		{dir: servicesDir, target: "mailto:a@b.c", in: false},
		{dir: servicesDir, target: "//host/x.md", in: false},
		{dir: servicesDir, target: "../../../etc/passwd", in: false},
		{dir: servicesDir, target: "/../../etc/passwd", want: "etc/passwd", in: true}, // ".." at the bundle root stays at the root
		{dir: "", target: "#fragment-only", in: false},
		{dir: "", target: "", in: false},
	} {
		got, in := ResolvePath(tc.dir, tc.target)
		assert.Equal(t, tc.want, got, "%q from %q", tc.target, tc.dir)
		assert.Equal(t, tc.in, in, "%q from %q", tc.target, tc.dir)
	}
}

func TestWrapDocument(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	raw := []byte("# Deploy flow\n\nEverything deploys with Ansible from the repo root.\n\n```bash\nansible-playbook x.yml\n```\n\n- step one\n")
	c := WrapDocument("conventions/deploy-flow", "conventions", raw, now)
	assert.Equal(t, "conventions/deploy-flow", c.ID)
	assert.Equal(t, DocumentType, c.Type)
	assert.Equal(t, "Deploy flow", c.Title)
	assert.Equal(t, "Everything deploys with Ansible from the repo root.", c.Description)
	assert.Equal(t, StatusStable, c.Status)
	assert.Equal(t, "conventions/deploy-flow.md", c.Frontmatter["x-memory-source"])
	gen, ok := c.Frontmatter["generated"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "process:memory-import", gen["by"])
	assert.Equal(t, "2026-12-01T12:00:00Z", gen["at"])
	assert.Equal(t, TrustUnverified, c.TrustTier())
	assert.True(t, strings.HasSuffix(c.Content, string(raw)), "the file's own text is untouched below the frontmatter")

	// No heading: the title is the path; no prose: no description.
	c = WrapDocument("notes/draft", "notes", []byte("| a | b |\n|---|---|\n"), now)
	assert.Equal(t, "draft", c.Title)
	assert.Empty(t, c.Description)
	assert.Empty(t, c.Links)
	// An image line and a fence are not prose; a quote or a list item is, with its marker trimmed.
	c = WrapDocument("x", "", []byte("![alt](pic.png)\n```\ncode\n```\n"), now)
	assert.Empty(t, c.Description, "nothing that reads as prose")
	c = WrapDocument("x", "", []byte("![alt](pic.png)\n> quoted\n"), now)
	assert.Equal(t, "quoted", c.Description)
	c = WrapDocument("x", "", []byte("- a list item\n"), now)
	assert.Equal(t, "a list item", c.Description)
	c = WrapDocument("x", "", []byte("![alt](pic.png)\n2. a numbered answer\n"), now)
	assert.Equal(t, "a numbered answer", c.Description, "the first prose line, its list marker trimmed")
	// A long first line is cut to 200 runes.
	c = WrapDocument("x", "", []byte(strings.Repeat("ы", 300)+"\n"), now)
	assert.Len(t, []rune(c.Description), 200)
}

// SplitFrontmatter is the one definition of where the frontmatter block ends, for every writer: the block comes
// back as the file holds it, line break by line break.
func TestSplitFrontmatter(t *testing.T) {
	cases := map[string]struct {
		in    string
		open  string
		lines []string
		close string
		body  string
		text  string
	}{
		"line feeds": {
			in: "---\ntype: x\nstatus: open\n---\n# Title\n\nbody\n", open: fmOpen, lines: []string{fmTypeX, "status: open\n"},
			close: fmOpen, body: "# Title\n\nbody\n", text: "type: x\nstatus: open\n"},
		"CRLF": {
			in: "---\r\ntype: x\r\nstatus: open\r\n---\r\n# Title\r\n\r\nbody\r\n", open: fmCRLF, lines: []string{"type: x\r\n", "status: open\r\n"},
			close: fmCRLF, body: "# Title\r\n\r\nbody\r\n", text: "type: x\nstatus: open\n"},
		"byte order mark before the opening line": {
			in: "\ufeff---\r\ntype: x\r\n---\r\n", open: "\ufeff---\r\n", lines: []string{"type: x\r\n"}, close: fmCRLF, body: "", text: fmTypeX},
		"mixed line breaks": {
			in: "---\r\ntype: x\n---\nbody", open: fmCRLF, lines: []string{fmTypeX}, close: fmOpen, body: "body", text: fmTypeX},
		"an empty block": {
			in: "---\n---\n\n# Title\n", open: fmOpen, lines: nil, close: fmOpen, body: "\n# Title\n", text: ""},
		"the closing line without a line break": {
			in: "---\ntype: x\n---", open: fmOpen, lines: []string{fmTypeX}, close: "---", body: "", text: fmTypeX},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			front, body, ok := SplitFrontmatter(tc.in)
			require.True(t, ok)
			assert.Equal(t, tc.open, front.Open)
			assert.Equal(t, tc.lines, front.Lines)
			assert.Equal(t, tc.close, front.Close)
			assert.Equal(t, tc.body, body)
			assert.Equal(t, tc.text, front.Text(), "as a YAML reader wants it")
			assert.Equal(t, tc.in, front.String()+body, "the block and the body are the file, byte for byte")
			// A writer's round trip: a changed line keeps the file's own break.
			if len(front.Lines) > 0 {
				edited := front
				edited.Lines = append([]string{front.Lines[0]}, front.Lines[1:]...)
				assert.Equal(t, tc.in, edited.String()+body)
			}
		})
	}
	for name, in := range map[string]string{
		"never closes":                            "---\ntype: x\n",
		"no opening line":                         "type: x\n---\n",
		"a delimiter with more on the line":       "---\ntype: x\n--- more\n",
		"an indented opening line":                " ---\ntype: x\n---\n",
		"an empty file":                           "",
		"a lone carriage return is no line break": "---\rtype: x\r---\r",
		"a byte order mark alone":                 "\ufeff",
	} {
		_, body, ok := SplitFrontmatter(in)
		assert.False(t, ok, name)
		assert.Empty(t, body, name)
	}
}

// A bundle index saved with CRLF line endings carries its metadata like any other.
func TestScanBundleReadsACRLFIndex(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, indexName),
		[]byte("---\r\nokf_version: \"0.3\"\r\ntitle: Ops\r\n---\r\n# Ops\r\n"), 0o644))
	b, err := ScanBundle(root)
	require.NoError(t, err)
	assert.Equal(t, "0.3", b.Version)
	assert.Equal(t, "Ops", b.Title)
}

// The heading rule is CommonMark's: a closing sequence of hashes counts as one only when a space or a tab precedes
// it, so `## C#` keeps its last hash and `### ##` is an empty heading.
func TestHeadingClosingSequence(t *testing.T) {
	for _, tc := range []struct {
		line  string
		level int
		title string
	}{
		{"## C#", 2, "C#"}, {"## Title ##", 2, headingTitle}, {"## Title#", 2, "Title#"}, {"## Title ###  ", 2, headingTitle},
		{"### ##", 3, ""}, {"# #", 1, ""}, {"##  Title", 2, headingTitle}, {"##\ta tab", 2, "a tab"}, {"## ", 2, ""},
	} {
		level, title, ok := ATXHeading(tc.line)
		require.True(t, ok, tc.line)
		assert.Equal(t, tc.level, level, tc.line)
		assert.Equal(t, tc.title, title, tc.line)
	}
	for _, line := range []string{"####### seven hashes", "#no space", "##", "#"} {
		_, _, ok := ATXHeading(line)
		assert.False(t, ok, line)
	}
	c, err := ParseConcept("a", "", []byte("---\ntype: Note\n---\n## C#\n\nThe language.\n"))
	require.NoError(t, err)
	chunks := ChunkBody(c.Body, DefaultChunkOptions())
	require.Len(t, chunks, 1)
	assert.Equal(t, "C#", chunks[0].Heading, "the chunk is headed with the whole heading")
}

// An image is not a link: `![alt](x)` embeds an asset and Edges makes no edge to it, whatever its target is named.
func TestImagesAreNotLinks(t *testing.T) {
	c, err := ParseConcept("a", "", []byte("---\ntype: Note\n---\n![diagram](diagram.md)\nSee [b](b.md) and ![x](b.md).\n"))
	require.NoError(t, err)
	assert.Equal(t, []string{bName}, c.Links)
	b := &Bundle{Concepts: []*Concept{c, {ID: "b", Dir: ""}, {ID: "diagram", Dir: ""}}}
	edges := b.Edges()
	assert.Equal(t, []Edge{{From: "a", To: "b", Kind: EdgeLink}}, edges)
}

// A closing delimiter as the last line, without a newline after it, closes the frontmatter; a file without one is not a concept.
func TestClosingDelimiterAtTheEnd(t *testing.T) {
	c, err := ParseConcept("a", "", []byte("---\ntype: x\n---"))
	require.NoError(t, err)
	assert.Empty(t, c.Body, "nothing follows the delimiter")
	c, err = ParseConcept("a", "", []byte("---\r\ntype: x\r\n---\r\nbody"))
	require.NoError(t, err, "a carriage return before the newline is not part of the delimiter")
	assert.Equal(t, "body", c.Body)
	_, err = ParseConcept("a", "", []byte("---\ntype: x\n--- more\n"))
	assert.ErrorIs(t, err, ErrNotConcept, "a line with more than the delimiter does not close it")
}

// The frontmatter's scalars and lists as the spec reads them.
func TestFrontmatterValues(t *testing.T) {
	// A type that is not a string is no type: the file is not a concept.
	_, err := ParseConcept("a", "", []byte("---\ntype: 7\n---\nb"))
	require.ErrorIs(t, err, ErrNotConcept)

	c, err := ParseConcept("a", "", []byte("---\ntype: x\ntitle: true\nstatus: stable\nsources: { resource: /a.md, id: one }\nverified:\n  - 7\n  - nothing\n---\nb"))
	require.NoError(t, err)
	assert.Equal(t, "true", c.Title, "a boolean is read as text")
	assert.Empty(t, c.Verified, "entries that are not mappings are ignored")
	assert.Equal(t, []Source{{Resource: "/a.md", ID: "one"}}, c.Sources, "a bare mapping is one source")
	c, err = ParseConcept("a", "", []byte("---\ntype: x\nsources:\n  - 7\n  - { id: no resource }\n---\nb"))
	require.NoError(t, err)
	assert.Empty(t, c.Sources, "entries that are not mappings, or have no resource, are no sources")

	for target, want := range map[string]string{pctName: "my concept.md", "a%2Fb": "a/b"} {
		got, in := ResolvePath("", target)
		assert.True(t, in)
		assert.Equal(t, want, got)
	}
	_, in := ResolvePath("", "my%zzconcept.md")
	assert.False(t, in, "an escape that does not decode resolves nothing")
}

// A link of every shape: inline, with a title, a reference definition. An image is matched like a link (Edges drops
// it: its target is no concept); a footnote definition is not one.
func TestLinksOf(t *testing.T) {
	c, err := ParseConcept("a", "", []byte("---\ntype: x\n---\n[a](/a.md) [b](/b.md \"title\") [c](/c.md 'q')\n\n[ref]: /d.md\n[^fn]: footnote text\n![img](/i.png)\n"))
	require.NoError(t, err)
	assert.Equal(t, []string{"/a.md", "/b.md", "/c.md", "/d.md"}, c.Links, "the image is not a link: an embedded asset is no edge to a concept")
}

// A file's text becomes a Document with the source's hash and the reader's name in its frontmatter — two keys
// the linter keeps without a finding — and the text is the body as it is.
func TestWrapSource(t *testing.T) {
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)
	sum := "0f5a1c4b9e7d2368a1b0c9d8e7f60514253a6b7c8d9e0f1a2b3c4d5e6f70819"
	c := WrapSource("files/spec", "files", "A specification", "# Heading\r\n\r\nThe text as it was read.\r\n", sum, "txt", now)
	assert.Equal(t, "files/spec", c.ID)
	assert.Equal(t, DocumentType, c.Type)
	assert.Equal(t, "A specification", c.Title)
	assert.Equal(t, "The text as it was read.", c.Description)
	assert.Equal(t, StatusStable, c.Status)
	assert.Equal(t, "\n# Heading\n\nThe text as it was read.\n", c.Body, "the body as it is — after the frontmatter's blank line, as WrapDocument's — the line ends as one")
	assert.Equal(t, sum, c.Frontmatter[SourceSHAKey])
	assert.Equal(t, "txt", c.Frontmatter[SourceReaderKey])
	gen, ok := c.Frontmatter["generated"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, FileReader, gen["by"])

	// An empty title is the path's base.
	assert.Equal(t, "spec", WrapSource("files/spec", "files", "", "Text.\n", sum, "txt", now).Title)

	// The linter keeps the two keys: no finding on the file.
	assert.Empty(t, LintContent(c.ID, c.Dir, []byte(c.Content), LintOptions{}), "the file of a source lints clean")

	// The headings the chunker cuts by are the text's.
	secs := SplitSections(strings.TrimPrefix(c.Body, "\n")).secs
	require.Len(t, secs, 1)
	assert.Equal(t, []string{"Heading"}, secs[0].breadcrumb)
}

// A concept written with bare returns parses as its twin of line feeds — the type, the title, the links, the body —:
// a line end is read in one pass before the frontmatter is found. Content is the file as it was given, so an
// export writes it byte for byte.
func TestConceptWithBareReturns(t *testing.T) {
	cr := "---\rtype: Note\rtitle: A note\rstatus: draft\r---\r\r# A note\r\rSee [the other](other.md) and [one][one].\r\r[one]: foot.md\r"
	a, err := ParseConcept("notes/one", "notes", []byte(cr))
	require.NoError(t, err, "a lone return is a line break")
	b, err := ParseConcept("notes/one", "notes", []byte(strings.ReplaceAll(cr, "\r", "\n")))
	require.NoError(t, err)
	assert.Equal(t, "Note", a.Type)
	assert.Equal(t, "A note", a.Title)
	assert.Equal(t, StatusDraft, a.Status)
	assert.Equal(t, []string{"other.md", "foot.md"}, a.Links)
	assert.Equal(t, b.Body, a.Body)
	assert.Equal(t, b.Links, a.Links)
	assert.Equal(t, b.Frontmatter, a.Frontmatter)
	assert.Equal(t, cr, a.Content)
}

// A plain file written with bare returns is a Document whose title is its first heading and whose description its
// first prose line, as the same file of line feeds is.
func TestWrapDocumentWithBareReturns(t *testing.T) {
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)
	cr := []byte("# Read me\r\rThe text as it is.\r")
	a := WrapDocument("readme", "", cr, now)
	b := WrapDocument("readme", "", []byte(strings.ReplaceAll(string(cr), "\r", "\n")), now)
	assert.Equal(t, "Read me", a.Title)
	assert.Equal(t, "The text as it is.", a.Description)
	assert.Equal(t, b.Title, a.Title)
	assert.Equal(t, b.Description, a.Description)
	assert.Equal(t, b.Body, a.Body)
}

func TestFirstProseLine(t *testing.T) {
	long := strings.Repeat("a", 250)
	cases := []struct {
		name, text, want string
	}{
		{"the first text line", "# Title\n\nWhat the document is about.\n\nMore.\n", "What the document is about."},
		{"a body of a fence alone", "```go\nfmt.Println(1)\n```\n", ""},
		{"headings alone", "# A\n## B\n", ""},
		{"a table alone", "| a | b |\n|---|---|\n| 1 | 2 |\n", ""},
		{"an image alone", "![a chart](chart.png)\n", ""},
		{"a fence is skipped, what follows is read", "```\ncode\n```\nAfter the fence.\n", "After the fence."},
		{"a list's marker is trimmed", "- First item.\n- Second.\n", "First item."},
		{"an ordered list's marker is trimmed", "12. Twelfth step.\n", "Twelfth step."},
		{"a quote's marker is trimmed", "> Quoted words.\n", "Quoted words."},
		{"a bare marker is no prose", "- \n* \n---\nReal prose.\n", "Real prose."},
		{"carriage returns", "line one\r\nline two\r\n", "line one"},
		{"cut to 200 runes", long + "\n", long[:200]},
		{"empty", "", ""},
		{"spaces alone", "   \n\t\n", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, FirstProseLine(c.text))
		})
	}
}

// A frontmatter written by hand fails mostly on a value holding a colon-space unquoted; the parser's
// problem for it is the scanner's, and the file's text is in no answer.
func TestYAMLReason(t *testing.T) {
	_, err := ParseConcept("notes/one", "notes", []byte("---\ntype: Note\ntitle: one: two\n---\n\nBody.\n"))
	require.Error(t, err)
	plain := err
	_, typeErr := ParseConcept("notes/two", "notes", []byte("---\ntype: Note\n[a, b]: 1\n---\n\nBody.\n"))
	require.Error(t, typeErr)
	var te *yaml.TypeError
	require.ErrorAs(t, typeErr, &te, "a key that is a list fails the decode into a map of any")
	_, anchorErr := ParseConcept("notes/three", "notes", []byte("---\ntype: Note\ntags: *v4lue-th4t-must-n0t-sh0w\n---\n\nBody.\n"))
	require.Error(t, anchorErr)
	require.Contains(t, anchorErr.Error(), "v4lue-th4t-must-n0t-sh0w", "the parser's own message quotes the anchor")

	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"nil", nil, ""},
		{"a parser's problem under a wrap, the prefix cut", plain, YAMLProblemMappingValues},
		{"a TypeError", typeErr, ""},
		{"a TypeError under a wrap", fmt.Errorf("okf: x: frontmatter: %w", te), ""},
		{"a parser's message built with a value of the file", anchorErr, ""},
		{"a parser's problem of the parser, a line named", errors.New("yaml: line 3: did not find expected key"), "did not find expected key"},
		{"a parser's message with no line", errors.New("yaml: could not find expected ':'"), "could not find expected ':'"},
		{"the depth the scanner refused", errors.New("yaml: line 12: exceeded max depth of 10000"), "exceeded max depth of 10000"},
		{"the parser's words on an anchor's name", errors.New("yaml: unknown anchor 'v4lue-th4t-must-n0t-sh0w' referenced"), ""},
		{"the parser's words on a map key", errors.New("yaml: line 3: invalid map key: []interface {}{\"v4lue-th4t-must-n0t-sh0w\"}"), ""},
		{"the parser's word on a value that ends as a problem", errors.New("okf: notes/one: yaml: line 3: did not find expected key "), ""},
		{"not the parser's", errors.New("capsa: frontmatter does not parse: notes/one"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := YAMLReason(tc.err)
			assert.Equal(t, tc.want, got)
			assert.NotContains(t, got, "v4lue-th4t-must-n0t-sh0w", "a value of the file never enters the answer")
		})
	}
}
