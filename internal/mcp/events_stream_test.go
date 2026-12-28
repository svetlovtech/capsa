package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// streamID is the id of every events/stream request the tests open.
const streamID = 11

// The waits are bounds and the intervals are small: a slow machine delays a
// frame and never fails a test.
const (
	frameWait = 20 * time.Second
	// testHeartbeat is an interval a test grants, so that a heartbeat comes at once.
	testHeartbeat = 20 * time.Millisecond
	// testDeadline is a frame's write deadline a test sets.
	testDeadline = 20 * time.Millisecond
)

// subscriptionKey is the _meta key of a subscription stream.
const subscriptionKey = "io.modelcontextprotocol/subscriptionId"

// note is a concept of the stream's tests.
const note = "---\ntype: Note\n---\nalpha beta\n"

// payloadKeys are the keys a frame's data may carry: the payload schema's, and no other.
var payloadKeys = []string{"cursor", "at", "kind", "actor", "token_id", "bundle", "path", "version"}

// streamHeaders are what a client of the revision sends with an events/stream: as endpoint.post sends them.
var streamHeaders = map[string]string{
	"Content-Type": "application/json", "Accept": "application/json, text/event-stream",
	"MCP-Protocol-Version": revision, "Mcp-Method": methodStream, "Mcp-Name": eventMemoryChanged,
}

// streamFrame is one message of a stream as the tests read it.
type streamFrame struct {
	Method string          `json:"method"`
	ID     json.RawMessage `json:"id"`
	Params struct {
		Meta        map[string]any `json:"_meta"`
		Cursor      string         `json:"cursor"`
		Truncated   bool           `json:"truncated"`
		HeartbeatMs int            `json:"heartbeatMs"`
		EventID     string         `json:"eventId"`
		Name        string         `json:"name"`
		Timestamp   string         `json:"timestamp"`
		Data        map[string]any `json:"data"`
		Error       *errorDetail   `json:"error"`
	} `json:"params"`
	Result *struct {
		ResultType string         `json:"resultType"`
		Meta       map[string]any `json:"_meta"`
	} `json:"result"`
}

// streamClient is one open events/stream: its frames, the request's end, and how the body ended.
type streamClient struct {
	frames <-chan string
	cancel context.CancelFunc
	// err is the error the body ended with when the server did not close it: the client's bound
	// cutting a stream the server held open. It is set before the frames end, so a reader that
	// takes the stream for closed reads it.
	err error
}

// head is the feed's head, as a baseline poll answers it.
func (f *fixture) head(t *testing.T) int64 {
	t.Helper()
	page, err := f.svc.Changes(t.Context(), f.token(t, tokenReader), nil, "", 0)
	require.NoError(t, err)
	return page.Next
}

// openStream opens an events/stream as a client does and returns its frames; the request ends with the test.
func openStream(t *testing.T, e *endpoint, params string) *streamClient {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.url, bytes.NewReader(revisionBody(t, streamID, methodStream, params)))
	require.NoError(t, err)
	for key, value := range streamHeaders {
		req.Header.Set(key, value)
	}
	req.Header.Set("Authorization", "Bearer "+e.token)
	resp, err := testClient.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() {
		cancel()
		_ = resp.Body.Close()
	})
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("no stream: %d %s: %s", resp.StatusCode, resp.Header.Get("Content-Type"), raw)
	}
	c := &streamClient{cancel: cancel}
	c.read(resp.Body, ctx.Done())
	return c
}

// read hands on the data of each frame of the SSE body until the body ends or done closes. A body
// that ends by an error — the client's bound cutting a stream the server held open, a frame too
// long — is kept in err: never the server's close, which ends the body cleanly.
func (c *streamClient) read(body io.Reader, done <-chan struct{}) {
	out := make(chan string, 1024)
	c.frames = out
	go func() {
		defer close(out)
		sc := bufio.NewScanner(body)
		sc.Buffer(make([]byte, 4096), 1<<20)
		var data []string
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "data:"):
				data = append(data, strings.TrimPrefix(line, "data:"))
			case line == "" && len(data) > 0:
				select {
				case out <- strings.Join(data, "\n"):
				case <-done:
					return
				}
				data = nil
			}
		}
		c.err = sc.Err() // before the frames end: who sees them end sees the error
	}()
}

