package mcp

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The answers' ratchet. The catalog's bytes are kept to a file (catalog_test.go); nothing held an answer —
// the default page of a search weighed 17 KB before the listing of five keys, and no test said so. So for
// every tool of the default catalog a fixed call is made on the fixture's stand and the bytes of its answer
// are kept in answersKept: the JSON a client reads — the first content's text, what the byte budget measures.
// An answer may grow by a tenth of what it weighed, or by answerGrowthFloor bytes where a tenth is less —
// the smaller an answer, the more a changed word weighs beside it — and no further, until the file is
// re-kept and the pull request says why. A call may not be changed for a lighter one unnoticed: the call's
// text is kept beside its bytes.
const answersKept = "testdata/answers_bytes.json"

// answerGrowthHundredths is the part of a kept answer an answer may grow by: a tenth.
const answerGrowthHundredths = 10

// answerGrowthFloor is the least an answer may grow by, in bytes: where a tenth of a kept answer is less
// than this, this is the allowance.
const answerGrowthFloor = 256

// answersKeep says whether the file is re-kept: CAPSA_ANSWERS_KEEP=1 go test -run TestAnswersBytes
// ./internal/mcp/ — the catalog's way (CAPSA_CATALOG_KEEP).
func answersKeep() bool { return os.Getenv("CAPSA_ANSWERS_KEEP") != "" }

// answerCall is one fixed call as the kept file holds it: the tool, its arguments as text — a stand's
// address written as answerStand — and the bytes of its answer.
type answerCall struct {
	Tool  string `json:"tool"`
	Call  string `json:"call"`
	Bytes int    `json:"bytes"`
}

// answerStand stands in the kept file for the address of the stand a call fetches from: made when the test
// runs, and never the answer's.
const answerStand = "<stand>"

// answersFile is the kept file: the calls in the order the test makes them.
type answersFile struct {
	Calls []answerCall `json:"calls"`
}

// encodeAnswers writes the kept file: a call a line, compact — a change is one line of a pull request's diff.
func encodeAnswers(f answersFile) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("{\n  \"calls\": [\n")
	for i, c := range f.Calls {
		if i > 0 {
			b.WriteString(",\n")
		}
		call, err := json.Marshal(c.Call)
		if err != nil {
			return nil, err
		}
		// The three json.Marshal escapes — <, > and & — written as they are: the file is read, not sent.
		text := strings.NewReplacer("\\u003c", "<", "\\u003e", ">", "\\u0026", "&").Replace(string(call))
		fmt.Fprintf(&b, "    {\"tool\": %q, \"call\": %s, \"bytes\": %d}", c.Tool, text, c.Bytes)
	}
	b.WriteString("\n  ]\n}\n")
	return b.Bytes(), nil
}

// readAnswers is the kept file at path, and it must be the file encodeAnswers writes.
func readAnswers(path string) (answersFile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return answersFile{}, err
	}
	var kept answersFile
	if err := json.Unmarshal(raw, &kept); err != nil {
		return answersFile{}, err
	}
	again, err := encodeAnswers(kept)
	if err != nil {
		return answersFile{}, err
	}
	if !bytes.Equal(raw, again) {
		return answersFile{}, errors.New(path + " is not as the test writes it: rewrite it with CAPSA_ANSWERS_KEEP=1")
	}
	return kept, nil
}

// writeAnswers re-keeps the file at path.
func writeAnswers(t *testing.T, path string, f answersFile) {
	t.Helper()
	raw, err := encodeAnswers(f)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, raw, 0o644))
}

// answerMost is the most an answer may weigh: the kept bytes, and the larger of a tenth of them and the
// floor.
func answerMost(kept int) int {
	return kept + max(kept*answerGrowthHundredths/100, answerGrowthFloor)
}

