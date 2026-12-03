// Package mcp is capsa's MCP server: the same tools over Streamable HTTP at
// /mcp (stateless, revision 2026-07-28) and over stdio (`capsa mcp`). The
// tools are thin: each one checks the token's scope, reads its typed
// arguments, calls the service and answers with one object — the data in
// structuredContent and, as the text, the same object as compact JSON, so a
// client that reads only the text (OpenCode's Code Mode) loses nothing.
//
// One SDK server per scope set: a token's tools/list holds only the tools its
// scopes allow, in a fixed order, so a host can cache it and auto-approve the
// reads. docs/mcp.md is the contract.
package mcp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"sync"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// Options tunes the server.
type Options struct {
	// Instructions is the text the server hands its clients (what capsa is,
	// how to pick a tool). Empty: DefaultInstructions.
	Instructions string
	// Version is the server's version, as serverInfo reports it.
	Version string
	// MaxResultBytes bounds every tool answer; 0: DefaultMaxResultBytes.
	MaxResultBytes int
	// Logger receives what the transport has to say at warning level and
	// above; nil discards it.
	Logger *slog.Logger
}

// Defaults. The cache hint is five minutes: the catalog changes between
// deploys and with a token's scopes, and the endpoint is bearer-protected, so
// the scope is private — a cached list is one token's view, never to be
// shared with another.
const (
	// DefaultInstructions is what a client reads about capsa when
	// CAPSA_INSTRUCTIONS_FILE names no file.
	DefaultInstructions = "capsa is an encrypted memory and knowledge base for AI agents: OKF markdown concepts, in bundles, found by meaning.\n" +
		"Pick a tool: memory_search finds concepts by meaning (read the returned chunks, then memory_get for a whole file); " +
		"memory_list shows what a bundle holds; memory_put stores knowledge that must be found later; " +
		"memory_remember only appends a raw note — that log is append-only and memory_search does not search it.\n" +
		"No model is called: a search is a vector scan, and low_confidence is advisory — read the chunks before trusting them. " +
		"Paths are concept ids (a bundle-relative path without .md). Every answer is one JSON object; an isError answer carries the reason as text."
	DefaultMaxResultBytes = 32 << 10
	// cacheTTL is the ttlMs of server/discover and tools/list.
	cacheTTL = 5 * 60 * 1000
	// cacheScopePrivate: the result depends on the token that asked.
	cacheScopePrivate = "private"
	// maxRequestBytes bounds a request body, as the admin API does.
	maxRequestBytes = 4 << 20
)

// Server is the MCP server. It holds one SDK server per scope set a token
// can have, built on first use and reused: a stateless deployment builds
// nothing per request.
type Server struct {
	svc     *service.Service
	opts    Options
	schemas *gomcp.SchemaCache
	// fixed is the token every call is made with (stdio); nil over HTTP,
	// where each request carries its own.
	fixed *store.Token

	mu      sync.Mutex
	servers map[scopes]*gomcp.Server
}

// New creates the server over the service.
func New(svc *service.Service, opts Options) *Server {
	if opts.Instructions == "" {
		opts.Instructions = DefaultInstructions
	}
	if opts.Version == "" {
		opts.Version = "dev"
	}
	if opts.MaxResultBytes <= 0 {
		opts.MaxResultBytes = DefaultMaxResultBytes
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.NewTextHandler(os.Stderr, nil))
	}
	return &Server{svc: svc, opts: opts, schemas: new(gomcp.SchemaCache), servers: map[scopes]*gomcp.Server{}}
}

// Handler is the authenticated /mcp endpoint: bearer.Wrap is the one gate,
// then the origin check the revision requires, then the stateless transport
// (POST only; every request carries the bearer; nothing is kept between
// requests, so N replicas serve one URL without sticky routing).
func (s *Server) Handler() http.Handler {
	transport := gomcp.NewStreamableHTTPHandler(func(r *http.Request) *gomcp.Server {
		return s.serverFor(bearer.From(r.Context()))
	}, &gomcp.StreamableHTTPOptions{
		Stateless:                    true,
		JSONResponse:                 true,
		PropagateRequestCancellation: true,
		MaxRequestBodyBytes:          maxRequestBytes,
		// The transport's Host check refuses a reverse proxy on the same host
		// that keeps the public Host header; capsa has no ambient credentials
		// a rebinding attack could ride (every request carries a bearer), and
		// the origin check below covers the browser case.
		DisableLocalhostProtection: true,
		Logger:                     slog.New(warnOnly{s.opts.Logger.Handler()}),
	})
	// The revision asks servers to validate Origin on POST and to answer a
	// foreign one with 403. The SDK applies none by default; the standard
	// library's protection rejects browser cross-origin requests and lets
	// requests without browser metadata (agents, curl) through.
	return bearer.Wrap(s.svc, "", http.NewCrossOriginProtection().Handler(transport))
}

