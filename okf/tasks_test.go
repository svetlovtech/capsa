package okf

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func parse(t *testing.T, id, content string) *Concept {
	t.Helper()
	c, err := ParseConcept(id, "", []byte(content))
	if err != nil {
		t.Fatalf("parse %s: %v", id, err)
	}
	return c
}

func TestNormalizeDependency(t *testing.T) {
	for name, tc := range map[string]struct {
		in   string
		want string
		ok   bool
	}{
		"concept id":            {tasksA, tasksA, true},
		"leading slash":         {"/tasks/a", tasksA, true},
		"md suffix":             {"tasks/a.md", tasksA, true},
		"slash and md suffix":   {"/tasks/a.md", tasksA, true},
		"fragment":              {"/tasks/a.md#steps", tasksA, true},
		"dot slash":             {"./a", "a", true},
		"percent-encoded":       {"tasks/my%20task.md", "tasks/my task", true},
		"cleaned inside":        {"tasks/x/../a", tasksA, true},
		reasonEmpty:             {"", "", false},
		"blank":                 {"   ", "", false},
		"md only":               {".md", "", false},
		"url":                   {"https://example.com/a.md", "", false},
		"escapes the bundle":    {"../a", "", false},
		"escapes and returns":   {"../../tasks/a", "", false},
		"reserved index":        {"tasks/index.md", "", false},
		"reserved log":          {"/log.md", "", false},
		"hidden path":           {".hidden/a.md", "", false},
		"hidden file":           {"tasks/.a.md", "", false},
		"not markdown":          {"tasks/a.txt", "tasks/a.txt", true},
		"trailing slash only":   {"/", "", false},
		"protocol-relative url": {"//example.com/a.md", "", false},
	} {
		t.Run(name, func(t *testing.T) {
			got, ok := NormalizeDependency(tc.in)
			assert.Equal(t, tc.ok, ok, "in scope")
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestDependsOn(t *testing.T) {
	for name, tc := range map[string]struct {
		frontmatter string
		want        []string
	}{
		wantAbsent:        {"type: Task\n", nil},
		"null":            {"type: Task\nx-capsa-depends-on:\n", nil},
		"empty string":    {"type: Task\nx-capsa-depends-on: ''\n", nil},
		"empty list":      {"type: Task\nx-capsa-depends-on: []\n", nil},
		"one scalar":      {"type: Task\nx-capsa-depends-on: tasks/a\n", []string{tasksA}},
		"list of one":     {"type: Task\nx-capsa-depends-on: [tasks/a]\n", []string{tasksA}},
		"normalized":      {"type: Task\nx-capsa-depends-on: [/tasks/a.md, tasks/b, ./c.md#x]\n", []string{tasksA, tasksB, "c"}},
		"order kept":      {"type: Task\nx-capsa-depends-on: [z, a, m]\n", []string{"z", "a", "m"}},
		"duplicates":      {"type: Task\nx-capsa-depends-on: [tasks/a, /tasks/a.md, tasks/b]\n", []string{tasksA, tasksB}},
		"self":            {"type: Task\nx-capsa-depends-on: [tasks/x]\n", []string{"tasks/x"}},
		"invalid dropped": {"type: Task\nx-capsa-depends-on: [tasks/a, https://x.y/b.md, ../c, index.md, '']\n", []string{tasksA}},
		"non-strings":     {"type: Task\nx-capsa-depends-on: [tasks/a, 7, true, null]\n", []string{tasksA}},
		"mapping":         {"type: Task\nx-capsa-depends-on: {a: b}\n", nil},
		"other type":      {"type: Playbook\nx-capsa-depends-on: tasks/a\n", []string{tasksA}},
		"bare id slash":   {"type: Task\nx-capsa-depends-on: /a\n", []string{"a"}},
	} {
		t.Run(name, func(t *testing.T) {
			c := parse(t, "tasks/x", fmOpen+tc.frontmatter+"---\nbody\n")
			assert.Equal(t, tc.want, c.DependsOn())
		})
	}
	// A task in a subdirectory: the values are ids, not links relative to the file, so "tasks/b" is tasks/b wherever the task lives.
	c := parse(t, "work/2026/a", "---\ntype: Task\nx-capsa-depends-on: tasks/b\n---\n")
	assert.Equal(t, []string{tasksB}, c.DependsOn())
}

// The grammar of a login is defined once, and the linter and the write read it: one byte to 64, each a lower-case
// Latin letter, a digit or one of ".", "_", "@" and "-". Nothing is trimmed and no letter is folded here — the
// service folds what a caller sends before it asks.
func TestValidLogin(t *testing.T) {
	for name, tc := range map[string]struct {
		login string
		want  bool
	}{
		"empty":                        {"", false},
		"one letter":                   {"a", true},
		"every character":              {"a0._@-z9", true},
		"an upper-case letter":         {"Alice", false},
		"a space inside":               {"alice bob", false},
		"a space around":               {" alice ", false},
		"a line break":                 {"alice\nbob", false},
		"a character outside":          {"alice+bob", false},
		"a letter with an accent":      {"aliça", false},
		"a letter of another alphabet": {"алиса", false},
		"64 bytes":                     {strings.Repeat("a", 64), true},
		"65 bytes":                     {strings.Repeat("a", 65), false},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, ValidLogin(tc.login))
		})
	}
}

// A task carries one addressee or none: an absent key, a null, an empty and a blank value are nobody, and a value
// is read as written. A list, a mapping, a number, a boolean and a second line are another form, and so is a string
// outside the grammar of a login — an upper-case letter, a space, another character, past 64 bytes: no addressee,
// and malformed; a concept of another type carries none, whatever its file says.
func TestTaskAssign(t *testing.T) {
	for name, tc := range map[string]struct {
		frontmatter string
		want        string
		malformed   bool
	}{
		"absent":                          {"type: Task\n", "", false},
		"null":                            {"type: Task\nx-capsa-assign:\n", "", false},
		"empty string":                    {"type: Task\nx-capsa-assign: ''\n", "", false},
		"blank":                           {"type: Task\nx-capsa-assign: '  '\n", "", false},
		"one login":                       {"type: Task\nx-capsa-assign: alice\n", "alice", false},
		"64 bytes":                        {"type: Task\nx-capsa-assign: " + strings.Repeat("a", 64) + "\n", strings.Repeat("a", 64), false},
		"every character of the grammar":  {"type: Task\nx-capsa-assign: a0._@-z9\n", "a0._@-z9", false},
		"a space around":                  {"type: Task\nx-capsa-assign: ' alice '\n", "", true},
		"a space inside":                  {"type: Task\nx-capsa-assign: alice bob\n", "", true},
		"an upper-case letter":            {"type: Task\nx-capsa-assign: Alice\n", "", true},
		"a character outside the grammar": {"type: Task\nx-capsa-assign: alice+\n", "", true},
		"a letter of another alphabet":    {"type: Task\nx-capsa-assign: алиса\n", "", true},
		"65 bytes":                        {"type: Task\nx-capsa-assign: " + strings.Repeat("a", 65) + "\n", "", true},
		"list":                            {"type: Task\nx-capsa-assign: [alice, bob]\n", "", true},
		"list of one":                     {"type: Task\nx-capsa-assign: [alice]\n", "", true},
		"mapping":                         {"type: Task\nx-capsa-assign: {a: b}\n", "", true},
		"number":                          {"type: Task\nx-capsa-assign: 7\n", "", true},
		"boolean":                         {"type: Task\nx-capsa-assign: true\n", "", true},
		"second line":                     {"type: Task\nx-capsa-assign: |\n  alice\n  bob\n", "", true},
		"other type":                      {"type: Playbook\nx-capsa-assign: [alice]\n", "", false},
	} {
		t.Run(name, func(t *testing.T) {
			c := parse(t, "tasks/x", fmOpen+tc.frontmatter+"---\nbody\n")
			assert.Equal(t, tc.want, c.TaskAssign())
			assert.Equal(t, tc.malformed, c.TaskAssignMalformed())
		})
	}
}

func TestTaskStatus(t *testing.T) {
	for name, tc := range map[string]struct {
		typ, status string
		want        string
	}{
		wantAbsent:         {TaskType, "", TaskOpen},
		StatusStable:       {TaskType, StatusStable, TaskOpen},
		TaskOpen:           {TaskType, TaskOpen, TaskOpen},
		"in_progress":      {TaskType, "in_progress", TaskInProgress},
		"done":             {TaskType, "done", TaskDone},
		"failed":           {TaskType, "failed", TaskFailed},
		"cancelled":        {TaskType, "cancelled", TaskCancelled},
		"unknown is raw":   {TaskType, taskBlocked, taskBlocked},
		StatusDeprecated:   {TaskType, StatusDeprecated, StatusDeprecated},
		"not a task":       {playbookType, StatusStable, StatusStable},
		"not a task, open": {playbookType, TaskOpen, TaskOpen},
	} {
		t.Run(name, func(t *testing.T) {
			fm := "type: " + tc.typ + "\n"
			if tc.status != "" {
				fm += "status: " + tc.status + "\n"
			}
			c := parse(t, tasksA, fmOpen+fm+fmOpen)
			assert.Equal(t, tc.want, c.TaskStatus())
		})
	}
	// The parser's view stays untouched: a task without a status is "stable" to OKF; the exclusion from the default
	// listing comes from the type, not from the status.
	c := parse(t, tasksA, "---\ntype: Task\n---\n")
	assert.Equal(t, StatusStable, c.Status)
	assert.True(t, c.IsCurrent(), "an absent status is stable, which is current knowledge")
	assert.Equal(t, TaskOpen, TaskStatusOf(StatusStable), "the rule for a raw status, as a store row holds it")
	assert.Equal(t, TaskOpen, TaskStatusOf(TaskOpen))
	assert.Equal(t, taskBlocked, TaskStatusOf(taskBlocked))
	for _, s := range []string{TaskOpen, TaskInProgress, TaskDone, TaskFailed, TaskCancelled} {
		assert.True(t, IsTaskStatus(s), s)
	}
	for _, s := range []string{"", StatusStable, taskBlocked, "Done"} {
		assert.False(t, IsTaskStatus(s), "%q is not a task status", s)
	}
}

func TestEdgesDependsOn(t *testing.T) {
	root := writeBundle(t, map[string]string{
		"tasks/a.md": "---\ntype: Task\nstatus: open\nx-capsa-depends-on: [/tasks/b.md, tasks/c, /nope.md, https://x.y/d.md]\n---\nSee [c](/tasks/c.md).\n",
		"tasks/b.md": "---\ntype: Task\n---\n",
		"tasks/c.md": "---\ntype: Task\nx-capsa-depends-on: tasks/a\n---\n",
		"ops/x.md":   "---\ntype: Playbook\nx-capsa-depends-on: tasks/b\n---\n",
		indexName:    "---\nokf_version: \"0.3\"\n---\n- [a](tasks/a.md)\n",
	})
	b, err := ScanBundle(root)
	require.NoError(t, err)
	assert.ElementsMatch(t, []Edge{
		{From: tasksA, To: tasksB, Kind: EdgeDependsOn},
		{From: tasksB, To: tasksA, Kind: EdgeBlocks},
		{From: tasksA, To: tasksC, Kind: EdgeDependsOn},
		{From: tasksC, To: tasksA, Kind: EdgeBlocks},
		{From: tasksA, To: tasksC, Kind: EdgeLink},
		{From: tasksC, To: tasksA, Kind: EdgeDependsOn},
		{From: tasksA, To: tasksC, Kind: EdgeBlocks},
		{From: "ops/x", To: tasksB, Kind: EdgeDependsOn},
		{From: tasksB, To: "ops/x", Kind: EdgeBlocks},
	}, b.Edges(), "a dependency that is not a concept is not an edge; blocks is the reverse of depends_on and no file carries it")

	// The export side of the round trip: the key survives a parse untouched, since the frontmatter is kept as parsed.
	var a *Concept
	for _, c := range b.Concepts {
		if c.ID == tasksA {
			a = c
		}
	}
	require.NotNil(t, a)
	raw, _ := a.Frontmatter[DependsOnKey].([]any)
	assert.Equal(t, []any{"/tasks/b.md", tasksC, "/nope.md", "https://x.y/d.md"}, raw, "the key is kept exactly as written, broken entries included")
	assert.Contains(t, a.Content, "x-capsa-depends-on: [/tasks/b.md, tasks/c, /nope.md, https://x.y/d.md]\n")
}
