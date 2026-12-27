package mcp

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/okf"
)

// memory_store refuses, before anything is written, a content the linter answers with an error: the
// findings are in its text, and neither the concept nor an audit row stands. A content the linter
// answers with warnings alone is stored, and its answer carries the counts as before.

// broken has a frontmatter block that cannot be read: no closing line.
const broken = "---\ntype: Note\ntitle: Broken\ndescription: A block that never closes\nBody.\n"

// repeated repeats two keys: one finding a repetition.
const repeated = "---\ntype: Note\ntitle: First\ntitle: Second\ntitle: Third\nstatus: stable\nstatus: draft\n---\nBody.\n"

// seedGood stores a clean concept in ops, so the bundle stands before a refused write is asked of it.
func seedGood(e *endpoint) {
	e.t.Helper()
	e.must(toolMemoryStore, `{"bundle":"ops","path":"notes/seed","content":"---\ntype: Note\ntitle: Seed\n---\nA body.\n"}`)
}

func TestStoreRefusesWhatTheLinterAnswersWithAnError(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	seedGood(e)

	text := e.fails(toolMemoryStore, `{"bundle":"ops","path":"notes/broken","content":`+js(broken)+`}`)
	assert.Equal(t, "Error: memory_store: notes/broken: 1 error of the linter, nothing stored: "+
		"OKF-E001 line 1: the frontmatter block has no closing --- line, so the file cannot be read as a concept (§4)", text)

	// Nothing is written: the path is not found, and the feed has no row of it.
	read := e.fails(toolMemoryGet, `{"bundle":"ops","path":"notes/broken"}`)
	assert.Contains(t, read, "not found: ops/notes/broken")
	changes := e.must(toolMemoryChanges, `{"bundle":"ops","path":"notes/broken","since":0}`)
	assert.Empty(t, changes["changes"], "no audit row of the refused write")

	// The same content with expected_version 0: refused the same way, and nothing is created.
	again := e.fails(toolMemoryStore, `{"bundle":"ops","path":"notes/broken","content":`+js(broken)+`,"expected_version":0}`)
	assert.Contains(t, again, "notes/broken: 1 error of the linter, nothing stored: OKF-E001 line 1:")
	e.fails(toolMemoryGet, `{"bundle":"ops","path":"notes/broken"}`)

	// Two keys repeated: three findings, each its id, its line and its sentence.
	text = e.fails(toolMemoryStore, `{"bundle":"ops","path":"notes/repeated","content":`+js(repeated)+`}`)
	assert.Equal(t, "Error: memory_store: notes/repeated: 3 errors of the linter, nothing stored: "+
		"OKF-E002 line 4: the frontmatter repeats the key \"title\"; keys must be unique, and capsa refuses the file (§4); "+
		"OKF-E002 line 5: the frontmatter repeats the key \"title\"; keys must be unique, and capsa refuses the file (§4); "+
		"OKF-E002 line 7: the frontmatter repeats the key \"status\"; keys must be unique, and capsa refuses the file (§4)", text)
	assert.NotContains(t, text, "Body.", "never a content in the text")
	e.fails(toolMemoryGet, `{"bundle":"ops","path":"notes/repeated"}`)
}

func TestStoreListRefusedWholeByTheLinter(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	seedGood(e)
	good := func(path string) string {
		return `{"path":"` + path + `","content":"---\ntype: Note\ntitle: Good\n---\nA body.\n"}`
	}
	items := "[" + good("notes/one") + ",{" + `"path":"notes/broken","content":` + js(broken) + "}," + good("notes/three") + "]"

	text := e.fails(toolMemoryStore, `{"bundle":"ops","items":`+items+`}`)
	assert.Equal(t, "Error: memory_store: item 2 of 3 (notes/broken): 1 error of the linter, nothing stored: "+
		"OKF-E001 line 1: the frontmatter block has no closing --- line, so the file cannot be read as a concept (§4)", text)
	for _, path := range []string{"notes/one", "notes/broken", "notes/three"} {
		e.fails(toolMemoryGet, `{"bundle":"ops","path":"`+path+`"}`)
	}
	for _, path := range []string{"notes/one", "notes/broken", "notes/three"} {
		changes := e.must(toolMemoryChanges, `{"bundle":"ops","path":"`+path+`","since":0}`)
		assert.Empty(t, changes["changes"], "no audit row of the list: %s", path)
	}

	// A second item's errors are counted, not printed.
	items = "[" + good("notes/one") + ",{" + `"path":"notes/broken","content":` + js(broken) + "}," +
		`{"path":"notes/repeated","content":` + js(repeated) + "}]"
	text = e.fails(toolMemoryStore, `{"bundle":"ops","items":`+items+`}`)
	assert.Equal(t, "Error: memory_store: item 2 of 3 (notes/broken): 1 error of the linter, nothing stored: "+
		"OKF-E001 line 1: the frontmatter block has no closing --- line, so the file cannot be read as a concept (§4); "+
		"3 errors in 1 other item, not printed", text)
}

