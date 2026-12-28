package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"

	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The stream of events/stream on /mcp: one long-lived POST answered with SSE
// frames. The frames carry identifiers only — a row of the change feed — and
// every one is flushed as written. docs/mcp.md §6a is the contract.
const (
	methodStream = "events/stream"
	// The messages of a stream.
	rpcVersion       = "2.0"
	notifyActive     = "notifications/events/active"
	notifyEvent      = "notifications/events/event"
	notifyHeartbeat  = "notifications/events/heartbeat"
	notifyError      = "notifications/events/error"
	notifyTerminated = "notifications/events/terminated"
	// minHeartbeat and maxHeartbeat bound the interval a client suggests.
	minHeartbeat = time.Second
	maxHeartbeat = time.Minute
	// defaultFrameDeadline is how long one frame may take to be written: a
	// stream that cannot take it is closed, and the client returns with its
	// cursor.
	defaultFrameDeadline = 10 * time.Second
	// streamBuffer is how many frames a stream's buffer holds: a page of the
	// feed. The reader hands a frame to the buffer and never to the
	// connection — a stream that cannot take its frames is paid by its own
	// goroutine alone — and a buffer found full is a consumer slower than its
	// feed: the stream is closed, as one that cannot take a frame.
	streamBuffer = service.MaxChangesLimit
	// codeInternal is the code of notifications/events/error: the feed could
	// not be read, and the stream stays.
	codeInternal = -32603
	// reasonRevoked is what ends a stream whose token is gone.
	reasonRevoked = "Access revoked"
)

// subscriptionMeta is the _meta of every message of one stream: the id of its
// events/stream request, the correlation key of a subscription stream.
type subscriptionMeta struct {
	ID json.RawMessage `json:"io.modelcontextprotocol/subscriptionId"`
}

// activeParams confirms a stream: the position it starts from, whether that is
// later than the cursor the client sent, and the heartbeat granted.
type activeParams struct {
	Cursor      string           `json:"cursor"`
	Truncated   bool             `json:"truncated"`
	HeartbeatMs int              `json:"heartbeatMs"`
	Meta        subscriptionMeta `json:"_meta"`
}

// errorDetail is the extension's nested error of an error or a termination.
type errorDetail struct {
	Code    int64             `json:"code"`
	Message string            `json:"message"`
	Data    map[string]string `json:"data,omitempty"`
}

// errorParams is the payload of notifications/events/error and of
// notifications/events/terminated.
type errorParams struct {
	Error errorDetail      `json:"error"`
	Meta  subscriptionMeta `json:"_meta"`
}

// eventParams is one occurrence on a stream: the row under data, and the
// position after it.
type eventParams struct {
	EventID   string           `json:"eventId"`
	Name      string           `json:"name"`
	Timestamp string           `json:"timestamp"`
	Data      service.Change   `json:"data"`
	Cursor    string           `json:"cursor"`
	Meta      subscriptionMeta `json:"_meta"`
}

// heartbeatParams is the position the reader has checked the stream up to.
type heartbeatParams struct {
	Cursor string           `json:"cursor"`
	Meta   subscriptionMeta `json:"_meta"`
}

// notification is one message of a stream.
type notification struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params"`
}

// finalMessage is the StreamEventsResult: an empty result that closes the
// stream. It is sent when the server ends it; a client that aborted it gets
// none.
type finalMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  struct {
		ResultType string           `json:"resultType"`
		Meta       subscriptionMeta `json:"_meta"`
	} `json:"result"`
}

// stream is one open events/stream: what its handler and the reader share.
// The stream's lock, writes, is held for its bookkeeping alone — the
// position, the heartbeat's clock and the close — and never across a write
// to the connection: a frame is handed to the buffer under it, and the
// stream's own goroutine writes the frames to the connection in the order
// they were handed. A slow consumer blocks its own goroutine only.
type stream struct {
	id   json.RawMessage
	meta subscriptionMeta
	// secret is the request's bearer: the token is looked up again before every
	// delivery.
	secret string
	// bundle is the bundle the subscription named, empty for every one.
	bundle    string
	heartbeat time.Duration
	// deadline bounds the writing of one frame.
	deadline time.Duration
	rc       *http.ResponseController
	w        http.ResponseWriter
	// frames is the buffer the handler and the reader hand to; its goroutine drains it.
	frames chan any
	// done is closed when the stream ends from the server's side, and writer
	// when its goroutine has: the handler returns after it, so that no frame
	// is written once the handler has returned.
	done   chan struct{}
	writer chan struct{}

	writes sync.Mutex
	closed bool
	// pos is where the stream stands in the feed: read under writes.
	pos feedPos
	// last is when the stream was last handed a message.
	last time.Time
}

