package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// listingDiff names a difference's page in a cursor: a page of sections, placed by its count.
const listingDiff = "diff"

// diffInput is memory_diff's arguments: the bundle, the path, the two versions — from 0 the one before
// to, to 0 the latest — and the cursor a page answered with.
type diffInput struct {
	Bundle string `json:"bundle"`
	Path   string `json:"path"`
	From   int    `json:"from"`
	To     int    `json:"to"`
	Cursor string `json:"cursor"`
}

// diffOutput is memory_diff's answer: the two versions, resolved, and the sections that differ in the
// tree's order — at most a page of the byte budget; next_cursor and has_more stand when sections remain.
type diffOutput struct {
	Bundle      string                `json:"bundle"`
	Path        string                `json:"path"`
	FromVersion int                   `json:"from_version"`
	ToVersion   int                   `json:"to_version"`
	Sections    []service.SectionDiff `json:"sections"`
	NextCursor  string                `json:"next_cursor,omitzero"`
	HasMore     bool                  `json:"has_more,omitzero"`
}

// diffTool's handler is diffVersions: the two versions of a concept by their sections — one read where a
// client would read both whole. The versions are resolved once, at the first page: a cursor carries them,
// so a page that goes on answers the same pair though the concept was written in between — a cursor is
// asked with the arguments it was made with, and refused with others.
func (s *Server) diffVersions(ctx context.Context, _ *gomcp.CallToolRequest, in diffInput) (*gomcp.CallToolResult, diffOutput, error) {
	var out diffOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	if res := in.refused(); res != nil {
		return res, out, nil
	}
	from, to, start := in.From, in.To, 0
	if in.Cursor != "" {
		c, err := decodeCursor(in.Cursor)
		switch {
		case err != nil:
			return invalid(diffTool.Name, "%w", err), out, nil
		case c.Listing != listingDiff:
			return invalid(diffTool.Name, "cursor is one this tool answered, with the bundle and path it was made for"), out, nil
		case c.Bundle != in.Bundle || c.Of != diffBinding(in.Path, in.From, in.To):
			return invalid(diffTool.Name, "a cursor is continued with the bundle, path, from and to it was made with"), out, nil
		}
		from, to, start = c.DiffFrom, c.DiffTo, c.Ord
	}
	d, err := s.svc.DiffVersions(ctx, tok, in.Bundle, in.Path, from, to)
	if err != nil {
		return s.diffFailure(ctx, in, err), out, nil
	}
	rows := d.Sections[min(start, len(d.Sections)):]
	out.Bundle, out.Path, out.FromVersion, out.ToVersion = in.Bundle, service.NormalizePath(in.Path), d.FromVersion, d.ToVersion
	if len(rows) == 0 {
		out.Sections = []service.SectionDiff{}
		return nil, out, nil
	}
	build := func(kept []service.SectionDiff) any {
		o := out
		o.Sections, o.NextCursor, o.HasMore = kept, "", false
		if len(kept) < len(rows) {
			o.NextCursor = encodeCursor(&cursor{Listing: listingDiff, Bundle: in.Bundle, After: o.Path, Of: diffBinding(in.Path, in.From, in.To),
				Ord: start + len(kept), DiffFrom: d.FromVersion, DiffTo: d.ToVersion})
			o.HasMore = true
		}
		return o
	}
	kept := fitRows(s, rows, build)
	if len(kept) == 0 {
		return invalid(diffTool.Name, "the byte budget (%d bytes) cannot hold the first section's row; raise CAPSA_MCP_MAX_RESULT_BYTES", s.opts.MaxResultBytes), out, nil
	}
	built := build(kept).(diffOutput)
	return nil, built, nil
}

// refused is the answer to arguments the schema could not refuse: no bundle, no path, a blank one, and
// from standing at or after to when both are named.
func (in diffInput) refused() *gomcp.CallToolResult {
	switch {
	case !notBlank(in.Bundle):
		return invalid(diffTool.Name, "bundle names the bundle: as a search's hit or memory_whoami names it")
	case !notBlank(in.Path):
		return invalid(diffTool.Name, "path names the concept, as a search's hit names it")
	case in.From > 0 && in.To > 0 && in.From >= in.To:
		return invalid(diffTool.Name, "from stands before to: %d is not before %d", in.From, in.To)
	}
	return nil
}

// diffFailure words the service's errors: a version that is not kept — the versions that are, named — a
// concept that is not there for this token, as on every read, and the rest as they are.
func (s *Server) diffFailure(ctx context.Context, in diffInput, err error) *gomcp.CallToolResult {
	var nv *service.NoVersionsError
	switch {
	case errors.As(err, &nv):
		return invalid(diffTool.Name, "%s/%s has no version %d; its versions are: %s", in.Bundle, service.NormalizePath(in.Path), nv.Asked, versionsText(nv.Kept()))
	case errors.Is(err, service.ErrNotFound):
		return s.notFound(ctx, diffTool.Name, in.Bundle, in.Path, "memory_search or memory_list shows the paths of "+in.Bundle, err)
	}
	return fail(diffTool.Name, err)
}

// versionsText lists versions as a refusal names them: "1, 2, 5"; none kept — "none".
func versionsText(kept []int) string {
	if len(kept) == 0 {
		return "none"
	}
	parts := make([]string, len(kept))
	for i, v := range kept {
		parts[i] = strconv.Itoa(v)
	}
	return strings.Join(parts, ", ")
}

// diffBinding digests what a difference's cursor is bound to — the path and the two versions as they were
// asked — so one sent with another call is refused, not reinterpreted.
func diffBinding(rawPath string, from, to int) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%d", service.NormalizePath(rawPath), from, to)))
	return hex.EncodeToString(sum[:8])
}
