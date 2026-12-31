package mcp

import (
	"slices"
	"strings"
	"testing"
	"time"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The fitting of a review's answer, with no server: the answer is built as the handler builds it and
// fitted by the handler's own two steps.

// longPaths is four candidates' paths, 497, 300, 7 and 497 bytes long: a page whose prefixes are not
// ordered by their size — the cursor of a prefix holds its last path.
var longPaths = []string{
	"notes/" + strings.Repeat("a", 491),
	"notes/" + strings.Repeat("b", 294),
	"notes/c",
	"notes/" + strings.Repeat("d", 491),
}

// longReview is the four as an island's review, a page of one window.
func longReview(t *testing.T) (*service.Review, *healthInput, reviewWindow) {
	t.Helper()
	rev := &service.Review{Total: 4, ByReason: map[service.ReviewReason]int{"island": 4}, Candidates: []service.ReviewCandidate{}}
	for _, p := range longPaths {
		rev.Candidates = append(rev.Candidates, service.ReviewCandidate{Path: p, Type: "Note", Status: "stable", Version: 1,
			Reasons: []service.ReviewFinding{{Rule: "CAPSA-I015"}}})
	}
	in := &healthInput{Bundle: "ops", Review: "island", Limit: 100}
	return rev, in, reviewWindowOf(in, rev, nil)
}

// A page is fitted by the size of the answer it encodes. The cursor holds the last path kept, so a
// longer prefix can be the shorter answer: a search that takes the answer for growing with the row
// count finds one and two candidates over the budget, skips the three that fit, and refuses the page.
func TestHealthReviewFitsByTheEncodedAnswer(t *testing.T) {
	rev, in, w := longReview(t)
	page := func(n int) *healthOutput {
		figures := okf.HygieneSummary{Bundle: "ops"}
		bare := service.Hygiene{HygieneSummary: figures}
		o := &healthOutput{Hygiene: hygieneViewOf(&bare, true),
			Review: reviewPageOf(rev, w.rows[:n], true, in)}
		o.fitSummary(New(nil, &Options{Version: testVersion, MaxResultBytes: 1}))
		return o
	}
	sizes := make([]int, 5)
	for n := range 5 {
		sizes[n] = jsonBytes(page(n))
	}
	// The premise: the three candidates are the smallest answer that holds any, and the one and the
	// two beside them are over a budget the three fits.
	for _, n := range []int{1, 2, 4} {
		require.Greater(t, sizes[n], sizes[3], "the prefix of %d is larger than the prefix of 3", n)
	}
	s := New(nil, &Options{Version: testVersion, MaxResultBytes: sizes[3]})

	out := page(4)
	require.Nil(t, out.fitReview(s, rev, in, w), "the page is never refused where three candidates fit")
	paths := make([]string, len(out.Review.Candidates))
	for i, c := range out.Review.Candidates {
		paths[i] = c.Path
	}
	assert.Equal(t, longPaths[:3], paths, "the page keeps what fits: the most candidates the budget holds")
	assert.LessOrEqual(t, jsonBytes(out), sizes[3])
	at, err := decodeCursor(out.Review.NextCursor)
	require.NoError(t, err)
	assert.Equal(t, longPaths[2], at.After, "the cursor is the one made for the prefix kept")

	// A budget that holds the one and not the three keeps the three: the most candidates, by the
	// size of each answer and not by the count.
	wider := New(nil, &Options{Version: testVersion, MaxResultBytes: sizes[1]})
	out = page(4)
	require.Nil(t, out.fitReview(wider, rev, in, w))
	require.Len(t, out.Review.Candidates, 3)
	assert.LessOrEqual(t, jsonBytes(out), sizes[1])
}

// rowedSummary is a bundle's summary with rows in each of its five tables.
func rowedSummary() *service.Hygiene {
	groups := func(keys ...string) []okf.HygieneGroup {
		rows := make([]okf.HygieneGroup, len(keys))
		for i, k := range keys {
			rows[i] = okf.HygieneGroup{Key: k, Concepts: i + 1, Islands: i}
		}
		return rows
	}
	keys := make([]okf.HygieneKey, 6)
	wanted := make([]okf.MissingTarget, 5)
	for i := range keys {
		keys[i] = okf.HygieneKey{Key: "x-team-key-" + strings.Repeat("k", i), Concepts: i + 1}
	}
	for i := range wanted {
		wanted[i] = okf.MissingTarget{Target: "services/gone-" + strings.Repeat("g", i), References: i + 1}
	}
	summary := okf.HygieneSummary{Bundle: "ops", Concepts: 40, Current: 36, Islands: 4, DanglingLinks: 9, MissingTargets: 9,
		MostWanted: wanted, Keys: keys, ByFolder: groups("services", "run", "notes", "tasks", "old", "glossary"),
		ByType: groups("Service", "How-to", "Note", "Task", "Term", "Playbook"), ByWriter: groups("agent:a", "agent:b", "human:c", "cli:import", "agent:d", "agent:e")}
	return &service.Hygiene{HygieneSummary: summary}
}

// An answer is never left over the budget by the way it says a row went: `truncated` and `rest_in` are
// measured with the rows that stay, and a review's answer is checked against the budget with no
// candidate in it — a page that fits is a success, and one whose figures alone do not fit is refused.
func TestHealthSummaryCountsItsOwnRestIn(t *testing.T) {
	empty := func() *reviewPage {
		return &reviewPage{Total: 0, ByReason: map[service.ReviewReason]int{"stale": 0}, Candidates: []service.ReviewCandidate{}}
	}
	// The answer with every row gone and its rest_in said: its size is the budget.
	probe := &healthOutput{Hygiene: hygieneViewOf(rowedSummary(), true), Review: empty()}
	probe.fitSummary(New(nil, &Options{Version: testVersion, MaxResultBytes: 1}))
	require.True(t, probe.Truncated)
	full := jsonBytes(probe)

	rev := &service.Review{Total: 0, ByReason: map[service.ReviewReason]int{"stale": 0}, Candidates: []service.ReviewCandidate{}}
	in := &healthInput{Bundle: "ops", Review: "stale", Limit: 100}
	s := New(nil, &Options{Version: testVersion, MaxResultBytes: full})
	out := &healthOutput{Hygiene: hygieneViewOf(rowedSummary(), true), Review: empty()}
	out.fitSummary(s)
	assert.Nil(t, out.fitReview(s, rev, in, reviewWindowOf(in, rev, nil)), "a fitting page with no candidate is a success")
	assert.True(t, out.Truncated, "rows went to make room")
	assert.Equal(t, healthRestConsole, out.RestIn)
	assert.LessOrEqual(t, jsonBytes(out), full, "the answer with its rest_in is within the budget")

	// The figures alone under a budget that holds them not: an error naming the budget, never an
	// answer over it.
	tiny := New(nil, &Options{Version: testVersion, MaxResultBytes: full - 1})
	out = &healthOutput{Hygiene: hygieneViewOf(rowedSummary(), true), Review: empty()}
	out.fitSummary(tiny)
	res := out.fitReview(tiny, rev, in, reviewWindowOf(in, rev, nil))
	require.NotNil(t, res)
	assert.Contains(t, res.Content[0].(*gomcp.TextContent).Text, "cannot hold the review's figures beside the summary; raise CAPSA_MCP_MAX_RESULT_BYTES")
}

// The lines of the answers' bytes fit the byte budget with everything the answer carries — the bundles kept and
// the fields of the truncation among them: eight lines are a ceiling, and where the budget holds fewer, fewer
// stay — the first ones — and more_tools says so. With the test server: the lines are the journal's, folded.
func TestHealthFitsTheLinesOfTheBytesToTheBudget(t *testing.T) {
	const budget = 800 // the eight lines are about 870 bytes: the budget holds fewer than the ceiling
	f := newFixture(t)
	f.srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: budget})
	e := f.endpoint(t, f.plain[tokenReader])
	tools := []string{"memory_attach", "memory_changes", "memory_context", "memory_deprecate", "memory_edit", "memory_file",
		"memory_get", "memory_health", "memory_links", "memory_list", "memory_merge", "memory_move"}
	written := time.Now().Add(-2 * time.Hour)
	for _, name := range tools {
		f.svc.Journal(t.Context(), &store.JournalEntry{At: written, TokenID: "tok-1", Actor: "agent", Kind: store.JournalTool,
			Name: name, Status: store.JournalAnswered, Ms: 3, Bytes: 3_000_000})
	}
	got := e.must(toolMemoryHealth, "{}")
	assert.LessOrEqual(t, len(compact(t, got)), budget, "the whole answer is within the budget, the fields of the truncation among it")
	assert.Equal(t, true, got["more_tools"], "twelve tools answered: lines went beyond those kept")
	lines, ok := got["bytes"].([]any)
	require.True(t, ok, "the lines that fit stay")
	assert.NotEmpty(t, lines)
	assert.Less(t, len(lines), len(tools))
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		kept = append(kept, line.(map[string]any)["tool"].(string))
	}
	slices.Sort(tools) // an equal week: the lines stand by the tool's name
	assert.Equal(t, tools[:len(lines)], kept, "the first ones by name")
}

