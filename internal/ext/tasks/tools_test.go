package tasks

import (
	"context"
	"testing"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/mcp"
	"github.com/svetlovtech/capsa/internal/service"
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

// taskAssignee answers unassigned as a scope of its own, judged as mine is — lower case, trimmed — and consults no
// account for it: a token of the installation and a token made for an account alike ask by it, while mine from the
// installation's token is the empty page. The service's filter of the word carries Unassigned alone, its Assignee
// empty, and the cursor's scope keeps the word in the addressee's place.
func TestTaskAssigneeAnswersUnassignedAsAScopeOfItsOwn(t *testing.T) {
	tl := &tools{}
	installation := &store.Token{Name: "writer", Scopes: []string{store.ScopeRead}}
	bobs := &store.Token{Name: "for-bob", Scopes: []string{store.ScopeRead}, UserLogin: "bob"}
	for _, tok := range []*store.Token{installation, bobs} {
		in := taskListInput{Assignee: " Unassigned "}
		assignee, asked := tl.taskAssignee(&in, tok)
		assert.True(t, asked)
		assert.Equal(t, service.LoginUnassigned, assignee, "the word, in any case and form")
		f := taskListFilter(&in, assignee, "")
		assert.True(t, f.Unassigned, "the filter asks for the tasks addressed to nobody")
		assert.Empty(t, f.Assignee, "and names no addressee beside it: the mix is the service's to refuse, never made here")
	}
	assignee, asked := tl.taskAssignee(&taskListInput{Assignee: "mine"}, installation)
	assert.True(t, asked)
	assert.Empty(t, assignee, "mine from a token of the installation is the empty page, as before")
	assignee, asked = tl.taskAssignee(&taskListInput{Assignee: "mine"}, bobs)
	assert.True(t, asked)
	assert.Equal(t, "bob", assignee)
	f := taskListFilter(&taskListInput{Assignee: "mine"}, assignee, "")
	assert.False(t, f.Unassigned)
	assert.Equal(t, "bob", f.Assignee)
	assert.Equal(t, "*"+service.LoginUnassigned, taskScopeKey("", service.LoginUnassigned, ""), "over every bundle the word is the cursor's scope")
	assert.Equal(t, service.LoginUnassigned, taskScopeKey("ops", service.LoginUnassigned, ""))
	assert.Equal(t, service.LoginUnassigned+"#board", taskScopeKey("ops", service.LoginUnassigned, taskViewBoard), "the board's view is the cursor's, beside the scope")
	assert.Equal(t, "*"+service.LoginUnassigned+"#board", taskScopeKey("", service.LoginUnassigned, taskViewBoard))
}

// A note goes with action complete or fail alone: the schema cannot refuse the mix of two optional
// properties, so the handler does — before the service is asked, as a handoff and a reason are. The
// refusal names the action; the schema keeps the bound of the text.
func TestTaskUpdateNoteGoesWithCompleteOrFailAlone(t *testing.T) {
	tl := &tools{door: fixedDoor{Server: mcp.New(nil, &mcp.Options{}), tok: &store.Token{Name: "writer", Scopes: []string{store.ScopeRead, store.ScopeWrite}}}}
	for _, action := range []string{"release", "cancel", "assign", "reopen", "seen", "declined"} {
		res, out, err := tl.taskUpdate(t.Context(), nil, &taskUpdateInput{Bundle: "ops", Path: "tasks/a", Action: action, Note: "where I stopped"})
		require.NoError(t, err, action)
		assert.Empty(t, out, action)
		require.NotNil(t, res, action)
		assert.True(t, res.IsError, action)
		require.Len(t, res.Content, 1, action)
		assert.Equal(t, `Error: task_update: note goes with action complete or fail alone: a `+action+` writes no note`, res.Content[0].(*gomcp.TextContent).Text, action)
	}
	assert.Contains(t, taskUpdateSchema, `"note": {"type": "string", "minLength": 1, "maxLength": 2000,`, "the bound of a note is the schema's, as task_note's is")
}
