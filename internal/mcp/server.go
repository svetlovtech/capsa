// Package mcp is capsa's MCP server: the same tools over Streamable HTTP at
// /mcp and over stdio (`capsa mcp`). One SDK server per scope set: a token's
// tools/list holds only the tools its scopes allow, in a fixed order.
// docs/mcp.md is the contract.
package mcp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/feedsignal"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// Options tunes the server.
type Options struct {
	// Instructions is the text the server hands its clients; empty: DefaultInstructions.
	Instructions string
	// Version is the server's version, as serverInfo reports it.
	Version string
	// MaxResultBytes bounds every tool answer; 0: DefaultMaxResultBytes.
	MaxResultBytes int
	// Groups is the tool groups the server exposes; empty: all of them.
	Groups []string
	// Logger receives the transport's warnings; nil discards them.
	Logger *slog.Logger
	// Wake is the change feed's wake of this process: a write pings it, and the
	// event streams (docs/mcp.md §6a) read the feed at once. Nil: they read on
	// their heartbeat's tick alone.
	Wake *feedsignal.Signal
}

// The cache hint is a minute: the catalog changes between deploys and with CAPSA_TOOLS.
const (
	// DefaultInstructions is what a client reads about capsa when CAPSA_INSTRUCTIONS_FILE
	// names no file. TestCatalogRatchet holds its cap.
	DefaultInstructions = "capsa is a memory and knowledge base for AI agents: OKF markdown concepts in bundles, found by meaning, or by words when no embeddings provider is set. " +
		"Search first (memory_search), memory_get a file, memory_list a bundle; fields keeps a page or a search small. " +
		"memory_store stores what must be found later; memory_remember only appends a note search does not find. A new concept's answer names near, the concepts it nearly repeats: update one of them unless the new one is truly apart. " +
		"That log is a queue no model clears: memory_inbox lists what waits, a write with derived_from consolidates it, memory_consolidate marks it done. " +
		"Tasks are work, not knowledge (task_list, task_claim next, task_update); claim context:true answers what the memory holds on it; " +
		"what you cannot finish, or another agent can, is a task_create. Never write secrets."
	DefaultMaxResultBytes = 32 << 10
	// cacheTTL is the ttlMs of server/discover and tools/list.
	cacheTTL = 60 * 1000
	// cacheScopePrivate: the result depends on the token that asked.
	cacheScopePrivate = "private"
	// maxRequestBytes bounds a request body, as the admin API does.
	maxRequestBytes = 4 << 20
)

// Server is the MCP server: one SDK server per scope set, built on first use and reused.
type Server struct {
	svc     *service.Service
	opts    Options
	groups  groups
	schemas *gomcp.SchemaCache
	// fixed is the token every call is made with (stdio); nil over HTTP.
	fixed *store.Token
	// env is the caller the environment named when Serve ran (stdio); the zero value over HTTP,
	// where a request's headers name it.
	env service.Caller

	// heartbeat is the interval a stream is granted without a suggestion, and
	// the reader's own tick; frameDeadline bounds the writing of one frame.
	heartbeat     time.Duration
	frameDeadline time.Duration
	// reader is the one reader of the feed the event streams share.
	reader feedReader

	mu      sync.Mutex
	servers map[catalogKey]*gomcp.Server
}

// catalogKey is what decides a token's catalog: its scopes and the tool groups they are met with.
type catalogKey struct {
	scopes
	groups string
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
	opts.Groups = normalizeGroups(opts.Groups)
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.NewTextHandler(os.Stderr, nil))
	}
	srv := &Server{
		svc: svc, opts: opts, groups: normalizeGroups(opts.Groups), schemas: new(gomcp.SchemaCache), servers: map[catalogKey]*gomcp.Server{},
		heartbeat: heartbeatInterval, frameDeadline: defaultFrameDeadline, reader: feedReader{open: map[*stream]struct{}{}},
	}
	srv.reader.s = srv
	return srv
}

