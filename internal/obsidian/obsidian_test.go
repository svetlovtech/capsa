package obsidian

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/okf"
)

var vaultFiles = []string{
	"Source.md", "Note.md", "Folder/Deep Note.md", "A/Plan.md", "B/Plan.md", "Attachments/Figure 1.png",
}

func TestResolve(t *testing.T) {
	ix := NewIndex(append(slices.Clone(vaultFiles), "Projects/Note.md", "deep/er/Note.md"))
	tests := []struct {
		name, target string
		want         string
		ambiguous    bool
		ok           bool
	}{
		{"a name several notes share goes to the shortest path", "Note", "Note.md", true, true},
		{"case and the extension are nothing", "NOTE.MD", "Note.md", true, true},
		{"a path is exact", "Projects/Note", "Projects/Note.md", false, true},
		{"a path with its extension", "Projects/Note.md", "Projects/Note.md", false, true},
		{"the end of a path", "er/Note", "deep/er/Note.md", false, true},
		{"an equal length goes to the first in byte order", "Plan", "A/Plan.md", true, true},
		{"a file that is not Markdown keeps its name", "Figure 1.png", "Attachments/Figure 1.png", false, true},
		{"a path out of the vault", "../Note", "", false, false},
		{"nothing", "", "", false, false},
		{"a file the vault does not hold", "Nowhere", "", false, false},
		{"a path the vault does not hold", "Journal/Note", "", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, ambiguous, ok := ix.Resolve(tt.target)
			require.Equal(t, tt.ok, ok, "ok")
			require.Equal(t, tt.ambiguous, ambiguous, "ambiguous")
			require.Equal(t, tt.want, p)
		})
	}
}

func TestLine(t *testing.T) {
	tests := []struct {
		name, in, want string
		wantStats      Stats
		wantTags       []string
	}{
		{"a link", "[[Note]]", "[Note](/Note.md)", Stats{LinksResolved: 1}, nil},
		{"an alias", "[[Note|alias]]", "[alias](/Note.md)", Stats{LinksResolved: 1}, nil},
		{"an alias as a table writes it", `[[Note\|alias]]`, "[alias](/Note.md)", Stats{LinksResolved: 1}, nil},
		{"a heading", "[[Note#Heading]]", "[Note#Heading](/Note.md#Heading)", Stats{LinksResolved: 1}, nil},
		{"a subheading", "[[Note#Head#Sub]]", "[Note#Head#Sub](/Note.md#Head%23Sub)", Stats{LinksResolved: 1}, nil},
		{"a block: the note, the id left in the label", "[[Note#^block-id]]", "[Note#^block-id](/Note.md)", Stats{LinksResolved: 1}, nil},
		{"an embed of a note", "![[Note]]", "[Note](/Note.md)", Stats{LinksResolved: 1}, nil},
		{"an embed of a file that is not Markdown", "![[Figure 1.png]]", "[Figure 1.png](/Attachments/Figure%201.png)", Stats{LinksResolved: 1, Attachments: 1}, nil},
		{"a path with spaces", "[[Deep Note]]", "[Deep Note](/Folder/Deep%20Note.md)", Stats{LinksResolved: 1}, nil},
		{"an ambiguous name is resolved and counted", "[[Plan]]", "[Plan](/A/Plan.md)", Stats{LinksResolved: 1, LinksAmbiguous: 1}, nil},
		{"an unresolved name stays as written", "See [[Nowhere]] here", "See [[Nowhere]] here", Stats{LinksUnresolved: 1}, nil},
		{"the same note's heading stays as written and is counted unresolved", "[[#Same note]]", "[[#Same note]]", Stats{LinksUnresolved: 1}, nil},
		{"the brackets around a link are text", "[[[Note]]]", "[[Note](/Note.md)]", Stats{LinksResolved: 1}, nil},
		{"inline code is not read", "`[[Note]]`", "`[[Note]]`", Stats{}, nil},
		{"an escaped bracket is text", `\[\[Note\]\]`, `\[\[Note\]\]`, Stats{}, nil},
		{"two links", "[[Note]] and [[Note|other]]", "[Note](/Note.md) and [other](/Note.md)", Stats{LinksResolved: 2}, nil},
		{"a tag is taken out", "Text with #tag here", "Text with here", Stats{TagsMoved: 1}, []string{"tag"}},
		{"a tag at the end of a line leaves no trailing space", "Text #tag", "Text", Stats{TagsMoved: 1}, []string{"tag"}},
		{"a tag at the start of a line", "#tag Text", "Text", Stats{TagsMoved: 1}, []string{"tag"}},
		{"a nested tag is kept as written", "x #project/capsa y", "x y", Stats{TagsMoved: 1}, []string{"project/capsa"}},
		{"a heading is no tag", "# Title", "# Title", Stats{}, nil},
		{"a number alone is no tag", "#1984 x", "#1984 x", Stats{}, nil},
		{"a tag inside a word is none", "a#b", "a#b", Stats{}, nil},
		{"a tag beside a link", "[[Note#Heading]] #tag", "[Note#Heading](/Note.md#Heading)", Stats{LinksResolved: 1, TagsMoved: 1}, []string{"tag"}},
		{"text that is not a tag's", "price#$5", "price#$5", Stats{}, nil},
		{"a `#` in the label of a link is no tag", "[Note #abc](/Note.md#abc) #tag", "[Note #abc](/Note.md#abc)", Stats{TagsMoved: 1}, []string{"tag"}},
		{"a `#` at the start of a label is no tag", "[#abc](/Note.md)", "[#abc](/Note.md)", Stats{}, nil},
		{"the label of a second link is no tag's either", "[a #b](/Note.md) and [c #d](/Note.md)", "[a #b](/Note.md) and [c #d](/Note.md)", Stats{}, nil},
		{"a wikilink inside a label is still a link", "[see [[Note]]](/Note.md)", "[see [Note](/Note.md)](/Note.md)", Stats{LinksResolved: 1}, nil},
		{"a tag follows a label", "[Note #abc](/Note.md#abc) x #tag", "[Note #abc](/Note.md#abc) x", Stats{TagsMoved: 1}, []string{"tag"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var st Stats
			r := &rewriter{ix: NewIndex(vaultFiles), st: &st, tags: map[string]bool{}}
			require.Equal(t, tt.want, r.line(tt.in))
			require.Equal(t, tt.wantStats, st)
			if tt.wantTags != nil {
				require.Equal(t, tt.wantTags, sortedTags(r.tags))
			}
		})
	}
}

