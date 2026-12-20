// Package mcp is capsa's MCP server: the tools over Streamable HTTP at /mcp,
// and the bridge (`capsa mcp`) that carries a client's stdio to it. One SDK
// server per scope set: a token's tools/list holds only the tools its scopes
// allow, in a fixed order. docs/mcp.md is the contract.
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"
	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/feedsignal"
	"github.com/svetlovtech/capsa/internal/fetch"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// Options tunes the server.
type Options struct {
	// Instructions is the house's own text, sent after the agreement with one blank line
	// between (CAPSA_INSTRUCTIONS_FILE); empty: the agreement alone.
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
	// FetchAllow is CAPSA_FETCH_ALLOW as the configuration read it: the addresses and ranges memory_attach may fetch a
	// file from although they are not on the public Internet. Empty: every one is refused.
	FetchAllow bearer.TrustedProxies
	// FileRoots is CAPSA_FILE_ROOTS: the absolute paths memory_attach may read a file from by its path. Empty: by URL
	// alone.
	FileRoots []string
}

// The cache hint is a minute: the catalog changes between deploys and with CAPSA_TOOLS.
const (
	DefaultMaxResultBytes = 32 << 10
	// cacheTTL is the ttlMs of server/discover and tools/list.
	cacheTTL = 60 * 1000
	// cacheScopePrivate: the result depends on the token that asked.
	cacheScopePrivate = "private"
	// maxRequestBytes bounds a request body, as the admin API does.
	maxRequestBytes = 4 << 20
)

// maxInstructionsChars bounds the agreement: it enters every client's context.
const maxInstructionsChars = 2400

// The agreement — the built-in instructions, by its sentences. The rules, their order and
// their obligations are the contract; the words may be set in order to the house's grammar.
const (
	agreementOpening     = "capsa is the memory of this workspace. Work with it by %s rules, whatever the task."
	ruleSearch           = "**Search before you decide.** At the start of any task — a problem, a change, a question — call `memory_search` with what it is about: it answers a listing — titles, ids and where it matched — and `memory_get` reads the one you need before you plan: what was hard to win once is written here; `memory_links` shows what is linked to it. fields naming text brings the passage into the search's answer."
	ruleReadWhole        = "**Read whole what matters.** A document a decision rests on is read whole (`memory_get`) before the decision, never judged by its line in a listing."
	ruleTask             = "**A task is a capsa task.** When the user speaks of a task, it lives in capsa: `task_create` with the context you gathered, `task_claim` to take it, `task_note` as you go, `task_update` to close it or hand it over. Never another tracker, never a file."
	ruleStore            = "**Store while you still have the context.** At the end of a session, before a compaction, at a handoff: what someone must find later goes through `memory_store` — a concept with a path and a type, a draft (`status: draft`) when its place is unsure. Nothing waits for a later pass."
	ruleOneFact          = "**One fact to one document.** A fact lives in one document, the one it belongs to: a search before a write finds it; never a second copy of it."
	ruleSource           = "**Name the source.** A concept carries where its fact comes from: the `sources:` entries of its frontmatter, which a search filters by."
	ruleTheStore         = "**capsa is the store.** Write into it with these tools; never a concept as a file to import later, never a sync."
	ruleNothingSensitive = "**No secrets.** A key, a token, a password never enters capsa: name the variable or the account, not its value."
	agreementClosing     = "`memory_whoami` says which bundles this token reaches. Each tool's description says what it does not do."
)

// ruleCountWords names a count of rules in the opening line.
var ruleCountWords = [...]string{"", "one", "two", "three", "four", "five", "six", "seven", "eight"}

// DefaultInstructions is the agreement as a scope set with the task tools and the store receives
// it: eight rules. A rule that names a tool goes only to a scope set whose catalog has it — the
// task's needs task_create, the store's memory_store, read whole what matters needs memory_get,
// which every set has — and the rest name no tool; the rules are numbered as they stand, and the
// instructions name no tool the token does not have. The house's own text (CAPSA_INSTRUCTIONS_FILE)
// stands after them all. TestCatalogRatchet holds the ceiling.
var DefaultInstructions = agreement(true, true)

