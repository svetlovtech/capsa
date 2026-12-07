package mcp

import (
	"context"
	"errors"
	"fmt"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// conflict words a version conflict for the tool's answer: the stored and
// the expected version from the service's error, and what to do next. A
// create-only refusal (expected 0) says the concept exists.
func (s *Server) conflict(path string, err error) error {
	stored, expected, ok := service.StoredVersion(err)
	if !ok {
		return err
	}
	switch {
	case expected == 0:
		return fmt.Errorf("%s exists, at version %d; memory_get it, then memory_store it with expected_version %d — or another path", path, stored, stored)
	case stored == 0:
		return fmt.Errorf("%s does not exist; expected version %d — put without expected_version, or 0, to create it", path, expected)
	}
	return fmt.Errorf("%s is at version %d, not %d; memory_get it, then write with expected_version %d", path, stored, expected, stored)
}

// ---------------------------------------------------------------------------
// Errors and the scope check
// ---------------------------------------------------------------------------

// errNoToken is the answer when no token reached the handler: the gate let a
// request through without one, which is a wiring mistake, never a user error.
var errNoToken = errors.New("no token in context")

// require returns the token when it carries the scope, else the error result
// the caller answers as is: a service call is never made without the scope.
func (s *Server) require(ctx context.Context, scope string) (*store.Token, *gomcp.CallToolResult) {
	tok := s.token(ctx)
	if tok == nil {
		return nil, fail("", errNoToken)
	}
	if !tok.HasScope(scope) {
		return nil, fail("", fmt.Errorf("this token (%s) has no %q scope", tok.Name, scope))
	}
	return tok, nil
}

// fail is the isError answer for a service error: its text names the tool and
// the cause, and nothing else — no transport failure, no partial result. A
// bundle that is unknown, or one the token may not read (the two answer
// alike, rule 3), ends with where a slug comes from: the one reading that
// lists them.
func fail(tool string, err error) *gomcp.CallToolResult {
	if errors.Is(err, service.ErrNoBundle) {
		err = fmt.Errorf("%w; memory_whoami lists the bundles this token may read", err)
	}
	res := &gomcp.CallToolResult{}
	res.SetError(err)
	text := "Error: " + err.Error()
	if tool != "" {
		text = "Error: " + tool + ": " + err.Error()
	}
	res.Content = []gomcp.Content{&gomcp.TextContent{Text: text}}
	return res
}

// notFound words a not-found error the way a wrong call needs (MCP1a: it said
// neither what was looked for nor the next step): the bundle and the path
// asked — the path as it was looked up, without .md — and where a path comes
// from, in hint. A slug and a path only: never content. Any other error is
// nil, and orFail answers it as it is.
func notFound(tool, slug, rawPath, hint string, err error) *gomcp.CallToolResult {
	if !errors.Is(err, store.ErrNotFound) {
		return nil
	}
	return fail(tool, fmt.Errorf("not found: %s/%s; %s", slug, service.NormalizePath(rawPath), hint))
}

// orFail is the not-found answer when there is one, else the error's own.
func orFail(res *gomcp.CallToolResult, tool string, err error) *gomcp.CallToolResult {
	if res != nil {
		return res
	}
	return fail(tool, err)
}

// invalid is the isError answer for arguments the schema could not refuse:
// a combination that makes no sense.
func invalid(tool, format string, args ...any) *gomcp.CallToolResult {
	return fail(tool, fmt.Errorf(format, args...))
}
