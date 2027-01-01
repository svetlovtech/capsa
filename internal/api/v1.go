package api

import (
	"context"
	"net/http"
	"reflect"
	"strconv"
	"time"

	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The HTTP API for automations: /api/v1. The admin API's handlers, mounted a second time where their
// shape is fit for a contract — each behind the least scope that fits it — and never behind the
// console's session cookie: a bearer token has no place in a browser. The token's bundle restriction
// holds on every route: a foreign bundle answers 404 on a read and on a write, like an unknown one.
// What the API has is the table below (routes), the document built from it (docs/api/openapi.yaml,
// openapi.go; served at two paths, openapi_serve.go) and the index a token reads first.

// V1Prefix is where the HTTP API for automations is mounted.
const v1Prefix = "/api/v1"

// APIVersion names the API's contract: the index answers it, and the document's info.version carries it.
const aPIVersion = "v1"

// The document's tag of a concept's line: the kind of resource a line of the table is about. A plugin's
// tag is the plugin's own, spelled in its package.
const kindConcepts = "concepts"

// usageDaysDoc is what the document says of days on the usage's route: the service's default, read from it.
func usageDaysDoc() string {
	return "the window in days; absent is " + strconv.Itoa(service.DefaultUsageDays) + ", a word or a number out of range is refused"
}

// kindInstallation is the document's tag of a line about the installation as a whole: its status, its use.
const kindInstallation = "installation"

// kindTokens is the document's tag of a token's line: the listing, the mint, the revoke, the webhook.
const kindTokens = "tokens"

// defaultPageDoc is what the document says of a limit left at 0.
const defaultPageDoc = "0: the default page"

// inspectFactDoc is the inspect parameter on the routes under the reader's facts — a concept's chunks
// and its versions. They count no opening and no show either way, and answer the same: the journal's
// row is all the parameter takes, as on the concept's GET.
const inspectFactDoc = "true: a look, not a use — the call leaves no row in the journal; false or absent: a row is written. The answer is the same either way, and this route counts no opening and no show. Any other value is refused"

// queryDescription is what the document says of q: the service's bound, read
// from it, so the two cannot drift apart.
func queryDescription() string {
	return "what to find; over " + queryBound() + " characters it is searched as its first " + queryBound()
}

// queryBound is the service's bound on a query, as a document writes it: a
// comma every three digits.
func queryBound() string {
	digits := strconv.Itoa(service.MaxQueryRunes)
	for i := len(digits) - 3; i > 0; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	return digits
}

// paramLimit is the query parameter every page has: its size.
const paramLimit = "limit"

// searchQueryDoc is what the document says of the search's query — the one parsing both searches share
// (searchRun), so the console's line and /api/v1's say the same.
func searchQueryDoc() []queryDoc {
	return []queryDoc{{"q", typeString, queryDescription(), false}, {keyBundle, typeString, "one bundle by its slug", false}, {paramLimit, typeInteger, "0: the default", false}, {"mode", typeString, "hybrid (the default: both searches, fused by reciprocal rank), vector or word; empty is the default", false}, {"rerank", typeString, "on asks a configured reranker, off leaves it out; empty is the mode's default", false},
		{paramPathPrefix, typeString, "only the concepts whose path starts with it; empty is any", false}, {paramStale, typeString, "only, exclude, or empty: either", false},
		{paramCreatedAfter, typeString, "a stamp with its offset, or a full date read as midnight UTC: first written at or after it; any other value is refused", false}, {paramCreatedBefore, typeString, "a stamp with its offset, or a full date read as midnight UTC: first written at or before it; any other value is refused", false},
		{paramUpdatedAfter, typeString, "the same two shapes: last changed in the store at or after it; any other value is refused", false}, {paramUpdatedBefore, typeString, "the same two shapes: last changed in the store at or before it; any other value is refused", false},
		{paramExcludePathPrefixes, typeString, "given once a prefix, at most " + strconv.Itoa(service.MaxFilterPrefixes) + " of " + strconv.Itoa(service.MaxFilterRunes) + " characters: never the concepts whose path starts with any of them; with path_prefix both hold; any other value is refused", false},
		{paramSource, typeString, "1 to " + strconv.Itoa(service.MaxFilterRunes) + " characters: only the concepts with a sources entry whose resource starts with it, as path_prefix stands to a path; absent is every source; any other value is refused", false},
		{paramGeneratedAfter, typeString, "the same two shapes: the document's own date, generated.at in its frontmatter, at or after it — a concept without the stamp is left out; any other value is refused", false}, {paramGeneratedBefore, typeString, "the same two shapes: generated.at at or before it; any other value is refused", false},
		{paramInspect, typeBoolean, "true: a look, not a use — the search is not logged and counts no show, and no row is written in the journal; false or absent: as any search. Any other value is refused", false}}
}

// route is one line of the table: a method, a pattern under a prefix, the handler, where the line
// is mounted — under /api/admin behind the admin scope, under /api/v1 behind the least scope that fits
// it, under both, or under /api/admin alone behind the scope it names (the console's) — and the tool group
// the line belongs to. A planned line (none today) is in the table and in the document and mounted nowhere.
type route struct {
	method, pattern string
	scope           string
	h               http.HandlerFunc
	admin, v1       bool
	planned         bool
	doc             *opDoc
	// group is the tool group the line is the HTTP face of, and the door of the tool groups holds a caller's
	// groups to it (holding): memory unless the line says otherwise.
	group string
	// console marks a line of the console alone: under /api/admin behind the scope it names — for a session
	// and for a bearer alike — and on /api/v1 never, where a token of that scope has what it needs.
	console bool
	// anySession marks a line of the admin API alone that a session of every account reaches, a reader's
	// included: its scope for a session's cookie is none, and the handler asks the service who may do
	// what. A bearer is held to the admin scope, as on every route of the admin API.
	anySession bool
	// adminBearer marks a line of the console alone where a bearer is held to the admin scope, not to the line's
	// own: the management of a base and the journal — an owner's session reaches them, a token by admin alone.
	adminBearer bool
	// owners marks a line of an owner of the base it names: inside the gate the door owning asks who the caller is
	// on the base (Handler.owning) — an owner or an administrator passes, a member below owner is 403.
	owners bool
	// notJournaled: the route's own call is no row of the journal — the journal's read.
	notJournaled bool
	// keptRow: the route's call is a row whatever a session's switch says — an export, a read out of the
	// installation, is never a look.
	keptRow bool
	// bundleQuery: the route reads a bundle's slug from its query, and the journal keeps that slug alone.
	bundleQuery bool
	// open marks a line a provider calls — its webhook, the first inbound call capsa takes: no bearer, no
	// session, not loopback-only, on /api/v1 alone. It is the one class of the API a caller without a token
	// reaches; the credential is the signature under a connection's secret, which the handler asks the service to
	// verify (hooks.go). No journal row: a caller of the route is no account.
	open bool
}

// forAnySession is a line of the admin API alone that a session of every account reaches (anySession).
func forAnySession(method, pattern string, h http.HandlerFunc) route {
	return route{method: method, pattern: pattern, h: h, admin: true, anySession: true, group: plugin.GroupMemory}
}

// sessionScope is the scope a session's cookie is held to on the admin API: none on a line every session
// reaches, the route's own where it names one — /api/v1 has it too, or it is the console's —, the admin scope
// on any other route of the admin API alone. An admin's session answers the admin scope on every route
// whatever this says (bearer.scopeOfSession).
func (rt route) sessionScope() string { //nolint:gocritic // hugeParam: a line of the table's literal is a value
	switch {
	case rt.anySession:
		return ""
	case rt.v1 || rt.console:
		return rt.scope
	}
	return store.ScopeAdmin
}

// bearerScope is the scope a bearer is held to on the admin API: the line's own on a line of the console,
// where /api/v1 does not have it for a token of read or write — an admin scope alone stands for neither, as
// there —; the admin scope on every other line, and on a console's line where an administrator's token alone
// goes (adminBearer).
func (rt route) bearerScope() string { //nolint:gocritic // hugeParam: a line of the table's literal is a value
	if rt.console && !rt.adminBearer {
		return rt.scope
	}
	return store.ScopeAdmin
}

// adminOnly is a line of the admin API alone, of the memory group unless of says otherwise.
func adminOnly(method, pattern string, h http.HandlerFunc) route {
	return route{method: method, pattern: pattern, h: h, admin: true, group: plugin.GroupMemory}
}

// consoleOnly is a line of the console alone: under /api/admin behind scope — read or write — and on /api/v1
// never, nor in its document. A session's cookie is the member's level on the base the line names, as on a line
// both APIs have; a bearer is held to the scope itself or to the admin scope, and its bundle restriction holds
// as on every line: a base it was not given answers as an unknown one.
func consoleOnly(method, pattern, scope string, h http.HandlerFunc) route {
	return route{method: method, pattern: pattern, scope: scope, h: h, admin: true, console: true, group: plugin.GroupMemory}
}

// byOwner is a line of an owner of the base it names: a console's line (consoleOnly) a session reaches at the
// scope it names, and the bearer's is the admin scope; inside the gate the door owning asks who the caller is on
// the base.
func (rt route) byOwner() route { //nolint:gocritic // hugeParam: a line of the table's literal is a value
	rt.owners, rt.adminBearer = true, true
	return rt
}

// byAdminBearer is a line of the console alone that a token reaches by the admin scope alone, as before it was
// the installation's: the journal, which a session reads within what it may.
func (rt route) byAdminBearer() route { //nolint:gocritic // hugeParam: a line of the table's literal is a value
	rt.adminBearer = true
	return rt
}

// unjournaled is the line whose own call the journal does not keep.
func (rt route) unjournaled() route { //nolint:gocritic // hugeParam: a line of the table's literal is a value
	rt.notJournaled = true
	return rt
}

// alwaysJournaled is the line whose call the journal keeps whatever a session's switch says: an export is
// a read out of the installation, not a page's look, and its row stays with inspect=true as without it.
func (rt route) alwaysJournaled() route { //nolint:gocritic // hugeParam: a line of the table's literal is a value
	rt.keptRow = true
	return rt
}

// namesBundle is the line that reads `bundle` from its query: its row of the journal names that slug.
func (rt route) namesBundle() route { //nolint:gocritic // hugeParam: a line of the table's literal is a value
	rt.bundleQuery = true
	return rt
}

// both is a line mounted on both APIs: /api/admin behind the admin scope, /api/v1 behind scope, with
// the document's d (never nil).
func both(method, pattern, scope string, h http.HandlerFunc, d *opDoc) route {
	return route{method: method, pattern: pattern, scope: scope, h: h, admin: true, v1: true, doc: d, group: plugin.GroupMemory}
}

// v1Only is a line of /api/v1 alone.
func v1Only(method, pattern, scope string, h http.HandlerFunc, d *opDoc) route {
	return route{method: method, pattern: pattern, scope: scope, h: h, v1: true, doc: d, group: plugin.GroupMemory}
}

// openRoute is a line a provider calls — its webhook: mounted on /api/v1 alone, behind no gate, named by the
// index to every token. The credential is the signature under a connection's secret; the handler asks the
// service, which reads the secret in the one method that knows the provider.
func openRoute(method, pattern string, h http.HandlerFunc, d *opDoc) route {
	return route{method: method, pattern: pattern, h: h, v1: true, open: true, doc: d, group: plugin.GroupMemory}
}

// documented is a line of the admin API alone that the document describes too: its opDoc, as a line of both
// doors carries one — under /api/admin alone, since the line is mounted nowhere else.
func (rt route) documented(d *opDoc) route { //nolint:gocritic // hugeParam: a line of the table's literal is a value
	rt.doc = d
	return rt
}

// ofLint is the line as the lint group's: the door holds a caller to plugin.GroupLint on this line and nowhere
// else — a second list of routes by group is never written. A line is a value of the table's literal: no pointer
// names it there.
func (rt route) ofLint() route { //nolint:gocritic // hugeParam: a line of the table's literal is a value
	rt.group = plugin.GroupLint
	return rt
}

// extensionRoutes is the rows of the plugin that owns the group, at their place in the table — the model
// of the MCP's extensionLines. The plugin's Routes is asked for the door itself, every row is set under the
// plugin's group — the lines are joined under it, and gates mounts them by the plugin's state — and the
// rows are answered as the plugin gave them, in its order: the table's order, the index's and the
// document's do not move. A group no plugin owns, an entry unattached or one giving no Routes answers
// none. The table is built per call, as the index and the document ask it: a plugin attached or detached
// is read at the next call.
func (h *Handler) extensionRoutes(group string) []route {
	for _, entry := range plugin.All {
		if entry.Group != group {
			continue
		}
		ext, ok := entry.Ext.(Routes)
		if !ok {
			return nil
		}
		rows := ext.Routes(h)
		for i := range rows {
			rows[i].group = group
		}
		return rows
	}
	return nil
}

// routes is the one table of routes: /api/admin mounts every line of its own — the installation's behind
// admin, the console's behind read or write —; /api/v1 mounts the lines with v1. The table's order is the
// admin API's. A plugin's rows stand at their place by one spread — extensionRoutes —, built per call as
// the table is: the index, the document and Patterns() read them there.
func (h *Handler) routes() []route {
	table := []route{ //nolint:prealloc // the table's literal; a plugin's rows and the tokens' lines join it after
		both("GET", "/bundles", store.ScopeRead, h.listBundles, &opDoc{summary: "The bundles the token may see", kind: "bundles", answer: reflect.TypeFor[[]service.BundleInfo]()}),
		adminOnly("POST", "/bundles", h.createBundle).documented(&opDoc{summary: "A base made: its id, its slug, its title and its description", kind: "bundles",
			status: http.StatusCreated, body: reflect.TypeFor[bundleCreateBody](), answer: reflect.TypeFor[bundleCreatedView]()}),
		// The base under an owner's hand: its deletion, its record, its members and its tokens (owner.go).
		consoleOnly("DELETE", "/bundles/{slug}", store.ScopeRead, h.deleteBundle).byOwner().documented(&opDoc{summary: "A base deleted by its owner: its concepts, or the base itself when confirm names it", kind: "bundles",
			answer: reflect.TypeFor[map[string]string](), query: []queryDoc{{"confirm", typeString, "the base's slug: the base itself goes; absent, its concepts alone", false}}}),
		consoleOnly("PATCH", "/bundles/{slug}", store.ScopeRead, h.patchBundle).byOwner().documented(&opDoc{summary: "A base's record changed by its owner: its title and its description", kind: "bundles",
			body: reflect.TypeFor[bundlePatchBody](), answer: reflect.TypeFor[bundleRecordView]()}),
		consoleOnly("GET", "/bundles/{slug}/members", store.ScopeRead, h.bundleMembers).byOwner().documented(&opDoc{summary: "The accounts given a base, each with its level and its tool groups", kind: "bundles",
			answer: reflect.TypeFor[membersView]()}),
		consoleOnly("PUT", "/bundles/{slug}/members/{login}", store.ScopeRead, h.putMember).byOwner().documented(&opDoc{summary: "An account's grant on a base set by its owner: the level and the tool groups", kind: "bundles",
			body: reflect.TypeFor[memberBody](), answer: reflect.TypeFor[*store.Member]()}),
		consoleOnly("DELETE", "/bundles/{slug}/members/{login}", store.ScopeRead, h.removeMember).byOwner().documented(&opDoc{summary: "An account's grant on a base taken back by its owner", kind: "bundles",
			answer: reflect.TypeFor[memberRemovedView]()}),
		consoleOnly("GET", "/bundles/{slug}/tokens", store.ScopeRead, h.bundleTokens).byOwner().documented(&opDoc{summary: "The tokens an owner's base is given", kind: "bundles",
			answer: reflect.TypeFor[bundleTokensView]()}),
		both("POST", "/bundles/{slug}/import", store.ScopeWrite, h.importBundle, &opDoc{summary: "A bundle imported: a tar archive in gzip in the body, unpacked and imported as a directory on the server would be", kind: "bundles", archive: true,
			answer: reflect.TypeFor[*importAnswer](),
			query: []queryDoc{{"prune", typeBoolean, "remove the concepts the archive no longer holds: true or 1", false}, {"wrap", typeBoolean, "turn the plain markdown files (no type) into concepts: true or 1", false},
				{"yes", typeBoolean, "let prune delete more than a tenth of what an import gave, and store a file that conflicts with what capsa holds: true or 1", false},
				{"allow-secrets", typeBoolean, "store the archive although a line of it looks like a secret: true or 1", false}, {"exclude", typeString, "a name at any depth or a directory with its tree, left out; repeats", false}},
			refuses: "an archive that is not one or that ends early, an entry that is not a regular file or a directory, a name that is not a plain relative path, an exclude the scan cannot read, a bundle whose line looks like a secret (allow-secrets stores it as written); 415 a body of another content type"}),
		both("GET", "/bundles/{slug}/export", store.ScopeRead, h.exportBundle, &opDoc{summary: "A bundle as a tar archive in gzip, streamed: what capsa export writes into a directory", kind: "bundles", archive: true,
			query:   []queryDoc{{"since", typeInteger, "the cursor of an earlier export: only what the change feed named since; absent is the whole bundle", false}},
			refuses: "a since that is not a cursor"}).alwaysJournaled(),
		both("GET", "/bundles/{slug}/concepts", store.ScopeRead, h.listConcepts, &opDoc{summary: "A bundle's concepts", kind: kindConcepts, answer: reflect.TypeFor[conceptListView](),
			query: []queryDoc{{"prefix", typeString, "only the paths under it", false}, {"include_deprecated", typeBoolean, "deprecated concepts too: true", false},
				{"sort", typeString, "orders the listing by a concept's reads — use, opened, shown (the two legs together), last_read (the later of the two stamps) or path — and pages it; each row then carries reads. use is a key to sort by, never a verdict", false},
				{"order", typeString, "asc or desc; the default is asc for path and last_read, desc for the other three", false},
				{"unopened", typeBoolean, "only the concepts never opened directly (memory_get or this route's GET): true", false},
				{"unshown", typeBoolean, "only the concepts never in a search's answer: true", false},
				{paramLimit, typeInteger, "0: the default, on a listing by reads", false},
				{"cursor", typeString, "where the last page stopped, next_cursor's value; one of another listing is refused", false}}}),
		both("GET", "/bundles/{slug}/concepts/{path...}", store.ScopeRead, h.getConcept, &opDoc{summary: "One concept's current file", kind: kindConcepts, answer: reflect.TypeFor[*service.ConceptView](),
			query: []queryDoc{{paramInspect, typeBoolean, "true: a look, not a use — the concept with its reads as they stand, no opening counted and no row in the journal; false or absent: the opening is counted. Any other value is refused", false}}}),
		// A file goes in by its name and comes back by its hash: the source as written, its text a Document (files.go).
		both("PUT", "/bundles/{slug}/files/{path...}", store.ScopeWrite, h.putFile, &opDoc{summary: "A file stored as written under the bundle, its text read without a model and stored as a Document", kind: "bundles",
			status: http.StatusCreated, answer: reflect.TypeFor[*service.File](), bytesDoc: fileBodyDoc,
			refuses: "a stream that ends before the length it declared; 413 a file over CAPSA_FILE_MAX_MB, nothing stored; 415 multipart or a format no reader takes, named"}),
		// A file goes in as an asset: multipart, its bytes in the file store, its text a concept of the type Asset (assets.go).
		both("POST", "/bundles/{slug}/files", store.ScopeWrite, h.postFile, &opDoc{summary: "A file uploaded as an asset: its bytes in the file store by their SHA-256, its text read without a model and stored as a concept of the type Asset", kind: "bundles",
			status: http.StatusCreated, answer: reflect.TypeFor[*service.Asset](), multipartDoc: assetBodyDoc,
			refuses: "413 the body over CAPSA_FILE_MAX_MB, nothing stored; 415 a body that is not multipart; 503 no file store set (CAPSA_FILES_DIR)"}),
		both("GET", "/bundles/{slug}/files/{sha256}", store.ScopeRead, h.getFile, &opDoc{summary: "A stored file's bytes as written, by its SHA-256", kind: "bundles", bytesDoc: fileAnswerDoc,
			refuses: "a hash that is not 64 lower-case hex characters"}),
		// An asset comes back by its concept's path: its row, or with content=1 its bytes from the file store (assets.go).
		both("GET", "/bundles/{slug}/assets/{path...}", store.ScopeRead, h.getAsset, &opDoc{summary: "An asset's row by its concept's path; with content=1 its bytes", kind: "bundles", answer: reflect.TypeFor[*store.Asset](), bytesDoc: assetBytesDoc,
			query:   []queryDoc{{"content", typeBoolean, "1: the asset's bytes as the file store holds them; absent: the asset's row. Any other value is refused", false}},
			refuses: "a content that is neither absent nor 1"}),
		both("PUT", "/bundles/{slug}/concepts/{path...}", store.ScopeWrite, h.putConcept, &opDoc{summary: "A concept's whole file, stored", kind: kindConcepts, status: http.StatusCreated,
			body: reflect.TypeFor[conceptPutBody](), answer: reflect.TypeFor[conceptPutView]()}),
		// The restore names its kind before the path, as the versions and the chunks do: the mux cannot follow a
		// {path...} wildcard with a literal.
		both("POST", "/bundles/{slug}/restore/{path...}", store.ScopeWrite, h.restoreConcept, &opDoc{summary: "A concept brought back from the trash: live and readable again, its version grown by one", kind: kindConcepts,
			answer:  reflect.TypeFor[*service.ConceptView](),
			refuses: "404 a path not in the trash, as an unknown one; 409 a path that is live; 403 a read_only base"}),
		// The curator's two writes name their kind before the path, as the restore does: a document confirmed current
		// under the console's login, and the open document merged into the one it duplicates.
		adminOnly("POST", "/bundles/{slug}/verify/{path...}", h.verifyConcept).documented(&opDoc{summary: "A document confirmed current under the console's login: a verified event in its frontmatter, stale_after renewed for a year where it was stale — the same login the same day changes nothing", kind: kindConcepts,
			body: reflect.TypeFor[conceptVersionBody](), answer: reflect.TypeFor[*service.ConceptView]()}),
		adminOnly("POST", "/bundles/{slug}/merge/{path...}", h.mergeConcept).documented(&opDoc{summary: "The open document merged into the one it duplicates: the kept one takes its blocks, every link finds the kept one, the dropped one is deprecated naming it", kind: kindConcepts,
			body: reflect.TypeFor[conceptMergeBody](), answer: reflect.TypeFor[*service.MergeResult]()}),
		// The trash is the base's, a literal of its own: the listing answers what the restore takes.
		both("GET", "/bundles/{slug}/trash", store.ScopeRead, h.listTrash, &opDoc{summary: "A base's trash: the deleted concepts, the newest deletion first, each with the days left to the purge and whether the restore would take it", kind: kindConcepts,
			answer: reflect.TypeFor[trashListView](),
			query: []queryDoc{{paramLimit, typeInteger, "0: the default page", false}, {"cursor", typeString, "where the last page stopped, next_cursor's value; one of another base is refused", false},
				{paramInspect, typeBoolean, "true: a look, not a use — no row in the journal; false or absent: the call is journaled. Any other value is refused", false}},
			refuses: "404 an unknown base, and one outside a restricted token's list"}),
		// A concept's versions and chunks are named by the path after the kind:
		// the mux cannot follow a {path...} wildcard with a literal. One
		// version is the singular, its number before the path. The three read inspect as
		// the concept's GET does: true leaves no row in the journal (factsInspect).
		both("GET", "/bundles/{slug}/versions/{path...}", store.ScopeRead, h.listVersions, &opDoc{summary: "A concept's versions, newest first; while CAPSA_VERSIONS_KEEP is set an old version may be gone", kind: kindConcepts, answer: reflect.TypeFor[*service.VersionPage](),
			query: []queryDoc{{"before", typeInteger, "the lowest version the last page showed", false}, {paramLimit, typeInteger, defaultPageDoc, false}, {paramInspect, typeBoolean, inspectFactDoc, false}}}),
		both("GET", "/bundles/{slug}/version/{n}/{path...}", store.ScopeRead, h.getVersion, &opDoc{summary: "One version of a concept, as it was written; a version the retention deleted answers 404", kind: kindConcepts, answer: reflect.TypeFor[*store.Version](),
			query: []queryDoc{{paramInspect, typeBoolean, inspectFactDoc, false}}}),
		both("GET", "/bundles/{slug}/succession/{path...}", store.ScopeRead, h.getSuccession, &opDoc{summary: "A concept's succession: the walk over superseded_by to what replaces it, or the stop that ended it", kind: kindConcepts, answer: reflect.TypeFor[*service.Succession]()}),
		both("GET", "/bundles/{slug}/chunks/{path...}", store.ScopeRead, h.listChunks, &opDoc{summary: "A concept's chunks in ordinal order", kind: kindConcepts, answer: reflect.TypeFor[*service.ChunkPage](),
			query: []queryDoc{{"after", typeInteger, "the last ordinal the previous page showed", false}, {paramLimit, typeInteger, defaultPageDoc, false}, {paramInspect, typeBoolean, inspectFactDoc, false}}}),
		consoleOnly("GET", "/bundles/{slug}/lease/{path...}", store.ScopeRead, h.getLease).documented(&opDoc{summary: "The lease on a concept that is a task — null when none sits on it; a lease that ran out is answered too, with live false", kind: kindConcepts,
			answer: reflect.TypeFor[leaseView]()}),
		consoleOnly("GET", "/bundles/{slug}/graph", store.ScopeRead, h.bundleGraph).documented(&opDoc{summary: "A base's link graph — the concepts and the links between them; near=1 the near edges instead", kind: "bundles",
			answer: reflect.TypeFor[*service.Graph](), query: []queryDoc{{paramLimit, typeInteger, defaultPageDoc, false}, {"near", typeString, "1: the near edges, made from the stored vectors; absent: the links", false}}}),
		adminOnly("GET", "/bundles/{slug}/tree", h.bundleTree).documented(&opDoc{summary: "A base's tree by prefix: the folders and the concepts under it, one depth at a time", kind: "bundles", answer: reflect.TypeFor[treeView](),
			query: []queryDoc{{"prefix", typeString, "the folder the tree starts at", false}, {"after", typeString, "the name the last page stopped after", false}, {"depth", typeInteger, "1 to 8; absent is 1; a word is refused", false}}}),
		adminOnly("GET", "/bundles/{slug}/reads", h.bundleReads).documented(&opDoc{summary: "Who read a base: by token or by document, a page of the journal's reads with their counts; the whole installation's data, 403 to a restricted token", kind: "bundles",
			answer: reflect.TypeFor[readsListView](),
			query: []queryDoc{{"by", typeString, "token or document — what a row stands for", false}, {"token", typeString, "one token's name; absent is every token", false}, {keyPath, typeString, "one document's path; absent is every document", false}, {"prefix", typeString, "only the paths under it", false},
				{"sort", typeString, "use, opened, shown or path", false}, {"order", typeString, "asc or desc", false}, {"unopened", typeBoolean, "only the documents never opened directly: true", false}, {"unshown", typeBoolean, "only the documents never in a search's answer: true", false},
				{paramLimit, typeInteger, defaultPageDoc, false}, {"cursor", typeString, "where the last page stopped, next_cursor's value; one of another listing is refused", false}}}),
		adminOnly("GET", "/bundles/{slug}/eval", h.bundleEval).documented(&opDoc{summary: "A base's regression cases as they last scored, by result — the figures and the cases, never a question's text", kind: "eval",
			answer: reflect.TypeFor[evalListView](),
			query:  []queryDoc{{"result", typeString, "the result a case last had; absent is every one", false}, {paramLimit, typeInteger, defaultPageDoc, false}, {"cursor", typeString, "where the last page stopped; one of another result is refused", false}}}),
		consoleOnly("GET", "/pulse", store.ScopeRead, h.pulse).documented(&opDoc{summary: "The pulse: a window of the change feed by day and of the query log by weekday and hour", kind: kindInstallation,
			answer: reflect.TypeFor[*pulseView](),
			query:  []queryDoc{{"days", typeInteger, "the window's days; 0: the default", false}}}),
		consoleOnly("GET", "/pulse/freshness", store.ScopeRead, h.freshness).documented(&opDoc{summary: "The pulse's freshness: when each base was last written", kind: kindInstallation,
			answer: reflect.TypeFor[*service.FreshnessView]()}),
		consoleOnly("GET", "/pulse/growth", store.ScopeRead, h.growth).documented(&opDoc{summary: "The pulse's growth: the concepts and the changes over the days", kind: kindInstallation,
			answer: reflect.TypeFor[*service.GrowthView]()}),
		consoleOnly("GET", "/search", store.ScopeRead, h.search).namesBundle().documented(&opDoc{summary: "A search as the console's playground asks it: the service's answer, the hits with their counters of use, and the agent's answer as memory_search would shape it — the same query as /api/v1/search", kind: "search",
			answer: reflect.TypeFor[searchView](), query: searchQueryDoc()}),
		v1Only("GET", "/search", store.ScopeRead, h.searchV1, &opDoc{summary: "A search, the answer memory_search gives", kind: "search", answer: reflect.TypeFor[*service.Result](),
			query: searchQueryDoc()}).namesBundle(),
		adminOnly("GET", "/status", h.status).documented(&opDoc{summary: "The installation's status: the embeddings provider and its failure, the indexing, the database's version and extensions, and the schema's ledger", kind: kindInstallation,
			answer: reflect.TypeFor[statusView]()}),
		adminOnly("GET", "/usage", h.usage).documented(&opDoc{summary: "What the providers were asked over the days asked — the rows and their sums per role and kind; whole-installation data, 403 to a restricted token", kind: kindInstallation,
			answer: reflect.TypeFor[*service.UsageView](),
			query:  []queryDoc{{"days", typeInteger, usageDaysDoc(), false}}}),
		// The release check: what the last check read, and one asked now.
		adminOnly("GET", "/update", h.update).documented(&opDoc{summary: "What the last release check read: the running version, the latest it found, the class of a failure", kind: kindInstallation,
			answer: reflect.TypeFor[updateView]()}),
		adminOnly("POST", "/update/check", h.checkUpdate).documented(&opDoc{summary: "A release check asked now: the state after it — the one call capsa makes on its own to a third party", kind: kindInstallation,
			answer: reflect.TypeFor[updateView]()}),
		both("GET", "/bundles/{slug}/lint", store.ScopeRead, h.lintBundle, &opDoc{summary: "A stored bundle against the OKF rules", kind: "lint", answer: reflect.TypeFor[*service.LintReport]()}).ofLint(),
		both("POST", "/bundles/{slug}/lint/fix", store.ScopeWrite, h.lintFix, &opDoc{summary: "The safe fixes: a dry run unless the body says apply", kind: "lint",
			body: reflect.TypeFor[lintFixBody](), answer: reflect.TypeFor[lintFixView]()}).ofLint(),
		both("GET", "/bundles/{slug}/hygiene", store.ScopeRead, h.bundleHygiene, &opDoc{summary: "The hygiene of a stored bundle: where its mess is, by folder, type and writer", kind: "lint",
			answer: reflect.TypeFor[hygieneView]()}).ofLint(),
		both("GET", "/bundles/{slug}/hygiene/duplicates", store.ScopeRead, h.bundleDuplicates, &opDoc{summary: "A page of a stored bundle's duplicates: the pairs of near documents, the heaviest first — identifiers and figures only", kind: "lint",
			answer: reflect.TypeFor[duplicatesListView](),
			query: []queryDoc{{paramLimit, typeInteger, "1 to 100; absent, anything at or under 0 and anything above 100 answer 100", false},
				{"cursor", typeString, "where the last page stopped, next_cursor's value; one of another bundle, or one another route made, is refused", false}},
			refuses: "a cursor of another bundle, one another route made, or one naming no place in the page"}).ofLint(),
		both("GET", "/bundles/{slug}/review", store.ScopeRead, h.bundleReview, &opDoc{summary: "A page of a stored bundle's review: the concepts to look at first, ranked by reason — identifiers and figures only", kind: "lint",
			answer: reflect.TypeFor[reviewView](),
			query: []queryDoc{{"reason", typeString, "one reason of the review — stale, shared_title, superseded_loop, links_to_deprecated, island, dangling_link, or source_changed, a note whose source was written after it, placed after them — or all; absent is all", false},
				{"list", typeString, "reviewed: the marks of source_changed that still stand, in place of its open candidates; of source_changed alone", false},
				{paramLimit, typeInteger, "1 to 100; absent is 50", false},
				{"cursor", typeString, "where the last page stopped, next_cursor's value; one of another bundle, reason or list is refused", false}},
			refuses: "a reason that is none of the review's, a limit outside 1 to 100, the reviewed list of another reason"}).ofLint(),
		adminOnly("POST", "/bundles/{slug}/review/seen", h.markReview).documented(&opDoc{summary: "A mark of the review: the concepts a person has looked at, by reason and path", kind: "lint",
			body: reflect.TypeFor[service.ReviewMarkRequest](), empty: true}),
		adminOnly("DELETE", "/bundles/{slug}/review/seen", h.unmarkReview).documented(&opDoc{summary: "A mark of the review taken back from one path", kind: "lint",
			query: []queryDoc{{keyPath, typeString, "the concept's path under the bundle", true}}, empty: true}),
	}
	table = append(table, h.extensionRoutes(plugin.GroupTasks)...)
	table = append(table,
		forAnySession("GET", "/tokens", h.listTokens).documented(&opDoc{summary: "The tokens the caller may see: an administrator's the installation's, an account's its own", kind: kindTokens,
			answer: reflect.TypeFor[tokensView]()}),
		forAnySession("POST", "/tokens", h.createToken).documented(&opDoc{summary: "A token minted — its value shown the once; the audit actor is the session's account", kind: kindTokens,
			status: http.StatusCreated, body: reflect.TypeFor[tokenCreateBody](), answer: reflect.TypeFor[tokenCreatedView]()}),
		forAnySession("DELETE", "/tokens/{id}", h.revokeToken).documented(&opDoc{summary: "A token revoked: its name is free for the next token", kind: kindTokens,
			answer: reflect.TypeFor[tokenRevokedView]()}),
		// A token's webhook — set, changed or cleared: an administrator's alone (tokens.go).
		adminOnly("PUT", "/tokens/{id}/webhook", h.setTokenWebhook).documented(&opDoc{summary: "A token's webhook set or changed, the new secret answered the once; an absent or empty url clears it and answers {\"cleared\": true}", kind: kindTokens,
			body: reflect.TypeFor[tokenWebhookBody](), answer: reflect.TypeFor[tokenWebhookAnswer]()}),
		// A connection — a folder of a provider one bundle's files are followed by: the admin API's alone (connections.go).
		// A base's assets are listed for the console's page of its files — the admin API's alone, the rows and no byte (assets.go).
		adminOnly("GET", "/bundles/{slug}/assets", h.listAssets).documented(&opDoc{summary: "A base's assets, their rows and no byte — by state and by connection, one page", kind: "bundles",
			answer: reflect.TypeFor[assetListView](),
			query:  []queryDoc{{"state", typeString, "the assets' state; absent is every one", false}, {"connection", typeString, "one connection's id; absent is every connection", false}, {paramLimit, typeInteger, defaultPageDoc, false}, {"cursor", typeString, "where the last page stopped; one of another base is refused", false}}}),
		adminOnly("GET", "/bundles/{slug}/connections", h.listConnections).documented(&opDoc{summary: "A base's connections — a folder of a provider its files are followed by — and the providers capsa can follow", kind: "connections",
			answer: reflect.TypeFor[connectionListView]()}),
		adminOnly("POST", "/bundles/{slug}/connections", h.createConnection).documented(&opDoc{summary: "A connection made: the base follows a folder of a provider; its files land as the pass runs", kind: "connections",
			status: http.StatusCreated, body: reflect.TypeFor[service.ConnectionInput](), answer: reflect.TypeFor[*store.Connection]()}),
		adminOnly("PATCH", "/bundles/{slug}/connections/{id}", h.patchConnection).documented(&opDoc{summary: "A connection changed — the folder, the mime types it takes; a secret asked is written, never answered", kind: "connections",
			body: reflect.TypeFor[service.ConnectionInput](), answer: reflect.TypeFor[*store.Connection]()}),
		adminOnly("DELETE", "/bundles/{slug}/connections/{id}", h.deleteConnection).documented(&opDoc{summary: "A connection deleted: the id of the row taken back", kind: "connections",
			answer: reflect.TypeFor[connectionDeletedView]()}),
		adminOnly("POST", "/bundles/{slug}/connections/{id}/sync", h.syncConnection).documented(&opDoc{summary: "A connection followed now: what the pass counted — the pages, the assets it wrote, changed and took back", kind: "connections",
			answer: reflect.TypeFor[*service.ConnectionCounts]()}),
		// Dropbox's webhook — the provider's own call, the first inbound one capsa takes: no bearer, no session
		// (hooks.go). The verification echoes the challenge; the notification is signed and wakes connections.
		openRoute("GET", "/hooks/dropbox", h.dropboxChallenge, &opDoc{summary: "Dropbox's verification of its webhook: the challenge of the query echoed as text/plain; no token — the route is the provider's", kind: "hooks",
			query:    []queryDoc{{"challenge", typeString, "the provider's challenge, echoed as the body", false}},
			bytesDoc: hookChallengeDoc, media: mimeTextPlain, refuses: "400 a challenge over 512 bytes"}),
		openRoute("POST", "/hooks/dropbox", h.dropboxNotify, &opDoc{summary: "Dropbox's notification: a body naming accounts alone, signed under the application's secret of a connection; the connections of the accounts named are made due at once and their pass follows at its tick — no token, the signature is the credential", kind: "hooks",
			header: []headerDoc{{"X-Dropbox-Signature", hookSignatureDoc}},
			body:   reflect.TypeFor[hookNotifyBody](), answer: reflect.TypeFor[hookWakeView](), refuses: hookRefusesDoc}),
		// The users: the installation's — the command line's six calls in their HTTP form, a screen's (users.go).
		adminOnly("GET", "/users", h.listUsers).documented(&opDoc{summary: "The installation's accounts: logins, roles, the bases each is given — no password, no session", kind: "users",
			answer: reflect.TypeFor[usersView]()}),
		adminOnly("POST", "/users", h.createUser).documented(&opDoc{summary: "An account made: a login, a password, a role and the bases given — the password is never answered", kind: "users",
			status: http.StatusCreated, body: reflect.TypeFor[userCreateBody](), answer: reflect.TypeFor[userView]()}),
		adminOnly("PUT", "/users/{login}/password", h.userPassword).documented(&opDoc{summary: "A password replaced and the account's sessions ended — never the password", kind: "users",
			body: reflect.TypeFor[userPasswordBody](), answer: reflect.TypeFor[userPasswordView]()}),
		adminOnly("PUT", "/users/{login}/role", h.userRole).documented(&opDoc{summary: "An account's role set; the last administrator who can sign in is never demoted", kind: "users",
			body: reflect.TypeFor[userRoleBody](), answer: reflect.TypeFor[userRoleView]()}),
		adminOnly("PUT", "/users/{login}/bundles", h.userBundles).documented(&opDoc{summary: "The bases an account is given replaced — the list as stored, in slug order", kind: "users",
			body: reflect.TypeFor[userBundlesBody](), answer: reflect.TypeFor[userBundlesView]()}),
		adminOnly("PUT", "/users/{login}/disabled", h.userDisabled).documented(&opDoc{summary: "An account's door closed — their sessions go in the same call — or opened again; the door of the last administrator who can sign in is never closed", kind: "users",
			body: reflect.TypeFor[userDisabledBody](), answer: reflect.TypeFor[userDoorView]()}),
		// The plugins: what is on, and turning one — of the whole installation (plugins.go).
		adminOnly("GET", "/plugins", h.listPlugins).documented(&opDoc{summary: "The plugins: each on or off, its default and its tool group", kind: "plugins",
			answer: reflect.TypeFor[pluginsView]()}),
		adminOnly("PUT", "/plugins/{id}", h.setPlugin).documented(&opDoc{summary: "A plugin turned on or off; its data stays — off, its tools are unknown and its routes 404; CAPSA_PLUGINS set, 409", kind: "plugins",
			body: reflect.TypeFor[pluginBody](), answer: reflect.TypeFor[service.PluginStatus]()}),
		adminOnly("GET", "/stats", h.stats).documented(&opDoc{summary: "The aggregates of the installation, the query log's pages folded in", kind: kindInstallation,
			answer: reflect.TypeFor[*service.Stats]()}),
		adminOnly("GET", "/queries", h.queries).documented(&opDoc{summary: "The query log, one page: what the agents asked — the text is on the screen and travels here; the whole installation's data, 403 to a restricted token", kind: "queries",
			answer: reflect.TypeFor[*service.QueryPage](),
			query:  []queryDoc{{"before", typeInteger, "the id the last page ended at; absent is the head", false}, {"tool", typeString, "one tool's name", false}, {"mode", typeString, "one search mode", false}, {paramLimit, typeInteger, defaultPageDoc, false}}}),
		adminOnly("GET", "/recent", h.recent).documented(&opDoc{summary: "The searches of the last days, the newest first; the whole installation's data, 403 to a restricted token", kind: "queries",
			answer: reflect.TypeFor[*service.RecentView](), query: []queryDoc{{"days", typeInteger, "the window in days; absent is the service's default", false}}}),
		adminOnly("GET", "/trends", h.trends).documented(&opDoc{summary: "The searches by day and by mode over the window — the counts, never a text; the whole installation's data, 403 to a restricted token", kind: "queries",
			answer: reflect.TypeFor[*service.TrendsView](), query: []queryDoc{{"days", typeInteger, "the window in days; absent is the service's default", false}}}),
		adminOnly("GET", "/queries/{id}", h.query).documented(&opDoc{summary: "One logged search by its id — what a history row re-runs from; the whole installation's data, 403 to a restricted token", kind: "queries",
			answer: reflect.TypeFor[store.QueryLogEntry]()}),
		// What the agents asked and did not find: a read of content, on both doors (misses.go).
		both("GET", "/queries/misses", store.ScopeRead, h.queryMisses, &opDoc{summary: "What the agents asked and did not find: the searches whose newest ask found nothing or weakly, with the counts of the window's searches, and attempts, the same window counted by ask — empty, weak with their shares of the searches, and the recoveries, a search with hits after an empty ask of the same words, base, tool and mode in the window; weak is the row's own signal, never a threshold of this read's, and a row logged before the signal was kept is not counted weak; a later result can reflect changed filters and does not prove relevance", kind: "queries",
			answer: reflect.TypeFor[*service.QueryMisses](),
			query: []queryDoc{{"days", typeInteger, "the window in days, 1 to 31; absent is 7", false}, {paramLimit, typeInteger, "the rows of a page, 1 to 100; absent is 20", false},
				{"cursor", typeString, "where the last page stopped, next_cursor's value; one of another window is refused, and it lives a day", false},
				{keyBundle, typeString, "one bundle by its slug; absent is every base the caller may read", false}},
			refuses: "a days outside 1 to 31, a cursor this route did not make, one of another window or one older than a day"}).namesBundle(),
		// The reviewed set: a base's regression cases, kept from a logged search and dropped — of the whole
		// installation, behind the admin scope (eval_cases.go). A question's text is never sent: the keep
		// names the logged search by its id.
		adminOnly("GET", "/eval/cases", h.listEvalCases).documented(&opDoc{summary: "The reviewed set: a base's regression cases, kept from a logged search, oldest first — a question's text is never sent", kind: "eval",
			answer: reflect.TypeFor[evalCasesView](),
			query:  []queryDoc{{keyBundle, typeString, "one bundle by its slug", false}}}),
		adminOnly("POST", "/eval/cases", h.keepEvalCase).documented(&opDoc{summary: "A regression case kept from a logged search, named by the entry's number — 201 when it is new, 200 when it stood; a question's text is never sent", kind: "eval",
			body: reflect.TypeFor[evalCaseBody](), answer: reflect.TypeFor[*service.EvalCaseView](), status: http.StatusCreated, stood: http.StatusOK}),
		adminOnly("DELETE", "/eval/cases/{id}", h.dropEvalCase).documented(&opDoc{summary: "A regression case dropped from the reviewed set", kind: "eval",
			empty: true}),
		both("GET", "/changes", store.ScopeRead, h.changes, &opDoc{summary: "The change feed, one page", kind: "changes", answer: reflect.TypeFor[*service.ChangePage](),
			query: []queryDoc{{"since", typeInteger, "the cursor over one log; absent is a baseline at the head, 0 the beginning", false}, {"cursor", typeString, "the last page's next_cursor when it is a text: a feed over several logs; not with since", false}, {keyBundle, typeString, "one bundle by its slug", false}, {paramLimit, typeInteger, defaultPageDoc, false}, {"newest", typeBoolean, "the newest rows first, with no cursor: true", false}}}).namesBundle(),
		adminOnly("GET", "/audit", h.audit).documented(&opDoc{summary: "The change feed — the audit log — one page: identifiers and versions only, no content; the whole installation's data, 403 to a restricted token", kind: "audit",
			answer: reflect.TypeFor[*service.AuditPage](),
			query:  []queryDoc{{"since", typeInteger, "the cursor over the log; absent is a baseline at the head, 0 the beginning", false}, {"cursor", typeString, "the last page's cursor; not with since", false}, {paramLimit, typeInteger, "absent is 100", false}}}),
		consoleOnly("GET", "/journal", store.ScopeRead, h.journal).byAdminBearer().unjournaled().documented(&opDoc{summary: "A page of the journal — what was read, by whom and where — within what the session may see; the call is no row of it", kind: "journal",
			answer: reflect.TypeFor[*journalView](), query: []queryDoc{{"since", typeString, "the stamp the page starts after", false}, {"kind", typeString, "a tool's or a route's kind", false}, {"token", typeString, "one token's name", false}, {keyBundle, typeString, "one bundle by its slug", false}, {paramLimit, typeInteger, "0: the default page", false}}}),
		// The edit is the write MCP has and the admin API has not: /api/v1 alone, its body the memory tool's
		// input without the bundle.
		v1Only("PATCH", "/bundles/{slug}/concepts/{path...}", store.ScopeWrite, h.editConcept, &opDoc{summary: "A section's edit (memory_edit)", kind: kindConcepts,
			body: reflect.TypeFor[conceptPatchBody](), answer: reflect.TypeFor[conceptEditView]()}),
		// The delete is the table's last line: with superseded_by it is the deprecation, kept readable; without
		// it the concept goes to the trash and the answer is 204. Last, because a walk of the table's lines on
		// the seeded base trashes the seeded concept here, and nothing after it reads that concept.
		both("DELETE", "/bundles/{slug}/concepts/{path...}", store.ScopeWrite, h.deleteConcept, &opDoc{summary: "A concept put in the trash — hidden from every read, restorable — or, with superseded_by, deprecated and kept readable (memory_deprecate)", kind: kindConcepts,
			answer: reflect.TypeFor[*service.ConceptView](), noContent: true,
			query: []queryDoc{{keySupersededBy, typeString, "the replacement's path — the concept is deprecated, kept and readable, with none when the value is empty; without the parameter the concept goes to the trash, and the answer has no body", false}, {keyExpectedNumber, typeInteger, "the stored version the write expects, 1 or more; absent is no check", false}}}),
	)
	return table
}

// doorKey is the context key naming the API a request came through.
type doorKey struct{}

// throughV1 marks the request as one that came through /api/v1, before the bearer gate derives the
// token's context from it: the actor of a write and the caller of a claim read the route.
func throughV1(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), doorKey{}, aPIVersion)))
	})
}