func TestStoreKeepsWhatTheLinterWarnsAbout(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])

	// A status nobody knows is a warning: the write is stored and counted as before.
	ugly := "---\ntype: Note\ntitle: S\ndescription: S\ngenerated: { by: human:a, at: \"2026-06-20T00:00:00Z\" }\nstatus: nonsense\n---\n# S\n"
	put := e.must(toolMemoryStore, `{"bundle":"ops","path":"notes/ugly","content":`+js(ugly)+`}`)
	assert.Equal(t, true, put["created"])
	assert.Equal(t, map[string]any{"errors": float64(0), "warnings": float64(1)}, put["lint"])

	// A Task the Task model warns about — a status of its own, a priority it does not know — is stored
	// too: no rule of the Task model is an error.
	task := "---\ntype: Task\ntitle: Ship it\nstatus: in_progress\npriority: whenever\n---\n## Goal\nShip.\n"
	items := `[{"path":"tasks/ship","content":` + js(task) + `},{"path":"notes/plain","content":"---\ntype: Note\ntitle: Plain\n---\nPlain.\n"}]`
	list := e.must(toolMemoryStore, `{"bundle":"ops","items":`+items+`}`)
	stored, _ := list["stored"].([]any)
	require.Len(t, stored, 2, "both are stored: a warning costs the write nothing")

	// The same Task with a block that cannot be read is refused, as any concept is.
	bad := strings.Replace(task, "\n---\n", "\n", 1)
	text := e.fails(toolMemoryStore, `{"bundle":"ops","path":"tasks/ship-later","content":`+js(bad)+`}`)
	assert.Contains(t, text, "tasks/ship-later: 1 error of the linter, nothing stored: OKF-E001 line 1:")
}

// TestStoreLintRefusalFitsTheByteBudget: a content with more errors than the budget holds findings
// answers the first findings and counts the rest, and the answer stays within the budget.
func TestStoreLintRefusalFitsTheByteBudget(t *testing.T) {
	f := newFixture(t)
	seedGood(f.endpoint(t, f.plain[tokenWriter]))
	// Eight keys repeated, each sentence naming its key: more than a small budget holds.
	var b strings.Builder
	b.WriteString("---\ntype: Note\n")
	for _, key := range []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf", "hotel"} {
		b.WriteString(key + ": one\n" + key + ": two\n")
	}
	b.WriteString("---\nBody.\n")

	whole := f.endpoint(t, f.plain[tokenWriter]).fails(toolMemoryStore, `{"bundle":"ops","path":"notes/eight","content":`+js(b.String())+`}`)
	assert.Contains(t, whole, "notes/eight: 8 errors of the linter, nothing stored: ")
	assert.Contains(t, whole, "OKF-E002 line 4: the frontmatter repeats the key \"alpha\"")
	assert.Contains(t, whole, "OKF-E002 line 18: the frontmatter repeats the key \"hotel\"")
	assert.NotContains(t, whole, "more)", "the default budget holds every finding")

	const budget = 1024
	f.srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: budget})
	cut := f.endpoint(t, f.plain[tokenWriter]).fails(toolMemoryStore, `{"bundle":"ops","path":"notes/eight","content":`+js(b.String())+`}`)
	assert.Contains(t, cut, "notes/eight: 8 errors of the linter, nothing stored: OKF-E002 line 4: the frontmatter repeats the key \"alpha\"")
	assert.Lessf(t, strings.Count(cut, "OKF-E002"), 8, "the first findings alone: %s", cut)
	assert.Regexp(t, ` \(and [1-7] more\)$`, cut)
	assert.LessOrEqual(t, jsonBytes(invalid("memory_store", "%s", cut)), budget, "the answer is within the budget")
}

// A frontmatter that does not parse says why at the door of a store: the linter's refusal carries the
// parser's problem beside the file's line — the service's own error, with the advice after the one of a
// colon-space, is read where a write skips that check. No answer carries a value of the file: the
// parser's message that quotes an anchor is read by okf.YAMLReason alone.
func TestStoreSaysWhyAFrontmatterDoesNotParse(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	seedGood(e)

	colon := "---\ntype: Note\ntitle: one: two\n---\n\nBody.\n"
	text := e.fails(toolMemoryStore, `{"bundle":"ops","path":"notes/colon","content":`+js(colon)+`}`)
	assert.Equal(t, "Error: memory_store: notes/colon: 1 error of the linter, nothing stored: "+
		"OKF-E001 line 3: the frontmatter does not parse as YAML (§4): "+okf.YAMLProblemMappingValues, text)

	list := "---\ntype: Note\n[a, b]: 1\n---\n\nBody.\n"
	text = e.fails(toolMemoryStore, `{"bundle":"ops","path":"notes/list","content":`+js(list)+`}`)
	assert.Equal(t, "Error: memory_store: notes/list: 1 error of the linter, nothing stored: "+
		"OKF-E001 line 3: the frontmatter does not parse as YAML (§4): a key of the block is a list or a block, not the one line a key is written as", text)

	anchor := "---\ntype: Note\ntags: *v4lue-th4t-must-n0t-sh0w\n---\n\nBody.\n"
	text = e.fails(toolMemoryStore, `{"bundle":"ops","path":"notes/anchor","content":`+js(anchor)+`}`)
	assert.Equal(t, "Error: memory_store: notes/anchor: 1 error of the linter, nothing stored: "+
		"OKF-E001 line 1: the frontmatter does not parse as YAML (§4)", text)
}
