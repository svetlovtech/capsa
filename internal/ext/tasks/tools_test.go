package tasks

import (
	"context"
	"testing"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/mcp"
	"github.com/svetlovtech/capsa/internal/store"
)

// fixedDoor is a door of the tests: the server's own answers, and the token RequireScope answers. A test
// of this package cannot set the server's fixed token, and a call over a transport cannot reach the
// handler with no input.
type fixedDoor struct {
	*mcp.Server
	tok *store.Token
}

func (d fixedDoor) RequireScope(context.Context, mcp.Scope) (*store.Token, *gomcp.CallToolResult) {
	return d.tok, nil
}

// The handler takes its input by pointer, and the SDK gives a pointer input nil
// when a call carries no arguments: no input reads as the zero value. The
// schema's required fields keep such a call from the handler over a transport,
// so the handler is asked directly. The answer is asked for too: an empty
// action is refused before the service is asked, so the server has none, and
// the test needs no store.
func TestTaskUpdateWithNoInputReadsAsEmpty(t *testing.T) {
	tl := &tools{door: fixedDoor{Server: mcp.New(nil, &mcp.Options{}), tok: &store.Token{Name: "writer", Scopes: []string{store.ScopeRead, store.ScopeWrite}}}}
	for _, c := range []struct {
		name string
		in   *taskUpdateInput
	}{{"no input", nil}, {"an empty input", new(taskUpdateInput)}} {
		res, out, err := tl.taskUpdate(t.Context(), nil, c.in)
		require.NoError(t, err, c.name)
		assert.Empty(t, out, c.name)
		require.NotNil(t, res, c.name)
		assert.True(t, res.IsError, c.name)
		require.Len(t, res.Content, 1, c.name)
		assert.Equal(t, `Error: task_update: unknown action ""`, res.Content[0].(*gomcp.TextContent).Text, c.name)
	}
}
