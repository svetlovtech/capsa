package service

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
	"github.com/svetlovtech/capsa/okf"
)

// The stand-in of a missing description: the frontmatter's when it is not blank, else the body's first line of
// prose — and nothing for a body whose prose the head does not reach.
func TestShownDescription(t *testing.T) {
	pastHead := "```\n" + strings.Repeat("a", 1100) + "\n```\nPast the head.\n"
	for _, tc := range []struct{ name, desc, body, want string }{
		{"the frontmatter's stands", "The frontmatter's.", "A line of prose.", "The frontmatter's."},
		{"none: the body's first line of prose", "", "# A\n\n- What the note is about.\n", "What the note is about."},
		{"a description of spaces is none", "  \t ", "What the note is about.", "What the note is about."},
		{"a body of a fence alone", "", "```\nfmt.Println(1)\n```\n", ""},
		{"headings alone", "", "# A\n## B\n", ""},
		{"a table alone", "", "| a | b |\n|---|---|\n", ""},
		{"a prose line past the head", "", pastHead, ""},
		{"an empty body", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, shownDescription(tc.desc, tc.body))
		})
	}
	assert.Equal(t, okf.FirstProseLine("A line.\n"), shownDescription("", "A line.\n"), "the one rule of the prose line")
}

// The head is content: no row that carries it answers it.
func TestTheHeadIsAnsweredByNoRow(t *testing.T) {
	const head = "the body's head, which no answer carries"
	for name, row := range map[string]any{
		"a summary": store.ConceptSummary{Path: "notes/a", Description: "shown", BodyHead: head},
		"a hit":     store.Hit{Path: "notes/a", Description: "shown", BodyHead: head},
	} {
		raw, err := json.Marshal(row)
		require.NoError(t, err)
		assert.NotContains(t, string(raw), head, name)
		assert.NotContains(t, string(raw), "body_head", name)
	}
	row := shown(store.ConceptSummary{Description: "shown", BodyHead: head})
	assert.Equal(t, "shown", row.Description)
	assert.Empty(t, row.BodyHead, "cleared on the row that leaves")
}

// The files of the bundle: one concept without a description and with a line of prose, one with a description, one
// whose description is spaces, one whose body is a fence alone and one whose line of prose stands past the head.
var describedFiles = map[string]string{
	"notes/plain.md":  "---\ntype: Note\ntitle: plain\n---\n# plain\n\nWhat the plain note is about: the harbor.\n\nMore of the harbor.\n",
	"notes/titled.md": "---\ntype: Note\ntitle: titled\ndescription: The frontmatter's.\n---\n# titled\n\nA line of the harbor.\n",
	"notes/spaces.md": "---\ntype: Note\ntitle: spaces\ndescription: \"   \"\n---\n# spaces\n\nThe harbor of spaces.\n",
	"notes/fenced.md": "---\ntype: Note\ntitle: fenced\n---\n# fenced\n\n```go\nfmt.Println(1)\n```\n",
	"notes/late.md":   "---\ntype: Note\ntitle: late\n---\n# late\n\n```\n" + strings.Repeat("a", 1100) + "\n```\nPast the head: the harbor.\n",
}

// described is the description each of them is shown with.
var described = map[string]string{
	"notes/plain":  "What the plain note is about: the harbor.",
	"notes/titled": "The frontmatter's.",
	"notes/spaces": "The harbor of spaces.",
	"notes/fenced": "",
	"notes/late":   "",
}

// descriptionsOf reads `description` back from every answer, by the path each row names.
func descriptionsOf(t *testing.T, answer any) map[string]string {
	t.Helper()
	raw, err := json.Marshal(answer)
	require.NoError(t, err)
	var rows []map[string]any
	switch v := answer.(type) {
	case *ConceptPage:
		rows = rowMaps(t, v.Concepts)
	case *ReadPage:
		rows = rowMaps(t, v.Concepts)
	case *Result:
		rows = rowMaps(t, v.Hits)
	default:
		rows = []map[string]any{rowMap(t, v)}
	}
	out := map[string]string{}
	for _, row := range rows {
		desc, _ := row["description"].(string) // a hit omits an empty one
		out[row["path"].(string)] = desc
	}
	assert.NotContains(t, string(raw), "body_head", "no answer names the head")
	switch answer.(type) {
	case *ConceptView, *Result: // a read answers the file and a hit its passage, as they always did
	default:
		assert.NotContains(t, string(raw), "fmt.Println", "no answer carries the body of the fence")
		assert.NotContains(t, string(raw), strings.Repeat("a", 200), "no answer carries the long body")
	}
	return out
}

