package tasks

import (
	"context"
	"encoding/json"
	"testing"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/mcp"
	"github.com/svetlovtech/capsa/internal/store"
)

// as opens the door for another token — the account's, on the server the session stands on — and answers its calls.
func (d *doorSession) as(tok *store.Token) *doorSession {
	d.t.Helper()
	srv := mcp.New(d.svc, &mcp.Options{Version: "test"})
	ctx, cancel := context.WithCancel(d.t.Context())
	ct, st := gomcp.NewInMemoryTransports()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, tok, st) }()
	client := gomcp.NewClient(&gomcp.Implementation{Name: "test", Version: "0"}, nil)
	cs, err := client.Connect(ctx, ct, &gomcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
	require.NoError(d.t, err)
	d.t.Cleanup(func() {
		_ = cs.Close()
		cancel()
		<-done
	})
	return &doorSession{t: d.t, svc: d.svc, cs: cs}
}

// refused asks a tool and answers its text: the call is an error, as the door answers a refusal.
func (d *doorSession) refused(tool, args string) string {
	d.t.Helper()
	res, err := d.cs.CallTool(d.t.Context(), &gomcp.CallToolParams{Name: tool, Arguments: json.RawMessage(args)})
	require.NoError(d.t, err)
	require.Len(d.t, res.Content, 1)
	require.True(d.t, res.IsError, "%s answered no error: %v", tool, res.Content[0])
	return res.Content[0].(*gomcp.TextContent).Text
}

// The addressee's token answers an assign through task_update — seen, or declined with a reason — and the answer
// carries the receipt as a row of task_list does; the reason stands in the file and in the row, never in the
// answer's refusal of another account's token; a reason beside another action is refused before anything is read.
func TestTaskUpdateCarriesTheReceipt(t *testing.T) {
	d := newDoorSession(t)
	_, err := d.svc.Console().AddUser(t.Context(), "cli:user", "bob", "a password long enough")
	require.NoError(t, err)
	// The tokens of the accounts, as the service's tests make them: the login is the token's.
	_, bobs, err := d.svc.Tokens().CreateToken(t.Context(), "cli:user", "bobs", []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	bobs.UserLogin = "bob"
	_, err = d.svc.Console().AddUser(t.Context(), "cli:user", "ada", "a password long enough")
	require.NoError(t, err)
	_, adasTok, err := d.svc.Tokens().CreateToken(t.Context(), "cli:user", "adas", []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	adasTok.UserLogin = "ada"

	created := d.call("task_create", `{"bundle":"kb","title":"For bob","assign":"bob"}`)
	path := created["path"].(string)
	anyone := d.call("task_create", `{"bundle":"kb","title":"For anyone","path":"tasks/anyone"}`)["path"].(string)

	// A reason beside another action is refused before anything is read; a decline without one too.
	assert.Contains(t, d.refused("task_update", `{"bundle":"kb","path":"`+path+`","action":"cancel","reason":"no"}`), "reason goes with action fail or declined alone")
	assert.Contains(t, d.refused("task_update", `{"bundle":"kb","path":"`+path+`","action":"seen","reason":"no"}`), "reason goes with action fail or declined alone")
	assert.Contains(t, d.refused("task_update", `{"bundle":"kb","path":"`+path+`","action":"declined"}`), "action declined needs reason")

	// The installation's token and another account's are refused: the receipt is the addressee's alone.
	assert.Contains(t, d.refused("task_update", `{"bundle":"kb","path":"`+path+`","action":"seen"}`), "addressee's alone")
	assert.Contains(t, d.as(adasTok).refused("task_update", `{"bundle":"kb","path":"`+path+`","action":"seen"}`), "addressee's alone")
	assert.NotContains(t, d.row(path), "receipt", "nothing was written")

	// The addressee: seen — the answer and the row carry it, the status is untouched.
	bob := d.as(bobs)
	seen := bob.call("task_update", `{"bundle":"kb","path":"`+path+`","action":"seen"}`)
	assert.Equal(t, "seen", seen["receipt"])
	assert.NotContains(t, seen, "receipt_reason", "a seen carries no reason")
	assert.Equal(t, "open", seen["status"], "the status is not the receipt's to move")
	assert.Equal(t, "bob", seen["assign"], "the answer keeps the addressee")
	assert.Equal(t, "seen", d.row(path)["receipt"], "the row of the listing carries the receipt")

	// Declined with a reason: the last stands in the file, and the row carries the reason for the assigner.
	declined := bob.call("task_update", `{"bundle":"kb","path":"`+path+`","action":"declined","reason":" no time before Friday "}`)
	assert.Equal(t, "declined", declined["receipt"])
	assert.Equal(t, "no time before Friday", declined["receipt_reason"], "trimmed as the file keeps it")
	assert.Equal(t, seen["version"].(float64)+1, declined["version"], "a receipt is a new version")
	row := d.row(path)
	assert.Equal(t, "declined", row["receipt"])
	assert.Equal(t, "no time before Friday", row["receipt_reason"])
	got, err := d.svc.GetConcept(t.Context(), bobs, "kb", path)
	require.NoError(t, err)
	assert.Contains(t, got.Content, "x-capsa-receipt: declined\n", "the receipt in the file")
	assert.Contains(t, got.Content, "x-capsa-receipt-reason: no time before Friday\n", "and its reason beside it")

	// A task addressed to nobody takes no receipt.
	assert.Contains(t, bob.refused("task_update", `{"bundle":"kb","path":"`+anyone+`","action":"seen"}`), "addressed to nobody")
	assert.NotContains(t, d.row(anyone), "receipt")
}