// viaV1 tells whether the request came through /api/v1.
func viaV1(r *http.Request) bool {
	door, _ := r.Context().Value(doorKey{}).(string)
	return door == aPIVersion
}

// v1IndexView is the index's answer: the version, the routes the calling
// token may call — a method, a path and a scope each. A scope absent is a
// route of every active token — and the two paths the document of them is
// served at, to the same callers (openapi_serve.go).
type v1IndexView struct {
	Version  string        `json:"version"`
	Routes   []v1RouteView `json:"routes"`
	Planned  []v1RouteView `json:"planned,omitempty"`
	Document []string      `json:"document"`
	// NotInV1 names what the door has not ...
	NotInV1 []string `json:"not_in_v1"`
}

// openAPIPaths is where the document of /api/v1 is served, in the index.
func openAPIPaths() []string {
	return []string{openAPIYAMLPath, openAPIJSONPath}
}

// v1RouteView is one route of the index.
type v1RouteView struct {
	Method  string `json:"method"`
	Path    string `json:"path"`
	Scope   string `json:"scope,omitempty"`
	Summary string `json:"summary"`
}

// v1Index answers GET /api/v1 for every active token: the routes its scopes
// allow, and the ones planned that it would be allowed once they are built.
func (h *Handler) v1Index(w http.ResponseWriter, r *http.Request) {
	tok := bearer.From(r.Context())
	view := v1IndexView{Version: aPIVersion, Routes: []v1RouteView{}, Document: openAPIPaths(),
		NotInV1: []string{"CORS", "rate limits beyond the login's", "a token's webhook (the admin API's alone)", "the console's session cookie",
			"the installation's routes of /api/admin: tokens, status, the release check, stats, usage, queries, audit, the journal, the pulse, the link graph, the board, the reorder, creating a bundle, the plugins, the management of a base by its owner"}}
	for _, rt := range h.routes() {
		if !rt.v1 && !rt.planned {
			continue
		}
		if tok != nil && rt.scope != "" && !tok.HasScope(rt.scope) {
			continue
		}
		if !h.svc.Console().HoldsGroup(tok, rt.group) { // the door answers a route of a group the token lacks 403
			continue
		}
		if _, off := h.pluginOff(rt.group); off { //nolint:contextcheck // held in memory // the door answers a route of a plugin that is off 404
			continue
		}
		line := v1RouteView{Method: rt.method, Path: publicPath(rt.pattern), Scope: rt.scope, Summary: rt.doc.summary}
		if rt.planned {
			view.Planned = append(view.Planned, line)
			continue
		}
		view.Routes = append(view.Routes, line)
	}
	respond(w, view, nil)
}

