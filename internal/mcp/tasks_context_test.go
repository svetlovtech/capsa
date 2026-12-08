package mcp

import (
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

// The context of a claim as task_claim answers it, on the bundle the
// service's test of TaskContext reads: a task whose title is worded like
// three concepts and unlike three others, and another task worded the same
// way — never answered: a Task is not current knowledge.
const (
	claimContextSlug  = "kb"
	claimContextTitle = "Deploy the payment service with ansible"
	claimContextTask  = "tasks/deploy-payment"
)

var claimContextNear = map[string]string{
	"notes/deploy.md":  "---\ntype: Note\ntitle: Deploy with ansible\n---\nThe deploy goes through ansible.",
	"notes/payment.md": "---\ntype: Note\ntitle: The payment service\n---\nThe payment service answers in a second.",
	"notes/ansible.md": "---\ntype: Note\ntitle: Ansible playbooks\n---\nAnsible playbooks deploy each service.",
}

var claimContextFar = map[string]string{
	"notes/bread.md": "---\ntype: Note\ntitle: Sourdough at home\n---\nFeed a starter every morning.",
	"notes/sea.md":   "---\ntype: Note\ntitle: Sailing at night\n---\nStars show which way is north.",
	"notes/tax.md":   "---\ntype: Note\ntitle: Tax forms in spring\n---\nFile before April ends.",
}

// claimContextNearPaths are the three concepts written like the title, in
// the order a listing answers them.
var claimContextNearPaths = []string{"notes/ansible", "notes/deploy", "notes/payment"}

// seedClaimContext stores the six concepts and the two tasks worded like
// the near three, and answers the token that wrote them.
func seedClaimContext(t *testing.T, f *fixture) *store.Token {
	t.Helper()
	for _, m := range []map[string]string{claimContextNear, claimContextFar} {
		for path, content := range m {
			f.put(t, claimContextSlug, path, content)
		}
	}
	writer := f.token(t, tokenWriter)
	for _, path := range []string{claimContextTask, "tasks/deploy-payment-again"} {
		_, err := f.svc.TaskCreate(t.Context(), writer, claimContextSlug, service.TaskInput{Path: path, Title: claimContextTitle, Body: "## Work\n\ndo it"})
		require.NoError(t, err)
	}
	return writer
}

// doneTask creates a task and completes it, so a task that depends on it
// is ready.
func doneTask(t *testing.T, f *fixture, writer *store.Token, path, title string) {
	t.Helper()
	_, err := f.svc.TaskCreate(t.Context(), writer, claimContextSlug, service.TaskInput{Path: path, Title: title, Body: "## Work\n\ndo it"})
	require.NoError(t, err)
	_, err = f.svc.ClaimTask(t.Context(), writer, claimContextSlug, path, "")
	require.NoError(t, err)
	_, err = f.svc.CompleteTask(t.Context(), writer, claimContextSlug, path, "")
	require.NoError(t, err)
}

// contextRows reads one of a context's lists as the client does.
func contextRows(t *testing.T, ctx map[string]any, key string) []map[string]any {
	t.Helper()
	list, ok := ctx[key].([]any)
	require.True(t, ok, "%s is a list", key)
	out := make([]map[string]any, 0, len(list))
	for _, row := range list {
		m, ok := row.(map[string]any)
		require.True(t, ok, "%s holds objects", key)
		out = append(out, m)
	}
	return out
}

// rowPaths are a list's paths, in their order.
func rowPaths(rows []map[string]any) []string {
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		out = append(out, row[keyPath].(string))
	}
	return out
}

// claimContextOf reads the answer's context.
func claimContextOf(t *testing.T, answer map[string]any) map[string]any {
	t.Helper()
	ctx, ok := answer["context"].(map[string]any)
	require.True(t, ok, "the answer carries its context")
	return ctx
}

