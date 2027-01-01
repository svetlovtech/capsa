package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/searchshape"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The shape of a search's answer is the leaf's (internal/searchshape): the
// console's search page reads the same shaping over the HTTP door. The names
// the door's code and its tests stand on are the leaf's, re-declared here.
//
// The keys the hit, the slim row and the listing row share by name alone.
const (
	fieldPath    = searchshape.FieldPath
	fieldStatus  = searchshape.FieldStatus
	fieldTitle   = searchshape.FieldTitle
	fieldType    = searchshape.FieldType
	fieldVersion = searchshape.FieldVersion

	fieldText = searchshape.FieldText // a hit's passage: the chunk the search matched

	fieldBytes = searchshape.FieldBytes // the content's size: asked for alone, never in a default answer

	fieldSnippet = searchshape.FieldSnippet
	fieldLinks   = searchshape.FieldLinks
	fieldTags    = searchshape.FieldTags
	fieldUpdated = searchshape.FieldUpdated
)

var (
	hitKeys     = searchshape.HitKeys
	listingKeys = searchshape.ListingKeys
	defaultKeys = searchshape.DefaultKeys
	projection  = searchshape.Projection
	project     = searchshape.Project
	named       = searchshape.Named
	titleOf     = searchshape.TitleOf
	hitViews    = searchshape.Hits
	newHitView  = searchshape.NewHit
)

// Project is the leaf's projection, for a plugin's rows: a plugin reaches the leaf through the door
// alone — its contract's test holds what the package imports — as it reaches FitRowsTo and CutMarker.
var Project = searchshape.Project

// changesTool is memory_changes: the feed of what changed, for a client that caches and
// refetches exactly what moved. A base named is read in its own log, wherever it lives — the home's, or the
// database of its own —: the cursor is that log's. A base named that was deleted finds none of its rows: they
// left the home's log with it, and its `bundle.delete` row answers a call that names no bundle.
var changesTool = &gomcp.Tool{
	Name:  "memory_changes",
	Title: "What changed",
	Description: "To refetch what moved, list what changed since a cursor or since_time: concepts, tasks, imports. Identifiers only, never content. " +
		"path: one concept's rows. A feed naming a base reads its log, wherever it lives; a deleted base's `bundle.delete` row answers a call naming no bundle; naming the base finds none.",
	Annotations: &readOnly,
	InputSchema: json.RawMessage(changesSchema),
}

// digestTool is memory_digest: the feed's page where each change says how large its difference was and quotes
// its first changed line — one answer where a client would read every concept the feed named. The content that
// crosses is that line alone, cut; a new concept's title and description are quoted too. Its continuation is
// memory_changes'.
var digestTool = &gomcp.Tool{
	Name:        "memory_digest",
	Title:       "What changed, in size",
	Description: "To learn what changed without reading each concept: memory_changes' page, each change with diff_bytes and its first changed line; a new concept's title and description. Content only as that line, cut.",
	Annotations: &readOnly,
	InputSchema: json.RawMessage(digestSchema),
}

// diffTool is memory_diff: the sections two versions of a concept differ by — added, removed, changed,
// each with its text as it stood — one read where a client would read both versions whole.
var diffTool = &gomcp.Tool{
	Name:        "memory_diff",
	Title:       "What two versions differ by",
	Description: "To see what changed in a concept without reading both versions: memory_diff names the sections that differ — added, removed, changed — with their text. A renamed heading is a removed and an added section.",
	Annotations: &readOnly,
	InputSchema: json.RawMessage(diffSchema),
}

// A host may auto-approve a read; it asks before a write. The two write hints are meaningful only
// when readOnlyHint is false, so the reads carry none: the catalog pays for every byte.
var (
	readOnly = gomcp.ToolAnnotations{
		ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: new(false),
	}
	// additive is a write that loses nothing: every change is a new version.
	additive = gomcp.ToolAnnotations{
		DestructiveHint: new(false), OpenWorldHint: new(false),
	}
	// versionedAdditive is additive and a no-op when repeated unchanged.
	versionedAdditive = gomcp.ToolAnnotations{
		IdempotentHint: true, DestructiveHint: new(false), OpenWorldHint: new(false),
	}
	// edited is a section edit: a write that loses nothing (every change is a version), and not
	// idempotent until the service refuses a repeated append and answers a repeated replace as a no-op.
	edited = gomcp.ToolAnnotations{DestructiveHint: new(false), OpenWorldHint: new(false)}
	// destructive retires something; repeating it changes nothing more.
	destructive = gomcp.ToolAnnotations{
		IdempotentHint: true, DestructiveHint: new(true), OpenWorldHint: new(false),
	}
	// moved renames a document and loses nothing — the old path is in the trash, as a delete leaves it — and it is
	// not idempotent: a move made again finds no old path.
	moved = gomcp.ToolAnnotations{DestructiveHint: new(false), OpenWorldHint: new(false)}
	// merged joins two documents and loses nothing — the dropped one is deprecated, not deleted — and the kept one's
	// frontmatter is its own; it is not idempotent: a run that stopped is taken up by the same call.
	merged = gomcp.ToolAnnotations{DestructiveHint: new(false), OpenWorldHint: new(false)}
	// restored brings something back and loses nothing, as every write that makes a version; it is not
	// idempotent: a path that is live again answers the write's conflict.
	restored = gomcp.ToolAnnotations{DestructiveHint: new(false), OpenWorldHint: new(false)}
)

