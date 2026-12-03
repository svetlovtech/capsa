package mcp

import (
	"context"
	"encoding/json"
	"errors"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Annotations. A host may auto-approve a read; it asks before a write.
// capsa's world is closed: nothing here talks to the open web.
var readOnly = gomcp.ToolAnnotations{
	ReadOnlyHint: true, IdempotentHint: true,
	DestructiveHint: new(false), OpenWorldHint: new(false),
}

var whoamiTool = &gomcp.Tool{
	Name: "memory_whoami",
	Description: "Show this token: its name, its scopes, and the bundles it may touch (all of them, or a list of slugs). " +
		"Does not read or write any concept. Call it first when unsure what the token may do. Example: memory_whoami({})",
	Annotations: &readOnly,
	InputSchema: json.RawMessage(whoamiSchema),
}

type whoamiInput struct{}

type whoamiOutput struct {
	Name       string   `json:"name"`
	Scopes     []string `json:"scopes"`
	Bundles    []string `json:"bundles"`
	AllBundles bool     `json:"all_bundles"`
}

func (s *Server) whoami(ctx context.Context, _ *gomcp.CallToolRequest, _ whoamiInput) (*gomcp.CallToolResult, whoamiOutput, error) {
	var out whoamiOutput
	tok := s.token(ctx)
	if tok == nil {
		return nil, out, errNoToken
	}
	out.Name, out.Scopes, out.AllBundles = tok.Name, tok.Scopes, tok.BundleIDs == nil
	out.Bundles = []string{}
	// A restricted token is shown slugs, which are what the tools take; the
	// stored restriction is a list of ids.
	bundles, err := s.svc.ListBundles(ctx)
	if err != nil {
		return fail("whoami", err), out, nil
	}
	for _, b := range bundles {
		if tok.AllowsBundle(b.ID) {
			out.Bundles = append(out.Bundles, b.Slug)
		}
	}
	return nil, out, nil
}

// errNoToken is the answer when no token reached the handler: the gate let a
// request through without one, which is a wiring mistake, never a user error.
var errNoToken = errors.New("no token in context")

// fail is the isError answer for a service error: its text names the tool and
// the cause, and nothing else — no transport failure, no partial result.
func fail(tool string, err error) *gomcp.CallToolResult {
	res := &gomcp.CallToolResult{}
	res.SetError(err)
	res.Content = []gomcp.Content{&gomcp.TextContent{Text: "Error: " + tool + ": " + err.Error()}}
	return res
}
