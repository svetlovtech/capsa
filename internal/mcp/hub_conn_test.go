package mcp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync/atomic"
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
	h.ended(ctx, p, p.renew(conn), outbound)
	assert.Empty(t, outbound)
}

// A posting that failed after its request left is answered as a call whose outcome is unknown —
// never as a call that was not carried: the hub does not know whether the server did what it
// asked. The server that takes the POST and ends the connection before its headers is the case; so
// is a status of the fifth hundred with no message of the protocol. A status of the fourth hundred
// is a refusal at the door: the call was not carried, and the next call tries again.
func TestHubPostingFailedAfterTheRequestLeft(t *testing.T) {
	// The hub's own probes are answered: a tool's call alone is refused, so the hub starts.
	cut := func(w http.ResponseWriter) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}
	refused := func(status int) func(http.ResponseWriter) {
		return func(w http.ResponseWriter) {
			w.WriteHeader(status)
			_, _ = fmt.Fprint(w, `{"detail":"not admitted"}`)
		}
	}
	for _, tt := range []struct {
		name   string
		answer func(http.ResponseWriter)
		said   string
		never  string
	}{
		{name: "the connection ended before the headers", answer: cut, said: "outcome is unknown", never: "not carried"},
		{name: "a status of the fifth hundred", answer: refused(http.StatusInternalServerError), said: "outcome is unknown", never: "not carried"},
		{name: "a status of the fourth hundred", answer: refused(http.StatusNotFound), said: "was not carried to it", never: "outcome is unknown"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			work := newSpoke(t, workCatalog)
			// The first call alone is answered as the case says; the next is the server's own answer.
			var calls atomic.Int32
			work.answerCall = func(w http.ResponseWriter, id string) {
				if calls.Add(1) == 1 {
					tt.answer(w)
					return
				}
				_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, id, answerResult)
			}
			s := startHub(t, nil, work.server("work"))
			s.say(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_store","arguments":{"server":"work"}}}`)
			got := s.out.await(t, 1)
			require.Len(t, got, 1)
			said := toolSaid(t, got[0])
			assert.Contains(t, said, tt.said)
			assert.NotContains(t, said, tt.never)
			// The hub stands, and the next call is carried on a connection of its own.
			s.say(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_search","arguments":{"server":"work"}}}`)
			byID := answersByID(t, s.out.await(t, 2), 2)
			assert.JSONEq(t, `{"jsonrpc":"2.0","id":2,"result":`+answerResult+`}`, byID["2"])
			require.NoError(t, s.end())
			work.awaitCalls(t, "tools/call", 2)
		})
	}
}

// A status the carrier saw is answered by one text, whoever of the hub comes to the call first. The
// SDK fails the connection on a status that is not 2xx before the posting answers, and the
// connection's reader wakes then — as often as not before the poster: the call is still noted on the
// peer, and its flight holds what the carrier saw. So the reader's answer is the poster's: a status
// of the fourth hundred is a refusal at the door — the call was not carried — and never a call whose
// outcome is unknown; a status never seen, one that took the call, or one of the fifth hundred
// leaves the outcome unknown. A posting that made no connection is «was not carried to it» by the
// carrier's mark on the reply: the reader has no error to classify, and without the mark it would
// answer as a call whose outcome is unknown, when nothing of the call was sent. The order is the
// reader's first by construction: nothing is posted to the server; the reply stands as the carrier
// leaves it — by the carrier's own hand in the dial's case.
func TestHubConnectionEndedAnswersByWhatTheCarrierSaw(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
		// dial: the posting made no connection; the carrier marks the reply itself.
		dial  bool
		said  string
		never string
	}{
		{name: "a status of the fourth hundred", status: http.StatusNotFound, said: "was not carried to it", never: "outcome is unknown"},
		{name: "the token refused", status: http.StatusUnauthorized, said: "was not carried to it", never: "outcome is unknown"},
		{name: "a status of the fifth hundred", status: http.StatusInternalServerError, said: "outcome is unknown", never: "not carried"},
		{name: "a status that took the call", status: http.StatusOK, said: "outcome is unknown", never: "not carried"},
		{name: "no status seen", status: 0, said: "outcome is unknown", never: "not carried"},
		{name: "no status seen, the carrier's mark of a dial's failure", dial: true, said: "was not carried to it", never: "outcome is unknown"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			work := newSpoke(t, workCatalog)
			h := newHub(HubOptions{Servers: []HubServer{work.server("work")}, Version: hubVersion})
			t.Cleanup(h.close)
			p := h.peers[0]
			conn, err := dial(context.Background(), p.server.URL, p.server.Token, h.who, h.b)
			require.NoError(t, err)
			p.conn = conn
			msg, err := jsonrpc.DecodeMessage([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_store","arguments":{"server":"work"}}}`))
			require.NoError(t, err)
			req, ok := msg.(*jsonrpc.Request)
			require.True(t, ok)
			ctx := context.Background()
			_, f := h.b.admit(ctx, msg)
			_, err = p.posting(ctx, f.key, req.ID)
			require.NoError(t, err)
			// What the carrier saw of the posting, as a server's answer leaves it.
			f.rep.status = tt.status
			if tt.status >= http.StatusBadRequest {
				f.rep.body = bytes.NewBufferString(`{"detail":"not admitted"}`)
			}
			if tt.dial {
				// The carrier's own mark, under the call's context: the posting failed in a dial,
				// and the poster has not answered yet.
				post, err := http.NewRequestWithContext(context.WithValue(ctx, replyKey{}, f.rep), http.MethodPost, p.server.URL, http.NoBody)
				require.NoError(t, err)
				_, err = (&carrier{base: dialFailure{}, b: h.b}).RoundTrip(post) //nolint:bodyclose // a dial fails: no response comes to close
				require.Error(t, err)
			}
			outbound := make(chan []byte, 4)
			// The connection's reader comes first, with the call still noted on the peer.
			h.ended(ctx, p, p.renew(conn), outbound)
			require.Len(t, outbound, 1, "the reader answers the call")
			said := toolSaid(t, string(<-outbound))
			assert.Contains(t, said, tt.said)
			assert.NotContains(t, said, tt.never)
			// The poster comes after: the call left the flight, and nothing more is its answer.
			assert.NotContains(t, h.b.inFlight, f.key)
			assert.Empty(t, outbound)
		})
	}
}

// dialFailure is a transport that makes no connection: every request of it fails in a dial.
type dialFailure struct{}

func (dialFailure) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("nothing listens")}
}