// ServeStdio runs the same tools over stdio (newline-delimited JSON-RPC)
// until the client closes the stream or ctx ends. Every call is made as tok:
// a local server has one token, given once in the environment.
func (s *Server) ServeStdio(ctx context.Context, tok *store.Token) error {
	sdk := s.serverFor(tok)
	s.mu.Lock()
	s.fixed = tok
	s.mu.Unlock()
	if err := sdk.Run(ctx, &gomcp.StdioTransport{}); err != nil && !errors.Is(err, context.Canceled) {
		return fmt.Errorf("mcp over stdio: %w", err)
	}
	return nil
}

// token is the token a call is made with: the request's, or the fixed one.
func (s *Server) token(ctx context.Context) *store.Token {
	if tok := bearer.From(ctx); tok != nil {
		return tok
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fixed
}

// serverFor returns the SDK server whose tools are the ones tok's scopes
// allow, building it on first use.
func (s *Server) serverFor(tok *store.Token) *gomcp.Server {
	set := scopesOf(tok)
	s.mu.Lock()
	defer s.mu.Unlock()
	if sdk, ok := s.servers[set]; ok {
		return sdk
	}
	sdk := gomcp.NewServer(&gomcp.Implementation{Name: "capsa", Title: "capsa memory", Version: s.opts.Version}, &gomcp.ServerOptions{
		Instructions: s.opts.Instructions,
		// No logging capability: the revision deprecates it, and capsa logs
		// to its own logger.
		Capabilities: &gomcp.ServerCapabilities{},
		SchemaCache:  s.schemas,
		Logger:       slog.New(warnOnly{s.opts.Logger.Handler()}),
		// Every cacheable result is one token's view: private, never public
		// (the SDK's default).
		SetCacheable: func(_ context.Context, _ gomcp.Request, c *gomcp.Cacheable) {
			c.TTLMs, c.CacheScope = cacheTTL, cacheScopePrivate
		},
	})
	order := s.registerTools(sdk, set)
	sdk.AddReceivingMiddleware(orderTools(order))
	s.servers[set] = sdk
	return sdk
}

// scopes is the set of a token's tool-bearing scopes, the key of the servers.
type scopes uint8

const (
	scRead scopes = 1 << iota
	scWrite
	scSkills
)

func scopesOf(tok *store.Token) scopes {
	var set scopes
	for sc, bit := range map[string]scopes{store.ScopeRead: scRead, store.ScopeWrite: scWrite, store.ScopeSkills: scSkills} {
		if tok != nil && tok.HasScope(sc) {
			set |= bit
		}
	}
	return set
}

// registerTools adds the tools the scope set allows and returns them in the
// order tools/list answers them. memory_whoami is every valid token's.
func (s *Server) registerTools(sdk *gomcp.Server, set scopes) []string {
	var order []string
	add := func(bit scopes, tool func(sdk *gomcp.Server, order *[]string)) {
		if set&bit != 0 {
			tool(sdk, &order)
		}
	}
	addTool(&order, sdk, whoamiTool, s.whoami)
	allow := add
	_ = allow
	return order
}

// addTool registers one tool under its handler and records its place.
func addTool[In, Out any](order *[]string, sdk *gomcp.Server, t *gomcp.Tool, h gomcp.ToolHandlerFor[In, Out]) {
	gomcp.AddTool(sdk, t, h)
	*order = append(*order, t.Name)
}

// orderTools is the receiving middleware that restores the house order of
// tools/list: the SDK lists tools by name. order is the registration order of
// one server's tools; a tool outside it keeps its place.
func orderTools(order []string) gomcp.Middleware {
	return func(next gomcp.MethodHandler) gomcp.MethodHandler {
		return func(ctx context.Context, method string, req gomcp.Request) (gomcp.Result, error) {
			res, err := next(ctx, method, req)
			if list, ok := res.(*gomcp.ListToolsResult); err == nil && ok {
				rank := func(t *gomcp.Tool) int {
					if i := slices.Index(order, t.Name); i >= 0 {
						return i
					}
					return len(order)
				}
				slices.SortStableFunc(list.Tools, func(a, b *gomcp.Tool) int { return rank(a) - rank(b) })
			}
			return res, err
		}
	}
}

// warnOnly is a handler that drops everything below a warning: the SDK logs
// a session's lifecycle at info, and a stateless server mints one per request.
type warnOnly struct{ inner slog.Handler }

func (w warnOnly) Enabled(_ context.Context, level slog.Level) bool { return level >= slog.LevelWarn }
func (w warnOnly) Handle(ctx context.Context, r slog.Record) error  { return w.inner.Handle(ctx, r) }
func (w warnOnly) WithAttrs(attrs []slog.Attr) slog.Handler {
	return warnOnly{w.inner.WithAttrs(attrs)}
}
func (w warnOnly) WithGroup(name string) slog.Handler { return warnOnly{w.inner.WithGroup(name)} }