// answersRatchet holds today's answers to the kept file: the calls are the file's, tool for tool and text
// for text, in its order; no answer weighs more than answerMost of its kept bytes; every tool of the listing
// has a call, and no call names a tool outside it. The lines are the refusals; none is a pass.
func answersRatchet(kept, live []answerCall, listed []string) []string {
	var lines []string
	if len(kept) != len(live) {
		lines = append(lines, fmt.Sprintf("the file keeps %d calls; the test makes %d — re-keep it", len(kept), len(live)))
	}
	// The listing is held to the file, as a client is: every listed tool has its call there.
	for _, name := range listed {
		if !slices.ContainsFunc(kept, func(k answerCall) bool { return k.Tool == name }) {
			lines = append(lines, name+" is listed and the file keeps no call of it: add its call and re-keep the file")
		}
	}
	for _, k := range kept {
		if !slices.Contains(listed, k.Tool) {
			lines = append(lines, fmt.Sprintf("the file keeps a call of %s, which the listing does not have", k.Tool))
		}
	}
	for i := range min(len(kept), len(live)) {
		k, l := kept[i], live[i]
		if k.Tool != l.Tool || k.Call != l.Call {
			lines = append(lines, fmt.Sprintf("call %d is not the file's: the file keeps %s %s; the test makes %s %s", i+1, k.Tool, k.Call, l.Tool, l.Call))
			continue
		}
		if l.Bytes > answerMost(k.Bytes) {
			lines = append(lines, fmt.Sprintf("%s %s: the answer grew past its bound — kept %d bytes, now %d (%+d); at most %d (a tenth, or %d bytes) — measure, cut, or re-keep the file and say why",
				l.Tool, l.Call, k.Bytes, l.Bytes, l.Bytes-k.Bytes, answerMost(k.Bytes), answerGrowthFloor))
		}
	}
	return lines
}

