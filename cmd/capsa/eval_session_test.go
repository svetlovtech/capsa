package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/eval"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
	"github.com/svetlovtech/capsa/okf"
)

// sessionDocument writes a reader's document of three calls to a file and answers its path: the search's
// answer of the bytes given, the other two as the fixture's.
func sessionDocument(t *testing.T, dir, name string, search int) string {
	t.Helper()
	p := &eval.SessionProfile{Profile: eval.ProfileReader, Slug: "smoke", Calls: []eval.SessionCall{
		{Tool: "memory_whoami", Call: `{}`, Status: "ok", Bytes: 247},
		{Tool: "memory_search", Call: `{"bundle":"smoke","query":"harbor"}`, Status: "ok", Bytes: search},
		{Tool: "memory_get", Call: `{"bundle":"smoke","items":[{"path":"concepts/deploys"}],"inspect":true}`, Status: "ok", Bytes: 2200},
	}, Search: eval.SessionSearch{Mode: eval.ModeFTS, FallbackReason: "no provider"}}
	p.Sum()
	raw, err := json.Marshal(p)
	require.NoError(t, err)
	path := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(path, raw, 0o644))
	return path
}

// `--help` names the command and its two documents; the compare's exit codes: 0 within a tenth, 1 beyond
// it, 2 when a document is not named, when one is not the other's profile, and when a file is not read.
func TestEvalSessionCompare(t *testing.T) {
	dir := t.TempDir()
	before := sessionDocument(t, dir, "before.json", 3600)
	at := func(name string, search int) string { return sessionDocument(t, dir, name, search) }

	code, out := runArgs(t, "eval", "session", "--help")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stdout, "session --before A.json --after B.json")
	assert.Contains(t, out.stdout, "bytes and turns")

	code, out = runArgs(t, "eval", "session", "--before", before, "--after", at("tenth.json", 4204))
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stdout, "reader session of smoke: before "+before)
	assert.Contains(t, out.stdout, "bytes 6047 -> 6651 (+604, +10%)")
	assert.Contains(t, out.stdout, "turns 3 -> 3 (+0)")
	assert.Contains(t, out.stdout, "ok: the session's bytes grew by at most 10 per cent")

	code, out = runArgs(t, "eval", "session", "--before", before, "--after", at("over.json", 4205))
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stdout, "REGRESSED: the session's bytes grew by more than 10 per cent")
	assert.Contains(t, out.stderr, "eval session: REGRESSED")

	code, out = runArgs(t, "eval", "session", "--before", before, "--after", at("tenth.json", 4204), "--json")
	require.Equal(t, exitOK, code, out.stderr)
	var cmp eval.SessionComparison
	require.NoError(t, json.Unmarshal([]byte(out.stdout), &cmp))
	assert.True(t, cmp.Before != "" && cmp.After != "", "the document names its two files")
	assert.False(t, cmp.Growth)

	// The exit code of a usage error: a document not named, two of another profile; a file not read is a failure.
	code, out = runArgs(t, "eval", "session", "--before", before)
	assert.Equal(t, exitUsage, code)
	assert.Contains(t, out.stderr, "name both --before and --after")
	code, out = runArgs(t, "eval", "session", "--before", before, "--after", filepath.Join(dir, "none.json"))
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "none.json")
	other := at("other.json", 3600)
	raw, err := os.ReadFile(other)
	require.NoError(t, err)
	var p eval.SessionProfile
	require.NoError(t, json.Unmarshal(raw, &p))
	p.Profile = eval.ProfileCurator
	raw, err = json.Marshal(p)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(other, raw, 0o644))
	code, out = runArgs(t, "eval", "session", "--before", before, "--after", other)
	assert.Equal(t, exitUsage, code)
	assert.Contains(t, out.stderr, "reader and curator")

	// A file that is not a session's document is a usage error naming the file: two empty ones would
	// stand as matching and say that nothing grew.
	for name, raw := range map[string]string{"empty.json": "{}", "null.json": "null", "nocall.json": `{"profile":"reader","slug":"smoke"}`} {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, []byte(raw), 0o644))
		code, out = runArgs(t, "eval", "session", "--before", before, "--after", path)
		assert.Equal(t, exitUsage, code, name)
		assert.Contains(t, out.stderr, "not a session's document", name)
		assert.Contains(t, out.stderr, name, name)
	}
}

