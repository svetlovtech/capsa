package mcp

import (
	"context"
	"regexp"
	"strings"
	"testing"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

const pathsHint = "memory_search or memory_list shows the paths of ops"

// nearestRe is a not-found answer that names near paths: each with its similarity at two decimals, after "nearest: "
// and before the hint.
var nearestRe = regexp.MustCompile(`^; nearest: (.+) \(\d\.\d\d\)(, .+ \(\d\.\d\d\))* — (.+)$`)

// nearText is the not-found answer with its near paths: the list as it was read, each similarity in place.
const nearText = "not found: ops/Beacon; nearest: notes/beacon (0.54) — " + pathsHint

// TestNotFoundTextWithoutNearPathsIsTheAnswerItWas, and with them the list stands between the path and the hint.
func TestNotFoundText(t *testing.T) {
	near := []store.NearPath{{Path: "notes/beacon", Score: 0.7777}, {Path: "notes/beacon-old", Score: 0.71}}
	for _, tc := range []struct {
		name string
		near []store.NearPath
		want string
	}{
		{"no path near: the answer as it was", nil, "not found: ops/Beacon; " + pathsHint},
		{"an empty answer of the store is no list", []store.NearPath{}, "not found: ops/Beacon; " + pathsHint},
		{"the near paths, each with its similarity at two decimals, then the hint", near,
			"not found: ops/Beacon; nearest: notes/beacon (0.78), notes/beacon-old (0.71) — " + pathsHint},
		{"a path too long for the list names none", []store.NearPath{{Path: strings.Repeat("a", 506), Score: 1}},
			"not found: ops/Beacon; " + pathsHint},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, notFoundText("ops", "Beacon", tc.near, pathsHint))
		})
	}
}

// TestNearestListNamesAtMostThreePathsWithinItsBytes: three at most, and never a path cut inside.
func TestNearestList(t *testing.T) {
	four := []store.NearPath{{Path: "a"}, {Path: "b"}, {Path: "c"}, {Path: "d"}}
	for _, tc := range []struct {
		name string
		near []store.NearPath
		want string
	}{
		{"none", nil, ""},
		{"one is written whole", []store.NearPath{{Path: "runbooks/restore", Score: 1}}, "runbooks/restore (1.00)"},
		{"a number is rounded, never cut", []store.NearPath{{Path: "runbooks/restore", Score: 0.999}}, "runbooks/restore (1.00)"},
		{"at most three", four, "a (0.00), b (0.00), c (0.00)"},
		{"a list at its bound stands", []store.NearPath{{Path: strings.Repeat("a", 505), Score: 1}}, strings.Repeat("a", 505) + " (1.00)"},
		{"a path longer than the bound is left out, whole", []store.NearPath{{Path: strings.Repeat("a", 506), Score: 1}}, ""},
		{"the first that does not fit is left out with the rest",
			[]store.NearPath{{Path: strings.Repeat("a", 300), Score: 1}, {Path: strings.Repeat("b", 300), Score: 1}},
			strings.Repeat("a", 300) + " (1.00)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, nearestList(tc.near))
			assert.LessOrEqual(t, len(nearestList(tc.near)), nearestBytes)
		})
	}
}