// next waits for the next frame.
func (c *streamClient) next(t *testing.T) streamFrame {
	t.Helper()
	select {
	case raw, ok := <-c.frames:
		if !ok {
			t.Fatalf("the stream ended before its frame: %v", c.err)
		}
		var f streamFrame
		require.NoError(t, json.Unmarshal([]byte(raw), &f), raw)
		return f
	case <-time.After(frameWait):
		t.Fatal("no frame within the wait")
		return streamFrame{}
	}
}

// until waits for the next frame of a method, past any heartbeats, and fails on another message first.
func (c *streamClient) until(t *testing.T, method string) streamFrame {
	t.Helper()
	for {
		f := c.next(t)
		switch f.Method {
		case method:
			return f
		case notifyHeartbeat:
		default:
			t.Fatalf("expected %s, got %s", method, f.Method)
		}
	}
}

// all reads the stream to its end — the server's close; a stream the client's bound cut fails here.
func (c *streamClient) all(t *testing.T) []streamFrame {
	t.Helper()
	var out []streamFrame
	for {
		select {
		case raw, ok := <-c.frames:
			if !ok {
				require.NoError(t, c.err, "the stream was cut, not closed by the server")
				return out
			}
			var f streamFrame
			require.NoError(t, json.Unmarshal([]byte(raw), &f), raw)
			out = append(out, f)
		case <-time.After(frameWait):
			t.Fatal("the stream did not end within the wait")
			return nil
		}
	}
}

// ended waits until the stream's frames are all in.
func (c *streamClient) ended(t *testing.T) {
	t.Helper()
	for range c.all(t) {
	}
}

// pathsOf are the concepts the event frames name.
func pathsOf(frames []streamFrame) []string {
	var paths []string
	for i := range frames {
		if frames[i].Method == notifyEvent {
			paths = append(paths, frames[i].Params.Data["path"].(string))
		}
	}
	return paths
}

// An events/stream opens with the confirmation — a null cursor starts at the head — and every write in the
// process is one frame after it: the feed's row, identifiers only, in the feed's order.
func TestEventsStreamSendsEachWriteAsAFrame(t *testing.T) {
	f := newFixture(t)
	f.put(t, "kb", "stream/before", note)
	head := f.head(t)
	e := f.endpoint(t, f.plain[tokenReader])
	s := openStream(t, e, `{"name":"memory.changed"}`)
	active := s.next(t)
	assert.Equal(t, notifyActive, active.Method)
	assert.Equal(t, feedCursorText(head), active.Params.Cursor, "a null cursor starts at the head: nothing is replayed")
	assert.False(t, active.Params.Truncated)
	assert.Equal(t, int(heartbeatInterval/time.Millisecond), active.Params.HeartbeatMs)
	meta := map[string]any{subscriptionKey: float64(streamID)}
	assert.Equal(t, meta, active.Params.Meta)

	f.put(t, "kb", "stream/one", note)
	f.put(t, "kb", "stream/two", note)
	first := s.until(t, notifyEvent)
	second := s.until(t, notifyEvent)
	assert.Equal(t, []string{"stream/one", "stream/two"}, pathsOf([]streamFrame{first, second}), "in the feed's order, oldest first")
	for _, event := range []streamFrame{first, second} {
		assert.Equal(t, eventMemoryChanged, event.Params.Name)
		assert.Equal(t, meta, event.Params.Meta, "the subscription's id on every message")
		assert.Equal(t, event.Params.EventID, event.Params.Cursor, "a frame carries the position after it")
		assert.Equal(t, "concept.put", event.Params.Data["kind"])
		assert.Equal(t, "kb", event.Params.Data["bundle"])
		assert.Equal(t, float64(1), event.Params.Data["version"])
		assert.NotEmpty(t, event.Params.Timestamp)
		for key := range event.Params.Data {
			assert.Contains(t, payloadKeys, key, "identifiers only: the payload schema's keys")
		}
	}
	assert.Negative(t, compareCursors(first.Params.Cursor, second.Params.Cursor), "the cursors rise with the feed")
}

