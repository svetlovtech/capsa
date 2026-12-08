package service

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The paths of the file tests.
const (
	harborPath = "notes/harbor"
	rentPath   = "notes/rent-apartments-port-eight-thousand"
)

// writeDetail is what a write's audit row says of the episodes it cites.
type writeDetail struct {
	Episodes        []int64 `json:"episodes"`
	ExpectedVersion int     `json:"expected_version"`
	Op              string  `json:"op"`
}

func detailOf(t *testing.T, svc *Service, action, path string) writeDetail {
	t.Helper()
	var d writeDetail
	raw, err := json.Marshal(auditDetail(t, svc, action, path))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &d))
	return d
}

// An episode like a concept is filed under that concept's Notes, with the
// day it happened and the episode cited; one unlike anything becomes a
// draft of its own under notes/ — under the episode's id in its path when
// the title's is taken — and a note that repeats it is filed under that
// draft's Notes. Each write carries its audit row and the expected version,
// the mark follows, and a second run on the same episodes changes nothing.
// Without a provider every episode becomes a draft.
func TestFileStoresEachEpisodeAsItIs(t *testing.T) {
	f := newInboxFixture(t, Config{})
	svc, writer := f.svc, token(t, f.svc, store.ScopeRead, store.ScopeWrite)
	ctx := t.Context()
	for path, text := range map[string]string{harborPath: harborNote, rentPath: ansibleNote} {
		_, _, err := svc.PutConcept(ctx, writer, "kb", path, "---\ntype: Note\nstatus: draft\n---\n"+text+"\n")
		require.NoError(t, err)
	}
	near := remember(t, svc, writer, "kb", harborMore)
	alone := remember(t, svc, writer, "kb", rentNote)
	twin := remember(t, svc, writer, "kb", rentNote)
	queue, err := f.repo.ListEpisodeQueue(ctx, mustBundleID(ctx, t, svc, "kb"), 0, 10)
	require.NoError(t, err)
	days := map[int64]string{}
	for i := range queue {
		days[queue[i].ID] = queue[i].HappenedAt.UTC().Format("2006-01-02")
	}

	res, err := svc.File(ctx, writer, "kb", []int64{twin, near, alone})
	require.NoError(t, err)
	assert.Equal(t, "kb", res.Bundle)
	assert.Equal(t, []int64{near, alone, twin}, res.Marked, "in id order, whatever order they came in")
	assert.Empty(t, res.Already)
	assert.Zero(t, res.Remaining)
	draft := rentPath + "-" + strconv.FormatInt(alone, 10)
	assert.Equal(t, []FiledEpisode{{ID: near, Outcome: FiledAppended, Path: harborPath},
		{ID: alone, Outcome: FiledCreated, Path: draft}, {ID: twin, Outcome: FiledAppended, Path: draft}}, res.Filed)

	// Appended: the bullet with the day, the citation, the version, the row.
	appended := mustGet(t, svc, writer, "kb", harborPath)
	assert.Equal(t, 2, appended.Version)
	assert.Contains(t, appended.Content, "\n## Notes\n\n- "+days[near]+": "+harborMore+"\n")
	assert.Equal(t, []int64{near}, derivedFromOfContent(appended.Content))
	assert.Equal(t, writeDetail{Episodes: []int64{near}, ExpectedVersion: 1, Op: "append"}, detailOf(t, svc, "concept.edit", harborPath))
	outcome, consolidated, vector := episodeRow(ctx, t, f, near)
	assert.Equal(t, "applied", outcome)
	assert.True(t, consolidated)
	assert.False(t, vector, "the mark removed the backlog vector")
	assert.Equal(t, map[int64][]string{near: {harborPath}}, citedBy(t, svc, "kb", near))

	// Created: a draft of type Note, its title the first line, the episode cited.
	created := mustGet(t, svc, writer, "kb", draft)
	assert.Equal(t, "Note", created.Type)
	assert.Equal(t, "draft", created.Status)
	assert.Equal(t, "rent apartments port eight thousand", created.Title)
	assert.Equal(t, writeDetail{Episodes: []int64{alone}, ExpectedVersion: 0}, detailOf(t, svc, "concept.put", draft))
	// The note that repeats it: under the draft's Notes, the second version.
	assert.Equal(t, 2, created.Version)
	assert.Contains(t, created.Content, "\n## Notes\n\n- "+days[twin]+": "+rentNote+"\n")
	assert.Equal(t, []int64{alone, twin}, derivedFromOfContent(created.Content))
	assert.Equal(t, writeDetail{Episodes: []int64{twin}, ExpectedVersion: 1, Op: "append"}, detailOf(t, svc, "concept.edit", draft))
	assert.Equal(t, map[int64][]string{near: {harborPath}, alone: {draft}, twin: {draft}}, citedBy(t, svc, "kb", near, alone, twin))
	assert.Equal(t, 1, mustGet(t, svc, writer, "kb", rentPath).Version, "the concept that took the title's path is not written over")

	// A second run: nothing to do, nothing written.
	res, err = svc.File(ctx, writer, "kb", []int64{near, alone, twin})
	require.NoError(t, err)
	assert.Empty(t, res.Marked)
	assert.Empty(t, res.Filed)
	assert.Equal(t, []int64{near, alone, twin}, res.Already)
	assert.Equal(t, 2, mustGet(t, svc, writer, "kb", harborPath).Version, "no doubled note")
	assert.Equal(t, 2, mustGet(t, svc, writer, "kb", draft).Version)

	// A call that cannot be made; an episode of another bundle.
	_, err = svc.File(ctx, writer, "kb", nil)
	require.ErrorIs(t, err, ErrInvalidConsolidation)
	foreign := remember(t, svc, writer, fixtureOther, harborMore)
	kept := remember(t, svc, writer, "kb", harborMore)
	_, err = svc.File(ctx, writer, "kb", []int64{kept, foreign})
	require.ErrorIs(t, err, store.ErrNotFound)
	waiting, err := f.repo.ListEpisodeQueue(ctx, mustBundleID(ctx, t, svc, "kb"), 0, 10)
	require.NoError(t, err)
	require.Len(t, waiting, 1)
	assert.Equal(t, kept, waiting[0].ID, "refused before anything was written: the episode waits")

	// Without a provider no concept is near: a draft.
	plain, _ := newService(t, nil)
	plainWriter := token(t, plain, store.ScopeRead, store.ScopeWrite)
	lone := remember(t, plain, plainWriter, "plain", harborMore)
	res, err = plain.File(ctx, plainWriter, "plain", []int64{lone})
	require.NoError(t, err)
	assert.Equal(t, []FiledEpisode{{ID: lone, Outcome: FiledCreated, Path: "notes/harbor-lighthouse-registry-instance-health-fleet"}}, res.Filed)
}

