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
	// A task in a subdirectory: the values are ids, not links relative to the
	// file, so "tasks/b" is tasks/b wherever the task lives.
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
	// The parser's view stays untouched: a task without a status is "stable"
	// to OKF, and so not current knowledge is false for it — the exclusion
	// from the default listing comes from the type, not from the status.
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

	// The export side of the round trip: the key survives a parse untouched,
	// as written, because the frontmatter is kept as parsed and the file
	// verbatim.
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

func TestSkillName(t *testing.T) {
	for name, tc := range map[string]struct {
		frontmatter string
		want        string
	}{
		wantAbsent:   {"type: Skill\n", ""},
		"null":       {"type: Skill\nname:\n", ""},
		"plain":      {"type: Skill\nname: deploy\n", skillDeploy},
		"quoted":     {"type: Skill\nname: 'deploy app'\n", "deploy app"},
		"padded":     {"type: Skill\nname:  deploy \n", skillDeploy},
		"number":     {"type: Skill\nname: 7\n", "7"},
		"list":       {"type: Skill\nname: [a, b]\n", "[a b]"},
		"other type": {"type: Playbook\nname: deploy\n", skillDeploy},
	} {
		t.Run(name, func(t *testing.T) {
			c := parse(t, "skills/x", fmOpen+tc.frontmatter+fmOpen)
			assert.Equal(t, tc.want, c.SkillName())
		})
	}

	for name, tc := range map[string]struct {
		in   string
		want bool
	}{
		"letters":        {skillDeploy, true},
		"digits":         {"b2b", true},
		"hyphens":        {"deploy-app-v2", true},
		"single letter":  {"a", true},
		"64":             {"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", true},
		"65":             {"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", false},
		reasonEmpty:      {"", false},
		"upper case":     {deployCap, false},
		"space":          {"deploy app", false},
		"underscore":     {"deploy_app", false},
		"slash":          {"skills/deploy", false},
		"dot":            {"deploy.md", false},
		"cyrillic":       {"деплой", false},
		"leading hyphen": {"-deploy", true},
		"only hyphens":   {"--", true},
	} {
		t.Run("valid "+name, func(t *testing.T) {
			assert.Equal(t, tc.want, ValidSkillName(tc.in), tc.in)
		})
	}
}
