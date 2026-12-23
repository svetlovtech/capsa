package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// lines is what a command printed on stdout, a line an item.
func lines(out captured) []string {
	return strings.Split(strings.TrimSuffix(out.stdout, "\n"), "\n")
}

// TestHookSessionStartFailsOpen: no token, no configuration, no server, an inactive token: the last line
// stands, the reason is one line on stderr, the exit is 0, and no secret is printed.
func TestHookSessionStartFailsOpen(t *testing.T) {
	clearSettings(t)
	t.Setenv("ENV_FILE", t.TempDir()+"/none.env")

	code, out := runArgs(t, cmdHook, cmdHookSession)
	assert.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, hookResumeLine+"\n", out.stdout)
	assert.Equal(t, "capsa hook session-start: CAPSA_TOKEN is not set\n", out.stderr)

	t.Setenv(tokenEnv, "mem_quietly_a_token")
	code, out = runArgs(t, cmdHook, cmdHookSession)
	assert.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, hookResumeLine+"\n", out.stdout)
	assert.Equal(t, "capsa hook session-start: the configuration could not be read\n", out.stderr)

	t.Setenv(envDatabaseURL, "postgres://nobody@127.0.0.1:1/capsa")
	code, out = runArgs(t, cmdHook, cmdHookSession)
	assert.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, hookResumeLine+"\n", out.stdout)
	assert.Equal(t, "capsa hook session-start: the database could not be reached\n", out.stderr)
	assert.NotContains(t, out.stderr, "nobody", "the server's message is never the reason")

	scratch(t)
	code, out = runArgs(t, cmdHook, cmdHookSession)
	assert.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, hookResumeLine+"\n", out.stdout)
	assert.Equal(t, "capsa hook session-start: CAPSA_TOKEN is not an active token\n", out.stderr)
	assert.NotContains(t, out.stderr+out.stdout, "mem_quietly_a_token")
}

// A token that is unknown or revoked is named; a read that failed names the database.
func TestHookAuthReason(t *testing.T) {
	unknown := fmt.Errorf("authenticate: %w", service.ErrNotFound)
	revoked := fmt.Errorf("authenticate: %w: token agent is revoked", service.ErrForbidden)
	assert.Equal(t, "CAPSA_TOKEN is not an active token", authReason(unknown))
	assert.Equal(t, "CAPSA_TOKEN is not an active token", authReason(revoked))
	assert.Equal(t, "the database could not be reached", authReason(errors.New("connection refused")))
	assert.Equal(t, "the database could not be reached", authReason(context.DeadlineExceeded))
}

func TestHookUsageErrors(t *testing.T) {
	clearSettings(t)
	t.Setenv("ENV_FILE", t.TempDir()+"/none.env")
	cases := [][]string{
		{cmdHook, cmdHookSession, flagFormat, "xml"},
		{cmdHook, cmdHookSession, "--limit", "101"},
		{cmdHook, cmdHookSession, "--limit", "-1"},
		{cmdHook, cmdHookPreCompact, flagBundle, slugSmoke},
		{cmdHook, cmdHookPreCompact, "extra"},
		{cmdHook, "no-such-hook"},
	}
	for _, args := range cases {
		code, out := runArgs(t, args...)
		assert.Equal(t, exitUsage, code, "%v: %s", args, out.stderr)
		assert.Empty(t, out.stdout, args)
	}
}

