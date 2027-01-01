package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The matrix of rights (docs/roles.md) as a test. Every line of the table of routes is mounted again behind the
// gate of each door it is built on, with a stub in place of its handler: the status is the gate's alone. A
// fixed set of callers asks each, and each is answered what the matrix names — allowed is anything but 401,
// 403 and 404; a refusal is the one status the matrix gives. A route of the table with no line fails the test,
// so a route is ruled in the matrix the day it is added.
//
// A line of the console alone is behind the scope it names for a session and for a bearer alike, and a bearer
// with the admin scope reaches it as every route of the admin API; what a restricted bearer is answered on it
// is the handlers' own — a base not given is 404 — and the real handlers say it (TestAdminForeignBundleIsUnknown).

// matrixCallers is the fixed set of those who ask, in the order a line's answers are written: an admin's
// session; the sessions of a member who owns one base, writes in a second and reads a third — the route's
// {slug} is that base —; that owner asking for the reader's base, which they are not given; the session of a
// user whose grants are gone; and three tokens and no credential at all.
var matrixCallers = []string{"admin", "owner", "writer", "reader", "outside", "nogrant"}

// A class of route is what the six sessions are answered on the admin API, in the order of matrixCallers:
// 200 is allowed — the stub's answer; the test asks only that it is not 401, 403 or 404 — and a number is
// the refusal's status. The tokens are not written in a line: the gate holds a bearer to the admin scope on
// the admin API, and on /api/v1 — which reads no cookie — to the route's own scope, read or write, which an
// admin scope alone does not stand for; the test holds every line to that.
const (
	// allowed in a line: the stub's answer.
	allowed = "200"
	// theInstallation: a route of the installation — an admin's alone, a session's and a token's. The users'
	// six routes are of it: a member's session is refused by all six. A bearer restricted to some bases passes
	// the gate, which asks the scope alone: its 403 is the handler's door, and the real handlers say it
	// (TestTheMatrixOfRightsRefusesTheInstallationToARestrictedToken).
	theInstallation = "200 403 403 403 403 401"
	// anOwnersLine: a line of an owner of the base it names — the management of a base. An administrator's session
	// and an owner's reach it; a member at read or at write is refused by the door owning, naming the level; a
	// session given another base reads an unknown one there. A bearer goes by the admin scope alone (adminBearer).
	anOwnersLine = "200 200 403 403 404 401"
	// theConsole is a line of the console alone: behind the scope it names for a session and for a bearer
	// alike. At read it is aBaseAtRead for the sessions; at write, aBaseAtWrite. The line below says which.
	aConsoleRead  = aBaseAtRead
	aConsoleWrite = aBaseAtWrite
	// aBaseAtRead: read by every member given the base; one given another base reads an unknown one.
	aBaseAtRead = "200 200 200 200 404 401"
	// aBaseAtWrite: written by a member at write or owner; a reader is refused naming the scope. The console's
	// writes — the move, the edit and the reorder of a task — are of it too.
	aBaseAtWrite = "200 200 200 403 404 401"
	// theUnion: a route naming no base — the bases the member is given, at the union of their levels. The
	// console's search and pulse are of it: the answer is scoped by the session's bases. The journal is of it
	// too — a session reads the rows it may —, and a bearer reaches it by the admin scope alone (adminBearer).
	theUnion = "200 200 200 200 200 401"
	// anAdminOnABase: a route of the admin API alone that names a base — the review's mark, a document confirmed
	// current, two documents merged. An administrator's
	// session reaches it; a member at any level is refused by the gate; the session the base is not given is
	// answered as an unknown one; no credential is 401.
	anAdminOnABase = "200 403 403 403 404 401"
	// theTokens: a token route — reached by the session of every account, a reader's too, for who makes,
	// sees and revokes what is the service's to rule (TestTheTokensRowsOfTheMatrix); a session whose
	// grants are gone is closed out.
	theTokens = "200 200 200 200 200 401"
	// anOpenRoute: a line a provider calls — Dropbox's webhook, on /api/v1 alone: no bearer, no session's scope,
	// not loopback-only. Every session, every token and a caller with no credential are answered; the credential
	// is the signature the handler asks the service to verify, which the stub does not (TestDropboxWebhook).
	anOpenRoute = "200 200 200 200 200 200"
)

