package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// openAs signs in with the password given, unlike signIn: the status of the login's route and the cookie's token.
func openAs(t *testing.T, h http.Handler, login, password, peer string) (status int, cookie string) {
	t.Helper()
	req := from(t, http.MethodPost, "/api/admin/login", `{"login":"`+login+`","password":"`+password+`"}`)
	req.RemoteAddr = peer
	rec := write(h, req)
	status = rec.Code
	if status == http.StatusNoContent {
		cookie = sessionCookie(t, rec).Value
	}
	return status, cookie
}

// threeOf is an answer's login, role and bases: what makes a user, without the stamp of their making.
func threeOf(m map[string]any) map[string]any {
	return map[string]any{"login": m["login"], "role": m["role"], "bases": m["bases"]}
}

// The six routes of the users are the command line's six calls over the admin API. An administrator's session
// lists, makes, changes and closes the users: each answer, each refusal — one status for one cause — and the
// command line's audit rows, under the actor admin:user:<login>. A member's session is 403 from all six, and so
// is a bearer without the admin scope, and a bearer of it restricted to a base. A password reaches no log line,
// no error and no answer.
func TestTheRoutesOfTheUsers(t *testing.T) {
	var logs bytes.Buffer
	st := teststore.Store(t)
	svc := service.New(st, nil, slog.New(slog.NewTextHandler(&logs, nil)), service.Config{})
	storesOf[svc] = st
	mux := http.NewServeMux()
	NewHandler(svc).Register(mux)
	add(t, svc, userAlice)
	for _, slug := range []string{"own", "two"} {
		_, err := svc.CreateBundle(t.Context(), "cli:test", slug, "", "")
		require.NoError(t, err)
	}
	const peer = "127.0.0.1:4000"
	h := http.Handler(mux)
	admin := signIn(t, mux, userAlice, peer)
	var answers []string
	as := func(method, path, body string) resp {
		r := get(t, h, carrying(from(t, method, path, body), admin))
		answers = append(answers, r.raw)
		return r
	}
	const users, second = "/api/admin/users", "a second password, longer"
	signInAs := func(login, password, peer string) int {
		status, _ := openAs(t, mux, login, password, peer)
		return status
	}
	rows := func() []map[string]any {
		r := as(http.MethodGet, users, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		list := r.obj()["users"].([]any)
		out := make([]map[string]any, 0, len(list))
		for _, one := range list {
			out = append(out, one.(map[string]any))
		}
		return out
	}

	// The list of an installation holds its administrator, without a hash.
	assert.Len(t, rows(), 1, "the administrator alone")

	// Making a user: 201, the user as stored — the login in lowercase, the bases in slug order, each with its
	// level and the groups it names.
	r := as(http.MethodPost, users, `{"login":"Amy","password":"`+alicePassword+`","role":"user","bundles":["own:write","two:read:lint"]}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	amy := map[string]any{"login": "amy", "role": service.RoleUser, "bases": []any{
		map[string]any{"slug": "own", "level": service.LevelWrite},
		map[string]any{"slug": "two", "level": service.LevelRead, "groups": []any{"lint"}},
	}}
	assert.Equal(t, amy, threeOf(r.obj()), r.raw)
	_, hashed := r.obj()["password_hash"]
	assert.False(t, hashed, "never a hash")

	// Every refusal writes nothing: one status for one cause, as the command line answers it.
	for _, c := range []struct {
		name, body string
		status     int
	}{
		{"a login taken", `{"login":"AMY","password":"` + second + `","role":"admin"}`, http.StatusConflict},
		{"a login outside the grammar", `{"login":"bad login!","password":"` + second + `","role":"admin"}`, http.StatusBadRequest},
		{"a password outside its bounds", `{"login":"bob","password":"short","role":"admin"}`, http.StatusBadRequest},
		{"a role outside the two", `{"login":"bob","password":"` + second + `","role":"root"}`, http.StatusBadRequest},
		{"a level outside the three", `{"login":"bob","password":"` + second + `","role":"user","bundles":["own:root"]}`, http.StatusBadRequest},
		{"a tool group outside the five", `{"login":"bob","password":"` + second + `","role":"user","bundles":["own:write:nope"]}`, http.StatusBadRequest},
		{"a slug that is no bundle", `{"login":"bob","password":"` + second + `","role":"user","bundles":["ghost:read"]}`, http.StatusNotFound},
		{"a user with no bundle", `{"login":"bob","password":"` + second + `","role":"user"}`, http.StatusConflict},
		{"a body that is no JSON", `{login: bob`, http.StatusUnprocessableEntity},
	} {
		assert.Equal(t, c.status, as(http.MethodPost, users, c.body).status, c.name)
		assert.Len(t, rows(), 2, "%s: nothing was written", c.name)
	}

	// A password replaced ends the user's sessions; the answer says how many and never the password.
	cookie := signIn(t, mux, "amy", "127.0.0.2:4000")
	r = as(http.MethodPut, users+"/Amy/password", `{"password":"`+second+`"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, map[string]any{"login": "amy", "password": "replaced", "sessions_ended": float64(1)}, r.obj())
	assert.Equal(t, http.StatusUnauthorized, get(t, h, carrying(from(t, http.MethodGet, "/api/admin/me", ""), cookie)).status, "the session ended")
	assert.Equal(t, http.StatusUnauthorized, signInAs("amy", alicePassword, "127.0.0.3"))
	assert.Equal(t, http.StatusNoContent, signInAs("amy", second, "127.0.0.3"), "the new password signs in")
	assert.Equal(t, http.StatusNotFound, as(http.MethodPut, users+"/nobody/password", `{"password":"`+second+`"}`).status, "an unknown login")
	assert.Equal(t, http.StatusBadRequest, as(http.MethodPut, users+"/amy/password", `{"password":"short"}`).status, "a password outside its bounds")

	// A role: set as asked; a user with no base is not made a user; the last admin is never demoted.
	require.Equal(t, http.StatusCreated, as(http.MethodPost, users, `{"login":"Root","password":"`+alicePassword+`","role":"admin"}`).status)
	assert.Equal(t, map[string]any{"login": "root", "role": service.RoleAdmin}, as(http.MethodPut, users+"/Root/role", `{"role":"admin"}`).obj())
	assert.Equal(t, http.StatusConflict, as(http.MethodPut, users+"/root/role", `{"role":"user"}`).status, "no base is given")
	assert.Equal(t, http.StatusBadRequest, as(http.MethodPut, users+"/amy/role", `{"role":"owner"}`).status, "a role outside the two")
	assert.Equal(t, http.StatusNotFound, as(http.MethodPut, users+"/nobody/role", `{"role":"user"}`).status)
	// A base given first, by the route of the bases: then the admin is made a user, and the last one stands.
	assert.Equal(t, http.StatusOK, as(http.MethodPut, users+"/root/bundles", `{"bundles":["own:read"]}`).status)
	assert.Equal(t, http.StatusOK, as(http.MethodPut, users+"/root/role", `{"role":"user"}`).status)
	assert.Equal(t, http.StatusConflict, as(http.MethodPut, users+"/alice/role", `{"role":"user"}`).status, "the last admin is not demoted")
	// Her door is not closed either: the last admin who can sign in stays able, and the answer's detail says why.
	r = as(http.MethodPut, users+"/alice/disabled", `{"disabled":true}`)
	assert.Equal(t, http.StatusConflict, r.status, "the last admin who can sign in is not disabled")
	assert.Contains(t, r.obj()["detail"], "not demoted or disabled")

	// The bases: the list replaces, answered as stored — in slug order, a bare slug at write; a live session sees
	// the change at its next request. An unknown slug, a level outside the three and a user left with no base are
	// refused before anything is written.
	status, cookie := openAs(t, mux, "amy", second, "127.0.0.6:4000")
	require.Equal(t, http.StatusNoContent, status)
	r = as(http.MethodPut, users+"/amy/bundles", `{"bundles":["two","own:read"]}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, map[string]any{"login": "amy", "bundles": []any{"own:read", "two:write"}}, r.obj())
	me := get(t, h, carrying(from(t, http.MethodGet, "/api/admin/me", ""), cookie))
	assert.Equal(t, []any{map[string]any{"slug": "own", "level": "read"}, map[string]any{"slug": "two", "level": "write"}}, me.obj()["bases"])
	for body, want := range map[string]int{
		`{"bundles":["ghost:read"]}`: http.StatusNotFound,
		`{"bundles":["own:root"]}`:   http.StatusBadRequest,
		`{"bundles":[]}`:             http.StatusConflict,
	} {
		assert.Equal(t, want, as(http.MethodPut, users+"/amy/bundles", body).status, body)
	}
	assert.Equal(t, http.StatusNotFound, as(http.MethodPut, users+"/nobody/bundles", `{"bundles":["own"]}`).status)
	assert.Equal(t, http.StatusOK, as(http.MethodPut, users+"/alice/bundles", `{"bundles":[]}`).status, "an admin's list may be emptied")

	// The door: closing it deletes the user's sessions in the same call and refuses their login; opening it lets
	// them in again, with nothing to end.
	r = as(http.MethodPut, users+"/amy/disabled", `{"disabled":true}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, map[string]any{"login": "amy", "disabled": true, "sessions_ended": float64(2)}, r.obj(), "the two sessions she opened")
	assert.Equal(t, http.StatusUnauthorized, get(t, h, carrying(from(t, http.MethodGet, "/api/admin/me", ""), cookie)).status)
	assert.Equal(t, http.StatusUnauthorized, signInAs("amy", second, "127.0.0.4"), "a disabled user is refused, never explained")
	assert.Equal(t, map[string]any{"login": "amy", "disabled": false}, as(http.MethodPut, users+"/amy/disabled", `{"disabled":false}`).obj())
	assert.Equal(t, http.StatusNoContent, signInAs("amy", second, "127.0.0.4"))
	assert.Equal(t, http.StatusNotFound, as(http.MethodPut, users+"/nobody/disabled", `{"disabled":true}`).status)

	// The list names the three, in login order, each with its role and its bases.
	listed := rows()
	require.Len(t, listed, 3)
	assert.Equal(t, []string{"alice", "amy", "root"}, []string{listed[0]["login"].(string), listed[1]["login"].(string), listed[2]["login"].(string)})
	assert.Equal(t, service.RoleUser, listed[2]["role"])
	assert.Equal(t, []any{}, listed[0]["bases"], "an administrator who holds no base")

	// A member's session is 403 from all six, naming the scope; so is a bearer without the admin scope, and a
	// bearer with it is answered — audited under the bearer's name.
	status, member := openAs(t, mux, "amy", second, "127.0.0.5:4000")
	require.Equal(t, http.StatusNoContent, status)
	robot, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "robot", []string{store.ScopeAdmin}, nil)
	require.NoError(t, err)
	reader, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	for _, c := range []struct {
		method, path, body string
	}{
		{http.MethodGet, users, ""},
		{http.MethodPost, users, `{"login":"Kim","password":"` + second + `","role":"admin"}`},
		{http.MethodPut, users + "/amy/password", `{"password":"` + second + `"}`},
		{http.MethodPut, users + "/amy/role", `{"role":"admin"}`},
		{http.MethodPut, users + "/amy/bundles", `{"bundles":["own"]}`},
		{http.MethodPut, users + "/amy/disabled", `{"disabled":true}`},
	} {
		refused := get(t, h, carrying(from(t, c.method, c.path, c.body), member))
		require.Equal(t, http.StatusForbidden, refused.status, "a member's session on %s %s: %s", c.method, c.path, refused.raw)
		assert.Contains(t, refused.obj()["detail"], `"admin"`, "the refusal names the scope")
		assert.Equal(t, http.StatusForbidden, call(t, h, c.method, c.path, reader, c.body).status, "a read token on %s %s", c.method, c.path)
		assert.Equal(t, http.StatusUnauthorized, call(t, h, c.method, c.path, "", c.body).status, "no credential on %s %s", c.method, c.path)
	}
	// An admin token restricted to a base is refused by all six, as by every route of the whole installation: it
	// lists no user, makes none and replaces no password — an administrator's the least, by which a login would
	// walk around the restriction. Each is 403 before anything is read or written.
	limited, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "limited", []string{store.ScopeAdmin}, []string{"own"})
	require.NoError(t, err)
	for _, c := range []struct{ method, path, body string }{
		{http.MethodGet, users, ""},
		{http.MethodPost, users, `{"login":"Kim","password":"` + second + `","role":"admin"}`},
		{http.MethodPut, users + "/alice/password", `{"password":"` + second + `"}`},
		{http.MethodPut, users + "/alice/role", `{"role":"user"}`},
		{http.MethodPut, users + "/alice/bundles", `{"bundles":["own:write"]}`},
		{http.MethodPut, users + "/alice/disabled", `{"disabled":true}`},
	} {
		refused := call(t, h, c.method, c.path, limited, c.body)
		assert.Equal(t, http.StatusForbidden, refused.status, "an admin token restricted to a base on %s %s: %s", c.method, c.path, refused.raw)
	}
	assert.Len(t, rows(), 3, "no user was made and none was changed")
	assert.Equal(t, service.RoleAdmin, rows()[0]["role"], "the administrator's role stands")
	assert.Equal(t, http.StatusNoContent, signInAs("alice", alicePassword, "127.0.0.7:4000"), "the administrator's password stands")
	require.Equal(t, http.StatusCreated, call(t, h, http.MethodPost, users, robot, `{"login":"Kim","password":"`+alicePassword+`","role":"admin"}`).status)
	assert.Len(t, rows(), 4)

	// The audit rows are the command line's, under the actor of the caller: a session by its login, a bearer by
	// its name. No row carries a password.
	entries, err := svc.RecentAudit(t.Context(), 200)
	require.NoError(t, err)
	seen := map[string]bool{}
	for _, e := range entries {
		seen[e.Actor+" "+e.Action] = true
		detail, err := json.Marshal(e.Detail)
		require.NoError(t, err)
		assert.NotContains(t, string(detail), second, "a password in the audit log")
		assert.NotContains(t, string(detail), alicePassword, "a password in the audit log")
	}
	for _, row := range []string{
		"admin:user:alice user.add", "admin:user:alice user.passwd", "admin:user:alice user.role", "admin:user:alice user.bundles",
		"admin:user:alice user.disable", "admin:user:alice user.enable", "admin:user:alice session.delete",
		"admin:robot user.add",
	} {
		assert.True(t, seen[row], "the audit row %s", row)
	}

	// A password reaches no log line and no answer.
	for _, secret := range []string{second, alicePassword} {
		assert.NotContains(t, logs.String(), secret)
		for _, answer := range answers {
			assert.NotContains(t, answer, secret)
		}
	}
}
