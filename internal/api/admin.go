// Package api holds the admin HTTP handlers under /api/admin: the bundles,
// concepts (read, written and searched), tasks, tokens, users, statistics, the query log,
// the audit log and the journal. A route of the whole installation needs the admin scope, of a
// token or of an administrator's session; a route of the console alone needs read or write, as
// the line names. A token restricted to some bundles sees only those bundles and their
// concepts; the routes that show the whole installation (status,
// statistics, usage, queries, audit, tokens, users, creating bundles) need an unrestricted
// admin token or an administrator's session.
package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/source"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/updatecheck"
)

// Prefix is where the admin API is mounted.
const prefix = "/api/admin"

// Handler holds the admin handlers.
type Handler struct {
	svc *service.Service
	// logger takes the handler's own lines — a session that cannot be ended or read, an export cut — and the
	// lines of the gates it mounts. Nil until LoggingTo names one: slog's default then.
	logger *slog.Logger
	// onRefusal is told of every request the gate of a loopback-only route
	// refuses — the login's three. Nil until RefusalsTo names it.
	onRefusal bearer.Observer
	// checker says whether a newer release is out; the two update routes
	// answer it. Nil until ChecksFrom names one: they answer `off`.
	checker *updatecheck.Checker
	// measure wraps every route's handler before it is mounted — the server's count of the requests by the
	// pattern of their route. Nil until MeasureWith names one: then nothing is wrapped.
	measure func(http.Handler) http.Handler
	// trusted are the proxies whose X-Forwarded-For names the client to the login's throttle. Nil-listed until
	// Trusting names them: the throttle then counts a caller by its TCP peer.
	trusted httpx.TrustedProxies
	// database is what the door read of the store's database at the start.
	// Nil on a handler told nothing: /status answers no database then.
	database *DatabaseFacts
	// readLedger reads the schema ledger live, for /status to say what the
	// next start would apply. Nil beside a nil database.
	readLedger func(ctx context.Context) (applied, pending []int, err error)
}

// NewHandler creates the handler.
func NewHandler(svc *service.Service) *Handler { return &Handler{svc: svc} }

// LoggingTo names the logger of the handler's own lines — a session that
// cannot be ended or read, an export cut — and of the gates it mounts: the
// process's, that CAPSA_LOG_LEVEL and CAPSA_LOG_FORMAT configure. It is set
// before Register; a handler told nothing logs to slog's default.
func (h *Handler) LoggingTo(logger *slog.Logger) *Handler {
	h.logger = logger
	return h
}

// log is the handler's logger: the one LoggingTo named, else slog's default.
func (h *Handler) log() *slog.Logger {
	if h.logger == nil {
		return slog.Default()
	}
	return h.logger
}

// RefusalsTo names who is told of every request the loopback gate of the
// login's routes refuses (bearer.Refusal). It is set before Register.
func (h *Handler) RefusalsTo(onRefusal bearer.Observer) *Handler {
	h.onRefusal = onRefusal
	return h
}

// MeasureWith names the wrapper of every route's handler: reached, it tells the pattern the mux matched. It is
// set before Register.
func (h *Handler) MeasureWith(wrap func(http.Handler) http.Handler) *Handler {
	h.measure = wrap
	return h
}

// ChecksFrom gives the handler the checker of the latest release
// (internal/updatecheck) that GET /update answers and POST /update/check
// asks. It is set before Register.
func (h *Handler) ChecksFrom(checker *updatecheck.Checker) *Handler {
	h.checker = checker
	return h
}

// DatabaseFrom tells the handler what the store's database answered at the
// start, and how its ledger is read live, for GET /status to name both. It is
// set before Register; a handler told nothing answers no database.
func (h *Handler) DatabaseFrom(facts DatabaseFacts, readLedger func(ctx context.Context) (applied, pending []int, err error)) *Handler {
	h.database = &facts
	h.readLedger = readLedger
	return h
}

