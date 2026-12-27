package service

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// guideFile has headings at positions 1..6: Guide, Setup, Prerequisites,
// Steps, Step 1, Notes.
const guideFile = `---
type: Playbook
title: Guide
description: How to deploy
---
# Guide

Intro text.

## Setup

Install first.

### Prerequisites

A terminal.

## Steps

Do the work.

### Step 1

First.

## Notes

Keep this.
`

func newEditor(t *testing.T) (*Service, *store.Token, store.Store, *serviceFixture) {
	t.Helper()
	f := newServiceFixture(t)
	return f.svc, token(t, f.svc, store.ScopeRead, store.ScopeWrite), f.repo, &f
}

// editInfoOf reads what the newest concept.edit row of a concept says.
func editInfoOf(t *testing.T, repo store.Store) (op string, heading any) {
	t.Helper()
	return editInfoOfPath(t, repo, "guide")
}

// editInfoOfPath reads what the newest concept.edit row of a concept says.
func editInfoOfPath(t *testing.T, repo store.Store, conceptPath string) (op string, heading any) {
	t.Helper()
	e := mustAudit(t, repo, "concept.edit", conceptPath)
	opv, _ := mustKey(t, e.Detail, "op").(string)
	return opv, mustKey(t, e.Detail, "heading")
}

// The expected version is checked in the transaction of the write: a stale
// one is refused with the stored version in the error and nothing is
// written; a concept that does not exist yet is a conflict that is not found.
func TestPutConceptExpectedVersion(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	const note = "---\ntype: Note\n---\nfirst\n"
	_, created, err := svc.PutConcept(t.Context(), writer, f.slug, "notes/a", note, ExpectVersion(1))
	require.Error(t, err, "the concept does not exist: version 1 was expected")
	assert.False(t, created)
	require.ErrorIs(t, err, ErrVersionConflict)
	require.ErrorIs(t, err, store.ErrNotFound)
	stored, expected, ok := StoredVersion(err)
	require.True(t, ok)
	assert.Equal(t, 0, stored)
	assert.Equal(t, 1, expected)

	v, created, err := svc.PutConcept(t.Context(), writer, f.slug, "notes/a", note)
	require.NoError(t, err)
	assert.True(t, created)
	require.Equal(t, 1, v.Version)

	// A no-op with the right version; a write with a stale one.
	_, created, err = svc.PutConcept(t.Context(), writer, f.slug, "notes/a", note, ExpectVersion(1))
	require.NoError(t, err)
	assert.False(t, created)
	_, created, err = svc.PutConcept(t.Context(), writer, f.slug, "notes/a", note+"second\n", ExpectVersion(1))
	require.NoError(t, err)
	assert.False(t, created)
	assert.Equal(t, 2, mustGet(t, svc, writer, f.slug, "notes/a").Version)
	_, created, err = svc.PutConcept(t.Context(), writer, f.slug, "notes/a", note+"third\n", ExpectVersion(1))
	require.Error(t, err)
	assert.False(t, created)
	stored, expected, ok = StoredVersion(err)
	require.True(t, ok)
	assert.Equal(t, 2, stored)
	assert.Equal(t, 1, expected)
	assert.Contains(t, err.Error(), "notes/a is at version 2, not 1", "identifiers only in the message")
	assert.Len(t, f.versions(t, "notes/a"), 2, "nothing was written for the stale version")
	latest := f.versions(t, "notes/a")[0].Content
	assert.True(t, strings.HasSuffix(latest, "first\nsecond\n"), "the last write stands: %q", latest)

	// The same content with a stale version is a no-op, not a conflict: the
	// caller's own write landed and its answer was lost.
	_, created, err = svc.PutConcept(t.Context(), writer, f.slug, "notes/a", note+"second\n", ExpectVersion(1))
	require.NoError(t, err)
	assert.False(t, created)
	assert.Len(t, f.versions(t, "notes/a"), 2, "nothing was written")

	// A deprecation takes the option; its audit row is its own action, and
	// every row carries the version after the write.
	_, err = svc.DeprecateConcept(t.Context(), writer, f.slug, "notes/a", "", ExpectVersion(1))
	require.ErrorIs(t, err, ErrVersionConflict)
	_, err = svc.DeprecateConcept(t.Context(), writer, f.slug, "notes/a", "", ExpectVersion(2))
	require.NoError(t, err)
	assert.EqualValues(t, 3, mustKey(t, mustAudit(t, repo, "concept.deprecate", "notes/a").Detail, "version"))
	// The put rows of notes/a, newest first, each carrying the version after it.
	var puts []store.AuditEntry
	for _, e := range auditEntries(t, repo) {
		if e.Action == auditConceptPut && e.Path == "notes/a" {
			puts = append(puts, e)
		}
	}
	require.Len(t, puts, 4)
	for i, want := range []bool{false, true, false, true} {
		assert.Equal(t, want, mustKey(t, puts[i].Detail, "changed"), "put row %d", i)
	}
	assert.EqualValues(t, 2, mustKey(t, puts[0].Detail, "version"), "the retry: the stored version")
	assert.EqualValues(t, 1, mustKey(t, puts[0].Detail, "expected_version"))
	assert.EqualValues(t, 2, mustKey(t, puts[1].Detail, "version"), "the write of version 2")
	assert.Equal(t, true, mustKey(t, puts[3].Detail, "created"), "the creation")
}

// expected_version means one thing on every surface: absent is no check,
// 0 creates only, n must match. A creation-only write of a taken path is refused
// with the version it is at — not worded as not found — be the content the same.
func TestPutConceptMustNotExist(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	const note = "---\ntype: Note\n---\nfirst\n"

	v, created, err := svc.PutConcept(t.Context(), writer, f.slug, "notes/new", note, MustNotExist())
	require.NoError(t, err)
	assert.True(t, created)
	assert.Equal(t, 1, v.Version)
	assert.EqualValues(t, 0, mustKey(t, mustAudit(t, repo, auditConceptPut, "notes/new").Detail, "expected_version"))

	// The same call again, with the very content: still refused: a creation was asked.
	for name, opt := range map[string]WriteOption{"MustNotExist": MustNotExist(), "ExpectVersion(0)": ExpectVersion(0)} {
		_, created, err = svc.PutConcept(t.Context(), writer, f.slug, "notes/new", note, opt)
		require.ErrorIs(t, err, ErrVersionConflict, name)
		require.NotErrorIs(t, err, store.ErrNotFound, name)
		assert.False(t, created, name)
		stored, expected, ok := StoredVersion(err)
		require.True(t, ok, name)
		assert.Equal(t, 1, stored, name)
		assert.Equal(t, 0, expected, name)
	}
	require.EqualError(t, err, "capsa: version conflict: notes/new exists, at version 1; it was to be created new")
	assert.Len(t, f.versions(t, "notes/new"), 1, "nothing was written")

	// Without the option, a put is what it was: no check.
	_, _, err = svc.PutConcept(t.Context(), writer, f.slug, "notes/new", note+"second\n")
	require.NoError(t, err)
	assert.Equal(t, 2, mustGet(t, svc, writer, f.slug, "notes/new").Version)

	// A version that makes no sense is refused as an argument, before any
	// write; so is "must not exist" on a deprecation, which needs the concept.
	_, _, err = svc.PutConcept(t.Context(), writer, f.slug, "notes/x", note, ExpectVersion(-1))
	require.ErrorIs(t, err, ErrInvalidVersion)
	_, err = svc.DeprecateConcept(t.Context(), writer, f.slug, "notes/new", "", ExpectVersion(0))
	require.ErrorIs(t, err, ErrInvalidVersion)
	_, err = svc.GetConcept(t.Context(), writer, f.slug, "notes/x")
	require.ErrorIs(t, err, store.ErrNotFound, "nothing was created by a refused call")
	_, err = svc.DeprecateConcept(t.Context(), writer, f.slug, "notes/new", "", MustNotExist())
	assert.ErrorIs(t, err, ErrInvalidVersion)
}

// A retried write — the first landed and its answer was lost — answers a no-op
// success with the stored version, for a put and for an edit. A conflict only
// when the stored content differs, or is below the version the caller read.
func TestRetriedWriteIsANoOp(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	const note = "---\ntype: Note\n---\nfirst\n"
	_, _, err := svc.PutConcept(t.Context(), writer, f.slug, "notes/a", note)
	require.NoError(t, err)

	// The same call comes again with the version read before the write of version 2.
	edit := note + "second\n"
	v, _, err := svc.PutConcept(t.Context(), writer, f.slug, "notes/a", edit, ExpectVersion(1))
	require.NoError(t, err)
	require.Equal(t, 2, v.Version)
	v, created, err := svc.PutConcept(t.Context(), writer, f.slug, "notes/a", edit, ExpectVersion(1))
	require.NoError(t, err)
	assert.False(t, created)
	assert.Equal(t, 2, v.Version, "the stored version, not the expected one")
	assert.Len(t, f.versions(t, "notes/a"), 2, "the retry wrote no version")
	rows := auditEntries(t, repo)
	require.GreaterOrEqual(t, len(rows), 3)
	retry := rows[0] // the newest row is the retry's
	assert.Equal(t, auditConceptPut, retry.Action)
	assert.Equal(t, false, mustKey(t, retry.Detail, "changed"), "the row of the retry says nothing changed")
	assert.EqualValues(t, 2, mustKey(t, retry.Detail, "version"))
	assert.EqualValues(t, 1, mustKey(t, retry.Detail, "expected_version"))

	// A different content at the version read is the zombie write: refused.
	_, _, err = svc.PutConcept(t.Context(), writer, f.slug, "notes/a", note+"third\n", ExpectVersion(1))
	require.ErrorIs(t, err, ErrVersionConflict)
	stored, expected, ok := StoredVersion(err)
	require.True(t, ok)
	assert.Equal(t, 2, stored)
	assert.Equal(t, 1, expected)

	// An edit the same way: the same call again is a no-op; another text is refused.
	_, _, err = svc.PutConcept(t.Context(), writer, f.slug, "guide", guideFile)
	require.NoError(t, err)
	change := &Edit{Section: fixtureNotes, Content: fixtureKeepThisInstead}
	v, changed, err := svc.EditConcept(t.Context(), writer, f.slug, "guide", change, ExpectVersion(1))
	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, 2, v.Version)
	v, changed, err = svc.EditConcept(t.Context(), writer, f.slug, "guide", change, ExpectVersion(1))
	require.NoError(t, err)
	assert.False(t, changed)
	assert.Equal(t, 2, v.Version)
	assert.Len(t, f.versions(t, "guide"), 2)
	_, _, err = svc.EditConcept(t.Context(), writer, f.slug, "guide", &Edit{Section: fixtureNotes, Content: "Third."}, ExpectVersion(1))
	require.ErrorIs(t, err, ErrVersionConflict)
	assert.Len(t, f.versions(t, "guide"), 2, "nothing was written for the stale version")
}

// duplicatedHeadings has "Notes" twice, under two parents, and ends under one of
// them — a bare name in it is a guess. Its headings: Guide, Setup, Notes, Top,
// Steps, Notes.
const duplicatedHeadings = `---
type: Playbook
title: Dup
---
# Guide

## Setup

### Notes

setup note

## Top

text

## Steps

### Notes

steps note
`

// The text of an append may open with the heading line of its own section: the heading is written
// once, at the level section names. A heading the text doubles — inside the text, or against the
// body — is refused naming the text as the one that carries it; a heading the body never had is
// never said to exist.
func TestEditConceptAppendAndTheTextsHeadingLines(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	const note = "---\ntype: Note\ntitle: Guide note\n---\n# Guide\r\n\r\n## Steps\r\n\r\nstep one\r\n\r\n## Notes\r\n\r\nnote a\r\n"
	put := func(path string) {
		_, _, err := svc.PutConcept(t.Context(), writer, f.slug, path, note)
		require.NoError(t, err)
	}
	appending := func(path string, e *Edit) (*ConceptView, bool, error) {
		v, changed, err := svc.EditConcept(t.Context(), writer, f.slug, path, e)
		if v != nil {
			assert.NotContains(t, v.Content, "## History\r\n\r\n## History", "the heading is written once")
			assert.NotContains(t, v.Content, "## history\r\n\r\n## history", "the heading is written once")
		}
		return v, changed, err
	}

	// The heading line in the text — at the section's level, at another, spelled in another case,
	// or with the section written with its hashes — is the section's own: the body ends with the
	// section once, its text under it, in the body's own line break and in the section's spelling.
	for name, c := range map[string]struct {
		edit *Edit
		want string
	}{
		"its level":     {&Edit{Section: "History", Append: true, Content: "## History\n\nfirst\n"}, "## History\r\n\r\nfirst\r\n"},
		"another level": {&Edit{Section: "History", Append: true, Content: "### History\n\nfirst\n"}, "## History\r\n\r\nfirst\r\n"},
		"with hashes":   {&Edit{Section: "## History", Append: true, Content: "## History\n\nfirst\n"}, "## History\r\n\r\nfirst\r\n"},
		"case blind":    {&Edit{Section: "history", Append: true, Content: "## HISTORY  \n\nfirst\n"}, "## history\r\n\r\nfirst\r\n"},
	} {
		path := "own/" + strings.ReplaceAll(name, " ", "-")
		put(path)
		v, changed, err := appending(path, c.edit)
		require.NoError(t, err, name)
		assert.True(t, changed, name)
		assert.True(t, strings.HasSuffix(v.Content, c.want), "%s: %q", name, v.Content)
		assert.Equal(t, 1, strings.Count(strings.ToLower(v.Content), "history"), "%s: once", name)
	}

	// The heading line alone is no text.
	put("own/line")
	_, _, err := appending("own/line", &Edit{Section: "History", Append: true, Content: "## History"})
	require.ErrorIs(t, err, ErrInvalidSection)
	assert.Contains(t, err.Error(), "an append needs the text under the heading")

	// A heading the text carries twice, and the body nowhere: the text is named as the carrier.
	for name, c := range map[string]struct {
		text, want string
	}{
		"under the section": {"### Day\n\none\n\n### Day\n\ntwo", `the text you append carries the heading "Day" twice under "Guide > History"`},
		"under the title":   {"## Day\n\none\n\n## Day\n\ntwo", `the text you append carries the heading "Day" twice under "Guide"`},
		"at the top level":  {"# Day\n\none\n\n# Day\n\ntwo", `the text you append carries the heading "Day" twice at the top level`},
	} {
		path := "own/" + strings.ReplaceAll(name, " ", "-")
		put(path)
		_, _, err := appending(path, &Edit{Section: "History", Append: true, Content: c.text})
		require.ErrorIs(t, err, ErrInvalidSection, name)
		assert.Contains(t, err.Error(), c.want, name)
		assert.NotContains(t, err.Error(), "exists", name)
	}

	// A heading the text carries that the body has: the text is named as the carrier, and the place.
	put("own/exists")
	_, _, err = appending("own/exists", &Edit{Section: "History", Append: true, Content: "## Notes\n\nfrom the text"})
	require.ErrorIs(t, err, ErrInvalidSection)
	assert.Contains(t, err.Error(), `the text you append carries the heading "Notes", which exists under "Guide"`)
	// The heading of the section itself, when the body has it: as before.
	_, _, err = appending("own/exists", &Edit{Section: "Notes", Append: true, Content: "another"})
	require.ErrorIs(t, err, ErrInvalidSection)
	assert.Contains(t, err.Error(), `the heading "Notes" exists under "Guide"; replace it, or name another`)
	assert.Equal(t, 1, len(f.versions(t, "own/exists")), "nothing of the refusals was written")

	// A retried append whose text opens with the heading line is the no-op a retried append is.
	put("own/retry")
	_, _, err = appending("own/retry", &Edit{Section: "History", Append: true, Content: "first"})
	require.NoError(t, err)
	v, changed, err := appending("own/retry", &Edit{Section: "History", Append: true, Content: "## History\n\nfirst"})
	require.NoError(t, err)
	assert.False(t, changed)
	assert.Equal(t, 2, v.Version, "no second version")
	assert.Len(t, f.versions(t, "own/retry"), 2)
	op, heading := editInfoOfPath(t, repo, "own/retry")
	assert.Equal(t, "append", op)
	assert.EqualValues(t, 4, heading, "the row of the retry names the heading the text is under")

	// A text with subsections: its retry is the no-op too, the whole block compared — a text that differs
	// under the same heading is refused.
	put("own/blocks")
	withDays := &Edit{Section: "History", Append: true, Content: "first\n\n### Day\n\none\n"}
	_, _, err = appending("own/blocks", withDays)
	require.NoError(t, err)
	v, changed, err = appending("own/blocks", &Edit{Section: "History", Append: true, Content: "## History\n\nfirst\n\n### Day\n\none\n"})
	require.NoError(t, err)
	assert.False(t, changed, "the same block, with its heading line: a retried append")
	assert.Equal(t, 2, v.Version, "no second version")
	_, _, err = appending("own/blocks", &Edit{Section: "History", Append: true, Content: "first\n\n### Day\n\nanother\n"})
	require.ErrorIs(t, err, ErrInvalidSection, "the same heading, another text under a subsection")
	assert.Contains(t, err.Error(), `the heading "History" exists under "Guide"`)
}