// compareCursors orders two cursors of the feed as the numbers they are.
func compareCursors(a, b string) int {
	x, _ := strconv.ParseInt(a, 10, 64)
	y, _ := strconv.ParseInt(b, 10, 64)
	return int(x - y)
}

// A stream that returns with a cursor — after a restart, from a second server over the same store — is
// read from it: the page after it is replayed in order; past a page it is told so and starts at the head.
func TestAStreamReturnsFromTheCursorItSends(t *testing.T) {
	for _, tc := range []struct {
		name      string
		writes    int
		truncated bool
	}{
		{name: "within a page", writes: 2},
		{name: "past a page", writes: service.DefaultChangesLimit + 1, truncated: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.put(t, "kb", "stream/before", note)
			at := f.head(t)
			// The first process is gone: nothing listens to its wake while these are written.
			for i := range tc.writes {
				f.put(t, "kb", "stream/during/"+strconv.Itoa(i), note)
			}
			head := f.head(t)
			restarted := New(f.svc, &Options{Version: testVersion, Wake: f.wake})
			e := &endpoint{t: t, url: served(t, restarted) + "/mcp", token: f.plain[tokenReader]}
			s := openStream(t, e, `{"name":"memory.changed","cursor":"`+feedCursorText(at)+`"}`)
			active := s.next(t)
			assert.Equal(t, notifyActive, active.Method)
			assert.Equal(t, tc.truncated, active.Params.Truncated)
			want := make([]string, 0, tc.writes+1)
			if tc.truncated {
				// No backlog: the stream starts at the head and is told so.
				assert.Equal(t, feedCursorText(head), active.Params.Cursor)
			} else {
				assert.Equal(t, feedCursorText(at), active.Params.Cursor)
				for i := range tc.writes {
					want = append(want, "stream/during/"+strconv.Itoa(i))
				}
			}
			f.put(t, "kb", "stream/after", note) // and what is written from now on reaches it
			frames := []streamFrame{s.until(t, notifyEvent)}
			for len(frames) <= len(want) {
				frames = append(frames, s.until(t, notifyEvent))
			}
			assert.Equal(t, append(want, "stream/after"), pathsOf(frames))
		})
	}
}

// A stream at rest is sent a heartbeat — the position the reader checked it up to — once its interval
// passes; a client's suggestion is granted within the bounds.
func TestEventsStreamBeatsAtItsInterval(t *testing.T) {
	f := newFixture(t)
	f.srv.heartbeat = testHeartbeat
	f.put(t, "kb", "stream/before", note)
	head := f.head(t)
	e := f.endpoint(t, f.plain[tokenReader])
	s := openStream(t, e, `{"name":"memory.changed"}`)
	active := s.next(t)
	assert.Equal(t, int(testHeartbeat/time.Millisecond), active.Params.HeartbeatMs)
	beat := s.next(t)
	assert.Equal(t, notifyHeartbeat, beat.Method)
	assert.Equal(t, feedCursorText(head), beat.Params.Cursor)
	assert.Equal(t, active.Params.Meta, beat.Params.Meta)

	// The heartbeat follows the feed.
	f.put(t, "kb", "stream/one", note)
	event := s.until(t, notifyEvent)
	next := s.until(t, notifyHeartbeat)
	assert.Equal(t, event.Params.Cursor, next.Params.Cursor, "the position after the event")

	for _, tc := range []struct{ suggested, granted int }{{5000, 5000}, {1, int(minHeartbeat / time.Millisecond)}, {600_000, int(maxHeartbeat / time.Millisecond)}} {
		other := openStream(t, e, `{"name":"memory.changed","heartbeatMs":`+strconv.Itoa(tc.suggested)+`}`)
		assert.Equal(t, tc.granted, other.next(t).Params.HeartbeatMs, "heartbeatMs %d", tc.suggested)
	}
}

