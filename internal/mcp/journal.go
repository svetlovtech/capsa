package mcp

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The journal: every call of a tool is one row, with identifiers alone — the token, the tool's name, the slug
// the call names, the outcome and the wall time. The recorder is one receiving middleware, the outermost of
// the chain, so a call a gate refuses is a row too: a scope's refusal never reaches a tool's handler. A call
// its handler marks as unjournaled — an inspected read — is the one exception: no row is written for it.

// unknownTool is what a row names when the call names no tool of the catalog: the name a client sends is
// its own text, and a row holds identifiers alone.
const unknownTool = "unknown"

// journal is the recorder of the tool calls: around every gate and every handler. A call refused before a
// token is known writes nothing. The token's last use is noted on every authenticated call.
func (s *Server) journal(listed []string, skipped map[string]string, bounds argumentBounds) gomcp.Middleware {
	return func(next gomcp.MethodHandler) gomcp.MethodHandler {
		return func(ctx context.Context, method string, req gomcp.Request) (gomcp.Result, error) {
			call, is := req.(*gomcp.CallToolRequest)
			tok := s.token(ctx)
			if !is || call.Params == nil || tok == nil {
				return next(ctx, method, req)
			}
			started, targets, unjournaled := new(bool), new([]string), new(bool)
			start := time.Now()
			ctx = context.WithValue(context.WithValue(context.WithValue(ctx, startedKey{}, started), targetKey{}, targets),
				unjournaledKey{}, unjournaled)
			res, err := next(ctx, method, req)
			s.svc.TokenUsed(ctx, tok)
			if *unjournaled || inspected(ctx) {
				return res, err // an inspected call: the token's use is noted, and the journal keeps no row
			}
			name := unknownTool
			if slices.Contains(listed, call.Params.Name) || skippedTool(skipped, call.Params.Name) {
				name = call.Params.Name
			}
			s.svc.Journal(ctx, &store.JournalEntry{
				At: start, TokenID: tok.ID, Actor: tok.Name, Kind: store.JournalTool, Name: name,
				Bundle: bundleArg(call.Params.Arguments, call.Params.Name, bounds), Ms: int(time.Since(start).Milliseconds()),
				Target: firstKey(*targets), Targets: *targets, Bytes: answerBytes(res),
				Status: journalOutcome(call, res, err, skipped, bounds, *started),
			})
			return res, err
		}
	}
}

// answerBytes is the size of the answer a call read, as the byte budget measures an answer: the encoded output —
// the JSON the SDK marshalled from the handler's output — and, for a result in error, the text it carries. A call
// the protocol failed answers 0. A count alone: no byte of it is kept.
func answerBytes(res gomcp.Result) int {
	out, ok := res.(*gomcp.CallToolResult)
	if !ok || out == nil {
		return 0
	}
	switch v := out.StructuredContent.(type) {
	case json.RawMessage:
		return len(v)
	case nil:
	default:
		return jsonBytes(v)
	}
	n := 0
	for _, c := range out.Content {
		if text, is := c.(*gomcp.TextContent); is {
			n += len(text.Text)
		}
	}
	return n
}

// skippedTool says whether the token's scopes leave the tool out: the gate refuses its call by the scope.
func skippedTool(skipped map[string]string, tool string) bool {
	_, is := skipped[tool]
	return is
}

// startedKey is where the recorder keeps the flag a tool's handler raises when the SDK takes a call to it.
type startedKey struct{}

// markStarted wraps a tool's handler: it raises the recorder's flag before the handler runs. The SDK
// validates the arguments against the schema before that, and answers a refusal as a result in error — the
// shape an error of the tool's own has; the flag tells them apart.
func markStarted[In, Out any](h gomcp.ToolHandlerFor[In, Out]) gomcp.ToolHandlerFor[In, Out] {
	return func(ctx context.Context, req *gomcp.CallToolRequest, in In) (*gomcp.CallToolResult, Out, error) {
		if flag, is := ctx.Value(startedKey{}).(*bool); is {
			*flag = true
		}
		return h(ctx, req, in)
	}
}