// withoutOwnHeading reads the first line of a text the way an append does.
func TestWithoutOwnHeading(t *testing.T) {
	for _, c := range []struct {
		text, title, want string
		own               bool
	}{
		{"## Notes\n\nunder\n", "Notes", "under\n", true},
		{"### notes\n\nunder", "Notes", "under", true},
		{"Notes\n\nunder\n", "Notes", "Notes\n\nunder\n", false},       // not a heading line
		{"## Other\n\nunder\n", "Notes", "## Other\n\nunder\n", false}, // another section's
		{"under\n\n## Notes\n", "Notes", "under\n\n## Notes\n", false}, // not the first line
		{"## Notes", "Notes", "", true},                                // the line alone
		{"", "Notes", "", false},
	} {
		got, own := withoutOwnHeading(c.text, c.title, "\n")
		assert.Equal(t, c.want, got, "%q", c.text)
		assert.Equal(t, c.own, own, "%q", c.text)
	}
}

// A retried append is the no-op a retried append is, as the first one wrote it: a body without headings
// gave the first one the first level and gives the retry one deeper, so the retry is read by the title;
// the first line's indentation is the text's; a sibling section the text carries is in the block compared.
func TestEditConceptAppendRetryAsTheFirstOneWroteIt(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	const note = "---\ntype: Note\ntitle: Guide note\n---\n# Guide\r\n\r\n## Steps\r\n\r\nstep one\r\n\r\n## Notes\r\n\r\nnote a\r\n"
	put := func(path string) {
		_, _, err := svc.PutConcept(t.Context(), writer, f.slug, path, note)
		require.NoError(t, err)
	}
	appending := func(path string, e *Edit) (*ConceptView, bool, error) {
		v, changed, err := svc.EditConcept(t.Context(), writer, f.slug, path, e)
		if v != nil {
			assert.Equal(t, 1, strings.Count(strings.ToLower(v.Content), "history"), "the heading is written once")
		}
		return v, changed, err
	}

	// A body without headings: the first append takes the first level, and the body reads as a title
	// since — the same call again changes nothing; another text under that name is refused.
	_, _, err := svc.PutConcept(t.Context(), writer, f.slug, "retry/bare", "---\ntype: Note\n---\nno heading here\n")
	require.NoError(t, err)
	first := &Edit{Section: "History", Append: true, Content: "## History\n\nfirst"}
	_, changed, err := appending("retry/bare", first)
	require.NoError(t, err)
	require.True(t, changed)
	v, changed, err := appending("retry/bare", first)
	require.NoError(t, err)
	assert.False(t, changed, "the same call again: a retried append")
	assert.Equal(t, 2, v.Version, "no second version")
	assert.True(t, strings.HasSuffix(v.Content, "# History\n\nfirst\n"), "%q", v.Content)
	op, heading := editInfoOfPath(t, repo, "retry/bare")
	assert.Equal(t, "append", op)
	assert.EqualValues(t, 1, heading, "the row of the retry names the heading the text is under")
	// Another text under that name is no retry: it lands where the level of now puts it, under the body's
	// lone title — as a bare name always landed there.
	v, changed, err = svc.EditConcept(t.Context(), writer, f.slug, "retry/bare", &Edit{Section: "History", Append: true, Content: "another"})
	require.NoError(t, err)
	assert.True(t, changed)
	assert.True(t, strings.HasSuffix(v.Content, "## History\n\nanother\n"), "%q", v.Content)

	// A text whose first line is indented: the indentation is the text's, stored and compared.
	put("retry/indent")
	indented := &Edit{Section: "History", Append: true, Content: "## History\n\n    code"}
	_, changed, err = appending("retry/indent", indented)
	require.NoError(t, err)
	require.True(t, changed)
	v, changed, err = appending("retry/indent", indented)
	require.NoError(t, err)
	assert.False(t, changed, "the same text, its first line indented: a retried append")
	assert.Equal(t, 2, v.Version, "no second version")
	assert.True(t, strings.HasSuffix(v.Content, "## History\r\n\r\n    code\r\n"), "%q", v.Content)

	// A text that carries a sibling section: the whole block is compared — with the heading line and
	// without it; a changed sibling is the refusal.
	for name, e := range map[string]*Edit{
		"with the heading line": {Section: "## History", Append: true, Content: "## History\n\nfirst\n\n## Day\n\none"},
		"without it":            {Section: "## History", Append: true, Content: "first\n\n## Day\n\none"},
	} {
		path := "retry/sibling-" + strings.ReplaceAll(name, " ", "-")
		put(path)
		_, changed, err := appending(path, e)
		require.NoError(t, err, name)
		require.True(t, changed, name)
		v, changed, err := appending(path, e)
		require.NoError(t, err, name)
		assert.False(t, changed, name)
		assert.Equal(t, 2, v.Version, "%s: no second version", name)
	}
	put("retry/sibling-changed")
	_, _, err = appending("retry/sibling-changed", &Edit{Section: "## History", Append: true, Content: "## History\n\nfirst\n\n## Day\n\none"})
	require.NoError(t, err)
	_, _, err = appending("retry/sibling-changed", &Edit{Section: "## History", Append: true, Content: "## History\n\nfirst\n\n## Day\n\nONE"})
	require.ErrorIs(t, err, ErrInvalidSection, "the same heading, a changed sibling")
	assert.Contains(t, err.Error(), `the heading "History" exists under "Guide"; replace it, or name another`)
	assert.Len(t, f.versions(t, "retry/sibling-changed"), 2, "nothing of the refusal was written")
}

// A retried append is read by the block the first one wrote, under the heading the append names: an append
// that landed before another one is still the no-op on its retry, the later section below its block; a text
// that carries a heading the body shares under another name is the refusal, never a silent success.
func TestEditConceptAppendRetryUnderItsOwnHeading(t *testing.T) {
	svc, writer, _, f := newEditor(t)
	const note = "---\ntype: Note\ntitle: Guide note\n---\n# Guide\n\n## Steps\n\nstep one\n"
	for name, nl := range map[string]string{"LF": "\n", "CRLF": "\r\n"} {
		t.Run(name, func(t *testing.T) {
			// History, then Other, then the retry of History — the name written bare and with its hashes.
			for form, section := range map[string]string{"leveled": "## History", "bare": "History"} {
				path := "retry/own-" + strings.ToLower(name) + "-" + form
				_, _, err := svc.PutConcept(t.Context(), writer, f.slug, path, strings.ReplaceAll(note, "\n", nl))
				require.NoError(t, err)
				first := &Edit{Section: section, Append: true, Content: "first"}
				_, changed, err := svc.EditConcept(t.Context(), writer, f.slug, path, first)
				require.NoError(t, err)
				require.True(t, changed)
				_, changed, err = svc.EditConcept(t.Context(), writer, f.slug, path, &Edit{Section: "## Other", Append: true, Content: "second"})
				require.NoError(t, err)
				require.True(t, changed)
				v, changed, err := svc.EditConcept(t.Context(), writer, f.slug, path, first)
				require.NoError(t, err, form)
				assert.False(t, changed, "%s: the retry of the first append", form)
				assert.Equal(t, 3, v.Version, "%s: no second version", form)
				assert.Equal(t, 1, strings.Count(strings.ToLower(v.Content), "history"), "written once")
				assert.Len(t, f.versions(t, path), 3)
			}
		})
	}

	// A body that holds a heading twice: a text carrying that heading under another name is refused, never
	// answered the no-op of the first one's block.
	_, _, err := svc.PutConcept(t.Context(), writer, f.slug, "retry/own-shared", "---\ntype: Note\n---\n# Day\n\n# Day\n\none\n")
	require.NoError(t, err)
	_, _, err = svc.EditConcept(t.Context(), writer, f.slug, "retry/own-shared", &Edit{Section: "## History", Append: true, Content: "# Day\n\none"})
	require.ErrorIs(t, err, ErrInvalidSection)
	assert.Contains(t, err.Error(), `the text you append carries the heading "Day", which exists at the top of the body`)
	assert.Len(t, f.versions(t, "retry/own-shared"), 1, "nothing was written")
}

// A leveled name's retry is read as a bare one's is: an append that landed before a later append of a level
// above is still the no-op on its retry, under the heading it had — the landed check runs for a leveled
// name too, before the level of now would put a second section of that name under the later one.
func TestEditConceptLeveledAppendRetryUnderALaterSection(t *testing.T) {
	svc, writer, _, f := newEditor(t)
	_, _, err := svc.PutConcept(t.Context(), writer, f.slug, "retry/leveled", "---\ntype: Note\ntitle: Guide note\n---\n# Guide\n\n## Steps\n\nstep one\n")
	require.NoError(t, err)
	first := &Edit{Section: "## History", Append: true, Content: "first"}
	_, changed, err := svc.EditConcept(t.Context(), writer, f.slug, "retry/leveled", first)
	require.NoError(t, err)
	require.True(t, changed)
	v, changed, err := svc.EditConcept(t.Context(), writer, f.slug, "retry/leveled", &Edit{Section: "# Other", Append: true, Content: "second"})
	require.NoError(t, err)
	require.True(t, changed)
	assert.True(t, strings.HasSuffix(v.Content, "# Guide\n\n## Steps\n\nstep one\n\n## History\n\nfirst\n\n# Other\n\nsecond\n"),
		"the first append under Guide, the second of a level above after it: %q", v.Content)
	v, changed, err = svc.EditConcept(t.Context(), writer, f.slug, "retry/leveled", first)
	require.NoError(t, err)
	assert.False(t, changed, "the retry of the first append, its name written with its hashes")
	assert.Equal(t, 3, v.Version, "no second version")
	assert.Equal(t, 1, strings.Count(strings.ToLower(v.Content), "history"), "no second History under Other")
	assert.Len(t, f.versions(t, "retry/leveled"), 3)
}

// The end of a landed block is the end of the body or a section's heading as the outline reads it: a line
// that only looks like a heading inside a fenced block of the stored text is no boundary, and a text cut
// before it is another text under a heading the body has — the refusal, through both paths of the retry.
func TestEditConceptAppendRetryStopsAtASection(t *testing.T) {
	svc, writer, _, f := newEditor(t)
	const whole = "```text\nfirst\n\n# still code\n```"
	for form, section := range map[string]string{"leveled": "## History", "bare": "History"} {
		path := "retry/fence-" + form
		_, _, err := svc.PutConcept(t.Context(), writer, f.slug, path, "---\ntype: Note\ntitle: Guide note\n---\n# Guide\n\n## Steps\n\nstep one\n")
		require.NoError(t, err, form)
		first := &Edit{Section: section, Append: true, Content: whole}
		_, changed, err := svc.EditConcept(t.Context(), writer, f.slug, path, first)
		require.NoError(t, err, form)
		require.True(t, changed, form)
		v, changed, err := svc.EditConcept(t.Context(), writer, f.slug, path, first)
		require.NoError(t, err, form)
		assert.False(t, changed, "%s: the fenced block whole, again: a retried append", form)
		assert.Equal(t, 2, v.Version, form)
		_, _, err = svc.EditConcept(t.Context(), writer, f.slug, path, &Edit{Section: section, Append: true, Content: "```text\nfirst"})
		require.ErrorIs(t, err, ErrInvalidSection, form)
		assert.Contains(t, err.Error(), `the heading "History" exists under "Guide"; replace it, or name another`, form)
		assert.Len(t, f.versions(t, path), 2, "%s: nothing of the refusal was written", form)
	}
}

// An edit never doubles a heading and never guesses: an append or a rename whose
// breadcrumb is taken is refused with the heading and its parent; a name that
// addresses several sections is refused with the count; a retried append is a no-op.
func TestEditConceptRefusesDuplicatesAndAmbiguity(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	_, _, err := svc.PutConcept(t.Context(), writer, f.slug, "dup", duplicatedHeadings)
	require.NoError(t, err)

	// A bare name that addresses two sections is refused; the breadcrumb
	// edits the one it names.
	_, _, err = svc.EditConcept(t.Context(), writer, f.slug, "dup", &Edit{Section: fixtureNotes, Content: "x"})
	require.ErrorIs(t, err, ErrInvalidSection)
	assert.Contains(t, err.Error(), `"Notes" names 2 sections; name it as "Parent > Child"`)
	v, changed, err := svc.EditConcept(t.Context(), writer, f.slug, "dup", &Edit{Section: "Setup > Notes", Content: "changed"})
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Contains(t, v.Content, "### Notes\n\nchanged")
	assert.Contains(t, v.Content, "steps note", "the other Notes is untouched")

	// An append of a heading the body has at that place is refused: at the
	// top of the body, or under the parent the body ends with.
	for name, e := range map[string]*Edit{
		"top level":      {Section: fixtureTop, Append: true, Content: "x"},
		"under a parent": {Section: "### Notes", Append: true, Content: "x"},
		"case blind":     {Section: "top", Append: true, Content: "x"},
	} {
		_, _, err = svc.EditConcept(t.Context(), writer, f.slug, "dup", e)
		require.ErrorIs(t, err, ErrInvalidSection, name)
		assert.Contains(t, err.Error(), "replace it, or name another", name)
	}
	_, _, err = svc.EditConcept(t.Context(), writer, f.slug, "dup", &Edit{Section: fixtureTop, Append: true, Content: "x"})
	assert.Contains(t, err.Error(), `the heading "Top" exists under "Guide"; replace it, or name another`, "the body's lone title is the parent of its top-level sections")
	_, _, err = svc.EditConcept(t.Context(), writer, f.slug, "dup", &Edit{Section: "### Notes", Append: true, Content: "x"})
	assert.Contains(t, err.Error(), `the heading "Notes" exists under "Guide > Steps"`)

	// An append at a free place lands; the same append again is a no-op, and with
	// another text it is refused.
	before := mustGet(t, svc, writer, f.slug, "dup").Version
	add := &Edit{Section: fixtureNotes, Append: true, Content: "top note"}
	v, changed, err = svc.EditConcept(t.Context(), writer, f.slug, "dup", add)
	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, before+1, v.Version)
	assert.True(t, strings.HasSuffix(v.Content, "## Notes\n\ntop note\n"), "appended at the document's level: %q", v.Content)
	v, changed, err = svc.EditConcept(t.Context(), writer, f.slug, "dup", add, ExpectVersion(before))
	require.NoError(t, err)
	assert.False(t, changed)
	assert.Equal(t, before+1, v.Version, "no second version, and the stored one is the answer")
	assert.Len(t, f.versions(t, "dup"), before+1, "nothing was written")
	op, heading := editInfoOfPath(t, repo, "dup")
	assert.Equal(t, "append", op)
	assert.EqualValues(t, 7, heading, "the row of the retry names the heading the text is under")
	_, _, err = svc.EditConcept(t.Context(), writer, f.slug, "dup", &Edit{Section: fixtureNotes, Append: true, Content: "another"})
	require.ErrorIs(t, err, ErrInvalidSection)
	assert.Contains(t, err.Error(), `the heading "Notes" exists under "Guide"; replace it, or name another`)
	assert.Len(t, f.versions(t, "dup"), before+1, "the body was not doubled")

	// A rename to a heading the body has under the same parent is refused.
	// (Its subsections follow its new breadcrumb, so a subsection can only
	// collide after the renamed heading itself does.)
	_, _, err = svc.EditConcept(t.Context(), writer, f.slug, "dup", &Edit{Section: fixtureTop, Rename: fixtureSetup})
	require.ErrorIs(t, err, ErrInvalidSection)
	assert.Contains(t, err.Error(), `renaming it would make a second heading "Setup" under "Guide"; name another`)
	_, _, err = svc.EditConcept(t.Context(), writer, f.slug, "dup", &Edit{Section: fixtureSetup, Rename: fixtureSteps})
	require.ErrorIs(t, err, ErrInvalidSection)
	assert.Contains(t, err.Error(), `renaming it would make a second heading "Steps" under "Guide"; name another`)
	v, _, err = svc.EditConcept(t.Context(), writer, f.slug, "dup", &Edit{Section: fixtureTop, Rename: "Bottom"})
	require.NoError(t, err)
	assert.Contains(t, v.Content, "## Bottom\n\ntext")
	assert.NotContains(t, v.Content, "## Top")
}

// A body that already shares a heading text is not refused for it: an edit
// elsewhere lands, and the shared name is the one that is ambiguous.
func TestEditConceptAllowsWhatTheBodyAlreadyShares(t *testing.T) {
	svc, writer, _, f := newEditor(t)
	shared := "---\ntype: Note\n---\n\n## Notes\n\none\n\n## Notes\n\ntwo\n\n## Other\n\ntext\n"
	_, _, err := svc.PutConcept(t.Context(), writer, f.slug, "shared", shared)
	require.NoError(t, err)
	v, changed, err := svc.EditConcept(t.Context(), writer, f.slug, "shared", &Edit{Section: "Other", Content: "edited"})
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Contains(t, v.Content, "## Other\n\nedited")
	_, _, err = svc.EditConcept(t.Context(), writer, f.slug, "shared", &Edit{Section: fixtureNotes, Delete: true})
	require.ErrorIs(t, err, ErrInvalidSection)
	assert.Contains(t, err.Error(), `"Notes" names 2 sections`)
}