// With a server and a token the brief names the token and the bundle's changes in both formats,
// in at most 40 lines, and never the token itself.
func TestHookSessionStartPrintsTheBrief(t *testing.T) {
	clearSettings(t)
	scratch(t)
	smoke, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	code, out := runArgs(t, cmdImport, flagDir, smoke, flagSlug, slugSmoke)
	require.Equal(t, exitOK, code, out.stderr)
	code, out = runArgs(t, cmdToken, cmdTokenCreate, flagName, "agent", "--scopes", "read")
	require.Equal(t, exitOK, code, out.stderr)
	plain, _ := mustJSON(t, out)[cmdToken].(string)
	t.Setenv(tokenEnv, plain)

	code, out = runArgs(t, cmdHook, cmdHookSession, flagBundle, slugSmoke)
	require.Equal(t, exitOK, code, out.stderr)
	assert.Empty(t, out.stderr)
	got := lines(out)
	assert.LessOrEqual(t, len(got), hookLines)
	assert.Equal(t, hookResumeLine, got[len(got)-1])
	assert.Contains(t, got[0], "token agent")
	assert.Contains(t, out.stdout, slugSmoke+"/")
	assert.NotContains(t, out.stdout, plain)
	assert.NotContains(t, out.stdout, "unanswered", "no search of the window found nothing: the brief says nothing of it")

	code, out = runArgs(t, cmdHook, cmdHookSession, flagBundle, slugSmoke, flagFormat, "json")
	require.Equal(t, exitOK, code, out.stderr)
	doc := mustJSON(t, out)
	token, _ := doc["token"].(map[string]any)
	assert.Equal(t, "agent", token["name"])
	assert.NotEmpty(t, doc["changes"])
	assert.NotContains(t, out.stdout, plain)
	assert.NotContains(t, doc, "unanswered", "nothing and no error when the count is zero")

	// The tasks are listed only while the tasks plugin is on: off, one line says so where the list stands.
	t.Setenv("CAPSA_PLUGINS", "none")
	code, out = runArgs(t, cmdHook, cmdHookSession, flagBundle, slugSmoke)
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, lines(out), "tasks: "+hookTasksOff)
	assert.Contains(t, out.stdout, "changes, newest first:", "the rest of the brief stands")
	code, out = runArgs(t, cmdHook, cmdHookSession, flagBundle, slugSmoke, flagFormat, "json")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Nil(t, mustJSON(t, out)["tasks"])
}

// TestUnansweredTextIsOneLine: the counts of the window and the first words of the list, each cut where it is
// too long for a line.
func TestUnansweredTextIsOneLine(t *testing.T) {
	long := strings.Repeat("я", unansweredWord+10)
	// The counts are of searches: a word asked four times with nothing found is four of them behind one line.
	got := unansweredText(&service.UnansweredBrief{Days: 7, Searches: 12, Empty: 5, Weak: 1, Rows: []service.QueryMissView{
		{Query: "deploys", Times: 4}, {Query: long, Times: 1},
	}})
	assert.Equal(t, "unanswered, last 7 days: 6 of 12 searches (5 found nothing, 1 weakly); deploys ×4; "+strings.Repeat("я", unansweredWord)+"… ×1", got)
	assert.Equal(t, "unanswered, last 1 day: 1 of 1 searches (1 found nothing, 0 weakly)",
		unansweredText(&service.UnansweredBrief{Days: 1, Searches: 1, Empty: 1}))
	assert.Equal(t, "short", cutWord("short"))
}

// TestUnansweredTextFoldsTheLinesOfASearch: a search written on many lines is one line of the brief — a run of
// white space, a line break among the rest, is one space before the cut.
func TestUnansweredTextFoldsTheLinesOfASearch(t *testing.T) {
	breaks := strings.Repeat("\n", 60)
	got := unansweredText(&service.UnansweredBrief{Days: 7, Searches: 1, Empty: 1, Weak: 0, Rows: []service.QueryMissView{
		{Query: "a" + breaks + "b", Times: 1},
	}})
	assert.Equal(t, "unanswered, last 7 days: 1 of 1 searches (1 found nothing, 0 weakly); a b ×1", got)
	assert.NotContains(t, got, "\n")
	assert.Equal(t, "a b c", cutWord("a\r\n  b\t c"), "a carriage return, spaces and a tab are runs of white space alike")
	// The cut is after the fold: the line has the word's characters, the space among them.
	cut := cutWord("a" + breaks + strings.Repeat("я", unansweredWord))
	assert.Equal(t, "a "+strings.Repeat("я", unansweredWord-2)+"…", cut)
	assert.Equal(t, "", cutWord(" \n\t "))
}