// publicPath is a route's pattern as a client writes it: under /api/v1, a
// wildcard shown as one name.
func publicPath(pattern string) string {
	return doorPath(v1Prefix, pattern)
}

// The bodies and the answers of the routes both APIs share, named once: the handlers write them,
// and the document is generated from them.

// conceptRow is a concept of the listing: the summary, and — on a listing by reads alone — the concept's
// reads, its counts of use as the service computes them.
type conceptRow struct {
	store.ConceptSummary
	Reads *service.Reads `json:"reads,omitempty"`
}

// conceptListView is the concept listing's answer: the rows, and next_cursor on a listing by reads — where
// the next page starts, absent on the last.
type conceptListView struct {
	Concepts   []conceptRow `json:"concepts"`
	NextCursor string       `json:"next_cursor,omitempty"`
}

// conceptReadsCursor is a listing by reads' cursor on the HTTP doors: where the page stopped, and the
// listing it was made for, so one sent with another of them is refused, not followed.
type conceptReadsCursor struct {
	store.ReadCursor
	Prefix   string         `json:"prefix"`
	Sort     store.ReadSort `json:"sort"`
	Desc     bool           `json:"desc"`
	Unopened bool           `json:"unopened"`
	Unshown  bool           `json:"unshown"`
}

// conceptPutBody is the body of a concept's put: the whole file, and the
// version the caller opened — absent is no check, 0 creates only, n must
// match (409 otherwise).
type conceptPutBody struct {
	Content         string `json:"content"`
	ExpectedVersion *int   `json:"expected_version"`
}