// streamRequested serves an events/stream request and says whether it was one:
// a POST told by its Mcp-Method header and, without one, by the method its
// body names. The name header is checked as for events/poll. The transport has
// no events/stream: this handler is the stream, on /mcp alone.
func (s *Server) streamRequested(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodPost {
		return false
	}
	method := r.Header.Get(headerMethod)
	if method == "" {
		method = bodyMethod(readBody(r))
	}
	if method != methodStream {
		return false
	}
	names := r.Header.Values(headerName)
	if len(names) != 1 {
		names = []string{""}
	}
	body := readBody(r)
	if !checkNameHeader(w, body, names[0]) {
		return true
	}
	s.serveStream(w, r, body)
	return true
}

// serveStream answers events/stream: a subscription is refused before its
// stream opens — a JSON-RPC error, as the transport answers events/poll's —
// and otherwise the response is the stream until the client aborts the request
// or the reader ends it. No event is kept in memory: the feed is the record.
func (s *Server) serveStream(w http.ResponseWriter, r *http.Request, body []byte) {
	var req struct {
		ID     json.RawMessage `json:"id"`
		Params struct {
			Name        string             `json:"name"`
			Arguments   *memoryChangedArgs `json:"arguments"`
			Cursor      *string            `json:"cursor"`
			HeartbeatMs int                `json:"heartbeatMs"`
		} `json:"params"`
	}
	if json.Unmarshal(body, &req) != nil || len(req.ID) == 0 || string(req.ID) == "null" {
		req.ID = json.RawMessage("null")
		refuseStream(w, req.ID, eventsError(jsonrpc.CodeInvalidParams, map[string]string{"reason": "one request with an id"}))
		return
	}
	tok := bearer.From(r.Context())
	if tok == nil || !tok.HasScope(store.ScopeRead) {
		refuseStream(w, req.ID, eventsError(codeForbidden, map[string]string{"reason": "read scope"}))
		return
	}
	if req.Params.Name != eventMemoryChanged {
		refuseStream(w, req.ID, eventsError(codeNotFound, map[string]string{"kind": "event"}))
		return
	}
	since, cursor, err := pollCursor(req.Params.Cursor)
	if err != nil {
		refuseStream(w, req.ID, err)
		return
	}
	st := &stream{
		id: req.ID, meta: subscriptionMeta{ID: req.ID},
		secret: bearerSecret(r), heartbeat: s.grantedHeartbeat(req.Params.HeartbeatMs),
		deadline: s.frameDeadline, rc: http.NewResponseController(w), w: w, done: make(chan struct{}),
		frames: make(chan any, streamBuffer), writer: make(chan struct{}),
	}
	if req.Params.Arguments != nil {
		st.bundle = req.Params.Arguments.Bundle
	}
	start, truncated, backlog, err := s.opening(r.Context(), tok, st.bundle, since, cursor)
	if err != nil {
		refuseStream(w, req.ID, openingError(err))
		return
	}
	// The confirmation carries the position the stream is read from — the
	// cursor the client sent — so that a client keeps it until the events
	// advance it; the reader's own position is past the backlog.
	shown := start.text
	switch {
	case since != nil && !truncated:
		shown = feedCursorText(*since)
	case cursor != "" && !truncated:
		shown = cursor
	}
	st.pos, st.last = start, time.Now()
	// The headers go before the first frame is written, and the opening goes
	// to the buffer under the lock, before the reader's frames.
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	st.writes.Lock()
	s.reader.add(st) //nolint:contextcheck // the reader's context is its own: it outlives every request
	if st.enqueue(notification{JSONRPC: rpcVersion, Method: notifyActive, Params: activeParams{
		Cursor: shown, Truncated: truncated, HeartbeatMs: int(st.heartbeat / time.Millisecond), Meta: st.meta,
	}}) {
		for i := range backlog {
			o := &backlog[i]
			if !st.enqueue(notification{JSONRPC: rpcVersion, Method: notifyEvent, Params: eventParams{
				EventID: o.EventID, Name: o.Name, Timestamp: o.Timestamp, Data: o.Data, Cursor: o.Cursor, Meta: st.meta,
			}}) {
				break
			}
		}
	}
	st.writes.Unlock()
	go st.drain(r.Context().Done())
	select {
	case <-st.done:
	case <-r.Context().Done():
	}
	// The stream is over: nothing is handed to it after this, and its
	// goroutine writes what it was handed before — then the handler returns,
	// and the connection's write deadline — the last frame's — must not
	// outlive it.
	st.writes.Lock()
	st.shut()
	st.writes.Unlock()
	<-st.writer
	st.writes.Lock()
	_ = st.rc.SetWriteDeadline(time.Time{})
	st.writes.Unlock()
	s.reader.remove(st)
}

