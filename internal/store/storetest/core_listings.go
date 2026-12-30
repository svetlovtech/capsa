package storetest

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// listingPage is the width of a page the store reads a listing with: here it is a limit like any other.
const listingPage = 500

// skillType is the type a Skill concept keeps in a store that has one: the
// feature left capsa, and the stored type is an ordinary one — a listing by
// type finds it like any other.
const skillType = "Skill"

func listed(rows []store.ConceptSummary) []string {
	if len(rows) == 0 {
		return nil
	}
	out := make([]string, len(rows))
	for i := range rows {
		out[i] = rows[i].Path
	}
	return out
}

func typedPaths(rows []store.TypedConcept) []string {
	if len(rows) == 0 {
		return nil
	}
	out := make([]string, len(rows))
	for i := range rows {
		out[i] = rows[i].Path
	}
	return out
}

// A listing is a keyset on the key, `slug + "/" + path`: a page of limit rows
// after the cursor, a limit of zero everything, the cursor past the end an
// empty page — although the server's walk then goes on into the next bundle's
// rows, which the cut at the bundle's prefix drops.
//
//nolint:thelper // a test lifted as it was, run as the body of its own subtest
func listConceptsPageIsAKeysetOnTheKey(t *testing.T, newStore factory) {
	r := newStore(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	seedBundle(t, r, "zz") // its rows are what a page past kb's end walks into
	for _, p := range []string{pathA1, pathA2, pathA3, pathA4, pathA5} {
		seedFull(t, r, kb, &conceptSpec{path: p, typ: typeNote, title: p, description: "note " + p, content: "body " + p, version: 3})
	}

	page, err := r.ListConceptsPage(ctx, "kb", "", "", nil, 2, false)
	require.NoError(t, err)
	require.Len(t, page, 2)
	assert.Equal(t, []string{pathA1, pathA2}, listed(page))
	assert.Equal(t, store.ConceptSummary{BundleID: kb.ID, Path: pathA1, Type: typeNote, Title: pathA1, Description: "note a/1",
		Status: okf.StatusStable, Version: 3, UpdatedAt: page[0].UpdatedAt, BodyHead: "body " + pathA1, Bytes: len("body " + pathA1)}, page[0],
		"the bundle's uuid is the concept's own property, and the head is the row's: the body as the seed stores it")
	assert.False(t, page[0].UpdatedAt.IsZero(), "the write's time")

	for _, tc := range []struct {
		prefix, after string
		limit         int
		want          []string
	}{
		{"", pathA2, 2, []string{pathA3, pathA4}},
		{"", pathA4, 2, []string{pathA5}},
		{"", pathA5, 2, nil}, // a cursor past the end is an empty page
		{"a/", pathA1, 10, []string{pathA2, pathA3, pathA4, pathA5}},
	} {
		page, err = r.ListConceptsPage(ctx, "kb", tc.prefix, tc.after, nil, tc.limit, false)
		require.NoError(t, err, tc.after)
		assert.Equal(t, tc.want, listed(page), "after %q, prefix %q", tc.after, tc.prefix)
	}

	all, err := r.ListConcepts(ctx, "kb", "", false)
	require.NoError(t, err)
	assert.Equal(t, []string{pathA1, pathA2, pathA3, pathA4, pathA5}, listed(all), "ListConcepts is the whole bundle")
	page, err = r.ListConceptsPage(ctx, "kb", "", "", nil, 0, false)
	require.NoError(t, err)
	assert.Len(t, page, 5, "a limit of zero is no limit")
	assert.Empty(t, mustList(t, r, pathNowhere, ""), "an unknown bundle lists nothing")
}

func mustList(t *testing.T, r store.Store, slug, prefix string) []store.ConceptSummary {
	t.Helper()
	rows, err := r.ListConcepts(t.Context(), slug, prefix, false)
	require.NoError(t, err)
	return rows
}

// A listing shows current knowledge only — draft and stable — unless it is
// asked for the rest; the order is the engine's byte order, case-sensitive;
// and a path prefix is a raw string prefix that keeps the concept whose path
// is the prefix itself, which sorts before the exclusive bound.
//
//nolint:thelper // a test lifted as it was, run as the body of its own subtest
func listConceptsShowCurrentKnowledgeInByteOrder(t *testing.T, newStore factory) {
	r := newStore(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	specs := []conceptSpec{
		{path: pathZeta, status: okf.StatusDraft}, {path: pathAdam, status: okf.StatusDraft},
		{path: pathNotesDep, status: okf.StatusStable}, {path: pathNotesDeployX, status: okf.StatusDraft}, {path: pathNotesDepY, status: okf.StatusStable},
		{path: pathOld, status: okf.StatusDeprecated},
	}
	for i := range specs {
		seedFull(t, r, kb, &specs[i])
	}
	rows, err := r.ListConcepts(ctx, "kb", "", false)
	require.NoError(t, err)
	assert.Equal(t, []string{pathZeta, pathAdam, pathNotesDep, pathNotesDepY, pathNotesDeployX}, listed(rows), "byte order: no collation, and a deprecated concept is left out")
	rows, err = r.ListConcepts(ctx, "kb", "", true)
	require.NoError(t, err)
	assert.Equal(t, []string{pathZeta, pathAdam, pathNotesDep, pathNotesDepY, pathNotesDeployX, pathOld}, listed(rows), "asked for, the deprecated one is back")

	assert.Equal(t, []string{pathNotesDep, pathNotesDepY, pathNotesDeployX}, listed(mustList(t, r, "kb", pathNotesDep)), "a raw string prefix, as LIKE was — and the prefix itself first")
	rows, err = r.ListConceptsPage(ctx, "kb", pathNotesDep, pathNotesDep, nil, 0, false)
	require.NoError(t, err)
	assert.Equal(t, []string{pathNotesDepY, pathNotesDeployX}, listed(rows))
	rows, err = r.ListConceptsPage(ctx, "kb", pathNotesDep, pathNotesDepY, nil, 0, false)
	require.NoError(t, err)
	assert.Equal(t, []string{pathNotesDeployX}, listed(rows))
	rows, err = r.ListConceptsPage(ctx, "kb", pathNotesDep, "", nil, 1, false)
	require.NoError(t, err)
	assert.Equal(t, []string{pathNotesDep}, listed(rows), "a limit of one is one")
	assert.Empty(t, mustList(t, r, "kb", "notes/deX"), "no such path")
	assert.Empty(t, mustList(t, r, "kb", pathOld), "the row read by its key goes through the page's filters: a deprecated concept is not current")
	rows, err = r.ListConceptsPage(ctx, "kb", pathOld, "", nil, 0, true)
	require.NoError(t, err)
	assert.Equal(t, []string{pathOld}, listed(rows))
}

// A type whose concepts are never current knowledge is left out of the listing's default, whatever status one
// stands at: a Task stored at stable — which an absent status reads as — is not current knowledge, and the
// listing's statuses alone let it through. Asked for the not-current, the listing shows every type — the export
// walks that page. The twin of the Tasks — a Note beside them — is listed, so an answer without a Task is the
// type's doing.
//
//nolint:thelper // a test lifted as it was, run as the body of its own subtest
func aTaskIsLeftOutOfTheDefaultListing(t *testing.T, newStore factory) {
	r := newStore(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	specs := []conceptSpec{
		{path: "tasks/open", typ: okf.TaskType, status: okf.TaskOpen},
		{path: "tasks/stable", typ: okf.TaskType, status: okf.StatusStable},
		{path: "notes/twin", typ: typeNote, status: okf.StatusStable},
		{path: "notes/old", typ: typeNote, status: okf.StatusDeprecated},
	}
	for i := range specs {
		seedFull(t, r, kb, &specs[i])
	}
	rows, err := r.ListConceptsPage(ctx, "kb", "", "", nil, 0, false)
	require.NoError(t, err)
	assert.Equal(t, []string{"notes/twin"}, listed(rows), "the default: the twin alone")
	assert.Empty(t, mustList(t, r, "kb", "tasks/"), "under the Tasks' own prefix too")
	rows, err = r.ListConceptsPage(ctx, "kb", "", "", nil, 0, true)
	require.NoError(t, err)
	assert.Equal(t, []string{"notes/old", "notes/twin", "tasks/open", "tasks/stable"}, listed(rows), "the not-current asked: every type, the export's door")
	typed, err := r.ListConceptsByType(ctx, "kb", okf.TaskType, store.TypedQuery{})
	require.NoError(t, err)
	require.Len(t, typed, 2, "a type named is asked positively")
}

// A listing without a limit of its own reads page after page until the
// bundle ends; with a limit and rows to skip, its pages widen until the
// bundle ends too.
//
//nolint:thelper // a test lifted as it was, run as the body of its own subtest
func listConceptsReadPastOnePage(t *testing.T, newStore factory) {
	r := newStore(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	seedBundle(t, r, "zz")
	seedMany(t, r, kb, 2*listingPage+7, func(i int) string { return fmt.Sprintf("p/%04d", i) })
	seedMany(t, r, kb, 2*listingPage+3, func(i int) string { return fmt.Sprintf("q/%04d", i) })

	all, err := r.ListConcepts(ctx, "kb", "", false)
	require.NoError(t, err)
	require.Len(t, all, 4*listingPage+10)
	assert.Equal(t, "p/0000", all[0].Path)
	assert.Equal(t, "q/1002", all[len(all)-1].Path)
	for prefix, n := range map[string]int{"p/": 2*listingPage + 7, "q/": 2*listingPage + 3} {
		rows, err := r.ListConcepts(ctx, "kb", prefix, false)
		require.NoError(t, err)
		require.Len(t, rows, n, prefix)
		assert.False(t, slices.ContainsFunc(rows, func(c store.ConceptSummary) bool { return !strings.HasPrefix(c.Path, prefix) }), "%s: every row is under the prefix", prefix)
	}
	page, err := r.ListConceptsPage(ctx, "kb", "", "", nil, listingPage, false)
	require.NoError(t, err)
	require.Len(t, page, listingPage)
	assert.Equal(t, "p/0000", page[0].Path)
	assert.Equal(t, "p/0499", page[listingPage-1].Path)

	// One row under the prefix, then a thousand outside it: the pages widen
	// until the bundle ends, and the one row is the answer.
	page, err = r.ListConceptsPage(ctx, "kb", "p/", "p/1005", nil, 5, false)
	require.NoError(t, err)
	assert.Equal(t, []string{"p/1006"}, listed(page))
}

// The listing of one type keeps the task listing's contract: path order,
// every status unless some are named, the prefix and the keyset cursor — and
// a limit of zero or less is every concept of the type.
//
//nolint:thelper // a test lifted as it was, run as the body of its own subtest
func listConceptsByTypeListsEveryStatusOfAType(t *testing.T, newStore factory) {
	r := newStore(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	seedFull(t, r, kb, &conceptSpec{path: pathTasksB, typ: okf.TaskType, status: okf.TaskOpen, title: pathTasksB, version: 2,
		frontmatter: `{"type": "Task", "status": "open"}`, content: "---\ntype: Task\n---\nb\n"})
	a := seedFull(t, r, kb, &conceptSpec{path: pathTasksA, typ: okf.TaskType, status: okf.TaskInProgress, title: pathTasksA, version: 4,
		frontmatter: `{"type": "Task", "status": "in_progress"}`, content: "---\ntype: Task\n---\na\n"})
	seedFull(t, r, kb, &conceptSpec{path: pathTasksC, typ: okf.TaskType, status: okf.TaskDone})
	seedFull(t, r, kb, &conceptSpec{path: pathSkillsX, typ: skillType, title: "deploy", description: "when deploying",
		frontmatter: `{"type": "Skill", "name": "deploy"}`, content: skillContentStub})
	seedFull(t, r, kb, &conceptSpec{path: "notes/playbook", typ: typePlaybook})
	seedFull(t, r, kb, &conceptSpec{path: pathTasks, typ: typeNote, status: okf.StatusDeprecated}) // the prefix itself, of another type
	seedMany(t, r, kb, 60, func(i int) string { return fmt.Sprintf("notes/n%03d", i) })

	tasks, err := r.ListConceptsByType(ctx, "kb", okf.TaskType, store.TypedQuery{})
	require.NoError(t, err)
	require.Len(t, tasks, 3)
	// Seeded through the write, a new task carries the rank the write gives it; stored natively it carries none.
	byID, err := r.GetConcept(ctx, kb.ID, pathTasksA)
	require.NoError(t, err)
	assert.Equal(t, store.TypedConcept{ID: a, Path: pathTasksA, Type: okf.TaskType, Title: pathTasksA, Status: okf.TaskInProgress, Version: 4,
		UpdatedAt: tasks[0].UpdatedAt, Frontmatter: []byte(`{"type": "Task", "status": "in_progress"}`), Rank: byID.Rank}, tasks[0])
	assert.Equal(t, okf.TaskOpen, tasks[1].Status, "tasks/b: every status is listed, not-current ones too")
	// Seeded through the write, the frontmatter is a property that is there, empty: absent is a native seed's alone.
	assert.Empty(t, tasks[2].Frontmatter, "a concept written without a frontmatter lists none")

	tasks, err = r.ListConceptsByType(ctx, "kb", okf.TaskType, store.TypedQuery{Statuses: []string{okf.TaskOpen, okf.StatusStable}})
	require.NoError(t, err)
	assert.Equal(t, []string{pathTasksB}, typedPaths(tasks))
	tasks, err = r.ListConceptsByType(ctx, "kb", okf.TaskType, store.TypedQuery{Prefix: pathTasks, Limit: 2})
	require.NoError(t, err)
	assert.Equal(t, []string{pathTasksA, pathTasksB}, typedPaths(tasks))
	tasks, err = r.ListConceptsByType(ctx, "kb", okf.TaskType, store.TypedQuery{Prefix: pathTasks, Limit: 2, After: pathTasksB})
	require.NoError(t, err)
	assert.Equal(t, []string{pathTasksC}, typedPaths(tasks), "the page after the cursor")
	tasks, err = r.ListConceptsByType(ctx, "kb", okf.TaskType, store.TypedQuery{Limit: -3})
	require.NoError(t, err)
	assert.Len(t, tasks, 3, "a negative limit is every concept of the type")
	tasks, err = r.ListConceptsByType(ctx, "kb", okf.TaskType, store.TypedQuery{Prefix: pathTasks})
	require.NoError(t, err)
	assert.Equal(t, []string{pathTasksA, pathTasksB, pathTasksC}, typedPaths(tasks), "the row whose path is the prefix is read through the type's filter, and left out")
	notes, err := r.ListConceptsByType(ctx, "kb", typeNote, store.TypedQuery{Prefix: pathTasks})
	require.NoError(t, err)
	assert.Equal(t, []string{pathTasks}, typedPaths(notes), "and kept for its own type, whatever its status")

	// A stored Skill concept is listed by its type like any other.
	stored, err := r.ListConceptsByType(ctx, "kb", skillType, store.TypedQuery{})
	require.NoError(t, err)
	require.Len(t, stored, 1)
	assert.Equal(t, "deploy", stored[0].Title)
	assert.Equal(t, "when deploying", stored[0].Description)
	assert.JSONEq(t, `{"type": "Skill", "name": "deploy"}`, string(stored[0].Frontmatter))
	allNotes, err := r.ListConceptsByType(ctx, "kb", typeNote, store.TypedQuery{})
	require.NoError(t, err)
	assert.Len(t, allNotes, 61, "no default of 50: a listing that asks for nothing gets every concept")
	playbooks, err := r.ListConceptsByType(ctx, "kb", typePlaybook, store.TypedQuery{})
	require.NoError(t, err)
	assert.Equal(t, []string{"notes/playbook"}, typedPaths(playbooks), "and only the type asked for")
	ghosts, err := r.ListConceptsByType(ctx, "kb", "Ghost", store.TypedQuery{})
	require.NoError(t, err)
	assert.Empty(t, ghosts)
}

// The whole files of a bundle — every type, every status, in path order —
// are what the service parses the links from.
//
//nolint:thelper // a test lifted as it was, run as the body of its own subtest
func listConceptContents(t *testing.T, newStore factory) {
	r := newStore(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	seedBundle(t, r, "zz")
	seedFull(t, r, kb, &conceptSpec{path: pathSkillsX, typ: skillType, status: okf.StatusDeprecated, content: skillContentStub})
	a := seedFull(t, r, kb, &conceptSpec{path: "a", typ: typeNote, content: "---\ntype: Note\n---\na\n"})
	seedFull(t, r, kb, &conceptSpec{path: pathTasksT, typ: okf.TaskType, status: okf.TaskDone, content: "---\ntype: Task\n---\nt\n"})
	seedFull(t, r, kb, &conceptSpec{path: "skills/y", typ: skillType, content: "---\ntype: Skill\n---\ny\n"})

	files, err := r.ListConceptContents(ctx, "kb")
	require.NoError(t, err)
	require.Len(t, files, 4)
	assert.Equal(t, []string{"a", pathSkillsX, "skills/y", pathTasksT}, func() []string {
		out := make([]string, len(files))
		for i := range files {
			out[i] = files[i].Path
		}
		return out
	}(), "every type and every status, in path order")
	assert.Equal(t, store.ConceptContent{ID: a, Path: "a", Content: "---\ntype: Note\n---\na\n", Version: 1},
		store.ConceptContent{ID: files[0].ID, Path: files[0].Path, Content: files[0].Content, Version: files[0].Version},
		"the whole file, as stored")
	assert.False(t, files[0].UpdatedAt.IsZero(), "and its version and its last write, as the listing reads them")
	assert.Equal(t, "---\ntype: Task\n---\nt\n", files[3].Content)
}
