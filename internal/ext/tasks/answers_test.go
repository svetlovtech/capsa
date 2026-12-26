package tasks

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/mcp"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// doorSession is the door as a client sees it: a session of a token that reads and writes on a server of the
// service, over the SDK's in-memory transport. The service is the test's, for the accounts it makes.
type doorSession struct {
	t   *testing.T
	svc *service.Service
	cs  *gomcp.ClientSession
}

// newDoorSession opens the door on an empty store; the session and its server are closed with the test.
func newDoorSession(t *testing.T) *doorSession {
	t.Helper()
	repo := teststore.Store(t)
	svc := service.New(repo, embedtest.NewFake(store.VectorDim), slog.New(slog.DiscardHandler), service.Config{})
	_, tok, err := svc.Tokens().CreateToken(t.Context(), "cli:user", "writer", []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	srv := mcp.New(svc, &mcp.Options{Version: "test"})
	ctx, cancel := context.WithCancel(t.Context())
	ct, st := gomcp.NewInMemoryTransports()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, tok, st) }()
	client := gomcp.NewClient(&gomcp.Implementation{Name: "test", Version: "0"}, nil)
	cs, err := client.Connect(ctx, ct, &gomcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = cs.Close()
		cancel()
		<-done
	})
	return &doorSession{t: t, svc: svc, cs: cs}
}

// call asks a tool and answers its content as a JSON object; a refusal fails the test.
func (d *doorSession) call(tool, args string) map[string]any {
	d.t.Helper()
	res, err := d.cs.CallTool(d.t.Context(), &gomcp.CallToolParams{Name: tool, Arguments: json.RawMessage(args)})
	require.NoError(d.t, err)
	require.Len(d.t, res.Content, 1)
	text, ok := res.Content[0].(*gomcp.TextContent)
	require.True(d.t, ok, "%s answers text", tool)
	require.False(d.t, res.IsError, "%s answered an error: %s", tool, text.Text)
	var out map[string]any
	require.NoError(d.t, json.Unmarshal([]byte(text.Text), &out))
	return out
}

// row is the row of task_list a path names, with its cursor spent: the listing's page holds the bundle's tasks
// of every status.
func (d *doorSession) row(path string) map[string]any {
	d.t.Helper()
	page := d.call("task_list", `{"bundle":"kb","status":"all","limit":200}`)
	for {
		for _, item := range page["tasks"].([]any) {
			if row := item.(map[string]any); row["path"] == path {
				return row
			}
		}
		if page["next_cursor"] == nil {
			break
		}
		page = d.call("task_list", `{"bundle":"kb","status":"all","limit":200,"cursor":"`+page["next_cursor"].(string)+`"}`)
	}
	d.t.Fatalf("task_list has no row %s", path)
	return nil
}

// The answers of task_create and task_update echo the addressee — assign, the login as a row of task_list names
// it: the one a create stored, the one an assign set, the one every other action leaves as it was. A task
// addressed to nobody answers no assign: after a create without one, and after an empty assign cleared it.
func TestTheAnswersEchoTheAddressee(t *testing.T) {
	d := newDoorSession(t)
	_, err := d.svc.Console().AddUser(t.Context(), "cli:user", "bob", "a password long enough")
	require.NoError(t, err)

	created := d.call("task_create", `{"bundle":"kb","title":"For bob","assign":"BOB"}`)
	assert.Equal(t, "bob", created["assign"], "a create with an addressee answers it, as the accounts are named")
	path := created["path"].(string)
	assert.Equal(t, "bob", d.row(path)["assign"], "the value is the one a row of task_list answers")
	assert.NotContains(t, d.call("task_create", `{"bundle":"kb","title":"For anyone","path":"tasks/anyone"}`), "assign",
		"a create without an addressee answers no assign")

	assert.NotContains(t, d.call("task_update", `{"bundle":"kb","path":"`+path+`","action":"assign","assign":""}`), "assign",
		"an empty assign clears it, and the answer carries none")
	assert.NotContains(t, d.row(path), "assign", "the row of the listing carries none either")
	// The other actions leave the addressee as it was, and answer it. The claim comes while the task is addressed
	// to nobody — a token of the installation claims no task addressed to an account — and the holder assigns it
	// then: a claimed task is its holder's alone, and a closed one is reopened by any writer.
	d.call("task_claim", `{"bundle":"kb","path":"`+path+`"}`)
	assigned := d.call("task_update", `{"bundle":"kb","path":"`+path+`","action":"assign","assign":"bob"}`)
	assert.Equal(t, "bob", assigned["assign"], "an assign answers the addressee it stored")

	completed := d.call("task_update", `{"bundle":"kb","path":"`+path+`","action":"complete"}`)
	assert.Equal(t, "done", completed["status"])
	assert.Equal(t, "bob", completed["assign"], "complete answers the addressee the task keeps")
	reopened := d.call("task_update", `{"bundle":"kb","path":"`+path+`","action":"reopen"}`)
	assert.Equal(t, "open", reopened["status"])
	assert.Equal(t, "bob", reopened["assign"], "reopen answers the addressee the task keeps")
}
