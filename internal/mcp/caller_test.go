package mcp

import (
	"context"
	"encoding/json"
	"testing"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
)

// callWith is a tools/call carrying extra headers: what a remote client
// configures once. The _meta is the revision's: the client introduces itself
// on every request. A refusal is the text of an isError answer, or of the
// JSON-RPC error the schema's own validation answers.
func callWith(t *testing.T, e *endpoint, args string, extra map[string]string) (text string, refused bool) {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{keyName: toolTaskClaim, "arguments": json.RawMessage(args), "_meta": map[string]any{
			"io.modelcontextprotocol/protocolVersion":    revision,
			"io.modelcontextprotocol/clientInfo":         map[string]string{keyName: "harness-x", keyVersion: "9.1"},
			"io.modelcontextprotocol/clientCapabilities": map[string]any{},
		}},
	})
	require.NoError(t, err)
	_, raw := e.post("tools/call", body, extra)
	var env envelope
	require.NoError(t, json.Unmarshal([]byte(raw), &env), raw)
	if env.Error != nil {
		return env.Error.Message, true
	}
	if len(env.Result.Content) > 0 {
		text, _ = env.Result.Content[0]["text"].(string)
	}
	return text, env.Result.IsError
}

// claimWith claims a task over HTTP and returns the answer's task.
func claimWith(t *testing.T, e *endpoint, path string, extra map[string]string) *claimedTask {
	t.Helper()
	text, refused := callWith(t, e, `{"bundle":"ops","path":"`+path+`"}`, extra)
	require.False(t, refused, text)
	var out taskClaimOutput
	require.NoError(t, json.Unmarshal([]byte(text), &out), text)
	require.NotNil(t, out.Task, text)
	return out.Task
}

// A lease names who holds it (P3c): the transport first — the three headers
// of a remote client, then the client's own name — and the call's parameters
// for what the transport left empty. The answer carries them, and so does
// task_list; an identifier no source named reads unknown.
func TestTaskClaimNamesWhoHolds(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	for _, name := range []string{"one", "two", "three", "four"} {
		e.must(toolTaskCreate, `{"bundle":"ops","title":"`+name+`","path":"tasks/`+name+`"}`)
	}

	// The headers name all three; the client's own name does not override.
	task := claimWith(t, e, "tasks/one", map[string]string{
		HeaderSession: "ses_abc", HeaderHarness: "opencode@2.4.1", HeaderMachine: "host-a"})
	assert.Equal(t, "ses_abc", task.Session)
	assert.Equal(t, "opencode@2.4.1", task.Harness)
	assert.Equal(t, "host-a", task.Machine)
	assert.False(t, task.ClaimedAt.IsZero())
	assert.Equal(t, tokenWriter, task.Holder)

	// No header of the harness and none of a session: the client's own name
	// as name@version; a session no source named reads unknown.
	task = claimWith(t, e, "tasks/two", map[string]string{HeaderMachine: "host-b"})
	assert.Equal(t, "harness-x@9.1", task.Harness)
	assert.Equal(t, "host-b", task.Machine)
	assert.Equal(t, service.Unknown, task.Session)

	// The parameters fill what the transport left empty — a session and a
	// machine — and never what it named: the harness stays the client's.
	text, refused := callWith(t, e, `{"bundle":"ops","path":"tasks/three","session":"ses_123",`+
		`"harness":"the-models-own-name","machine":"node-7"}`, nil)
	require.False(t, refused, text)
	var out taskClaimOutput
	require.NoError(t, json.Unmarshal([]byte(text), &out))
	assert.Equal(t, "ses_123", out.Task.Session)
	assert.Equal(t, "harness-x@9.1", out.Task.Harness, "the client's own name wins over the parameter")
	assert.Equal(t, "node-7", out.Task.Machine)

	// A parameter outside the grammar is refused — by the schema or by the
	// handler — and nothing is written.
	text, refused = callWith(t, e, `{"bundle":"ops","path":"tasks/four","session":"has spaces"}`, nil)
	require.True(t, refused, text)
	assert.Contains(t, text, "session")
	text, refused = callWith(t, e, `{"bundle":"ops","path":"tasks/four","machine":"h\u00e9berg\u00e9"}`, nil)
	require.True(t, refused, text)
	assert.Contains(t, text, "machine")

	// task_list shows each lease as its claim answered it.
	list := e.must(toolTaskList, `{"bundle":"ops","status":"in_progress"}`)
	leases := map[string]map[string]any{}
	for _, row := range list[keyTasks].([]any) {
		row := row.(map[string]any)
		if lease, ok := row["lease"].(map[string]any); ok {
			leases[row[keyPath].(string)] = lease
		}
	}
	assert.Len(t, leases, 3, "the refused claims wrote nothing: %v", leases)
	one := leases["tasks/one"]
	assert.Equal(t, "ses_abc", one["session"])
	assert.Equal(t, "opencode@2.4.1", one["harness"])
	assert.Equal(t, "host-a", one["machine"])
	assert.Equal(t, tokenWriter, one["holder"])
	assert.Contains(t, one, "claimed_at")
	assert.Equal(t, service.Unknown, leases["tasks/two"]["session"])
}

// Over stdio the environment a harness gives its server names the caller,
// and the handshake's clientInfo the harness.
func TestTaskClaimStdioNamesWhoHolds(t *testing.T) {
	f := newFixture(t)
	tok := f.token(t, tokenWriter)
	_, err := f.svc.TaskCreate(t.Context(), tok, opsBundle, service.TaskInput{Path: "tasks/stdio", Title: "stdio"})
	require.NoError(t, err)
	t.Setenv("CAPSA_SESSION", "ses_stdio")
	t.Setenv("CAPSA_MACHINE", "box-1")
	t.Setenv("CAPSA_HARNESS", "")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ct, st := gomcp.NewInMemoryTransports()
	done := make(chan error, 1)
	go func() { done <- f.srv.Serve(ctx, tok, st) }()
	client := gomcp.NewClient(&gomcp.Implementation{Name: "opencode", Version: "2.4.1"}, nil)
	cs, err := client.Connect(ctx, ct, &gomcp.ClientSessionOptions{ProtocolVersion: revision})
	require.NoError(t, err)
	res, err := cs.CallTool(ctx, &gomcp.CallToolParams{Name: toolTaskClaim, Arguments: json.RawMessage(`{"bundle":"ops","path":"tasks/stdio"}`)})
	require.NoError(t, err)
	require.False(t, res.IsError, "%v", res.Content)
	raw, err := json.Marshal(res.StructuredContent)
	require.NoError(t, err)
	var out taskClaimOutput
	require.NoError(t, json.Unmarshal(raw, &out), string(raw))
	assert.Equal(t, "ses_stdio", out.Task.Session)
	assert.Equal(t, "opencode@2.4.1", out.Task.Harness, "the handshake's clientInfo, as name@version")
	assert.Equal(t, "box-1", out.Task.Machine)
	assert.Equal(t, tokenWriter, out.Task.Holder)
	cancel()
	<-done
}
