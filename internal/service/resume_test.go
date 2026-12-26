package service

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// seedResume writes one task in each state of the bundle.
func seedResume(t *testing.T, svc *Service) *store.Token {
	t.Helper()
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	ctx := t.Context()
	for _, path := range []string{"tasks/open", "tasks/in-progress", "tasks/done", "tasks/failed"} {
		_, err := svc.TaskCreate(ctx, writer, "kb", TaskInput{Path: path, Title: "a title the brief never carries", Body: "a body the brief never carries"})
		require.NoError(t, err)
	}
	_, err := svc.ClaimTask(ctx, writer, "kb", "tasks/in-progress", "holder-one")
	require.NoError(t, err)
	for _, step := range []struct {
		path, kind string
	}{{"tasks/done", "complete"}, {"tasks/failed", "fail"}} {
		_, err := svc.ClaimTask(ctx, writer, "kb", step.path, "holder-one")
		require.NoError(t, err)
		if step.kind == "complete" {
			_, err = svc.CompleteTask(ctx, writer, "kb", step.path)
		} else {
			_, err = svc.FailTask(ctx, writer, "kb", step.path, "a reason the brief never carries")
		}
		require.NoError(t, err)
	}
	return token(t, svc, store.ScopeRead)
}

// TestResumeBrief: the open and the in-progress tasks in path order, the newest changes first, and identifiers only.
func TestResumeBrief(t *testing.T) {
	f := newServiceFixture(t)
	reader := seedResume(t, f.svc)

	before, err := f.svc.RecentChanges(t.Context(), reader, "", 1)
	require.NoError(t, err)

	b := f.svc.Resume(t.Context(), reader, "kb", 10)

	after, err := f.svc.RecentChanges(t.Context(), reader, "", 1)
	require.NoError(t, err)
	assert.Equal(t, before.Next, after.Next, "the brief writes nothing: the feed's head does not move")
	require.Len(t, b.Tasks, 2)
	assert.Equal(t, "tasks/in-progress", b.Tasks[0].Path)
	assert.Equal(t, okf.TaskInProgress, b.Tasks[0].Status)
	assert.Equal(t, "holder-one", b.Tasks[0].Holder)
	assert.NotNil(t, b.Tasks[0].ExpiresAt)
	assert.Equal(t, "tasks/open", b.Tasks[1].Path)
	assert.Equal(t, okf.TaskOpen, b.Tasks[1].Status)
	assert.Empty(t, b.Tasks[1].Holder)
	require.NotEmpty(t, b.Changes)
	for i, c := range b.Changes {
		assert.Equal(t, "kb", c.Bundle)
		if i > 0 {
			assert.False(t, c.At.After(b.Changes[i-1].At), "newest first")
		}
	}
	assert.Empty(t, b.Unread)

	// identifiers only: no title, no body and no note
	raw, err := json.Marshal(b)
	require.NoError(t, err)
	for _, secret := range []string{"a title", "a body", "a reason"} {
		assert.NotContains(t, string(raw), secret)
	}
}

func TestResumeBoundsItsParts(t *testing.T) {
	f := newServiceFixture(t)
	reader := seedResume(t, f.svc)

	b := f.svc.Resume(t.Context(), reader, "kb", 1)

	require.Len(t, b.Tasks, 1)
	assert.Len(t, b.Changes, 1)
	assert.Equal(t, reader.Name, b.Token.Name)
}

// TestResumeWithoutABundle: the feed is read over the token's reach; the tasks need a bundle.
func TestResumeWithoutABundle(t *testing.T) {
	f := newServiceFixture(t)
	reader := seedResume(t, f.svc)

	b := f.svc.Resume(t.Context(), reader, "", 10)

	assert.Nil(t, b.Tasks)
	assert.NotEmpty(t, b.Changes)
	assert.Equal(t, []string{"tasks: no bundle named"}, b.Unread)
}