var (
	searchTool = &gomcp.Tool{
		Name:  "memory_search",
		Title: "Search the memory",
		Description: "Call it first, at the start of any task: find concepts by meaning and words, in any language; mode picks a leg, fallback_reason: words answered alone. " +
			"Answers a listing (title, id, where it matched), passage through fields: text; memory_get reads one; open: n opens top n. low_confidence=true: read before trusting.",
		Annotations: &readOnly,
		InputSchema: json.RawMessage(searchSchema),
	}
	getTool = &gomcp.Tool{
		Name:  "memory_get",
		Title: "Read concepts",
		Description: "Read a concept when a search names its path: file, status, trust tier, version, links; several: {paths: [a.md, b.md]}, {items: [{path: a.md, section: Rollback}]}; " +
			"a folder: {prefix: notes/}, cursor while has_more. section, outline: a heading, a plan. Over the byte budget, content is trimmed: call again with path and offset=next_offset.",
		Annotations: &readOnly,
		InputSchema: json.RawMessage(getSchema),
	}
	// linksTool is memory_links: the graph's door, beside memory_get — what is linked to a concept, by
	// title and id, both ways.
	linksTool = &gomcp.Tool{
		Name:  "memory_links",
		Title: "List links",
		Description: "To walk the graph, list what is linked to a concept, by title and id, both ways: the links that leave it, then those that reach it, each with its kind; direction keeps one way. " +
			"One hop alone, no content — memory_get reads a linked one. Follow next_cursor.",
		Annotations: &readOnly,
		InputSchema: json.RawMessage(linksSchema),
	}
	listTool = &gomcp.Tool{
		Name:  "memory_list",
		Title: "List a folder",
		Description: "To see what a folder holds, list a bundle's concepts under a path prefix: path, type, title, description, status, version; fields keeps the named keys. " +
			"Over 50 rows without limit or fields: the slim five (slim: true). " +
			"Deprecated only with include_deprecated; tasks have task_list. " +
			"To curate: sort=use|opened|shown|last_read. Follow next_cursor.",
		Annotations: &readOnly,
		InputSchema: json.RawMessage(listSchema),
	}
	putTool = &gomcp.Tool{
		Name:  "memory_store",
		Title: "Store concepts",
		Description: "Before a context is lost, store a concept as OKF (frontmatter, markdown) to find later; " +
			"items stores up to 16, all or nothing. " +
			"A new path creates it and answers its nearest concepts: update one unless apart; changed content is a new version. " +
			"A linter error refuses. Section edits: memory_edit.",
		Annotations: &versionedAdditive,
		InputSchema: json.RawMessage(putSchema),
	}
	deprecateTool = &gomcp.Tool{
		Name:  "memory_deprecate",
		Title: "Retire concepts",
		Description: "When a concept is wrong or replaced, retire it: status deprecated, with superseded_by. Nothing is deleted; it leaves search results. " +
			"By a filter (memory_search's own narrowing arguments, no path): a dry run counts and names paths; confirm with a filter alone retires each, at most 200. " +
			"A path takes neither.",
		Annotations: &destructive,
		InputSchema: json.RawMessage(deprecateSchema),
	}
	moveTool = &gomcp.Tool{
		Name:  "memory_move",
		Title: "Rename a document",
		Description: "When a document is renamed, name its old path and the new one: it is written there and every link, " +
			"superseded_by or task dependency naming the old path is rewritten, each its own version. The old path goes to the trash. " +
			"A standing target or a Task is refused.",
		Annotations: &moved,
		InputSchema: json.RawMessage(moveSchema),
	}
	mergeTool = &gomcp.Tool{
		Name:  "memory_merge",
		Title: "Merge documents",
		Description: "Two documents say the same thing: name keep and drop, or items: up to 16 pairs, a refused one apart. " +
			"The kept one takes the dropped one's sections; links to the dropped path are rewritten. " +
			"The dropped one is deprecated, not deleted. A Task is refused; frontmatter is never merged.",
		Annotations: &merged,
		InputSchema: json.RawMessage(mergeSchema),
	}
	restoreTool = &gomcp.Tool{
		Name:  "memory_restore",
		Title: "Restore from the trash",
		Description: "When a concept was deleted by mistake, bring it back from the trash: live again, its version grown by one. A live path answers a conflict. " +
			"It answers no content; memory_get reads it. Another concept never comes back; an old version another way: memory_get with version, then memory_store with expected_version.",
		Annotations: &restored,
		InputSchema: json.RawMessage(restoreSchema),
	}
	whoamiTool = &gomcp.Tool{
		Name:        "memory_whoami",
		Title:       "Who am I",
		Description: "To learn the bundles this token reaches and the rights it holds now: its name, scopes, tool groups, its account's login, the server's version and catalog_hash. Reads no concept.",
		Annotations: &readOnly,
		InputSchema: json.RawMessage(whoamiSchema),
	}

	// editTool is memory_edit: the section-level write, next to memory_store.
	editTool = &gomcp.Tool{
		Name:        "memory_edit",
		Title:       "Edit a section",
		Description: "When one section changes and the rest stays: replace, append, delete or rename it, substitute a text inside it (find, replace_with), or set or clear one frontmatter key. Or items: up to 16 such edits in one call, each its own write, a refused one apart. Never a task (task_update).",
		Annotations: &edited,
		InputSchema: json.RawMessage(editSchema),
	}
)

