package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// diffFM is a file's frontmatter, as every stored file carries one: the difference reads the body alone.
const diffFM = "---\ntype: Fact\nstatus: stable\n---\n"

const diffFile = "## Intro\n\nold intro.\n\n## Setup\n\nrun it.\n\n### Steps\n\n1. one\n"

// diffRows is a difference as a test reads it: heading, change, from and to side by side.
func diffRows(t *testing.T, before, after string) [][4]string {
	t.Helper()
	sections, err := diffSections(diffFM+before, diffFM+after)
	require.NoError(t, err)
	rows := make([][4]string, 0, len(sections))
	for _, s := range sections {
		row := [4]string{s.Heading, s.Change, "", ""}
		if s.From != nil {
			row[2] = *s.From
		}
		if s.To != nil {
			row[3] = *s.To
		}
		rows = append(rows, row)
	}
	return rows
}

// A section added, one removed, one changed — by the heading, wherever the file moves it.
func TestDiffSectionsAddedRemovedChanged(t *testing.T) {
	before := "## Intro\n\nsame.\n\n## Setup\n\nrun it.\n\n## Gone\n\nbye.\n"
	after := "## Setup\n\nrun it first.\n\n## Intro\n\nsame.\n\n## New\n\nhello.\n"
	rows := diffRows(t, before, after)
	assert.Equal(t, [][4]string{
		{"Setup", DiffChanged, "\nrun it.\n\n", "\nrun it first.\n\n"},
		{"Gone", DiffRemoved, "\nbye.\n", ""},
		{"New", DiffAdded, "", "\nhello.\n"},
	}, rows)
}

// A section is placed by its chain: a renamed heading reads as removed and added, and the sections under
// it with it; the same title under two parents are two sections; a top heading follows a top heading.
func TestDiffSectionsRenamedHeading(t *testing.T) {
	before := "## Setup\n\nrun.\n\n### Steps\n\n1. one\n\n## Check\n\nok.\n"
	after := "## Install\n\nrun.\n\n### Steps\n\n1. one\n\n## Check\n\nok.\n"
	rows := diffRows(t, before, after)
	assert.Equal(t, [][4]string{
		{"Setup", DiffRemoved, "\nrun.\n\n", ""},
		{"Setup > Steps", DiffRemoved, "\n1. one\n\n", ""},
		{"Install", DiffAdded, "", "\nrun.\n\n"},
		{"Install > Steps", DiffAdded, "", "\n1. one\n\n"},
	}, rows)

	after = "## Setup\n\nrun.\n\n### Steps\n\n1. one\n\n## Other\n\nx.\n\n### Steps\n\n1. two\n\n## Check\n\nok.\n"
	rows = diffRows(t, before, after)
	assert.Equal(t, [][4]string{
		{"Other", DiffAdded, "", "\nx.\n\n"},
		{"Other > Steps", DiffAdded, "", "\n1. two\n\n"},
	}, rows)
}

// The text before the first heading is a section under an empty heading; equal files answer nothing; a
// section kept under one heading whose text was written is changed, and an empty side leaves its key out.
func TestDiffSectionsPreambleAndEqual(t *testing.T) {
	rows := diffRows(t, diffFile, diffFile)
	assert.Empty(t, rows)
	assert.NotNil(t, rows)

	after := "intro text.\n\n" + diffFile
	rows = diffRows(t, diffFile, after)
	assert.Equal(t, [][4]string{{"", DiffChanged, "", "intro text.\n\n"}}, rows)

	rows = diffRows(t, "## Setup\n\n", "## Setup\n\nrun it.\n")
	assert.Equal(t, [][4]string{{"Setup", DiffChanged, "\n", "\nrun it.\n"}}, rows)
}

// Two first files — the frontmatter alone, a body written later — differ by every section the later one
// has; a file with no frontmatter is not a concept, as a section read finds it.
func TestDiffSectionsEmptyAndInvalid(t *testing.T) {
	rows := diffRows(t, "", diffFile)
	assert.Equal(t, [][4]string{
		{"Intro", DiffAdded, "", "\nold intro.\n\n"},
		{"Setup", DiffAdded, "", "\nrun it.\n\n"},
		{"Setup > Steps", DiffAdded, "", "\n1. one\n"},
	}, rows)
	_, err := diffSections("no frontmatter", diffFile)
	require.ErrorIs(t, err, ErrInvalidConcept)
}
