package bearer

import (
	"log/slog"
	"net/http"
	"sync"
	"time"
)

// The routes that answer a loopback peer alone. A ServeMux answers a request of a method a path is not registered
// for itself (405 with Allow) before any handler runs, so the gate on the route alone left it seen from outside:
// MountLoopbackOnly mounts beside each route a method-less twin of its pattern, behind the same gate.

// LoopbackRoute is one route that answers a loopback peer alone: the method it takes, its pattern without the
// method, and Name, what the log calls it: a name, never a pattern.
type LoopbackRoute struct {
	Method  string
	Pattern string
	Name    string
}

var (
	RouteLogin       = LoopbackRoute{http.MethodPost, "/api/admin/login", "the login"}
	RouteLogout      = LoopbackRoute{http.MethodPost, "/api/admin/logout", "the logout"}
	RouteMe          = LoopbackRoute{http.MethodGet, "/api/admin/me", "the session"}
	RouteConsole     = LoopbackRoute{http.MethodGet, "/admin", "the console"}
	RouteConsoleTree = LoopbackRoute{http.MethodGet, "/admin/", "the console's files"}
	RouteRoot        = LoopbackRoute{http.MethodGet, "/", "the root"}
	RouteMetrics     = LoopbackRoute{http.MethodGet, "/metrics", "the metrics"}
)

// LoopbackRoutes lists the routes that answer a loopback peer alone: what the tests walk, every method against both peers.
func LoopbackRoutes() []LoopbackRoute {
	return []LoopbackRoute{RouteLogin, RouteLogout, RouteMe, RouteConsole, RouteConsoleTree, RouteRoot, RouteMetrics}
}

// Refusal is one request the loopback gate refused, as it tells the Observer: the peer's address and the route's name,
// identifiers only. ByHost is true when the peer was loopback and the request named another host; that name is never told.
type Refusal struct {
	Peer   string
	Route  string
	ByHost bool
}

// Observer is told of every refusal of a loopback-only gate; a nil Observer tells nothing.
type Observer func(Refusal)

// LoopbackHint is the clause that says why a peer is refused and what the way in is; it closes every line of a refusal,
// and the line the server writes at its start when it binds an address that is not loopback's.
const LoopbackHint = "a container's published port, or a proxy, makes this peer the gateway's address; " +
	"the console and the login answer a loopback peer under a loopback name in Host alone — docker-compose.host.yml, " +
	"or a proxy on the loopback that sends a loopback Host (localhost, 127.0.0.1 or ::1, with its port), is the way in"

// LoopbackHostHint is the clause that closes the line of a refusal by Host: a loopback peer's request was refused for the
// name it asked for, and a proxy on the loopback is to send a loopback Host.
const LoopbackHostHint = "the request reached capsa under another name — a name that resolves to loopback, or a proxy " +
	"that passes the browser's Host on; a proxy on the loopback must send a loopback Host: localhost, 127.0.0.1 or ::1, with its port"

// refusalMinute is how long after a line the next refusal is passed over.
const refusalMinute = time.Minute

// RefusalLog is the Observer a server gives its loopback gates. A refusal is one line at warn, identifiers only
// (the peer's address and the route's name) with the hint of its kind, LoopbackHint or LoopbackHostHint, and at most
// one line a minute for each kind of refusal, by the peer and by the name, so a stranger's probe cannot keep the
// line of a misread proxy unwritten: the next line of a kind says with `refusals` how many it stands for. A slot
// for each kind, on an injectable clock.
type RefusalLog struct {
	logger *slog.Logger
	now    func() time.Time
	mu     sync.Mutex
	// byPeer and byHost are the slots of the two kinds: when their last line was written (the zero time before the
	// first) and the refusals since it that wrote nothing.
	byPeer, byHost refusalSlot
}

// refusalSlot is one kind's place in the minute: its last line and the refusals since it that wrote nothing.
type refusalSlot struct {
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
	slot := &l.byPeer
	if r.ByHost {
		slot = &l.byHost
	}
	if !slot.last.IsZero() && now.Sub(slot.last) < refusalMinute {
		slot.passed++
		return
	}
	attrs := []any{"peer", r.Peer, "route", r.Route}
	if n := slot.passed + 1; n > 1 {
		attrs = append(attrs, "refusals", n)
	}
	message, hint := "capsa: a request for the console was refused: the peer is not loopback", LoopbackHint
	if r.ByHost {
		message, hint = "capsa: a request for the console was refused: the Host is not loopback's", LoopbackHostHint
	}
	l.logger.Warn(message, append(attrs, "hint", hint)...)
	slot.last, slot.passed = now, 0
}

// MountLoopbackOnly mounts one route that answers a loopback peer alone: its pattern under its method behind the
// gate, and beside it the method-less twin of its pattern, behind the gate too. A pattern with a method is the more
// specific one, so the twin sees the other methods alone: from loopback it answers as the server's mux does for a
// wrong method, and from outside the gate answers the mux's own not-found before the twin is asked and tells
// onRefusal. The root is mounted by the same rule and none of its patterns: `GET /` and a method-less pattern under
// it overlap with neither the more specific, and a mux refuses both, so the root is the one method-less `/`.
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

// exactRoot passes to next the root alone; another path is an unknown one, the mux's bare 404.
func exactRoot(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}
