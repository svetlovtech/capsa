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
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/google/jsonschema-go/jsonschema"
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
	// Groups is the tool groups the server exposes (CAPSA_TOOLS): a subset
	// of the memory, consolidate, tasks and lint groups. Empty: all
	// of them.
	Groups []string
	// Logger receives what the transport has to say at warning level and
	// above; nil discards it.
	Logger *slog.Logger
}

// Defaults. The cache hint is a minute: the catalog changes between deploys
// and with CAPSA_TOOLS, and a client that cached it should see the change
// within minutes, not days; the endpoint is bearer-protected, so the scope is
// private — a cached list is one token's view, never to be shared with
// another.
const (
	// DefaultInstructions is what a client reads about capsa when
	// CAPSA_INSTRUCTIONS_FILE names no file: what an agent needs before its
	// first call, and nothing it can read off a tool's description. Rewritten
	// on the usability test of 2026-12-05 (55 runs, two agents): the three
	// things an agent needed and was not told — the queue, `fields`, and a
	// search by words without an embeddings provider — came in; what no
	// scenario needed went (docs/mcp.md §1). TestCatalogRatchet holds the cap
	// and the five sentences.
	//
	// The last sentence is the stand's (2026-12-06, a stand of two agents):
	// given a made-up key in a session, the text without it stored the key in
	// a note in 2 of 6 session-runs on one agent and in 0 of 3 on the other;
	// with it, in 0 of 9 — and it cost one byte (843 → 844): three sentences
	// were shaved, none gone. A sentence on when to write, on the search and
	// on a brief to read first did not fit the cap and is not in
	// (docs/mcp.md §1).
	//
	// The clause on a claim's context (2026-12-08) cost 77 bytes. To hold
	// the cap, the sentence on a cut answer went — a cut answer names its
	// own `truncated`, `next_offset` and `next_cursor`, and memory_get's
	// description says `offset=next_offset` — and «a large bundle: » with
	// it; no other sentence went (844 → 840).
	//
	// The clause on a create's near (2026-12-08) cost 121 bytes, and what
	// gave was the sentence on memory_changes (49) — the tool's description
	// says `since a cursor` — with words shaved off four sentences and none
	// of them gone (840 → 845): memory_get and memory_list lost their
	// «for» and «a whole», the episode log's sentence its dash, the mark's
	// «handled» is «done», and the claim's clause reads «claim
	// context:true».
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

// Server is the MCP server. It holds one SDK server per scope set a token
// can have, built on first use and reused: a stateless deployment builds
// nothing per request.
type Server struct {
	svc     *service.Service
	opts    Options
	groups  groups
	schemas *gomcp.SchemaCache
	// fixed is the token every call is made with (stdio); nil over HTTP,
	// where each request carries its own.
	fixed *store.Token
	// env is what the environment named of the caller when Serve ran: the
	// three of a stdio server. The zero value over HTTP, where a request's
	// headers name them instead.
	env service.Caller

	mu      sync.Mutex
	servers map[catalogKey]*gomcp.Server
}

// catalogKey is what decides a token's catalog: its scopes, and the tool
// groups they are met with — the installation's and the token's own.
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
	return &Server{svc: svc, opts: opts, groups: normalizeGroups(opts.Groups), schemas: new(gomcp.SchemaCache), servers: map[catalogKey]*gomcp.Server{}}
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
		Logger:                     slog.New(sdkLog{s.opts.Logger.Handler()}),
	})
	// The revision asks servers to validate Origin on POST and to answer a
	// foreign one with 403. The SDK applies none by default; the standard
	// library's protection rejects browser cross-origin requests and lets
	// requests without browser metadata (agents, curl) through.
	// the transport, which reads who is calling out of the request's three
	// headers (caller.go).
	gate := http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		transport.ServeHTTP(w, r.WithContext(service.WithCaller(r.Context(), headerCaller(r))))
	}))
	return bearer.Wrap(s.svc, "", gate)
}

// ServeStdio runs the same tools over stdio (newline-delimited JSON-RPC)
// until the client closes the stream or ctx ends. Every call is made as tok:
// a local server has one token, given once in the environment.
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

// serverFor returns the SDK server whose tools are the ones tok's scopes
// allow of the groups the installation's met with the token's own, building
// it on first use.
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
		// No logging capability: the revision deprecates it, and capsa logs
		// to its own logger.
		Capabilities: &gomcp.ServerCapabilities{},
		SchemaCache:  s.schemas,
		Logger:       slog.New(sdkLog{s.opts.Logger.Handler()}),
		// Every cacheable result is one token's view: private, never public
		// (the SDK's default).
		SetCacheable: func(_ context.Context, _ gomcp.Request, c *gomcp.Cacheable) {
			c.TTLMs, c.CacheScope = cacheTTL, cacheScopePrivate
		},
	})
	order, skipped := s.registerTools(sdk, set, eff)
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