// A refused write leaves its episode waiting, named with its reason: a
// human-reviewed concept is not rewritten by a write that cites episodes,
// and a Task is the task tools' to write, claimed or not. Nothing of the
// concepts moves.
func TestFileLeavesARefusedEpisodeWaiting(t *testing.T) {
	f := newInboxFixture(t, Config{})
	svc, writer := f.svc, token(t, f.svc, store.ScopeRead, store.ScopeWrite)
	admin := token(t, svc, store.ScopeAdmin)
	ctx := t.Context()
	const reviewed = "---\ntype: Playbook\ntitle: t\nstatus: stable\ngenerated: { by: process:x, at: 2026-01-01T00:00:00Z }\nverified: { by: human:anne, at: 2026-02-01T00:00:00Z }\n---\n" + harborNote + "\n"
	_, _, err := svc.PutConcept(ctx, admin, "kb", "runbooks/verified", reviewed)
	require.NoError(t, err)
	_, err = svc.TaskCreate(ctx, writer, "kb", TaskInput{Path: rentPath, Title: "rent apartments port eight thousand"})
	require.NoError(t, err)
	_, err = svc.ClaimTask(ctx, writer, "kb", rentPath, "holder")
	require.NoError(t, err)
	ontoReviewed := remember(t, svc, writer, "kb", harborMore)
	ontoTask := remember(t, svc, writer, "kb", rentNote)
	res, err := svc.File(ctx, writer, "kb", []int64{ontoReviewed, ontoTask})
	require.NoError(t, err)
	assert.Empty(t, res.Marked)
	assert.Equal(t, 2, res.Remaining)
	assert.Equal(t, []FiledEpisode{{ID: ontoReviewed, Outcome: FiledLeft, Path: "runbooks/verified", Reason: "human-reviewed"},
		{ID: ontoTask, Outcome: FiledLeft, Path: rentPath, Reason: "task"}}, res.Filed)
	for _, id := range []int64{ontoReviewed, ontoTask} {
		outcome, consolidated, vector := episodeRow(ctx, t, f, id)
		assert.Empty(t, outcome)
		assert.False(t, consolidated)
		assert.True(t, vector, "still waiting, with its vector")
	}
	assert.Equal(t, 1, mustGet(t, svc, writer, "kb", "runbooks/verified").Version)
	assert.Equal(t, 2, mustGet(t, svc, writer, "kb", rentPath).Version, "created, then claimed: the claim is its last write")
	assert.Empty(t, citedBy(t, svc, "kb", ontoReviewed, ontoTask))
}