// agreement is the built-in instructions of a scope set: its rules in their order, each
// numbered in its place. The task's rule and the store's stand in their places, each only when
// the set's catalog lists the tool it names; the two rules of a fact — one document, the source
// named — follow the store's in every set, for they name no tool a read token lacks.
func agreement(tasks, writing bool) string {
	rules := []string{ruleSearch, ruleReadWhole}
	if tasks {
		rules = append(rules, ruleTask)
	}
	if writing {
		rules = append(rules, ruleStore)
	}
	rules = append(rules, ruleOneFact, ruleSource, ruleTheStore, ruleNothingSensitive)
	var b strings.Builder
	fmt.Fprintf(&b, agreementOpening, ruleCountWords[len(rules)])
	for i, rule := range rules {
		fmt.Fprintf(&b, "\n\n%d. %s", i+1, rule)
	}
	fmt.Fprintf(&b, "\n\n%s", agreementClosing)
	return b.String()
}

// Server is the MCP server: one SDK server per scope set, built on first use and reused.
type Server struct {
	svc     *service.Service
	opts    Options
	groups  groups
	schemas *gomcp.SchemaCache
	// fixed is the token every call is made with when Serve runs the tools over a transport of
	// its own; nil over HTTP, where each request carries its own.
	fixed *store.Token

	// heartbeat is the interval a stream is granted without a suggestion, and
	// the reader's own tick; frameDeadline bounds the writing of one frame.
	heartbeat     time.Duration
	frameDeadline time.Duration
	// reader is the one reader of the feed the event streams share.
	reader feedReader

	// openFile opens a file memory_attach names by its path under the roots: fetch.Open, and a test's seam —
	// the proof that the rights are asked before a path is resolved.
	openFile func(path string, roots []string) (*os.File, string, error)

	mu      sync.Mutex
	servers map[catalogKey]*gomcp.Server
}

// instructionsFor is what a scope set reads about capsa: the agreement, each rule that names a
// tool only where the set lists the tool — and after it, one blank line and the house's own
// text. The file stands after the agreement, never in its place.
func (s *Server) instructionsFor(set scopes, eff groups) string {
	// memory_store is a core tool of the write scope; the task tools need the scope and the group.
	writing := set&scWrite != 0
	text := agreement(writing && eff.has(GroupTasks), writing)
	if s.opts.Instructions != "" {
		text += "\n\n" + s.opts.Instructions
	}
	return text
}

// catalogKey is what decides a token's catalog: its scopes and the tool groups they are met with.
type catalogKey struct {
	scopes
	groups string
}

