package mcp

import (
	"context"
	"testing"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A transport of a measurement's (ServeInspected) makes every call a look, as inspect=true asks of one
// call: no journal row, no row of the query log, no show and no opening counted — the reads and the
// journal stand as they did before the calls.
func TestServeInspectedMakesEveryCallALook(t *testing.T) {
	f := newFixture(t)
	f.put(t, opsBundle, "notes/deploy", "---\ntype: Note\ntitle: Deploy\n---\n# Deploy\n\nA deploy bakes an image. See [Rollback](/notes/rollback.md).\n")
	f.put(t, opsBundle, "notes/rollback", "---\ntype: Note\ntitle: Rollback\ntags: [ops]\n---\n# Rollback\n\nA rollback reinstates the last deploy image.\n")
	e := f.endpoint(t, f.plain[tokenWriter])
	reads := func(path string) map[string]any {
		return e.must(toolMemoryGet, `{"bundle":"ops","path":"`+path+`","inspect":true}`)["reads"].(map[string]any)
	}
	journalRows := func() (n int) {
		zero := int64(0)
		page, err := f.svc.JournalPage(t.Context(), &zero, "", "", "", 1000)
		require.NoError(t, err)
		return len(page.Journal)
	}
	queryRows := func() int {
		rows, err := f.svc.RecentQueries(t.Context(), 1000)
		require.NoError(t, err)
		return len(rows)
	}
	notes := []string{"notes/rollback", "notes/deploy"}
	readsOf := func() map[string]map[string]any {
		out := map[string]map[string]any{}
		for _, path := range notes {
			out[path] = reads(path)
		}
		return out
	}
	before := readsOf()
	journaled, logged := journalRows(), queryRows()

	ctx, cancel := context.WithCancel(t.Context())
	ct, st := gomcp.NewInMemoryTransports()
	done := make(chan error, 1)
	tok := f.token(t, tokenWriter)
	go func() { done <- f.srv.ServeInspected(ctx, tok, st) }()
	client := gomcp.NewClient(&gomcp.Implementation{Name: testVersion, Version: "0"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	require.NoError(t, err)
	calls := []struct {
		tool string
		args map[string]any
	}{
		{toolMemorySearch, map[string]any{"query": "rollback", "bundle": opsBundle}},
		// A search that opens its hits and a list of documents count their openings once the answer is
		// final: over this transport they count none.
		{toolMemorySearch, map[string]any{"query": "rollback", "bundle": opsBundle, "open": 1}},
		{toolMemoryGet, map[string]any{"bundle": opsBundle, "items": []map[string]string{{"path": "notes/deploy"}, {"path": "notes/rollback"}}}},
		{toolMemoryGet, map[string]any{"bundle": opsBundle, "path": "notes/rollback"}},
		{toolMemoryList, map[string]any{"bundle": opsBundle}},
	}
	for _, c := range calls {
		res, err := cs.CallTool(ctx, &gomcp.CallToolParams{Name: c.tool, Arguments: c.args})
		require.NoError(t, err, c.tool)
		require.False(t, res.IsError, "%s answers", c.tool)
	}
	require.NoError(t, cs.Close())
	cancel()
	require.NoError(t, <-done)

	assert.Equal(t, before, readsOf(), "no opening and no show is counted")
	assert.Equal(t, journaled, journalRows(), "no journal row")
	assert.Equal(t, logged, queryRows(), "no row of the query log")
}
