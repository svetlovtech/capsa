package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The Events extension is served over the change feed: events/list and
// events/poll are custom methods of the SDK's server, so /mcp and stdio both
// answer them; events/stream is a handler of capsa's own on /mcp
// (events_stream.go). docs/mcp.md §6a is the contract.
const (
	// eventsExtension is the identifier, as capabilities.extensions carries it.
	eventsExtension = "io.modelcontextprotocol/events"
	// EventMemoryChanged is the one event type capsa sends: one occurrence a
	// row of the change feed, identifiers only.
	EventMemoryChanged = "memory.changed"
	// resultComplete: every result of the extension says it is complete.
	resultComplete = "complete"
	// heartbeatInterval is how often a stream at rest is sent a heartbeat,
	// and the interval events/poll recommends.
	heartbeatInterval = 30 * time.Second
	// The extension's error codes, allocated by the specification: an unknown
	// event name, and a principal not permitted for the event and arguments.
	codeNotFound  = -32023
	codeForbidden = -32024
	// codeHeaderMismatch is the transport's: a header that does not match the body.
	codeHeaderMismatch = -32020

	methodList = "events/list"
	methodPoll = "events/poll"
	// The transport's headers, as the revision names them.
	headerMethod = "Mcp-Method"
	headerName   = "Mcp-Name"
)

// The two schemas of memory.changed: the arguments a subscription narrows it
// with, and a row of the change feed as memory_changes answers it.
const (
	memoryChangedInput   = `{"type":"object","properties":{"bundle":{"type":"string","description":"Only the changes of this bundle slug; absent, every bundle the token may read"}},"additionalProperties":false}`
	memoryChangedPayload = `{"type":"object","properties":{` +
		`"cursor":{"type":"integer","description":"The change's place in the feed: the cursor after it"},` +
		`"at":{"type":"string","format":"date-time","description":"When the change was written"},` +
		`"kind":{"type":"string","description":"The action: concept.put, concept.edit, concept.deprecate, concept.delete, concept.restore, file.put, asset.upsert, file.fetch, connection.create, connection.update, connection.delete, connection.sync, task.create, task.claim, task.complete, task.fail, task.release, task.lease_soon, bundle.import, bundle.delete, plugin.enable, plugin.disable"},` +
		`"actor":{"type":"string","description":"Whose write it was: a token's name, never content. Absent when the row names nobody"},` +
		`"token_id":{"type":"string","description":"The id of the token whose write it was. Absent when the row carries none"},` +
		`"bundle":{"type":"string","description":"The bundle's slug"},` +
		`"path":{"type":"string","description":"The concept's path. Absent for a change of a whole bundle"},` +
		`"version":{"type":"integer","description":"The concept's version after the change. Absent for a bundle-wide change"}` +
		`},"required":["cursor","at","kind","bundle"]}`
)

// eventDescriptor is one event type as events/list announces it.
type eventDescriptor struct {
	Name          string          `json:"name"`
	Title         string          `json:"title,omitempty"`
	Description   string          `json:"description"`
	Delivery      []string        `json:"delivery"`
	InputSchema   json.RawMessage `json:"inputSchema"`
	PayloadSchema json.RawMessage `json:"payloadSchema"`
}

// eventOccurrence is one event as delivered: a row of the change feed under
// data, and never content.
type eventOccurrence struct {
	EventID   string         `json:"eventId"`
	Name      string         `json:"name"`
	Timestamp string         `json:"timestamp"`
	Data      service.Change `json:"data"`
	// Cursor is the position after the event: a stream's frame carries it, and
	// a poll's occurrence does not, its page being under one cursor.
	Cursor string `json:"cursor,omitempty"`
}

// eventsListResult is events/list's answer: every event type, on one page.
type eventsListResult struct {
	gomcp.ResultBase
	ResultType string            `json:"resultType"`
	Events     []eventDescriptor `json:"events"`
}

// eventsListParams is events/list's request: nothing, or a page's cursor.
type eventsListParams struct {
	gomcp.ParamsBase
	Cursor string `json:"cursor"`
}