func TestBodySkipsCode(t *testing.T) {
	in := "```\n[[Note]] #code\n```\n[[Note]]\r\n[[Note]]"
	var st Stats
	r := &rewriter{ix: NewIndex(vaultFiles), st: &st, tags: map[string]bool{}}
	require.Equal(t, "```\n[[Note]] #code\n```\n[Note](/Note.md)\r\n[Note](/Note.md)", r.body(in))
	require.Equal(t, Stats{LinksResolved: 2}, st)
}

func TestConvert(t *testing.T) {
	v := Vault{
		Notes: []File{
			{Path: "Projects/Plan.md", Content: []byte("---\naliases: [plan]\ndate: 2024-01-02\ntags:\n  - work\n---\n# Plan\n\nSee [[Note]] and [[Nowhere]]. #urgent work #project/capsa\n\n```md\n[[Note]] #code\n```\n")},
			{Path: "Note.md", Content: []byte("A note with no frontmatter, linking to [[Projects/Plan#Steps|the steps]].\n")},
			{Path: "index.md", Content: []byte("---\ntitle: My vault\n---\n- [[Note]]\n")},
			{Path: "Folder/index.md", Content: []byte("---\ntitle: A folder\npermalink: folder\n---\nBody.\n")},
			{Path: "log.md", Content: []byte("# Log\n")},
			{Path: "Broken.md", Content: []byte("---\n- a\n- b\n---\n")},
			{Path: "Daily/2024-05-06.md", Content: []byte("---\ntype: Task\nstatus: open\n---\n![[Figure 1.png]]\n")},
		},
		Assets: []string{"Attachments/Figure 1.png"},
	}
	b, st := Convert(v)
	require.Equal(t, Stats{Converted: 4, Skipped: 3, LinksResolved: 4, LinksAmbiguous: 0, LinksUnresolved: 1, Attachments: 1, Assets: 1,
		TagsMoved: 2, TypesGiven: 2, KeysDropped: 2}, st)
	require.Len(t, b.Concepts, 3)
	require.Len(t, b.FileErrors, 1)
	require.Equal(t, "Broken.md", b.FileErrors[0].Path)
	plan := b.Concepts[0]
	require.Equal(t, "Projects/Plan", plan.ID)
	require.Equal(t, "---\ntype: Document\naliases: [plan]\ndate: 2024-01-02\ntags:\n  - project/capsa\n  - urgent\n  - work\ngenerated:\n  by: process:obsidian-import\n---\n"+
		"# Plan\n\nSee [Note](/Note.md) and [[Nowhere]]. work\n\n```md\n[[Note]] #code\n```\n", plan.Content)
	require.Equal(t, []string{"project/capsa", "urgent", "work"}, plan.Tags)
	require.Equal(t, Actor, plan.Generated.By)
	require.False(t, plan.Generated.HasAt, "no clock: the same vault is the same bytes")

	note := b.Concepts[1]
	require.Equal(t, okf.DocumentType, note.Type)
	require.Equal(t, "Note", note.Title)
	require.Equal(t, "\nA note with no frontmatter, linking to [the steps](/Projects/Plan.md#Steps).\n", note.Body)

	// The round trip is a fixed point: what the adapter wrote is nothing left to convert.
	again := Vault{Assets: v.Assets}
	for _, c := range b.Concepts {
		again.Notes = append(again.Notes, File{Path: c.ID + ".md", Content: []byte(c.Content)})
	}
	for _, r := range b.Reserved {
		again.Notes = append(again.Notes, File{Path: r.Path, Content: r.Content})
	}
	b2, st2 := Convert(again)
	require.Equal(t, Stats{Converted: 4, Skipped: 2, LinksUnresolved: 1, Assets: 1}, st2)
	require.Empty(t, b2.FileErrors)
	require.Len(t, b2.Concepts, 3)
	for i, c := range b.Concepts {
		require.Equal(t, c.ID, b2.Concepts[i].ID)
		require.Equal(t, c.Content, b2.Concepts[i].Content, c.ID)
	}
	require.Equal(t, okf.Edge{From: "Projects/Plan", To: "Note", Kind: okf.EdgeLink}, b.Edges()[0])
	require.Len(t, b.Edges(), 2, "the unresolved link and the attachment are no edge")
}