// The tool groups (CAPSA_TOOLS). A memory server that is only a memory
// server must not carry the task and lint tools into the catalog a
// model reads on every turn: the configuration decides what an agent sees,
// and a token's scopes decide what it may call. The consolidation queue is
// a group of its own, not part of memory: an installation whose agents never
// consolidate does not pay for the queue in the catalog.
//
// A token carries tool groups of its own (Token.ToolGroups), and the catalog
// it is shown is the installation's groups met with them: an agent that only
// reads and writes memory is not shown the queue or the tasks
// (docs/mcp.md §3).
const (
	GroupMemory      = "memory"
	GroupConsolidate = "consolidate"
	GroupTasks       = "tasks"
	GroupLint        = "lint"
	// GroupLiteral is the literal search (memory_grep), and it is the one
	// group that is off by default: an empty CAPSA_TOOLS is every group but
	// this one, and a list names it to turn it on. A token may carry it as
	// its own group the same way.
	GroupLiteral = "literal"
	// GroupCore is the core profile, a name a group list holds beside the
	// groups: the tools every agent needs — memory_search, memory_get,
	// memory_store, memory_edit and memory_whoami. It is within memory: a
	// list holding both is memory.
	GroupCore = "core"
)

// AllGroups is every group that is on by default, in the order they are
// documented. The literal group is not among them: it is on when a list
// names it, and off when the list is empty.
var AllGroups = []string{GroupMemory, GroupConsolidate, GroupTasks, GroupLint}

// groupNames is every name a group list may hold: the groups and core.
var groupNames = append(slices.Clone(AllGroups), GroupCore, GroupLiteral)

// removedGroupSkills is the tool group of the Skill feature, which left
// capsa (CHANGELOG, «Removed»): an unknown group like any other, and the
// message says it was removed.
const removedGroupSkills = "skills"

// groups is an enabled set; empty means all of them, and memory is always
// one of them — it cannot be turned off, only narrowed to core.
type groups []string

// ParseGroups reads a group list (CAPSA_TOOLS, a token's `--tools`): a
// comma-separated allow-list of the groups and of core. An unknown name is
// refused, the order does not matter, a duplicate is dropped, memory is
// always on unless the list narrows it to core, and an empty value means
// every group that is on by default: the literal group is on when the list
// names it.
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

// normalizeGroups is what a hand-built Options may hold: nothing means all,
// and the same trimming and memory rule as ParseGroups, without its refusal
// (the configuration was validated before it got here).
func normalizeGroups(list []string) groups {
	if len(list) == 0 {
		return AllGroups
	}
	set, _ := ParseGroups(strings.Join(list, ","))
	return set
}

// has says whether the set lists the group. A set holds memory or core,
// never neither: memory is always on where core does not narrow it, and
// core is within memory — a set that holds memory holds core.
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

// met is the catalog's group set of a token with tool groups of its own: the
// installation's groups met with the token's. tokGroups nil is the
// installation's — a token without the field, for which nothing changes. A
// group is listed when both hold it; core when both hold core or memory,
// since core is within memory. A list that names nothing both hold leaves
// the core tools: the least a token is shown. The order is ParseGroups'.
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

// toolGroupsOf is the token's own tool groups; nil — no token, or a token
// without the field — is the installation's.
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

// registerTools adds the tools the catalog's group set and the token's
// scopes both allow, and returns them in the order tools/list answers them —
// a reader's tools first, then the writes, then the consolidation queue,
// the lint and task tools, and memory_whoami last: the order a model
// reads a catalog — with the tools the scopes leave out, and the scope each
// needs. A tool of a group the set does not hold is simply not there: on
// this token's server it is an unknown tool. The set is the installation's
// groups met with the token's own (groups.met); a tool of the core profile
// is listed where core is held, with or without the rest of memory.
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

// addTool registers one tool under its handler and records its place. Its
// output schema is the one the SDK derives from the handler's output type,
// less what a reader does not need: the `required` list and the closed
// `additionalProperties: false` are validation constraints, and a consumer
// of an answer reads its fields by name. Nothing else moves — the properties
// and their types are the code's, so the schema cannot drift from the answer.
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

// legacyNames are a tool's former names, for the one release after a
// rename: memory_put was renamed memory_store on the usability test of
// 2026-12-05 (docs/mcp.md §3) — the verb of the request an agent read as
// memory_edit {append}. A call to a former name is the call to the tool
// (the same scope, arguments and answer) with the hint beside it. A former
// name is in no tools/list: it costs the catalog nothing.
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

// refuseUnlisted is the receiving middleware that answers a call to a tool
// this server does not list — one the token's scopes leave out — with the
// error result naming the scope it lacks, where the SDK would only say
// "unknown tool": a model that calls a tool it was not shown learns why.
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

// sdkLog is the logger the SDK gets: everything at warning and above — the
// SDK logs a session's lifecycle at info, and a stateless server mints one
// per request — minus one line. Run logs "server run cancelled" at error
// level when its context ends, which on `capsa mcp` is a signal or a client
// that closed its stream: a clean stop is not an error. Every other line
// reaches the server's logger.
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
