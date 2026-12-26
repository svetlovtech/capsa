package mcp

import (
	"context"
	"testing"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// askingTools is a plugin of the tests whose one handler answers through the door it was built for.
type askingTools struct {
	ask gomcp.ToolHandlerFor[struct{}, fakePingOut]
}

func (a *askingTools) Tools(door Door) []ToolLine {
	a.ask = func(context.Context, *gomcp.CallToolRequest, struct{}) (*gomcp.CallToolResult, fakePingOut, error) {
		return door.Invalid("fake_ping", "asked %d times", 2), fakePingOut{}, nil
	}
	return []ToolLine{Gated(&gomcp.Tool{Name: "fake_ping", Description: "Answers a refusal."}, fakeGroup, ScopeRead, a.ask)}
}

// The server is the door: a plugin's rows are built with it, and a handler's refusal through Door.Invalid
// is the text the door's own invalid gives — a plugin's tool refuses in the house's words.
func TestAPluginsHandlerRefusesAsTheDoorDoes(t *testing.T) {
	var _ Door = (*Server)(nil)
	s := New(nil, &Options{})
	p := new(askingTools)
	require.Len(t, p.Tools(s), 1)
	res, _, err := p.ask(t.Context(), nil, struct{}{})
	require.NoError(t, err)
	want := invalid("fake_ping", "asked %d times", 2)
	require.Len(t, res.Content, 1)
	require.Len(t, want.Content, 1)
	assert.Equal(t, want.Content[0].(*gomcp.TextContent).Text, res.Content[0].(*gomcp.TextContent).Text)
	assert.True(t, res.IsError)
}

// A task page's cursor is the door's: made by PageCursor, read back by TaskPage, and one of another
// listing — or none at all — refused.
func TestATaskPageCursorIsTheDoors(t *testing.T) {
	s := New(nil, &Options{})
	c := s.PageCursor("ops", "tasks/", "open", "tasks/b")
	assert.Equal(t, encodeCursor(&cursor{Listing: listingTasks, Bundle: "ops", Prefix: "tasks/", Status: "open", After: "tasks/b"}), c)
	after, ok := s.TaskPage(c, "ops", "tasks/", "open")
	require.True(t, ok)
	assert.Equal(t, "tasks/b", after)
	for _, other := range []struct{ bundle, prefix, status string }{{"kb", "tasks/", "open"}, {"ops", "", "open"}, {"ops", "tasks/", "done"}} {
		_, ok := s.TaskPage(c, other.bundle, other.prefix, other.status)
		assert.False(t, ok, "%v", other)
	}
	_, ok = s.TaskPage("not-a-cursor", "ops", "tasks/", "open")
	assert.False(t, ok)
	// A cursor without the marker is another listing's, whatever else it carries: a concept listing's —
	// the same bundle and prefix, and no status — and the built-in task_list's.
	for _, other := range []*cursor{{Bundle: "ops", Prefix: "tasks/", After: "tasks/b"}, {Bundle: "ops", Prefix: "tasks/", Status: "open", After: "tasks/b"}} {
		_, ok = s.TaskPage(encodeCursor(other), other.Bundle, other.Prefix, other.Status)
		assert.False(t, ok, "%v", other)
	}
}