// task_claim with context answers, on a fresh claim alone, the concepts
// nearest to the task's title and its dependencies; without the flag the
// answer is the answer of before; the query log holds no row of it.
func TestTaskClaimContextAnswersTheNearestAndTheDependencies(t *testing.T) {
	f := newFixture(t)
	writer := seedClaimContext(t, f)
	e := f.endpoint(t, f.plain[tokenWriter])

	// Without the flag: the answer of before, and no context in it.
	before := e.must(toolTaskClaim, `{"bundle":"kb","path":"tasks/deploy-payment"}`)
	_, has := before["context"]
	assert.False(t, has, "no flag, no context")
	assert.NotContains(t, compact(t, before), `"context"`)

	// Two dependencies, both done: the task that depends on them is ready.
	doneTask(t, f, writer, "tasks/first", "a step first")
	doneTask(t, f, writer, "tasks/second", "a step second")
	_, err := f.svc.TaskCreate(t.Context(), writer, claimContextSlug, service.TaskInput{Path: "tasks/waiting", Title: claimContextTitle,
		Body: "## Work\n\ndo it", DependsOn: []string{"tasks/first", "tasks/second"}})
	require.NoError(t, err)

	got := e.must(toolTaskClaim, `{"bundle":"kb","path":"tasks/waiting","context":true}`)
	assert.Equal(t, "tasks/waiting", got["task"].(map[string]any)[keyPath])
	ctx := claimContextOf(t, got)
	assert.Equal(t, "vector", ctx["mode"])
	assert.NotContains(t, ctx, "fallback_reason")
	assert.NotContains(t, ctx, "truncated", "five of the eight concepts: nothing to cut")

	// The nearest five, the three written like the title first; never a
	// task, never the task itself; a way in, not the answer.
	related := contextRows(t, ctx, "related")
	require.Len(t, related, 5)
	first := slices.Clone(rowPaths(related[:3]))
	slices.Sort(first)
	assert.Equal(t, claimContextNearPaths, first, "the three written like the title come first")
	for _, hit := range related {
		assert.Equal(t, claimContextSlug, hit["bundle"])
		assert.NotEqual(t, okf.TaskType, hit["type"], "%s: never a task", hit[keyPath])
		assert.NotEqual(t, "tasks/waiting", hit[keyPath], "never the task itself")
		for _, key := range []string{"bundle", "path", "type", "title", "status", "trust_tier", "score"} {
			assert.Contains(t, hit, key)
		}
		assert.NotContains(t, hit, "text", "a way in, not the answer")
		assert.NotContains(t, hit, "heading")
	}

	// The dependencies as the listing shows them; a claimable task has
	// every one done, so the ones not done are none.
	deps := contextRows(t, ctx, "depends_on")
	require.Len(t, deps, 2)
	assert.Equal(t, "tasks/first", deps[0][keyPath])
	assert.Equal(t, "a step first", deps[0]["title"])
	assert.Equal(t, okf.TaskDone, deps[0][keyStatus])
	assert.Equal(t, false, deps[0]["ready"])
	assert.Equal(t, "tasks/second", deps[1][keyPath])
	assert.Empty(t, contextRows(t, ctx, "blocked_by"))

	// A renewal answers no context, as it answers no notes.
	again := e.must(toolTaskClaim, `{"bundle":"kb","path":"tasks/waiting","context":true}`)
	assert.Equal(t, true, again["renewed"])
	_, has = again["context"]
	assert.False(t, has, "a renewal answers no context")

	// next: true answers the claimed task's — the other task worded the same
	// way is the one open.
	next := e.must(toolTaskClaim, `{"bundle":"kb","next":true,"context":true}`)
	assert.Equal(t, "tasks/deploy-payment-again", next["task"].(map[string]any)[keyPath])
	assert.Equal(t, "vector", claimContextOf(t, next)["mode"])

	// The log is the searches an agent asked for.
	rows, err := f.svc.RecentQueries(t.Context(), 10)
	require.NoError(t, err)
	assert.Empty(t, rows, "the claim's search writes no row")
}

