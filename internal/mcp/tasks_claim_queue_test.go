package mcp

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// task_claim with next:true answers queue_left: how many tasks are ready under the prefix after the one
// taken — a blocked one is not — so an agent skips task_list before the next claim. An empty queue answers
// task:null and no count; a claim by path carries none; a read token is refused.
func TestTaskClaimNextAnswersQueueLeft(t *testing.T) {
	f := newFixture(t)
	a := f.endpoint(t, f.plain[tokenWriter])
	a.must(toolTaskCreate, `{"bundle":"ops","title":"A","path":"tasks/a","body":"## Work\\n\\ndo it"}`)
	a.must(toolTaskCreate, `{"bundle":"ops","title":"B","path":"tasks/b","body":"## Work\\n\\ndo it","depends_on":["tasks/a"]}`)
	a.must(toolTaskCreate, `{"bundle":"ops","title":"C","path":"tasks/c","body":"## Work\\n\\ndo it"}`)

	out := a.must(toolTaskClaim, `{"bundle":"ops","next":true}`)
	task, ok := out["task"].(map[string]any)
	require.True(t, ok, "a task is taken: %v", out)
	assert.Equal(t, "tasks/a", task["path"])
	assert.EqualValues(t, 1, out["queue_left"], "c is ready after a; b waits for a")
	assert.Len(t, out, 2, "the task and queue_left")

	out = a.must(toolTaskClaim, `{"bundle":"ops","next":true}`)
	task, ok = out["task"].(map[string]any)
	require.True(t, ok, "a task is taken: %v", out)
	assert.Equal(t, "tasks/c", task["path"])
	assert.EqualValues(t, 0, out["queue_left"], "zero is an answer: the next claim needs no list")

	out = a.must(toolTaskClaim, `{"bundle":"ops","next":true}`)
	assert.Nil(t, out["task"], "nothing is ready: task:null")
	assert.NotContains(t, out, "queue_left", "no task taken, no count")
	assert.Len(t, out, 1)

	// A claim by path is not the queue's: no count, renewed or fresh.
	out = a.must(toolTaskClaim, `{"bundle":"ops","path":"tasks/a"}`)
	assert.Equal(t, true, out["renewed"])
	assert.NotContains(t, out, "queue_left")

	// The scope: a read token claims nothing.
	assert.Contains(t, f.endpoint(t, f.plain[tokenReader]).fails(toolTaskClaim, `{"bundle":"ops","next":true}`), "write")
}
