package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The board's drag is the transition its arrow means and no other write: open → in progress is a
// claim by the caller's token, one version; in progress → done is complete, one version; done → in
// progress is a reopen and then a claim, two; in progress → open is a release. A move to the column
// the card stands in and a move to no column of the board are refused, and another token completes
// nothing of the holder's.
func TestMoveTaskIsTheTransitionItsArrowMeans(t *testing.T) {
	svc, _ := newService(t, nil)
	holder := token(t, svc, store.ScopeWrite)
	other := token(t, svc, store.ScopeWrite)
	made, err := svc.TaskCreate(t.Context(), holder, "kb", TaskInput{Title: "drag", Body: "Do it"})
	require.NoError(t, err)
	move := func(tok *store.Token, to string) (*ConceptView, error) {
		return svc.MoveTask(t.Context(), tok, "kb", MoveInput{Path: made.Path, To: to})
	}

	_, err = move(holder, "no-such-column")
	require.ErrorIs(t, err, ErrInvalidTask, "a column the board does not have")
	_, err = move(holder, okf.TaskOpen)
	require.ErrorIs(t, err, ErrInvalidTask, "the card stands in open: no move")

	got, err := move(holder, okf.TaskInProgress)
	require.NoError(t, err)
	assert.Equal(t, okf.TaskInProgress, got.Status)
	assert.Equal(t, made.Version+1, got.Version, "the claim is one write")

	_, err = move(other, okf.TaskDone)
	require.Error(t, err, "only the holder completes")
	got, err = move(holder, okf.TaskDone)
	require.NoError(t, err)
	assert.Equal(t, okf.TaskDone, got.Status)
	assert.Equal(t, made.Version+2, got.Version, "complete is one write")

	got, err = move(holder, okf.TaskInProgress)
	require.NoError(t, err)
	assert.Equal(t, okf.TaskInProgress, got.Status, "a closed card to in progress: reopened, then claimed")
	assert.Equal(t, made.Version+4, got.Version, "two transitions, each its own version")

	got, err = move(holder, okf.TaskOpen)
	require.NoError(t, err)
	assert.Equal(t, okf.TaskOpen, got.Status, "in progress to open is a release")
	assert.Equal(t, made.Version+5, got.Version)
}