// The bounds of a search's `where`: the schema names them and the SDK holds a client to them; the handlers ask
// again, so nothing past them reaches a statement. A key's own length the schema does not name: the handler does.
const (
	maxWhereKeys  = 16
	maxWhereValue = 256
)

// whereRefused names a where past its bounds: more keys than maxWhereKeys, a key or a value longer than
// maxWhereValue — in characters, as the schema counts a string. A value over the bound is refused before
// the SDK reads the call (refuseOverBound), whose word a client meets first; this is the tool's own, and
// the only one for a key, whose length the schema does not name. A client's text is echoed nowhere.
func whereRefused(tool string, where map[string]string) *gomcp.CallToolResult {
	if len(where) > maxWhereKeys {
		return invalid(tool, "where: at most %d keys", maxWhereKeys)
	}
	for key, value := range where {
		if utf8.RuneCountInString(key) > maxWhereValue || utf8.RuneCountInString(value) > maxWhereValue {
			return invalid(tool, "where: a key and a value are at most %d characters", maxWhereValue)
		}
	}
	return nil
}

// pathAndSourceRefused names the excluded paths and the source past their bounds — the service's,
// service.MaxFilterPrefixes and service.MaxFilterRunes — in the tool's own words: the schema names them and
// the handlers ask again, so nothing past them reaches a statement. An exclusion is one to service.MaxFilterRunes
// characters and at most service.MaxFilterPrefixes of them; the source is one to service.MaxFilterRunes. A client's
// text is echoed nowhere.
func pathAndSourceRefused(tool string, exclude []string, source *string) *gomcp.CallToolResult {
	if len(exclude) > service.MaxFilterPrefixes {
		return invalid(tool, "exclude_path_prefixes: at most %d", service.MaxFilterPrefixes)
	}
	for _, prefix := range exclude {
		if n := utf8.RuneCountInString(prefix); n == 0 || n > service.MaxFilterRunes {
			return invalid(tool, "exclude_path_prefixes: each is 1 to %d characters", service.MaxFilterRunes)
		}
	}
	if source != nil && (utf8.RuneCountInString(*source) == 0 || utf8.RuneCountInString(*source) > service.MaxFilterRunes) {
		return invalid(tool, "source: 1 to %d characters", service.MaxFilterRunes)
	}
	return nil
}

// sourceOf is the source a search names: absent is "" — every source. A source given is read after its bounds were asked.
func sourceOf(given *string) string {
	if given == nil {
		return ""
	}
	return *given
}

// oneBound reads one time bound of a search, as createdRange reads its four: absent is the zero — that side
// is open — and a string given, empty or not, is read or refused.
func oneBound(tool, name string, given *string) (time.Time, *gomcp.CallToolResult) {
	if given == nil {
		return time.Time{}, nil
	}
	at, err := service.ParseTimeBound(*given)
	if err != nil {
		return time.Time{}, invalid(tool, "%s: %v", name, err)
	}
	return at, nil
}

