package mcp

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
)

// claimedLease is a claimed task's lease as task_claim's answer carries it: the fields the tests read.
type claimedLease struct {
	Holder    string    `json:"holder"`
	Session   string    `json:"session"`
	Harness   string    `json:"harness"`
	Machine   string    `json:"machine"`
	ClaimedAt time.Time `json:"claimed_at"`
}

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
func claimWith(t *testing.T, e *endpoint, path string, extra map[string]string) *claimedLease {
	t.Helper()
	text, refused := callWith(t, e, `{"bundle":"ops","path":"`+path+`"}`, extra)
	require.False(t, refused, text)
	var out struct {
		Task *claimedLease `json:"task"`
	}
	require.NoError(t, json.Unmarshal([]byte(text), &out), text)
	require.NotNil(t, out.Task, text)
	return out.Task
}

// A lease names who holds it: the transport first — the three headers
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
	var out struct {
		Task *claimedLease `json:"task"`
	}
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