// The view of a write says whether it stored a version: the first write is changed: true;
// an identical re-put or a repeat deprecation is changed: false; an edit answers the same
// in its view and as its second value; a read leaves the field out.
func TestConceptViewSaysChanged(t *testing.T) {
	svc, writer, _, f := newEditor(t)
	const note = "---\ntype: Note\n---\nfirst\n"
	v, _, err := svc.PutConcept(t.Context(), writer, f.slug, "notes/a", note)
	require.NoError(t, err)
	assert.True(t, v.Changed)
	assert.Equal(t, 1, v.Version)
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"changed":true`)

	v, _, err = svc.PutConcept(t.Context(), writer, f.slug, "notes/a", note, ExpectVersion(1))
	require.NoError(t, err)
	assert.False(t, v.Changed)
	assert.Equal(t, 1, v.Version)
	raw, err = json.Marshal(v)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), `"changed"`)

	v, err = svc.DeprecateConcept(t.Context(), writer, f.slug, "notes/a", "")
	require.NoError(t, err)
	assert.True(t, v.Changed)
	assert.Equal(t, 2, v.Version)
	v, err = svc.DeprecateConcept(t.Context(), writer, f.slug, "notes/a", "")
	require.NoError(t, err)
	assert.False(t, v.Changed, "deprecated already: nothing changed")
	assert.Equal(t, 2, v.Version)

	_, _, err = svc.PutConcept(t.Context(), writer, f.slug, "guide", guideFile)
	require.NoError(t, err)
	v, changed, err := svc.EditConcept(t.Context(), writer, f.slug, "guide", &Edit{Section: fixtureNotes, Content: fixtureKeepThisInstead})
	require.NoError(t, err)
	assert.True(t, changed)
	assert.True(t, v.Changed)
	v, changed, err = svc.EditConcept(t.Context(), writer, f.slug, "guide", &Edit{Section: fixtureNotes, Content: fixtureKeepThisInstead})
	require.NoError(t, err)
	assert.False(t, changed)
	assert.False(t, v.Changed)

	got := mustGet(t, svc, writer, f.slug, "guide")
	assert.False(t, got.Changed)
	raw, err = json.Marshal(got)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), `"changed"`, "a read leaves it empty")
}

// A malformed frontmatter is refused with a sentinel that names the path and
// nothing of the file: the parser's message may quote a key or an anchor.
func TestPutConceptMalformedFrontmatter(t *testing.T) {
	svc, writer, _, f := newEditor(t)
	for name, content := range map[string]string{
		"an unclosed list":     "---\ntype: Note\ntags: [a, b\n---\nbody\n",
		"a mapping in a value": "---\ntype: Note\ntitle: a: b\n---\nbody\n",
		"an unknown anchor":    "---\ntype: Note\ntitle: *CANARY-ANCHOR-9a71\n---\nbody\n",
	} {
		_, _, err := svc.PutConcept(t.Context(), writer, f.slug, "notes/x", content)
		require.Error(t, err, name)
		require.ErrorIs(t, err, errMalformedFrontmatter, name)
		assert.NotContains(t, err.Error(), "yaml:", name)
		assert.NotContains(t, err.Error(), "CANARY", name)
		assert.Contains(t, err.Error(), "notes/x", name)
	}
}

// The section edits: replace, append, delete, rename — what each touches
// and what each leaves alone, the errors, the audit row.
func TestEditConceptOperations(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	_, _, err := svc.PutConcept(t.Context(), writer, f.slug, "guide", guideFile)
	require.NoError(t, err)

	// Replace: the section's own text, up to its first subsection; the
	// subsection stays, the heading line stays as written.
	v, changed, err := svc.EditConcept(t.Context(), writer, f.slug, "guide", &Edit{Section: fixtureSetup, Content: "Install the CLI first."})
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, 2, v.Version)
	assert.Contains(t, v.Content, "## Setup\n\nInstall the CLI first.\n\n### Prerequisites\n\nA terminal.\n")
	assert.NotContains(t, v.Content, "Install first.")
	op, heading := editInfoOf(t, repo)
	assert.Equal(t, "replace", op)
	assert.EqualValues(t, 2, heading, "the second heading of the body; its text is content and is not in the row")

	// Case and surrounding space do not count; a breadcrumb names a section
	// under a parent when the same text appears twice.
	_, _, err = svc.PutConcept(t.Context(), writer, f.slug, "twice", "---\ntype: Note\n---\n# T\n\n## Run\n\none\n\n## Build\n\ntwo\n\n### Run\n\nthree\n")
	require.NoError(t, err)
	v, changed, err = svc.EditConcept(t.Context(), writer, f.slug, "twice", &Edit{Section: "  build ", Content: "TWO"})
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Contains(t, v.Content, "## Build\n\nTWO\n\n### Run\n\nthree\n", "the first heading with that text, whatever its level")
	v, _, err = svc.EditConcept(t.Context(), writer, f.slug, "twice", &Edit{Section: "Build > Run", Content: "THREE"})
	require.NoError(t, err)
	assert.Contains(t, v.Content, "### Run\n\nTHREE\n", "the breadcrumb, not the top-level Run")
	assert.Contains(t, v.Content, "## Run\n\none\n", "which is left alone")

	// Append: a bare name takes the document's level; a name with its hashes
	// takes that level; the text follows after a blank line.
	v, changed, err = svc.EditConcept(t.Context(), writer, f.slug, "guide", &Edit{Section: fixtureTroubleshooting, Content: fixtureReadLogs, Append: true})
	require.NoError(t, err)
	assert.True(t, changed)
	assert.True(t, strings.HasSuffix(v.Content, "## Notes\n\nKeep this.\n\n## Troubleshooting\n\nRead the logs.\n"), v.Content)
	op, heading = editInfoOf(t, repo)
	assert.Equal(t, "append", op)
	assert.Nil(t, heading)
	v, _, err = svc.EditConcept(t.Context(), writer, f.slug, "guide", &Edit{Section: "### Details", Content: "More.", Append: true})
	require.NoError(t, err)
	assert.True(t, strings.HasSuffix(v.Content, "\n### Details\n\nMore.\n"), v.Content)
	v, _, err = svc.EditConcept(t.Context(), writer, f.slug, "guide", &Edit{Section: "Empty section", Append: true})
	require.NoError(t, err)
	assert.True(t, strings.HasSuffix(v.Content, "\n\n## Empty section\n"), "a heading alone")

	// A document whose lone top-level heading is its title: a section goes
	// under it; a body without headings takes a level-1 heading.
	_, _, err = svc.PutConcept(t.Context(), writer, f.slug, "lonely", "---\ntype: Note\n---\n# Title\n\ntext\n")
	require.NoError(t, err)
	v, _, err = svc.EditConcept(t.Context(), writer, f.slug, "lonely", &Edit{Section: fixtureNotes, Content: "x", Append: true})
	require.NoError(t, err)
	assert.Contains(t, v.Content, "\n\n## Notes\n\nx\n")
	_, _, err = svc.PutConcept(t.Context(), writer, f.slug, "plain", "---\ntype: Note\n---\nJust a paragraph.\n")
	require.NoError(t, err)
	// Nothing can be replaced in a body without headings, and the error says so.
	_, _, err = svc.EditConcept(t.Context(), writer, f.slug, "plain", &Edit{Section: "Anything", Content: "x"})
	require.EqualError(t, err, `capsa: section not found: "Anything"; memory_get returns the concept: name the heading as it is written, or as "Parent > Child"`)
	// An edit that names no section names its forms, whatever it carried: a replace's text, an append, a delete or a rename.
	_, _, err = svc.EditConcept(t.Context(), writer, f.slug, "plain", &Edit{Content: "x"})
	require.EqualError(t, err, "capsa: invalid section: section names the heading to edit — a replace carries its new text in content, a new section is append: true with its heading and text, a delete is delete: true and a rename is rename: the new heading, neither taking content")
	_, _, err = svc.EditConcept(t.Context(), writer, f.slug, "plain", &Edit{Delete: true})
	require.EqualError(t, err, "capsa: invalid section: section names the heading to edit — a replace carries its new text in content, a new section is append: true with its heading and text, a delete is delete: true and a rename is rename: the new heading, neither taking content")
	v, _, err = svc.EditConcept(t.Context(), writer, f.slug, "plain", &Edit{Section: fixtureNotes, Content: "Appended.", Append: true})
	require.NoError(t, err)
	assert.Equal(t, "---\ntype: Note\n---\nJust a paragraph.\n\n# Notes\n\nAppended.\n", v.Content)

	// Delete: the section with everything under it; what follows keeps its
	// place. A deleted last section leaves the body ending in one break.
	v, changed, err = svc.EditConcept(t.Context(), writer, f.slug, "guide", &Edit{Section: fixtureSteps, Delete: true})
	require.NoError(t, err)
	assert.True(t, changed)
	assert.NotContains(t, v.Content, "Step 1")
	assert.NotContains(t, v.Content, "Do the work.")
	assert.Contains(t, v.Content, "A terminal.\n\n## Notes\n\nKeep this.")
	op, heading = editInfoOf(t, repo)
	assert.Equal(t, "delete", op)
	assert.EqualValues(t, 4, heading)
	v, _, err = svc.EditConcept(t.Context(), writer, f.slug, "guide", &Edit{Section: "Empty section", Delete: true})
	require.NoError(t, err)
	assert.NotContains(t, v.Content, "Empty section")

	// Rename: the heading text changes, the level and the text stay.
	v, changed, err = svc.EditConcept(t.Context(), writer, f.slug, "guide", &Edit{Section: fixtureNotes, Rename: "Remarks"})
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Contains(t, v.Content, "## Remarks\n\nKeep this.")
	assert.NotContains(t, v.Content, "## Notes")
	op, heading = editInfoOf(t, repo)
	assert.Equal(t, "rename", op)
	assert.EqualValues(t, 4, heading, "Steps and Step 1 are gone: Notes is the fourth heading now")
	// The chunks are re-headed: search finds the section under its new name.
	svc.embed = embedtest.NewFake(store.VectorDim)
	_, err = svc.IndexPending(t.Context(), 100)
	require.NoError(t, err)
	res, err := svc.Search(t.Context(), writer, &Query{Text: "keep this", Bundle: f.slug, Limit: 1})
	require.NoError(t, err)
	require.Len(t, res.Hits, 1)
	assert.Equal(t, "guide", res.Hits[0].Path)
	assert.Contains(t, res.Hits[0].Text, "## Remarks\nKeep this.", "the small sections are packed into the chunk headed Guide, under the new name")
	assert.NotContains(t, res.Hits[0].Text, "## Notes")

	// The errors: a heading that is not there names the heading asked for and points
	// at memory_get — and carries nothing of the body, whose headings are content;
	// an edit that makes no sense; a concept or a bundle that is not there.
	_, _, err = svc.EditConcept(t.Context(), writer, f.slug, "guide", &Edit{Section: "Missing", Content: "x"})
	var notFound *sectionNotFoundError
	require.ErrorAs(t, err, &notFound)
	require.ErrorIs(t, err, ErrSectionNotFound)
	assert.Equal(t, "Missing", notFound.Section)
	assert.Contains(t, err.Error(), `section not found: "Missing"`)
	assert.Contains(t, err.Error(), "memory_get")
	for _, heading := range []string{"Guide", fixtureSetup, "Prerequisites", fixtureTroubleshooting} {
		assert.NotContains(t, err.Error(), heading, "no heading of the body in the error")
	}
	for name, e := range map[string]*Edit{
		"no edit":                nil,
		"no section":             {Content: "x"},
		"delete and rename":      {Section: fixtureSetup, Delete: true, Rename: "x"},
		"delete with content":    {Section: fixtureSetup, Delete: true, Content: "x"},
		"rename with content":    {Section: fixtureSetup, Rename: "x", Content: "y"},
		"append with a delete":   {Section: "x", Append: true, Delete: true},
		"append without heading": {Append: true, Content: "x"},
		"a two-line heading":     {Section: "a\nb", Append: true},
		"a hash-only heading":    {Section: "###", Append: true},
		"a two-line rename":      {Section: fixtureSetup, Rename: "a\nb"},
	} {
		_, _, err := svc.EditConcept(t.Context(), writer, f.slug, "guide", e)
		require.ErrorIs(t, err, ErrInvalidSection, name)
	}
	_, _, err = svc.EditConcept(t.Context(), writer, f.slug, "ghost", &Edit{Section: fixtureNotes, Content: "x"})
	require.ErrorIs(t, err, store.ErrNotFound)
	_, _, err = svc.EditConcept(t.Context(), writer, "no-bundle", "guide", &Edit{Section: fixtureNotes, Content: "x"})
	require.ErrorIs(t, err, ErrNoBundle, "an edit creates no bundle")
	bundles, err := svc.ListBundles(t.Context())
	require.NoError(t, err)
	assert.Len(t, bundles, 1)
	assert.Equal(t, writer.Name, mustAudit(t, repo, "concept.edit", "guide").Actor)
}

// An edit that changes nothing writes nothing — no version — and still
// checks the expected version.
func TestEditConceptUnchanged(t *testing.T) {
	svc, writer, _, f := newEditor(t)
	_, _, err := svc.PutConcept(t.Context(), writer, f.slug, "a", "---\ntype: Note\n---\n## One\n\nsame text\n")
	require.NoError(t, err)
	b, err := svc.bundle(t.Context(), f.slug)
	require.NoError(t, err)
	before, err := f.repo.GetConcept(t.Context(), b.ID, "a")
	require.NoError(t, err)
	v, changed, err := svc.EditConcept(t.Context(), writer, f.slug, "a", &Edit{Section: fixtureOne, Content: "same text\n"})
	require.NoError(t, err)
	assert.False(t, changed)
	assert.Equal(t, before.Version, v.Version)
	assert.Equal(t, before.Content, v.Content, "byte for byte, the line endings too")
	after, err := f.repo.GetConcept(t.Context(), b.ID, "a")
	require.NoError(t, err)
	assert.Equal(t, before.UpdatedAt, after.UpdatedAt, "the row was not touched")
	// Like a no-op put, a no-op edit records a row that says nothing changed;
	// the change feed leaves such a row out.
	row := mustAudit(t, f.repo, "concept.edit", "a")
	assert.Equal(t, false, mustKey(t, row.Detail, "changed"))
	assert.EqualValues(t, 1, mustKey(t, row.Detail, "version"))

	// The expected version is still checked for a no-op.
	_, _, err = svc.EditConcept(t.Context(), writer, f.slug, "a", &Edit{Section: fixtureOne, Content: "same text"}, ExpectVersion(7))
	require.ErrorIs(t, err, ErrVersionConflict)
	stored, expected, ok := StoredVersion(err)
	assert.True(t, ok)
	assert.Equal(t, 1, stored)
	assert.Equal(t, 7, expected)
	_, changed, err = svc.EditConcept(t.Context(), writer, f.slug, "a", &Edit{Section: fixtureOne, Content: " same text "}, ExpectVersion(1))
	require.NoError(t, err)
	assert.False(t, changed, "surrounding space is trimmed: the same text")
}

// A substitute changes one literal text inside a section and every other byte of the body stands: the heading line,
// the subsection, the other sections and the frontmatter. Without all the text must stand exactly once; a refusal
// names the section and the count, never a text, and writes nothing.
func TestEditConceptSubstitutes(t *testing.T) {
	const file = "---\ntype: Note\ntitle: Sub\n---\n# Sub\n\n## Setup\n\nInstall the CLI first.\nThen run it once.\n\n### Prerequisites\n\nA terminal.\n\n## Notes\n\nThe CLI again.\n"
	const listed = "---\ntype: Note\n---\n# List\n\n## Items\n\nax bx ax bx\nax\n\n### Under\n\nzz\n"
	with := func(s string) *string { return &s }
	edited := strings.Replace
	for _, c := range []struct {
		name     string
		stored   string
		edit     *Edit
		opts     []WriteOption
		want     string // the whole file after the edit; empty when refused
		replaced int
		version  int
		refused  error
		inErr    string
	}{
		{"once", file, &Edit{Section: fixtureSetup, Find: "the CLI", ReplaceWith: with("capsa")}, nil,
			edited(file, "Install the CLI first.", "Install capsa first.", 1), 1, 2, nil, ""},
		{"three with all", listed, &Edit{Section: "Items", Find: "ax", ReplaceWith: with("c"), All: true}, nil,
			edited(listed, "ax bx ax bx\nax", "c bx c bx\nc", 1), 3, 2, nil, ""},
		{"twice without all", listed, &Edit{Section: "Items", Find: "x b", ReplaceWith: with("x")}, nil,
			"", 0, 0, ErrInvalidSection, `the text stands 2 times in the section "Items"; name all: true to replace every one`},
		{"nowhere", file, &Edit{Section: fixtureSetup, Find: "ghost", ReplaceWith: with("x")}, nil,
			"", 0, 0, errTextNotFound, `capsa: text not found: the text stands 0 times in the section "Setup"`},
		{"the same text under another heading is not counted", file, &Edit{Section: fixtureSetup, Find: "CLI again", ReplaceWith: with("x")}, nil,
			"", 0, 0, errTextNotFound, `0 times in the section "Setup"`},
		{"case-sensitive", file, &Edit{Section: fixtureSetup, Find: "INSTALL", ReplaceWith: with("x")}, nil,
			"", 0, 0, errTextNotFound, `0 times in the section "Setup"`},
		{"the heading line is not searched", file, &Edit{Section: fixtureSetup, Find: "Setup", ReplaceWith: with("x")}, nil,
			"", 0, 0, errTextNotFound, `0 times in the section "Setup"`},
		{"across a line break", file, &Edit{Section: fixtureSetup, Find: "first.\nThen", ReplaceWith: with("FIRST.\nTHEN")}, nil,
			edited(file, "Install the CLI first.\nThen run it once.", "Install the CLI FIRST.\nTHEN run it once.", 1), 1, 2, nil, ""},
		{"an empty replacement removes", file, &Edit{Section: fixtureSetup, Find: "first.\n", ReplaceWith: with("")}, nil,
			edited(file, "Install the CLI first.\nThen run it once.", "Install the CLI Then run it once.", 1), 1, 2, nil, ""},
		{"find beside content", file, &Edit{Section: fixtureSetup, Content: "x", Find: "a", ReplaceWith: with("b")}, nil,
			"", 0, 0, ErrInvalidSection, "find replaces a text inside the section: it takes replace_with, not content, append, delete or rename"},
		{"find beside append", file, &Edit{Section: "New", Append: true, Find: "a", ReplaceWith: with("b")}, nil,
			"", 0, 0, ErrInvalidSection, "it takes replace_with, not content, append, delete or rename"},
		{"find without replace_with", file, &Edit{Section: fixtureSetup, Find: "the CLI"}, nil,
			"", 0, 0, ErrInvalidSection, "find needs replace_with"},
		{"the replacement is the text itself", file, &Edit{Section: fixtureSetup, Find: "the CLI", ReplaceWith: with("the CLI")}, nil,
			"", 0, 0, ErrInvalidSection, "the replacement is the text itself"},
		{"all without find", file, &Edit{Section: fixtureSetup, Content: "x", All: true}, nil,
			"", 0, 0, ErrInvalidSection, "all replaces every occurrence of a text: name it in find"},
		{"the expected version honoured", file, &Edit{Section: fixtureSetup, Find: "the CLI", ReplaceWith: with("capsa")}, []WriteOption{ExpectVersion(1)},
			edited(file, "Install the CLI first.", "Install capsa first.", 1), 1, 2, nil, ""},
		{"a stale expected version", file, &Edit{Section: fixtureSetup, Find: "the CLI", ReplaceWith: with("capsa")}, []WriteOption{ExpectVersion(7)},
			"", 0, 0, ErrVersionConflict, "is at version 1, not 7"},
	} {
		t.Run(c.name, func(t *testing.T) {
			svc, writer, repo, f := newEditor(t)
			path := "sub/" + strings.ReplaceAll(c.name, " ", "-")
			_, _, err := svc.PutConcept(t.Context(), writer, f.slug, path, c.stored)
			require.NoError(t, err)
			b, err := svc.bundle(t.Context(), f.slug)
			require.NoError(t, err)
			rows := len(auditEntries(t, repo))
			v, changed, err := svc.EditConcept(t.Context(), writer, f.slug, path, c.edit, c.opts...)
			if c.refused != nil {
				require.ErrorIs(t, err, c.refused)
				assert.ErrorContains(t, err, c.inErr)
				assert.Nil(t, v)
				after, err := repo.GetConcept(t.Context(), b.ID, path)
				require.NoError(t, err)
				assert.Equal(t, c.stored, after.Content, "a refusal writes nothing")
				assert.Len(t, auditEntries(t, repo), rows, "and leaves no audit row")
				return
			}
			require.NoError(t, err)
			assert.True(t, changed, "a substitute always changes the text")
			assert.Equal(t, c.want, v.Content, "the whole file, byte for byte")
			assert.Equal(t, c.version, v.Version)
			assert.Equal(t, c.replaced, c.edit.Replaced)
			row := mustAudit(t, repo, "concept.edit", path)
			assert.Equal(t, "substitute", mustKey(t, row.Detail, "op"))
			assert.EqualValues(t, c.replaced, mustKey(t, row.Detail, "replaced"))
			assert.EqualValues(t, 2, mustKey(t, row.Detail, "heading"), "Setup and Items are the second heading of their body")
			assert.Equal(t, true, mustKey(t, row.Detail, "changed"))
			assert.EqualValues(t, c.version, mustKey(t, row.Detail, "version"))
			assert.NotContains(t, string(row.Detail), "CLI", "the row carries a count, never a text")
		})
	}
}

// In a body written with CRLF a line break of find or replace_with takes the body's own: the file stays whole CRLF.
func TestEditConceptSubstituteCRLF(t *testing.T) {
	svc, writer, _, f := newEditor(t)
	const file = "---\ntype: Note\n---\n# T\n\n## Setup\n\nInstall first.\nThen run.\n"
	_, _, err := svc.PutConcept(t.Context(), writer, f.slug, "win", crlf(file))
	require.NoError(t, err)
	replacement := "FIRST.\nTHEN"
	e := &Edit{Section: fixtureSetup, Find: "first.\nThen", ReplaceWith: &replacement}
	v, changed, err := svc.EditConcept(t.Context(), writer, f.slug, "win", e)
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, 1, e.Replaced, "the count reaches the caller through the edit")
	assert.Equal(t, crlf(strings.Replace(file, "Install first.\nThen run.", "Install FIRST.\nTHEN run.", 1)), v.Content)
	assert.True(t, onlyCRLF(v.Content))
}

// A Task's body is its holder's: a substitute is refused as every section edit is, before anything is read of it.
func TestEditConceptSubstituteRefusesATask(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	with := "x"
	_, err := svc.TaskCreate(t.Context(), writer, f.slug, TaskInput{Title: "guarded"})
	require.NoError(t, err)
	rows := len(auditEntries(t, repo))
	e := &Edit{Section: "Work", Find: "a", ReplaceWith: &with}
	v, _, err := svc.EditConcept(t.Context(), writer, f.slug, "tasks/guarded", e)
	require.ErrorIs(t, err, ErrTaskBody)
	assert.Nil(t, v)
	assert.Zero(t, e.Replaced)
	assert.Len(t, auditEntries(t, repo), rows, "no audit row")
}

// One key of the frontmatter is set or cleared as a line edit: the key's line where it stands, a new key as the
// block's last line, a block value's lines with its key; every other line of the frontmatter and the whole body
// byte for byte. A refusal names the key or the reason — never a value — and writes nothing.
func TestEditConceptFrontmatter(t *testing.T) {
	const file = "---\ntype: Note\ntitle: Sub\nstale_after: 2026-03-01\ntags:\n  - a\n  - b\nsources:\n  - resource: https://example.test/x\n    note: first\nx-owner: team\n---\n# Sub\n\n## Setup\n\nInstall the CLI first.\n"
	const takes = "set or clear changes one key of the frontmatter: it takes no section"
	one := func(key, value string) map[string]string { return map[string]string{key: value} }
	with := func(s string) *string { return &s }
	type tc struct {
		name    string
		edit    *Edit
		opts    []WriteOption
		want    string // the whole file after the edit; empty when refused
		changed bool
		version int
		key     string // the key the audit row names
		refused error
		inErr   string
	}
	edited := strings.Replace
	cases := []tc{
		{"an existing key in place", &Edit{Set: one("stale_after", "2027-01-01")}, nil,
			edited(file, "stale_after: 2026-03-01\n", "stale_after: 2027-01-01\n", 1), true, 2, "stale_after", nil, ""},
		{"a quoted value as the caller wrote it", &Edit{Set: one("title", `"Sub: revised"`)}, nil,
			edited(file, "title: Sub\n", "title: \"Sub: revised\"\n", 1), true, 2, "title", nil, ""},
		{"a flow list takes the block's lines", &Edit{Set: one("tags", "[a, b]")}, nil,
			edited(file, "tags:\n  - a\n  - b\n", "tags: [a, b]\n", 1), true, 2, "tags", nil, ""},
		{"a new key as the last line", &Edit{Set: one("x-reviewer", "zz-quiet-value")}, nil,
			edited(file, "x-owner: team\n---", "x-owner: team\nx-reviewer: zz-quiet-value\n---", 1), true, 2, "x-reviewer", nil, ""},
		{"a scalar cleared", &Edit{Clear: "stale_after"}, nil,
			edited(file, "stale_after: 2026-03-01\n", "", 1), true, 2, "stale_after", nil, ""},
		{"a block value cleared with its lines", &Edit{Clear: "sources"}, nil,
			edited(file, "sources:\n  - resource: https://example.test/x\n    note: first\n", "", 1), true, 2, "sources", nil, ""},
		{"a retried set changes nothing", &Edit{Set: one("stale_after", "2026-03-01")}, nil,
			file, false, 1, "stale_after", nil, ""},
		{"the expected version honoured", &Edit{Set: one("x-owner", "crew")}, []WriteOption{ExpectVersion(1)},
			edited(file, "x-owner: team", "x-owner: crew", 1), true, 2, "x-owner", nil, ""},
		{"a stale expected version", &Edit{Set: one("x-owner", "crew")}, []WriteOption{ExpectVersion(7)},
			"", false, 0, "", ErrVersionConflict, "is at version 1, not 7"},
		{"a clear of a key the frontmatter lacks", &Edit{Clear: "ghost"}, nil,
			"", false, 0, "", ErrInvalidSection, `the frontmatter has no key "ghost" to clear`},
		{"the model's verified, cleared", &Edit{Clear: "verified"}, nil,
			"", false, 0, "", ErrInvalidSection, "verified is the administrator's: a person confirms a document"},
		{"a value that breaks the YAML", &Edit{Set: one("x-broken", "[unterminated")}, nil,
			"", false, 0, "", errMalformedFrontmatter, `capsa: frontmatter does not parse after setting "x-broken"`},
		{"a value of two lines", &Edit{Set: one("title", "a\nb")}, nil,
			"", false, 0, "", ErrInvalidSection, "the value of title is one line"},
		{"an empty key", &Edit{Set: one("", "x")}, nil,
			"", false, 0, "", ErrInvalidSection, plainKeyRule},
		{"a key of two lines", &Edit{Set: one("a\nb", "x")}, nil,
			"", false, 0, "", ErrInvalidSection, plainKeyRule},
		// A key is a plain name: the model's key under another spelling, a space, a colon, a long key.
		{"a quoted model key", &Edit{Set: one("\"status\"", "deprecated")}, nil,
			"", false, 0, "", ErrInvalidSection, plainKeyRule + ` — "\"status\"" is not one`},
		{"a space before the colon", &Edit{Set: one("status ", "deprecated")}, nil,
			"", false, 0, "", ErrInvalidSection, plainKeyRule + ` — "status " is not one`},
		{"two names and a colon", &Edit{Set: one("x:y", "1")}, nil,
			"", false, 0, "", ErrInvalidSection, plainKeyRule + ` — "x:y" is not one`},
		{"a hyphen first", &Edit{Set: one("-x", "1")}, nil,
			"", false, 0, "", ErrInvalidSection, plainKeyRule},
		{"a key outside ASCII", &Edit{Set: one("ключ", "1")}, nil,
			"", false, 0, "", ErrInvalidSection, plainKeyRule},
		{"a key of 257 characters", &Edit{Set: one(strings.Repeat("k", 257), "1")}, nil,
			"", false, 0, "", ErrInvalidSection, plainKeyRule},
		{"a clear whose key is not a plain name", &Edit{Clear: "tags "}, nil,
			"", false, 0, "", ErrInvalidSection, plainKeyRule + ` — "tags " is not one`},
		// Every line break YAML reads is refused in a value: a status behind one never reaches the file.
		{"a value with NEL", &Edit{Set: one("x-note", "one\u0085status: deprecated")}, nil,
			"", false, 0, "", ErrInvalidSection, "the value of x-note is one line"},
		{"a value with LS", &Edit{Set: one("x-note", "one\u2028status: deprecated")}, nil,
			"", false, 0, "", ErrInvalidSection, "the value of x-note is one line"},
		{"a value with PS", &Edit{Set: one("x-note", "one\u2029status: deprecated")}, nil,
			"", false, 0, "", ErrInvalidSection, "the value of x-note is one line"},
		{"a value with CR", &Edit{Set: one("x-note", "one\rstatus: deprecated")}, nil,
			"", false, 0, "", ErrInvalidSection, "the value of x-note is one line"},
		{"a key of 256 characters", &Edit{Set: one(strings.Repeat("k", 256), "v")}, nil,
			edited(file, "x-owner: team\n---", "x-owner: team\n"+strings.Repeat("k", 256)+": v\n---", 1), true, 2, strings.Repeat("k", 256), nil, ""},
		{"set beside section", &Edit{Section: fixtureSetup, Set: one("title", "x")}, nil,
			"", false, 0, "", ErrInvalidSection, takes},
		{"clear beside append", &Edit{Section: "New", Append: true, Clear: "tags"}, nil,
			"", false, 0, "", ErrInvalidSection, takes},
		{"clear beside find", &Edit{Section: fixtureSetup, Find: "a", ReplaceWith: with("b"), Clear: "tags"}, nil,
			"", false, 0, "", ErrInvalidSection, takes},
		{"set and clear together", &Edit{Set: one("title", "x"), Clear: "tags"}, nil,
			"", false, 0, "", ErrInvalidSection, "set and clear take one key each, not both"},
		{"set with no key", &Edit{Set: map[string]string{}}, nil,
			"", false, 0, "", ErrInvalidSection, "set takes exactly one key of the frontmatter"},
		{"set with two keys", &Edit{Set: map[string]string{"title": "x", "tags": "y"}}, nil,
			"", false, 0, "", ErrInvalidSection, "set takes exactly one key of the frontmatter"},
	}
	// Every key of the model's is refused by name, with its reason.
	models := make([]tc, 0, 15)
	for _, m := range []struct{ key, why string }{
		{"type", "type is the model's: memory_store writes a concept's type"},
		{"status", "status is the model's: memory_deprecate retires a concept, and the task tools write a task's status"},
		{"trust_tier", "trust_tier is the model's: memory_store writes a concept's trust tier"},
		{"superseded_by", "superseded_by is the model's: memory_deprecate retires a concept"},
		{"verified", "verified is the administrator's: a person confirms a document"},
		{"generated", "generated is the record of a document's making: memory_store stores it as the author wrote it, and capsa renews it under a badge"},
		{"x-capsa-depends-on", "x-capsa-depends-on is a task's field: the task tools write a task's fields"},
		{"x-capsa-rank", "x-capsa-rank is a task's field: the task tools write a task's fields"},
		{"x-capsa-receipt", "x-capsa-receipt is a task's field: the task tools write a task's fields"},
		{"x-capsa-receipt-reason", "x-capsa-receipt-reason is a task's field: the task tools write a task's fields"},
		{"x-capsa-assign", "x-capsa-assign is a task's field: the task tools write a task's fields"},
		{"lease_token", "lease_token is a task's lease: the task tools write a task's fields"},
		{"lease_holder", "lease_holder is a task's lease: the task tools write a task's fields"},
		{"lease_claimed_at", "lease_claimed_at is a task's lease: the task tools write a task's fields"},
		{"lease_until", "lease_until is a task's lease: the task tools write a task's fields"},
		{"lease_session", "lease_session is a task's lease: the task tools write a task's fields"},
		{"lease_harness", "lease_harness is a task's lease: the task tools write a task's fields"},
		{"lease_machine", "lease_machine is a task's lease: the task tools write a task's fields"},
	} {
		models = append(models, tc{"the model's " + m.key, &Edit{Set: one(m.key, "x")}, nil, "", false, 0, "", ErrInvalidSection, m.why})
	}
	for i, c := range slices.Concat(cases, models) {
		t.Run(c.name, func(t *testing.T) {
			svc, writer, repo, f := newEditor(t)
			path := "fm/" + strconv.Itoa(i)
			_, _, err := svc.PutConcept(t.Context(), writer, f.slug, path, file)
			require.NoError(t, err)
			b, err := svc.bundle(t.Context(), f.slug)
			require.NoError(t, err)
			rows := len(auditEntries(t, repo))
			v, changed, err := svc.EditConcept(t.Context(), writer, f.slug, path, c.edit, c.opts...)
			if c.refused != nil {
				require.ErrorIs(t, err, c.refused)
				assert.ErrorContains(t, err, c.inErr)
				assert.NotContains(t, err.Error(), "[unterminated", "a refusal never carries the value")
				assert.Less(t, len(err.Error()), 512, "a refusal is short: inside the byte budget of every answer")
				assert.NotContains(t, err.Error(), "kkkk", "a key past the bound is not named")
				assert.Nil(t, v)
				after, err := repo.GetConcept(t.Context(), b.ID, path)
				require.NoError(t, err)
				assert.Equal(t, file, after.Content, "a refusal writes nothing")
				assert.NotContains(t, after.Content, "status: deprecated", "a status behind a line break never reaches the file")
				assert.Len(t, auditEntries(t, repo), rows, "and leaves no audit row")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, c.changed, changed)
			assert.Equal(t, c.want, v.Content, "the whole file, byte for byte")
			assert.Equal(t, c.version, v.Version)
			assert.Equal(t, c.key, c.edit.Key, "the key reaches the caller through the edit")
			row := mustAudit(t, repo, "concept.edit", path)
			assert.Equal(t, "frontmatter", mustKey(t, row.Detail, "op"))
			assert.Equal(t, c.key, mustKey(t, row.Detail, "key"))
			assert.Equal(t, c.changed, mustKey(t, row.Detail, "changed"))
			assert.EqualValues(t, c.version, mustKey(t, row.Detail, "version"))
			assert.NotContains(t, string(row.Detail), "zz-quiet-value", "the row carries the key, never the value")
			assert.NotContains(t, string(row.Detail), "2027-01-01", "the row carries the key, never the value")
		})
	}
}

// In a file written with CRLF a key set in place and a key added keep the file's own line endings, and the
// body comes back as it was.
func TestEditConceptFrontmatterCRLF(t *testing.T) {
	svc, writer, _, f := newEditor(t)
	const file = "---\ntype: Note\ntitle: T\n---\n# T\n\nText.\n"
	_, _, err := svc.PutConcept(t.Context(), writer, f.slug, "win", crlf(file))
	require.NoError(t, err)
	e := &Edit{Set: map[string]string{"title": "U"}}
	v, changed, err := svc.EditConcept(t.Context(), writer, f.slug, "win", e)
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, "title", e.Key)
	assert.Equal(t, crlf(strings.Replace(file, "title: T\n", "title: U\n", 1)), v.Content, "a line set in place keeps its own break")
	v, _, err = svc.EditConcept(t.Context(), writer, f.slug, "win", &Edit{Set: map[string]string{"x-new": "1"}})
	require.NoError(t, err)
	assert.Equal(t, crlf(strings.Replace(file, "title: T\n", "title: U\nx-new: 1\n", 1)), v.Content, "a line added takes the file's")
	assert.True(t, onlyCRLF(v.Content))
}

// A key's line is the whole key, and an indentless sequence is the key's value. `x:y` beside `x` is another key's
// line — a clear of x takes x's line alone and a set of x leaves x:y standing —; a frontmatter whose `tags:`
// carries its items at the key's own indentation, after a blank line too, is editable: a set replaces the line and
// takes the items with it, a clear takes both, and a sibling key at the same indentation ends the span.
func TestEditConceptFrontmatterWholeKeyAndIndentless(t *testing.T) {
	const file = "---\ntype: Note\nx: 1\nx:y: keep\ntags:\n- a\n- b\n\n- c\nowner: team\n---\n# T\n\nText.\n"
	one := func(key, value string) map[string]string { return map[string]string{key: value} }
	cases := []struct {
		name string
		edit *Edit
		want string
		key  string
	}{
		{"a set of x leaves x:y standing", &Edit{Set: one("x", "2")},
			strings.Replace(file, "x: 1\n", "x: 2\n", 1), "x"},
		{"a clear of x takes x's line alone", &Edit{Clear: "x"},
			strings.Replace(file, "x: 1\n", "", 1), "x"},
		{"a set of tags takes the items with the line", &Edit{Set: one("tags", "[a, b, c]")},
			strings.Replace(file, "tags:\n- a\n- b\n\n- c\n", "tags: [a, b, c]\n", 1), "tags"},
		{"a clear of tags takes the line and the items", &Edit{Clear: "tags"},
			strings.Replace(file, "tags:\n- a\n- b\n\n- c\n", "", 1), "tags"},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			svc, writer, repo, f := newEditor(t)
			path := "span/" + strconv.Itoa(i)
			_, _, err := svc.PutConcept(t.Context(), writer, f.slug, path, file)
			require.NoError(t, err)
			b, err := svc.bundle(t.Context(), f.slug)
			require.NoError(t, err)
			rows := len(auditEntries(t, repo))
			v, changed, err := svc.EditConcept(t.Context(), writer, f.slug, path, c.edit)
			require.NoError(t, err)
			assert.True(t, changed)
			assert.Equal(t, c.want, v.Content, "the whole file, byte for byte")
			assert.Equal(t, c.key, c.edit.Key)
			after, err := repo.GetConcept(t.Context(), b.ID, path)
			require.NoError(t, err)
			assert.Equal(t, "Note", after.Type)
			assert.Len(t, auditEntries(t, repo), rows+1, "one audit row")
			assert.Equal(t, c.key, mustKey(t, mustAudit(t, repo, "concept.edit", path).Detail, "key"))
		})
	}
}

// A key's line is the line the YAML parser gives its key node, never a line that looks like a key. The frontmatter
// of the review — `title: secret` inside the scalar of another key — is set and cleared on its keys alone: a
// set of `title` adds it as the block's last line and a clear is refused, and the scalar stands byte for byte.
// A block scalar's lines, the comments between a sequence's items, an anchor on the key's line and a block
// mapping's blank lines are the key's; a comment before the next key stays with it; a quoted twin is left alone.
func TestEditConceptFrontmatterKeysOfTheParser(t *testing.T) {
	const body = "---\n# T\n\nText.\n"
	bot := "type: Note\nx-quoted: \"hello\ntitle: secret\nend\"\nowner: team\n"
	one := func(key, value string) map[string]string { return map[string]string{key: value} }
	type tc struct {
		name  string
		front string // the lines between the delimiters
		edit  *Edit
		want  string // the whole file after the edit; empty when refused
		key   string
		refus string
		crlf  bool // the whole file written with CRLF
	}
	cases := []tc{
		{"a key that is a line inside a quoted scalar: a set adds it", bot, &Edit{Set: one("title", "changed")},
			"---\n" + bot + "title: changed\n" + body, "title", "", false},
		{"a key that is a line inside a quoted scalar: a clear is refused", bot, &Edit{Clear: "title"},
			"", "", `the frontmatter has no key "title" to clear`, false},
		{"the quoted scalar's key is set with all its lines", bot, &Edit{Set: one("x-quoted", "plain")},
			"---\ntype: Note\nx-quoted: plain\nowner: team\n" + body, "x-quoted", "", false},
		{"the quoted scalar's key is cleared with all its lines", bot, &Edit{Clear: "x-quoted"},
			"---\ntype: Note\nowner: team\n" + body, "x-quoted", "", false},
		{"a line inside a block scalar is no key", "type: Note\ntext: |\n  title: secret\n  owner: no\nowner: team\n", &Edit{Clear: "title"},
			"", "", `the frontmatter has no key "title" to clear`, false},
		{"a block scalar's key is set", "type: Note\ntext: |\n  title: secret\n  owner: no\nowner: team\n", &Edit{Set: one("text", "flat")},
			"---\ntype: Note\ntext: flat\nowner: team\n" + body, "text", "", false},
		{"a block scalar's key is cleared", "type: Note\ntext: |\n  title: secret\n  owner: no\nowner: team\n", &Edit{Clear: "text"},
			"---\ntype: Note\nowner: team\n" + body, "text", "", false},
		{"a line inside a block scalar is no key's twin", "type: Note\ntext: |\n  title: secret\nowner: team\n", &Edit{Set: one("owner", "crew")},
			"---\ntype: Note\ntext: |\n  title: secret\nowner: crew\n" + body, "owner", "", false},
		{"a comment between a sequence's items is the key's", "type: Note\ntags:\n- a\n# between\n- b\n# about owner\nowner: team\n",
			&Edit{Set: one("tags", "[a, b]")}, "---\ntype: Note\ntags: [a, b]\n# about owner\nowner: team\n" + body, "tags", "", false},
		{"a comment before the next key stays with it", "type: Note\ntags:\n- a\n# between\n- b\n# about owner\nowner: team\n",
			&Edit{Clear: "tags"}, "---\ntype: Note\n# about owner\nowner: team\n" + body, "tags", "", false},
		{"an anchor on the key's line, then the items: a set", "type: Note\ntags: &anchor\n- a\n- b\nowner: team\n",
			&Edit{Set: one("tags", "[a]")}, "---\ntype: Note\ntags: [a]\nowner: team\n" + body, "tags", "", false},
		{"an anchor on the key's line, then the items: a clear", "type: Note\ntags: &anchor\n- a\n- b\nowner: team\n",
			&Edit{Clear: "tags"}, "---\ntype: Note\nowner: team\n" + body, "tags", "", false},
		{"a block mapping with blank lines inside: a set", "type: Note\nmeta:\n  a: 1\n\n  b: 2\n\nowner: team\n",
			&Edit{Set: one("meta", "none")}, "---\ntype: Note\nmeta: none\n\nowner: team\n" + body, "meta", "", false},
		{"a block mapping with blank lines inside: a clear", "type: Note\nmeta:\n  a: 1\n\n  b: 2\n\nowner: team\n",
			&Edit{Clear: "meta"}, "---\ntype: Note\n\nowner: team\n" + body, "meta", "", false},
		{name: "the same in CRLF: a set adds the key", front: bot, edit: &Edit{Set: one("title", "changed")},
			want: "---\n" + bot + "title: changed\n" + body, key: "title", crlf: true},
		{name: "the same in CRLF: the scalar's key is set", front: bot, edit: &Edit{Set: one("x-quoted", "plain")},
			want: "---\ntype: Note\nx-quoted: plain\nowner: team\n" + body, key: "x-quoted", crlf: true},
		{"a quoted twin is left alone: the duplicate is refused", "type: Note\n\"title\": Sub\nx: 1\n", &Edit{Set: one("title", "changed")},
			"", "", `capsa: frontmatter does not parse after setting "title"`, false},
		{"a quoted twin is no line of the key: a clear is refused", "type: Note\n\"title\": Sub\nx: 1\n", &Edit{Clear: "title"},
			"", "", `the frontmatter has no key "title" to clear`, false},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			svc, writer, repo, f := newEditor(t)
			path := "parser/" + strconv.Itoa(i)
			file, want := "---\n"+c.front+body, c.want
			if c.crlf {
				file, want = crlf(file), crlf(want)
			}
			_, _, err := svc.PutConcept(t.Context(), writer, f.slug, path, file)
			require.NoError(t, err)
			b, err := svc.bundle(t.Context(), f.slug)
			require.NoError(t, err)
			rows := len(auditEntries(t, repo))
			v, changed, err := svc.EditConcept(t.Context(), writer, f.slug, path, c.edit)
			if c.refus != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), c.refus)
				assert.Less(t, len(err.Error()), 512, "a refusal is short: inside the byte budget of every answer")
				assert.Nil(t, v)
				after, err := repo.GetConcept(t.Context(), b.ID, path)
				require.NoError(t, err)
				assert.Equal(t, file, after.Content, "a refusal writes nothing")
				assert.Len(t, auditEntries(t, repo), rows, "and leaves no audit row")
				return
			}
			require.NoError(t, err)
			assert.True(t, changed)
			assert.Equal(t, want, v.Content, "the whole file, byte for byte")
			if c.crlf {
				assert.True(t, onlyCRLF(v.Content), "a file written with CRLF keeps its line endings")
			}
			assert.Equal(t, c.key, c.edit.Key)
			assert.Equal(t, c.key, mustKey(t, mustAudit(t, repo, "concept.edit", path).Detail, "key"))
			assert.Len(t, auditEntries(t, repo), rows+1, "one audit row")
		})
	}
}

// The guard: after the splice every other root value is what it was, and the edited key reads as the caller
// wrote it — or the edit is refused, nothing written and no audit row. The lines a set or a clear must leave
// stand are made true rather than left to the final parse: a blank line a `|+` neighbour swallows, an anchor a
// value redefines, a `...` that ends the document, the next pair's `?`, a comment under a plain scalar; a
// NaN is equal to itself, and a quoted scalar of more lines is one value — its last line though it reads like
// a comment, and a `...` inside it.
func TestEditConceptFrontmatterGuard(t *testing.T) {
	const body = "---\n# T\n\nText.\n"
	one := func(key, value string) map[string]string { return map[string]string{key: value} }
	type tc struct {
		name  string
		front string
		edit  *Edit
		want  string // the whole file after the edit; empty when refused
		refus string
	}
	const keep = "type: Note\ndescription: |+\n  Keep\nx: old\n\nowner: team\n"
	const anchor = "type: Note\nowner: &g team\nx: old\ntitle: *g\n"
	const anchorNan = "type: Note\nowner: &g .nan\nx: old\ntitle: *g\n"
	const quotedComment = "type: Note\nx: \"hello\n  #end\"\n"
	const quotedDots = "  type: Note\n  x: \"hello\n  ...\n  end\"\n"
	const quotedKeep = "type: Note\nx: \"hello\nworld\"\n  # keep\nowner: team\n"
	const botNanKeys = "type: Note\nowner: &g {.nan: A, .NaN: A}\nx: old\ntitle: *g\n"
	cases := []tc{
		{"a blank line a |+ neighbour swallows: the clear is refused", keep, &Edit{Clear: "x"},
			"", `clearing "x" would change another key of the frontmatter`},
		{"a blank line a |+ neighbour swallows: the set stands", keep, &Edit{Set: one("x", "new")},
			"---\ntype: Note\ndescription: |+\n  Keep\nx: new\n\nowner: team\n" + body, ""},
		{"an anchor a value redefines: refused", anchor, &Edit{Set: one("x", "&g revised")},
			"", `setting "x" would change another key of the frontmatter`},
		{"an anchor nobody redefines: the set stands, the alias reads as before", anchor, &Edit{Set: one("x", "plain")},
			"---\ntype: Note\nowner: &g team\nx: plain\ntitle: *g\n" + body, ""},
		{"a key is added above the document's end", "type: Note\n...\n", &Edit{Set: one("x", "new")},
			"---\ntype: Note\nx: new\n...\n" + body, ""},
		{"the last key's clear leaves the document's end", "type: Note\nx: old\n...\n", &Edit{Clear: "x"},
			"---\ntype: Note\n...\n" + body, ""},
		{"the next pair's ? stays: a set", "type: Note\nx: old\n?\n  owner\n: team\n", &Edit{Set: one("x", "new")},
			"---\ntype: Note\nx: new\n?\n  owner\n: team\n" + body, ""},
		{"the next pair's ? stays: a clear", "type: Note\nx: old\n?\n  owner\n: team\n", &Edit{Clear: "x"},
			"---\ntype: Note\n?\n  owner\n: team\n" + body, ""},
		{"a comment under a plain scalar stays: a set", "type: Note\na: one\n  # keep me\nb: two\n", &Edit{Set: one("a", "new")},
			"---\ntype: Note\na: new\n  # keep me\nb: two\n" + body, ""},
		{"a comment under a plain scalar stays: a clear", "type: Note\na: one\n  # keep me\nb: two\n", &Edit{Clear: "a"},
			"---\ntype: Note\n  # keep me\nb: two\n" + body, ""},
		{"a value that is an alias does not read alone", "type: Note\nowner: &g team\nx: old\n", &Edit{Set: one("x", "*g")},
			"", `setting "x" would not read as written`},
		{"the document's end with a deeper comment after it: a set", "type: Note\nx: |\n  old\n...\n  # keep\n", &Edit{Set: one("x", "new")},
			"---\ntype: Note\nx: new\n...\n  # keep\n" + body, ""},
		{"the document's end with a deeper comment after it: a clear", "type: Note\nx: |\n  old\n...\n  # keep\n", &Edit{Clear: "x"},
			"---\ntype: Note\n...\n  # keep\n" + body, ""},
		// A NaN is equal to itself: it is set, and it blocks no edit beside it — alone, under a collection, through an alias.
		{"a NaN is set", "type: Note\nx: old\n", &Edit{Set: one("x", ".nan")},
			"---\ntype: Note\nx: .nan\n" + body, ""},
		{"an unchanged NaN in another key blocks nothing: a key is added", "type: Note\nx: .nan\n", &Edit{Set: one("y", "new")},
			"---\ntype: Note\nx: .nan\ny: new\n" + body, ""},
		{"a NaN under a collection in another key blocks nothing", "type: Note\nx:\n  a: [.nan]\n", &Edit{Set: one("y", "new")},
			"---\ntype: Note\nx:\n  a: [.nan]\ny: new\n" + body, ""},
		{"a NaN an alias reads is the same NaN: the set beside it stands", anchorNan, &Edit{Set: one("x", "plain")},
			"---\ntype: Note\nowner: &g .nan\nx: plain\ntitle: *g\n" + body, ""},
		{"an anchor a NaN is aliased by is not redefined", anchorNan, &Edit{Set: one("x", "&g 1")},
			"", `setting "x" would change another key of the frontmatter`},
		// A quoted scalar of more lines is one value: its last line is taken though it reads like a comment,
		// and a `...` inside it is content, never the document's end — a block at the first column is no file
		// of capsa's: the parser reads the marker there and refuses the block.
		{"a quoted scalar's last line reads like a comment: a set takes it whole", quotedComment, &Edit{Set: one("x", "new")},
			"---\ntype: Note\nx: new\n" + body, ""},
		{"a quoted scalar's last line reads like a comment: a clear takes it whole", quotedComment, &Edit{Clear: "x"},
			"---\ntype: Note\n" + body, ""},
		{"a quoted scalar's last line reads like a comment, the next pair after it: a clear", "type: Note\nx: \"hello\n  #end\"\ny: 2\n", &Edit{Clear: "x"},
			"---\ntype: Note\ny: 2\n" + body, ""},
		{"a ... inside a quoted scalar is content: a set takes it whole", quotedDots, &Edit{Set: one("x", "new")},
			"---\n  type: Note\n  x: new\n" + body, ""},
		{"a ... inside a quoted scalar is content: a clear takes it whole", quotedDots, &Edit{Clear: "x"},
			"---\n  type: Note\n" + body, ""},
		{"a ... inside a single-quoted scalar is content: a clear", "  type: Note\n  x: 'hello\n  ...\n  end'\n", &Edit{Clear: "x"},
			"---\n  type: Note\n" + body, ""},
		{"a key is added after a quoted scalar that holds ...", quotedDots, &Edit{Set: one("y", "new")},
			"---\n  type: Note\n  x: \"hello\n  ...\n  end\"\n  y: new\n" + body, ""},
		{"a real ... after a quoted scalar of two lines: a set leaves it", "type: Note\nx: \"hello\nworld\"\n...\n", &Edit{Set: one("x", "new")},
			"---\ntype: Note\nx: new\n...\n" + body, ""},
		{"a real ... after a quoted scalar of two lines: a clear leaves it", "type: Note\nx: \"hello\nworld\"\n...\n", &Edit{Clear: "x"},
			"---\ntype: Note\n...\n" + body, ""},
		{"a real ... after a quoted scalar whose last line reads like a comment", quotedComment + "...\n# keep\n", &Edit{Set: one("x", "new")},
			"---\ntype: Note\nx: new\n...\n# keep\n" + body, ""},
		// The second review: a value's last line is found through the parser — a comment after a closed quoted
		// scalar stays, as the base kept it; a closing quote that reads like a comment, at the block's own
		// indentation, is the value's.
		{"a comment after a closed quoted scalar: a set leaves it", quotedKeep, &Edit{Set: one("x", "new")},
			"---\ntype: Note\nx: new\n  # keep\nowner: team\n" + body, ""},
		{"a comment after a closed quoted scalar: a clear leaves it", quotedKeep, &Edit{Clear: "x"},
			"---\ntype: Note\n  # keep\nowner: team\n" + body, ""},
		{"a closing quote at the block's own indentation, reading like a comment: a set takes it whole", "type: Note\nx: \"hello\n#end\"\ny: 2\n", &Edit{Set: one("x", "new")},
			"---\ntype: Note\nx: new\ny: 2\n" + body, ""},
		{"a closing quote at the block's own indentation, reading like a comment: a clear takes it whole", "type: Note\nx: \"hello\n#end\"\ny: 2\n", &Edit{Clear: "x"},
			"---\ntype: Note\ny: 2\n" + body, ""},
		{"a comment-like line inside the quotes, a comment after them: a clear", "type: Note\nx: \"hello\n  # in\"\n  # keep\ny: 2\n", &Edit{Clear: "x"},
			"---\ntype: Note\n  # keep\ny: 2\n" + body, ""},
		{"a block scalar's deeper comment is content, one after it at the block's indentation stays: a clear", "type: Note\nx: |\n  old\n  # in\n# after\ny: 2\n", &Edit{Clear: "x"},
			"---\ntype: Note\n# after\ny: 2\n" + body, ""},
		{"an indentless sequence: a comment after its last item stays under a clear", "type: Note\nx:\n- a\n- b\n  # keep\n\nowner: team\n", &Edit{Clear: "x"},
			"---\ntype: Note\n  # keep\n\nowner: team\n" + body, ""},
		{"an indentless sequence: a comment after its last item stays under a set", "type: Note\nx:\n- a\n- b\n  # keep\n\nowner: team\n", &Edit{Set: one("x", "new")},
			"---\ntype: Note\nx: new\n  # keep\n\nowner: team\n" + body, ""},
		// A NaN key is never marked: two of them read as two keys, and a mapping that has one cannot be compared —
		// the edit beside it is refused, as a change of another key is, and nothing is written.
		{"a NaN key is not marked: a set that would fold another key's mapping is refused", botNanKeys, &Edit{Set: one("x", "&g {.nan: A}")},
			"", `setting "x" would change another key of the frontmatter`},
		{"a mapping with a NaN key cannot be compared: a plain set beside it is refused", botNanKeys, &Edit{Set: one("x", "plain")},
			"", `setting "x" would change another key of the frontmatter`},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			svc, writer, repo, f := newEditor(t)
			path := "guard/" + strconv.Itoa(i)
			file, want := "---\n"+c.front+body, c.want
			_, _, err := svc.PutConcept(t.Context(), writer, f.slug, path, file)
			require.NoError(t, err)
			b, err := svc.bundle(t.Context(), f.slug)
			require.NoError(t, err)
			rows := len(auditEntries(t, repo))
			v, changed, err := svc.EditConcept(t.Context(), writer, f.slug, path, c.edit)
			if c.refus != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), c.refus)
				assert.Less(t, len(err.Error()), 512, "a refusal is short: inside the byte budget of every answer")
				assert.Nil(t, v)
				after, err := repo.GetConcept(t.Context(), b.ID, path)
				require.NoError(t, err)
				assert.Equal(t, file, after.Content, "a refusal writes nothing")
				assert.Len(t, auditEntries(t, repo), rows, "and leaves no audit row")
				return
			}
			require.NoError(t, err)
			assert.True(t, changed)
			assert.Equal(t, want, v.Content, "the whole file, byte for byte")
			front, _, ok := okf.SplitFrontmatter(v.Content)
			require.True(t, ok)
			read, err := fmValues(front.Text())
			require.NoError(t, err)
			if len(c.edit.Set) == 1 {
				for k, val := range c.edit.Set {
					alone, err := fmValues(k + ": " + val + "\n")
					require.NoError(t, err)
					assert.True(t, equalValues(read[k], alone[k]), "the key reads as the value reads alone")
				}
			}
			assert.Len(t, auditEntries(t, repo), rows+1, "one audit row")
		})
	}
}

// The second review's corners in a file written with CRLF: a comment after a closed quoted scalar of more
// lines stays, and a closing quote at the block's own indentation — reading like a comment — is the value's;
// every break of the file stays the file's own.
func TestEditConceptFrontmatterGuardCRLF(t *testing.T) {
	const body = "---\n# T\n\nText.\n"
	const keep = "---\ntype: Note\nx: \"hello\nworld\"\n  # keep\nowner: team\n" + body
	const end = "---\ntype: Note\nx: \"hello\n#end\"\ny: 2\n" + body
	one := func(key, value string) map[string]string { return map[string]string{key: value} }
	for i, c := range []struct {
		edit       *Edit
		file, want string
	}{
		{&Edit{Set: one("x", "new")}, keep, "---\ntype: Note\nx: new\n  # keep\nowner: team\n" + body},
		{&Edit{Clear: "x"}, keep, "---\ntype: Note\n  # keep\nowner: team\n" + body},
		{&Edit{Clear: "x"}, end, "---\ntype: Note\ny: 2\n" + body},
	} {
		svc, writer, _, f := newEditor(t)
		path := "guard-crlf/" + strconv.Itoa(i)
		_, _, err := svc.PutConcept(t.Context(), writer, f.slug, path, crlf(c.file))
		require.NoError(t, err)
		v, changed, err := svc.EditConcept(t.Context(), writer, f.slug, path, c.edit)
		require.NoError(t, err)
		assert.True(t, changed)
		assert.Equal(t, crlf(c.want), v.Content, "the whole file, byte for byte")
		assert.True(t, onlyCRLF(v.Content))
	}
}

// Two decoded values read the same as reflect.DeepEqual reads them, but a NaN is equal to another NaN — under
// a map and under a slice too — and to nothing else. A NaN key is never marked: it is equal to nothing.
func TestEqualValues(t *testing.T) {
	type tc struct {
		name string
		a, b string // two blocks, decoded
		same bool
	}
	for _, c := range []tc{
		{"two NaNs", "x: .nan\n", "x: .nan\n", true},
		{"a NaN under a map", "x:\n  a: .nan\n", "x:\n  a: .nan\n", true},
		{"a NaN under a slice", "x: [1, .nan, 2]\n", "x: [1, .nan, 2]\n", true},
		{"a NaN against a number", "x: .nan\n", "x: 1\n", false},
		{"a NaN under a map against a number", "x:\n  a: .nan\n", "x:\n  a: 1\n", false},
		{"a NaN against the word", "x: .nan\n", "x: nan\n", false},
		{"a NaN against an infinity", "x: .nan\n", "x: .inf\n", false},
		{"a NaN against nothing", "x: .nan\n", "y: .nan\n", false},
		{"two maps of another order", "x: 1\ny: two\n", "y: two\nx: 1\n", true},
		{"a key more", "x: 1\n", "x: 1\ny: 2\n", false},
		{"a number changed under a map", "x:\n  a: 1\n", "x:\n  a: 2\n", false},
		{"a text and a number of the same digits", "x: 1\n", "x: \"1\"\n", false},
		{"a list shorter", "x: [1, 2]\n", "x: [1]\n", false},
		{"two empty blocks", "", "", true},
		{"two mappings with a NaN key, read twice", "x: {.nan: A}\n", "x: {.nan: A}\n", false},
		{"two mappings of two NaN keys", "x: {.nan: A, .NaN: A}\n", "x: {.nan: A}\n", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, err := fmValues(c.a)
			require.NoError(t, err)
			b, err := fmValues(c.b)
			require.NoError(t, err)
			assert.Equal(t, c.same, equalValues(a, b))
		})
	}
}

// A key of the frontmatter is a plain name — the bound and the alphabet, as both doors name them; a refusal
// names a key inside the bound and never one past it.
func TestPlainKey(t *testing.T) {
	for key, want := range map[string]bool{
		"a": true, "_a": true, "9": true, "x-capsa-rank": true, "a.b": true, "A1_.-": true,
		strings.Repeat("k", 256): true,
		"":                       false, strings.Repeat("k", 257): false, "-a": false, ".a": false, "a b": false, "a:b": false,
		`"a"`: false, "ключ": false, "a\nb": false, "a\u0085b": false, "a/b": false,
	} {
		assert.Equal(t, want, isPlainKey(key), "%q", key)
	}
	assert.NoError(t, refusePlainKey("x-owner"))
	assert.EqualError(t, refusePlainKey("\"status\""), "capsa: invalid section: "+plainKeyRule+` — "\"status\"" is not one`)
	assert.EqualError(t, refusePlainKey(""), "capsa: invalid section: "+plainKeyRule)
	err := refusePlainKey(strings.Repeat("k", 40000))
	assert.ErrorIs(t, err, ErrInvalidSection)
	assert.Less(t, len(err.Error()), 256, "the answer stays inside the byte budget")
	assert.NotContains(t, err.Error(), "kkkk", "a key past the bound is not named")
	err = refusePlainKey(strings.Repeat("\x00", 256))
	assert.ErrorIs(t, err, ErrInvalidSection)
	assert.NotContains(t, err.Error(), "x00", "a key whose quoted form is past the bound is not named")
	assert.Less(t, len(err.Error()), 512, "the answer stays inside the byte budget")
}

// keyLine is read on the parser's nodes: a key's line is where the parser starts its key node, and what is
// under it ends at the next pair's — without the blank lines and the comments that precede the next key. A line
// that looks like a key inside a quoted scalar is no key's; an anchor on the key's line, a comment between a
// sequence's items and a blank line inside a block are inside the span. A block that does not decode as a
// mapping is an error.
func TestKeyLine(t *testing.T) {
	got := func(lines []string, key string) [3]any {
		at, end, indent, err := keyLine(okf.Frontmatter{Lines: lines}, key)
		require.NoError(t, err)
		return [3]any{at, end, indent}
	}
	assert.Equal(t, [3]any{2, 7, ""}, got([]string{"# lead\n", "a: 1\n", "tags: # a comment\n", "- x\n", "  - y\n", "\n", "- z\n", "b: 2\n"}, "tags"),
		"the items, after a blank line too, are the key's; the sibling ends the span")
	assert.Equal(t, [3]any{1, 5, ""}, got([]string{"a: 1\n", "tags:\n", "- x\n", "# between\n", "- b\n", "owner: team\n"}, "tags"),
		"a comment between a sequence's items is the key's")
	assert.Equal(t, [3]any{0, 2, ""}, got([]string{"tags:\n", "- x\n", "# about owner\n", "owner: team\n"}, "tags"),
		"a comment that precedes the next sibling stays with it")
	assert.Equal(t, [3]any{0, 3, ""}, got([]string{"tags: &anchor\n", "- a\n", "- b\n", "owner: team\n"}, "tags"),
		"an anchor on the key's line, then the items")
	assert.Equal(t, [3]any{0, 1, ""}, got([]string{"x: 1\n", "x:y: keep\n"}, "x"), "the colon is the separator: x:y is another key")
	assert.Equal(t, [3]any{0, 1, ""}, got([]string{"x: 1\r\n", "x:y: keep\r\n"}, "x"), "the same in a file written with CRLF")

	// The second review's frontmatter: the value's last line is found through the parser, never assumed at the
	// key's line — a comment after a closed quoted scalar stays, a closing quote that reads like a comment at
	// the block's own indentation is the value's, and a `...` inside the quotes is content.
	assert.Equal(t, [3]any{1, 2, ""}, got([]string{"type: Note\n", "x: \"hello\nworld\"\n", "  # keep\n", "owner: team\n"}, "x"),
		"a comment after a closed quoted scalar of two lines is outside the span")
	assert.Equal(t, [3]any{1, 3, ""}, got([]string{"type: Note\n", "x: \"hello\n", "#end\"\n", "y: 2\n"}, "x"),
		"a closing quote at the block's own indentation, reading like a comment, ends the value")
	assert.Equal(t, [3]any{1, 4, ""}, got([]string{"type: Note\n", "x: \"hello\n", "?\n", "  end\"\n", "  # keep\n", "y: 2\n"}, "x"),
		"a ? inside the quotes is content; the comment after the value stays")
	assert.Equal(t, [3]any{1, 5, ""}, got([]string{"type: Note\n", "x: |+\n", "  a\n", "\n", "\n", "y: 2\n"}, "x"),
		"the blank lines a |+ keeps are the value's")
	assert.Equal(t, [3]any{1, 3, ""}, got([]string{"type: Note\n", "x: |\n", "  a\n", "# after\n", "y: 2\n"}, "x"),
		"a comment at the block's own indentation after a block scalar stays")
	assert.Equal(t, [3]any{1, 3, ""}, got([]string{"type: Note\n", "x: [a,\n", " b]\n", "  # keep\n", "y: 2\n"}, "x"),
		"a flow collection of two lines is the value's, and the comment after it is not")

	// The bot's frontmatter: `title: secret` is a line inside the scalar of x, not a key.
	bot := []string{"type: Note\n", "x: \"hello\n", "title: secret\n", "end\"\n"}
	assert.Equal(t, -1, got(bot, "title")[0], "a line inside a quoted scalar is no key's")
	assert.Equal(t, [3]any{1, 4, ""}, got(bot, "x"), "the quoted scalar's lines are x's")
	assert.Equal(t, -1, got([]string{"type: Note\n", "text: |\n", "  title: secret\n", "owner: team\n"}, "title")[0],
		"a line inside a block scalar is no key's")
	assert.Equal(t, [3]any{1, 3, ""}, got([]string{"type: Note\n", "text: |\n", "  title: secret\n", "owner: team\n"}, "text"))
	assert.Equal(t, [3]any{1, 4, ""}, got([]string{"type: Note\n", "x: \"hello\n", "x: 1\n", "end\"\n"}, "x"),
		"the second line is inside the scalar, whatever it reads like")
	assert.Equal(t, [3]any{1, 4, ""}, got([]string{"type: \"a\u2028b\"\n", "x: \"hello\n", "x: 1\n", "end\"\n", "z: 1\n"}, "x"),
		"a line break of another kind inside a line is a line to the scanner, and the nodes stay on their lines")
	_, _, _, err := keyLine(okf.Frontmatter{Lines: []string{"\"title\": a\n", "title: b\n", "x: 1\n"}}, "title")
	require.ErrorIs(t, err, errNotAMapping, "a quoted twin beside its plain one is one key read twice: no mapping the guard reads")
	assert.Equal(t, -1, got([]string{"\"title\": a\n", "x: 1\n"}, "title")[0], "a quoted key is left where it stands")
	assert.Equal(t, -1, got([]string{"title : a\n", "x: 1\n"}, "title")[0], "a space before the colon is not the plain form")
	assert.Equal(t, -1, got([]string{"x:y: keep\n"}, "x")[0], "no line of the key")
	assert.Equal(t, [3]any{0, 1, ""}, got([]string{"a: 1\n", "...\n"}, "a"), "the document's end is no line of the key's value")
	assert.Equal(t, [3]any{1, 3, ""}, got([]string{"type: Note\n", "x: |\n", "  old\n", "...\n", "  # keep\n"}, "x"),
		"the document's end ends the span of a block scalar too: a comment indented deeper after it is no line of the key's")
	assert.Equal(t, [3]any{0, 1, ""}, got([]string{"x: old\n", "?\n", "  owner\n", ": team\n"}, "x"), "the next pair's ? is the next pair's")
	assert.Equal(t, [3]any{0, 1, ""}, got([]string{"a: one\n", "  # keep me\n", "b: two\n"}, "a"), "a comment under a plain scalar ends the span wherever it is indented")
	assert.Equal(t, [3]any{1, 3, ""}, got([]string{"type: Note\n", "a: |\n", "  # keep me\n", "b: two\n"}, "a"), "a block scalar's deeper lines are its own")
	assert.Equal(t, [3]any{1, 3, ""}, got([]string{"type: Note\n", "a:\n", "- x\n", "  # keep me\n", "b: two\n"}, "a"),
		"a comment after a sequence's last item is no line of the value's, wherever it is indented")
	assert.Equal(t, [3]any{1, 3, ""}, got([]string{"type: Note\n", "x: \"hello\n", "  #end\"\n", "y: 2\n"}, "x"),
		"a quoted scalar of two lines keeps its last line, though it reads like a comment")
	assert.Equal(t, [3]any{1, 3, ""}, got([]string{"type: Note\n", "x: \"hello\n", "  #end\"\n"}, "x"), "and as the last pair, without the document's end")
	assert.Equal(t, [3]any{1, 4, "  "}, got([]string{"  type: Note\n", "  x: \"hello\n", "  ...\n", "  end\"\n"}, "x"),
		"a ... inside a quoted scalar is content: the document does not end there")
	assert.Equal(t, [3]any{0, 2, ""}, got([]string{"x: \"hello\n", "world\"\n", "...\n", "# after\n"}, "x"),
		"a real ... after a quoted scalar of two lines ends the span, a comment after it too")
	assert.Equal(t, [3]any{0, 2, ""}, got([]string{"x: \"hello\n", "  #end\"\n", "...\n"}, "x"),
		"and after one whose last line reads like a comment")
	_, end, _, err := keyLine(okf.Frontmatter{Lines: []string{"a: 1\n", "b:\n", "- x\n", "# about\n", "...\n"}}, "x")
	require.NoError(t, err)
	assert.Equal(t, 3, end, "an absent key ends at the last pair's end: the document's end is looked for after it")

	for _, block := range [][]string{{"- a\n", "- b\n"}, nil, {"~\n"}, {"x: [\n"}, {"a: 1\n", "b: 2\n", "- late\n"}} {
		_, _, _, err := keyLine(okf.Frontmatter{Lines: block}, "x")
		require.Error(t, err, "a block that is no mapping the parser reads: %q", block)
		assert.NotContains(t, err.Error(), "late", "the error names nothing of the block")
	}
}

// A Task's document is the task tools': its frontmatter is refused as its body is, before anything of it is read.
func TestEditConceptFrontmatterRefusesATask(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	_, err := svc.TaskCreate(t.Context(), writer, f.slug, TaskInput{Title: "guarded key"})
	require.NoError(t, err)
	rows := len(auditEntries(t, repo))
	for _, e := range []*Edit{{Set: map[string]string{"x-owner": "team"}}, {Clear: "x-capsa-rank"}} {
		v, _, err := svc.EditConcept(t.Context(), writer, f.slug, "tasks/guarded-key", e)
		require.ErrorIs(t, err, ErrTaskBody)
		assert.Nil(t, v)
		assert.Empty(t, e.Key)
	}
	assert.Len(t, auditEntries(t, repo), rows, "no audit row")
}

// The scope and the bundle rule hold on an edit: a read token edits nothing,
// and a foreign bundle answers an edit as an unknown one does. A stored
// Skill is a concept like any other: `write` stores it and edits it.
func TestEditConceptScopeAndBundle(t *testing.T) {
	svc, writer, _, f := newEditor(t)
	_, _, err := svc.PutConcept(t.Context(), writer, f.slug, "notes/a", "---\ntype: Note\n---\n## One\n\ntext\n")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), writer, f.slug, "skills/deploy", "---\ntype: Skill\nname: deploy\ndescription: d\n---\n## Steps\n\nbody\n")
	require.NoError(t, err, "a Skill is a concept like any other")
	_, restricted, err := svc.tokens.CreateToken(t.Context(), "admin", "editor", []string{store.ScopeRead, store.ScopeWrite}, []string{f.slug})
	require.NoError(t, err)
	editor := func(tok *store.Token, slug, path string) error {
		_, _, err := svc.EditConcept(t.Context(), tok, slug, path, &Edit{Section: fixtureOne, Content: "x", Append: true})
		return err
	}
	require.ErrorIs(t, editor(token(t, svc, store.ScopeRead), f.slug, "notes/a"), ErrForbidden, "a read token edits nothing")
	require.NoError(t, editor(restricted, f.slug, "notes/a"))
	require.ErrorIs(t, editor(writer, "no-bundle", "notes/a"), ErrNoBundle)
	_, _, err = svc.PutConcept(t.Context(), writer, "other", notePathB, "---\ntype: Note\n---\n## One\n\ntext\n")
	require.NoError(t, err)
	err = editor(restricted, "other", notePathB)
	require.ErrorIs(t, err, ErrNoBundle, "a foreign bundle answers a write as an unknown one")
	assert.EqualError(t, editor(restricted, "no-bundle", notePathB), strings.Replace(err.Error(), "other", "no-bundle", 1))
	v, _, err := svc.EditConcept(t.Context(), writer, f.slug, "skills/deploy", &Edit{Section: fixtureSteps, Content: "x"})
	require.NoError(t, err)
	assert.Contains(t, v.Content, "## Steps\n\nx\n")
}

// A CRLF file keeps its line endings through every edit, and the new text
// takes them too.
func TestEditConceptCRLF(t *testing.T) {
	svc, writer, _, f := newEditor(t)
	_, _, err := svc.PutConcept(t.Context(), writer, f.slug, "win", crlf(guideFile))
	require.NoError(t, err)
	// The cases run in order: the second one must keep what the first wrote.
	// (A map here iterates at random — the test failed one shuffle in two.)
	var last *ConceptView
	for _, c := range []struct {
		name string
		edit *Edit
		want string // present after this edit, and still present after the last one
	}{
		{"replace", &Edit{Section: fixtureSetup, Content: "Install the CLI\nfirst."}, "Install the CLI\nfirst."},
		{"append", &Edit{Section: fixtureTroubleshooting, Content: fixtureReadLogs, Append: true}, fixtureReadLogs},
	} {
		v, changed, err := svc.EditConcept(t.Context(), writer, f.slug, "win", c.edit)
		require.NoError(t, err, c.name)
		assert.True(t, changed, c.name)
		assert.True(t, onlyCRLF(v.Content), "%s: every line break is still CRLF: %q", c.name, v.Content)
		assert.Contains(t, v.Content, crlf(c.want), c.name)
		last = v
	}
	assert.Contains(t, last.Content, crlf("Install the CLI\nfirst."), "an append keeps the earlier replace")
	v, _, err := svc.EditConcept(t.Context(), writer, f.slug, "win", &Edit{Section: fixtureSteps, Delete: true})
	require.NoError(t, err)
	assert.True(t, onlyCRLF(v.Content))
	assert.NotContains(t, v.Content, "Step 1")
	v, _, err = svc.EditConcept(t.Context(), writer, f.slug, "win", &Edit{Section: fixtureNotes, Rename: "Remarks"})
	require.NoError(t, err)
	assert.True(t, onlyCRLF(v.Content))
	assert.Contains(t, v.Content, "## Remarks\r\n")
}

// The generation stamp: an edit of a body stamps generated.at when the file
// carries `verified` events, so the trust tier drops to unverified until a person
// confirms the content again (OKF §5.3). A whole-file put stamps too when its
// text changed and its stamp did not move; an identical re-put is a no-op.
func TestEditConceptStampsTheGeneration(t *testing.T) {
	svc, writer, _, f := newEditor(t)
	admin := token(t, svc, store.ScopeWrite, store.ScopeAdmin) // a verified file is an admin's to store
	const reviewed = `---
type: Playbook
title: Reviewed
description: Reviewed by a person
generated:
  by: human:alice
  at: 2026-01-01T00:00:00Z
verified:
  - { by: human:bob, at: 2026-02-01T00:00:00Z }
---
# Reviewed

Old text.
`
	_, _, err := svc.PutConcept(t.Context(), admin, f.slug, "reviewed", reviewed)
	require.NoError(t, err)
	assert.Equal(t, okf.TrustHumanReviewed, mustGet(t, svc, writer, f.slug, "reviewed").TrustTier)

	before := time.Now()
	v, changed, err := svc.EditConcept(t.Context(), writer, f.slug, "reviewed", &Edit{Section: "Reviewed", Content: "New text."})
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, okf.TrustUnverified, v.TrustTier, "a verification older than generated.at is no longer current")
	c, err := okf.ParseConcept("reviewed", "", []byte(v.Content))
	require.NoError(t, err)
	require.NotNil(t, c.Generated)
	assert.Equal(t, fixtureHumanAlice, c.Generated.By, "generated.by is kept")
	assert.False(t, c.Generated.At.Before(before.Add(-time.Second)), "generated.at is the time of the write")
	assert.Equal(t, okf.TrustUnverified, c.TrustTier())
	assert.Contains(t, v.Content, "New text.\n")
	// The original file put whole over the edit: its text differs from what is
	// stored and its stamp did not move — a generation capsa authors, so it is
	// stamped and the badge is gone.
	v, _, err = svc.PutConcept(t.Context(), admin, f.slug, "reviewed", reviewed)
	require.NoError(t, err)
	require.True(t, v.Changed)
	assert.Contains(t, v.Content, "Old text.\n")
	assert.Equal(t, okf.TrustUnverified, v.TrustTier, "the verification of 2026-02-01 is before this generation")
	// The same file again, byte for byte: a no-op — the stamp does not
	// make an identical re-put a new version.
	v, _, err = svc.PutConcept(t.Context(), admin, f.slug, "reviewed", v.Content)
	require.NoError(t, err)
	assert.False(t, v.Changed)
	assert.Equal(t, okf.TrustUnverified, v.TrustTier)

	// A file without verified events keeps its frontmatter byte for byte.
	_, _, err = svc.PutConcept(t.Context(), writer, f.slug, "plain", guideFile)
	require.NoError(t, err)
	v, _, err = svc.EditConcept(t.Context(), writer, f.slug, "plain", &Edit{Section: fixtureSetup, Content: "x"})
	require.NoError(t, err)
	front, _, ok := okf.SplitFrontmatter(v.Content)
	require.True(t, ok)
	assert.Equal(t, "---\ntype: Playbook\ntitle: Guide\ndescription: How to deploy\n---\n", front.String())
}

// The stamp lands in every shape of `generated`: a one-line record, a block
// record, a record without `by`, no record at all — and it never breaks the
// frontmatter it edits.
func TestRenewGeneratedShapes(t *testing.T) {
	const verified = "verified:\n  - { by: human:bob, at: 2026-02-01T00:00:00Z }\n"
	cases := map[string]struct{ generated, wantBy, style string }{
		"flow":       {"generated: { by: human:alice, at: 2026-01-01T00:00:00Z }\n", fixtureHumanAlice, fixtureGeneratedPrefix},
		"flow no by": {"generated: { at: 2026-01-01T00:00:00Z }\n", fixtureCapsaAgent, fixtureGeneratedPrefix},
		"block":      {"generated:\n  by: human:alice\n  at: 2026-01-01T00:00:00Z\n", fixtureHumanAlice, fixtureGeneratedBlock},
		"block by":   {"generated:\n  by: human:alice\n", fixtureHumanAlice, fixtureGeneratedBlock},
		"block at":   {"generated:\n  at: 2026-01-01T00:00:00Z\n", fixtureCapsaAgent, fixtureGeneratedBlock},
		"a scalar":   {"generated: yesterday\n", fixtureCapsaAgent, fixtureGeneratedPrefix},
		"absent":     {"", fixtureCapsaAgent, fixtureGeneratedPrefix},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			content := "---\ntype: Note\n" + tc.generated + verified + "---\n# T\n\nbody\n"
			edited, err := renewGenerated(content, fixtureCapsaAgent)
			require.NoError(t, err)
			c, err := okf.ParseConcept("x", "", []byte(edited))
			require.NoError(t, err, edited)
			require.NotNil(t, c.Generated)
			assert.Equal(t, tc.wantBy, c.Generated.By, edited)
			assert.True(t, c.Generated.HasAt)
			assert.WithinDuration(t, time.Now(), c.Generated.At, time.Minute)
			assert.Equal(t, okf.TrustUnverified, c.TrustTier(), edited)
			assert.Len(t, c.Verified, 1, "the history stays in the file")
			assert.Contains(t, edited, "# T\n\nbody\n", "the body is not touched")
			assert.Contains(t, edited, tc.style, "the key keeps its style")
			// Every other line of the frontmatter stays where it was.
			for line := range strings.SplitSeq(strings.TrimSuffix(verified, "\n"), "\n") {
				assert.Contains(t, edited, line+"\n")
			}
		})
	}
	// A file without verified events is returned untouched.
	same := "---\ntype: Note\ngenerated: { by: human:a, at: 2026-01-01T00:00:00Z }\n---\nbody\n"
	got, err := renewGenerated(same, fixtureCapsaAgent)
	require.NoError(t, err)
	assert.Equal(t, same, got)
}

// memory_list a page at a time: in path order, from a cursor, with the limit
// asked for — 0 is the default of 200, anything else is clamped to 1..1000.
// The token's bundle restriction holds as on any read.
func TestListConceptsPage(t *testing.T) {
	svc, writer, _, _ := newEditor(t)
	seedMany(t, svc, 250)
	b, err := svc.bundle(t.Context(), "kb")
	require.NoError(t, err)
	_, err = svc.CreateBundle(t.Context(), "admin", "elsewhere", "", "")
	require.NoError(t, err)

	page, err := svc.ListConceptsPage(t.Context(), writer, "kb", "", "", nil, 0, false)
	require.NoError(t, err)
	assert.Len(t, page.Concepts, defaultListLimit)
	assert.Equal(t, "notes/199", page.NextCursor)
	assert.Equal(t, "notes/000", page.Concepts[0].Path)
	raw, err := json.Marshal(page)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"next_cursor":"notes/199"`, "the page is JSON in snake_case")
	assert.Contains(t, string(raw), `"concepts":[{"bundle_id":"`+b.ID+`","path":"notes/000"`)

	page, err = svc.ListConceptsPage(t.Context(), writer, "kb", "", "notes/199", nil, 0, false)
	require.NoError(t, err)
	assert.Len(t, page.Concepts, 50, "the last page")
	assert.Empty(t, page.NextCursor, "and no cursor after it")
	page, err = svc.ListConceptsPage(t.Context(), writer, "kb", "", "", nil, 1, false)
	require.NoError(t, err)
	require.Len(t, page.Concepts, 1, "a limit of one is one")
	assert.Equal(t, "notes/000", page.NextCursor)
	page, err = svc.ListConceptsPage(t.Context(), writer, "kb", "", "", nil, -7, false)
	require.NoError(t, err)
	assert.Len(t, page.Concepts, 1, "a negative limit is clamped to one")
	page, err = svc.ListConceptsPage(t.Context(), writer, "kb", "", "", nil, 5000, false)
	require.NoError(t, err)
	assert.Len(t, page.Concepts, 250, "above the maximum is the whole bundle here")
	assert.Empty(t, page.NextCursor)
	page, err = svc.ListConceptsPage(t.Context(), writer, "kb", "", "notes/999", nil, 10, false)
	require.NoError(t, err)
	assert.Empty(t, page.Concepts, "a cursor past the end is an empty page")
	assert.Empty(t, page.NextCursor)

	// The prefix, the not-current switch and the restriction.
	page, err = svc.ListConceptsPage(t.Context(), writer, "kb", "notes/1", "", nil, 1000, false)
	require.NoError(t, err)
	assert.Len(t, page.Concepts, 100)
	_, _, err = svc.PutConcept(t.Context(), writer, "kb", "notes/deprecated", "---\ntype: Note\nstatus: deprecated\n---\nold\n")
	require.NoError(t, err)
	page, err = svc.ListConceptsPage(t.Context(), writer, "kb", "notes/dep", "", nil, 10, false)
	require.NoError(t, err)
	assert.Empty(t, page.Concepts, "a deprecated concept is not current knowledge")
	page, err = svc.ListConceptsPage(t.Context(), writer, "kb", "notes/dep", "", nil, 10, true)
	require.NoError(t, err)
	assert.Len(t, page.Concepts, 1)
	_, restricted, err := svc.tokens.CreateToken(t.Context(), "admin", "elsewhere-only", []string{store.ScopeRead}, []string{"elsewhere"})
	require.NoError(t, err)
	_, err = svc.ListConceptsPage(t.Context(), restricted, "kb", "", "", nil, 10, false)
	require.ErrorIs(t, err, ErrNoBundle, "a foreign bundle reads as not found")
	_, err = svc.ListConceptsPage(t.Context(), writer, "ghost", "", "", nil, 10, false)
	assert.ErrorIs(t, err, ErrNoBundle)
}

