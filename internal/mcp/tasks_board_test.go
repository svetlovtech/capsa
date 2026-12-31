package mcp

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/okf"
)

// seedBoard writes a bundle of tasks in two folders, in every state a board shows: open and ready, open and
// blocked, done, and one held by a live lease. It answers the writer's token.
func seedBoard(t *testing.T, f *fixture) {
	t.Helper()
	writer := f.token(t, tokenWriter)
	mk := func(path, title string, deps ...string) {
		_, err := f.svc.TaskCreate(t.Context(), writer, "board", service.TaskInput{Path: path, Title: title, Body: "## Work\n\ndo it", DependsOn: deps})
		require.NoError(t, err)
	}
	mk("tasks/first", "first")
	mk("tasks/second", "second")
	mk("tasks/waiting", "waiting on second", "tasks/second")
	mk("bugs/one", "a bug")
	_, err := f.svc.ClaimTask(t.Context(), writer, "board", "tasks/first", "")
	require.NoError(t, err)
	_, err = f.svc.CompleteTask(t.Context(), writer, "board", "tasks/first")
	require.NoError(t, err)
	_, err = f.svc.ClaimTask(t.Context(), writer, "board", "bugs/one", "")
	require.NoError(t, err)
}

// countsOf reads the answer's counts.
func countsOf(t *testing.T, answer map[string]any) map[string]any {
	t.Helper()
	counts, ok := answer["counts"].(map[string]any)
	require.True(t, ok, "the answer carries its counts")
	return counts
}

func countAt(t *testing.T, counts map[string]any, key, name string) int {
	t.Helper()
	by, ok := counts[key].(map[string]any)
	require.True(t, ok, "%s is an object", key)
	n, ok := by[name].(float64)
	require.True(t, ok, "%s counts %s", key, name)
	return int(n)
}

// task_list answers the board's counts on every page — by status, by the first folder, and the ready ones —
// over the listing's scope and every status, whatever the page's status filter and cursor say; the mine of a
// token with no account answers the empty counts.
func TestTaskListAnswersTheBoardsCounts(t *testing.T) {
	f := newFixture(t)
	seedBoard(t, f)
	e := f.endpoint(t, f.plain[tokenWriter])

	got := e.must(toolTaskList, `{"bundle":"board"}`)
	counts := countsOf(t, got)
	assert.Equal(t, 2, countAt(t, counts, "by_status", okf.TaskOpen), "second and waiting are open")
	assert.Equal(t, 1, countAt(t, counts, "by_status", okf.TaskDone))
	assert.Equal(t, 1, countAt(t, counts, "by_status", okf.TaskInProgress), "the bug is held: in progress")
	assert.Equal(t, 3, countAt(t, counts, "by_folder", "tasks"))
	assert.Equal(t, 1, countAt(t, counts, "by_folder", "bugs"))
	ready, ok := counts["ready"].(float64)
	require.True(t, ok, "the ready count is a number")
	assert.Equal(t, 1, int(ready), "second alone is ready: waiting is blocked, the bug is held, first is done")

	// A page of the done alone still answers the scope's counts, every status.
	done := e.must(toolTaskList, `{"bundle":"board","status":"done"}`)
	assert.Len(t, done["tasks"].([]any), 1)
	assert.Equal(t, counts["by_status"], countsOf(t, done)["by_status"], "the counts are the scope's, not the page's")

	// The scope narrows with the prefix and the addressee.
	narrow := countsOf(t, e.must(toolTaskList, `{"bundle":"board","prefix":"bugs"}`))
	assert.Equal(t, 1, len(narrow["by_folder"].(map[string]any)))
	_, has := narrow["by_folder"].(map[string]any)["tasks"]
	assert.False(t, has)
}

// task_list with fields answers a row's named keys alone, in the type's order; a key a row has not is refused.
func TestTaskListProjectsTheRowsToTheFields(t *testing.T) {
	f := newFixture(t)
	seedBoard(t, f)
	e := f.endpoint(t, f.plain[tokenWriter])

	got := e.must(toolTaskList, `{"bundle":"board","fields":["path","ready","blocked_by"]}`)
	rows := got["tasks"].([]any)
	require.Len(t, rows, 2, "the open ones, as the default listing shows them")
	for _, raw := range rows {
		row := raw.(map[string]any)
		assert.ElementsMatch(t, []string{"path", "ready", "blocked_by"}, keysOf(row))
	}
	_, has := got["tasks"].([]any)[0].(map[string]any)["title"]
	assert.False(t, has, "a key not named is left out")
	assert.Contains(t, got, "counts", "the counts stay")

	e.fails(toolTaskList, `{"bundle":"board","fields":["path","body"]}`)
}

// task_list with view board answers the ready tasks alone — never a blocked one, never a held one, never a
// done one — the first of them in path order, with the counts; a bundle it needs.
func TestTaskListViewBoardAnswersTheReadyTasks(t *testing.T) {
	f := newFixture(t)
	seedBoard(t, f)
	e := f.endpoint(t, f.plain[tokenWriter])

	got := e.must(toolTaskList, `{"bundle":"board","view":"board","fields":["path","ready"]}`)
	rows := got["tasks"].([]any)
	require.Len(t, rows, 1, "second alone is ready: waiting is blocked, the bug is held, first is done")
	assert.Equal(t, "tasks/second", rows[0].(map[string]any)["path"])
	assert.Equal(t, true, rows[0].(map[string]any)["ready"])
	assert.Equal(t, 2, countAt(t, countsOf(t, got), "by_status", okf.TaskOpen), "the counts are the scope's, not the view's")
	_, has := got["next_cursor"]
	assert.False(t, has, "the last ready row: no cursor")

	e.fails(toolTaskList, `{"bundle":"board","view":"table"}`)
	e.fails(toolTaskList, `{"assignee":"unassigned","view":"board"}`)
}

// The board's view pages by the limit: the cursor names the last ready row, and the next page goes on from it.
func TestTaskListViewBoardPages(t *testing.T) {
	f := newFixture(t)
	writer := f.token(t, tokenWriter)
	for i := range 3 {
		_, err := f.svc.TaskCreate(t.Context(), writer, "board2", service.TaskInput{Path: fmt.Sprintf("tasks/t%d", i), Title: fmt.Sprintf("t%d", i), Body: "do it"})
		require.NoError(t, err)
	}
	e := f.endpoint(t, f.plain[tokenWriter])
	page := e.must(toolTaskList, `{"bundle":"board2","view":"board","limit":2,"fields":["path"]}`)
	assert.Equal(t, []any{"tasks/t0", "tasks/t1"}, rowPathValues(page["tasks"].([]any)))
	cursor, _ := page["next_cursor"].(string)
	require.NotEmpty(t, cursor)
	rest := e.must(toolTaskList, fmt.Sprintf(`{"bundle":"board2","view":"board","limit":2,"fields":["path"],"cursor":%q}`, cursor))
	assert.Equal(t, []any{"tasks/t2"}, rowPathValues(rest["tasks"].([]any)))
	_, has := rest["next_cursor"]
	assert.False(t, has)
}

func rowPathValues(rows []any) []any {
	out := make([]any, 0, len(rows))
	for _, raw := range rows {
		out = append(out, raw.(map[string]any)["path"])
	}
	return out
}
