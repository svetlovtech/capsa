package service

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The context of a claim, as a bundle written for it: a task whose title is worded like three
// concepts and unlike three others, another task worded the same way (never answered: a Task is not
// current knowledge), and two dependencies — one done, one waiting.
const (
	contextSlug  = "kb"
	contextTitle = "Deploy the payment service with ansible"
	contextTask  = "tasks/deploy-payment"
)

// contextNotes are the three concepts written like the task's title.
var contextNotes = map[string]string{
	"notes/deploy.md":  "---\ntype: Note\ntitle: Deploy with ansible\n---\nThe deploy goes through ansible.",
	"notes/payment.md": "---\ntype: Note\ntitle: The payment service\n---\nThe payment service answers in a second.",
	"notes/ansible.md": "---\ntype: Note\ntitle: Ansible playbooks\n---\nAnsible playbooks deploy each service.",
}

// contextFar are three concepts sharing no word with it — `the` and `with`
// included, which the word search matches whole.
var contextFar = map[string]string{
	"notes/bread.md": "---\ntype: Note\ntitle: Sourdough at home\n---\nFeed a starter every morning.",
	"notes/sea.md":   "---\ntype: Note\ntitle: Sailing at night\n---\nStars show which way is north.",
	"notes/tax.md":   "---\ntype: Note\ntitle: Tax forms in spring\n---\nFile before April ends.",
}

// seedContext stores the six concepts and the task worded like the near three.
func seedContext(t *testing.T, svc *Service) {
	t.Helper()
	writer := token(t, svc, store.ScopeWrite)
	for _, m := range []map[string]string{contextNotes, contextFar} {
		for path, content := range m {
			_, _, err := svc.PutConcept(t.Context(), writer, contextSlug, path, content)
			require.NoError(t, err)
		}
	}
	_, err := svc.TaskCreate(t.Context(), writer, contextSlug, TaskInput{Path: contextTask, Title: contextTitle, Body: "## Work\n\ndo it"})
	require.NoError(t, err)
	_, err = svc.TaskCreate(t.Context(), writer, contextSlug, TaskInput{Path: "tasks/deploy-payment-again", Title: contextTitle, Body: "## Work\n\nagain"})
	require.NoError(t, err)
}

// storedPaths are a bundle's paths as the search answers them: sorted, without the file's suffix.
func storedPaths(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for p := range m {
		out = append(out, strings.TrimSuffix(p, ".md"))
	}
	slices.Sort(out)
	return out
}

// paths are the hits' paths, in their order.
func paths(hits []Hit) []string {
	out := make([]string, 0, len(hits))
	for i := range hits {
		out = append(out, hits[i].Path)
	}
	return out
}

// nearestFirst holds the context's related list to the bundle's shape: the three concepts written
// like the title come first — nearest first — and nothing after them is a task or the task itself.
func nearestFirst(t *testing.T, hits []Hit) {
	t.Helper()
	got := paths(hits)
	require.NotEmpty(t, got)
	first := slices.Clone(got[:min(3, len(got))])
	slices.Sort(first)
	assert.Equal(t, storedPaths(contextNotes), first, "the three written like the title come first")
	for i := range hits {
		assert.Equal(t, contextSlug, hits[i].Bundle)
		assert.NotEqual(t, okf.TaskType, hits[i].Type, "%s: never a task", hits[i].Path)
		assert.NotEqual(t, contextTask, hits[i].Path, "never the task itself")
	}
}

// The context answers the concepts nearest to the task's title — one search by the title alone,
// without the reranker — and its dependencies as the listing shows them; the query log holds no row of it.
func TestTaskContextAnswersTheNearestConceptsAndTheDependencies(t *testing.T) {
	rr := &fakeReranker{order: []int{0}}
	svc, _ := newService(t, embedtest.NewFake(store.VectorDim))
	// A service built by hand has the two switches off: both are on here, as a configuration
	// makes them for a reranker set over the vectors.
	svc.search.reranker = rr
	svc.search.rerankWords, svc.search.rerankVector = true, true
	seedContext(t, svc)
	writer := token(t, svc, store.ScopeWrite)
	reader := token(t, svc, store.ScopeRead)

	// Two dependencies: one done, one waiting.
	for _, p := range []string{"tasks/first", "tasks/second"} {
		_, err := svc.TaskCreate(t.Context(), writer, contextSlug, TaskInput{Path: p, Title: "a step " + p, Body: "## Work\n\ndo it"})
		require.NoError(t, err)
	}
	_, err := svc.ClaimTask(t.Context(), writer, contextSlug, "tasks/first", "")
	require.NoError(t, err)
	_, err = svc.CompleteTask(t.Context(), writer, contextSlug, "tasks/first")
	require.NoError(t, err)
	_, err = svc.TaskCreate(t.Context(), writer, contextSlug, TaskInput{Path: "tasks/waiting", Title: contextTitle, Body: "## Work\n\ndo it",
		DependsOn: []string{"tasks/first", "tasks/second"}})
	require.NoError(t, err)

	// A search of the agent's own is logged — the log is what it measures —
	// and goes through the reranker configured here.
	before, err := svc.RecentQueries(t.Context(), 10)
	require.NoError(t, err)
	_, err = svc.Search(t.Context(), reader, &Query{Text: contextTitle, Bundle: contextSlug, Limit: 5})
	require.NoError(t, err)
	require.Positive(t, rr.seen, "the reranker is configured: an agent's search goes through it")
	seen := rr.seen

	got, err := svc.TaskContext(t.Context(), reader, contextSlug, "tasks/waiting")
	require.NoError(t, err)
	assert.Equal(t, ModeHybrid, got.Mode, "no reranker on this path")
	assert.Equal(t, seen, rr.seen, "the reranker saw nothing of the context's search")
	assert.Empty(t, got.Fallback)
	require.Len(t, got.Related, taskContextHits, "the nearest five, and no more")
	nearestFirst(t, got.Related)

	require.Len(t, got.DependsOn, 2)
	assert.Equal(t, "tasks/first", got.DependsOn[0].Path)
	assert.Equal(t, "a step tasks/first", got.DependsOn[0].Title)
	assert.Equal(t, okf.TaskDone, got.DependsOn[0].Status)
	assert.False(t, got.DependsOn[0].Ready, "a done task is not handed out again")
	assert.Equal(t, "tasks/second", got.DependsOn[1].Path)
	assert.Equal(t, okf.TaskOpen, got.DependsOn[1].Status)
	assert.True(t, got.DependsOn[1].Ready)
	require.Len(t, got.BlockedBy, 1)
	assert.Equal(t, "tasks/second", got.BlockedBy[0].Path)

	// A task with no dependency answers two empty lists.
	got, err = svc.TaskContext(t.Context(), reader, contextSlug, contextTask)
	require.NoError(t, err)
	assert.Empty(t, got.DependsOn)
	assert.Empty(t, got.BlockedBy)

	after, err := svc.RecentQueries(t.Context(), 10)
	require.NoError(t, err)
	assert.Len(t, after, len(before)+1, "the context's searches write no row: only the agent's own")
}

