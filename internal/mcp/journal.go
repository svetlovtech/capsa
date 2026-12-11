package mcp

import (
	"context"
	"encoding/json"
	"slices"
	"time"
	"unicode/utf8"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/store"
)

// The journal: every call of a tool is one row, with identifiers alone — the token, the tool's name, the slug
// the call names, the outcome and the wall time. The recorder is one receiving middleware, added before the
// gates, so a call a gate refuses is a row too: a scope's refusal never reaches a tool's handler.

// unknownTool is what a row names when the call names no tool of the catalog: the name a client sends is
// its own text, and a row holds identifiers alone.
const unknownTool = "unknown"

// maxBundleArg is the longest `bundle` argument a row keeps, in characters: a slug is short, and an argument
// over its bound is refused by a gate that stands inside the recorder.
const maxBundleArg = 128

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
			start := time.Now()
			res, err := next(ctx, method, req)
			s.svc.TokenUsed(ctx, tok)
			name := unknownTool
			if slices.Contains(listed, call.Params.Name) || skippedTool(skipped, call.Params.Name) {
				name = call.Params.Name
			}
			s.svc.Journal(ctx, store.JournalEntry{
				At: start, TokenID: tok.ID, Actor: tok.Name, Kind: store.JournalTool, Name: name,
				Bundle: bundleArg(call.Params.Arguments), Ms: int(time.Since(start).Milliseconds()),
				Status: journalOutcome(call.Params, res, err, skipped, bounds),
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

// journalOutcome is how a call ended, from what the protocol, the gates and the handler answered: refused —
// the protocol failed it, an argument is over its bound, or the token's scopes leave the tool out; is_error —
// the tool answered an error of its own; answered — the rest. The two gates are read by the tables they are
// made of: an unlisted tool is refused before its handler, and a gate that refused leaves an error the next
// one cannot tell from a tool's own.
func journalOutcome(call *gomcp.CallToolRequest, res gomcp.Result, err error, skipped map[string]string, bounds argumentBounds) string {
	switch {
	case err != nil:
		return store.JournalRefused
	case bounds.over(call.Params.Name, call.Params.Arguments) != nil:
		return store.JournalRefused
	case skippedTool(skipped, call.Params.Name):
		return store.JournalRefused
	}
	if out, ok := res.(*gomcp.CallToolResult); ok && out.IsError {
		return store.JournalIsError
	}
	return store.JournalAnswered
}

// bundleArg is the slug a call's arguments name: the `bundle` property alone, when it is a string within
// maxBundleArg characters — never another property, an object that is not one, or a longer value. The
// arguments are read as they came: no argument of any other name is decoded.
func bundleArg(args json.RawMessage) string {
	var object map[string]json.RawMessage
	if json.Unmarshal(args, &object) != nil { //nolint:errchkjson // not an object: the SDK refuses the call
		return ""
	}
	var slug string
	if json.Unmarshal(object["bundle"], &slug) != nil { //nolint:errchkjson // not a string: the SDK refuses the call
		return ""
	}
	if utf8.RuneCountInString(slug) > maxBundleArg {
		return ""
	}
	return slug
}