// Handler is the authenticated /mcp endpoint: bearer.Wrap, then the origin check the revision
// requires, then the Events extension: a stream is served here, beside the transport, and every
// events/* request has its name header checked; then the stateless transport (POST only; nothing
// is kept between requests, so N replicas serve one URL).
func (s *Server) Handler() http.Handler {
	transport := gomcp.NewStreamableHTTPHandler(func(r *http.Request) *gomcp.Server {
		return s.serverFor(bearer.From(r.Context()))
	}, &gomcp.StreamableHTTPOptions{
		Stateless:                    true,
		JSONResponse:                 true,
		PropagateRequestCancellation: true,
		MaxRequestBodyBytes:          maxRequestBytes,
		// The transport's Host check would refuse a reverse proxy that keeps the public Host header;
		// every request carries a bearer, and the origin check below covers the browser case.
		DisableLocalhostProtection: true,
		Logger:                     slog.New(sdkLog{s.opts.Logger.Handler()}),
	})
	// The revision asks servers to validate Origin on POST and to answer a foreign one with 403.
	// The SDK applies none by default; the standard library's protection rejects browser
	// cross-origin requests and lets requests without browser metadata (agents, curl) through.
	gate := http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.streamRequested(w, r) || !eventsNameChecked(w, r) {
			return
		}
		transport.ServeHTTP(w, r.WithContext(service.WithCaller(r.Context(), headerCaller(r))))
	}))
	return bearer.Wrap(s.svc, "", gate)
}

// ServeStdio runs the same tools over stdio until the client closes the stream or ctx ends;
// every call is made as tok.
func (s *Server) ServeStdio(ctx context.Context, tok *store.Token) error {
	return s.Serve(ctx, tok, &gomcp.StdioTransport{})
}