// moveLines is a runbook that gives a move every shape: text under the top heading, two siblings under
// it, a subsection of the second, and a last block.
var moveLines = []string{
	"# Restore", "", "Intro text.", "",
	"## Backup", "", "b1", "",
	"## Verify", "", "v1", "", "### Deep", "", "d1", "",
	"## Cleanup", "", "c1",
}

const moveFront = "---\ntype: Playbook\n---\n"

// moveDoc is the runbook as a file: a line feed or a CRLF between its lines, and end after the last one.
func moveDoc(nl, end string) string {
	return moveFront + strings.Join(moveLines, nl) + end
}

// TestApplyEditMoves is a move of a section's block — up, down or under a parent — as applyEdit makes it
// on a file: the bytes of a block on up and down, the headings' levels under a parent, the paths the answer
// names, and every refusal's text.
func TestApplyEditMoves(t *testing.T) {
	const lf = "\n"
	text := func(lines ...string) string { return strings.Join(lines, lf) + lf }
	file := moveDoc(lf, lf)
	traded := text("# Restore", "", "Intro text.", "", "## Verify", "", "v1", "", "### Deep", "", "d1", "", "## Backup", "", "b1", "", "## Cleanup", "", "c1")
	doubled := moveFront + text("# P", "", "## Kid", "", "k", "", "# Q", "", "## Kid", "", "k2")
	twoKids := moveFront + text("# P", "", "## Kid", "", "k", "", "## Kid", "", "k2", "", "# Q", "", "## Other", "", "o")
	cases := map[string]struct {
		content string
		edit    *Edit
		want    string
		renamed []RenamedPath
		refused string
		heading int
	}{
		"down trades the block with its sibling, the subsection going with it": {
			content: file, edit: &Edit{Section: "Backup", Move: "down"}, want: moveFront + traded, heading: 2,
		},
		"up trades the block with the sibling above it": {
			content: file, edit: &Edit{Section: "Verify", Move: "up"}, want: moveFront + traded, heading: 3,
		},
		"under a CRLF the bytes are traded as they stand": {
			content: moveDoc("\r\n", "\r\n"), edit: &Edit{Section: "Backup", Move: "down"},
			want:    moveFront + strings.Join([]string{"# Restore", "", "Intro text.", "", "## Verify", "", "v1", "", "### Deep", "", "d1", "", "## Backup", "", "b1", "", "## Cleanup", "", "c1"}, "\r\n") + "\r\n",
			heading: 2,
		},
		"two blank lines between blocks stay between them": {
			content: moveFront + "# Restore\n\n\n## Backup\n\n\nb1\n\n\n## Verify\n\n\nv1\n", edit: &Edit{Section: "Backup", Move: "down"}, heading: 2,
			want: moveFront + "# Restore\n\n\n## Verify\n\n\nv1\n\n\n## Backup\n\n\nb1\n", // the file ended with one line break, and still does
		},
		"the last block's end is kept": {
			content: moveDoc(lf, lf+lf), edit: &Edit{Section: "Verify", Move: "down"}, heading: 3,
			want: moveFront + strings.Join([]string{"# Restore", "", "Intro text.", "", "## Backup", "", "b1", "", "## Cleanup", "", "c1", "", "## Verify", "", "v1", "", "### Deep", "", "d1"}, lf) + lf + lf,
		},
		"under a sibling: one level deeper, its path renamed": {
			content: file, edit: &Edit{Section: "Backup", Move: "under", Under: "Cleanup"}, heading: 2,
			want:    moveFront + text("# Restore", "", "Intro text.", "", "## Verify", "", "v1", "", "### Deep", "", "d1", "", "## Cleanup", "", "c1", "", "### Backup", "", "b1"),
			renamed: []RenamedPath{{From: "Restore > Backup", To: "Restore > Cleanup > Backup"}},
		},
		"under a parent with its subsections, shifted with it and renamed in order": {
			content: file, edit: &Edit{Section: "Verify", Move: "under", Under: "Cleanup"}, heading: 3,
			want:    moveFront + text("# Restore", "", "Intro text.", "", "## Backup", "", "b1", "", "## Cleanup", "", "c1", "", "### Verify", "", "v1", "", "#### Deep", "", "d1"),
			renamed: []RenamedPath{{From: "Restore > Verify", To: "Restore > Cleanup > Verify"}, {From: "Restore > Verify > Deep", To: "Restore > Cleanup > Verify > Deep"}},
		},
		"one level shallower: the path renamed": {
			content: file, edit: &Edit{Section: "Deep", Move: "under", Under: "Restore"}, heading: 4,
			want:    moveFront + text("# Restore", "", "Intro text.", "", "## Backup", "", "b1", "", "## Verify", "", "v1", "", "## Cleanup", "", "c1", "", "## Deep", "", "d1"),
			renamed: []RenamedPath{{From: "Restore > Verify > Deep", To: "Restore > Deep"}},
		},
		"under its own parent, not its last child: to the end, no path changed": {
			content: file, edit: &Edit{Section: "Backup", Move: "under", Under: "Restore"}, heading: 2,
			want: moveFront + text("# Restore", "", "Intro text.", "", "## Verify", "", "v1", "", "### Deep", "", "d1", "", "## Cleanup", "", "c1", "", "## Backup", "", "b1"),
		},
		"under the parent it is already the last child of: nothing changes": {
			content: file, edit: &Edit{Section: "Cleanup", Move: "under", Under: "Restore"}, want: file, heading: 5,
		},
		"a heading that is a sibling below becomes a child: the block lands where it stood": {
			content: file, edit: &Edit{Section: "Backup", Move: "under", Under: "Restore > Verify > Deep"}, heading: 2,
			want:    moveFront + text("# Restore", "", "Intro text.", "", "## Verify", "", "v1", "", "### Deep", "", "d1", "", "#### Backup", "", "b1", "", "## Cleanup", "", "c1"),
			renamed: []RenamedPath{{From: "Restore > Backup", To: "Restore > Verify > Deep > Backup"}},
		},
		"a path that would double a heading is refused with the rename's wording": {
			content: doubled, edit: &Edit{Section: "Q > Kid", Move: "under", Under: "P"},
			refused: `capsa: invalid section: moving it would make a second heading "Kid" under "P"; name another parent`,
		},
		"a parent at the sixth level": {
			content: moveFront + text("# R", "", "##### Five", "", "5", "", "###### Six", "", "6", "", "## M", "", "m"),
			edit:    &Edit{Section: "M", Move: "under", Under: "Six"},
			refused: `capsa: invalid section: "Six" is at the sixth level: a section under it would be the seventh`,
		},
		"a subsection that would pass the sixth level": {
			content: moveFront + text("# R", "", "## S", "", "###### X", "", "x", "", "## T", "", "t"),
			edit:    &Edit{Section: "S", Move: "under", Under: "T"},
			refused: `capsa: invalid section: moving "S" would put a heading under it past the sixth level`,
		},
		"under itself": {
			content: file, edit: &Edit{Section: "Verify", Move: "under", Under: "Verify"},
			refused: "capsa: invalid section: a section does not go under itself or under its own subsection",
		},
		"under its own subsection": {
			content: file, edit: &Edit{Section: "Verify", Move: "under", Under: "Deep"},
			refused: "capsa: invalid section: a section does not go under itself or under its own subsection",
		},
		"under names none": {
			content: file, edit: &Edit{Section: "Backup", Move: "under", Under: "Nowhere"},
			refused: `capsa: section not found: "Nowhere"; memory_get returns the concept: name the heading as it is written, or as "Parent > Child"`,
		},
		"under names several": {
			content: twoKids, edit: &Edit{Section: "Q > Other", Move: "under", Under: "Kid"},
			refused: `capsa: invalid section: "Kid" names 2 sections; name it as "Parent > Child"`,
		},
		"none above at its level": {
			content: file, edit: &Edit{Section: "Backup", Move: "up"},
			refused: "capsa: invalid section: the section has none above it at its level",
		},
		"a subsection has none above it at its own level": {
			content: file, edit: &Edit{Section: "Deep", Move: "up"},
			refused: "capsa: invalid section: the section has none above it at its level",
		},
		"none below at its level": {
			content: file, edit: &Edit{Section: "Cleanup", Move: "down"},
			refused: "capsa: invalid section: the section has none below it at its level",
		},
		"a body of one heading, up": {
			content: moveFront + text("# Only", "", "text"), edit: &Edit{Section: "Only", Move: "up"},
			refused: "capsa: invalid section: the section has none above it at its level",
		},
		"a body of one heading, down": {
			content: moveFront + text("# Only", "", "text"), edit: &Edit{Section: "Only", Move: "down"},
			refused: "capsa: invalid section: the section has none below it at its level",
		},
		"a body of one heading, under itself": {
			content: moveFront + text("# Only", "", "text"), edit: &Edit{Section: "Only", Move: "under", Under: "Only"},
			refused: "capsa: invalid section: a section does not go under itself or under its own subsection",
		},
		"a move without a section": {
			content: file, edit: &Edit{Move: "up"},
			refused: "capsa: invalid section: a move needs the section's heading in section",
		},
		"a move that is not one of the three": {
			content: file, edit: &Edit{Section: "Backup", Move: "sideways"},
			refused: "capsa: invalid section: move is up, down or under",
		},
		"a parent beside up": {
			content: file, edit: &Edit{Section: "Backup", Move: "up", Under: "Cleanup"},
			refused: `capsa: invalid section: up and down take no under — it names the parent of move "under"`,
		},
		"a parent without the move that takes one": {
			content: file, edit: &Edit{Section: "Backup", Under: "Cleanup"},
			refused: `capsa: invalid section: under names the parent of move "under": name move`,
		},
		"under without a parent": {
			content: file, edit: &Edit{Section: "Backup", Move: "under"},
			refused: `capsa: invalid section: move "under" needs the new parent's heading in under`,
		},
		"a move beside content": {
			content: file, edit: &Edit{Section: "Backup", Move: "up", Content: "x"},
			refused: "capsa: invalid section: a move takes no content, append, delete, rename, find, replace_with, set or clear",
		},
		"a move beside a set": {
			content: file, edit: &Edit{Section: "Backup", Move: "up", Set: map[string]string{"owner": "ops"}},
			refused: "capsa: invalid section: a move takes no content, append, delete, rename, find, replace_with, set or clear",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, info, err := applyEdit(tc.content, tc.edit)
			if tc.refused != "" {
				require.EqualError(t, err, tc.refused)
				assert.Empty(t, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, "move", info.op)
			assert.Equal(t, tc.heading, info.heading)
			assert.Equal(t, tc.renamed, info.renamed)
			assert.Equal(t, map[string]any{"op": "move", "heading": tc.heading, "renamed": len(tc.renamed)}, editDetail(info), "the audit row: a count, never a path")
		})
	}
}

