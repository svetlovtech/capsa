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
// the chain, so a call a gate refuses is a row too: a scope's refusal never reaches a tool's handler.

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
			started := new(bool)
			start := time.Now()
			res, err := next(context.WithValue(ctx, startedKey{}, started), method, req)
			s.svc.TokenUsed(ctx, tok)
			name := unknownTool
			if slices.Contains(listed, call.Params.Name) || skippedTool(skipped, call.Params.Name) {
				name = call.Params.Name
			}
			s.svc.Journal(ctx, store.JournalEntry{
				At: start, TokenID: tok.ID, Actor: tok.Name, Kind: store.JournalTool, Name: name,
				Bundle: bundleArg(call.Params.Arguments, call.Params.Name, bounds), Ms: int(time.Since(start).Milliseconds()),
				Target: targetArg(call.Params.Arguments, name),
				Status: journalOutcome(call, res, err, skipped, bounds, *started),
			})
			return res, err
		}
	}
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

// targetArg is the key of the concept a call reads: memory_get's alone — the `bundle` and the `path` its
// arguments name, under the one rule of a key (service.JournalTarget) — and nothing for any other tool: a
// search is the query log's, a write the change feed's. The arguments are read as they came, the two
// properties alone; a path that is not one a concept may have leaves the key empty, whatever the client sent,
// and a concept that is not stored keeps it.
func targetArg(args json.RawMessage, tool string) string {
	if tool != getTool.Name {
		return ""
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(args, &object) != nil { //nolint:errchkjson // not an object: the SDK refuses the call
		return ""
	}
	var slug, conceptPath string
	if json.Unmarshal(object["bundle"], &slug) != nil || json.Unmarshal(object["path"], &conceptPath) != nil { //nolint:errchkjson // not a string, or absent: the SDK refuses the call
		return ""
	}
	return service.JournalTarget(slug, conceptPath)
}
