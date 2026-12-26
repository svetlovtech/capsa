package okf

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// hygieneFiles is the bundle the summary is read on, in path order: two folders under two types and two writers, a
// concept at the root, a Task, and every signal at least once. The path is the concept's id.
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

// hygieneBundle lays the fixture out, scans it and lints it, and answers the report and the parsed concepts.
func hygieneBundle(t *testing.T) (*Bundle, *LintReport) {
	t.Helper()
	files := make(map[string]string, len(hygieneFiles))
	for _, f := range hygieneFiles {
		files[f.path] = f.content
	}
	b, err := ScanBundleWith(writeBundle(t, files), ScanBundleOptions{Lenient: true})
	require.NoError(t, err)
	rep, err := LintBundle(b, LintOptions{Now: lintNow})
	require.NoError(t, err)
	return b, rep
}

// A mapped field that names no concept counts with the dangling links and among the missing targets; a mapped
// field is no unknown key, and the edge it makes is no island.
func TestHygieneCountsAMappedTarget(t *testing.T) {
	files := map[string]string{
		indexName: string(index("okf_version: \"0.3\"\nx-capsa-links: { about: about }\n")),
		aName:     concept(cleanFM+"about: gone/note\n", "# A\n\nText.\n"),
		bName:     concept(titled("B, a note")+"about: a\n", "# B\n\nText.\n"),
		cName:     concept(titled("C, a note"), "# C\n\nSee [a](a.md).\n"),
	}
	b, err := ScanBundle(writeBundle(t, files))
	require.NoError(t, err)
	rep, err := LintBundle(b, LintOptions{Now: lintNow})
	require.NoError(t, err)
	h := HygieneOf("kb", rep, FactsOf(b.Concepts))
	assert.Equal(t, 1, h.Warnings, "one finding, and no other")
	assert.Equal(t, 1, h.DanglingLinks)
	assert.Equal(t, 1, h.MissingTargets)
	assert.Equal(t, []MissingTarget{{Target: "gone/note", References: 1, From: []LinkPlace{{Path: "a", Line: 8}}}}, h.MostWanted,
		"a missing target is named as it resolves, without .md added, and by the concept whose field names it")
	assert.Zero(t, h.Islands, "a and b are joined by the mapped field")
	assert.Zero(t, h.UnknownKeys, "a mapped field is a key capsa reads")
}

// A summary says where the mess of a bundle is: the counts of the whole bundle, one count a signal, the rows by
// folder, by type and by writer (the most first, a tie in key order), the keys most used and the most wanted target.
func TestHygieneOf(t *testing.T) {
	b, rep := hygieneBundle(t)
	h := HygieneOf("kb", rep, FactsOf(b.Concepts))
	assert.Equal(t, "kb", h.Bundle)
	assert.Equal(t, 8, h.Concepts)
	assert.Equal(t, 7, h.Current, "a Task is not current knowledge")
	assert.Equal(t, rep.Errors, h.Errors)
	assert.Equal(t, rep.Warnings, h.Warnings)
	assert.Equal(t, rep.Infos, h.Infos)
	assert.Zero(t, h.Errors)
	assert.Equal(t, 2, h.Islands, "alone and notes")
	assert.Equal(t, 4, h.UnknownKeys, "the findings: chat one, alone two, deploy one")
	assert.Equal(t, []HygieneKey{{Key: "owner", Concepts: 2}, {Key: "priority", Concepts: 2}}, h.Keys, "the most used first, a tie in key order")
	assert.Equal(t, 1, h.Giants)
	assert.Equal(t, 2, h.OneWordTitles, "chat and Deploy")
	assert.Zero(t, h.SharedTitles)
	assert.Equal(t, 3, h.NoDescription, "joy, deploy, notes")
	assert.Equal(t, 4, h.Unverified, "deploy, notes, the glossary, the task")
	assert.Equal(t, 1, h.Stale)
	assert.Zero(t, h.SupersessionLoops, "nothing in the bundle is deprecated")
	assert.Zero(t, h.LinksToDeprecated)
	assert.Equal(t, 1, h.DanglingLinks)
	assert.Equal(t, 1, h.MissingTargets)
	assert.Equal(t, []MissingTarget{{Target: "run/gone.md", References: 1, From: []LinkPlace{{Path: "run/deploy", Line: 8}}}}, h.MostWanted)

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

	// The summary is the same over the same report and facts, whatever order the findings came in.
	again := HygieneOf("kb", rep, FactsOf(b.Concepts))
	assert.Equal(t, h, again)
}

// A supersession that reaches no current concept and a current concept's link to a deprecated one are counted by
// their rules: a finding on each deprecated concept of the loop, one on the current concept that links there, and
// none for a chain that ends in a current concept.
func TestHygieneCountsASupersession(t *testing.T) {
	files := map[string]string{
		aName: concept(retired("A retired note", "b.md"), "# A\n"),
		bName: concept(retired("Another retired note", "a.md"), "# B\n"),
		cName: concept(retired("A note moved twice", "d.md"), "# C\n"),
		dName: concept(titled("Where the note moved"), "# D\n\nSee [the first place](a.md).\n"),
	}
	b, err := ScanBundleWith(writeBundle(t, files), ScanBundleOptions{Lenient: true})
	require.NoError(t, err)
	rep, err := LintBundle(b, LintOptions{Now: lintNow})
	require.NoError(t, err)
	h := HygieneOf("kb", rep, FactsOf(b.Concepts))
	assert.Equal(t, 2, h.SupersessionLoops, "a and b close on each other; c's chain ends in d, which is current")
	assert.Equal(t, 1, h.LinksToDeprecated, "d's link to a")
}

