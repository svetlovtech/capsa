package mcp

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A connection that ends before the answers of its calls came takes them with it: a call still in
// flight has the hub's isError saying the outcome is unknown, and the next call reaches the server
// again. Of two calls on the connection, the one answered before the cut stands as it came and the
// other alone is answered by the hub. A call of the revision — its _meta names the protocol version
// — is answered by the SDK itself, an error for its id, written as it came: the hub adds nothing.
func TestHubConnectionEndedAnswersItsCalls(t *testing.T) {
	work := newSpoke(t, workCatalog)
	work.answerCall = func(w http.ResponseWriter, id string) {
		if id == "2" || id == "4" {
			// A 200 whose JSON body is cut: the connection ends under the reader.
			w.Header().Set("Content-Length", "400")
			_, _ = fmt.Fprint(w, `{"jsonrpc":"2.0","id":`+id+`,"result":{"content":[`)
			return
		}
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, id, answerResult)
	}
	s := startHub(t, nil, work.server("work"))
	say := func(line string) { s.say(line) }
	say(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_search","arguments":{"server":"work"}}}`)
	byID := answersByID(t, s.out.await(t, 1), 1)
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":1,"result":`+answerResult+`}`, byID["1"], "the call answered before the cut stands as it came")
	// The same connection, a second call whose answer is cut: this one alone is the hub's.
	say(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_search","arguments":{"server":"work"}}}`)
	byID = answersByID(t, s.out.await(t, 2), 2)
	said := toolSaid(t, byID["2"])
	assert.Contains(t, said, `the server "work" ended the connection`)
	assert.Contains(t, said, "outcome is unknown")
	// The next call is carried again, on a connection of its own.
	say(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"memory_search","arguments":{"server":"work"}}}`)
	byID = answersByID(t, s.out.await(t, 3), 3)
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":3,"result":`+answerResult+`}`, byID["3"])
	// A call of the revision whose body is cut: the SDK's own error answer, as it came.
	say(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"memory_search","arguments":{"server":"work"},` +
		`"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`)
	byID = answersByID(t, s.out.await(t, 4), 4)
	assert.Contains(t, byID["4"], `"error":`)
	assert.NotContains(t, byID["4"], "ended the connection")
	say(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"memory_search","arguments":{"server":"work"}}}`)
	byID = answersByID(t, s.out.await(t, 5), 5)
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":5,"result":`+answerResult+`}`, byID["5"])
	require.NoError(t, s.end())
	work.awaitCalls(t, "tools/call", 5)
}

// A posting that fails under a call the client cancelled takes the call's note off the peer: the
// connection's end answers nothing for that id, and the peer holds no note of it.
func TestHubCancelledPostingLeavesNoNote(t *testing.T) {
	work := newSpoke(t, workCatalog)
	h := newHub(HubOptions{Servers: []HubServer{work.server("work")}, Version: hubVersion})
	p := h.peers[0]
	conn, err := dial(context.Background(), p.server.URL, p.server.Token, h.who, h.b)
	require.NoError(t, err)
	p.conn = conn
	t.Cleanup(h.close)
	msg, err := jsonrpc.DecodeMessage([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_search","arguments":{"server":"work"}}}`))
	require.NoError(t, err)
	req, ok := msg.(*jsonrpc.Request)
	require.True(t, ok)
	ctx := context.Background()
	callCtx, f := h.b.admit(ctx, msg)
	outbound := make(chan []byte, 4)
	// Cancelled before its posting: the client's notification, as the loop reads it.
	h.b.cancelCall([]byte(`{"requestId":1}`))
	require.NoError(t, h.call(ctx, callCtx, f, req, outbound))
	assert.Len(t, outbound, 0)
	p.mu.Lock()
	assert.Empty(t, p.calls, "the failed posting leaves no note on the peer")
	p.mu.Unlock()
	// The connection ends afterwards: nothing is answered for the cancelled id.
	h.ended(p, p.renew(conn), outbound)
	assert.Empty(t, outbound)
}