// opening is where a stream starts: a null cursor is the head, a baseline; a
// cursor sent is replayed under the byte budget of a page, as events/poll
// answers it — and when more follows that page, the stream starts at the head
// and is told so: the backlog past a page is not replayed. Over several logs
// the baseline is at every head and each frame carries the position after its
// row, as the page answers its cursor; over one log both are the log's number. A bundle named is one log's,
// the base's own — in a database of its own too: a position sent with it is read at the base's entry once, and
// the stream answers numbers from its first frame on, as docs/mcp.md promises a named bundle.
func (s *Server) opening(ctx context.Context, tok *store.Token, bundle string, since *int64, cursor string) (start feedPos, truncated bool, backlog []eventOccurrence, err error) {
	if bundle != "" && cursor != "" {
		// A bundle named is one log's, the base's: a position sent is read at that log's entry in it — once —,
		// and from its first frame on the stream is by number, as over one log.
		n, err := s.baseEntry(ctx, tok, bundle, cursor)
		if err != nil {
			return feedPos{}, false, nil, fmt.Errorf("events/stream: %w", err)
		}
		since, cursor = &n, ""
	}
	if since == nil && cursor == "" {
		start, err := s.baseline(ctx, tok, bundle)
		if err != nil {
			return feedPos{}, false, nil, fmt.Errorf("events/stream: %w", err)
		}
		return start, false, nil, nil
	}
	page, err := s.pollPage(ctx, tok, bundle, since, cursor, 0)
	if err != nil {
		return feedPos{}, false, nil, fmt.Errorf("events/stream: %w", err)
	}
	if page.HasMore {
		start, err := s.baseline(ctx, tok, bundle)
		if err != nil {
			return feedPos{}, false, nil, fmt.Errorf("events/stream: %w", err)
		}
		return start, true, nil, nil
	}
	if start, err = positionAt(page.Cursor); err != nil {
		return feedPos{}, false, nil, fmt.Errorf("events/stream: %w", err)
	}
	// Each replayed row is followed by the position after every row replayed up to it: from where the page opened,
	// moved by each row in turn — its own log's entry, as the logs of the rows before it. A page over several logs
	// answers a position — from 0 as from any cursor, at no entry: the beginning of every log — and its frames
	// carry positions; over one log they carry the log's numbers.
	opened := cursor
	if since != nil {
		opened = feedCursorText(*since)
		if !start.byNumber {
			var none service.FeedPosition
			if opened, err = none.Cursor(); err != nil {
				return feedPos{}, false, nil, fmt.Errorf("events/stream: %w", err)
			}
		}
	}
	at, err := positionAt(opened)
	if err != nil {
		return feedPos{}, false, nil, fmt.Errorf("events/stream: %w", err)
	}
	log, err := s.bundleLog(ctx, tok, bundle, page.Cursor)
	if err != nil {
		return feedPos{}, false, nil, fmt.Errorf("events/stream: %w", err)
	}
	for i := range page.Events {
		page.Events[i].Cursor = at.after(&page.Events[i].Data, log)
		at.advance(&page.Events[i].Data, log, page.Events[i].Cursor)
	}
	return start, false, page.Events, nil
}

// baseEntry is the number a position holds for the log of the bundle named: the log's beginning when the
// position does not know it. The bundle must be one the token may read.
func (s *Server) baseEntry(ctx context.Context, tok *store.Token, bundle, cursor string) (int64, error) {
	pos, err := service.ReadFeedPosition(cursor)
	if err != nil {
		return 0, fmt.Errorf("the feed's position: %w", err)
	}
	log, err := s.svc.BundleLog(ctx, tok, bundle)
	if err != nil {
		return 0, fmt.Errorf("the base's log: %w", err)
	}
	return pos.ReadAfter(log), nil
}

// baseline is the head of the feed a stream starts at with no cursor, or when a backlog past a page is left
// out: a position a log, over one log the head's number.
func (s *Server) baseline(ctx context.Context, tok *store.Token, bundle string) (feedPos, error) {
	base, err := s.svc.ChangesCursor(ctx, tok, nil, "", bundle, "", 0)
	if err != nil {
		return feedPos{}, fmt.Errorf("the feed's baseline: %w", err)
	}
	start, err := positionAt(pageCursor(base))
	if err != nil {
		return feedPos{}, fmt.Errorf("the feed's baseline: %w", err)
	}
	return start, nil
}

