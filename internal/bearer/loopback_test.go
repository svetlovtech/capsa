package bearer

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// everyMethod is what a peer sends at a hidden route: the six of the
// contract, and HEAD — which a GET pattern takes as its own.
var everyMethod = []string{
	http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
	http.MethodPatch, http.MethodDelete, http.MethodOptions,
}

// answer is what a peer reads of a response: the status, the headers and
// the body — everything but the date, which the recorder does not write.
type answer struct {
	code   int
	header http.Header
	body   string
}

// ask sends method to h for path, from peer, and returns what was answered.
func ask(h http.Handler, method, path, peer string) answer {
	req := httptest.NewRequest(method, path, http.NoBody)
	req.RemoteAddr = peer
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return answer{rec.Code, rec.Header().Clone(), rec.Body.String()}
}

// pathsOf is the paths a route covers: its pattern, and under a prefix one
// of its own — a file of the console.
func pathsOf(route LoopbackRoute) []string {
	if strings.HasSuffix(route.Pattern, "/") {
		return []string{route.Pattern, route.Pattern + "assets/app.js"}
	}
	return []string{route.Pattern}
}

// takes tells whether a route's pattern takes the method: its own, and HEAD
// for a GET one.
func takes(route LoopbackRoute, method string) bool {
	return method == route.Method || (route.Method == http.MethodGet && method == http.MethodHead)
}

// The gate before the method match (the acceptance test's finding P9): from
// a peer that is not loopback, every method on every loopback-only route
// answers what an unknown path answers — the status, the headers, the body
// — and nothing of the route's runs. Before the twin, GET /api/admin/login
// was the mux's own 405 with Allow: POST, naming the route.
func TestLoopbackRoutesAnswerAsAnUnknownPathFromOutside(t *testing.T) {
	mux := http.NewServeMux()
	reached := 0
	spy := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached++ })
	for _, route := range LoopbackRoutes() {
		MountLoopbackOnly(mux, route, spy)
	}
	const outside = "192.0.2.1:1234"
	for _, route := range LoopbackRoutes() {
		for _, method := range everyMethod {
			unknown := ask(mux, method, "/no-such-path", outside)
			require.Equal(t, http.StatusNotFound, unknown.code, method)
			for _, path := range pathsOf(route) {
				assert.Equal(t, unknown, ask(mux, method, path, outside), "%s %s", method, path)
			}
		}
	}
	assert.Zero(t, reached)
}

// From loopback nothing changes: the route's method reaches the handler —
// HEAD too, behind a GET one — and every other method keeps the mux's own
// 405, the Allow included, read from a mux that holds the route alone.
func TestLoopbackRoutesKeepTheMuxAnswersFromLoopback(t *testing.T) {
	const inside = "127.0.0.1:4000"
	for _, route := range LoopbackRoutes() {
		mux, alone := http.NewServeMux(), http.NewServeMux()
		reached := 0
		spy := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached++ })
		MountLoopbackOnly(mux, route, spy)
		alone.Handle(route.Method+" "+route.Pattern, spy)
		for _, method := range everyMethod {
			for _, path := range pathsOf(route) {
				before := reached
				got := ask(mux, method, path, inside)
				if takes(route, method) {
					assert.Equal(t, before+1, reached, "%s %s", method, path)
					continue
				}
				assert.Equal(t, before, reached, "%s %s reaches nothing", method, path)
				require.Equal(t, http.StatusMethodNotAllowed, got.code, "%s %s", method, path)
				assert.Equal(t, ask(alone, method, path, inside), got, "%s %s", method, path)
			}
		}
	}
}

// The list is the five routes the console is reached by: the three of its
// login and its two patterns. A sixth changes this count, and walks with
// the tests above.
func TestLoopbackRoutesAreTheConsolesFive(t *testing.T) {
	assert.Equal(t, []LoopbackRoute{
		{http.MethodPost, "/api/admin/login"},
		{http.MethodPost, "/api/admin/logout"},
		{http.MethodGet, "/api/admin/me"},
		{http.MethodGet, "/admin"},
		{http.MethodGet, "/admin/"},
	}, LoopbackRoutes())
}
