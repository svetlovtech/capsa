package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fileOutline and sectionOf read one cut of a body: what an outline lists, a section read matches —
// at the size that read answers. A heading inside a code fence is none; the text before the first
// heading is no heading; a name is answered as a section read answers it, found or not.
func TestFileOutlineSizesASectionAsItsReadDoes(t *testing.T) {
	content := "---\ntype: Note\n---\nIntro.\n\n# A\n\nA text.\n\n## B\n\nB text.\n\n### C\n\nC text.\n\n# D\n\n```md\n# not a heading\n```\n\n" + //nolint:dupword // each heading's text opens with its letter: the fixture's shape
		"## B\n\nB again.\n" //nolint:dupword // the same
	shapes := []struct {
		heading string
		level   int
	}{
		{"A", 1}, {"B", 2}, {"C", 3}, {"D", 1}, {"B", 2},
	}
	breadcrumbs := []string{"A", "A > B", "A > B > C", "D", "D > B"}
	// entry is the file's heading i as its own section read makes it: the figure an outline carries.
	entry := func(i int) OutlineEntry {
		sec, err := sectionOf(content, breadcrumbs[i])
		require.NoError(t, err)
		return OutlineEntry{Heading: sec.Heading, Level: shapes[i].level, Bytes: len(sec.Content)}
	}
	whole := []OutlineEntry{entry(0), entry(1), entry(2), entry(3), entry(4)}
	for _, tc := range []struct {
		name, section string
		want          []OutlineEntry
	}{
		{name: "the whole file", want: whole},
		{name: "a section: the headings under it, to the next of its level", section: "A", want: whole[1:3]},
		{name: "a section by its breadcrumb", section: "A > B", want: whole[2:3]},
		{name: "a leaf", section: "C"},
		{name: "a section of the last", section: "D", want: whole[4:5]},
		{name: "a section of the last without a sub-heading", section: "D > B"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sec, outline, err := fileOutline(content, tc.section)
			require.NoError(t, err)
			assert.Equal(t, tc.want, outline)
			if tc.section == "" {
				assert.Nil(t, sec, "no section named: none answered")
				return
			}
			read, err := sectionOf(content, tc.section)
			require.NoError(t, err)
			assert.Equal(t, read, sec, "the section is what a section read answers")
		})
	}
	assert.Equal(t, []string{"A", "B", "C", "D", "B"}, func() (headings []string) {
		for _, e := range whole {
			headings = append(headings, e.Heading)
		}
		return headings
	}(), "the headings as the file writes them, in their order")

	// A body without a heading is an empty outline, never an error; a name that addresses two
	// sections is refused, as a section read refuses it; a heading the body lacks is found false with
	// the body's headings; a file that is no concept is invalid.
	_, outline, err := fileOutline("---\ntype: Note\n---\nNo heading here.\n", "")
	require.NoError(t, err)
	assert.Empty(t, outline)
	_, _, err = fileOutline(content, "B")
	assert.ErrorIs(t, err, ErrInvalidSection)
	sec, outline, err := fileOutline(content, "Ghost")
	require.NoError(t, err)
	assert.False(t, sec.Found)
	assert.Equal(t, []string{"A", "A > B", "A > B > C", "D", "D > B"}, sec.Headings)
	assert.Empty(t, outline)
	_, _, err = fileOutline("no frontmatter", "")
	assert.ErrorIs(t, err, ErrInvalidConcept)
}