// bundleLog is the log a base named is read in — the database of its own — when the page is a position's:
// its rows come without their log's name there, and a stream tells each by it. A page of one log needs none:
// the row's number is its place.
func (s *Server) bundleLog(ctx context.Context, tok *store.Token, bundle, text string) (string, error) {
	if bundle == "" {
		return "", nil
	}
	if _, number := feedNumber(text); number {
		return "", nil
	}
	log, err := s.svc.BundleLog(ctx, tok, bundle)
	if err != nil {
		return "", fmt.Errorf("the base's log: %w", err)
	}
	return log, nil
}

// openingError is a read that failed before the stream opened: a bundle the
// token may not read is Forbidden, as on every read; a number other than 0
// over several logs is a cursor this server did not issue, InvalidParams — as
// events/poll answers it; anything else is an internal error.
func openingError(err error) error {
	switch {
	case errors.Is(err, service.ErrNoBundle):
		return eventsError(codeForbidden, map[string]string{"reason": "bundle"})
	case errors.Is(err, service.ErrFeedBareSince):
		return eventsError(jsonrpc.CodeInvalidParams, nil)
	}
	return eventsError(codeInternal, nil)
}

// grantedHeartbeat is the interval a stream is granted: the client's
// suggestion within the bounds, the interval without one.
func (s *Server) grantedHeartbeat(suggestMs int) time.Duration {
	if suggestMs <= 0 {
		return s.heartbeat
	}
	return min(max(time.Duration(suggestMs)*time.Millisecond, minHeartbeat), maxHeartbeat)
}

// bearerSecret is the bearer of an authenticated request, as its gate read it.
func bearerSecret(r *http.Request) string {
	_, secret, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	return strings.TrimSpace(secret)
}

// refuseStream answers an events/stream request that opens no stream: the
// extension's error as the transport answers events/poll's — HTTP 400 for
// InvalidParams, 503 for an internal one, 200 for the rest — in one JSON body.
func refuseStream(w http.ResponseWriter, id json.RawMessage, err error) {
	var rpc *jsonrpc.Error
	if !errors.As(err, &rpc) || rpc == nil {
		rpc = &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: codeName(jsonrpc.CodeInvalidParams)}
	}
	status := http.StatusOK
	switch rpc.Code {
	case jsonrpc.CodeInvalidParams:
		status = http.StatusBadRequest
	case codeInternal:
		status = http.StatusServiceUnavailable
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": rpcVersion, "id": id, "error": rpc}) //nolint:errchkjson // the types are the wire's own
}

// enqueue hands a message to the stream's goroutine, which writes it in its
// turn; last moves with it, as the clock of the heartbeat. writes must be
// held, and is held for this bookkeeping alone: the goroutine's write to the
// connection is its own. ok is false when the stream is closed — it was, or
// the buffer is full: a consumer slower than its feed is closed as one that
// cannot take a frame, and the frames it was handed are written still.
func (st *stream) enqueue(v any) bool {
	if st.closed {
		return false // nothing lands behind the final drain: a closed stream takes no frame
	}
	select {
	case st.frames <- v:
		st.last = time.Now()
		return true
	case <-st.done:
		return false
	default:
		st.shut()
		return false
	}
}

// drain is the stream's goroutine: it writes what it is handed to the
// connection, in the order it was handed — a send on a channel happens before
// the receive that takes it — and ends on the stream's close or the request's
// end. What was handed before the close is written still: the final message
// is the last of it.
func (st *stream) drain(requestDone <-chan struct{}) {
	defer close(st.writer)
	for {
		select {
		case v := <-st.frames:
			if !st.write(v) {
				return
			}
		case <-st.done:
			for {
				select {
				case v := <-st.frames:
					if !st.write(v) {
						return
					}
				default:
					return
				}
			}
		case <-requestDone:
			return
		}
	}
}

// write sends one message and flushes it, under the frame's deadline. ok is
// false when this message could not be written and closed the stream. It is
// the stream's goroutine's alone — or a test's, on a stream of its own — and
// never runs under writes: the lock is taken for the close alone, and held
// across no write to the connection. A closed stream is closed to handing
// alone: its goroutine writes what it was handed before the close — the final
// message is the last of it.
func (st *stream) write(v any) bool {
	_ = st.rc.SetWriteDeadline(time.Now().Add(st.deadline))
	frame, err := json.Marshal(v)
	if err == nil {
		_, err = fmt.Fprintf(st.w, "event: message\ndata: %s\n\n", frame)
		if flushErr := st.rc.Flush(); err == nil {
			err = flushErr
		}
	}
	if err != nil {
		st.writes.Lock()
		st.shut()
		st.writes.Unlock()
		return false
	}
	return true
}

// shut ends the stream from the server's side: nothing more is handed to it,
// its goroutine writes what it was handed still, then its handler returns.
// writes must be held.
func (st *stream) shut() {
	if !st.closed {
		st.closed = true
		close(st.done)
	}
}