type whoamiInput struct{}

type whoamiOutput struct {
	Name       string   `json:"name"`
	Scopes     []string `json:"scopes"`
	Bundles    []string `json:"bundles"`
	AllBundles bool     `json:"all_bundles"`
	// ToolGroups is what the catalog this token is shown holds, as read at this request: the
	// installation's groups met with the token's own, which follow the token's account.
	ToolGroups []string `json:"tool_groups"`
	// UserLogin is the login of the account the token is made for; absent on the installation's token.
	UserLogin string `json:"user_login,omitempty"`
	// ExpiresAt is when this token runs out; absent when it lives until it is revoked.
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	// Version is the server's: a client tells an upgrade from it.
	Version string `json:"version"`
	// CatalogHash covers what decides the catalog this token is shown, for telling a changed catalog
	// (CAPSA_TOOLS edited, an upgrade) from the one a client cached, without fetching tools/list again.
	CatalogHash string `json:"catalog_hash"`
}

// notBlank says whether a string says something: not empty, not spaces only.
func notBlank(s string) bool { return strings.TrimSpace(s) != "" }

func (s *Server) whoami(ctx context.Context, _ *gomcp.CallToolRequest, _ whoamiInput) (*gomcp.CallToolResult, whoamiOutput, error) {
	var out whoamiOutput
	tok := s.token(ctx)
	if tok == nil {
		return fail("memory_whoami", errNoToken), out, nil
	}
	answer, err := s.whoamiAnswer(ctx, tok)
	if err != nil {
		return fail("memory_whoami", err), out, nil
	}
	return nil, answer, nil
}

// whoamiAnswer is memory_whoami's answer for a token: memory_start carries the same object.
func (s *Server) whoamiAnswer(ctx context.Context, tok *store.Token) (whoamiOutput, error) {
	out := whoamiOutput{Name: tok.Name, Scopes: tok.Scopes, AllBundles: tok.BundleIDs == nil, ExpiresAt: tok.ExpiresAt}
	out.Bundles, out.Version = []string{}, s.opts.Version
	// The rights as read at this request: the token comes cut to its account's, and the groups are
	// those of the catalog it is shown — no group whose plugin is off among them. The plugins' state is
	// held in memory and never read for a request: no context is the request's to pass.
	out.ToolGroups, out.UserLogin = []string(s.effective(tok)), tok.UserLogin //nolint:contextcheck // held in memory, as the line above says
	out.CatalogHash = s.catalogHash(tok)                                      //nolint:contextcheck // held in memory, as two lines above says
	// A restricted token is shown slugs, which are what the tools take; the
	// stored restriction is a list of ids.
	bundles, err := s.whoamiBundles(ctx, tok)
	out.Bundles = bundles
	return out, err
}

// whoamiBundles is the slugs of the bundles the token reads: a restricted token's foreign ones are left out.
func (s *Server) whoamiBundles(ctx context.Context, tok *store.Token) ([]string, error) {
	bundles, err := s.svc.ListBundles(ctx)
	if err != nil {
		return nil, err //nolint:wrapcheck // as the handler returned it: the service's text is the answer's, fail names the tool
	}
	slugs := []string{}
	for i := range bundles {
		if tok.AllowsBundle(bundles[i].ID) {
			slugs = append(slugs, bundles[i].Slug)
		}
	}
	return slugs, nil
}

// catalogHash is what decides the catalog a token is shown: the server's version, its instructions,
// its tool groups and the token's own. For one token the hash moves between server starts and when
// a plugin is turned.
func (s *Server) catalogHash(tok *store.Token) string {
	met := strings.Join(s.effective(tok), ",")
	sum := sha256.Sum256([]byte(s.opts.Version + "\x00" + s.opts.Instructions + "\x00" + strings.Join(s.groups, ",") + "\x00" + met))
	return hex.EncodeToString(sum[:8])
}

// effective is the catalog's group set of a token: the installation's met with the token's own,
// then less every group whose plugin is off. The plugins' door stands after the meet: a token
// given the tasks group is shown none of it while the tasks plugin is off.
func (s *Server) effective(tok *store.Token) groups {
	eff := s.groups.met(toolGroupsOf(tok))
	if s.svc == nil {
		return eff // a server without a service, as a test reads a catalog: no plugin is off
	}
	out := slices.DeleteFunc(slices.Clone(eff), func(group string) bool { return !s.svc.GroupOn(group) })
	if len(out) == 0 {
		return groups{groupCore}
	}
	return out
}
