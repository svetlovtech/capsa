package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/eval"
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
}

// A run makes the profile's calls in process against the configured store: the reader's four, the curator's
// seven, the search by the words alone — no model is called, and the document says so. The document is answered
// and written with -o; a bundle not stored is a failure naming the import; a profile unknown is a usage error.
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

	code, out = runArgs(t, "eval", "session", "--slug", "nowhere")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "not stored")
	code, out = runArgs(t, "eval", "session", "--profile", "editor")
	assert.Equal(t, exitUsage, code)
	assert.Contains(t, out.stderr, "a profile is reader or curator")
}

// toolsOf is the tools of a profile's calls, in their order.
func toolsOf(calls []eval.SessionCall) []string {
	names := make([]string, 0, len(calls))
	for _, call := range calls {
		names = append(names, call.Tool)
	}
	return names
}