// journalOutcome is how a call ended, from what the protocol, the gates and the handler answered: refused —
// the protocol failed it, an argument is over its bound, the token's scopes leave the tool out, or the SDK
// refused the arguments against the schema before the handler ran (started is false); is_error — the handler
// ran and the tool answered an error of its own; answered — the rest. The two gates are read by the tables
// they are made of: an unlisted tool is refused before its handler, and a gate that refused leaves an error
// the next one cannot tell from a tool's own.
func journalOutcome(call *gomcp.CallToolRequest, res gomcp.Result, err error, skipped map[string]string, bounds argumentBounds, started bool) string {
	switch {
	case err != nil:
		return store.JournalRefused
	case bounds.over(call.Params.Name, call.Params.Arguments) != nil:
		return store.JournalRefused
	case skippedTool(skipped, call.Params.Name):
		return store.JournalRefused
	}
	if out, ok := res.(*gomcp.CallToolResult); ok && out.IsError {
		if !started {
			return store.JournalRefused // a result in error, and no handler ran: the schema's refusal
		}
		return store.JournalIsError
	}
	return store.JournalAnswered
}

// bundleArg is the slug a call's arguments name: the `bundle` property alone, when the tool's schema
// defines it and the value is a slug by the one grammar — never another property, a value that is not a
// slug (any text a client sent), or a call of a tool outside the catalog. The arguments are read as they
// came: no argument of any other name is decoded.
func bundleArg(args json.RawMessage, tool string, bounds argumentBounds) string {
	if !bounds.bundle[tool] {
		return ""
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(args, &object) != nil { //nolint:errchkjson // not an object: the SDK refuses the call
		return ""
	}
	var slug string
	if json.Unmarshal(object["bundle"], &slug) != nil { //nolint:errchkjson // not a string: the SDK refuses the call
		return ""
	}
	if !service.ValidSlug(slug) {
		return ""
	}
	return slug
}

// unjournaledKey is where the recorder keeps the mark a handler leaves on a call the journal is
// not told of: raised through markUnjournaled, read by the recorder after the call.
type unjournaledKey struct{}

// markUnjournaled tells the recorder that the call leaves no row: an inspected read, a look and not
// a use. The token's use is noted as on every call, and a call the gates refused before its handler
// is a row as before. Without a recorder nothing is marked.
func markUnjournaled(ctx context.Context) {
	if mark, is := ctx.Value(unjournaledKey{}).(*bool); is {
		*mark = true
	}
}

// targetKey is where the recorder keeps the keys of the concepts a call's read found: the handler of a read
// appends one through readFound — from the view the service answered, under the one rule of a key
// (service.JournalTarget) — and the recorder reads them after the call. A read of several documents appends
// each, in the order the handler answered the documents. No argument a client sent is read for them, and a
// call that read no concept keeps none.
type targetKey struct{}

// readFound notes the concept a read found: its key, for the call's row, after the keys of the documents the
// call answered before it — and once, however many times a read names the document. A read that found no
// concept keeps the keys as they were.
func readFound(ctx context.Context, v *service.ConceptView) {
	keys, is := ctx.Value(targetKey{}).(*[]string)
	if !is {
		return
	}
	key := service.JournalTarget(v)
	if key == "" || slices.Contains(*keys, key) {
		return
	}
	*keys = append(*keys, key)
}

// readMark is where the keys of a call stand: how many its reads have noted. A list reads its documents one
// after another, and takes the mark before each; readSince takes back what a document added when the answer
// keeps no document of it.
func readMark(ctx context.Context) int {
	if keys, is := ctx.Value(targetKey{}).(*[]string); is {
		return len(*keys)
	}
	return 0
}

// readSince takes back the keys noted after mark: a document the byte budget dropped, and one that stands
// with an error and no document, is not among the documents the answer holds, and the row names the documents
// the answer holds alone.
func readSince(ctx context.Context, mark int) {
	if keys, is := ctx.Value(targetKey{}).(*[]string); is && mark < len(*keys) {
		*keys = (*keys)[:mark]
	}
}

// firstKey is the row's target: the first of the keys a call's reads noted — the key alone of a read of one
// document, and of a read of several the first document's — and empty when there are none.
func firstKey(keys []string) string {
	if len(keys) == 0 {
		return ""
	}
	return keys[0]
}