func rowMaps(t *testing.T, v any) []map[string]any {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	var rows []map[string]any
	require.NoError(t, json.Unmarshal(raw, &rows))
	return rows
}

func rowMap(t *testing.T, v any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	var row map[string]any
	require.NoError(t, json.Unmarshal(raw, &row))
	return row
}

// With the test server: a concept whose file has no description is shown with its first line of prose on every
// listing, on a read and on a hit of every mode of the search; its file is not touched — the import of an
// unchanged directory stores nothing, and the export is byte for byte.
func TestADescriptionComesFromTheFirstProseLine(t *testing.T) {
	files := map[string]string{fileNameIndex: "---\nokf_version: \"0.3\"\ntitle: Ops\n---\n# Ops\n"}
	for p, c := range describedFiles {
		files[p] = c
	}
	root := writeFiles(t, files)
	var logs bytes.Buffer
	svc := New(teststore.Store(t), embedtest.NewFake(store.VectorDim), slog.New(slog.NewTextHandler(&logs, nil)), Config{})
	_, err := svc.ImportBundle(t.Context(), "import", root, "ops", false, false)
	require.NoError(t, err)
	_, err = svc.IndexPending(t.Context(), 100)
	require.NoError(t, err)
	tok := token(t, svc, store.ScopeRead)
	ctx := t.Context()

	all, err := svc.ListConcepts(ctx, tok, "ops", "notes", false)
	require.NoError(t, err)
	assert.Equal(t, described, descriptionsOf(t, &ConceptPage{Concepts: all}), "ListConcepts")
	page, err := svc.ListConceptsPage(ctx, tok, "ops", "notes", "", nil, 0, false)
	require.NoError(t, err)
	assert.Equal(t, described, descriptionsOf(t, page), "ListConceptsPage")
	byReads, err := svc.ListConceptsByReads(ctx, tok, "ops", store.ReadQuery{}, store.ReadCursor{}, 0)
	require.NoError(t, err)
	assert.Equal(t, described, descriptionsOf(t, byReads), "ListConceptsByReads")

	for path, want := range described {
		v, err := svc.GetConcept(ctx, tok, "ops", path)
		require.NoError(t, err)
		assert.Equal(t, want, v.Description, "memory_get: %s", path)
		assert.Equal(t, describedFiles[path+".md"], v.Content, "the file is read back as it was written: %s", path)
		assert.Equal(t, want, descriptionsOf(t, v)[path])
	}

	for _, mode := range []string{ModeHybrid, ModeVector, ModeWord} {
		res, err := svc.Search(ctx, tok, &Query{Text: "harbor", Bundle: "ops", Mode: mode})
		require.NoError(t, err)
		require.NotEmpty(t, res.Hits, mode)
		got := descriptionsOf(t, res)
		for path, desc := range got {
			assert.Equal(t, described[path], desc, "a hit of the %s search: %s", mode, path)
		}
		assert.Contains(t, got, "notes/plain", "the concept without a description is a hit of the %s search", mode)
	}

	// Nothing is written: an import of the unchanged directory stores nothing new, and the export is the import byte
	// for byte.
	again, err := svc.ImportBundle(ctx, "import", root, "ops", false, false)
	require.NoError(t, err)
	assert.Equal(t, len(describedFiles), again.Unchanged, "unchanged")
	assert.Zero(t, again.Created)
	assert.Zero(t, again.Updated)
	out := t.TempDir()
	n, err := svc.ExportBundle(ctx, "ops", out, false)
	require.NoError(t, err)
	assert.Equal(t, len(describedFiles), n)
	for p, content := range describedFiles {
		raw, err := os.ReadFile(filepath.Join(out, p))
		require.NoError(t, err)
		assert.Equal(t, content, string(raw), "exported as imported: %s", p)
	}

	// The head is content: no log line carries it.
	assert.NotContains(t, logs.String(), "body_head")
	assert.NotContains(t, logs.String(), "fmt.Println")
	assert.NotContains(t, logs.String(), "What the plain note is about")
}
