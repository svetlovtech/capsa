package mcp

import (
	"context"
	"log/slog"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// Door is what a plugin's rows are built with: the needs of a handler at the door that mounts it — the
// token and its scope, the refusals in the door's own words, the caller of a claim, the byte budget, the
// cursor of a page and the service. The needs are the door's state, per server: a plugin cannot take them
// at its construction — the root attaches before any server exists — only at the mount, when Tools is
// asked with the door. *Server is the one implementation; the built-ins' handlers call what these wrap and
// do not move. Nothing here is a transport or a store: the service stands between.
type Door interface {
	// RequireScope returns the token when it carries the scope, else the error result the handler answers as is.
	RequireScope(ctx context.Context, scope Scope) (*store.Token, *gomcp.CallToolResult)
	// Fail is the isError answer for a service error; Invalid, for arguments the schema could not refuse.
	Fail(tool string, err error) *gomcp.CallToolResult
	Invalid(tool, format string, args ...any) *gomcp.CallToolResult
	// NotFoundResult words a not-found of a path — nil for any other error, which orFail answers as it is;
	// NotFoundAnswer is that answer, or the error's own.
	NotFoundResult(ctx context.Context, tool, slug, rawPath, hint string, err error) *gomcp.CallToolResult
	NotFoundAnswer(ctx context.Context, tool, slug, rawPath, hint string, err error) *gomcp.CallToolResult
	// CallerOf is the context of a claim carrying who is calling: what the transport knows, and the call's
	// session, harness and machine for what it left empty. Only a parameter's own value is refused.
	CallerOf(ctx context.Context, req *gomcp.CallToolRequest, session, harness, machine string) (context.Context, error)
	// CutText returns the part of text from offset that an answer may hold: at most limit bytes and at most
	// avail encoded bytes, never splitting a character. more says the text continues, next is the offset to
	// ask for, size the whole text's length.
	CutText(text string, offset, limit, avail int) (part string, more bool, next, size int)
	// MaxResultBytes is the byte budget of an answer; Log is the server's logger.
	MaxResultBytes() int
	Log() *slog.Logger
	// PageCursor is the cursor of a page that stopped after a row — the task listing's fields; TaskPage
	// reads one back: the row it names, or false for a cursor of another listing or none at all. The
	// cursor's shape stays the door's.
	PageCursor(bundle, prefix, status, after string) string
	TaskPage(c, bundle, prefix, status string) (after string, ok bool)
	// PageByCursor is the cursor of a task page asked by an addressee (task_list's assignee): bound to it as
	// PageCursor's is to the bundle, the prefix and the status. Over every bundle the token reads Bundle is
	// the one the page stopped in. PageBy reads one back: that bundle and the row it names, or false for a
	// cursor of another listing or none at all.
	PageByCursor(assignee, bundle, prefix, status, after string) string
	PageBy(c, assignee, prefix, status string) (bundle, after string, ok bool)
	// Service is the domain: the one way a handler reaches it.
	Service() *service.Service
}

// The door is its own needs: a plugin's rows are built with the server that mounts them.
var _ Door = (*Server)(nil)

func (s *Server) RequireScope(ctx context.Context, scope Scope) (*store.Token, *gomcp.CallToolResult) {
	return s.require(ctx, scope.name())
}

func (s *Server) Fail(tool string, err error) *gomcp.CallToolResult { return fail(tool, err) }

func (s *Server) Invalid(tool, format string, args ...any) *gomcp.CallToolResult {
	return invalid(tool, format, args...)
}

func (s *Server) NotFoundResult(ctx context.Context, tool, slug, rawPath, hint string, err error) *gomcp.CallToolResult {
	return s.notFound(ctx, tool, slug, rawPath, hint, err)
}

func (s *Server) NotFoundAnswer(ctx context.Context, tool, slug, rawPath, hint string, err error) *gomcp.CallToolResult {
	return s.notFoundFailure(ctx, tool, slug, rawPath, hint, err)
}

func (s *Server) CallerOf(ctx context.Context, req *gomcp.CallToolRequest, session, harness, machine string) (context.Context, error) {
	return s.caller(ctx, req, session, harness, machine)
}

func (s *Server) CutText(text string, offset, limit, avail int) (part string, more bool, next, size int) {
	c := s.cut(text, offset, limit, avail)
	return c.part, c.more, c.next, c.size
}

func (s *Server) MaxResultBytes() int { return s.opts.MaxResultBytes }

func (s *Server) Log() *slog.Logger { return s.opts.Logger }

// listingTasks marks a task page's cursor made by the door: a concept listing's cursor — the same bundle
// and prefix, no status — is told from it by this alone. The built-in task_list's cursor carries none;
// its shape predates the marker.
const listingTasks = "tasks"

func (s *Server) PageCursor(bundle, prefix, status, after string) string {
	return encodeCursor(&cursor{Listing: listingTasks, Bundle: bundle, Prefix: prefix, Status: status, After: after})
}

func (s *Server) TaskPage(c, bundle, prefix, status string) (after string, ok bool) {
	page, err := decodeCursor(c)
	if err != nil || page.Listing != listingTasks || page.Bundle != bundle || page.Prefix != prefix || page.Status != status {
		return "", false
	}
	return page.After, true
}

func (s *Server) PageByCursor(assignee, bundle, prefix, status, after string) string {
	return encodeCursor(&cursor{Listing: listingTasks, Assignee: assignee, Bundle: bundle, Prefix: prefix, Status: status, After: after})
}

func (s *Server) PageBy(c, assignee, prefix, status string) (bundle, after string, ok bool) {
	page, err := decodeCursor(c)
	if err != nil || page.Listing != listingTasks || page.Assignee != assignee || page.Prefix != prefix || page.Status != status {
		return "", "", false
	}
	return page.Bundle, page.After, true
}

func (s *Server) Service() *service.Service { return s.svc }

// ReadOnly and Additive are the two annotations a plugin's tool carries, as a built-in's does (tools.go):
// a host may auto-approve a read; a write that loses nothing.
var (
	ReadOnly = readOnly
	Additive = additive
	// CutMarker ends a text the byte budget shortened, saying how many bytes were left out: the one marker of the
	// door's answers, for a plugin's handler too.
	CutMarker = cutMarker
)