// eventsPollParams is events/poll's request: one subscription, its cursor and
// its page.
type eventsPollParams struct {
	gomcp.ParamsBase
	Name      string             `json:"name"`
	Arguments *memoryChangedArgs `json:"arguments,omitempty"`
	// Cursor is null or absent for a baseline at the head: nothing is replayed.
	Cursor    *string `json:"cursor"`
	MaxAgeMs  int64   `json:"maxAgeMs,omitempty"`
	MaxEvents int     `json:"maxEvents,omitempty"`
}

// memoryChangedArgs are the arguments of a memory.changed subscription.
type memoryChangedArgs struct {
	Bundle string `json:"bundle"`
}

// eventsPollResult is events/poll's answer: a page, oldest first.
type eventsPollResult struct {
	gomcp.ResultBase
	ResultType string            `json:"resultType"`
	Events     []eventOccurrence `json:"events"`
	// Cursor is the position after the page: what the next poll sends back.
	Cursor     string `json:"cursor"`
	Truncated  bool   `json:"truncated"`
	HasMore    bool   `json:"hasMore"`
	NextPollMs int    `json:"nextPollMs"`
}

// memoryChanged is the one event type capsa sends, by both modes.
func memoryChanged() eventDescriptor {
	return eventDescriptor{
		Name:        EventMemoryChanged,
		Description: "A concept, a task or a bundle of the knowledge changed: one occurrence a row of the change feed, as memory_changes lists it. Identifiers only, never content.",
		Delivery:    []string{"poll", "push"},
		InputSchema: json.RawMessage(memoryChangedInput), PayloadSchema: json.RawMessage(memoryChangedPayload),
	}
}

// registerEvents adds the extension's two request-and-answer methods to an SDK
// server.
func (s *Server) registerEvents(sdk *gomcp.Server) {
	list := func(context.Context, *gomcp.ServerSession, *eventsListParams) (*eventsListResult, error) {
		return &eventsListResult{ResultType: resultComplete, Events: []eventDescriptor{memoryChanged()}}, nil
	}
	// Each returns an error only when its name shadows a standard method: a
	// fixed name here, which the tests that call both would show.
	_ = gomcp.AddReceivingCustomMethod(sdk, methodList, list)
	poll := func(ctx context.Context, _ *gomcp.ServerSession, in *eventsPollParams) (*eventsPollResult, error) {
		return s.poll(ctx, in)
	}
	_ = gomcp.AddReceivingCustomMethod(sdk, methodPoll, poll)
}

// poll answers events/poll: the feed's rows after the cursor, under the token's
// restriction and the bundle named, one page. A null cursor is a baseline at
// the head. An error before the page is the extension's: its code, its name.
func (s *Server) poll(ctx context.Context, in *eventsPollParams) (*eventsPollResult, error) {
	tok := s.token(ctx)
	if tok == nil || !tok.HasScope(store.ScopeRead) {
		return nil, eventsError(codeForbidden, map[string]string{"reason": "read scope"})
	}
	if in.Name != EventMemoryChanged {
		return nil, eventsError(codeNotFound, map[string]string{"kind": "event"})
	}
	since, cursor, err := pollCursor(in.Cursor)
	if err != nil {
		return nil, err
	}
	bundle := ""
	if in.Arguments != nil {
		bundle = in.Arguments.Bundle
	}
	out, err := s.pollPage(ctx, tok, bundle, since, cursor, in.MaxEvents)
	switch {
	case errors.Is(err, service.ErrNoBundle):
		// A bundle the token may not read answers as an unknown one, as on every read.
		return nil, eventsError(codeForbidden, map[string]string{"reason": "bundle"})
	case errors.Is(err, service.ErrFeedBareSince):
		// Over several logs a number other than 0 names no log: a cursor this server did not issue, as one that does not decode.
		return nil, eventsError(jsonrpc.CodeInvalidParams, nil)
	}
	return out, err
}