// TestResumeTextWithTheUnansweredFitsItsLines: the line of the unanswered searches is one of the forty, before
// what was not read and the skill's.
func TestResumeTextWithTheUnansweredFitsItsLines(t *testing.T) {
	now := time.Date(2026, 12, 9, 6, 0, 0, 0, time.UTC)
	at := now.Add(-3 * time.Hour)
	b := &service.ResumeBrief{Token: service.ResumeToken{Name: "agent"}, Unread: []string{"tasks: no bundle named"},
		Unanswered: &service.UnansweredBrief{Days: 7, Searches: 12, Empty: 4, Weak: 1, Rows: []service.QueryMissView{{Query: "deploys", Times: 4}}}}
	for i := range 40 {
		b.Tasks = append(b.Tasks, service.ResumeTask{Path: fmt.Sprintf("tasks/%02d", i), Status: "open", ChangedAt: &at})
		b.Changes = append(b.Changes, store.Change{At: at, Kind: "concept.put", Bundle: "kb", Path: fmt.Sprintf("concepts/%02d", i)})
	}

	got := strings.Split(strings.TrimSuffix(resumeText(b, service.MaxResumeLimit, now, false), "\n"), "\n")
	assert.LessOrEqual(t, len(got), hookLines)
	assert.Equal(t, "unanswered, last 7 days: 5 of 12 searches (4 found nothing, 1 weakly); deploys ×4", got[len(got)-3])
	assert.Equal(t, "not read: tasks: no bundle named", got[len(got)-2])
	assert.Equal(t, hookResumeLine, got[len(got)-1])
}

// A brief read at the largest limit still fits its lines: the two lists share what the others
// leave, seventeen each.
func TestResumeTextFitsItsLines(t *testing.T) {
	now := time.Date(2026, 12, 9, 6, 0, 0, 0, time.UTC)
	at := now.Add(-3 * time.Hour)
	b := &service.ResumeBrief{Token: service.ResumeToken{Name: "agent"}}
	for i := range 40 {
		b.Tasks = append(b.Tasks, service.ResumeTask{Path: fmt.Sprintf("tasks/%02d", i), Status: "open", ChangedAt: &at})
		b.Changes = append(b.Changes, store.Change{At: at, Kind: "concept.put", Bundle: "kb", Path: fmt.Sprintf("concepts/%02d", i)})
	}
	b.Unread = []string{"changes: failed"}

	got := strings.Split(strings.TrimSuffix(resumeText(b, service.MaxResumeLimit, now, false), "\n"), "\n")
	require.Len(t, got, hookLines-1)
	assert.Equal(t, hookResumeLine, got[len(got)-1])
	assert.Contains(t, got[1], "tasks: 40, showing 17")
	assert.Contains(t, got[2], "3h ago")
	assert.Equal(t, "changes, newest first: 40, showing 17", got[19])
	assert.Equal(t, "2026-12-09T03:00Z, 3h ago  concept.put  kb/concepts/00", strings.TrimSpace(got[20]))
	assert.Equal(t, "not read: changes: failed", got[len(got)-2])

	got = strings.Split(strings.TrimSuffix(resumeText(b, 0, now, false), "\n"), "\n")
	assert.Len(t, got, 25, "the default limit: ten of each list")
}

func TestHookPreCompactNamesTheSkill(t *testing.T) {
	clearSettings(t)
	t.Setenv("ENV_FILE", t.TempDir()+"/none.env")
	code, out := runArgs(t, cmdHook, cmdHookPreCompact)
	assert.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, hookCheckpointLine+"\n", out.stdout)
	assert.Empty(t, out.stderr)
}

// With --summary the hook prints the instruction for a compaction summary: its first line, at most ten
// lines, and a last line that names the resume skill. It asks for no tool and names no host.
func TestHookPreCompactSummaryIsAnInstruction(t *testing.T) {
	clearSettings(t)
	t.Setenv("ENV_FILE", t.TempDir()+"/none.env")
	code, out := runArgs(t, cmdHook, cmdHookPreCompact, flagSummary)
	require.Equal(t, exitOK, code, out.stderr)
	assert.Empty(t, out.stderr)
	assert.Equal(t, strings.Join(hookSummary, "\n")+"\n", out.stdout)

	got := lines(out)
	assert.LessOrEqual(t, len(got), summaryLines)
	assert.Equal(t, hookSummary[0], got[0])
	assert.Equal(t, hookSummaryLast, got[len(got)-1])
	assert.Contains(t, got[len(got)-1], hookResumeSkill)
	for _, named := range []string{"memory_", "task_", "claude", "codex", "opencode"} {
		assert.NotContains(t, strings.ToLower(out.stdout), named)
	}
}