// Register mounts the table of routes (routes) through gates: a line of the admin API under /api/admin behind
// the admin scope — or behind the scope it names, where the line is the console's —, and a line of /api/v1 under
// its own scope, behind the bearer gate alone: an automation reads no cookie. GET /api/v1 answers the index. A
// session's cookie on a line that names a scope is held to that scope (bearer.WrapAdminAs): a console user of
// role user reaches the routes of the bases they are given, at their level, and no route of the whole
// installation.
func (h *Handler) Register(mux *http.ServeMux) {
	mountTable(mux, h.routes(), h.gates, h.measure)
	index := journaled(h.svc, "GET "+v1Prefix, false, false, http.HandlerFunc(h.v1Index))
	mux.Handle("GET "+v1Prefix, h.wrapped(httpx.NoStore(bearer.Wrap(h.svc.Tokens(), "", throughV1(index), h.log()))))
	h.registerOpenAPI(mux) // the document of /api/v1: a bearer of any token, a session of the console
	h.registerLogin(mux)   // the login's three routes, outside the bearer
}

// mountTable mounts every line of the table that is built, through gates: the two handlers a line is mounted as,
// on the admin API and on /api/v1, nil where it is not, each behind measure when there is one. Every answer of
// the two doors carries the JSON doors' two headers (httpx.NoStore), a gate's refusal included. The matrix test
// mounts the table again with a stub in place of every handler, so the status it reads is the gate's alone.
func mountTable(mux *http.ServeMux, routes []route, gates func(*route) (onAdmin, onAPI http.Handler), measure func(http.Handler) http.Handler) {
	for i := range routes {
		if routes[i].planned {
			continue // in the table and in the document, on no server yet
		}
		onAdmin, onAPI := gates(&routes[i])
		if onAdmin != nil {
			mux.Handle(routes[i].method+" "+prefix+routes[i].pattern, wrap(measure, httpx.NoStore(onAdmin)))
		}
		if onAPI != nil {
			mux.Handle(routes[i].method+" "+v1Prefix+routes[i].pattern, wrap(measure, httpx.NoStore(onAPI)))
		}
	}
}

// wrap puts a route's handler behind the measure when there is one; nil is no wrapper.
func wrap(measure func(http.Handler) http.Handler, h http.Handler) http.Handler {
	if measure == nil {
		return h
	}
	return measure(h)
}

// Patterns are the patterns Register mounts on a mux, method and path as a ServeMux writes them: every line of the
// table on each API that has it, the index of /api/v1, the two paths of the document and the login's three routes.
// The server declares them as the values of the `route` label of its metrics; a pattern mounted and not named here
// is counted as no route's.
func Patterns() []string {
	h := &Handler{}
	var out []string
	for _, line := range h.routes() {
		if line.planned {
			continue
		}
		if line.admin {
			out = append(out, line.method+" "+prefix+line.pattern)
		}
		if line.v1 {
			out = append(out, line.method+" "+v1Prefix+line.pattern)
		}
	}
	out = append(out, "GET "+v1Prefix, "GET "+openAPIYAMLPath, "GET "+openAPIJSONPath)
	for _, r := range []bearer.LoopbackRoute{bearer.RouteLogin, bearer.RouteLogout, bearer.RouteMe} {
		out = append(out, r.Method+" "+r.Pattern)
	}
	return out
}

// wrapped is h behind the measure when there is one.
func (h *Handler) wrapped(next http.Handler) http.Handler {
	return wrap(h.measure, next)
}

// gates is a line of the table behind the gate of each door it is mounted on, and inside each gate under the
// journal's recorder. A line both APIs have takes its own scope for a session's cookie — a member's session is
// the member's level on the base the route names, or the union of their grants where it names none; a line every
// session reaches takes none; a route of the whole installation takes the admin scope (route.sessionScope). A
// bearer takes the line's own scope on a line of the console and the admin scope on any other
// (route.bearerScope). Inside each stands the door of the plugins, then the door of the tool groups, the
// line's own.
func (h *Handler) gates(rt *route) (onAdmin, onAPI http.Handler) {
	if rt.open {
		return nil, h.wrapped(rt.h) // a line a provider calls stands behind no gate: the signature is the credential
	}
	held := h.pluginsDoor(rt.group, h.holding(rt.group, rt.h)) // a plugin that is off is asked before the group
	if rt.owners {
		held = h.owning(held) // who the caller is on the base is asked before the door of the groups
	}
	if rt.admin {
		gate := bearer.WrapAdminAs
		if rt.console {
			gate = bearer.WrapAdminEither // the line's own scope for a token, or the admin scope
		}
		onAdmin = gate(h.svc.Tokens(), h.svc.Console(), rt.bearerScope(), rt.sessionScope(), h.recorder(prefix, rt, held), h.log())
	}
	if rt.v1 {
		onAPI = bearer.Wrap(h.svc.Tokens(), rt.scope, throughV1(h.recorder(v1Prefix, rt, held)), h.log())
	}
	return onAdmin, onAPI
}