// answersLive makes the fixed calls on the fixture's stand, in the order the file keeps them, and answers
// each with the bytes of its answer. The stand is the fixture's: a bundle of six concepts — three notes, one
// linking to another; a how-to of sections and an old one to merge into it; an old note to deprecate — and,
// as the calls go, a note trashed and brought back, a note stored, edited and moved; a document fetched from a stand and an
// asset's bytes, both by memory_attach; a task created, claimed, noted and completed. The reads are the
// reader's, the writes the writer's; the listing and the feed are asked at the end, when the stand is whole.
func answersLive(t *testing.T, f *fixture) []answerCall {
	t.Helper()
	for _, c := range []struct{ path, content string }{
		{"notes/a", "---\ntype: Note\ntitle: A\n---\n# A\n\n" + strings.Repeat("Alpha one. ", 200) + "\n\nSee [B](/notes/b.md).\n"},
		{"notes/b", "---\ntype: Note\ntitle: B\n---\n# B\n\n" + strings.Repeat("Beta two. ", 200)},
		{"notes/c", "---\ntype: Note\ntitle: C\n---\n# C\n\n" + strings.Repeat("Gamma three. ", 200)},
		{"runbooks/restore", "---\ntype: How-to\ntitle: Restore\n---\n# Restore\n\nIntro.\n\n## Backup\n\nTake the backup first.\n\n## Verify\n\nCheck the answer.\n"},
		{"notes/old", "---\ntype: Note\ntitle: Old\n---\n# Old\n\nThe old way.\n"},
		{"notes/restore-old", "---\ntype: How-to\ntitle: Restore old\n---\n# Restore old\n\nThe old way.\n\n## Rollback\n\nRun the rollback script.\n"},
	} {
		f.put(t, opsBundle, c.path, c.content)
	}
	f.svc.SetFileDir(t.TempDir())
	src := fileServer(t, "harbour.txt", attachBytes)
	attachSrv, _ := f.attachServer(t, hostOf(src))
	r := f.endpoint(t, f.plain[tokenReader])
	w := f.endpoint(t, f.plain[tokenWriter])
	a := &endpoint{t: t, url: served(t, attachSrv), token: f.plain[tokenWriter]}
	var live []answerCall
	call := func(e *endpoint, tool, args string) {
		t.Helper()
		env, text := e.call(tool, args)
		require.False(t, env.Result.IsError, "%s failed: %s", tool, text)
		assert.True(t, json.Valid([]byte(text)), "%s answers JSON", tool)
		live = append(live, answerCall{Tool: tool, Call: strings.ReplaceAll(args, src.URL, answerStand), Bytes: len(text)})
	}
	call(r, toolMemoryWhoami, `{}`)
	call(r, toolMemorySearch, `{"bundle":"ops","query":"alpha"}`)
	call(r, toolMemoryContext, `{"bundle":"ops","query":"rollback"}`)
	call(r, toolMemoryRead, `{"bundle":"ops","paths":["runbooks/restore","notes/b"],"query":"backup"}`)
	call(r, toolMemoryGet, `{"bundle":"ops","path":"runbooks/restore"}`)
	call(r, toolMemoryGet, `{"bundle":"ops","paths":["notes/a","notes/b","notes/c","notes/old","notes/restore-old"]}`)
	call(r, toolMemoryLinks, `{"bundle":"ops","path":"notes/a"}`)
	call(w, toolMemoryStore, `{"bundle":"ops","path":"notes/new","content":"---\ntype: Note\ntitle: New\n---\n# New\n\nA new note.\n"}`)
	call(w, toolMemoryEdit, `{"bundle":"ops","path":"notes/new","section":"New","content":"A new note, edited."}`)
	call(a, toolAttach, `{"bundle":"ops","url":"`+src.URL+`/harbour.txt"}`)
	call(w, toolAttach, `{"bundle":"ops","path":"harbour/notes.txt","content_base64":"`+base64.StdEncoding.EncodeToString(attachBytes)+`","mime_type":"text/plain","title":"The notes"}`)
	call(r, toolFile, `{"bundle":"ops","path":"harbour/notes"}`)
	call(w, toolMemoryDeprecate, `{"bundle":"ops","path":"notes/old","superseded_by":"runbooks/restore"}`)
	call(w, toolMemoryMove, `{"bundle":"ops","path":"notes/new","to":"notes/moved"}`)
	call(w, toolMemoryMerge, `{"bundle":"ops","keep":"runbooks/restore","drop":"notes/restore-old"}`)
	trash(t, f, opsBundle, "notes/c")
	call(w, toolMemoryRestore, `{"bundle":"ops","path":"notes/c"}`)
	call(r, toolOKFLint, `{"bundle":"ops"}`)
	call(r, toolMemoryHealth, `{"bundle":"ops"}`)
	call(w, toolTaskCreate, `{"bundle":"ops","title":"Write the changelog","body":"1. List the changes\n"}`)
	call(r, toolTaskList, `{"bundle":"ops"}`)
	call(w, toolTaskClaim, `{"bundle":"ops","path":"tasks/write-the-changelog"}`)
	call(w, toolTaskNote, `{"bundle":"ops","path":"tasks/write-the-changelog","text":"Halfway."}`)
	call(w, toolTaskUpdate, `{"bundle":"ops","path":"tasks/write-the-changelog","action":"complete"}`)
	call(r, toolMemoryMap, `{"bundle":"ops"}`)
	call(r, toolMemoryStart, `{"queue":true,"health":true}`)
	call(r, toolMemoryList, `{"bundle":"ops"}`)
	call(r, toolMemoryChanges, `{"bundle":"ops","since":0}`)
	call(r, toolMemoryDigest, `{"bundle":"ops","since":0}`)
	call(r, toolMemoryDiff, `{"bundle":"ops","path":"runbooks/restore"}`)
	return live
}

// defaultCatalog is the names of the tools the fixture's server lists to a token of every scope: the
// default catalog, groups and all.
func defaultCatalog(t *testing.T, f *fixture) []string {
	t.Helper()
	status, env := f.endpoint(t, f.plain[tokenAdmin]).rpc("tools/list", "")
	require.Equal(t, http.StatusOK, status)
	names := make([]string, 0, len(env.Result.Tools))
	for _, tool := range env.Result.Tools {
		names = append(names, tool.Name)
	}
	return names
}

