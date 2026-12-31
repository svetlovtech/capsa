package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// The lines of an owner of a base — the console's six on /api/admin and the journal — through the real routes,
// over the store on the test server: each answer, each refusal and each bound of the hand. An owner gives a
// member at read or at write and takes one off, one grant in one write; changes the record of their base and
// deletes it under the slug typed again; lists the tokens restricted to it and reads the rows of the journal
// it may read. A member below owner is 403 on the six and sees their own calls alone; a bearer reaches them by
// the admin scope. No answer, no log line and no audit row carries a password or a token's value.
func TestAnOwnerManagesTheirBaseOnTheAdminAPI(t *testing.T) {
	var logs bytes.Buffer
	st := teststore.Store(t)
	svc := service.New(st, nil, slog.New(slog.NewTextHandler(&logs, nil)), service.Config{})
	storesOf[svc] = st
	mux := http.NewServeMux()
	NewHandler(svc).Register(mux)
	h := http.Handler(mux)
	ctx := t.Context()
	add(t, svc, userAlice)
	for _, slug := range []string{"own", "two", "third", "four"} {
		_, err := svc.CreateBundle(ctx, "cli:test", slug, "The "+slug, "made for the test")
		require.NoError(t, err)
	}
	const peer, second = "127.0.0.1:4000", "a second password, longer"
	admin := signIn(t, mux, userAlice, peer)
	var answers []string
	as := func(cookie, method, path, body string) resp {
		r := get(t, h, carrying(from(t, method, path, body), cookie))
		answers = append(answers, r.raw)
		return r
	}
	bearerCall := func(jwt, method, path, body string) resp {
		r := call(t, h, method, path, jwt, body)
		answers = append(answers, r.raw)
		return r
	}
	// The users and their bases, through the administrator's route: an owner is an administrator's to make.
	for login, grants := range map[string]string{
		"ox":  `["own:owner","third:write"]`,
		"amy": `["own:write"]`,
		"kim": `["two:owner"]`,
		"pat": `["third:owner"]`,
	} {
		r := as(admin, http.MethodPost, "/api/admin/users", `{"login":"`+login+`","password":"`+second+`","role":"user","bundles":`+grants+`}`)
		require.Equal(t, http.StatusCreated, r.status, r.raw)
	}
	open := func(login, peer string) string {
		status, cookie := openAs(t, mux, login, second, peer)
		require.Equal(t, http.StatusNoContent, status)
		return cookie
	}
	ox := open("ox", "127.0.0.11:4000")
	amy := open("amy", "127.0.0.12:4000")
	kim := open("kim", "127.0.0.13:4000")
	pat := open("pat", "127.0.0.14:4000")
	mint := func(name string, scopes []string, slugs ...string) (string, string) {
		t.Helper()
		value, tok, err := svc.Tokens().CreateToken(ctx, nameTest, name, scopes, slugs)
		require.NoError(t, err)
		return value, tok.ID
	}
	writer, _ := mint("writer", []string{store.ScopeRead, store.ScopeWrite})
	reader, _ := mint("reader", []string{store.ScopeRead})
	robot, _ := mint("robot", []string{store.ScopeAdmin})
	secrets := make([]string, 0, 10)
	secrets = append(secrets, alicePassword, second, writer, reader, robot)
	const own, two, third, users = "/api/admin/bundles/own", "/api/admin/bundles/two", "/api/admin/bundles/third", "/api/admin/users"

	// The members of a base: every user given it, with the level and the tool groups of the grant, in login
	// order — to an owner, to an administrator's session and to a bearer of the admin scope alike.
	r := as(ox, http.MethodGet, own+"/members", "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, []string{"amy:write", "ox:owner"}, membersOf(t, r))
	_, hashed := r.obj()["password_hash"]
	assert.False(t, hashed, "never a hash")
	assert.Equal(t, []string{"amy:write", "ox:owner"}, membersOf(t, as(admin, http.MethodGet, own+"/members", "")))
	assert.Equal(t, []string{"amy:write", "ox:owner"}, membersOf(t, bearerCall(robot, http.MethodGet, own+"/members", "")))

	// A member is given through the base — one grant, one write: the answer is the member as stored, and a
	// live session reads the grant at its next request. A grant is changed the same way; the same grant again
	// changes nothing and writes no row.
	r = as(ox, http.MethodPut, own+"/members/kim", `{"level":"read"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	m := memberOf(t, r)
	assert.Equal(t, "kim:read", grantLine(m.Login, m.Level, m.Groups))
	assert.False(t, m.CreatedAt.IsZero(), "the stamp of the account")
	assert.Equal(t, []string{"own:read", "two:owner"}, grantsOf(t, as(kim, http.MethodGet, "/api/admin/me", "").obj()["bases"]))
	r = as(ox, http.MethodPut, own+"/members/kim", `{"level":"write","groups":["lint"]}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	m = memberOf(t, r)
	assert.Equal(t, "kim:write:lint", grantLine(m.Login, m.Level, m.Groups))
	assert.Equal(t, []string{"own:write:lint", "two:owner"}, grantsOf(t, as(kim, http.MethodGet, "/api/admin/me", "").obj()["bases"]),
		"at the next request of the same session")
	set := auditCount(t, svc, "admin:user:ox", "member.set")
	r = as(ox, http.MethodPut, own+"/members/kim", `{"level":"write","groups":["lint"]}`)
	assert.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, set, auditCount(t, svc, "admin:user:ox", "member.set"), "the same grant again writes no row")

	// Every refusal writes nothing: one status for one cause.
	for _, c := range []struct {
		name, path, body string
		status           int
	}{
		{"the level owner, an administrator's to give", own + "/members/kim", `{"level":"owner"}`, http.StatusForbidden},
		{"a level outside the three", own + "/members/kim", `{"level":"root"}`, http.StatusBadRequest},
		{"a tool group outside the catalog", own + "/members/kim", `{"level":"read","groups":["nope"]}`, http.StatusBadRequest},
		{"a login outside the grammar", own + "/members/bad%20login!", `{"level":"read"}`, http.StatusBadRequest},
		{"an unknown login", own + "/members/nobody", `{"level":"read"}`, http.StatusForbidden},
		{"a base that is no bundle", "/api/admin/bundles/ghost/members/kim", `{"level":"read"}`, http.StatusNotFound},
		{"a body that is no JSON", own + "/members/kim", `{level: read`, http.StatusUnprocessableEntity},
	} {
		assert.Equal(t, c.status, as(ox, http.MethodPut, c.path, c.body).status, c.name)
	}

	// The bounds of an owner's hand: no owner is made by it; no owner's grant is changed and no owner is taken
	// off — their own included; a member keeps at least one base, as the administrator's route answers; an
	// administrator's account is not made a member and is not taken off one.
	refused := as(ox, http.MethodPut, own+"/members/amy", `{"level":"owner"}`)
	require.Equal(t, http.StatusForbidden, refused.status, "an owner made by an owner's hand: %s", refused.raw)
	assert.Contains(t, refused.obj()["detail"], "owner")
	for _, c := range []struct {
		method, path, body string
		status             int
	}{
		{http.MethodPut, own + "/members/ox", `{"level":"write"}`, http.StatusForbidden},
		{http.MethodDelete, own + "/members/ox", "", http.StatusForbidden},
		{http.MethodDelete, own + "/members/amy", "", http.StatusConflict},
		{http.MethodPut, own + "/members/alice", `{"level":"read"}`, http.StatusForbidden},
		{http.MethodDelete, own + "/members/alice", "", http.StatusForbidden},
	} {
		refused = as(ox, c.method, c.path, c.body)
		assert.Equal(t, c.status, refused.status, "an owner's hand on %s %s: %s", c.method, c.path, refused.raw)
	}
	assert.Equal(t, []string{"amy:write", "kim:write:lint", "ox:owner"}, membersOf(t, as(ox, http.MethodGet, own+"/members", "")), "nothing was written")
	assert.Equal(t, []string{"own:write"}, basesOf(t, as(admin, http.MethodGet, users, ""), "amy"))

	// The door of the six lines: a member at read or at write is 403, naming the level; a session given
	// nothing of the base is 404, as for an unknown one; a bearer of read or of write is 403, and no
	// credential is 401.
	for _, c := range []struct{ method, path, body string }{
		{http.MethodGet, own + "/members", ""},
		{http.MethodPut, own + "/members/kim", `{"level":"read"}`},
		{http.MethodDelete, own + "/members/kim", ""},
		{http.MethodPatch, own, `{"title":"not theirs"}`},
		{http.MethodDelete, own + "?confirm=own", ""},
		{http.MethodGet, own + "/tokens", ""},
	} {
		refused = as(amy, c.method, c.path, c.body)
		require.Equal(t, http.StatusForbidden, refused.status, "a member's session on %s %s: %s", c.method, c.path, refused.raw)
		assert.Contains(t, refused.obj()["detail"], `"owner"`, "the refusal names the level")
		assert.Equal(t, http.StatusNotFound, as(pat, c.method, c.path, c.body).status, "a session given nothing of the base on %s %s", c.method, c.path)
		assert.Equal(t, http.StatusForbidden, bearerCall(writer, c.method, c.path, c.body).status, "a write token on %s %s", c.method, c.path)
		assert.Equal(t, http.StatusUnauthorized, call(t, h, c.method, c.path, "", c.body).status, "no credential on %s %s", c.method, c.path)
	}
	assert.Equal(t, []string{"amy:write", "kim:write:lint", "ox:owner"}, membersOf(t, as(ox, http.MethodGet, own+"/members", "")), "nothing was written")

	// A bearer of the admin scope goes through as an administrator does.
	r = bearerCall(robot, http.MethodPut, own+"/members/kim", `{"level":"write"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	m = memberOf(t, r)
	assert.Equal(t, "kim:write", grantLine(m.Login, m.Level, m.Groups))
	assert.Equal(t, []string{"amy:write", "kim:write", "ox:owner"}, membersOf(t, bearerCall(robot, http.MethodGet, own+"/members", "")))

	// The record: the title and the description as given, each left as it stands where absent; an empty title
	// is the slug, as on a creation; the slug is the record's key and never changes. The same record again
	// writes no row.
	r = as(ox, http.MethodPatch, own, `{"title":"Renamed"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, map[string]any{"slug": "own", "title": "Renamed", "description": "made for the test"}, r.obj())
	assert.Equal(t, map[string]any{"slug": "own", "title": "Renamed", "description": "told again"}, as(ox, http.MethodPatch, own, `{"description":"told again"}`).obj())
	assert.Equal(t, "own", as(ox, http.MethodPatch, own, `{"title":""}`).obj()["title"], "an empty title is the slug")
	changed := auditCount(t, svc, "admin:user:ox", "bundle.update")
	r = as(ox, http.MethodPatch, own, `{"title":"Renamed","description":"told again"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, changed+1, auditCount(t, svc, "admin:user:ox", "bundle.update"))
	r = as(ox, http.MethodPatch, own, `{"title":"Renamed","description":"told again"}`)
	assert.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, changed+1, auditCount(t, svc, "admin:user:ox", "bundle.update"), "the same record again writes no row")

	// The tokens of a base: the live tokens restricted to it alone, in name order, as GET /tokens shows a
	// token. A token of two bases, the installation's, one of another base and a revoked one are not of it.
	a2, _ := mint("a-for-two", []string{store.ScopeRead}, "two")
	b2, _ := mint("b-for-two", []string{store.ScopeWrite}, "two")
	_, gone := mint("c-revoked", []string{store.ScopeRead}, "two")
	d2, _ := mint("d-of-two-bases", []string{store.ScopeRead}, "two", "own")
	e2, _ := mint("e-of-the-installation", []string{store.ScopeRead})
	f2, _ := mint("f-of-another-base", []string{store.ScopeRead}, "own")
	require.NoError(t, svc.Tokens().RevokeToken(ctx, nameTest, gone))
	secrets = append(secrets, a2, b2, d2, e2, f2)
	r = as(kim, http.MethodGet, two+"/tokens", "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, []string{"a-for-two", "b-for-two"}, tokenNames(t, r))
	assert.Equal(t, []string{"f-of-another-base"}, tokenNames(t, as(ox, http.MethodGet, own+"/tokens", "")))
	assert.Equal(t, []string{}, tokenNames(t, bearerCall(robot, http.MethodGet, third+"/tokens", "")))

	// The journal: a session answers the rows it may read. A call on a base is a row of that base.
	for _, c := range []struct {
		cookie, slug string
	}{{amy, "own"}, {kim, "two"}, {pat, "third"}, {ox, "third"}} {
		require.Equal(t, http.StatusOK, as(c.cookie, http.MethodGet, "/api/admin/bundles/"+c.slug+"/concepts", "").status)
	}
	const journal = "/api/admin/journal?since=0&limit=1000"
	seen := journalRows(t, as(ox, http.MethodGet, journal, ""))
	assert.Positive(t, seen["admin:user:amy own"], "an owner sees a member's row on their base")
	assert.Zero(t, seen["admin:user:kim two"], "and none of a base they do not own")
	assert.Zero(t, seen["admin:user:pat third"], "a base given below owner keeps the others' rows from them")
	seen = journalRows(t, as(amy, http.MethodGet, journal, ""))
	assert.Positive(t, seen["admin:user:amy own"], "a member sees their own calls")
	assert.Zero(t, seen["admin:user:ox own"], "and none of the owner's")
	assert.Zero(t, seen["admin:user:kim two"], "and none of another base")
	assert.Equal(t, http.StatusNotFound, as(ox, http.MethodGet, journal+"&bundle=two", "").status, "a base not given")
	seen = journalRows(t, as(ox, http.MethodGet, journal+"&bundle=third", ""))
	assert.Positive(t, seen["admin:user:ox third"], "narrowed to a base given: their own rows on it")
	assert.Zero(t, seen["admin:user:pat third"], "and nobody else's below owner")
	seen = journalRows(t, as(admin, http.MethodGet, journal, ""))
	assert.Positive(t, seen["admin:user:amy own"], "an administrator's session reads every row")
	assert.Positive(t, seen["admin:user:kim two"])
	seen = journalRows(t, bearerCall(robot, http.MethodGet, journal, ""))
	assert.Positive(t, seen["admin:user:amy own"], "a bearer of the admin scope reads every row")
	assert.Positive(t, seen["admin:user:kim two"])
	refused = bearerCall(reader, http.MethodGet, journal, "")
	assert.Equal(t, http.StatusForbidden, refused.status, "a bearer of read: %s", refused.raw)

	// A grant written through one base leaves the user's other bases as they were: the administrator's route
	// and the owner's on one user, one after another.
	assert.Equal(t, http.StatusOK, as(admin, http.MethodPut, users+"/amy/bundles", `{"bundles":["own:write","two:read"]}`).status)
	assert.Equal(t, []string{"own:write", "two:read"}, basesOf(t, as(admin, http.MethodGet, users, ""), "amy"))
	assert.Equal(t, http.StatusOK, as(ox, http.MethodPut, own+"/members/amy", `{"level":"read"}`).status)
	assert.Equal(t, []string{"own:read", "two:read"}, basesOf(t, as(admin, http.MethodGet, users, ""), "amy"))
	assert.Equal(t, http.StatusOK, as(admin, http.MethodPut, users+"/amy/bundles", `{"bundles":["own:read","two:write"]}`).status)
	assert.Equal(t, http.StatusOK, as(ox, http.MethodPut, own+"/members/amy", `{"level":"write","groups":["lint"]}`).status)
	assert.Equal(t, []string{"own:write:lint", "two:write"}, basesOf(t, as(admin, http.MethodGet, users, ""), "amy"))

	// A member is taken off the base, one write: their other bases stand, a live session reads it at the next
	// request, and a user who is not given the base is no error and no row.
	removed := auditCount(t, svc, "admin:user:ox", "member.remove")
	r = as(ox, http.MethodDelete, own+"/members/amy", "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, map[string]any{"login": "amy", "removed": "own"}, r.obj())
	assert.Equal(t, removed+1, auditCount(t, svc, "admin:user:ox", "member.remove"))
	assert.Equal(t, []string{"two:write"}, grantsOf(t, as(amy, http.MethodGet, "/api/admin/me", "").obj()["bases"]))
	assert.Equal(t, http.StatusOK, as(ox, http.MethodDelete, own+"/members/amy", "").status)
	assert.Equal(t, removed+1, auditCount(t, svc, "admin:user:ox", "member.remove"), "a user not given the base: no row")
	assert.Equal(t, http.StatusOK, as(ox, http.MethodPut, own+"/members/amy", `{"level":"write"}`).status, "given again")

	// Another owner: the administrator makes one; an owner's hand neither moves nor takes off another owner,
	// and the administrator's does both.
	assert.Equal(t, http.StatusOK, as(admin, http.MethodPut, users+"/kim/bundles", `{"bundles":["own:owner","two:owner"]}`).status)
	assert.Equal(t, []string{"own:owner", "two:owner"}, basesOf(t, as(admin, http.MethodGet, users, ""), "kim"))
	for _, c := range []struct{ method, path, body string }{
		{http.MethodPut, own + "/members/kim", `{"level":"read"}`},
		{http.MethodDelete, own + "/members/kim", ""},
	} {
		refused = as(ox, c.method, c.path, c.body)
		assert.Equal(t, http.StatusForbidden, refused.status, "another owner's grant under an owner's hand: %s", refused.raw)
	}
	assert.Equal(t, []string{"amy:write", "kim:owner", "ox:owner"}, membersOf(t, as(ox, http.MethodGet, own+"/members", "")))
	r = as(admin, http.MethodPut, own+"/members/kim", `{"level":"read"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	m = memberOf(t, r)
	assert.Equal(t, "kim:read", grantLine(m.Login, m.Level, m.Groups))
	taken := auditCount(t, svc, "admin:user:alice", "member.remove")
	assert.Equal(t, http.StatusOK, as(admin, http.MethodDelete, own+"/members/kim", "").status)
	assert.Equal(t, taken+1, auditCount(t, svc, "admin:user:alice", "member.remove"))
	assert.Equal(t, []string{"amy:write", "ox:owner"}, membersOf(t, as(admin, http.MethodGet, own+"/members", "")))

	// A member keeps at least one base under an administrator's hand too: the owner of one base alone is not
	// taken off it. Given a second, the last owner of the first is an administrator's to take off — never an
	// owner's own hand —, and the session of the one taken off is given nothing of it at the next request.
	assert.Equal(t, http.StatusForbidden, as(pat, http.MethodDelete, third+"/members/pat", "").status)
	assert.Equal(t, http.StatusConflict, as(admin, http.MethodDelete, third+"/members/pat", "").status, "the base is the member's last one")
	assert.Equal(t, http.StatusOK, as(admin, http.MethodPut, users+"/pat/bundles", `{"bundles":["third:owner","two:read"]}`).status)
	assert.Equal(t, http.StatusOK, as(admin, http.MethodDelete, third+"/members/pat", "").status)
	assert.Equal(t, []string{"ox:write"}, membersOf(t, as(admin, http.MethodGet, third+"/members", "")))
	assert.Equal(t, http.StatusNotFound, as(pat, http.MethodGet, third+"/members", "").status)

	// The deletion: an owner's hand takes the base's slug typed again, exactly as the route names it — without
	// it, or with another value, 400 naming what the route wants, and the base stands; a member who is not an
	// owner is 403; an administrator deletes as today, with it or without it.
	for _, query := range []string{"", "?confirm=two"} {
		refused = as(ox, http.MethodDelete, own, query)
		require.Equal(t, http.StatusBadRequest, refused.status, "an owner without the slug typed: %s", refused.raw)
		assert.Contains(t, refused.obj()["detail"], "confirm", "the refusal names what the route wants")
	}
	assert.Equal(t, []string{"amy:write", "ox:owner"}, membersOf(t, as(admin, http.MethodGet, own+"/members", "")), "nothing was deleted")
	refused = as(amy, http.MethodDelete, own+"?confirm=own", "")
	assert.Equal(t, http.StatusForbidden, refused.status, "a member who is not an owner: %s", refused.raw)
	r = as(ox, http.MethodDelete, own+"?confirm=own", "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, map[string]any{"deleted": "own"}, r.obj())
	assert.Equal(t, http.StatusNotFound, as(ox, http.MethodGet, own+"/members", "").status, "the base is gone")
	assert.Equal(t, http.StatusNotFound, as(admin, http.MethodGet, own+"/members", "").status)
	for _, c := range []struct{ path, deleted string }{{third + "?confirm=third", "third"}, {"/api/admin/bundles/four", "four"}} {
		r = as(admin, http.MethodDelete, c.path, "")
		assert.Equal(t, http.StatusOK, r.status, r.raw)
		assert.Equal(t, map[string]any{"deleted": c.deleted}, r.obj())
	}

	// The audit rows stand under the actor of the caller — a session by its login, a bearer by its name — and
	// carry identifiers alone: the base and the user. No password and no token's value reaches a row, a log
	// line or an answer.
	entries, err := svc.RecentAudit(ctx, 1000)
	require.NoError(t, err)
	acted := map[string]bool{}
	for _, e := range entries {
		acted[e.Actor+" "+e.Action] = true
		assert.NotContains(t, string(e.Detail), second, "a password in the audit log")
		if e.Actor == "admin:user:ox" {
			var detail map[string]any
			require.NoError(t, json.Unmarshal(e.Detail, &detail), "the row's detail")
			switch e.Action {
			case "bundle.update":
				assert.Equal(t, "own", detail["slug"], "the row names the base")
			case "member.set":
				assert.Equal(t, "own", detail["slug"])
				assert.Contains(t, []string{"amy", "kim"}, detail["login"], "and the user")
			}
		}
	}
	for _, row := range []string{
		"admin:user:ox member.set", "admin:user:ox member.remove", "admin:user:ox bundle.update", "admin:user:ox bundle.delete",
		"admin:user:alice member.remove", "admin:user:alice bundle.delete", "admin:robot member.set",
	} {
		assert.True(t, acted[row], "the audit row %s", row)
	}
	for _, secret := range secrets {
		assert.NotContains(t, logs.String(), secret, "a secret in a log line")
		for _, answer := range answers {
			assert.NotContains(t, answer, secret, "a secret in an answer")
		}
	}
}

// An owner's lines learn no account beyond the members of their base: an unknown login and an
// administrator's account answer one refusal on the member's write and on a token made for an account —
// one status, one detail, the login in neither text — while a member's login answers as itself. An
// administrator's own hand keeps the answers as they are: an unknown login is 404, an administrator's
// account named.
func TestAnOwnersLinesLearnNoAccountsBeyondTheirBase(t *testing.T) {
	var logs bytes.Buffer
	st := teststore.Store(t)
	svc := service.New(st, nil, slog.New(slog.NewTextHandler(&logs, nil)), service.Config{})
	storesOf[svc] = st
	mux := http.NewServeMux()
	NewHandler(svc).Register(mux)
	h := http.Handler(mux)
	add(t, svc, userAlice)
	_, err := svc.CreateBundle(t.Context(), "cli:test", "own", "", "")
	require.NoError(t, err)
	_, err = svc.Console().AddUserAs(t.Context(), "cli:test", "ox", alicePassword, service.RoleUser, []string{"own:owner"})
	require.NoError(t, err)
	_, err = svc.Console().AddUserAs(t.Context(), "cli:test", "amy", alicePassword, service.RoleUser, []string{"own:write"})
	require.NoError(t, err)
	ox := signIn(t, mux, "ox", "127.0.0.11:4000")
	admin := signIn(t, mux, userAlice, "127.0.0.12:4000")
	as := func(cookie, method, path, body string) resp {
		return get(t, h, carrying(from(t, method, path, body), cookie))
	}
	putMember := func(login string) resp {
		return as(ox, http.MethodPut, "/api/admin/bundles/own/members/"+login, `{"level":"read"}`)
	}
	mintFor := func(login, name string) resp {
		return as(ox, http.MethodPost, "/api/admin/tokens", `{"for":"`+login+`","name":"`+name+`"}`)
	}

	unknown, admins := putMember("nobody"), putMember(userAlice)
	require.Equal(t, http.StatusForbidden, unknown.status, unknown.raw)
	require.Equal(t, unknown.status, admins.status, admins.raw)
	require.Equal(t, unknown.body, admins.body, "one refusal for the two: no account told apart")
	assert.NotContains(t, unknown.raw, "nobody")
	assert.NotContains(t, admins.raw, userAlice)

	unknownT, adminsT := mintFor("nobody", "probe-unknown"), mintFor(userAlice, "probe-admin")
	require.Equal(t, http.StatusForbidden, unknownT.status, unknownT.raw)
	require.Equal(t, unknownT.status, adminsT.status, adminsT.raw)
	require.Equal(t, unknownT.body, adminsT.body, "one refusal for the two: no account told apart")
	assert.NotContains(t, unknownT.raw, "nobody")
	assert.NotContains(t, adminsT.raw, userAlice)

	// A member's login answers as itself: the grant is written, a token is made for the member.
	assert.Equal(t, http.StatusOK, putMember("amy").status)
	r := as(ox, http.MethodPost, "/api/admin/tokens", `{"for":"amy","name":"for-amy","bundles":["own"]}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	assert.Equal(t, "amy", r.obj()["user_login"])

	// An administrator's own hand keeps the answers as they are.
	assert.Equal(t, http.StatusNotFound, as(admin, http.MethodPut, "/api/admin/bundles/own/members/nobody", `{"level":"read"}`).status)
	refused := as(admin, http.MethodPut, "/api/admin/bundles/own/members/"+userAlice, `{"level":"read"}`)
	assert.Equal(t, http.StatusForbidden, refused.status)
	assert.Contains(t, refused.raw, userAlice, "an administrator's refusal names the account")
	assert.Equal(t, http.StatusNotFound, as(admin, http.MethodPost, "/api/admin/tokens", `{"for":"nobody","name":"admins-probe"}`).status)
}

// The deletion of a base in a database of its own, through the routes and the wiring a start of capsa makes
// with CAPSA_DATABASE_PER_BASE on: an owner's deletion under confirm takes the registry's row and the database
// with it, and without it nothing goes.
func TestAnOwnersDeletionTakesTheDatabaseOfTheBase(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	teststore.StandTemplate(t, db, dsn)
	svc := service.New(home, nil, slog.New(slog.DiscardHandler),
		service.Config{DatabasePerBase: true, OpenDatabase: teststore.BaseOpener(t, dsn)})
	storesOf[svc] = home
	mux := http.NewServeMux()
	NewHandler(svc).Register(mux)
	h := http.Handler(mux)
	ctx := t.Context()
	add(t, svc, userAlice)
	admin := signIn(t, mux, userAlice, "127.0.0.1:4000")
	as := func(cookie, method, path, body string) resp {
		return get(t, h, carrying(from(t, method, path, body), cookie))
	}
	r := as(admin, http.MethodPost, "/api/admin/bundles", `{"slug":"solo","title":"Solo","description":""}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	b, err := home.GetBundle(ctx, "solo")
	require.NoError(t, err)
	require.Equal(t, store.DatabaseName(b.ID, "solo"), b.Database, "the registry's row names the database")
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+b.Database+`" WITH (FORCE)`)
	})
	assert.True(t, databaseStands(t, db, b.Database))

	// An owner deletes under the slug typed again: without it the base and its database stand.
	r = as(admin, http.MethodPost, "/api/admin/users", `{"login":"ox","password":"`+alicePassword+`","role":"user","bundles":["solo:owner"]}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	ox := signIn(t, mux, "ox", "127.0.0.2:4000")
	assert.Equal(t, http.StatusBadRequest, as(ox, http.MethodDelete, "/api/admin/bundles/solo", "").status)
	_, err = home.GetBundle(ctx, "solo")
	require.NoError(t, err, "the base stands")
	assert.True(t, databaseStands(t, db, b.Database), "and its database")

	r = as(ox, http.MethodDelete, "/api/admin/bundles/solo?confirm=solo", "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	_, err = home.GetBundle(ctx, "solo")
	assert.ErrorIs(t, err, service.ErrNotFound, "the registry's row is gone")
	assert.False(t, databaseStands(t, db, b.Database), "and the database with it")
}

// grantLine is a grant as a command prints it: slug:level, and the tool groups where it does not name every one.
func grantLine(slug, level string, groups []string) string {
	out := slug + ":" + level
	if len(groups) > 0 {
		out += ":" + strings.Join(groups, ",")
	}
	return out
}

// decoded is one element of an answer, as the type the handler wrote it from.
func decoded[T any](t *testing.T, one any) T {
	t.Helper()
	var v T
	raw, err := json.Marshal(one)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &v), "an element of an answer: %v", one)
	return v
}

// membersOf is a listing's members, each as grantLine writes a grant, in the order answered.
func membersOf(t *testing.T, r resp) []string {
	t.Helper()
	list, _ := r.obj()["members"].([]any)
	out := make([]string, 0, len(list))
	for _, one := range list {
		m := decoded[store.Member](t, one)
		out = append(out, grantLine(m.Login, m.Level, m.Groups))
	}
	return out
}

// memberOf is the one member an answer carries.
func memberOf(t *testing.T, r resp) store.Member {
	t.Helper()
	return decoded[store.Member](t, r.obj())
}

// grantsOf is a list of grants in an answer, each as a command prints it.
func grantsOf(t *testing.T, list any) []string {
	t.Helper()
	items, _ := list.([]any)
	out := make([]string, 0, len(items))
	for _, one := range items {
		out = append(out, decoded[service.Grant](t, one).String())
	}
	return out
}

// basesOf is a user's bases in the users' listing, each as a command prints the grant.
func basesOf(t *testing.T, r resp, login string) []string {
	t.Helper()
	require.Equal(t, http.StatusOK, r.status, r.raw)
	list, _ := r.obj()["users"].([]any)
	for _, one := range list {
		u, _ := one.(map[string]any)
		if u["login"] == login {
			return grantsOf(t, u["bases"])
		}
	}
	require.FailNow(t, "no such user in the listing", login)
	return nil
}

// tokenNames is a listing of tokens by name, in the order answered; a token is shown by identifiers alone.
func tokenNames(t *testing.T, r resp) []string {
	t.Helper()
	list, _ := r.obj()["tokens"].([]any)
	out := make([]string, 0, len(list))
	for _, one := range list {
		v, _ := one.(map[string]any)
		name, _ := v["name"].(string)
		out = append(out, name)
		_, value := v["value"]
		_, hash := v["hash"]
		require.False(t, value || hash, "a token's answer carries identifiers alone: %v", v)
	}
	return out
}

// journalRows is a page of the journal since the beginning, counted by the actor and the base each row names.
func journalRows(t *testing.T, r resp) map[string]int {
	t.Helper()
	require.Equal(t, http.StatusOK, r.status, r.raw)
	out := map[string]int{}
	list, _ := r.obj()["journal"].([]any)
	for _, one := range list {
		e := decoded[store.JournalEntry](t, one)
		out[e.Actor+" "+e.Bundle]++
	}
	return out
}

// auditCount is how many audit rows stand under the actor and the action.
func auditCount(t *testing.T, svc *service.Service, actor, action string) int {
	t.Helper()
	entries, err := svc.RecentAudit(t.Context(), 1000)
	require.NoError(t, err)
	n := 0
	for _, e := range entries {
		if e.Actor == actor && e.Action == action {
			n++
		}
	}
	return n
}

// databaseStands says whether a database of that name stands on the server of the home.
func databaseStands(t *testing.T, db *sql.DB, name string) bool {
	t.Helper()
	var stands bool
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, name).Scan(&stands))
	return stands
}