// pollCursor reads the cursor of events/poll as the feed's: null and absent
// are no cursor — the baseline, at every head; digits are a number of one log,
// the home's, or 0 — the beginning of every log; anything else is the text of
// a position over several logs, as the page before answered it. A cursor that
// is neither is refused as not issued: InvalidParams.
func pollCursor(raw *string) (since *int64, cursor string, err error) {
	if raw == nil {
		return nil, "", nil
	}
	if seq, ok := feedNumber(*raw); ok {
		return &seq, "", nil
	}
	if _, err := service.ReadFeedPosition(*raw); err != nil {
		return nil, "", eventsError(jsonrpc.CodeInvalidParams, nil)
	}
	return nil, *raw, nil
}

// pageCursor is where a page of the feed stands: the position its next_cursor
// names over several logs, a number of one log otherwise.
func pageCursor(page *service.ChangePage) string {
	if page.NextCursor != "" {
		return page.NextCursor
	}
	return feedCursorText(page.Next)
}

// pollPage is one page of the feed as events/poll answers it: the changes after
// the cursor, oldest first, cut to the byte budget like any list. A page cut
// by the budget ends after its last row kept, and more follows. Over several
// logs the page is the feed's own — every log the token may read — and its
// cursor the position after the rows kept; over one log the page and its
// cursor are as they always were.
func (s *Server) pollPage(ctx context.Context, tok *store.Token, bundle string, since *int64, cursor string, limit int) (*eventsPollResult, error) {
	page, err := s.svc.ChangesCursor(ctx, tok, since, cursor, bundle, "", limit)
	if err != nil {
		return nil, fmt.Errorf("events/poll: %w", err)
	}
	out := &eventsPollResult{
		ResultType: resultComplete, Events: []eventOccurrence{}, Cursor: pageCursor(page),
		HasMore: page.HasMore, NextPollMs: int(heartbeatInterval / time.Millisecond),
	}
	overLogs := overSeveralLogs(bundle, page)
	for i := range page.Changes {
		out.Events = append(out.Events, occurrenceOf(&page.Changes[i], overLogs))
	}
	whole := len(out.Events)
	kept := fitRows(s, out.Events, func(kept []eventOccurrence) any {
		out.Events = kept
		return out
	})
	out.Events = kept
	switch {
	case len(kept) == whole:
	case len(kept) == 0:
		return nil, fmt.Errorf("events/poll: the byte budget (%d bytes) cannot hold one change's row; raise CAPSA_MCP_MAX_RESULT_BYTES", s.opts.MaxResultBytes)
	default:
		out.Cursor, out.HasMore = feedCursorText(kept[len(kept)-1].Data.Cursor), true
		after, err := page.CursorAfter(len(kept))
		if err != nil {
			return nil, fmt.Errorf("events/poll: the page's continuation: %w", err)
		}
		if after != "" {
			out.Cursor = after
		}
	}
	return out, nil
}

// occurrenceOf is a row of the feed as one event. Over one log the event's id
// is the row's seq, the upstream's own identifier, as it always was. Over
// several logs one number stands in several logs, and the id is the log's name,
// eventLogSeparator and the row's number in it — ":13" for a row of the home's,
// whose log has no name, as in log; "b_ops_9f1c2e3:8" for a base's —: two rows
// under one number are two events with two ids, and a client that discards
// duplicates keeps one of each id.
func occurrenceOf(c *service.Change, overLogs bool) eventOccurrence {
	id := feedCursorText(c.Cursor)
	if overLogs {
		id = c.Log + eventLogSeparator + id
	}
	return eventOccurrence{
		EventID: id, Name: EventMemoryChanged,
		Timestamp: c.At.UTC().Format(time.RFC3339Nano), Data: *c,
	}
}

// eventLogSeparator stands between a log's name and a row's number in an
// eventId over several logs. A database's name is of a-z, 0-9 and _ alone, so
// the name ends at the first of it.
const eventLogSeparator = ":"

// overSeveralLogs says whether a page of the feed spans several logs: no base
// named, and a position answered. A base named is one log's — in a database of
// its own too, where its page answers a position as well — and there the id of
// a row is its number.
func overSeveralLogs(bundle string, page *service.ChangePage) bool {
	return bundle == "" && page.NextCursor != ""
}