// The fix of a mechanical reason over the door: a dry run answers the edits and writes nothing; an apply without
// confirm is refused, by a read token refused, and with confirm by a writer writes; a reason with no fix behind it and
// the cursor are refused.
func TestHealthFixOverTheDoor(t *testing.T) {
	f := newFixture(t)
	f.put(t, "ops", "archive/old", "---\ntype: Note\ntitle: Old\nstatus: deprecated\nsuperseded_by: ../notes/new.md\n---\nold\n")
	f.put(t, "ops", "notes/new", "---\ntype: Note\ntitle: New\n---\nnew\n")
	f.put(t, "ops", "notes/a", "---\ntype: Note\ntitle: A\n---\nSee [old](../archive/old.md).\n")
	f.put(t, "ops", "notes/b", "---\ntype: Note\ntitle: B\n---\nSee [gone](gone.md) and [old](../archive/old.md).\n")
	reader := f.endpoint(t, f.plain[tokenReader])
	writer := f.endpoint(t, f.plain[tokenWriter])

	plan := reader.must(toolMemoryHealth, `{"bundle":"ops","review":"links_to_deprecated","fix":"dry-run"}`)
	fix, ok := plan["fix"].(map[string]any)
	require.True(t, ok, "the answer carries the fix: %v", plan)
	assert.Equal(t, false, fix["applied"])
	assert.Equal(t, float64(2), fix["total"])
	rows, _ := fix["rows"].([]any)
	require.Len(t, rows, 2)
	first, _ := rows[0].(map[string]any)
	assert.Equal(t, "notes/a", first["path"])
	assert.Equal(t, float64(1), first["version"])
	assert.Equal(t, []any{map[string]any{"find": "[old](../archive/old.md)", "replace_with": "[old](../archive/../notes/new.md)"}}, first["edits"])
	assert.Contains(t, reader.fails(toolMemoryHealth, `{"bundle":"ops","review":"links_to_deprecated","fix":"apply","confirm":true}`), "write", "a read token's apply is refused")

	changed := reader.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a"}`)
	assert.Contains(t, changed["content"], "../archive/old.md", "the dry run wrote nothing")
	assert.Contains(t, writer.fails(toolMemoryHealth, `{"bundle":"ops","review":"links_to_deprecated","fix":"apply"}`), "confirm", "an apply needs confirm")
	assert.Contains(t, writer.fails(toolMemoryHealth, `{"bundle":"ops","review":"island","fix":"dry-run"}`), "links_to_deprecated", "a fix is of a mechanical reason")
	assert.Contains(t, writer.fails(toolMemoryHealth, `{"bundle":"ops","review":"links_to_deprecated","fix":"dry-run","cursor":"x"}`), "cursor")
	assert.Contains(t, writer.fails(toolMemoryHealth, `{"bundle":"ops","review":"links_to_deprecated","fix":"maybe"}`), "dry-run")

	done := writer.must(toolMemoryHealth, `{"bundle":"ops","review":"links_to_deprecated","fix":"apply","confirm":true}`)
	fix, _ = done["fix"].(map[string]any)
	assert.Equal(t, true, fix["applied"])
	rows, _ = fix["rows"].([]any)
	require.Len(t, rows, 2)
	first, _ = rows[0].(map[string]any)
	assert.Equal(t, float64(2), first["version"])
	assert.Equal(t, true, first["written"])
	kept := writer.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a"}`)
	assert.Contains(t, kept["content"], "[old](../archive/../notes/new.md)")

	dropped := writer.must(toolMemoryHealth, `{"bundle":"ops","review":"dangling_link","fix":"apply","confirm":true}`)
	fix, _ = dropped["fix"].(map[string]any)
	rows, _ = fix["rows"].([]any)
	require.Len(t, rows, 1, "the link to the deprecated one is gone; the dangling one leaves")
	kept = writer.must(toolMemoryGet, `{"bundle":"ops","path":"notes/b"}`)
	assert.Contains(t, kept["content"], "See gone and [old](../archive/../notes/new.md).")
}