// A client that aborts its request closes its stream: nothing is kept of it, and the reader stops with the last.
func TestAnAbortedStreamIsReleased(t *testing.T) {
	f := newFixture(t)
	f.srv.heartbeat = testHeartbeat
	e := f.endpoint(t, f.plain[tokenReader])
	s := openStream(t, e, `{"name":"memory.changed"}`)
	s.next(t)
	require.Equal(t, 1, f.srv.reader.count())
	s.cancel()
	require.Eventually(t, func() bool { return f.srv.reader.count() == 0 }, frameWait, time.Millisecond)
	require.Eventually(t, func() bool {
		f.srv.reader.mu.Lock()
		defer f.srv.reader.mu.Unlock()
		return f.srv.reader.cancel == nil
	}, frameWait, time.Millisecond)
}

// A token revoked while its stream is open ends the stream: the termination the extension names, then the final
// message, and nothing after it.
func TestARevokedTokenEndsItsStream(t *testing.T) {
	f := newFixture(t)
	f.srv.heartbeat = testHeartbeat
	e := f.endpoint(t, f.plain[tokenReader])
	s := openStream(t, e, `{"name":"memory.changed"}`)
	active := s.next(t)
	require.NoError(t, f.svc.Tokens().RevokeToken(t.Context(), testCompany, f.token(t, tokenReader).ID))
	terminated := s.until(t, notifyTerminated)
	assert.Equal(t, &errorDetail{Code: codeForbidden, Message: "Forbidden", Data: map[string]string{"reason": reasonRevoked}}, terminated.Params.Error)
	assert.Equal(t, active.Params.Meta, terminated.Params.Meta)
	final := s.next(t)
	assert.Empty(t, final.Method, "a response, not a notification")
	assert.Equal(t, json.RawMessage(strconv.Itoa(streamID)), final.ID)
	require.NotNil(t, final.Result)
	assert.Equal(t, resultComplete, final.Result.ResultType)
	assert.Equal(t, active.Params.Meta, final.Result.Meta)
	s.ended(t)
	require.Eventually(t, func() bool { return f.srv.reader.count() == 0 }, frameWait, time.Millisecond)
}

// Three streams are handed a write by one read of the feed: the reader reads once a wake, whatever the count of streams.
func TestOneReadOfTheFeedHandsEveryStream(t *testing.T) {
	f := newFixture(t) // the default interval: no tick while the test runs
	f.put(t, "kb", "stream/before", note)
	e := f.endpoint(t, f.plain[tokenReader])
	streams := make([]*streamClient, 0, 3)
	for range 3 {
		s := openStream(t, e, `{"name":"memory.changed"}`)
		s.next(t)
		streams = append(streams, s)
	}
	// The write before the streams opened left one wake: its pass is over before the count is taken.
	require.Eventually(t, func() bool { return f.srv.reader.reads.Load() == 1 }, frameWait, time.Millisecond)
	f.put(t, "kb", "stream/one", note)
	for _, s := range streams {
		assert.Equal(t, "stream/one", s.until(t, notifyEvent).Params.Data["path"])
	}
	assert.Equal(t, int64(2), f.srv.reader.reads.Load(), "one read of the feed for three streams")
}

