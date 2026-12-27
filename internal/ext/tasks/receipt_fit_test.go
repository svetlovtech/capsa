package tasks

import (
	"context"
	"strconv"
	"strings"
	"testing"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/mcp"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/sdk"
)

// asBudgeted opens the door for another token on a server of its own budget.
func (d *doorSession) asBudgeted(tok *store.Token, maxBytes int) *doorSession {
	d.t.Helper()
	srv := mcp.New(d.svc, &mcp.Options{Version: "test", MaxResultBytes: maxBytes})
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

// A decline's reason is fitted to the answer's byte budget, as a page is: with the budget at 1024 and a reason of
// 2,000 characters, the answer stays within it and says it was cut; the receipt has landed, and the stored reason
// is whole.
func TestTaskUpdateFitsTheReceiptReason(t *testing.T) {
	const budget = 1024
	d := newDoorSession(t)
	_, err := d.svc.Console().AddUser(t.Context(), "cli:user", "bob", "a password long enough")
	require.NoError(t, err)
	_, bobs, err := d.svc.Tokens().CreateToken(t.Context(), "cli:user", "bobs", []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	bobs.UserLogin = "bob"
	path := d.call("task_create", `{"bundle":"kb","title":"For bob","assign":"bob"}`)["path"].(string)
	bob := d.asBudgeted(bobs, budget)

	reason := strings.Repeat("r", 2000)
	declined := bob.call("task_update", `{"bundle":"kb","path":"`+path+`","action":"declined","reason":"`+reason+`"}`)
	assert.Equal(t, "declined", declined["receipt"], "the receipt landed")
	assert.True(t, sdk.FitsBudget(declined, budget), "the answer stays within the budget")
	got, ok := declined["receipt_reason"].(string)
	require.True(t, ok)
	const mark = " …(+"
	cut := strings.Index(got, mark)
	require.Positive(t, cut, "the reason ends with the marker: %q", got[max(0, len(got)-32):])
	left, err := strconv.Atoi(strings.TrimSuffix(got[cut+len(mark):], " bytes)"))
	require.NoError(t, err)
	assert.Equal(t, 2000, cut+left, "the marker counts the bytes left out")
	assert.Equal(t, strings.Repeat("r", cut), got[:cut], "the beginning is the reason's own")

	stored, err := d.svc.GetConcept(t.Context(), bobs, "kb", path)
	require.NoError(t, err)
	assert.Contains(t, stored.Content, "x-capsa-receipt-reason: "+reason+"\n", "the stored reason is whole")
}