// holding is the door of the tool groups: the one for a bearer token and for a session, on /api/admin and on
// /api/v1. The line names its group, and the caller's groups — a token's own, a grant's on the base the route
// names — are held to it: a route of a group the caller does not hold answers 403 naming the group, as the
// scope's refusal names the scope. memory is never refused. An administrator's session has every group on every
// route. The door stands after the gate: the scope is asked first, then the group.
func (h *Handler) holding(group string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := adminToken(r)
		if tok != nil && tok.HasScope(store.ScopeAdmin) && bearer.SessionOf(r.Context()) != nil {
			next.ServeHTTP(w, r) // an administrator's session: every group, on every route
			return
		}
		if !h.svc.Console().HoldsGroup(tok, group) {
			httpx.WriteError(w, http.StatusForbidden, fmt.Sprintf("this caller (%s) has no %q tool group", tok.Name, group))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// recorder is one route's door and handler inside the gate, under the journal's recorder: a row names the
// method and the route's pattern as the table names it under the prefix. A route that keeps no row of its own
// is marked so before its handler runs; a route kept whatever a session's switch says tells the recorder so.
func (h *Handler) recorder(prefix string, rt *route, next http.Handler) http.Handler {
	rec := journaled(h.svc, routeName(prefix, rt), rt.bundleQuery, rt.keptRow, next.ServeHTTP)
	if rt.notJournaled {
		rec = notJournaled(rec)
	}
	return rec
}

// actorToken is the token under the name every write is audited and versioned with: "admin:<name>"
// through the admin API, "api:<name>" through /api/v1 — the route is named in the audit log,
// beside the token.
func actorToken(r *http.Request) *store.Token {
	tok := *adminToken(r)
	tok.Name = adminActor(r)
	return &tok
}

// entryCaller is what a task route of the admin API names as who is calling
// the entry itself — a claim is held from admin-api; the session and
// the machine stay unknown. The route puts it on the request's context.
func entryCaller() service.Caller {
	return service.Caller{Harness: "admin-api"}
}

// callerOf is the caller of a task route both APIs share: the one the request came through — http-api
// through /api/v1, the admin API's own otherwise.
func callerOf(r *http.Request) service.Caller {
	if viaV1(r) {
		return service.Caller{Harness: "http-api"}
	}
	return entryCaller()
}

// wholeInstallation writes the refusal for the routes that show every
// bundle's data when the admin token is restricted to some bundles.
func wholeInstallation(w http.ResponseWriter, r *http.Request) bool {
	if tok := adminToken(r); tok != nil && len(tok.BundleIDs) > 0 {
		httpx.WriteError(w, http.StatusForbidden, "this admin token is restricted to specific bundles; statistics, logs, tokens, the users and bundle creation need an unrestricted admin token")
		return false
	}
	return true
}

// existingBundle is the door's one read of a bundle a route names by its slug, before a write and at the
// door of an owner's line: the service's BundleForRow — the store's row under the token's restriction, never
// the listing. ErrNoBundle when there is no such bundle — the admin API creates none on first use — and the
// same for one outside a restricted token's list: 404 alike, so the token learns no slug it was not given.
// A read whose service method takes the token (GetFile) asks the restriction itself and has no call here.
func (h *Handler) existingBundle(r *http.Request, slug string) error {
	_, err := h.svc.BundleForRow(r.Context(), adminToken(r), slug)
	return err //nolint:wrapcheck // the service's refusal, answered as it came: respond maps it to its status, and its text is the detail
}

// adminToken is the token the request was authenticated with: it carries the
// admin scope, and its bundle restriction, when it has one, still applies.
func adminToken(r *http.Request) *store.Token {
	return bearer.From(r.Context())
}

// adminActor names the token in the audit log: the API the request came through, a colon, the token's
// name.
func adminActor(r *http.Request) string {
	door := "admin"
	if viaV1(r) {
		door = "api"
	}
	if tok := bearer.From(r.Context()); tok != nil {
		return door + ":" + tok.Name
	}
	return door
}

// respond writes the value or the error in its HTTP shape.
func respond(w http.ResponseWriter, v any, err error) {
	if err == nil {
		httpx.WriteJSON(w, http.StatusOK, v)
		return
	}
	httpx.WriteError(w, errorStatus(err), err.Error())
}

// errorStatus is the HTTP status of a service's error: ErrNoBundle and
// ErrNotFound 404, ErrForbidden 403, the invalid ones 400, the conflicts
// 409 — ErrLeaseHeld is a task write refused by another token's live lease —
// and 500 for one this package does not know, so add it here with the
// method: ErrInvalidVersion is an expected_version that makes no sense
// where it was given, ErrInvalidSection an edit that cannot be made,
// ErrTaskBody a section edit of a task, ErrInvalidReview a page of the review or a mark asked for what is not
// one, ErrInvalidUsageDays a number of days the
// usage route does not answer, ErrInvalidSort a listing by reads asked to be
// ordered by what is not one of its orders, or sent a cursor of another listing,
// ErrInvalidJournalKind a page of the journal asked for a kind that is neither a
// tool's nor a route's, ErrUnknownReview a review asked for a reason that is none of its; ErrSecrets — an import over HTTP whose archive holds a line that looks like a
// secret, refused before anything is stored; ErrPruneNeedsYes is not here: the import answers it 200 with
// its stats. ErrEnvAdmin — a hand's change to the administrator the environment names — is 403. The users'
// refusals: a login, a password, a role, a level or a tool group outside its grammar is 400; a login taken,
// the last admin and a user left with no base are 409; an unknown login is 404, as service.ErrNotFound.
// ErrInvalidMerge — a merge that cannot be made as it was asked — and ErrNotVerifiable — a confirmation whose
// frontmatter the guard cannot keep whole — are 400.
// ErrInvalidDepth — a bundle's tree asked for a depth that is not a number from 1 to 8 — is 400, as
// ErrInvalidLimit — a page of it asked over 500 rows.
// ErrSectionNotFound — a heading the body
// does not have — is 404, like a version that is no version. ErrSourcePath — an export of a bundle where a
// concept stands under files/<sha256>/ and a Document's source goes to files/<sha256>, refused before the
// archive's first byte — is 409: the bundle's state, not the request, is what stands in the way.
func errorStatus(err error) int {
	status := http.StatusInternalServerError
	if code, ok := httpx.StatusCodeOf(err); ok {
		status = code // 413 for an oversized body, 422 for a malformed one, 415 for another content type
	}
	var violated *store.UniqueViolationError
	switch {
	case errors.Is(err, service.ErrBlobTooLarge):
		// A file over CAPSA_FILE_MAX_MB: refused whole, and the detail says the size and the bound.
		status = http.StatusRequestEntityTooLarge
	case errors.Is(err, service.ErrNoBundle), errors.Is(err, service.ErrNotFound), errors.Is(err, service.ErrSectionNotFound):
		status = http.StatusNotFound
	case errors.Is(err, service.ErrForbidden), errors.Is(err, service.ErrEnvAdmin),
		errors.Is(err, service.ErrBelowOwner), errors.Is(err, service.ErrOwnersHand), errors.Is(err, service.ErrMemberIsAdmin),
		errors.Is(err, service.ErrWakeRefused): // a notification no connection's secret signed: nothing was read past the body, nothing changed
		status = http.StatusForbidden
	case errors.Is(err, service.ErrSecrets),
		errors.Is(err, service.ErrInvalidConcept), errors.Is(err, service.ErrInvalidPath),
		errors.Is(err, service.ErrInvalidScope), errors.Is(err, service.ErrInvalidQuery),
		errors.Is(err, service.ErrInvalidTask), errors.Is(err, service.ErrNotATask),
		errors.Is(err, service.ErrTaskNotReady),
		errors.Is(err, service.ErrBadTaskAssign), // a Task whose file carries its addressee in another form than one login
		errors.Is(err, service.ErrInvalidMode), errors.Is(err, service.ErrInvalidToolGroup), errors.Is(err, service.ErrInvalidTokenName),
		errors.Is(err, service.ErrInvalidVersion), errors.Is(err, service.ErrTaskBody),
		errors.Is(err, service.ErrInvalidSection), errors.Is(err, service.ErrInvalidStale), errors.Is(err, service.ErrInvalidTime), errors.Is(err, service.ErrInvalidUsageDays), errors.Is(err, service.ErrInvalidReview),
		errors.Is(err, service.ErrInvalidMissesDays),
		errors.Is(err, service.ErrInvalidWebhook), // an address under the rule of a webhook (service.validWebhook)
		errors.Is(err, service.ErrInvalidSort), errors.Is(err, service.ErrInvalidJournalKind), errors.Is(err, service.ErrUnknownReview),
		errors.Is(err, service.ErrInvalidMerge), errors.Is(err, service.ErrNotVerifiable),
		errors.Is(err, service.ErrInvalidDepth),      // a bundle's tree asked for a depth that is not a number from 1 to 8
		errors.Is(err, service.ErrInvalidLimit),      // a page of a bundle's tree asked over 500 rows
		errors.Is(err, service.ErrInvalidReadsBy),    // a page of a base's reads asked by a side that is not one of the two, or narrowed twice
		errors.Is(err, service.ErrInvalidEvalResult), // a page of a base's eval asked for a result that is not one of the five, or with a cursor of another page
		errors.Is(err, service.ErrFeedRefusal),       // a cursor the feed refuses: one that does not decode, beside since, or a bare number over several logs
		errors.Is(err, service.ErrBadLoginName), errors.Is(err, service.ErrBadPassword), errors.Is(err, service.ErrBadRole),
		errors.Is(err, service.ErrBadLevel), errors.Is(err, service.ErrBadToolGroup), errors.Is(err, service.ErrConfirmSlug),
		errors.Is(err, service.ErrUnknownPlugin),                                                                                        // a plugin named by an id no plugin has
		errors.Is(err, service.ErrInvalidConnection), errors.Is(err, source.ErrInvalidSecret), errors.Is(err, source.ErrInvalidOptions), // a connection's facts, its secret or its settings
		errors.Is(err, service.ErrEvalCaseNoBase): // a keep from a logged search that asked every base
		status = http.StatusBadRequest
	case errors.Is(err, source.ErrUnknownFile):
		// A file the source has no longer: as unknown, until the next pass marks it gone.
		status = http.StatusNotFound
	case errors.Is(err, source.ErrTooLarge):
		// A file over its connection's bound, said before a byte is stored.
		status = http.StatusRequestEntityTooLarge
	case errors.Is(err, source.ErrRefused), errors.Is(err, source.ErrCredential):
		// The provider did not answer a fetch, or refused the connection's credential: nothing was stored, and
		// the next ask comes again — the connection's own pass records the refusal.
		status = http.StatusServiceUnavailable
	case errors.Is(err, service.ErrExists), errors.Is(err, service.ErrTaskClaimed),
		errors.Is(err, service.ErrTaskNotClaimed), errors.Is(err, service.ErrLeaseExpired),
		errors.Is(err, service.ErrLeaseHeld), errors.Is(err, service.ErrVersionConflict),
		errors.Is(err, service.ErrLoginTaken), errors.Is(err, service.ErrLastAdmin), errors.Is(err, service.ErrUserNoBundle),
		errors.Is(err, service.ErrSourcePath),
		errors.Is(err, service.ErrPluginFixed): // CAPSA_PLUGINS names the plugins: the console cannot turn one
		status = http.StatusConflict
	case errors.As(err, &violated):
		// A unique index refused a value: known by the store's type, which names the index alone — the driver's
		// message, with the refused value in its detail, never leaves the store, so no words can be matched.
		status = http.StatusConflict
	case errors.Is(err, service.ErrBaseDatabase),
		errors.Is(err, service.ErrNoCreatedB), errors.Is(err, service.ErrNoTemplate):
		// A base in a database of its own whose database cannot be opened — its row stands; and one that cannot be
		// made, for a right the role lacks or the template missing: the server's state, not the token's rights.
		status = http.StatusServiceUnavailable
	}
	return status
}