// matrixOf is the matrix as the test reads it: a route as the table has it — the method and the pattern — and
// its class. The two lines of /search share a key: /api/v1's reads no cookie, and its tokens are the gate's.
var matrixOf = map[string]string{
	"GET /bundles":                               theUnion,
	"POST /bundles":                              theInstallation,
	"DELETE /bundles/{slug}":                     anOwnersLine,
	"PATCH /bundles/{slug}":                      anOwnersLine,
	"GET /bundles/{slug}/members":                anOwnersLine,
	"PUT /bundles/{slug}/members/{login}":        anOwnersLine,
	"DELETE /bundles/{slug}/members/{login}":     anOwnersLine,
	"GET /bundles/{slug}/tokens":                 anOwnersLine,
	"POST /bundles/{slug}/import":                aBaseAtWrite,
	"GET /bundles/{slug}/export":                 aBaseAtRead,
	"GET /bundles/{slug}/concepts":               aBaseAtRead,
	"GET /bundles/{slug}/concepts/{path...}":     aBaseAtRead,
	"PUT /bundles/{slug}/concepts/{path...}":     aBaseAtWrite,
	"POST /bundles/{slug}/restore/{path...}":     aBaseAtWrite,
	"POST /bundles/{slug}/verify/{path...}":      anAdminOnABase,
	"POST /bundles/{slug}/merge/{path...}":       anAdminOnABase,
	"GET /bundles/{slug}/assets":                 anAdminOnABase,
	"GET /bundles/{slug}/tree":                   anAdminOnABase,
	"GET /bundles/{slug}/reads":                  anAdminOnABase,
	"GET /bundles/{slug}/eval":                   anAdminOnABase,
	"GET /bundles/{slug}/connections":            anAdminOnABase,
	"POST /bundles/{slug}/connections":           anAdminOnABase,
	"PATCH /bundles/{slug}/connections/{id}":     anAdminOnABase,
	"DELETE /bundles/{slug}/connections/{id}":    anAdminOnABase,
	"POST /bundles/{slug}/connections/{id}/sync": anAdminOnABase,
	"GET /hooks/dropbox":                         anOpenRoute,
	"POST /hooks/dropbox":                        anOpenRoute,
	"GET /bundles/{slug}/trash":                  aBaseAtRead,
	"PUT /bundles/{slug}/files/{path...}":        aBaseAtWrite,
	"POST /bundles/{slug}/files":                 aBaseAtWrite,
	"GET /bundles/{slug}/files/{sha256}":         aBaseAtRead,
	"GET /bundles/{slug}/assets/{path...}":       aBaseAtRead,
	"GET /bundles/{slug}/versions/{path...}":     aBaseAtRead,
	"GET /bundles/{slug}/version/{n}/{path...}":  aBaseAtRead,
	"GET /bundles/{slug}/succession/{path...}":   aBaseAtRead,
	"GET /bundles/{slug}/chunks/{path...}":       aBaseAtRead,
	"GET /bundles/{slug}/lease/{path...}":        aConsoleRead,
	"GET /bundles/{slug}/graph":                  aConsoleRead,
	"GET /pulse":                                 theUnion,
	"GET /pulse/freshness":                       theUnion,
	"GET /pulse/growth":                          theUnion,
	"GET /search":                                theUnion,
	"GET /status":                                theInstallation,
	"GET /usage":                                 theInstallation,
	"GET /update":                                theInstallation,
	"POST /update/check":                         theInstallation,
	"GET /bundles/{slug}/lint":                   aBaseAtRead,
	"POST /bundles/{slug}/lint/fix":              aBaseAtWrite,
	"GET /bundles/{slug}/hygiene":                aBaseAtRead,
	"GET /bundles/{slug}/hygiene/duplicates":     aBaseAtRead,
	"GET /bundles/{slug}/review":                 aBaseAtRead,
	"POST /bundles/{slug}/review/seen":           anAdminOnABase,
	"DELETE /bundles/{slug}/review/seen":         anAdminOnABase,
	"GET /bundles/{slug}/tasks":                  aBaseAtRead,
	"GET /bundles/{slug}/tasks/board":            aConsoleRead,
	"POST /bundles/{slug}/tasks/move":            aConsoleWrite,
	"GET /bundles/{slug}/tasks/edit":             aConsoleRead,
	"POST /bundles/{slug}/tasks/edit":            aConsoleWrite,
	"POST /bundles/{slug}/tasks":                 aBaseAtWrite,
	"POST /bundles/{slug}/tasks/claim":           aBaseAtWrite,
	"POST /bundles/{slug}/tasks/claim-next":      aBaseAtWrite,
	"POST /bundles/{slug}/tasks/renew":           aBaseAtWrite,
	"POST /bundles/{slug}/tasks/complete":        aBaseAtWrite,
	"POST /bundles/{slug}/tasks/fail":            aBaseAtWrite,
	"POST /bundles/{slug}/tasks/receipt":         aBaseAtWrite,
	"POST /bundles/{slug}/tasks/release":         aBaseAtWrite,
	"POST /bundles/{slug}/tasks/cancel":          aBaseAtWrite,
	"POST /bundles/{slug}/tasks/reopen":          aBaseAtWrite,
	"POST /bundles/{slug}/tasks/reorder":         aConsoleWrite,
	"GET /bundles/{slug}/tasks/notes":            aBaseAtRead,
	"POST /bundles/{slug}/tasks/notes":           aBaseAtWrite,
	"GET /tokens":                                theTokens,
	"POST /tokens":                               theTokens,
	"DELETE /tokens/{id}":                        theTokens,
	"PUT /tokens/{id}/webhook":                   theInstallation,
	"GET /users":                                 theInstallation,
	"POST /users":                                theInstallation,
	"PUT /users/{login}/password":                theInstallation,
	"PUT /users/{login}/role":                    theInstallation,
	"PUT /users/{login}/bundles":                 theInstallation,
	"PUT /users/{login}/disabled":                theInstallation,
	"GET /plugins":                               theInstallation,
	"PUT /plugins/{id}":                          theInstallation,
	"GET /stats":                                 theInstallation,
	"GET /recent":                                theInstallation,
	"GET /trends":                                theInstallation,
	"GET /queries":                               theInstallation,
	"GET /queries/{id}":                          theInstallation,
	"GET /queries/misses":                        theUnion,
	"GET /eval/cases":                            theInstallation,
	"POST /eval/cases":                           theInstallation,
	"DELETE /eval/cases/{id}":                    theInstallation,
	"GET /changes":                               theUnion,
	"GET /audit":                                 theInstallation,
	"GET /journal":                               theUnion,
	"PATCH /bundles/{slug}/concepts/{path...}":   aBaseAtWrite,
	"DELETE /bundles/{slug}/concepts/{path...}":  aBaseAtWrite,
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
		_, err := svc.Console().AddUserAs(t.Context(), actor, login, alicePassword, service.RoleUser, []string{slug + ":" + level})
		require.NoError(t, err)
		return signIn(t, h, login, peer)
	}
	owner := member("owner", "own", service.LevelOwner)
	gone := member("gone", "gon", service.LevelWrite)
	// The last base of a user deleted: the cascade takes the grant, and the session that stands is closed.
	require.NoError(t, svc.DeleteBundle(t.Context(), actor, "gon"))
	add(t, svc, userAlice)

	// A live token's name is its own, and the fixture's admin token is named admin.
	token := func(name string, scopes ...string) string {
		plaintext, _, err := svc.Tokens().CreateToken(t.Context(), "test", "matrix-"+name, scopes, nil)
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
	for _, fill := range [][2]string{{"{slug}", slug}, {"{path...}", "howto/x"}, {"{n}", "1"}, {"{id}", "1"}, {"{login}", "amy"}} {
		pattern = strings.ReplaceAll(pattern, fill[0], fill[1])
	}
	return pattern
}

