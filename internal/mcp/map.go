package mcp

import (
	"context"
	"encoding/json"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/store"
)

// mapTool is memory_map: a bundle's layout in one page — the root and the folders two levels down, each with
// the concepts under it, their types and the day of the last write — where an agent learned a layout by two
// to five calls of memory_list.
var mapTool = &gomcp.Tool{
	Name:  "memory_map",
	Title: "Map a bundle",
	Description: "To learn a bundle's layout in one call, map its folders two levels down: folder, concepts under it, types, last write. " +
		"Current concepts only, no titles; memory_list reads a folder's rows. Over the byte budget the deepest folders go first.",
	Annotations: &readOnly,
	InputSchema: json.RawMessage(mapSchema),
}

type mapInput struct {
	Bundle string `json:"bundle"`
}

// mapFolder is one folder of the answer: the store's row without its depth — the folders come by depth, and
// a folder's path says its level.
type mapFolder struct {
	Folder    string   `json:"folder"`
	Concepts  int64    `json:"concepts"`
	Types     []string `json:"types"`
	LastWrite string   `json:"last_write"`
}

type mapOutput struct {
	Bundle  string      `json:"bundle"`
	Depth   int         `json:"depth"`
	Folders []mapFolder `json:"folders"`
	// Truncated says folders were left out — by the byte budget, the deepest first, or by the store's bound on
	// a bundle with more folders than one page holds — and RestIn names the tool that lists what is under
	// one of them.
	Truncated bool   `json:"truncated,omitempty"`
	RestIn    string `json:"rest_in,omitempty"`
}

// restInList is the tool memory_map names when its page was cut: memory_list with a folder as the prefix.
const restInList = "memory_list"

func (s *Server) mapBundle(ctx context.Context, _ *gomcp.CallToolRequest, in mapInput) (*gomcp.CallToolResult, mapOutput, error) {
	var out mapOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	m, err := s.svc.BundleMap(ctx, tok, in.Bundle)
	if err != nil {
		return fail("memory_map", err), out, nil
	}
	rows := make([]mapFolder, 0, len(m.Rows))
	for i := range m.Rows {
		r := &m.Rows[i]
		rows = append(rows, mapFolder{Folder: r.Folder, Concepts: r.Concepts, Types: r.Types, LastWrite: r.LastWrite})
	}
	// The rows come by depth, then in path order: the longest prefix that fits keeps every folder of a level
	// while it can, and loses the deepest first. The fields of the truncation are a part of the answer they
	// are measured with: once they stand — the budget took a folder, or the store's bound had taken the map's
	// — the rows are fitted again under them, as memory_health's lines are.
	out = mapOutput{Bundle: in.Bundle, Depth: store.MapDepth}
	under := func(kept []mapFolder) any {
		c := out
		c.Folders = kept
		return &c
	}
	out.Folders = fitRows(s, rows, under)
	if len(out.Folders) < len(rows) || m.Truncated {
		out.Truncated, out.RestIn = true, restInList
		out.Folders = fitRows(s, rows, under)
	}
	return nil, out, nil
}