// TestEditConceptMoves is a move through the service, on a stored concept: the audit row read through the
// store — the operation, the heading's position before the move and a count of the paths renamed, never a
// path or a text; a move that changes nothing writes no version; up twice moves twice and the third is
// refused; the expected version is honoured, the same call again moves again and with the first's expected
// version is a conflict; a Task's body is refused; a refusal writes nothing.
func TestEditConceptMoves(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	text := func(lines ...string) string { return strings.Join(lines, "\n") + "\n" }
	file := moveDoc("\n", "\n")
	put := func(path string) {
		t.Helper()
		_, _, err := svc.PutConcept(t.Context(), writer, f.slug, path, file)
		require.NoError(t, err)
	}

	// Down: the block lands below its sibling, byte for byte; the row names the operation, the position of
	// the heading before the move and no path renamed.
	put("runbooks/down")
	e := &Edit{Section: "Backup", Move: "down"}
	v, changed, err := svc.EditConcept(t.Context(), writer, f.slug, "runbooks/down", e)
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, 2, v.Version)
	assert.Equal(t, moveFront+text("# Restore", "", "Intro text.", "", "## Verify", "", "v1", "", "### Deep", "", "d1", "", "## Backup", "", "b1", "", "## Cleanup", "", "c1"), v.Content)
	assert.Empty(t, e.Renamed)
	row := mustAudit(t, repo, "concept.edit", "runbooks/down")
	assert.Equal(t, "move", mustKey(t, row.Detail, "op"))
	assert.EqualValues(t, 2, mustKey(t, row.Detail, "heading"), "the second heading of the body before the move")
	assert.EqualValues(t, 0, mustKey(t, row.Detail, "renamed"))
	assert.Equal(t, true, mustKey(t, row.Detail, "changed"))
	assert.EqualValues(t, 2, mustKey(t, row.Detail, "version"))
	assert.Equal(t, writer.Name, row.Actor)

	// Up twice moves twice — a move is relative — and the third has nothing above to trade with: refused,
	// and nothing is written.
	put("runbooks/up")
	e = &Edit{Section: "Cleanup", Move: "up"}
	v, _, err = svc.EditConcept(t.Context(), writer, f.slug, "runbooks/up", e)
	require.NoError(t, err)
	assert.Equal(t, 2, v.Version)
	v, _, err = svc.EditConcept(t.Context(), writer, f.slug, "runbooks/up", e)
	require.NoError(t, err)
	assert.Equal(t, 3, v.Version)
	assert.Equal(t, moveFront+text("# Restore", "", "Intro text.", "", "## Cleanup", "", "c1", "", "## Backup", "", "b1", "", "## Verify", "", "v1", "", "### Deep", "", "d1"), v.Content)
	row = mustAudit(t, repo, "concept.edit", "runbooks/up")
	assert.EqualValues(t, 3, mustKey(t, row.Detail, "heading"), "the third heading before the second move")
	rows := len(auditEntries(t, repo))
	v, _, err = svc.EditConcept(t.Context(), writer, f.slug, "runbooks/up", e)
	require.EqualError(t, err, "capsa: invalid section: the section has none above it at its level")
	assert.Nil(t, v)
	assert.Len(t, auditEntries(t, repo), rows, "a refusal writes no audit row")

	// Under a parent: the paths renamed are the answer's, the moved section first; the row carries their
	// count and no path, no text.
	put("runbooks/under")
	e = &Edit{Section: "Verify", Move: "under", Under: "Cleanup"}
	v, changed, err = svc.EditConcept(t.Context(), writer, f.slug, "runbooks/under", e)
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, moveFront+text("# Restore", "", "Intro text.", "", "## Backup", "", "b1", "", "## Cleanup", "", "c1", "", "### Verify", "", "v1", "", "#### Deep", "", "d1"), v.Content)
	assert.Equal(t, []RenamedPath{{From: "Restore > Verify", To: "Restore > Cleanup > Verify"}, {From: "Restore > Verify > Deep", To: "Restore > Cleanup > Verify > Deep"}}, e.Renamed)
	row = mustAudit(t, repo, "concept.edit", "runbooks/under")
	assert.Equal(t, "move", mustKey(t, row.Detail, "op"))
	assert.EqualValues(t, 3, mustKey(t, row.Detail, "heading"))
	assert.EqualValues(t, 2, mustKey(t, row.Detail, "renamed"))
	for _, word := range []string{"Restore", "Verify", "Cleanup", "Deep", "v1", "c1"} {
		assert.NotContains(t, string(row.Detail), word, "the row carries a count, never a path or a text")
	}

	// The expected version is honoured; the same call again with the version it was sent with is a conflict
	// — nothing moves twice by accident — and without one it moves again: a move is relative.
	put("runbooks/retry")
	e = &Edit{Section: "Backup", Move: "down"}
	v, _, err = svc.EditConcept(t.Context(), writer, f.slug, "runbooks/retry", e, ExpectVersion(1))
	require.NoError(t, err)
	assert.Equal(t, 2, v.Version)
	rows = len(auditEntries(t, repo))
	_, _, err = svc.EditConcept(t.Context(), writer, f.slug, "runbooks/retry", e, ExpectVersion(1))
	require.ErrorIs(t, err, ErrVersionConflict)
	stored, expected, ok := StoredVersion(err)
	assert.True(t, ok)
	assert.Equal(t, 2, stored)
	assert.Equal(t, 1, expected)
	assert.Len(t, auditEntries(t, repo), rows, "the retry wrote nothing")
	v, _, err = svc.EditConcept(t.Context(), writer, f.slug, "runbooks/retry", e)
	require.NoError(t, err)
	assert.Equal(t, 3, v.Version, "the same call again moves again")
	assert.Equal(t, moveFront+text("# Restore", "", "Intro text.", "", "## Verify", "", "v1", "", "### Deep", "", "d1", "", "## Cleanup", "", "c1", "", "## Backup", "", "b1"), v.Content)
	b, err := svc.bundle(t.Context(), f.slug)
	require.NoError(t, err)
	after, err := repo.GetConcept(t.Context(), b.ID, "runbooks/retry")
	require.NoError(t, err)
	assert.Equal(t, v.Content, after.Content)

	// Under the parent it is already the last child of: nothing changes — no version, and the row says so.
	put("runbooks/last")
	e = &Edit{Section: "Cleanup", Move: "under", Under: "Restore"}
	v, changed, err = svc.EditConcept(t.Context(), writer, f.slug, "runbooks/last", e)
	require.NoError(t, err)
	assert.False(t, changed)
	assert.Equal(t, 1, v.Version)
	assert.Equal(t, file, v.Content)
	assert.Empty(t, e.Renamed)
	row = mustAudit(t, repo, "concept.edit", "runbooks/last")
	assert.Equal(t, false, mustKey(t, row.Detail, "changed"))
	assert.EqualValues(t, 0, mustKey(t, row.Detail, "renamed"))

	// A Task's body is its holder's: a move is refused as every section edit is, before anything is read of it.
	_, err = svc.TaskCreate(t.Context(), writer, f.slug, TaskInput{Title: "guarded"})
	require.NoError(t, err)
	rows = len(auditEntries(t, repo))
	e = &Edit{Section: "Work", Move: "down"}
	v, _, err = svc.EditConcept(t.Context(), writer, f.slug, "tasks/guarded", e)
	require.ErrorIs(t, err, ErrTaskBody)
	assert.Nil(t, v)
	assert.Empty(t, e.Renamed)
	assert.Len(t, auditEntries(t, repo), rows, "no audit row")
}
