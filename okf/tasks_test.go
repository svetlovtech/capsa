package okf

import (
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

// entryName is a ULID: the 26 characters an entry's file is named by, under its task's directory.
const entryName = "01ARZ3NDEKTSV4RRFFQ69G5FAV"

// An entry names its task as a link does, from its own directory or the bundle root.
func TestEntryTask(t *testing.T) {
	for name, tc := range map[string]struct {
		dir, fm string
		want    string
		ok      bool
	}{
		"from the bundle root":      {tasksA, TaskKey + ": /tasks/a.md\n", tasksA, true},
		"from the entry's dir":      {tasksA, TaskKey + ": ../a.md\n", tasksA, true},
		"without the suffix":        {tasksA, TaskKey + ": ../a\n", tasksA, true},
		"another directory":         {"notes", TaskKey + ": /tasks/a\n", tasksA, true},
		"an id, as a link reads it": {"notes", TaskKey + ": tasks/a\n", "notes/tasks/a", true},
		wantAbsent:                  {"notes", "title: E\n", "", false},
		"empty":                     {"notes", TaskKey + ": \"\"\n", "", false},
		"a list":                    {"notes", TaskKey + ": [/tasks/a.md]\n", "", false},
		"a number":                  {"notes", TaskKey + ": 3\n", "", false},
		"external":                  {"notes", TaskKey + ": https://x.y/tasks/a.md\n", "", false},
		"escaping the bundle":       {"notes", TaskKey + ": ../../tasks/a.md\n", "", false},
	} {
		t.Run(name, func(t *testing.T) {
			c, err := ParseConcept("notes/e", tc.dir, []byte("---\ntype: "+TaskEntryType+"\n"+tc.fm+"---\nStep.\n"))
			require.NoError(t, err)
			got, ok := c.EntryTask()
			assert.Equal(t, tc.ok, ok, "names a task")
			assert.Equal(t, tc.want, got)
		})
	}
}

// An entry is a concept of the task's directory under a ULID, and okf's path rules take it: not reserved, not a
// dot-path, a concept file whose id drops the suffix. Its status is its file's, read as any concept's: the Task
// rules — the lifecycle statuses, a rank — are not an entry's.
func TestTaskEntryPathAndType(t *testing.T) {
	p := tasksA + "/" + entryName
	assert.True(t, IsConceptFile(p+".md"), "okf's path rules refuse nothing in an entry's path")
	assert.Equal(t, p, ConceptID(p+".md"))
	c := parse(t, p, "---\ntype: "+TaskEntryType+"\nstatus: "+StatusDraft+"\n"+TaskKey+": ../a.md\n---\nStep one.\n")
	assert.Equal(t, StatusDraft, c.TaskStatus(), "an entry is a draft by its file, never by a task's rule")
	assert.Nil(t, c.TaskRank(), "an entry has no place on a board")
	assert.Equal(t, TaskEntryType, c.Type)
	assert.NotEqual(t, TaskType, TaskEntryType, "the domain layer tells an entry by its type")
}