// refusalDetail is the detail of a refusal, decoded — a scope it names stands in quotes of its own — and the
// body as it is when it is no JSON.
func refusalDetail(rec *httptest.ResponseRecorder) string {
	var body struct {
		Detail string `json:"detail"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		return rec.Body.String()
	}
	return body.Detail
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
	mountTable(mux, routes, h.gates, nil)

	asked := map[string]bool{}
	for i := range routes {
		rt := &routes[i]
		key := rt.method + " " + rt.pattern
		if rt.planned {
			continue // on no server: nobody asks it
		}
		asked[key] = true
		line, ruled := matrixOf[key]
		require.True(t, ruled, "%s has no line in the matrix (docs/roles.md)", key)
		want := strings.Fields(line)
		require.Len(t, want, len(matrixCallers), "%s: a line answers each of %v", key, matrixCallers)

		// The scope a session's cookie is held to on the admin API, as the gate reads it (route.sessionScope).
		sessionScope := rt.sessionScope()
		for i, c := range callers {
			path := matrixPath(rt.pattern, c.slug)
			if rt.admin {
				req := from(t, rt.method, prefix+path, "")
				if c.cookie != "" {
					carrying(req, c.cookie)
				}
				if c.bearer != "" {
					req.Header.Set("Authorization", "Bearer "+c.bearer)
				}
				rec := write(mux, req)
				status, detail := rec.Code, refusalDetail(rec)
				switch {
				case i < len(matrixCallers): // a session
					if want[i] == allowed {
						assert.NotContains(t, []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound}, status,
							"the %s's session on %s", c.name, key)
					} else {
						assert.Equal(t, want[i], strconv.Itoa(status), "the %s's session on %s: %s", c.name, key, detail)
					}
					if status == http.StatusForbidden {
						// A refusal names the scope the route needs, as a token's does — or, on an owner's line,
						// the level its door asks for.
						needed := sessionScope
						if rt.owners {
							needed = service.LevelOwner
						}
						assert.Contains(t, detail, `"`+needed+`"`, "the %s's session on %s", c.name, key)
					}
				case c.name == "none":
					assert.Equal(t, http.StatusUnauthorized, status, "no credential on %s", key)
				default: // a bearer on the admin API: the admin scope, or besides the line's own where it is the console's
					expected := http.StatusForbidden
					if c.name == "admintoken" || (rt.console && !rt.adminBearer && rt.scope == c.name) {
						expected = http.StatusOK
					}
					assert.Equal(t, expected, status, "the %s token on %s", c.name, key)
					if status == http.StatusForbidden {
						// A refusal names the scope the route needs of a bearer: the console's own, the admin scope elsewhere.
						assert.Contains(t, detail, `"`+rt.bearerScope()+`"`, "the %s token on %s", c.name, key)
					}
				}
			}
			if !rt.v1 {
				continue
			}
			// /api/v1 reads no cookie: a session is nobody here; a token is held to the route's own scope, and an
			// admin scope alone opens none of its routes.
			req := from(t, rt.method, v1Prefix+path, "")
			if c.cookie != "" {
				carrying(req, c.cookie)
			}
			if c.bearer != "" {
				req.Header.Set("Authorization", "Bearer "+c.bearer)
			}
			status := write(mux, req).Code
			expected := http.StatusUnauthorized
			if rt.open {
				expected = http.StatusOK // a line a provider calls: no gate stands, the stub answers every caller
			} else if i >= len(matrixCallers) && c.name != "none" {
				expected = http.StatusForbidden
				if rt.scope == c.name {
					expected = http.StatusOK
				}
			}
			assert.Equal(t, expected, status, "the %s on /api/v1 %s", c.name, key)
		}
	}
	for key := range matrixOf {
		assert.True(t, asked[key], "a line of the matrix names a route the table has not: %s", key)
	}
	assert.Len(t, matrixOf, len(asked), "every route of the table has its line, and no line is spare")
}

// The half of the installation's class the stubs cannot say (docs/roles.md): the gate holds a bearer to the
// admin scope alone, so a token restricted to some bases passes it, and whether it is answered is its
// handler's door (wholeInstallation). Every row of the class is asked again, as such a token, of the real
// handlers: each answers 403, before anything is read or written. The reviewed set's three rows are the
// exception by design — they ask nothing at the door and are scoped by the service, so a restricted bearer
// reads and keeps the cases of the bases it is given alone (eval_cases_test.go).
func TestTheMatrixOfRightsRefusesTheInstallationToARestrictedToken(t *testing.T) {
	svc, h, admin := adminAPI(t)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"`+slugOps+`"}`).status)
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)

	const reviewedSet = "/eval/cases" // the three rows the service scopes to the token's bases
	refused, scoped := 0, 0
	for _, rt := range (&Handler{}).routes() {
		key := rt.method + " " + rt.pattern
		if rt.planned || !rt.admin || matrixOf[key] != theInstallation {
			continue
		}
		if strings.HasPrefix(rt.pattern, reviewedSet) {
			scoped++
			continue
		}
		r := call(t, h, rt.method, prefix+matrixPath(rt.pattern, slugOps), restricted, "")
		assert.Equal(t, http.StatusForbidden, r.status, "%s to a token restricted to a base: %s", key, r.raw)
		refused++
	}
	assert.Equal(t, 3, scoped, "the reviewed set's rows alone are left to the service")
	assert.Positive(t, refused, "the class has rows its handlers' door refuses")
}

