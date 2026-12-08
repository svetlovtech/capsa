package bearer

import (
	"log/slog"
	"net/http"
	"sync"
	"time"
)

// The routes that answer a loopback peer alone. A ServeMux answers a request of a method a path is not
// registered for itself — 405 with Allow — before any handler runs, so
// LoopbackOnly on the route alone left it seen from outside: a peer that is
// not loopback learned that /api/admin/login exists. MountLoopbackOnly
// mounts, beside each route, a method-less twin of its pattern behind the
// same gate. The twin sees the other methods only — a pattern with a method
// is the more specific one — and answers from loopback what the server's mux
// answers for a wrong method, and from outside the mux's own not-found.

// LoopbackRoute is one route that answers a loopback peer alone: the one
// method it takes, its pattern as the mux writes it, without the method, and
// Name — what the log calls it: a name, never a pattern.
type LoopbackRoute struct {
	Method  string
	Pattern string
	Name    string
}

// The six routes: the three of the console's login, the console itself and
// the root, which leads to it. A seventh is a value here and a line in
// LoopbackRoutes, mounted through MountLoopbackOnly — gated on every method
// from the day it is added.
var (
	RouteLogin       = LoopbackRoute{http.MethodPost, "/api/admin/login", "the login"}
	RouteLogout      = LoopbackRoute{http.MethodPost, "/api/admin/logout", "the logout"}
	RouteMe          = LoopbackRoute{http.MethodGet, "/api/admin/me", "the session"}
	RouteConsole     = LoopbackRoute{http.MethodGet, "/admin", "the console"}
	RouteConsoleTree = LoopbackRoute{http.MethodGet, "/admin/", "the console's files"}
	RouteRoot        = LoopbackRoute{http.MethodGet, "/", "the root"}
)

// LoopbackRoutes lists the routes that answer a loopback peer alone: what the
// tests walk, every method against both peers.
func LoopbackRoutes() []LoopbackRoute {
	return []LoopbackRoute{RouteLogin, RouteLogout, RouteMe, RouteConsole, RouteConsoleTree, RouteRoot}
}

// Refusal is one request the loopback gate refused, as it tells the gate's
// Observer: the peer's address and the route's name — identifiers only.
// Never the path beyond the route's name, a query, a header or a body.
type Refusal struct {
	Peer  string
	Route string
}

// Observer is told of every refusal of a loopback-only gate. A nil Observer
// tells nothing.
type Observer func(Refusal)

// LoopbackHint is the clause that says why a peer is refused and what the
// way in is. It closes every line of a refusal (RefusalLog) and the line the
// server writes at its start when it binds an address that is not
// loopback's.
const LoopbackHint = "a container's published port, or a proxy, makes this peer the gateway's address; " +
	"the console and the login answer a loopback peer alone — docker-compose.host.yml, or a proxy on the loopback, is the way in"

// refusalMinute is how long after a line the next refusal is passed over.
const refusalMinute = time.Minute

// RefusalLog is the Observer a server gives its loopback gates. A refusal is
// one line at warn — the peer's address and the route's name, identifiers
// only: no path beyond the route, no query, no header, no body — with
// LoopbackHint. At most one line a minute, so a stranger's probe cannot fill
// the log: a refusal inside the minute of the last line writes nothing and
// is counted, and the next line says with `refusals` how many it stands for
// — itself and the ones passed over. One slot, on an injectable clock; no
// list of peers grows.
type RefusalLog struct {
	logger *slog.Logger
	now    func() time.Time
	mu     sync.Mutex
	// last is when the last line was written — zero before the first — and
	// passed the refusals since it that wrote nothing.
	last   time.Time
	passed int
}

// NewRefusalLog builds the observer over logger, on the system's clock.
func NewRefusalLog(logger *slog.Logger) *RefusalLog {
	return &RefusalLog{logger: logger, now: time.Now}
}

// See is the gate's Observer.
func (l *RefusalLog) See(r Refusal) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if !l.last.IsZero() && now.Sub(l.last) < refusalMinute {
		l.passed++
		return
	}
	attrs := []any{"peer", r.Peer, "route", r.Route}
	if n := l.passed + 1; n > 1 {
		attrs = append(attrs, "refusals", n)
	}
	l.logger.Warn("capsa: a request for the console was refused: the peer is not loopback", append(attrs, "hint", LoopbackHint)...)
	l.last, l.passed = now, 0
}

// MountLoopbackOnly mounts one route that answers a loopback peer alone: its
// pattern under its method behind the gate, and beside it the method-less
// twin of its pattern, behind the gate too. A pattern with a method is the
// more specific one, so the twin sees the other methods alone. From loopback
// the twin answers as the server's mux does for a wrong method — 405 with
// the Allow a GET pattern gives a HEAD too — because the twin is a mux
// holding the route's pattern and nothing else; nothing of the route's runs
// behind it. From outside, the gate answers the mux's own not-found before
// the twin is asked, and tells onRefusal — a nil one is told nothing — of
// the refusal.
//
// The root is mounted by the same rule and none of its patterns: `GET /`
// and a method-less pattern under it — `/admin/`, the twin of a route —
// overlap with neither the more specific, and a mux refuses both. So the
// root is the one method-less `/` that every path takes, answering for the
// root alone: its method and HEAD reach the handler through a mux that holds
// `GET /` (a wrong method keeps the 405, the Allow included), and another
// path is an unknown one — the mux's bare 404, and nobody's refusal.
func MountLoopbackOnly(mux *http.ServeMux, route LoopbackRoute, h http.Handler, onRefusal Observer) {
	if route.Pattern == "/" {
		alone := http.NewServeMux()
		alone.Handle(route.Method+" "+route.Pattern, h)
		mux.Handle(route.Pattern, exactRoot(refusedOutside(onRefusal, route.Name, alone)))
		return
	}
	mux.Handle(route.Method+" "+route.Pattern, refusedOutside(onRefusal, route.Name, h))
	twin := http.NewServeMux()
	twin.Handle(route.Method+" "+route.Pattern, http.NotFoundHandler())
	mux.Handle(route.Pattern, refusedOutside(onRefusal, route.Name, twin))
}

// exactRoot passes to next the root alone: `/` is every path's pattern too,
// and another path is an unknown one — the mux's bare 404.
func exactRoot(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}
