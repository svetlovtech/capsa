package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"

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
		return nil, fail("", errNoScope(tok, scope))
	}
	return tok, nil
}

// errNoScope is the refusal of a token without the scope a call needs, on every path of the door:
// it names the next step — memory_whoami shows the token's rights, and the scope is the operator's.
func errNoScope(tok *store.Token, scope string) error {
	return fmt.Errorf("this token (%s) has no %q scope; memory_whoami shows its rights, the operator grants the scope", tok.Name, scope)
}

// fail is the isError answer for a service error: its text names the tool and the cause, and nothing
// else — no transport failure, no partial result. A bundle that is unknown, or one the token may not
// touch (the two answer alike, on a read and on a write), ends with where a slug comes from: the
// one reading that lists them.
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

// The near paths a not-found answer names: how many at most, and the bytes their list may take.
const (
	nearestShown = 3
	nearestBytes = 512
)

// notFound words a not-found error the way a wrong call needs: the bundle and the path asked — the path as it was
// looked up, without .md — and where a path comes from, in hint. A path of the bundle near the one asked stands
// between the two, at most three with their similarity: the way in for a path mistyped. A slug and paths only:
// never content. Any other error is nil, and orFail answers it as it is. An empty path is none of this.
func (s *Server) notFound(ctx context.Context, tool, slug, rawPath, hint string, err error) *gomcp.CallToolResult {
	if !errors.Is(err, service.ErrNotFound) || rawPath == "" {
		return nil
	}
	path := service.NormalizePath(rawPath)
	return fail(tool, errors.New(notFoundText(slug, path, s.nearest(ctx, slug, path), hint)))
}

// notFoundFailure is notFound when the error is a not-found of a path, and the error's own answer for the rest.
func (s *Server) notFoundFailure(ctx context.Context, tool, slug, rawPath, hint string, err error) *gomcp.CallToolResult {
	if res := s.notFound(ctx, tool, slug, rawPath, hint, err); res != nil {
		return res
	}
	return fail(tool, err)
}

// nearest asks the service for the paths of the bundle near the path. Nothing is answered when the token may not
// read the bundle — the bundle is as unknown to it as an unknown one, and no path of another bundle is named —
// and when the read fails: a not-found answer is never made an error by it.
func (s *Server) nearest(ctx context.Context, slug, path string) []store.NearPath {
	tok := s.token(ctx)
	if tok == nil {
		return nil
	}
	near, err := s.svc.NearestPaths(ctx, tok, slug, path, nearestShown)
	if err != nil {
		return nil
	}
	return near
}

// notFoundText is the not-found answer: "not found: <bundle>/<path>", then the near paths when the bundle holds
// one near enough, then the hint. With none near the hint follows a semicolon alone, as the answer stood before
// the nearest were read.
func notFoundText(slug, path string, near []store.NearPath, hint string) string {
	text := fmt.Sprintf("not found: %s/%s", slug, path)
	if list := nearestList(near); list != "" {
		return fmt.Sprintf("%s; nearest: %s — %s", text, list, hint)
	}
	return text + "; " + hint
}

// nearestList is the near paths as the answer names them: ", " between them, each with its similarity at two
// decimals, at most nearestShown. The list is never longer than nearestBytes: the first path that does not fit
// is left out with the rest — a path is never cut inside.
func nearestList(near []store.NearPath) string {
	var b strings.Builder
	for i, p := range near {
		if i == nearestShown {
			break
		}
		item := fmt.Sprintf("%s (%.2f)", p.Path, p.Score)
		if b.Len() > 0 {
			item = ", " + item
		}
		if b.Len()+len(item) > nearestBytes {
			break
		}
		b.WriteString(item)
	}
	return b.String()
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

// missingVersion is the not-found answer of a write that expected a version of a path the bundle does not hold: the
// paths near it, and the way to create the path. Nil for every other refusal — conflict words those — and when no
// path stands near: the conflict's words are the answer then, as they were.
func (s *Server) missingVersion(ctx context.Context, in *putInput, err error) *gomcp.CallToolResult {
	stored, _, ok := service.StoredVersion(err)
	if !ok || stored != 0 {
		return nil
	}
	path := service.NormalizePath(in.Path)
	list := nearestList(s.nearest(ctx, in.Bundle, path))
	if list == "" {
		return nil
	}
	return fail("memory_store", fmt.Errorf("not found: %s/%s; nearest: %s — put without expected_version, or 0, to create it", in.Bundle, path, list))
}
