package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

// hygieneFiles is the bundle the summary is read on, in path order: two
// folders under two types and two writers, a concept at the root, a Task —
// and every signal at least once. The path is the concept's id.
var hygieneFiles = []struct{ path, content string }{
	// One word, an unknown key, linked both ways with joy.
	{"services/chat.md", "---\ntype: Service\ntitle: chat\ndescription: The bridge\nowner: team-x\ngenerated: { by: agent:a, at: \"2026-06-20T00:00:00Z\" }\n---\n# chat\n\nSee [joy](joy.md).\n"},
	// No description, stale.
	{"services/joy.md", "---\ntype: Service\ntitle: The joy of the service\nstale_after: 2020-01-01\ngenerated: { by: agent:a, at: \"2026-06-20T00:00:00Z\" }\n---\n# joy\n\nBack to [chat](chat.md).\n"},
	// An island with two unknown keys.
	{"services/alone.md", "---\ntype: Service\ntitle: Lonely service\ndescription: Nobody links here\nowner: team-x\npriority: high\ngenerated: { by: agent:a, at: \"2026-06-20T00:00:00Z\" }\n---\n# alone\n\nNo links at all.\n"},
	// One word, no description, no generated, an unknown key, a dangling link.
	{"run/deploy.md", "---\ntype: How-to\ntitle: Deploy\npriority: high\n---\n# deploy\n\nSee [rollback](rollback.md) and [gone](gone.md).\n"},
	// A giant.
	{"run/rollback.md", "---\ntype: How-to\ntitle: Roll it back\ndescription: Undo a deploy\ngenerated: { by: human:b, at: \"2026-06-20T00:00:00Z\" }\n---\n# rollback\n\nSee [deploy](deploy.md).\n\n" + strings.Repeat("lorem ipsum ", 6000)},
	// An island with no generated.
	{"run/notes.md", "---\ntype: How-to\ntitle: Field notes\n---\n# notes\n"},
	// At the root, no generated, linked.
	{"glossary.md", "---\ntype: Term\ntitle: Glossary of terms\ndescription: The words we use\n---\n# glossary\n\nSee [chat](services/chat.md).\n"},
	// A Task is never an island, and never current knowledge.
	{"tasks/one.md", "---\ntype: Task\ntitle: Write the runbook\ndescription: The runbook of a deploy\nstatus: open\n---\n# one\n"},
}

// hygieneSecrets are what the summary must never carry nor log: titles, a
// description, a body's words and the values of the unknown keys.
var hygieneSecrets = []string{
	"Lonely service", "The joy of the service", "Roll it back", "Write the runbook",
	"Nobody links here", "No links at all", "team-x", "high", "lorem ipsum",
}

