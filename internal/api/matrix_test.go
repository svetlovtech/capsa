package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The matrix of rights (docs/roles.md) as a test. Every line of the table of routes is mounted again behind the
// gate of each door it is built on, with a stub in place of its handler: the status is the gate's alone. A
// fixed set of callers asks each, and each is answered what the matrix names — allowed is anything but 401,
// 403 and 404; a refusal is the one status the matrix gives. A route of the table with no line fails the test,
// so a route is ruled in the matrix the day it is added.

// matrixCallers is the fixed set of those who ask, in the order a line's answers are written: an admin's
// session; the sessions of a member who owns one base, writes in a second and reads a third — the route's
// {slug} is that base —; that owner asking for the reader's base, which they are not given; the session of a
// user whose grants are gone; and three tokens and no credential at all.
var matrixCallers = []string{"admin", "owner", "writer", "reader", "outside", "nogrant"}

// A class of route is what the six sessions are answered on the admin API, in the order of matrixCallers:
// `ok` is allowed, a number is the refusal's status. The tokens are not written in a line: the gate holds a
// bearer to the admin scope on the admin API, and on /api/v1 — which reads no cookie — to the route's own
// scope, read or write, which an admin scope alone does not stand for; the test holds every line to that.
const (
	// theInstallation: a route of the installation — an admin's alone, a session's and a token's.
	theInstallation = "ok 403 403 403 403 401"
	// theInstallationOnABase: a route of a base that is an admin's today. A member's session is refused
	// whatever their level: the management of a base is not built. A base not given is as an unknown one.
	theInstallationOnABase = "ok 403 403 403 404 401"
	// aBaseAtRead: read by every member given the base; one given another base reads an unknown one.
	aBaseAtRead = "ok ok ok ok 404 401"
	// aBaseAtWrite: written by a member at write or owner; a reader is refused naming the scope.
	aBaseAtWrite = "ok ok ok 403 404 401"
	// theUnion: a route naming no base — the bases the member is given, at the union of their levels.
	theUnion = "ok ok ok ok ok 401"
)

// matrixOf is the matrix as the test reads it: a route as the table has it — the method and the pattern — and
// its class. The two lines of /search share a key: /api/v1's reads no cookie, and its tokens are the gate's.
var matrixOf = map[string]string{
	"GET /bundles":                              theUnion,
	"POST /bundles":                             theInstallation,
	"DELETE /bundles/{slug}":                    theInstallationOnABase,
	"GET /bundles/{slug}/concepts":              aBaseAtRead,
	"GET /bundles/{slug}/concepts/{path...}":    aBaseAtRead,
	"PUT /bundles/{slug}/concepts/{path...}":    aBaseAtWrite,
	"GET /bundles/{slug}/versions/{path...}":    aBaseAtRead,
	"GET /bundles/{slug}/version/{n}/{path...}": aBaseAtRead,
	"GET /bundles/{slug}/chunks/{path...}":      aBaseAtRead,
	"GET /bundles/{slug}/lease/{path...}":       theInstallationOnABase,
	"GET /bundles/{slug}/graph":                 theInstallationOnABase,
	"GET /pulse":                                theInstallation,
	"GET /search":                               theInstallation,
	"GET /status":                               theInstallation,
	"GET /usage":                                theInstallation,
	"GET /update":                               theInstallation,
	"POST /update/check":                        theInstallation,
	"GET /bundles/{slug}/lint":                  aBaseAtRead,
	"POST /bundles/{slug}/lint/fix":             aBaseAtWrite,
	"GET /bundles/{slug}/hygiene":               aBaseAtRead,
	"GET /bundles/{slug}/tasks":                 aBaseAtRead,
	"GET /bundles/{slug}/tasks/board":           theInstallationOnABase,
	"POST /bundles/{slug}/tasks/move":           theInstallationOnABase,
	"GET /bundles/{slug}/tasks/edit":            theInstallationOnABase,
	"POST /bundles/{slug}/tasks/edit":           theInstallationOnABase,
	"POST /bundles/{slug}/tasks":                aBaseAtWrite,
	"POST /bundles/{slug}/tasks/claim":          aBaseAtWrite,
	"POST /bundles/{slug}/tasks/claim-next":     aBaseAtWrite,
	"POST /bundles/{slug}/tasks/renew":          aBaseAtWrite,
	"POST /bundles/{slug}/tasks/complete":       aBaseAtWrite,
	"POST /bundles/{slug}/tasks/fail":           aBaseAtWrite,
	"POST /bundles/{slug}/tasks/release":        aBaseAtWrite,
	"POST /bundles/{slug}/tasks/cancel":         aBaseAtWrite,
	"POST /bundles/{slug}/tasks/reopen":         aBaseAtWrite,
	"POST /bundles/{slug}/tasks/reorder":        theInstallationOnABase,
	"GET /bundles/{slug}/tasks/notes":           aBaseAtRead,
	"POST /bundles/{slug}/tasks/notes":          aBaseAtWrite,
	"GET /tokens":                               theInstallation,
	"POST /tokens":                              theInstallation,
	"DELETE /tokens/{id}":                       theInstallation,
	"GET /stats":                                theInstallation,
	"GET /queries":                              theInstallation,
	"GET /queries/{id}":                         theInstallation,
	"GET /changes":                              theUnion,
	"GET /audit":                                theInstallation,
	"PATCH /bundles/{slug}/concepts/{path...}":  aBaseAtWrite,
	"DELETE /bundles/{slug}/concepts/{path...}": aBaseAtWrite,
}