// New creates the server over the service.
func New(svc *service.Service, opts *Options) *Server {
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
		svc: svc, opts: *opts, groups: normalizeGroups(opts.Groups), schemas: new(gomcp.SchemaCache), servers: map[catalogKey]*gomcp.Server{},
		heartbeat: heartbeatInterval, frameDeadline: defaultFrameDeadline, reader: feedReader{open: map[*stream]struct{}{}},
		openFile: fetch.Open,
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

// Serve runs the tools over t as tok until the stream ends or ctx does: a
// transport of the caller's own, in a process. A client far away is reached
// by /mcp, and `capsa mcp` carries a stdio client there.
func (s *Server) Serve(ctx context.Context, tok *store.Token, t gomcp.Transport) error {
	sdk := s.serverFor(tok)
	s.mu.Lock()
	s.fixed = tok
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
//
// A server is kept by the groups it was built with, so a plugin turned in this process makes the
// next call build another: off, the tools of its group are unknown tools (-32602), as a group
// CAPSA_TOOLS leaves out is; on again, the server kept before answers.
func (s *Server) serverFor(tok *store.Token) *gomcp.Server {
	set, eff := scopesOf(tok), s.effective(tok)
	key := catalogKey{set, strings.Join(eff, ",")}
	s.mu.Lock()
	defer s.mu.Unlock()
	if sdk, ok := s.servers[key]; ok {
		return sdk
	}
	sdk := gomcp.NewServer(&gomcp.Implementation{Name: "capsa", Title: "capsa memory", Version: s.opts.Version}, &gomcp.ServerOptions{
		Instructions: s.instructionsFor(set, eff),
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
	order, skipped, bounds := s.registerTools(sdk, set, eff)
	s.registerEvents(sdk)
	sdk.AddReceivingMiddleware(orderTools(order))
	if len(skipped) > 0 {
		sdk.AddReceivingMiddleware(refuseUnlisted(skipped))
	}
	sdk.AddReceivingMiddleware(refuseOverBound(bounds))
	// The journal's recorder is added last, so it stands outside every gate: the SDK wraps the chain at each
	// add, and a middleware added last is the outermost. A call a gate refuses is a row.
	sdk.AddReceivingMiddleware(s.journal(order, skipped, bounds))
	s.servers[key] = sdk
	return sdk
}

// The tool groups (CAPSA_TOOLS): the configuration decides what an agent sees, and a token's
// scopes decide what it may call. A token's catalog is the installation's groups met with its
// own (docs/mcp.md §3).
const (
	GroupMemory = "memory"
	GroupTasks  = "tasks"
	GroupLint   = "lint"
	// GroupLiteral is the literal search (memory_grep), off by default: an empty CAPSA_TOOLS is every
	// group but this one, and a list names it to turn it on. A token may carry it as its own group.
	GroupLiteral = "literal"
	// GroupCore is the core profile, within memory: the tools every agent needs. A list holding
	// both is memory.
	GroupCore = "core"
)

// AllGroups is every group that is on by default, in the order they are documented; the literal
// group is not among them.
var AllGroups = []string{GroupMemory, GroupTasks, GroupLint}

// groupNames is every name a group list may hold: the groups and core.
var groupNames = append(slices.Clone(AllGroups), GroupCore, GroupLiteral)

// A tool group that left capsa is an unknown group like any other, and the message says it
// was removed — never silently.
const (
	removedGroupSkills      = "skills"
	removedGroupConsolidate = "consolidate"
)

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
		switch name {
		case removedGroupSkills:
			return nil, fmt.Errorf("unknown tool group %q (the skills group was removed: Skills left capsa; %s)", name, strings.Join(groupNames, ", "))
		case removedGroupConsolidate:
			return nil, fmt.Errorf("unknown tool group %q (the consolidate group was removed: memory is stored while the session lives — memory_store, a draft when its place is unsure, or task_create; %s)", name, strings.Join(groupNames, ", "))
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
	for _, name := range []string{GroupTasks, GroupLint, GroupLiteral} {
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
func (s *Server) registerTools(sdk *gomcp.Server, set scopes, eff groups) (order []string, skipped map[string]string, bounds argumentBounds) {
	skipped = map[string]string{}
	bounds = newArgumentBounds()
	listed := func(core bool, group string) bool { return eff.has(group) || (core && eff.has(GroupCore)) }
	add := func(core bool, bit scopes, scope, group, name string, t *gomcp.Tool, register func()) {
		if !listed(core, group) {
			return
		}
		if set&bit == 0 {
			skipped[name] = scope
			bounds.read(t) // its call is a row too: the row names the bundle the tool's schema defines
			return
		}
		register()
	}
	add(true, scRead, store.ScopeRead, GroupMemory, searchTool.Name, searchTool, func() { addTool(&order, bounds, sdk, searchTool, s.search) })
	add(false, scRead, store.ScopeRead, GroupMemory, contextTool.Name, contextTool, func() { addTool(&order, bounds, sdk, contextTool, s.pack) })
	add(true, scRead, store.ScopeRead, GroupMemory, getTool.Name, getTool, func() { addTool(&order, bounds, sdk, getTool, s.get) })
	add(false, scRead, store.ScopeRead, GroupMemory, fileTool.Name, fileTool, func() { addTool(&order, bounds, sdk, fileTool, s.file) })
	add(true, scRead, store.ScopeRead, GroupMemory, linksTool.Name, linksTool, func() { addTool(&order, bounds, sdk, linksTool, s.links) })
	add(false, scRead, store.ScopeRead, GroupMemory, listTool.Name, listTool, func() { addTool(&order, bounds, sdk, listTool, s.list) })
	add(false, scRead, store.ScopeRead, GroupMemory, changesTool.Name, changesTool, func() { addTool(&order, bounds, sdk, changesTool, s.changes) })
	add(true, scWrite, store.ScopeWrite, GroupMemory, editTool.Name, editTool, func() { addTool(&order, bounds, sdk, editTool, s.edit) })
	add(true, scWrite, store.ScopeWrite, GroupMemory, putTool.Name, putTool, func() { addTool(&order, bounds, sdk, putTool, s.put) })
	add(false, scWrite, store.ScopeWrite, GroupMemory, attachTool.Name, attachTool, func() { addTool(&order, bounds, sdk, attachTool, s.attach) })
	add(false, scWrite, store.ScopeWrite, GroupMemory, deprecateTool.Name, deprecateTool, func() { addTool(&order, bounds, sdk, deprecateTool, s.deprecate) })
	add(false, scWrite, store.ScopeWrite, GroupMemory, moveTool.Name, moveTool, func() { addTool(&order, bounds, sdk, moveTool, s.move) })
	add(false, scWrite, store.ScopeWrite, GroupMemory, mergeTool.Name, mergeTool, func() { addTool(&order, bounds, sdk, mergeTool, s.merge) })
	add(false, scWrite, store.ScopeWrite, GroupMemory, restoreTool.Name, restoreTool, func() { addTool(&order, bounds, sdk, restoreTool, s.restore) })
	add(false, scRead, store.ScopeRead, GroupLiteral, grepTool.Name, grepTool, func() { addTool(&order, bounds, sdk, grepTool, s.grep) })
	add(false, scRead, store.ScopeRead, GroupLint, lintTool.Name, lintTool, func() { addTool(&order, bounds, sdk, lintTool, s.lint) })
	add(false, scRead, store.ScopeRead, GroupLint, healthTool.Name, healthTool, func() { addTool(&order, bounds, sdk, healthTool, s.health) })
	add(false, scRead, store.ScopeRead, GroupTasks, taskListTool.Name, taskListTool, func() { addTool(&order, bounds, sdk, taskListTool, s.taskList) })
	add(false, scWrite, store.ScopeWrite, GroupTasks, taskClaimTool.Name, taskClaimTool, func() { addTool(&order, bounds, sdk, taskClaimTool, s.taskClaim) })
	add(false, scWrite, store.ScopeWrite, GroupTasks, taskCreateTool.Name, taskCreateTool, func() { addTool(&order, bounds, sdk, taskCreateTool, s.taskCreate) })
	add(false, scWrite, store.ScopeWrite, GroupTasks, taskUpdateTool.Name, taskUpdateTool, func() { addTool(&order, bounds, sdk, taskUpdateTool, s.taskUpdate) })
	add(false, scWrite, store.ScopeWrite, GroupTasks, taskNoteTool.Name, taskNoteTool, func() { addTool(&order, bounds, sdk, taskNoteTool, s.taskNote) })
	// memory_whoami is not gated: it is every valid token's, whatever the groups.
	addTool(&order, bounds, sdk, whoamiTool, s.whoami)
	return order, skipped, bounds
}

// addTool registers one tool under its handler and records its place. Its output schema is the
// one the SDK derives from the handler's output type, less its validation-only keys
// (slimOutput): the properties stay the code's, so the schema cannot drift from the answer.
func addTool[In, Out any](order *[]string, bounds argumentBounds, sdk *gomcp.Server, t *gomcp.Tool, h gomcp.ToolHandlerFor[In, Out]) {
	bounds.read(t)
	if t.OutputSchema == nil {
		if schema, err := jsonschema.For[Out](outputSchemas); err == nil {
			slimOutput(schema)
			t.OutputSchema = schema
		}
	}
	gomcp.AddTool(sdk, t, countedTool(t, markStarted(h)))
	*order = append(*order, t.Name)
}

// outputSchemas gives the schema of an output type that marshals itself — one that does derives none of its
// own: feedNext, memory_changes' next_cursor, a log's number over one log or a position's text over several.
var outputSchemas = &jsonschema.ForOptions{TypeSchemas: map[reflect.Type]*jsonschema.Schema{
	reflect.TypeFor[feedNext](): {AnyOf: []*jsonschema.Schema{{Type: "integer"}, {Type: "string"}}},
	// A document of memory_get's list carries the keys of the answer itself, as one call answers them: the
	// schema names that and the one key of its own, instead of carrying every key a second time.
	reflect.TypeFor[documentOutput](): {
		Type:        "object",
		Description: "A document with the keys of this answer, as one call with path answers it; one that could not be read: bundle, path, section when one was asked, and error",
		Properties:  map[string]*jsonschema.Schema{"error": {Type: "string", Description: "The refusal's text, as one call with path answers it"}},
	},
}}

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

// argumentBounds is, per tool, the maxLength of each string property of its input schema — and, under
// the property's name and valuesSuffix, of each value of a property that is an object of strings (where).
// bundle names the tools whose schema defines a string `bundle`: their calls alone name a bundle in the
// journal. The maps are made once, before the first tool is read.
type argumentBounds struct {
	of     map[string]map[string]int
	bundle map[string]bool
}

func newArgumentBounds() argumentBounds {
	return argumentBounds{of: map[string]map[string]int{}, bundle: map[string]bool{}}
}

// valuesSuffix closes the name under which the values of an object of strings are bounded.
const valuesSuffix = ".*"

// read notes the maxLength of each string property of a tool's input schema, and the one each value of
// an object of strings carries (additionalProperties): the SDK's refusal would quote such a value whole.
func (b argumentBounds) read(t *gomcp.Tool) {
	raw, err := json.Marshal(t.InputSchema)
	if err != nil {
		return
	}
	var schema struct {
		Properties map[string]struct {
			Type                 string          `json:"type"`
			MaxLength            *int            `json:"maxLength"`
			AdditionalProperties json.RawMessage `json:"additionalProperties"`
		} `json:"properties"`
	}
	if json.Unmarshal(raw, &schema) != nil { //nolint:errchkjson // a schema that does not parse is the SDK's to refuse
		return
	}
	if prop, is := schema.Properties["bundle"]; is && prop.Type == "string" {
		b.bundle[t.Name] = true
	}
	for name, prop := range schema.Properties {
		// additionalProperties may be a boolean (false: no more properties): then no value is bounded.
		var values struct {
			MaxLength *int `json:"maxLength"`
		}
		ofStrings := len(prop.AdditionalProperties) > 0 && json.Unmarshal(prop.AdditionalProperties, &values) == nil && values.MaxLength != nil //nolint:errchkjson // a boolean is not a schema of strings
		if prop.MaxLength == nil && !ofStrings {
			continue
		}
		if b.of[t.Name] == nil {
			b.of[t.Name] = map[string]int{}
		}
		if prop.MaxLength != nil {
			b.of[t.Name][name] = *prop.MaxLength
		}
		if ofStrings {
			b.of[t.Name][name+valuesSuffix] = *values.MaxLength
		}
	}
}

// refuseOverBound answers a call whose string argument is over its schema's
// maxLength before the SDK reads the arguments. The SDK would refuse it too,
// quoting the value whole, which is as long as the request.
func refuseOverBound(bounds argumentBounds) gomcp.Middleware {
	return func(next gomcp.MethodHandler) gomcp.MethodHandler {
		return func(ctx context.Context, method string, req gomcp.Request) (gomcp.Result, error) {
			call, ok := req.(*gomcp.CallToolRequest)
			if ok && call.Params != nil {
				if res := bounds.over(call.Params.Name, call.Params.Arguments); res != nil {
					return res, nil
				}
			}
			return next(ctx, method, req)
		}
	}
}

// over is the answer to the first of a call's string arguments that is over
// its schema's maxLength, and nil when none is. It carries the argument's
// name, its length and the bound, never its text. An argument that is not a
// string, or arguments that are not an object, are the SDK's to refuse.
func (b argumentBounds) over(tool string, args json.RawMessage) *gomcp.CallToolResult {
	props := b.of[tool]
	if len(props) == 0 {
		return nil
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(args, &object) != nil { //nolint:errchkjson // not an object: the SDK refuses it
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(props)) {
		if strings.HasSuffix(name, valuesSuffix) {
			continue
		}
		raw, is := object[name]
		if !is {
			continue
		}
		var value string
		if json.Unmarshal(raw, &value) != nil { //nolint:errchkjson // not a string: the SDK refuses it
			continue
		}
		if n := utf8.RuneCountInString(value); n > props[name] {
			return fail(tool, overBoundError(name, n, props[name]))
		}
	}
	// The values of an object of strings (where), each by its own length: the answer names the argument
	// and never a key — a key is the client's text too.
	for _, name := range slices.Sorted(maps.Keys(props)) {
		prop, is := strings.CutSuffix(name, valuesSuffix)
		if !is {
			continue
		}
		raw, given := object[prop]
		if !given {
			continue
		}
		var values map[string]string
		if json.Unmarshal(raw, &values) != nil { //nolint:errchkjson // not an object of strings: the SDK refuses it
			continue
		}
		for _, key := range slices.Sorted(maps.Keys(values)) {
			if n := utf8.RuneCountInString(values[key]); n > props[name] {
				return fail(tool, fmt.Errorf("%s: a value of %d characters, at most %d", prop, n, props[name]))
			}
		}
	}
	return nil
}

// overBoundError words a refusal of an argument over its schema's maxLength,
// as the schema counts it: in characters.
func overBoundError(name string, n, bound int) error {
	return fmt.Errorf("%s: %d characters, at most %d", name, n, bound)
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

// sdkLog is the logger the SDK gets: warnings and above, minus "server run cancelled" — the end
// of a transport's run, a clean stop and not an error.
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