// A stream is delivered nothing of a bundle its token may not read — by the token's restriction and by the bundle the
// subscription named. The reader's pass is run by the test, so that what the stream holds is all it was handed; the
// stream is ended by a revocation, and read to its end.
func TestEventsStreamHoldsTheTokensRestriction(t *testing.T) {
	for _, tc := range []struct {
		name, token, params string
	}{
		{name: "the token's bundles", params: `{"name":"memory.changed"}`, token: "ops-only"},
		{name: "the bundle the subscription named", params: `{"name":"memory.changed","arguments":{"bundle":"ops"}}`, token: tokenReader},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.put(t, "ops", "stream/before", note) // the bundle stands before a token is restricted to it
			restricted, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "ops-only", []string{store.ScopeRead}, []string{"ops"})
			require.NoError(t, err)
			f.plain["ops-only"] = restricted
			f.srv = New(f.svc, &Options{Version: testVersion}) // no wake: the test runs the reader's passes
			e := f.endpoint(t, f.plain[tc.token])
			s := openStream(t, e, tc.params)
			f.put(t, "ops", "stream/ops", note)
			f.put(t, "kb", "stream/kb", note)
			f.srv.reader.pass(t.Context())
			tok, err := f.svc.Tokens().Authenticate(t.Context(), e.token)
			require.NoError(t, err)
			require.NoError(t, f.svc.Tokens().RevokeToken(t.Context(), testCompany, tok.ID))
			f.srv.reader.pass(t.Context())

			frames := s.all(t)
			methods := make([]string, 0, len(frames))
			for _, frame := range frames {
				methods = append(methods, frame.Method)
			}
			assert.Equal(t, []string{notifyActive, notifyEvent, notifyTerminated, ""}, methods, "then the final message, which is a response")
			assert.Equal(t, []string{"stream/ops"}, pathsOf(frames), "that bundle's row alone")
		})
	}
}