// matrixCaller is one who asks: a session's cookie or a token, and the base a route's {slug} is to them.
type matrixCaller struct {
	name   string
	cookie string // a session's token; empty for a token
	bearer string // a token's plaintext; empty for a session and for no credential
	slug   string // a base they are given, or — to `outside` — one they are not
}

// newMatrixCallers makes the callers over one server: four bases — one owned, one written in, one read and
// one deleted under its member —, the sessions, and three unrestricted tokens.
func newMatrixCallers(t *testing.T, svc *service.Service, h http.Handler) []matrixCaller {
	t.Helper()
	const actor, peer = "cli:test", "127.0.0.1:4000"
	for _, slug := range []string{"own", "wri", "rea", "gon"} {
		_, err := svc.CreateBundle(t.Context(), actor, slug, "", "")
		require.NoError(t, err)
	}
	member := func(login, slug, level string) string {
		_, err := svc.AddUserAs(t.Context(), actor, login, alicePassword, service.RoleUser, []string{slug + ":" + level})
		require.NoError(t, err)
		return signIn(t, h, login, peer)
	}
	owner := member("owner", "own", service.LevelOwner)
	gone := member("gone", "gon", service.LevelWrite)
	// The last base of a user deleted: the cascade takes the grant, and the session that stands is closed.
	require.NoError(t, svc.DeleteBundle(t.Context(), actor, "gon"))
	add(t, svc, userAlice)

	token := func(name string, scopes ...string) string {
		plaintext, _, err := svc.CreateToken(t.Context(), "test", name, scopes, nil)
		require.NoError(t, err)
		return plaintext
	}
	return []matrixCaller{
		{"admin", signIn(t, h, userAlice, peer), "", "own"},
		{"owner", owner, "", "own"},
		{"writer", member("writer", "wri", service.LevelWrite), "", "wri"},
		{"reader", member("reader", "rea", service.LevelRead), "", "rea"},
		{"outside", owner, "", "rea"},
		{"nogrant", gone, "", "gon"},
		{"read", "", token("read", store.ScopeRead), "own"},
		{"write", "", token("write", store.ScopeWrite), "own"},
		{"admintoken", "", token("admin", store.ScopeAdmin), "own"},
		{"none", "", "", "own"},
	}
}