// An empty bundle and a nil report answer an empty summary: every list is a list, never null, and nothing carries a body, a title or a key's value.
func TestHygieneOfNothing(t *testing.T) {
	h := HygieneOf("empty", &LintReport{}, nil)
	assert.Equal(t, "empty", h.Bundle)
	assert.Equal(t, HygieneSummary{Bundle: "empty", MostWanted: []MissingTarget{}, Keys: []HygieneKey{},
		ByFolder: []HygieneGroup{}, ByType: []HygieneGroup{}, ByWriter: []HygieneGroup{}}, *h)
	assert.Equal(t, h, HygieneOf("empty", nil, nil), "a nil report reads as an empty one")
	raw, err := json.Marshal(h)
	require.NoError(t, err)
	assert.JSONEq(t, `{"bundle":"empty","concepts":0,"current":0,"errors":0,"warnings":0,"infos":0,"islands":0,
		"unknown_keys":0,"giants":0,"one_word_titles":0,"shared_titles":0,"no_description":0,"unverified":0,
		"stale":0,"supersession_loops":0,"links_to_deprecated":0,"dangling_links":0,"missing_targets":0,"most_wanted":[],"keys":[],"by_folder":[],"by_type":[],"by_writer":[]}`, string(raw))
}

// The summary's JSON is the shape the service answers, in its key order; the backlog is not in it, the store adds that.
func TestHygieneSummaryJSON(t *testing.T) {
	b, rep := hygieneBundle(t)
	raw, err := json.Marshal(HygieneOf("kb", rep, FactsOf(b.Concepts)))
	require.NoError(t, err)
	keys := []string{"bundle", "concepts", "current", "errors", "warnings", "infos", "islands", "unknown_keys", "giants",
		"one_word_titles", "shared_titles", "no_description", "unverified", "stale", "supersession_loops", "links_to_deprecated",
		"dangling_links", "missing_targets", "most_wanted", "keys", "by_folder", "by_type", "by_writer"}
	var doc map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &doc))
	for _, k := range keys {
		assert.Contains(t, doc, k)
	}
	assert.Len(t, doc, len(keys), "no backlog, and nothing else")
	var order []string
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	tok, err := dec.Token()
	require.NoError(t, err)
	require.Equal(t, json.Delim('{'), tok)
	for dec.More() {
		k, err := dec.Token()
		require.NoError(t, err)
		order = append(order, k.(string))
		var v any
		require.NoError(t, dec.Decode(&v))
	}
	assert.Equal(t, keys, order)
	for _, secret := range []string{"Lonely service", "The joy of the service", "Roll it back", "Write the runbook",
		"Nobody links here", "team-x", "high", "lorem ipsum"} {
		assert.NotContains(t, string(raw), secret)
	}
}

// The facts are what the summary reads of a concept, from a parsed concept, scanned or stored alike.
func TestFactsOf(t *testing.T) {
	concepts := []*Concept{
		parse(t, "glossary", concept("type: Term\ntitle: Glossary\n", "# G\n")),
		parse(t, "services/chat", concept("type: Service\ngenerated: { by: agent:a, at: \"2026-06-20T00:00:00Z\" }\nstatus: deprecated\n", "# C\n")),
		parse(t, "run/deep", concept("type: How-to\ngenerated: {}\n", "# D\n")),
		parse(t, "tasks/one", concept("type: Task\nstatus: open\ngenerated: { at: \"2026-06-20T00:00:00Z\" }\n", "# T\n")),
	}
	assert.Equal(t, []ConceptFacts{
		{Path: "glossary", Current: true, Type: "Term"},
		{Path: "services/chat", Type: "Service", Writer: "agent:a"},
		{Path: "run/deep", Current: true, Type: "How-to"},
		{Path: "tasks/one", Type: "Task"},
	}, FactsOf(concepts))
	assert.Empty(t, FactsOf(nil))
}

// The rows and the keys a summary keeps: the most first, a tie in key order, ten at most.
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

// A row's key: the path's first segment, the type, the writer.
func TestHygieneRowKeys(t *testing.T) {
	cases := []struct {
		path, folder, typ, writer string
	}{
		{"glossary", ".", "Term", "(none)"},
		{"services/chat", "services", "Service", "(none)"},
		{"run/a/b/deep", "run", "How-to", "agent:a"},
		{"", ".", "(none)", "(none)"},
	}
	for _, tc := range cases {
		c := &ConceptFacts{Path: tc.path, Type: tc.typ, Writer: tc.writer}
		if tc.writer == hygieneNone {
			c.Writer = ""
		}
		assert.Equal(t, tc.folder, folderOf(c), tc.path)
		assert.Equal(t, tc.typ, typeOf(c), tc.path)
		assert.Equal(t, tc.writer, writerOf(c), tc.path)
	}
}

// A key's name is read out of the message that quotes it, as %q wrote it; a message of another shape names nothing.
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
