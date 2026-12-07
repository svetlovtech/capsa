package bearer

import "net/http"

// The routes that answer a loopback peer alone (journal 027; the acceptance
// test's finding P9). A ServeMux answers a request of a method a path is not
// registered for itself — 405 with Allow — before any handler runs, so
// LoopbackOnly on the route alone left it seen from outside: a peer that is
// not loopback learned that /api/admin/login exists. MountLoopbackOnly
// mounts, beside each route, a method-less twin of its pattern behind the
// same gate. The twin sees the other methods only — a pattern with a method
// is the more specific one — and answers from loopback what the server's mux
// answers for a wrong method, and from outside the mux's own not-found.

// LoopbackRoute is one route that answers a loopback peer alone: the one
// method it takes, and its pattern as the mux writes it, without the method.
type LoopbackRoute struct {
	Method  string
	Pattern string
}

// The five routes: the three of the console's login and the console itself.
// A sixth is a value here and a line in LoopbackRoutes, mounted through
// MountLoopbackOnly — gated on every method from the day it is added.
var (
	RouteLogin       = LoopbackRoute{http.MethodPost, "/api/admin/login"}
	RouteLogout      = LoopbackRoute{http.MethodPost, "/api/admin/logout"}
	RouteMe          = LoopbackRoute{http.MethodGet, "/api/admin/me"}
	RouteConsole     = LoopbackRoute{http.MethodGet, "/admin"}
	RouteConsoleTree = LoopbackRoute{http.MethodGet, "/admin/"}
)

// LoopbackRoutes lists the routes that answer a loopback peer alone: what the
// tests walk, every method against both peers.
func LoopbackRoutes() []LoopbackRoute {
	return []LoopbackRoute{RouteLogin, RouteLogout, RouteMe, RouteConsole, RouteConsoleTree}
}

// MountLoopbackOnly mounts one route that answers a loopback peer alone: its
// pattern under its method behind LoopbackOnly, and beside it the method-less
// twin of its pattern, behind LoopbackOnly too. A pattern with a method is
// the more specific one, so the twin sees the other methods alone. From
// loopback the twin answers as the server's mux does for a wrong method —
// 405 with the Allow a GET pattern gives a HEAD too — because the twin is a
// mux holding the route's pattern and nothing else; nothing of the route's
// runs behind it. From outside, LoopbackOnly answers the mux's own
// not-found before the twin is asked.
func MountLoopbackOnly(mux *http.ServeMux, route LoopbackRoute, h http.Handler) {
	mux.Handle(route.Method+" "+route.Pattern, LoopbackOnly(h))
	twin := http.NewServeMux()
	twin.Handle(route.Method+" "+route.Pattern, http.NotFoundHandler())
	mux.Handle(route.Pattern, LoopbackOnly(twin))
}