// Without an embeddings provider the word search answers, and the reason says so; a task without a
// title answers no concept, with the reason; a token restricted to another bundle meets the bundle as
// unknown; an unknown task is not found, and a concept that is not a task is refused.
func TestTaskContextWithoutProviderTitleOrBundle(t *testing.T) {
	f := newServiceFixtureIn(t, contextSlug, Config{})
	seedContext(t, f.svc)
	writer := token(t, f.svc, store.ScopeWrite)
	reader := token(t, f.svc, store.ScopeRead)

	got, err := f.svc.TaskContext(t.Context(), reader, contextSlug, contextTask)
	require.NoError(t, err)
	assert.Equal(t, modeFTS, got.Mode)
	assert.Equal(t, "no embedding provider configured", got.Fallback)
	assert.Equal(t, storedPaths(contextNotes), paths(got.Related), "found by the words whole: the three written like it, and no task")
	assert.Empty(t, got.DependsOn)
	assert.Empty(t, got.BlockedBy)

	// A title is stored by the write from the frontmatter; the one read here is blanked by a statement
	// of the fixture's — the kind the store has no way of its own to make — as the context must answer a task written so.
	_, err = f.db.ExecContext(t.Context(), `UPDATE concepts SET data = data || '{"title":""}' WHERE key = $1`,
		contextSlug+"/"+contextTask)
	require.NoError(t, err)
	got, err = f.svc.TaskContext(t.Context(), reader, contextSlug, contextTask)
	require.NoError(t, err)
	assert.Empty(t, got.Mode)
	assert.Equal(t, noTitleReason, got.Fallback)
	assert.Empty(t, got.Related)

	// A token restricted to another bundle.
	_, _, err = f.svc.PutConcept(t.Context(), writer, "another", "notes/one", "---\ntype: Note\ntitle: Elsewhere\n---\nAnother bundle.")
	require.NoError(t, err)
	_, stranger, err := f.svc.tokens.CreateToken(t.Context(), "agent", "another-bundle", []string{store.ScopeRead}, []string{"another"})
	require.NoError(t, err)
	_, err = f.svc.TaskContext(t.Context(), stranger, contextSlug, contextTask)
	require.ErrorIs(t, err, ErrNoBundle, "a foreign bundle answers as an unknown one")
	_, err = f.svc.TaskContext(t.Context(), stranger, "another", "notes/one")
	require.ErrorIs(t, err, ErrNotATask, "the token's own bundle is read")

	_, err = f.svc.TaskContext(t.Context(), reader, contextSlug, "tasks/nobody")
	require.ErrorIs(t, err, store.ErrNotFound)

	_, err = f.svc.TaskContext(t.Context(), reader, contextSlug, "notes/deploy")
	require.ErrorIs(t, err, ErrNotATask)
}

// An unlogged search records no use: no row of the query log. A search of
// the agent's own still writes one.
func TestUnloggedSearchWritesNoRow(t *testing.T) {
	svc, _ := newService(t, embedtest.NewFake(store.VectorDim))
	seedContext(t, svc)
	reader := token(t, svc, store.ScopeRead)
	q := &Query{Text: contextTitle, Bundle: contextSlug, Limit: 5, Unlogged: true}
	for range 3 {
		_, err := svc.Search(t.Context(), reader, q)
		require.NoError(t, err)
	}
	rows, err := svc.RecentQueries(t.Context(), 10)
	require.NoError(t, err)
	assert.Empty(t, rows, "an unlogged search leaves the log alone")

	q.Unlogged = false
	_, err = svc.Search(t.Context(), reader, q)
	require.NoError(t, err)
	rows, err = svc.RecentQueries(t.Context(), 10)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, contextTitle, rows[0].Query, "the row is the agent's search")
	assert.Equal(t, "memory_search", rows[0].Tool)
}