// matrixPath fills a pattern as a caller's request has it: their base, a concept's path, a version and an id.
func matrixPath(pattern, slug string) string {
	for _, fill := range [][2]string{{"{slug}", slug}, {"{path...}", "howto/x"}, {"{n}", "1"}, {"{id}", "1"}} {
		pattern = strings.ReplaceAll(pattern, fill[0], fill[1])
	}
	return pattern
}

func TestTheMatrixOfRights(t *testing.T) {
	svc, server, _ := adminAPI(t)
	h := NewHandler(svc)
	callers := newMatrixCallers(t, svc, server)

	// The table again, every handler a stub answering 200: a refusal is the gate's and nothing else's.
	routes := h.routes()
	stub := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	for i := range routes {
		routes[i].h = stub
	}
	mux := http.NewServeMux()
	mountTable(mux, routes, h.gates)

	asked := map[string]bool{}
	for _, rt := range routes {
		key := rt.method + " " + rt.pattern
		if rt.planned {
			continue // on no server: nobody asks it
		}
		asked[key] = true
		line, ruled := matrixOf[key]
		require.True(t, ruled, "%s has no line in the matrix (docs/roles.md)", key)
		want := strings.Fields(line)
		require.Len(t, want, len(matrixCallers), "%s: a line answers each of %v", key, matrixCallers)

		// The scope a session's cookie is held to on the admin API: the route's own where /api/v1 has it
		// too, the admin scope on a route of the admin API alone.
		sessionScope := store.ScopeAdmin
		if rt.v1 {
			sessionScope = rt.scope
		}
		for i, c := range callers {
			path := matrixPath(rt.pattern, c.slug)
			if rt.admin {
				req := from(t, rt.method, Prefix+path, "")
				if c.cookie != "" {
					carrying(req, c.cookie)
				}
				if c.bearer != "" {
					req.Header.Set("Authorization", "Bearer "+c.bearer)
				}
				rec := write(mux, req)
				status, detail := rec.Code, rec.Body.String()
				switch {
				case i < len(matrixCallers): // a session
					if want[i] == "ok" {
						assert.NotContains(t, []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound}, status,
							"the %s's session on %s %s", c.name, rt.method, key)
					} else {
						assert.Equal(t, want[i], status, "the %s's session on %s %s: %s", c.name, rt.method, key, detail)
					}
					if status == http.StatusForbidden {
						// A refusal names the scope the route needs, as a token's does.
						assert.Contains(t, detail, `"`+sessionScope+`"`, "the %s's session on %s %s", c.name, rt.method, key)
					}
				case c.name == "none":
					assert.Equal(t, http.StatusUnauthorized, status, "no credential on %s %s", rt.method, key)
				default: // a bearer on the admin API: the admin scope alone
					expected := http.StatusForbidden
					if c.name == "admintoken" {
						expected = http.StatusOK
					}
					assert.Equal(t, expected, status, "the %s token on %s %s", c.name, rt.method, key)
				}
			}
			if !rt.v1 {
				continue
			}
			// /api/v1 reads no cookie: a session is nobody here; a token is held to the route's own scope, and an
			// admin scope alone opens none of its routes.
			req := from(t, rt.method, V1Prefix+path, "")
			if c.cookie != "" {
				carrying(req, c.cookie)
			}
			if c.bearer != "" {
				req.Header.Set("Authorization", "Bearer "+c.bearer)
			}
			status := write(mux, req).Code
			expected := http.StatusUnauthorized
			if i >= len(matrixCallers) && c.name != "none" {
				expected = http.StatusForbidden
				if rt.scope == c.name {
					expected = http.StatusOK
				}
			}
			assert.Equal(t, expected, status, "the %s on /api/v1 %s %s", c.name, rt.method, key)
		}
	}
	for key := range matrixOf {
		assert.True(t, asked[key], "a line of the matrix names a route the table has not: %s", key)
	}
	assert.Len(t, matrixOf, len(asked), "every route of the table has its line, and no line is spare")
}