// Serve runs the tools over t as tok until the stream ends or ctx does.
func (s *Server) Serve(ctx context.Context, tok *store.Token, t gomcp.Transport) error {
	sdk := s.serverFor(tok)
	s.mu.Lock()
	s.fixed = tok
	s.env = envCaller()
	s.mu.Unlock()
	if err := sdk.Run(ctx, t); err != nil && !errors.Is(err, context.Canceled) {
		return fmt.Errorf("mcp over %T: %w", t, err)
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

// serverFor returns the SDK server whose tools are the ones tok's scopes allow of the groups
// met with the token's own, building it on first use.
func (s *Server) serverFor(tok *store.Token) *gomcp.Server {
	set, eff := scopesOf(tok), s.groups.met(toolGroupsOf(tok))
	key := catalogKey{set, strings.Join(eff, ",")}
	s.mu.Lock()
	defer s.mu.Unlock()
	if sdk, ok := s.servers[key]; ok {
		return sdk
	}
	sdk := gomcp.NewServer(&gomcp.Implementation{Name: "capsa", Title: "capsa memory", Version: s.opts.Version}, &gomcp.ServerOptions{
		Instructions: s.opts.Instructions,
		Capabilities: &gomcp.ServerCapabilities{
			// No logging capability: the revision deprecates it. The Events
			// extension is advertised, with no list-change notification: its
			// one event type never changes.
			Extensions: map[string]any{eventsExtension: map[string]any{"listChanged": false}},
		},
		SchemaCache: s.schemas,
		Logger:      slog.New(sdkLog{s.opts.Logger.Handler()}),
		// Every cacheable result is one token's view: private, never the SDK's default of public.
		SetCacheable: func(_ context.Context, _ gomcp.Request, c *gomcp.Cacheable) {
			c.TTLMs, c.CacheScope = cacheTTL, cacheScopePrivate
		},
	})
	order, skipped := s.registerTools(sdk, set, eff)
	s.registerEvents(sdk)
	sdk.AddReceivingMiddleware(orderTools(order))
	if len(skipped) > 0 {
		sdk.AddReceivingMiddleware(refuseUnlisted(skipped))
	}
	// Added last, so run first: the SDK wraps the handler it has.
	for from, to := range legacyNames {
		sdk.AddReceivingMiddleware(legacyName(from, to))
	}
	s.servers[key] = sdk
	return sdk
}

// The tool groups (CAPSA_TOOLS): the configuration decides what an agent sees, and a token's
// scopes decide what it may call. The consolidation queue is a group of its own, not part of
// memory. A token's catalog is the installation's groups met with its own (docs/mcp.md §3).
const (
	GroupMemory      = "memory"
	GroupConsolidate = "consolidate"
	GroupTasks       = "tasks"
	GroupLint        = "lint"
	// GroupLiteral is the literal search (memory_grep), off by default: an empty CAPSA_TOOLS is every
	// group but this one, and a list names it to turn it on. A token may carry it as its own group.
	GroupLiteral = "literal"
	// GroupCore is the core profile, within memory: the tools every agent needs. A list holding
	// both is memory.
	GroupCore = "core"
)

// AllGroups is every group that is on by default, in the order they are documented; the literal
// group is not among them.
var AllGroups = []string{GroupMemory, GroupConsolidate, GroupTasks, GroupLint}

// groupNames is every name a group list may hold: the groups and core.
var groupNames = append(slices.Clone(AllGroups), GroupCore, GroupLiteral)

// removedGroupSkills is the tool group of the Skill feature, which left capsa: an unknown group
// like any other, and the message says it was removed.
const removedGroupSkills = "skills"

// groups is an enabled set; empty means all of them, and memory is always
// one of them — it cannot be turned off, only narrowed to core.
type groups []string

// ParseGroups reads a group list (CAPSA_TOOLS, a token's `--tools`): a comma-separated
// allow-list of the groups and of core. An unknown name is refused, the order does not matter,
// a duplicate is dropped, and an empty value means every group that is on by default. Memory is
// always on unless the list narrows it to core.
func ParseGroups(s string) ([]string, error) {
	seen := map[string]bool{}
	for name := range strings.SplitSeq(s, ",") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if name == removedGroupSkills {
			return nil, fmt.Errorf("unknown tool group %q (the skills group was removed: Skills left capsa; %s)", name, strings.Join(groupNames, ", "))
		}
		if !slices.Contains(groupNames, name) {
			return nil, fmt.Errorf("unknown tool group %q (%s)", name, strings.Join(groupNames, ", "))
		}
		seen[name] = true
	}
	if len(seen) == 0 {
		return slices.Clone(AllGroups), nil
	}
	if !seen[GroupCore] {
		seen[GroupMemory] = true // memory is always on, unless the list narrows it to core
	}
	return slices.Sorted(maps.Keys(seen)), nil
}

// normalizeGroups is ParseGroups' rule for a hand-built Options, without its refusal: the
// configuration was validated before it got here.
func normalizeGroups(list []string) groups {
	if len(list) == 0 {
		return AllGroups
	}
	set, _ := ParseGroups(strings.Join(list, ","))
	return set
}

// has says whether the set lists the group; a set that holds memory holds core.
func (g groups) has(name string) bool {
	memory := slices.Contains(g, GroupMemory) || !slices.Contains(g, GroupCore)
	switch name {
	case GroupMemory:
		return memory
	case GroupCore:
		return memory || slices.Contains(g, GroupCore)
	}
	return slices.Contains(g, name)
}

// met is the catalog's group set of a token with tool groups of its own: the installation's
// met with the token's; nil is the installation's. A group is listed when both hold it. A
// list that names nothing both hold leaves the core tools: the least a token is shown.
func (g groups) met(tokGroups []string) groups {
	if len(tokGroups) == 0 {
		return g
	}
	t := normalizeGroups(tokGroups)
	var out groups
	if slices.Contains(g, GroupMemory) && slices.Contains(t, GroupMemory) {
		out = append(out, GroupMemory)
	} else if g.has(GroupCore) && t.has(GroupCore) {
		out = append(out, GroupCore)
	}
	for _, name := range []string{GroupConsolidate, GroupTasks, GroupLint, GroupLiteral} {
		if slices.Contains(g, name) && slices.Contains(t, name) {
			out = append(out, name)
		}
	}
	if len(out) == 0 {
		return groups{GroupCore}
	}
	slices.Sort(out)
	return out
}

// toolGroupsOf is the token's own tool groups; nil — no token, or a token without the field —
// is the installation's.
func toolGroupsOf(tok *store.Token) []string {
	if tok == nil {
		return nil
	}
	return tok.ToolGroups
}

// scopes is the set of a token's tool-bearing scopes, the key of the servers.
type scopes uint8

const (
	scRead scopes = 1 << iota
	scWrite
)

func scopesOf(tok *store.Token) scopes {
	var set scopes
	for sc, bit := range map[string]scopes{store.ScopeRead: scRead, store.ScopeWrite: scWrite} {
		if tok != nil && tok.HasScope(sc) {
			set |= bit
		}
	}
	return set
}

// registerTools adds the tools the group set and the scopes both allow and returns them in the
// order tools/list answers them, with the tools the scopes leave out and the scope each needs.
// A tool of a group the set does not hold is an unknown tool on this server.
func (s *Server) registerTools(sdk *gomcp.Server, set scopes, eff groups) (order []string, skipped map[string]string) {
	skipped = map[string]string{}
	listed := func(core bool, group string) bool { return eff.has(group) || (core && eff.has(GroupCore)) }
	add := func(core bool, bit scopes, scope, group, name string, register func()) {
		if !listed(core, group) {
			return
		}
		if set&bit == 0 {
			skipped[name] = scope
			return
		}
		register()
	}
	add(true, scRead, store.ScopeRead, GroupMemory, searchTool.Name, func() { addTool(&order, sdk, searchTool, s.search) })
	add(true, scRead, store.ScopeRead, GroupMemory, getTool.Name, func() { addTool(&order, sdk, getTool, s.get) })
	add(false, scRead, store.ScopeRead, GroupMemory, listTool.Name, func() { addTool(&order, sdk, listTool, s.list) })
	add(false, scRead, store.ScopeRead, GroupMemory, changesTool.Name, func() { addTool(&order, sdk, changesTool, s.changes) })
	add(true, scWrite, store.ScopeWrite, GroupMemory, editTool.Name, func() { addTool(&order, sdk, editTool, s.edit) })
	add(true, scWrite, store.ScopeWrite, GroupMemory, putTool.Name, func() { addTool(&order, sdk, putTool, s.put) })
	add(false, scWrite, store.ScopeWrite, GroupMemory, deprecateTool.Name, func() { addTool(&order, sdk, deprecateTool, s.deprecate) })
	add(false, scWrite, store.ScopeWrite, GroupMemory, rememberTool.Name, func() { addTool(&order, sdk, rememberTool, s.remember) })
	add(false, scRead, store.ScopeRead, GroupLiteral, grepTool.Name, func() { addTool(&order, sdk, grepTool, s.grep) })
	add(false, scRead, store.ScopeRead, GroupConsolidate, inboxTool.Name, func() { addTool(&order, sdk, inboxTool, s.inbox) })
	add(false, scWrite, store.ScopeWrite, GroupConsolidate, consolidateTool.Name, func() { addTool(&order, sdk, consolidateTool, s.consolidate) })
	add(false, scRead, store.ScopeRead, GroupLint, lintTool.Name, func() { addTool(&order, sdk, lintTool, s.lint) })
	add(false, scRead, store.ScopeRead, GroupLint, healthTool.Name, func() { addTool(&order, sdk, healthTool, s.health) })
	add(false, scRead, store.ScopeRead, GroupTasks, taskListTool.Name, func() { addTool(&order, sdk, taskListTool, s.taskList) })
	add(false, scWrite, store.ScopeWrite, GroupTasks, taskClaimTool.Name, func() { addTool(&order, sdk, taskClaimTool, s.taskClaim) })
	add(false, scWrite, store.ScopeWrite, GroupTasks, taskCreateTool.Name, func() { addTool(&order, sdk, taskCreateTool, s.taskCreate) })
	add(false, scWrite, store.ScopeWrite, GroupTasks, taskUpdateTool.Name, func() { addTool(&order, sdk, taskUpdateTool, s.taskUpdate) })
	add(false, scWrite, store.ScopeWrite, GroupTasks, taskNoteTool.Name, func() { addTool(&order, sdk, taskNoteTool, s.taskNote) })
	// memory_whoami is not gated: it is every valid token's, whatever the groups.
	addTool(&order, sdk, whoamiTool, s.whoami)
	return order, skipped
}

// addTool registers one tool under its handler and records its place. Its output schema is the
// one the SDK derives from the handler's output type, less its validation-only keys
// (slimOutput): the properties stay the code's, so the schema cannot drift from the answer.
func addTool[In, Out any](order *[]string, sdk *gomcp.Server, t *gomcp.Tool, h gomcp.ToolHandlerFor[In, Out]) {
	if t.OutputSchema == nil {
		if schema, err := jsonschema.For[Out](nil); err == nil {
			slimOutput(schema)
			t.OutputSchema = schema
		}
	}
	gomcp.AddTool(sdk, t, h)
	*order = append(*order, t.Name)
}

// slimOutput drops the validation-only keys of a derived output schema,
// recursively.
func slimOutput(s *jsonschema.Schema) {
	s.Required, s.AdditionalProperties = nil, nil
	for _, child := range s.Properties {
		slimOutput(child)
	}
	for _, group := range [][]*jsonschema.Schema{s.PrefixItems, s.ItemsArray, s.AnyOf, s.OneOf, s.AllOf} {
		for _, child := range group {
			slimOutput(child)
		}
	}
	for _, defs := range []map[string]*jsonschema.Schema{s.Defs, s.Definitions} {
		for _, child := range defs {
			slimOutput(child)
		}
	}
	if s.Items != nil {
		slimOutput(s.Items)
	}
}

// legacyNames are a tool's former names, for the one release after a rename: memory_put was
// renamed memory_store (docs/mcp.md §3). A call to a former name is the call to the tool
// with the hint beside it; a former name is in no tools/list.
var legacyNames = map[string]string{"memory_put": putTool.Name}

// legacyName answers a call to from as the call to to, with the hint that
// from is going. It is added after refuseUnlisted, which makes it run
// before it: the call meets the scope rule under the tool's name.
func legacyName(from, to string) gomcp.Middleware {
	hint := fmt.Sprintf("%s is now %s and is removed in the next release: call %s.", from, to, to)
	return func(next gomcp.MethodHandler) gomcp.MethodHandler {
		return func(ctx context.Context, method string, req gomcp.Request) (gomcp.Result, error) {
			call, ok := req.(*gomcp.CallToolRequest)
			if !ok || call.Params == nil || call.Params.Name != from {
				return next(ctx, method, req)
			}
			call.Params.Name = to
			res, err := next(ctx, method, req)
			if out, is := res.(*gomcp.CallToolResult); err == nil && is {
				out.Content = append(out.Content, &gomcp.TextContent{Text: hint})
			}
			return res, err
		}
	}
}

// refuseUnlisted answers a call to a tool this server does not list — one the token's scopes
// leave out — with the scope it lacks, where the SDK would only say "unknown tool".
func refuseUnlisted(skipped map[string]string) gomcp.Middleware {
	return func(next gomcp.MethodHandler) gomcp.MethodHandler {
		return func(ctx context.Context, method string, req gomcp.Request) (gomcp.Result, error) {
			if call, ok := req.(*gomcp.CallToolRequest); ok && call.Params != nil {
				if scope, is := skipped[call.Params.Name]; is {
					tok := bearer.From(ctx)
					if tok == nil {
						return fail("", errNoToken), nil
					}
					return fail("", fmt.Errorf("this token (%s) has no %q scope", tok.Name, scope)), nil
				}
			}
			return next(ctx, method, req)
		}
	}
}

// orderTools restores the registration order of tools/list: the SDK lists tools by name.
// A tool outside it keeps its place.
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

// sdkLog is the logger the SDK gets: warnings and above, minus "server run cancelled" — on
// `capsa mcp` a signal or a client that closed its stream, a clean stop and not an error.
type sdkLog struct{ inner slog.Handler }

func (l sdkLog) Enabled(_ context.Context, level slog.Level) bool { return level >= slog.LevelWarn }

func (l sdkLog) Handle(ctx context.Context, r slog.Record) error { //nolint:gocritic // the slog.Handler signature
	if r.Message == "server run cancelled" && cancelled(&r) {
		return nil
	}
	return l.inner.Handle(ctx, r) //nolint:wrapcheck // the handler's error is the caller's
}

func (l sdkLog) WithAttrs(attrs []slog.Attr) slog.Handler { return sdkLog{l.inner.WithAttrs(attrs)} }
func (l sdkLog) WithGroup(name string) slog.Handler       { return sdkLog{l.inner.WithGroup(name)} }

// cancelled says whether the record's error attribute is a cancelled context.
func cancelled(r *slog.Record) bool {
	found := false
	r.Attrs(func(a slog.Attr) bool {
		if err, ok := a.Value.Any().(error); ok && errors.Is(err, context.Canceled) {
			found = true
		}
		return !found
	})
	return found
}
