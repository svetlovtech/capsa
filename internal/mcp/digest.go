package mcp

import (
	"context"
	"fmt"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// digestInput is memory_digest's arguments: the feed's opening as memory_changes takes it — since, cursor
// and since_time, two of them refused — with the bundle and a page of at most a hundred changes. A path
// narrows nothing here: a digest of one concept is memory_get with its versions.
type digestInput struct {
	Since     *int64  `json:"since"`
	SinceTime *string `json:"since_time"`
	Cursor    string  `json:"cursor"`
	Limit     int     `json:"limit"`
	Bundle    string  `json:"bundle"`
}

// digestOutput is a page of the feed as a digest: each change with the size of its difference and its first
// changed line (service.DigestRow), and memory_changes' continuation — next_cursor and has_more, as that
// tool answers them, so a client resumes a digest with either tool.
type digestOutput struct {
	Changes    []service.DigestRow `json:"changes"`
	NextCursor feedNext            `json:"next_cursor"`
	HasMore    bool                `json:"has_more"`
}

// digestLimitMax is the changes a digest's page holds: each costs the read of two versions.
const digestLimitMax = 100

// digest is memory_digest: the feed's page where every change says how large its difference was and quotes
// its first changed line. The page is opened as memory_changes opens it, under the token's restriction, and
// cut to the byte budget by its rows — a prefix carries its own continuation.
func (s *Server) digest(ctx context.Context, _ *gomcp.CallToolRequest, in digestInput) (*gomcp.CallToolResult, digestOutput, error) {
	var out digestOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	in.Limit = min(max(in.Limit, 0), digestLimitMax)
	res, page := s.openFeedAs(ctx, digestTool.Name, tok, changesInput{
		Since: in.Since, SinceTime: in.SinceTime, Cursor: in.Cursor, Limit: in.Limit, Bundle: in.Bundle,
	})
	if res != nil {
		return res, out, nil
	}
	rows, err := s.svc.Digest(ctx, tok, page)
	if err != nil {
		return fail(digestTool.Name, err), out, nil
	}
	fitted, err := s.digestFitted(page, rows)
	if err != nil {
		return fail(digestTool.Name, err), out, nil
	}
	return nil, *fitted, nil
}

// digestFitted is the digest as the byte budget holds it — feedFitted's rule over the digest's rows: whole
// when it fits, else the longest prefix that does, with the continuation memory_changes answers for that
// prefix; a budget that cannot hold one row is refused.
func (s *Server) digestFitted(page *service.ChangePage, rows []service.DigestRow) (*digestOutput, error) {
	next := feedNext{number: page.Next}
	if page.NextCursor != "" {
		next = feedNext{text: page.NextCursor}
	}
	var buildErr error
	build := func(kept []service.DigestRow) any {
		out, err := feedPrefix(page, changesOutput{NextCursor: next, HasMore: page.HasMore}, page.Changes[:len(kept)])
		if err != nil {
			buildErr = fmt.Errorf("%s: %w", digestTool.Name, err)
			return nil
		}
		if kept == nil {
			kept = []service.DigestRow{}
		}
		return digestOutput{Changes: kept, NextCursor: out.NextCursor, HasMore: out.HasMore}
	}
	kept := fitRows(s, rows, build)
	if buildErr != nil {
		return nil, buildErr
	}
	if len(kept) == 0 && len(rows) > 0 {
		return nil, fmt.Errorf("the byte budget (%d bytes) cannot hold one change's row; raise CAPSA_MCP_MAX_RESULT_BYTES", s.opts.MaxResultBytes)
	}
	built := build(kept).(digestOutput)
	return &built, nil
}