// conceptPutView is the put's answer; 201 when the concept was created.
type conceptPutView struct {
	Bundle    string `json:"bundle"`
	Path      string `json:"path"`
	Version   int    `json:"version"`
	Created   bool   `json:"created"`
	Status    string `json:"status"`
	TrustTier string `json:"trust_tier"`
}

// lintFixBody is the body of the lint's fix: apply stores a new version of
// each fixed concept; absent is a dry run.
type lintFixBody struct {
	Apply bool `json:"apply"`
}

// claimNextBody is the body of a claim-next: the paths under a prefix, and
// the holder's name; both optional.
type claimNextBody struct {
	Prefix string `json:"prefix"`
	Holder string `json:"holder"`
}

// taskCreateBody is the body of a task's creation: the task_create tool's
// arguments.
type taskCreateBody struct {
	service.TaskInput
	DependsOn []string `json:"depends_on"`
}

// taskCreatedView is the creation's answer; assign is the addressee the task stands with — absent when
// the task is addressed to nobody.
type taskCreatedView struct {
	Bundle  string `json:"bundle"`
	Path    string `json:"path"`
	Title   string `json:"title"`
	Status  string `json:"status"`
	Version int    `json:"version"`
	Assign  string `json:"assign,omitempty"`
}

// claimView is the answer of a claim, a claim-next and a renewal: the task
// as claimed, or null when nothing is ready.
type claimView struct {
	Task *service.ClaimedTask `json:"task"`
}

