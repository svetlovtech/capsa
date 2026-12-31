package service

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A path the trash holds is not free for a new task: its row, its versions and its links stand, and a creation is
// refused there as on a path that is live — ErrExists, never the write's version conflict and never a write over
// the row, for a concept in the trash answers as an unknown one and no read of the path says what stands there.
// The refusal names the two ways past it: memory_restore, or another path. Nothing is written — no version, no
// row — and the trash holds the concept as it did.
func TestTaskCreateOnATrashedPath(t *testing.T) {
	f := newServiceFixture(t)
	writer := token(t, f.svc, store.ScopeWrite)
	reader := token(t, f.svc, store.ScopeRead)
	for _, tc := range []struct {
		name        string
		trashed, in TaskInput
	}{
		{name: "the title maps to the path", trashed: TaskInput{Title: "Deploy", Body: "do it"}, in: TaskInput{Title: "Deploy"}},
		{name: "the path is named", trashed: TaskInput{Title: "Release"}, in: TaskInput{Path: "tasks/release", Title: "Once more"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			made, err := f.svc.TaskCreate(t.Context(), writer, "kb", tc.trashed)
			require.NoError(t, err)
			require.NoError(t, f.svc.TrashConcept(t.Context(), writer, "kb", made.Path))
			_, err = f.svc.GetConcept(t.Context(), reader, "kb", made.Path)
			assert.ErrorIs(t, err, store.ErrNotFound, "in the trash: every read answers as an unknown one")
			rows := len(auditEntries(t, f.repo))

			_, err = f.svc.TaskCreate(t.Context(), writer, "kb", tc.in)
			require.ErrorIs(t, err, ErrExists, "a creation is refused there, as on a path that stands")
			assert.NotErrorIs(t, err, store.ErrVersionConflict)
			assert.EqualError(t, err,
				fmt.Sprintf("capsa: already exists: path %s stands in the trash — memory_restore it, or another path", made.Path),
				"the refusal names the ways past it")
			assert.Len(t, auditEntries(t, f.repo), rows, "no row: the refused create wrote nothing")

			page, err := f.svc.ListTrash(t.Context(), reader, "kb", store.TrashCursor{}, 0)
			require.NoError(t, err)
			kept := 0
			for _, c := range page.Concepts {
				if c.Path == made.Path {
					kept++
					assert.Equal(t, made.Version, c.Version, "still in the trash, at the version it was deleted at")
				}
			}
			assert.Equal(t, 1, kept, "still in the trash")
		})
	}
	tasks, _, err := f.svc.ListTasks(t.Context(), reader, "kb", TaskFilter{})
	require.NoError(t, err)
	assert.Empty(t, tasks, "task_list shows none of them")

	// Another path is one way past it: the task is created there, as on any free path.
	other, err := f.svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: "Deploy", Path: "tasks/deploy-again"})
	require.NoError(t, err)
	assert.Equal(t, "tasks/deploy-again", other.Path)
	assert.Equal(t, 1, other.Version)

	// memory_restore is the other: the path is live again, and is refused as a live path is.
	_, err = f.svc.RestoreConcept(t.Context(), writer, "kb", "tasks/deploy")
	require.NoError(t, err)
	_, err = f.svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: "Deploy"})
	require.ErrorIs(t, err, ErrExists)
	assert.EqualError(t, err, "capsa: already exists: path tasks/deploy — task_update it after task_claim, or another path")
}