// feedCursorText is a position of the feed as the client carries it.
func feedCursorText(seq int64) string { return strconv.FormatInt(seq, 10) }

// feedNumber reads a cursor that is a number of one log: digits alone, at most
// eighteen. ok is false for any other text.
func feedNumber(text string) (int64, bool) {
	if text == "" || len(text) > 18 {
		return 0, false
	}
	for _, c := range []byte(text) {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	seq, err := strconv.ParseInt(text, 10, 64)
	return seq, err == nil
}

// eventsError is the JSON-RPC error an events/* request is refused with: the
// code, its name as the message, and the typed data its table names.
func eventsError(code int64, data map[string]string) error {
	err := &jsonrpc.Error{Code: code, Message: codeName(code)}
	if data != nil {
		err.Data, _ = json.Marshal(data)
	}
	return err
}

// codeName is the specification's name of an error code.
func codeName(code int64) string {
	switch code {
	case codeNotFound:
		return "NotFound"
	case codeForbidden:
		return "Forbidden"
	case codeHeaderMismatch:
		return "HeaderMismatch"
	default:
		return "InvalidParams"
	}
}

// eventsNameChecked is the extension's check in front of the transport: an
// events/poll request carries the name of its event in the Mcp-Name header,
// which the transport does not check for a custom method. The request is told
// by its Mcp-Method header and, without one, by the method its body names; the
// body read for it is given back to the transport. ok is false when the request
// was refused.
func eventsNameChecked(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodPost {
		return true
	}
	method := r.Header.Get(headerMethod)
	if method != methodPoll && (method != "" || bodyMethod(readBody(r)) != methodPoll) {
		return true
	}
	names := r.Header.Values(headerName)
	if len(names) != 1 {
		names = []string{""}
	}
	return checkNameHeader(w, readBody(r), names[0])
}

// readBody reads a request's body, bounded as the transport bounds it, and
// puts it back for the transport.
func readBody(r *http.Request) []byte {
	body, _ := io.ReadAll(io.LimitReader(r.Body, maxRequestBytes+1)) // a body that cannot be read is the transport's to refuse
	r.Body = io.NopCloser(bytes.NewReader(body))
	return body
}

// bodyMethod is the method a body names: empty when it is not a request.
func bodyMethod(body []byte) string {
	var req struct {
		Method string `json:"method"`
	}
	_ = json.Unmarshal(body, &req) //nolint:errchkjson // a body that is not a request names no method
	return req.Method
}

// checkNameHeader is the transport's server validation of Mcp-Name for a
// request the transport does not check: the header carries the name the body
// asks for, plain or in the Base64 sentinel. A missing header or another name
// is HTTP 400 with HeaderMismatch, as the transport answers a core method. A
// body that is not a request goes on: the transport refuses it in its own words.
func checkNameHeader(w http.ResponseWriter, body []byte, header string) bool {
	var req struct {
		ID     json.RawMessage `json:"id"`
		Params struct {
			Name string `json:"name"`
		} `json:"params"`
	}
	if json.Unmarshal(body, &req) != nil || len(req.ID) == 0 {
		return true
	}
	if name, ok := decodeNameHeader(header); ok && name == req.Params.Name {
		return true
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"error":{"code":%d,"message":%q}}`, req.ID, codeHeaderMismatch,
		"HeaderMismatch: the Mcp-Name header must carry the name of the event asked for")
	return false
}

// decodeNameHeader reads a name header: a plain value, or one in the transport's
// Base64 sentinel. ok is false for a sentinel that does not decode.
func decodeNameHeader(value string) (name string, ok bool) {
	if encoded, found := strings.CutPrefix(value, "=?base64?"); found {
		if encoded, found = strings.CutSuffix(encoded, "?="); found {
			decoded, err := base64.StdEncoding.DecodeString(encoded)
			if err != nil {
				return "", false
			}
			return string(decoded), true
		}
	}
	return value, true
}
