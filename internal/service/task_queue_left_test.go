package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The queue says how many were ready after the one it handed out: the ready tasks under the prefix by the
// board's order — a blocked one is not ready — and none on an empty queue. A claim by path carries no count.
func TestClaimNextAnswersQueueLeft(t *testing.T) {
	f := newServiceFixtureIn(t, "kb", Config{TaskLease: 10 * time.Minute})
	svc := f.svc
	worker := token(t, svc, store.ScopeWrite)
	for _, in := range []TaskInput{
		{Path: "tasks/a-ready", Title: "a", Body: "do a"},
		{Path: "tasks/b-blocked", Title: "b", Body: "do b", DependsOn: []string{"tasks/a-ready"}},
		{Path: "tasks/c-ready", Title: "c", Body: "do c"},
		{Path: "other/d-ready", Title: "d", Body: "do d"},
	} {
		_, err := svc.TaskCreate(t.Context(), worker, "kb", in)
		require.NoError(t, err)
	}

	claimed, err := svc.ClaimNextTask(t.Context(), worker, "kb", "", "")
	require.NoError(t, err)
	require.NotNil(t, claimed)
	assert.Equal(t, "tasks/a-ready", claimed.Path)
	require.NotNil(t, claimed.QueueLeft, "the queue counts what is ready after the one taken")
	assert.Equal(t, 2, *claimed.QueueLeft, "c and other/d; b waits for a")

	claimed, err = svc.ClaimNextTask(t.Context(), worker, "kb", "tasks/", "")
	require.NoError(t, err)
	require.NotNil(t, claimed)
	assert.Equal(t, "tasks/c-ready", claimed.Path)
	require.NotNil(t, claimed.QueueLeft)
	assert.Equal(t, 0, *claimed.QueueLeft, "nothing else is ready under the prefix: zero is answered, not omitted")

	claimed, err = svc.ClaimNextTask(t.Context(), worker, "kb", "tasks/", "")
	require.NoError(t, err)
	assert.Nil(t, claimed, "a and c are held and b is blocked: an empty queue answers no task")

	claimed, err = svc.ClaimNextTask(t.Context(), worker, "kb", "", "")
	require.NoError(t, err)
	require.NotNil(t, claimed)
	assert.Equal(t, "other/d-ready", claimed.Path, "the whole bundle's queue reaches the other directory")
	require.NotNil(t, claimed.QueueLeft)
	assert.Equal(t, 0, *claimed.QueueLeft)

	claimed, err = svc.ClaimNextTask(t.Context(), worker, "kb", "", "")
	require.NoError(t, err)
	assert.Nil(t, claimed)

	// A claim by path is not the queue's: no count.
	_, err = svc.TaskCreate(t.Context(), worker, "kb", TaskInput{Path: "tasks/f-ready", Title: "f", Body: "do f"})
	require.NoError(t, err)
	one, err := svc.ClaimTask(t.Context(), worker, "kb", "tasks/f-ready", "")
	require.NoError(t, err)
	require.NotNil(t, one)
	assert.Nil(t, one.QueueLeft, "a claim by path carries no count")
}