// A summary says where the mess is: the counts of the whole bundle, the rows
// by folder, by type and by writer, the keys most used, the most wanted
// target and the backlog — and nothing else leaves the service. A foreign
// bundle answers like an unknown one.
func TestHygieneOfAStoredBundle(t *testing.T) {
	var logs bytes.Buffer
	svc := New(store.New(testdb.New(t)), nil, slog.New(slog.NewTextHandler(&logs, nil)), Config{})
	writer := token(t, svc, store.ScopeWrite)
	for _, f := range hygieneFiles {
		_, _, err := svc.PutConcept(t.Context(), writer, "kb", f.path, f.content)
		require.NoError(t, err, f.path)
	}
	_, err := svc.Remember(t.Context(), writer, "kb", "a note that waits for its concept")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), writer, "other", "notes/jotted", "---\ntype: Note\ntitle: jotted\n---\n# jotted\n")
	require.NoError(t, err)
	reader := token(t, svc, store.ScopeRead)

	h, err := svc.Hygiene(t.Context(), reader, "kb")
	require.NoError(t, err)
	assert.Equal(t, "kb", h.Bundle)
	assert.Equal(t, 8, h.Concepts)
	assert.Equal(t, 7, h.Current, "a Task is not current knowledge")
	assert.Zero(t, h.Errors)
	assert.Positive(t, h.Infos)
	assert.Equal(t, 2, h.Islands, "alone and notes")
	assert.Equal(t, 4, h.UnknownKeys, "the findings: chat one, alone two, deploy one")
	assert.Equal(t, []HygieneKey{{Key: "owner", Concepts: 2}, {Key: "priority", Concepts: 2}}, h.Keys, "the most used first, a tie in key order")
	assert.Equal(t, 1, h.Giants)
	assert.Equal(t, 2, h.OneWordTitles, "chat and Deploy")
	assert.Zero(t, h.SharedTitles)
	assert.Equal(t, 3, h.NoDescription, "joy, deploy, notes")
	assert.Equal(t, 4, h.Unverified, "deploy, notes, the glossary, the task")
	assert.Equal(t, 1, h.Stale)
	assert.Equal(t, 1, h.DanglingLinks)
	assert.Equal(t, 1, h.MissingTargets)
	assert.Equal(t, []okf.MissingTarget{{Target: "run/gone.md", References: 1}}, h.MostWanted)
	assert.Equal(t, 1, h.Backlog.EpisodesWaiting)
	require.NotNil(t, h.Backlog.OldestAt, "an episode waits")

	// The share is the row's to read: a row carries its concepts.
	assert.Equal(t, []HygieneGroup{
		{Key: "run", Concepts: 3, Islands: 1, UnknownKeys: 1, Giants: 1, OneWordTitles: 1, NoDescription: 2},
		{Key: "services", Concepts: 3, Islands: 1, UnknownKeys: 3, OneWordTitles: 1, NoDescription: 1},
		{Key: ".", Concepts: 1},
		{Key: "tasks", Concepts: 1},
	}, h.ByFolder, "the most first, a tie in key order")
	assert.Equal(t, []HygieneGroup{
		{Key: "How-to", Concepts: 3, Islands: 1, UnknownKeys: 1, Giants: 1, OneWordTitles: 1, NoDescription: 2},
		{Key: "Service", Concepts: 3, Islands: 1, UnknownKeys: 3, OneWordTitles: 1, NoDescription: 1},
		{Key: "Task", Concepts: 1},
		{Key: "Term", Concepts: 1},
	}, h.ByType)
	assert.Equal(t, []HygieneGroup{
		{Key: "(none)", Concepts: 4, Islands: 1, UnknownKeys: 1, OneWordTitles: 1, NoDescription: 2},
		{Key: "agent:a", Concepts: 3, Islands: 1, UnknownKeys: 3, OneWordTitles: 1, NoDescription: 1},
		{Key: "human:b", Concepts: 1, Giants: 1},
	}, h.ByWriter)

	// The other bundle is summed on its own, with an empty backlog.
	other, err := svc.Hygiene(t.Context(), reader, "other")
	require.NoError(t, err)
	assert.Equal(t, "other", other.Bundle)
	assert.Equal(t, 1, other.Concepts)
	assert.Equal(t, 1, other.Islands)
	assert.Equal(t, 1, other.OneWordTitles)
	assert.Equal(t, 1, other.Unverified)
	assert.Equal(t, 1, other.NoDescription)
	assert.Zero(t, other.UnknownKeys)
	assert.Empty(t, other.Keys)
	assert.Empty(t, other.MostWanted)
	assert.Equal(t, []HygieneGroup{{Key: "notes", Concepts: 1, Islands: 1, OneWordTitles: 1, NoDescription: 1}}, other.ByFolder)
	assert.Equal(t, []HygieneGroup{{Key: "Note", Concepts: 1, Islands: 1, OneWordTitles: 1, NoDescription: 1}}, other.ByType)
	assert.Equal(t, []HygieneGroup{{Key: "(none)", Concepts: 1, Islands: 1, OneWordTitles: 1, NoDescription: 1}}, other.ByWriter)
	assert.Equal(t, HygieneBacklog{}, other.Backlog, "nothing waits")

	// The token's restriction: a foreign bundle is not found.
	_, restricted, err := svc.CreateToken(t.Context(), "admin", "other-only", []string{store.ScopeRead}, []string{"other"})
	require.NoError(t, err)
	_, err = svc.Hygiene(t.Context(), restricted, "kb")
	require.ErrorIs(t, err, ErrNoBundle, "a foreign bundle answers like an unknown one")
	_, err = svc.Hygiene(t.Context(), reader, "nope")
	assert.ErrorIs(t, err, ErrNoBundle)

	// Counts and identifiers only: no title, description, body or key value
	// in the answer, and none in a log line.
	raw, err := json.Marshal(h)
	require.NoError(t, err)
	for _, secret := range hygieneSecrets {
		assert.NotContains(t, string(raw), secret)
		assert.NotContains(t, logs.String(), secret)
	}
	assert.Contains(t, logs.String(), "services/chat", "the log holds the run's lines, by path")
}