// A subscription that is refused opens no stream: the extension's error, with the HTTP status the transport
// gives events/poll's.
func TestEventsStreamRefusesAsTheExtensionSays(t *testing.T) {
	f := newFixture(t)
	writeOnly, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "writer-only", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	type answer struct {
		Error *errorDetail `json:"error"`
	}
	for _, tc := range []struct{ name, token, params string }{
		{"an unknown event name", f.plain[tokenReader], `{"name":"email.received"}`},
		{"no read scope", writeOnly, `{"name":"memory.changed"}`},
		{"a cursor of words", f.plain[tokenReader], `{"name":"memory.changed","cursor":"head"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := f.endpoint(t, tc.token)
			status, raw := e.post(methodStream, revisionBody(t, streamID, methodStream, tc.params), nil)
			var refused answer
			require.NoError(t, json.Unmarshal([]byte(raw), &refused), raw)
			require.NotNil(t, refused.Error, "refused: %s", raw)
			pollStatus, pollRaw := e.request(methodPoll, tc.params)
			var poll answer
			require.NoError(t, json.Unmarshal([]byte(pollRaw), &poll))
			assert.Equal(t, poll.Error, refused.Error, "the same error as events/poll")
			assert.Equal(t, pollStatus, status, "and the same HTTP status")
		})
	}
	require.Zero(t, f.srv.reader.count(), "no stream opened")
	// The name header is the transport's check, as for events/poll; and a request without Mcp-Method is told by its body.
	e := f.endpoint(t, f.plain[tokenReader])
	status, raw := e.post(methodStream, revisionBody(t, streamID, methodStream, `{"name":"memory.changed"}`), map[string]string{"Mcp-Name": "email.received"})
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Contains(t, raw, "HeaderMismatch")
	body := revisionBody(t, streamID, methodStream, `{"name":"memory.changed"}`)
	req, err := http.NewRequest(http.MethodPost, e.url, bytes.NewReader(body))
	require.NoError(t, err)
	for key, value := range streamHeaders {
		req.Header.Set(key, value)
	}
	req.Header.Del("Mcp-Method")
	req.Header.Set("Authorization", "Bearer "+e.token)
	resp, err := testClient.Do(req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "text/event-stream")
	assert.Equal(t, 1, f.srv.reader.count(), "the request opened a stream")
	_ = resp.Body.Close()
}

// A stream that cannot take a frame is closed by the frame's deadline: the client returns with its cursor.
// What is asserted is that the stream closes, never how fast.
func TestAStreamThatCannotTakeAFrameIsClosed(t *testing.T) {
	w := &stalledWriter{header: http.Header{}}
	st := &stream{
		meta: subscriptionMeta{ID: json.RawMessage(strconv.Itoa(streamID))}, deadline: testDeadline,
		rc: http.NewResponseController(w), w: w, done: make(chan struct{}),
	}
	frame := notification{JSONRPC: rpcVersion, Method: notifyHeartbeat, Params: heartbeatParams{Cursor: "7", Meta: st.meta}}
	require.False(t, st.write(frame))
	require.True(t, st.closed)
	select {
	case <-st.done:
	default:
		t.Fatal("the stream's handler was not woken")
	}
	require.False(t, st.write(frame), "a closed stream writes nothing")
	require.True(t, w.deadlined, "the deadline was set before the write")
}

// servedCounting is served, and counts the connections the server takes: a test asks that a request
// was served by a connection that stood before it, and not by a new one.
func servedCounting(t *testing.T, srv *Server) (url string, taken *atomic.Int32) {
	t.Helper()
	taken = &atomic.Int32{}
	server := httptest.NewUnstartedServer(srv.Handler())
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			taken.Add(1)
		}
	}
	server.Start()
	t.Cleanup(server.Close)
	return server.URL + "/mcp", taken
}

// A body that ends by an error is kept as how the stream ended — the reader of its end fails on it — and a
// body the server closes ends without one.
func TestAStreamReaderKeepsHowTheBodyEnded(t *testing.T) {
	cut := errors.New("the bound cut the body")
	c := &streamClient{}
	c.read(io.MultiReader(strings.NewReader("data: {\"method\":\"a\"}\n\n"), iotest.ErrReader(cut)), nil)
	frame, ok := <-c.frames
	require.True(t, ok, "the frame before the cut")
	assert.Equal(t, " {\"method\":\"a\"}", frame, "the data after data:, as written")
	_, ok = <-c.frames
	assert.False(t, ok, "the frames ended with the body")
	assert.Same(t, cut, c.err, "by the error the body ended with")

	c = &streamClient{}
	c.read(strings.NewReader("data: {\"method\":\"a\"}\n\n"), nil)
	_, ok = <-c.frames
	require.True(t, ok, "the frame")
	_, ok = <-c.frames
	assert.False(t, ok, "the frames ended with the body")
	assert.NoError(t, c.err, "a body the server closes ends without an error")
}

// A connection that carried a stream serves what is asked of it after: the last frame's write deadline does not
// outlive the stream. The stream is read to the server's own close — a stream the client's bound cut fails the
// test — and the request after it is served by the connection the stream took, counted: a new one would pass
// the request and test nothing.
func TestAConnectionServesAfterAStream(t *testing.T) {
	f := newFixture(t)
	f.srv.frameDeadline, f.srv.heartbeat = testDeadline, testHeartbeat
	url, taken := servedCounting(t, f.srv)
	e := &endpoint{t: t, url: url, token: f.plain[tokenReader]}
	s := openStream(t, e, `{"name":"memory.changed"}`)
	s.next(t)
	require.NoError(t, f.svc.Tokens().RevokeToken(t.Context(), testCompany, f.token(t, tokenReader).ID))
	s.ended(t)                    // the handler returned on the connection the next request takes
	time.Sleep(10 * testDeadline) // the wait is the test's subject: a deadline left set must have run out before the next request
	require.Equal(t, int32(1), taken.Load(), "the stream took one connection")
	e.token = f.plain[tokenWriter]
	status, list := e.rpc("events/list", "{}")
	assert.Equal(t, http.StatusOK, status)
	assert.Nil(t, list.Error)
	assert.Equal(t, int32(1), taken.Load(), "the request after the stream was served by the stream's connection, not by a new one")
}

// stalledWriter is a ResponseWriter that cannot take a frame: its Write answers with an error at the deadline it
// was given.
type stalledWriter struct {
	header    http.Header
	deadline  time.Time
	deadlined bool
}

func (w *stalledWriter) Header() http.Header { return w.header }
func (w *stalledWriter) WriteHeader(int)     {}
func (w *stalledWriter) Flush()              {}
func (w *stalledWriter) SetWriteDeadline(at time.Time) error {
	w.deadline, w.deadlined = at, true
	return nil
}

func (w *stalledWriter) Write([]byte) (int, error) {
	if w.deadlined {
		time.Sleep(time.Until(w.deadline)) // until the deadline it was given
	}
	return 0, errors.New("the write deadline passed")
}

// heldWriter is a ResponseWriter that takes no frame until it is released: a
// slow consumer. A write says it began, waits, then hands the frame on.
type heldWriter struct {
	header   http.Header
	entered  chan struct{}
	frames   chan string
	release  chan struct{}
	deadline time.Time
}

func newHeldWriter() *heldWriter {
	return &heldWriter{
		header: http.Header{}, entered: make(chan struct{}, 2*streamBuffer), frames: make(chan string, 2*streamBuffer),
		release: make(chan struct{}),
	}
}

func (w *heldWriter) Header() http.Header { return w.header }
func (w *heldWriter) WriteHeader(int)     {}
func (w *heldWriter) Flush()              {}
func (w *heldWriter) SetWriteDeadline(at time.Time) error {
	w.deadline = at
	return nil
}
func (w *heldWriter) Write(b []byte) (int, error) {
	w.entered <- struct{}{}
	<-w.release
	w.frames <- string(b)
	return len(b), nil
}

// recordingWriter is a ResponseWriter that takes each frame at once and hands
// it on: a consumer as fast as its feed.
type recordingWriter struct {
	header http.Header
	frames chan string
}

func newRecordingWriter() *recordingWriter {
	return &recordingWriter{header: http.Header{}, frames: make(chan string, 2*streamBuffer)}
}

func (w *recordingWriter) Header() http.Header              { return w.header }
func (w *recordingWriter) WriteHeader(int)                  {}
func (w *recordingWriter) Flush()                           {}
func (w *recordingWriter) SetWriteDeadline(time.Time) error { return nil }
func (w *recordingWriter) Write(b []byte) (int, error) {
	w.frames <- string(b)
	return len(b), nil
}

// ownStream is a stream of its own, as the handler makes one — the buffer and
// the goroutine — over w; its drain ends with the request the test ends. At
// the test's end the stream is closed as the handler closes it, and its
// goroutine is waited: the close ends it.
func ownStream(t *testing.T, w http.ResponseWriter) (st *stream, requestDone chan struct{}) {
	t.Helper()
	requestDone = make(chan struct{})
	st = &stream{
		meta: subscriptionMeta{ID: json.RawMessage(strconv.Itoa(streamID))}, deadline: testDeadline,
		rc: http.NewResponseController(w), w: w, done: make(chan struct{}),
		frames: make(chan any, streamBuffer), writer: make(chan struct{}), pos: feedPos{byNumber: true},
	}
	go st.drain(requestDone)
	t.Cleanup(func() {
		st.writes.Lock()
		st.shut()
		st.writes.Unlock()
		select {
		case <-st.writer:
		case <-time.After(10 * time.Second):
			t.Error("the stream's goroutine stood after the close")
		}
	})
	return st, requestDone
}

// closedNow says whether the stream is closed, read under its lock.
func closedNow(st *stream) bool {
	st.writes.Lock()
	defer st.writes.Unlock()
	return st.closed
}

// rowsN are n rows of one log, numbered from 1: each is past a stream that stands at 0.
func rowsN(n int) []service.Change {
	rows := make([]service.Change, n)
	for i := range rows {
		rows[i].Cursor = int64(i + 1)
	}
	return rows
}

// frameOf is the data line of a frame's text, as the body carries it.
func frameOf(t *testing.T, frame string) string {
	t.Helper()
	_, data, ok := strings.Cut(frame, "data: ")
	require.True(t, ok, "a frame's text", frame)
	return strings.TrimSuffix(data, "\n\n")
}

// framesOf takes n frames from a consumer, in the order they came.
func framesOf(t *testing.T, frames <-chan string, n int) []string {
	t.Helper()
	out := make([]string, 0, n)
	for range n {
		select {
		case f := <-frames:
			out = append(out, frameOf(t, f))
		case <-time.After(10 * time.Second):
			t.Fatalf("frame %d of %d never came", len(out)+1, n)
		}
	}
	return out
}

// cursorsOf are the cursors of event frames, one a frame.
func cursorsOf(t *testing.T, frames []string) []string {
	t.Helper()
	out := make([]string, 0, len(frames))
	for _, frame := range frames {
		var n struct {
			Params struct {
				Cursor string `json:"cursor"`
			} `json:"params"`
		}
		require.NoError(t, json.Unmarshal([]byte(frame), &n), frame)
		out = append(out, n.Params.Cursor)
	}
	return out
}

// A slow consumer holds no other: the reader hands it its frames — to its
// buffer, never waiting for its connection — and goes on to the others, whose
// frames are written while the slow one still has taken nothing. Handshakes
// alone: the slow consumer says when its write began, and takes nothing until
// released.
func TestASlowStreamHoldsNoOther(t *testing.T) {
	slowW := newHeldWriter()
	slow, _ := ownStream(t, slowW)
	fastW := newRecordingWriter()
	fast, _ := ownStream(t, fastW)
	rows := rowsN(3)
	slow.deliver(rows, "", feedPos{byNumber: true}, false)
	select {
	case <-slowW.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the slow consumer's write never began")
	}
	fast.deliver(rows, "", feedPos{byNumber: true}, false) // the same pass, the next stream
	assert.Equal(t, []string{"1", "2", "3"}, cursorsOf(t, framesOf(t, fastW.frames, 3)), "the frames in the feed's order")
	select {
	case <-slowW.frames:
		t.Fatal("the slow consumer's frame was written before it was released")
	default:
	}
	assert.False(t, closedNow(slow), "a slow consumer alone closes nothing")

	close(slowW.release)
	assert.Equal(t, []string{"1", "2", "3"}, cursorsOf(t, framesOf(t, slowW.frames, 3)), "the frames in the feed's order")
}

// A consumer slower than its buffer is closed as one that cannot take a frame:
// the reader hands it a page past what its goroutine took, the next frame finds
// the buffer full, and the stream is closed — never a blocked reader, never a
// dropped frame: what was handed is written still, and the others go on.
func TestAStreamBehindItsBufferIsClosed(t *testing.T) {
	slowW := newHeldWriter()
	slow, _ := ownStream(t, slowW)
	fastW := newRecordingWriter()
	fast, _ := ownStream(t, fastW)
	// One frame, taken by the stream's goroutine, whose write waits: the buffer is empty.
	slow.writes.Lock()
	require.True(t, slow.enqueue(slow.event(&rowsN(1)[0], "", false)))
	slow.writes.Unlock()
	select {
	case <-slowW.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the slow consumer's write never began")
	}
	slow.deliver(rowsN(streamBuffer+1), "", feedPos{byNumber: true}, false) // a page and one frame more
	require.True(t, closedNow(slow), "a consumer behind its buffer is closed")
	select {
	case <-slow.done:
	default:
		t.Fatal("the stream's handler was not woken")
	}
	slow.writes.Lock()
	taken := slow.enqueue(slow.event(&rowsN(1)[0], "", false))
	slow.writes.Unlock()
	assert.False(t, taken, "a closed stream takes nothing")

	fast.deliver(rowsN(3), "", feedPos{byNumber: true}, false) // the others go on
	assert.Equal(t, []string{"1", "2", "3"}, cursorsOf(t, framesOf(t, fastW.frames, 3)))
	assert.False(t, closedNow(fast))

	close(slowW.release)
	written := framesOf(t, slowW.frames, streamBuffer+1) // the frame taken and the page handed, in order
	cursors := cursorsOf(t, written)
	assert.Equal(t, "1", cursors[0])
	assert.Equal(t, strconv.Itoa(streamBuffer), cursors[len(cursors)-1])
	assert.Len(t, cursors, streamBuffer+1)
}

// The stream's goroutine ends with the request: the client's abort, the server's stop.
func TestAStreamsGoroutineEndsWithTheRequest(t *testing.T) {
	st, requestDone := ownStream(t, newRecordingWriter())
	close(requestDone)
	select {
	case <-st.writer:
	case <-time.After(10 * time.Second):
		t.Fatal("the goroutine stood after the request's end")
	}
}