// The door of the tool groups (docs/roles.md): a caller whose groups leave `tasks` out — the grant of a
// session, the own groups of a token — is answered 403 on every route of that group, and what the matrix gives
// on every other. The table is walked as the matrix's test walks it, with a stub in place of every handler, so
// the status is the gate's and the door's alone.
func TestTheDoorOfToolGroups(t *testing.T) {
	svc, server, _ := adminAPI(t)
	h := NewHandler(svc)
	_ = newMatrixCallers(t, svc, server)
	const actor, peer = "cli:test", "127.0.0.2:4000"
	for _, slug := range []string{"door", "free"} {
		_, err := svc.CreateBundle(t.Context(), actor, slug, "", "")
		require.NoError(t, err)
	}
	// A member at write whose grant names the lint group alone on one base and every group on another.
	_, err := svc.Console().AddUserAs(t.Context(), actor, "notasks", alicePassword, service.RoleUser, []string{"door:write:lint", "free:write"})
	require.NoError(t, err)
	session := signIn(t, server, "notasks", peer)
	// A token with every scope that names the lint group alone: the same door, for a bearer.
	plaintext, _, err := svc.Tokens().CreateTokenWithGroups(t.Context(), actor, "door-lint",
		[]string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}, nil, []string{"lint"})
	require.NoError(t, err)

	routes := h.routes()
	stub := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	for i := range routes {
		routes[i].h = stub
	}
	mux := http.NewServeMux()
	mountTable(mux, routes, h.gates, nil)
	ask := func(method, path, cookie, token string) (int, string) {
		req := from(t, method, path, "")
		if cookie != "" {
			carrying(req, cookie)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := write(mux, req)
		return rec.Code, refusalDetail(rec)
	}
	// aWriter is what the matrix answers a member at write on a base they are given: allowed is the stub's.
	aWriter := func(key string) string { return strings.Fields(matrixOf[key])[2] }
	behind := func(status int, line string) bool {
		return line == allowed && !slices.Contains([]int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound}, status)
	}
	for _, rt := range routes {
		if rt.planned {
			continue
		}
		key := rt.method + " " + rt.pattern
		require.Contains(t, service.TokenGroups(), rt.group, "%s names a tool group the registry names", key)
		onDoor, onFree := matrixPath(rt.pattern, "door"), matrixPath(rt.pattern, "free")
		if rt.admin {
			line := aWriter(key)
			status, detail := ask(rt.method, prefix+onDoor, session, "")
			switch {
			case rt.group == plugin.GroupTasks:
				// A route of the group the grant leaves out: 403 — naming the group where the level lets them in.
				assert.Equal(t, http.StatusForbidden, status, "the session on %s, a route of the group left out: %s", key, detail)
				if line == allowed {
					assert.Contains(t, detail, `"tasks"`, "the session on %s: the refusal names the group", key)
				}
			case line == allowed:
				assert.True(t, behind(status, line), "the session on %s: %d %s", key, status, detail)
			default:
				assert.Equal(t, line, strconv.Itoa(status), "the session on %s: %s", key, detail)
			}
			// The same session on the base whose grant names every group: as the matrix says.
			status, detail = ask(rt.method, prefix+onFree, session, "")
			if line == allowed {
				assert.True(t, behind(status, line), "the session on the base of every group, %s: %d %s", key, status, detail)
			} else {
				assert.Equal(t, line, strconv.Itoa(status), "the session on the base of every group, %s: %s", key, detail)
			}
			// The token: the admin scope stands, and the door answers for the group.
			status, detail = ask(rt.method, prefix+onDoor, "", plaintext)
			if rt.group == plugin.GroupTasks {
				assert.Equal(t, http.StatusForbidden, status, "the token on %s: %s", key, detail)
				assert.Contains(t, detail, `"tasks"`, "the token on %s: the refusal names the group", key)
			} else {
				assert.Equal(t, http.StatusOK, status, "the token on %s: %s", key, detail)
			}
		}
		if rt.v1 {
			status, detail := ask(rt.method, v1Prefix+onDoor, "", plaintext)
			if rt.group == plugin.GroupTasks {
				assert.Equal(t, http.StatusForbidden, status, "the token on /api/v1 %s: %s", key, detail)
				assert.Contains(t, detail, `"tasks"`, "the token on /api/v1 %s: the refusal names the group", key)
			} else {
				assert.Equal(t, http.StatusOK, status, "the token on /api/v1 %s: %s", key, detail)
			}
		}
	}
}