// The CLI's one read: the report and the summary come from the same pass,
// and every bundle is visible.
func TestLintHygieneAs(t *testing.T) {
	svc, _ := newService(t, nil)
	writer := token(t, svc, store.ScopeWrite)
	for _, f := range hygieneFiles[:2] {
		_, _, err := svc.PutConcept(t.Context(), writer, "kb", f.path, f.content)
		require.NoError(t, err)
	}
	report, h, err := svc.LintHygieneAs(t.Context(), "kb")
	require.NoError(t, err)
	assert.Equal(t, LintSourceStored, report.Source)
	assert.Equal(t, 2, report.Files)
	assert.Equal(t, 2, h.Concepts)
	assert.Equal(t, h.Warnings, report.Warnings)
	assert.Equal(t, h.Infos, report.Infos)
	assert.Equal(t, 1, h.OneWordTitles)
	_, _, err = svc.LintHygieneAs(t.Context(), "nope")
	assert.ErrorIs(t, err, ErrNoBundle)
}

// The rows and the keys a summary keeps: the most first, a tie in key
// order, ten at most.
func TestHygieneKeepsTenRows(t *testing.T) {
	groups := map[string]*HygieneGroup{}
	for i := range 12 {
		groups[fmt.Sprintf("g%02d", i)] = &HygieneGroup{Key: fmt.Sprintf("g%02d", i), Concepts: i % 6}
	}
	rows := topRows(groups)
	require.Len(t, rows, 10)
	assert.Equal(t, "g05", rows[0].Key, "six concepts")
	assert.Equal(t, "g11", rows[1].Key, "as many, after g05 in key order")
	assert.Equal(t, "g07", rows[9].Key, "one concept, after g01; g00 and g06, with none, are cut")
	keys := topKeys(map[string]int{"b": 2, "a": 2, "c": 1})
	assert.Equal(t, []HygieneKey{{Key: "a", Concepts: 2}, {Key: "b", Concepts: 2}, {Key: "c", Concepts: 1}}, keys)
	assert.Empty(t, topKeys(nil))
	assert.Equal(t, []HygieneGroup{}, topRows(nil), "an empty table answers an empty list, not null")
}

// A row's key: the path's first segment, the frontmatter's type, the writer.
func TestHygieneRowKeys(t *testing.T) {
	cases := []struct {
		id, folder, typ, writer string
	}{
		{"glossary", ".", "Term", "(none)"},
		{"services/chat", "services", "Service", "(none)"},
		{"run/a/b/deep", "run", "How-to", "agent:a"},
		{"", ".", "(none)", "(none)"},
	}
	for _, tc := range cases {
		c := &okf.Concept{ID: tc.id, Type: tc.typ}
		if tc.writer != hygieneNone {
			c.Generated = &okf.Event{By: tc.writer}
		}
		assert.Equal(t, tc.folder, folderOf(c), tc.id)
		assert.Equal(t, tc.typ, typeOf(c), tc.id)
		assert.Equal(t, tc.writer, writerOf(c), tc.id)
	}
}

// A key's name is read out of the message that quotes it — as %q wrote it,
// escapes and all — and a message of another shape names nothing.
func TestUnknownKeyOf(t *testing.T) {
	cases := []struct{ message, want string }{
		{`the key "owner" is neither in OKF v0.3's frontmatter vocabulary nor x-prefixed: capsa keeps it (§4.1)`, "owner"},
		{`the key "a quoted \"name\"" is neither in OKF v0.3's vocabulary`, `a quoted "name"`},
		{`the key "back\\slash" is neither`, `back\slash`},
		{`the key "приоритет" is neither`, "приоритет"},
		{"no title: capsa shows the filename in listings", ""},
		{"the key is neither here nor quoted", ""},
		{`the key "never closed is neither`, ""},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, unknownKeyOf(tc.message), tc.message)
	}
}
