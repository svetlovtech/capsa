// Package mcp is the capsa MCP server mounted at /mcp: a Streamable HTTP
// endpoint, bearer-token protected, through which agents search, read and
// write the knowledge bases.
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// Server is the memory MCP server.
type Server struct {
	srv *server.MCPServer
	svc *service.Service
}

// New creates the server wired to the service.
func New(svc *service.Service) *Server {
	s := &Server{
		srv: server.NewMCPServer(
			"capsa",
			"0.1.0",
			server.WithToolCapabilities(true),
			// Arguments are checked against the tool's schema before the handler
			// runs: a `limit` of "ten" is an error, not silently the default.
			server.WithInputSchemaValidation(),
			// The tool catalog is static between deploys; the endpoint is
			// bearer-token protected, so the cache scope is private.
			server.WithMethodCacheHints(mcp.MethodToolsList, 5*60*1000, mcp.CacheScopePrivate),
		),
		svc: svc,
	}
	s.registerTools()
	return s
}

// Handler returns the authenticated HTTP handler of the endpoint. The
// transport runs stateless: the server never emits server-to-client
// notifications, so there is nothing a session would be needed for.
func (s *Server) Handler() http.Handler {
	return bearer.Wrap(s.svc, "", server.NewStreamableHTTPServer(s.srv, server.WithStateLess(true)))
}

// tokenFrom is the token the request was authenticated with.
func tokenFrom(ctx context.Context) *store.Token { return bearer.From(ctx) }

// ---------------------------------------------------------------------------
// Tools
// ---------------------------------------------------------------------------

type toolHandler func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error)

func (s *Server) registerTools() {
	for _, t := range []struct {
		schema  string
		handler toolHandler
	}{
		{searchSchema, s.handleSearch},
		{getSchema, s.handleGet},
		{listSchema, s.handleList},
		{rememberSchema, s.handleRemember},
		{putSchema, s.handlePut},
		{deprecateSchema, s.handleDeprecate},
		{whoamiSchema, s.handleWhoami},
	} {
		s.addTool(t.schema, t.handler)
	}
}

func (s *Server) addTool(schemaJSON string, handler toolHandler) {
	var def struct {
		Name        string             `json:"name"`
		Description string             `json:"description"`
		InputSchema json.RawMessage    `json:"inputSchema"`
		Annotations mcp.ToolAnnotation `json:"annotations"`
	}
	if err := json.Unmarshal([]byte(schemaJSON), &def); err != nil {
		panic(fmt.Sprintf("mcp: invalid embedded tool schema: %v", err))
	}
	tool := mcp.NewToolWithRawSchema(def.Name, def.Description, def.InputSchema)
	tool.Annotations = def.Annotations
	s.srv.AddTool(tool, func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		res, err := handler(ctx, &request)
		if err != nil {
			slog.Warn("capsa: tool call failed", "tool", def.Name, "error", err)
		}
		return res, err
	})
}

func textResult(v any) (*mcp.CallToolResult, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return errorResult("encode result: %v", err)
	}
	return mcp.NewToolResultText(string(raw)), nil
}

func errorResult(format string, args ...any) (*mcp.CallToolResult, error) {
	return mcp.NewToolResultText("Error: " + fmt.Sprintf(format, args...)), nil
}

// requireScope returns the token when it carries the scope, else a result the
// caller returns as is.
func requireScope(ctx context.Context, scope string) (*store.Token, *mcp.CallToolResult) {
	tok := tokenFrom(ctx)
	if tok == nil {
		res, _ := errorResult("no token in context")
		return nil, res
	}
	if !tok.HasScope(scope) {
		res, _ := errorResult("this token (%s) has no %q scope", tok.Name, scope)
		return nil, res
	}
	return tok, nil
}

func (s *Server) handleSearch(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	tok, res := requireScope(ctx, store.ScopeRead)
	if res != nil {
		return res, nil
	}
	args := request.GetArguments()
	out, err := s.svc.Search(ctx, tok, &service.Query{
		Text:              getString(args, "query"),
		Bundle:            getString(args, "bundle"),
		Type:              getString(args, "type"),
		Tags:              getStringSlice(args, "tags"),
		IncludeNotCurrent: getBool(args, "include_deprecated"),
		Limit:             getInt(args, "limit"),
	})
	if err != nil {
		return errorResult("search: %v", err)
	}
	return textResult(out)
}

func (s *Server) handleGet(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	tok, res := requireScope(ctx, store.ScopeRead)
	if res != nil {
		return res, nil
	}
	args := request.GetArguments()
	v, err := s.svc.GetConcept(ctx, tok, getString(args, "bundle"), getString(args, "path"))
	if err != nil {
		return errorResult("get: %v", err)
	}
	return textResult(v)
}

func (s *Server) handleList(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	tok, res := requireScope(ctx, store.ScopeRead)
	if res != nil {
		return res, nil
	}
	args := request.GetArguments()
	rows, err := s.svc.ListConcepts(ctx, tok, getString(args, "bundle"), getString(args, "prefix"), getBool(args, "include_deprecated"))
	if err != nil {
		return errorResult("list: %v", err)
	}
	return textResult(map[string]any{"concepts": rows})
}

func (s *Server) handleRemember(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	tok, res := requireScope(ctx, store.ScopeWrite)
	if res != nil {
		return res, nil
	}
	args := request.GetArguments()
	id, err := s.svc.Remember(ctx, tok, getString(args, "bundle"), getString(args, "text"))
	if err != nil {
		return errorResult("remember: %v", err)
	}
	return textResult(map[string]any{"episode_id": id})
}

func (s *Server) handlePut(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	tok, res := requireScope(ctx, store.ScopeWrite)
	if res != nil {
		return res, nil
	}
	args := request.GetArguments()
	v, created, err := s.svc.PutConcept(ctx, tok, getString(args, "bundle"), getString(args, "path"), getString(args, "content"))
	if err != nil {
		return errorResult("put: %v", err)
	}
	return textResult(map[string]any{
		"bundle": v.Bundle, "path": v.Path, "version": v.Version, "created": created,
		"status": v.Status, "trust_tier": v.TrustTier,
	})
}

func (s *Server) handleDeprecate(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	tok, res := requireScope(ctx, store.ScopeWrite)
	if res != nil {
		return res, nil
	}
	args := request.GetArguments()
	v, err := s.svc.DeprecateConcept(ctx, tok, getString(args, "bundle"), getString(args, "path"), getString(args, "superseded_by"))
	if err != nil {
		return errorResult("deprecate: %v", err)
	}
	return textResult(map[string]any{"bundle": v.Bundle, "path": v.Path, "status": v.Status, "superseded_by": v.SupersededBy, "version": v.Version})
}

func (s *Server) handleWhoami(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	tok := tokenFrom(ctx)
	if tok == nil {
		return errorResult("no token in context")
	}
	bundles := tok.BundleIDs
	if bundles == nil {
		bundles = []string{}
	}
	return textResult(map[string]any{"name": tok.Name, "scopes": tok.Scopes, "bundles": bundles, "all_bundles": tok.BundleIDs == nil})
}

// ---------------------------------------------------------------------------
// Arguments
// ---------------------------------------------------------------------------

func getString(args map[string]any, key string) string {
	s, _ := args[key].(string)
	return s
}

func getBool(args map[string]any, key string) bool {
	b, _ := args[key].(bool)
	return b
}

func getInt(args map[string]any, key string) int {
	switch v := args[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	}
	return 0
}

func getStringSlice(args map[string]any, key string) []string {
	items, _ := args[key].([]any)
	out := make([]string, 0, len(items))
	for _, it := range items {
		if s, ok := it.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