// TestANotFoundPathNamesItsNearest: every tool whose not-found answer names a path answers the paths near it,
// first the one mistyped, with the similarity and nothing else — paths alone, never content.
func TestANotFoundPathNamesItsNearest(t *testing.T) {
	f := newFixture(t)
	f.put(t, opsBundle, "notes/beacon", "---\ntype: Note\ntitle: Beacon\n---\nA private sentence.\n")
	f.put(t, opsBundle, "runbooks/restore", "---\ntype: How-to\ntitle: Restore\n---\nRestore.\n")
	f.put(t, opsBundle, "tasks/third", "---\ntype: Task\ntitle: Third\n---\nThree.\n")
	writer := f.endpoint(t, f.plain[tokenWriter])
	for _, tc := range []struct{ tool, args, path, near, hint string }{
		{toolMemoryGet, `{"bundle":"ops","path":"Beacon"}`, "Beacon", "notes/beacon", pathsHint},
		{toolMemoryEdit, `{"bundle":"ops","path":"notes/beaconx","section":"X","content":"x"}`, "notes/beaconx", "notes/beacon", pathsHint},
		{toolMemoryDeprecate, `{"bundle":"ops","path":"notes/beaconx"}`, "notes/beaconx", "notes/beacon", pathsHint},
		{toolMemoryRestore, `{"bundle":"ops","path":"notes/beaconx"}`, "notes/beaconx", "notes/beacon", "the trash holds what a delete took; " + pathsHint},
		{toolMemoryStore, `{"bundle":"ops","path":"notes/beaconx","content":"---\ntype: Note\n---\nX.\n","expected_version":3}`, "notes/beaconx", "notes/beacon", "put without expected_version, or 0, to create it"},
		{toolOKFLint, `{"bundle":"ops","path":"notes/beaconx"}`, "notes/beaconx", "notes/beacon", pathsHint},
		{toolTaskUpdate, `{"bundle":"ops","path":"tasks/thirdx","action":"release"}`, "tasks/thirdx", "tasks/third", "task_list shows the tasks of ops"},
		{toolTaskClaim, `{"bundle":"ops","path":"tasks/thirdx"}`, "tasks/thirdx", "tasks/third", "task_list shows the tasks of ops"},
		{toolTaskNote, `{"bundle":"ops","path":"tasks/thirdx","text":"x"}`, "tasks/thirdx", "tasks/third", "task_list shows the tasks of ops"},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			got := writer.fails(tc.tool, tc.args)
			head := "Error: " + tc.tool + ": not found: ops/" + tc.path
			require.True(t, strings.HasPrefix(got, head), got)
			m := nearestRe.FindStringSubmatch(strings.TrimPrefix(got, head))
			require.NotNil(t, m, "the near paths, then the hint: %s", got)
			assert.Equal(t, tc.near, m[1], "the source of the mistyped path is first")
			assert.Equal(t, tc.hint, m[3])
			for _, absent := range []string{"A private sentence", "Three.", "Restore.", "notes/beacon.md"} {
				assert.NotContains(t, got, absent, "paths alone: no content, no .md")
			}
		})
	}

	// At most three, the most similar first and then by path; a fourth is left out.
	for _, p := range []string{"notes/beacon-a1", "notes/beacon-a2", "notes/beacon-a3", "notes/beacon-a4"} {
		f.put(t, opsBundle, p, "---\ntype: Note\n---\nA copy.\n")
	}
	got := writer.fails(toolMemoryGet, `{"bundle":"ops","path":"notes/beacon-"}`)
	assert.Equal(t, "Error: memory_get: not found: ops/notes/beacon-; nearest: notes/beacon (1.00), notes/beacon-a1 (0.81), notes/beacon-a2 (0.81) — "+pathsHint, got)

	// A path unlike any answers the text it did.
	assert.Equal(t, "Error: memory_get: not found: ops/zzzzzzzz/wwwwwwww; "+pathsHint, writer.fails(toolMemoryGet, `{"bundle":"ops","path":"zzzzzzzz/wwwwwwww"}`))
	// A version a concept never had, and a bundle that is not there, are answered as they were.
	assert.Contains(t, writer.fails(toolMemoryGet, `{"bundle":"ops","path":"notes/beacon","version":9}`), "has no version 9")
	assert.Contains(t, writer.fails(toolMemoryGet, `{"bundle":"ghost","path":"notes/beaconx"}`), "bundle not found: ghost; memory_whoami lists")
}

// TestANotFoundPathNamesNoForeignBundle: a token restricted to one bundle is answered about a mistyped path of
// another as it was — the bundle is unknown to it, and none of its paths is named.
func TestANotFoundPathNamesNoForeignBundle(t *testing.T) {
	f := newFixture(t)
	f.put(t, opsBundle, "notes/beacon", "---\ntype: Note\n---\nA note.\n")
	f.put(t, "beta", "notes/beacon", "---\ntype: Note\n---\nAnother note.\n")
	restricted, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "ops-only", []string{store.ScopeRead, store.ScopeWrite}, []string{opsBundle})
	require.NoError(t, err)
	e := f.endpoint(t, restricted)
	for _, row := range []struct{ tool, args string }{
		{toolMemoryGet, `{"bundle":"beta","path":"Beacon"}`},
		{toolMemoryEdit, `{"bundle":"beta","path":"notes/beaconx","section":"X","content":"x"}`},
	} {
		got := e.fails(row.tool, row.args)
		assert.Equal(t, "Error: "+row.tool+": capsa: bundle not found: beta; memory_whoami lists the bundles this token may read", got)
		assert.NotContains(t, got, "nearest")
	}
}

// TestANotFoundPathNamesItsNearestOverATransportOfTheServer: the same answer through the SDK's own transport, the
// one the stdio binding speaks.
func TestANotFoundPathNamesItsNearestOverATransportOfTheServer(t *testing.T) {
	f := newFixture(t)
	f.put(t, opsBundle, "notes/beacon", "---\ntype: Note\n---\nA note.\n")
	tok := f.token(t, tokenReader)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ct, st := gomcp.NewInMemoryTransports()
	done := make(chan error, 1)
	go func() { done <- f.srv.Serve(ctx, tok, st) }()
	client := gomcp.NewClient(&gomcp.Implementation{Name: testVersion, Version: "0"}, nil)
	cs, err := client.Connect(ctx, ct, &gomcp.ClientSessionOptions{ProtocolVersion: revision})
	require.NoError(t, err)
	defer func() { _ = cs.Close() }()
	res, err := cs.CallTool(ctx, &gomcp.CallToolParams{Name: toolMemoryGet, Arguments: map[string]any{keyBundle: opsBundle, keyPath: "Beacon"}})
	require.NoError(t, err)
	require.True(t, res.IsError)
	assert.Equal(t, "Error: memory_get: "+nearText, res.Content[0].(*gomcp.TextContent).Text)
	cancel()
	require.NoError(t, <-done)
}
