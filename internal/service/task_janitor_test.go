package service

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// taskAsRead is the janitor's store answering the task as a test shapes it: the path and the
// content are whatever a stored concept holds.
type taskAsRead struct {
	store.Store
	path    string
	content string
}

func (r taskAsRead) GetConcept(ctx context.Context, bundleID, conceptPath string) (*store.Concept, error) {
	c, err := r.Store.GetConcept(ctx, bundleID, conceptPath)
	if err != nil {
		return nil, err
	}
	c.Path, c.Content = r.path, r.content
	return c, nil
}

// A stale task the janitor could not write back to open is one line of the log: the path is an
// identifier and stays in it, and no value forges a line of its own — a carriage return and a line
// feed in the path, and in an error's text that carries the path, become spaces, and the task is
// still read in the line.
func TestStaleTaskNotWrittenBackIsOneLogLine(t *testing.T) {
	f := newServiceFixture(t)
	worker := token(t, f.svc, store.ScopeWrite)
	_, err := f.svc.TaskCreate(t.Context(), worker, f.slug, TaskInput{Path: taskPathA, Title: "a"})
	require.NoError(t, err)
	_, err = f.svc.ClaimTask(t.Context(), worker, f.slug, taskPathA, "")
	require.NoError(t, err)
	f.expire(t, taskPathA)
	stale, err := f.repo.ExpireTaskLeases(t.Context(), 10)
	require.NoError(t, err)
	require.Len(t, stale, 1)

	// The janitor reads the task under a path that holds a carriage return and a line feed, in a
	// body whose frontmatter cannot be rewritten: the write fails before anything is stored, and
	// its error carries the path.
	forged := taskPathA + "\r\nforged"
	asRead := taskAsRead{f.repo, forged, "a body without a frontmatter"}
	var logs bytes.Buffer
	f.svc.logger = slog.New(slog.NewTextHandler(&logs, nil))
	ok, err := f.svc.releaseStale(t.Context(), asRead, stale[0])
	require.NoError(t, err)
	assert.False(t, ok, "nothing was written back")
	assert.Equal(t, okf.TaskInProgress, f.get(t, taskPathA).Status)

	line := strings.TrimSuffix(logs.String(), "\n")
	assert.Equal(t, line, strings.ReplaceAll(line, "\r", ""), "no carriage return reaches the log")
	assert.NotContains(t, line, "\n", "one line, and no line feed in it")
	assert.NotContains(t, line, `\r`, "no line break escapes into a value")
	assert.NotContains(t, line, `\n`, "no line break escapes into a value")
	assert.Contains(t, line, "capsa: stale task not written back to open; the next pass tries again")
	assert.Contains(t, line, `path="`+oneLine(forged)+`"`, "the path is read in the line, on one line")
	assert.Contains(t, line, `error="rewrite `+oneLine(forged)+": ", "the error carries the path, on one line")
}