// An alias may hold a space and a `#word`. What the adapter writes for it must not read as a tag by the
// next conversion, or an export imported again would change the note.
func TestConvertAliasWithAHashIsAFixedPoint(t *testing.T) {
	v := Vault{Notes: []File{
		{Path: "Note.md", Content: []byte("---\ntype: Document\n---\nA note.\n")},
		{Path: "Use.md", Content: []byte("---\ntype: Document\n---\nSee [[Note#abc|Note #abc]] and [[Note|#abc]].\n")},
	}}
	first, st := Convert(v)
	require.Equal(t, Stats{Converted: 2, LinksResolved: 2}, st)
	require.Equal(t, "---\ntype: Document\ngenerated:\n  by: process:obsidian-import\n---\nSee [Note #abc](/Note.md#abc) and [#abc](/Note.md).\n", first.Concepts[1].Content)

	again := Vault{}
	for _, c := range first.Concepts {
		again.Notes = append(again.Notes, File{Path: c.ID + ".md", Content: []byte(c.Content)})
	}
	second, st := Convert(again)
	require.Equal(t, Stats{Converted: 2}, st, "no tag moved and nothing was resolved anew")
	require.Len(t, second.Concepts, 2)
	for i, c := range first.Concepts {
		require.Equal(t, c.Content, second.Concepts[i].Content, c.ID)
		require.Equal(t, c.Tags, second.Concepts[i].Tags, c.ID)
	}
}

func TestWrapHasNoClock(t *testing.T) {
	f := File{Path: "Plain.md", Content: []byte("# Plain\n\nA #tag and [[Plain]].\n")}
	first, _ := Convert(Vault{Notes: []File{f}})
	second, _ := Convert(Vault{Notes: []File{f}})
	require.Equal(t, first.Concepts[0].Content, second.Concepts[0].Content)
	require.Equal(t, "---\ndescription: A and [Plain](/Plain.md).\ngenerated:\n    by: process:obsidian-import\nstatus: stable\ntags:\n    - tag\ntitle: Plain\ntype: Document\nx-memory-source: Plain.md\n---\n\n"+
		"# Plain\n\nA and [Plain](/Plain.md).\n", first.Concepts[0].Content)
	require.WithinDuration(t, time.Time{}, first.Concepts[0].Generated.At, 0)
}

func FuzzResolve(f *testing.F) {
	f.Add("Note", "Folder/Note.md")
	f.Add("a/b", "b.md")
	f.Add("", "")
	f.Add("../x", ".md")
	f.Add("Ünïcödé/Файл.md", "üNÏcödé/файл.md")
	f.Fuzz(func(t *testing.T, target, extra string) {
		ix := NewIndex([]string{"Note.md", "A/Note.md", "x.png", extra})
		p, ambiguous, ok := ix.Resolve(target)
		p2, ambiguous2, ok2 := ix.Resolve(target)
		require.Equal(t, ok, ok2)
		require.Equal(t, ambiguous, ambiguous2)
		require.Equal(t, p, p2, "the same question has one answer")
		if !ok {
			return
		}
		require.Contains(t, []string{"Note.md", "A/Note.md", "x.png", extra}, p)
		require.True(t, !ambiguous || p != "", "an ambiguous name is resolved all the same")
	})
}

func FuzzLine(f *testing.F) {
	f.Add("[[Note]]")
	f.Add("![[x.png|300]] #tag")
	f.Add("`[[[")
	f.Add("\\[[Note\\|a]]")
	f.Add("#/a/#1984/ü")
	f.Add("[[Note#abc|Note #abc]]")
	f.Add("[a #b](/Note.md) [c #d](x.png) #e")
	f.Fuzz(func(t *testing.T, line string) {
		var st Stats
		r := &rewriter{ix: NewIndex(vaultFiles), st: &st, tags: map[string]bool{}}
		out := r.line(line)
		require.LessOrEqual(t, st.TagsMoved, len(line))
		if st.TagsMoved == 0 {
			var again Stats
			r2 := &rewriter{ix: NewIndex(vaultFiles), st: &again, tags: map[string]bool{}}
			require.Equal(t, out, r2.line(out), "what is converted is a fixed point")
		}
		_ = strings.Count
	})
}