// taskListView is the task listing's answer: one page and its cursor.
type taskListView struct {
	Tasks      []service.TaskView `json:"tasks"`
	NextCursor string             `json:"next_cursor"`
}

// taskTransitionView is the answer of a transition: what changed, and the addressee the task stands with
// after it — absent when the task is addressed to nobody — and the addressee's receipt as the task stands with
// it: seen or declined, and why it was declined, with a decline alone; absent without one.
type taskTransitionView struct {
	Bundle        string `json:"bundle"`
	Path          string `json:"path"`
	Status        string `json:"status"`
	Version       int    `json:"version"`
	Assign        string `json:"assign,omitempty"`
	Receipt       string `json:"receipt,omitempty"`
	ReceiptReason string `json:"receipt_reason,omitempty"`
}

// taskReceiptBody is the body of a receipt: the task, the receipt — seen, or declined with its reason, one to
// 2000 characters after trimming. The receipt is the addressee's alone; another caller is refused with 403.
type taskReceiptBody struct {
	Path    string `json:"path"`
	Receipt string `json:"receipt"`
	Reason  string `json:"reason"`
}

// taskReleaseView is the answer of a release: what changed — the four
// fields of every transition — and, when the body carried a handoff, the
// note the release wrote, as the task_update tool names one. The text is
// the caller's own; the answer does not echo it. assign is the addressee the
// task stands with, as every transition's answer names it.
type taskReleaseView struct {
	Bundle  string           `json:"bundle"`
	Path    string           `json:"path"`
	Status  string           `json:"status"`
	Version int              `json:"version"`
	Note    *taskReleaseNote `json:"note,omitempty"`
	Assign  string           `json:"assign,omitempty"`
}

// taskReleaseNote is where a handoff sits in the task's journal.
type taskReleaseNote struct {
	ID int64     `json:"id"`
	At time.Time `json:"at"`
}

// taskNotesView is a page of a task's journal.
type taskNotesView struct {
	Notes      []store.TaskNote `json:"notes"`
	NextBefore int64            `json:"next_before,omitempty"`
}

// taskNoteView is the answer of a note appended: 201.
type taskNoteView struct {
	Bundle string        `json:"bundle"`
	Path   string        `json:"path"`
	Note   service.Noted `json:"note"`
}

// The tasks' types by the names the plugin's rows speak — aliases, never moves: the document's schema is
// derived from the type, so it is the same.
type (
	TaskListView       = taskListView
	TaskCreatedView    = taskCreatedView
	ClaimView          = claimView
	TaskTransitionView = taskTransitionView
	TaskReleaseView    = taskReleaseView
	TaskNotesView      = taskNotesView
	TaskNoteView       = taskNoteView
	TaskCreateBody     = taskCreateBody
	ClaimNextBody      = claimNextBody
	TaskRef            = taskRef
	TaskReceiptBody    = taskReceiptBody
	TaskReleaseBody    = taskReleaseBody
)