// A task with dependencies longer than the context's bound answers the
// hits whole and the lists cut to their longest prefix, and says so.
func TestTaskClaimContextCutsTheDependencies(t *testing.T) {
	f := newFixture(t)
	writer := seedClaimContext(t, f)
	e := f.endpoint(t, f.plain[tokenWriter])

	deps := make([]string, 0, 20)
	for i := range 20 {
		path := fmt.Sprintf("tasks/dep-%02d", i)
		doneTask(t, f, writer, path, fmt.Sprintf("a step %02d %s", i, strings.Repeat("x", 70)))
		deps = append(deps, path)
	}
	_, err := f.svc.TaskCreate(t.Context(), writer, claimContextSlug, service.TaskInput{Path: "tasks/many", Title: claimContextTitle, Body: "## Work\n\ndo it", DependsOn: deps})
	require.NoError(t, err)

	ctx := claimContextOf(t, e.must(toolTaskClaim, `{"bundle":"kb","path":"tasks/many","context":true}`))
	assert.Equal(t, true, ctx["truncated"], "the lists did not fit")
	require.Len(t, contextRows(t, ctx, "related"), 5, "the hits stay whole")
	kept := contextRows(t, ctx, "depends_on")
	require.NotEmpty(t, kept)
	assert.Less(t, len(kept), len(deps))
	assert.Equal(t, deps[:len(kept)], rowPaths(kept), "the longest prefix that fits")
}

// fitContext keeps the hits whole and cuts the ones not done first: a
// dependency done loses its place only when the list of the others is gone.
// A context within the bound is returned as it is.
func TestFitContextCutsTheOnesNotDoneFirst(t *testing.T) {
	long := make([]contextTask, 30)
	for i := range long {
		long[i] = contextTask{Path: fmt.Sprintf("tasks/dep-%02d", i), Title: fmt.Sprintf("a step %02d", i), Status: okf.TaskOpen, Ready: true}
	}
	hits := make([]contextHit, 3)
	for i := range hits {
		hits[i] = contextHit{Bundle: "kb", Path: fmt.Sprintf("notes/%d", i), Type: "Note", Title: "A note", Status: "stable", TrustTier: "t1"}
	}

	// Two done, thirty not: the not done are cut, the done stay whole.
	c := &taskContextView{Mode: "vector", Related: hits, DependsOn: long[:2], BlockedBy: slices.Clone(long)}
	got := fitContext(c)
	assert.True(t, got.Truncated)
	require.Len(t, got.Related, 3, "the hits stay whole")
	assert.Len(t, got.DependsOn, 2, "the ones done stay while the others can go")
	blocked := len(got.BlockedBy)
	assert.Positive(t, blocked)
	assert.Less(t, blocked, 30, "the ones not done are cut")
	assert.Equal(t, long[:blocked], got.BlockedBy, "the longest prefix that fits")
	assert.LessOrEqual(t, jsonBytes(got), claimContextBytes)

	// Thirty and thirty: the not done go first, and the done are cut only
	// once they are gone.
	c = &taskContextView{Mode: "vector", Related: hits, DependsOn: slices.Clone(long), BlockedBy: slices.Clone(long)}
	got = fitContext(c)
	assert.True(t, got.Truncated)
	assert.LessOrEqual(t, jsonBytes(got), claimContextBytes)
	if len(got.DependsOn) < 30 {
		assert.Empty(t, got.BlockedBy, "a done dependency loses its place only when the not done are gone")
	}

	// Within the bound: as it is, and nothing says a cut.
	small := &taskContextView{Mode: "vector", Related: []contextHit{}, DependsOn: long[:2], BlockedBy: []contextTask{}}
	assert.Same(t, small, fitContext(small))
	assert.False(t, small.Truncated)
}

// Without an embeddings provider the word search answers: mode fts, and
// the reason.
func TestTaskClaimContextWithoutProvider(t *testing.T) {
	svc := service.New(store.New(testdb.New(t)), nil, slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{})
	f := &fixture{srv: New(svc, Options{Version: testVersion}), svc: svc, plain: map[string]string{}}
	plain, _, err := svc.CreateToken(t.Context(), testCompany, tokenWriter, []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	f.plain[tokenWriter] = plain
	seedClaimContext(t, f)

	ctx := claimContextOf(t, f.endpoint(t, plain).must(toolTaskClaim, `{"bundle":"kb","path":"tasks/deploy-payment","context":true}`))
	assert.Equal(t, "fts", ctx["mode"])
	assert.Equal(t, "no embedding provider configured", ctx["fallback_reason"])
	assert.Equal(t, claimContextNearPaths, rowPaths(contextRows(t, ctx, "related")), "found by the words whole")
}