// TestResumeNamesABundleItCannotRead: a bundle that is not there and a foreign one are both named, and nothing leaks.
func TestResumeNamesABundleItCannotRead(t *testing.T) {
	f := newServiceFixture(t)
	seedResume(t, f.svc)
	writer := token(t, f.svc, store.ScopeWrite)
	_, err := f.svc.TaskCreate(t.Context(), writer, "other", TaskInput{Path: "tasks/other", Title: "other"})
	require.NoError(t, err)
	other, err := f.svc.bundle(t.Context(), "other")
	require.NoError(t, err)
	_, foreign, err := f.svc.tokens.CreateToken(t.Context(), "cli:test", "foreign", []string{store.ScopeRead}, []string{"other"})
	require.NoError(t, err)

	missing := f.svc.Resume(t.Context(), foreign, "kb", 10)
	assert.Equal(t, []string{"changes: no such bundle", "tasks: no such bundle"}, missing.Unread)
	assert.Nil(t, missing.Changes)
	assert.Nil(t, missing.Tasks)
	assert.Equal(t, []string{other.ID}, foreign.BundleIDs)

	own := f.svc.Resume(t.Context(), foreign, "other", 10)
	assert.Empty(t, own.Unread)
	require.Len(t, own.Tasks, 1)
	assert.Equal(t, "tasks/other", own.Tasks[0].Path)
}

func TestResumeLeavesTheOtherPartsWhole(t *testing.T) {
	f := newServiceFixture(t)
	reader := seedResume(t, f.svc)
	// The read of the note counts fails: the role loses the table's SELECT for the while.
	refuseReadOf(t, f.db, "task_notes")

	before, err := f.svc.RecentChanges(t.Context(), reader, "", 1)
	require.NoError(t, err)

	b := f.svc.Resume(t.Context(), reader, "kb", 10)

	after, err := f.svc.RecentChanges(t.Context(), reader, "", 1)
	require.NoError(t, err)
	assert.Equal(t, before.Next, after.Next, "the brief writes nothing: the feed's head does not move")
	assert.Empty(t, b.Tasks)
	assert.NotEmpty(t, b.Changes)
	assert.Len(t, b.Unread, 1)
	assert.Contains(t, b.Unread[0], "tasks: ")
}

// TestResumeNamesTheUnanswered: a search of the window that found nothing or weakly is in the brief with its words
// and the counts; a window without one says nothing, and a token that may not search is answered nothing.
func TestResumeNamesTheUnanswered(t *testing.T) {
	f := newServiceFixture(t)
	reader := seedResume(t, f.svc)

	quiet := f.svc.Resume(t.Context(), reader, "kb", 10)
	assert.Nil(t, quiet.Unanswered, "every search of the window found something")
	assert.Empty(t, quiet.Unread)

	weak := &store.QueryLogMarks{LowConfidence: true}
	for range 3 {
		require.NoError(t, f.repo.QueryLog(t.Context(), "", "memory_search", "deploys", "", "fts", time.Millisecond, 0, nil, nil, &store.QueryLogMarks{}))
	}
	require.NoError(t, f.repo.QueryLog(t.Context(), "", "memory_search", "secrets", "", "fts", time.Millisecond, 2, nil, nil, weak))

	b := f.svc.Resume(t.Context(), reader, "kb", 10)
	require.NotNil(t, b.Unanswered)
	assert.Equal(t, 7, b.Unanswered.Days)
	assert.Equal(t, 4, b.Unanswered.Searches)
	assert.Equal(t, 3, b.Unanswered.Empty, "the searches behind the line: deploys was asked three times")
	assert.Equal(t, 1, b.Unanswered.Weak)
	require.Len(t, b.Unanswered.Rows, 2)
	assert.Equal(t, "deploys", b.Unanswered.Rows[0].Query)
	assert.Equal(t, 3, b.Unanswered.Rows[0].Times)
	assert.Empty(t, b.Unread)

	// the words alone: no token's id, no hit, no latency
	raw, err := json.Marshal(b)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"unanswered":{"days":7,"searches":4,"empty":3,"weak":1,"rows":[`)
	part, err := json.Marshal(b.Unanswered)
	require.NoError(t, err)
	for _, kept := range []string{"token_id", "latency", "hits"} {
		assert.NotContains(t, string(part), kept)
	}

	writer := token(t, f.svc, store.ScopeWrite)
	assert.Nil(t, f.svc.Resume(t.Context(), writer, "kb", 10).Unanswered, "a token without read may not search")
}
