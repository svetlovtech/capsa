package mcp

import (
	"context"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/metrics"
)

// countedTool wraps a tool's handler: each call that reaches it is counted by the tool's name, on the process's
// registry (internal/metrics). The name is declared as the tool is registered, so the label takes the catalog's
// names and no other. A server made again in one process declares the same series again.
func countedTool[In, Out any](t *gomcp.Tool, h gomcp.ToolHandlerFor[In, Out]) gomcp.ToolHandlerFor[In, Out] {
	calls := metrics.Default().Counters("capsa_mcp_tool_calls_total", "The calls of the MCP tools, by the name of the tool.",
		metrics.Label{Name: "tool", Values: []string{t.Name}})
	return func(ctx context.Context, req *gomcp.CallToolRequest, in In) (*gomcp.CallToolResult, Out, error) {
		calls.With(t.Name).Inc()
		return h(ctx, req, in)
	}
}