// A run makes the profile's calls in process against the configured store: the reader's four, the curator's
// seven, the search by the words alone — no model is called, and the document says so. The document is answered
// and written with -o; a bundle not stored is a failure naming the import; a profile unknown is a usage error.
// The curator's journal stands between two runs: a note a run, carried by the next claim — and the compare
// refuses the two documents.
// With the test server: the store's answers are measured.
func TestEvalSessionRun(t *testing.T) {
	clearSettings(t)
	t.Setenv("CAPSA_DATABASE_PER_BASE", "off")
	from := extendedDatabase(t)
	t.Setenv(envDatabaseURL, from.URL)
	smoke, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	code, out := runArgs(t, "import", "--dir", smoke, "--slug", "smoke")
	require.Equal(t, exitOK, code, out.stderr)

	dir := t.TempDir()
	file := filepath.Join(dir, "before.json")
	code, out = runArgs(t, "eval", "session", "--profile", "reader", "-o", file)
	require.Equal(t, exitOK, code, out.stderr)
	var reader eval.SessionProfile
	require.NoError(t, json.Unmarshal([]byte(out.stdout), &reader))
	assert.Equal(t, eval.ProfileReader, reader.Profile)
	assert.Equal(t, "smoke", reader.Slug)
	assert.Equal(t, []string{"memory_whoami", "memory_list", "memory_search", "memory_get"}, toolsOf(reader.Calls))
	assert.Equal(t, "ok", reader.Calls[0].Status)
	assert.NotEmpty(t, reader.Search.FallbackReason, "no embeddings: the words answer and the document says so")
	assert.Equal(t, 4, reader.Turns)
	assert.Positive(t, reader.Bytes)
	assert.Equal(t, eval.TokensEnglish(reader.Bytes), reader.Tokens.English)
	written, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.Equal(t, out.stdout, string(written), "-o writes the document that was answered")

	code, out = runArgs(t, "eval", "session", "--profile", "curator")
	require.Equal(t, exitOK, code, out.stderr)
	var curator eval.SessionProfile
	require.NoError(t, json.Unmarshal([]byte(out.stdout), &curator))
	assert.Equal(t, []string{"memory_whoami", "memory_list", "memory_search", "memory_get", "task_claim", "task_note", "task_update"}, toolsOf(curator.Calls))
	assert.Equal(t, 7, curator.Turns)
	for _, call := range curator.Calls {
		assert.Equal(t, "ok", call.Status, call.Tool)
	}
	// Again: the task is written open before the calls, so the same calls answer again.
	code, out = runArgs(t, "eval", "session", "--profile", "curator")
	require.Equal(t, exitOK, code, out.stderr)
	var again eval.SessionProfile
	require.NoError(t, json.Unmarshal([]byte(out.stdout), &again))
	assert.Equal(t, toolsOf(curator.Calls), toolsOf(again.Calls))
	for _, call := range again.Calls {
		assert.Equal(t, "ok", call.Status, call.Tool)
	}

	// The journal stands: the reset writes the task open and no note of it, so a run leaves a note behind and
	// the next claim's answer carries it — two runs, two notes, and the second claim answers more bytes than
	// the first. The before and the after of a curator are measured on a database each, as the README says,
	// and the compare refuses two documents of one database: a claim carried a note.
	svc := serviceOn(t, from.URL)
	st := teststore.StoreOnDSN(t, from.URL)
	tok := &store.Token{ID: "cli:eval", Name: "cli:eval", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	b, err := svc.BundleForRow(t.Context(), tok, "smoke")
	require.NoError(t, err)
	task, err := st.GetConcept(t.Context(), b.ID, eval.SessionTaskPath)
	require.NoError(t, err)
	notes, err := st.CountTaskNotes(t.Context(), []int64{task.ID})
	require.NoError(t, err)
	assert.Equal(t, 2, notes[task.ID], "a curator's run leaves a note in the task's journal")
	assert.Equal(t, "task_claim", again.Calls[4].Tool)
	assert.Greater(t, again.Calls[4].Bytes, curator.Calls[4].Bytes, "the next claim's answer carries the note")

	// Each claim's line says how many notes it carried, and the compare refuses the two documents of one
	// database: the notes are the stand's, and would be read as growth.
	assert.Zero(t, curator.Calls[4].Notes, "the first claim reads an empty journal")
	assert.Equal(t, 1, again.Calls[4].Notes)
	_, err = eval.CompareSessions(&curator, &again)
	require.ErrorIs(t, err, eval.ErrSessionNotComparable)
	assert.Contains(t, err.Error(), "carried 0 notes of the task's journal and 1")

	// A run that stopped after its claim leaves the task in progress under the command's own lease: the
	// reset releases it, that the next claim be a claim and not a renewal; a lease another token holds
	// refuses the reset, and nothing is written.
	leases := func() int {
		ls, err := st.ListTaskLeases(t.Context(), b.ID)
		require.NoError(t, err)
		return len(ls)
	}
	require.Equal(t, 0, leases(), "a completed task holds no lease")
	require.NoError(t, eval.ResetSessionTask(t.Context(), svc, tok, "smoke"), "a task that is done is written open, no lease to release")
	_, err = svc.ClaimTask(t.Context(), tok, "smoke", eval.SessionTaskPath, "eval")
	require.NoError(t, err)
	require.Equal(t, 1, leases())
	other := &store.Token{ID: "cli:other", Name: "cli:other", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	require.Error(t, eval.ResetSessionTask(t.Context(), svc, other, "smoke"))
	v, err := svc.GetConcept(t.Context(), tok, "smoke", eval.SessionTaskPath)
	require.NoError(t, err)
	assert.Equal(t, okf.TaskInProgress, v.Status, "another holder's lease refuses the reset")
	assert.Equal(t, 1, leases())
	require.NoError(t, eval.ResetSessionTask(t.Context(), svc, tok, "smoke"))
	assert.Equal(t, 0, leases(), "the command's own lease is released")
	v, err = svc.GetConcept(t.Context(), tok, "smoke", eval.SessionTaskPath)
	require.NoError(t, err)
	assert.Equal(t, okf.TaskOpen, v.Status)
	code, out = runArgs(t, "eval", "session", "--profile", "curator")
	require.Equal(t, exitOK, code, out.stderr)
	var afresh eval.SessionProfile
	require.NoError(t, json.Unmarshal([]byte(out.stdout), &afresh))
	for _, call := range afresh.Calls {
		assert.Equal(t, "ok", call.Status, call.Tool)
	}

	code, out = runArgs(t, "eval", "session", "--slug", "nowhere")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "not stored")
	code, out = runArgs(t, "eval", "session", "--profile", "editor")
	assert.Equal(t, exitUsage, code)
	assert.Contains(t, out.stderr, "a profile is reader or curator")
}

// A journal that fills a claim: a claim reads the journal's head — its newest notes, as many as a claim
// reads — so from the run that fills it every claim carries the same number of other notes, and the count
// alone would let two documents stand against each other whose notes differ. The two claims' lines say the
// same number, and the compare — the function and the command — refuses them.
// With the test server: the store answers the claims.
func TestEvalSessionSaturatedJournal(t *testing.T) {
	clearSettings(t)
	t.Setenv("CAPSA_DATABASE_PER_BASE", "off")
	from := extendedDatabase(t)
	t.Setenv(envDatabaseURL, from.URL)
	smoke, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	code, out := runArgs(t, "import", "--dir", smoke, "--slug", "smoke")
	require.Equal(t, exitOK, code, out.stderr)

	// A run leaves a note and the next claim reads it back: the count a claim carries grows by one a run
	// until the head is full — then two claims one after the other carry the same number.
	var runs []*eval.SessionProfile
	for len(runs) < 2 || runs[len(runs)-1].Calls[4].Notes != runs[len(runs)-2].Calls[4].Notes {
		require.Less(t, len(runs), 40, "the journal did not fill a claim")
		code, out = runArgs(t, "eval", "session", "--profile", "curator")
		require.Equal(t, exitOK, code, out.stderr)
		var p eval.SessionProfile
		require.NoError(t, json.Unmarshal([]byte(out.stdout), &p))
		runs = append(runs, &p)
	}
	full, next := runs[len(runs)-2], runs[len(runs)-1]
	svc := serviceOn(t, from.URL)
	st := teststore.StoreOnDSN(t, from.URL)
	tok := &store.Token{ID: "cli:eval", Name: "cli:eval", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	b, err := svc.BundleForRow(t.Context(), tok, "smoke")
	require.NoError(t, err)
	task, err := st.GetConcept(t.Context(), b.ID, eval.SessionTaskPath)
	require.NoError(t, err)
	notes, err := st.CountTaskNotes(t.Context(), []int64{task.ID})
	require.NoError(t, err)
	assert.Equal(t, len(runs), notes[task.ID], "a run leaves a note in the task's journal")
	assert.Positive(t, next.Calls[4].Notes, "the claims carry the journal's head")
	assert.Greater(t, notes[task.ID], next.Calls[4].Notes, "a claim reads less than the journal holds: the head is full")

	_, err = eval.CompareSessions(full, next)
	require.ErrorIs(t, err, eval.ErrSessionNotComparable)
	assert.Contains(t, err.Error(), fmt.Sprintf("carried %d notes of the task's journal and %d", full.Calls[4].Notes, next.Calls[4].Notes))

	// The command: a usage error, as for two documents of one database whose claims carried fewer notes.
	dir := t.TempDir()
	write := func(name string, p *eval.SessionProfile) string {
		raw, err := json.Marshal(p)
		require.NoError(t, err)
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, raw, 0o644))
		return path
	}
	code, out = runArgs(t, "eval", "session", "--before", write("before.json", full), "--after", write("after.json", next))
	assert.Equal(t, exitUsage, code)
	assert.Contains(t, out.stderr, "measured on a database each")
}

// toolsOf is the tools of a profile's calls, in their order.
func toolsOf(calls []eval.SessionCall) []string {
	names := make([]string, 0, len(calls))
	for _, call := range calls {
		names = append(names, call.Tool)
	}
	return names
}