// TestAnswersBytes holds every tool's answer to the kept file: the default catalog's listing is asked of
// the fixture's server, every call of the file is made as the file keeps it, and no answer weighs more than
// its bound.
func TestAnswersBytes(t *testing.T) {
	f := newFixture(t)
	listed := defaultCatalog(t, f)
	live := answersLive(t, f)
	if answersKeep() {
		writeAnswers(t, answersKept, answersFile{Calls: live})
		t.Logf("%s is written: %d calls — commit it", answersKept, len(live))
	}
	kept, err := readAnswers(answersKept)
	require.NoError(t, err)
	for _, line := range answersRatchet(kept.Calls, live, listed) {
		t.Error(line)
	}
}

// The ratchet itself, without a server: a tenth passes and one byte beyond it fails where a tenth is more
// than the floor; the floor passes where a tenth is less than it, and one byte beyond the floor fails; a
// lighter answer passes; a listed tool without a call fails, and a call of a tool the listing does not have;
// a call changed for another fails, tool or text; and the file re-kept is the file read back — a file not as
// the test writes it is refused.
func TestAnswersRatchet(t *testing.T) {
	kept := []answerCall{{Tool: "a", Call: `{}`, Bytes: 10000}, {Tool: "b", Call: `{"x":1}`, Bytes: 1000}, {Tool: "c", Call: `{}`, Bytes: 100000}}
	listed := []string{"a", "b", "c"}
	at := func(i, size int) []answerCall {
		live := slices.Clone(kept)
		live[i].Bytes = size
		return live
	}
	for name, tc := range map[string]struct {
		live  []answerCall
		lines int
	}{
		"the kept bytes pass":                          {at(0, 10000), 0},
		"a tenth passes":                               {at(0, 11000), 0},
		"one byte beyond a tenth fails":                {at(0, 11001), 1},
		"the floor passes where a tenth is less":       {at(1, 1256), 0},
		"one byte beyond the floor fails":              {at(1, 1257), 1},
		"a lighter answer passes":                      {at(2, 90000), 0},
		"a tenth of a large answer passes":             {at(2, 110000), 0},
		"one byte beyond a tenth of a large one fails": {at(2, 110001), 1},
	} {
		t.Run(name, func(t *testing.T) {
			lines := answersRatchet(kept, tc.live, listed)
			if tc.lines == 0 {
				assert.Empty(t, lines)
			} else {
				require.Len(t, lines, tc.lines)
				assert.Contains(t, lines[0], "grew past its bound")
			}
		})
	}
	// The listing and the file name the same tools.
	missing := answersRatchet(kept[:2], kept[:2], listed)
	require.Len(t, missing, 1)
	assert.Contains(t, missing[0], "c is listed and the file keeps no call of it")
	stray := answersRatchet(kept, kept, listed[:2])
	require.Len(t, stray, 1)
	assert.Contains(t, stray[0], "the listing does not have")
	// A call changed is not the file's; a call more or fewer is named.
	changed := slices.Clone(kept)
	changed[0] = answerCall{Tool: "a", Call: `{"lighter":true}`, Bytes: 1000}
	lines := answersRatchet(kept, changed, listed)
	require.Len(t, lines, 1)
	assert.Contains(t, lines[0], "call 1 is not the file's")
	changed[1] = answerCall{Tool: "z", Call: `{"x":1}`, Bytes: 100}
	assert.Len(t, answersRatchet(kept, changed, listed), 2, "a tool changed is not the file's, and the call after it is not either")
	one := answersRatchet(kept[:2], kept, listed)
	require.Len(t, one, 2)
	assert.Contains(t, one[0], "the file keeps 2 calls; the test makes 3")
	assert.Contains(t, one[1], "c is listed and the file keeps no call of it")

	// The re-keep: the file written is the file read back, and only the file as the test writes it reads.
	path := filepath.Join(t.TempDir(), "answers.json")
	writeAnswers(t, path, answersFile{Calls: kept})
	read, err := readAnswers(path)
	require.NoError(t, err)
	assert.Equal(t, kept, read.Calls)
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, bytes.ReplaceAll(raw, []byte("\n"), []byte(" ")), 0o644))
	_, err = readAnswers(path)
	require.Error(t, err, "a file not as the test writes it is refused")
	assert.Contains(t, err.Error(), "CAPSA_ANSWERS_KEEP=1")
}
