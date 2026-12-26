package api

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
)

// A member's session is their level on the base a route names, read at every request — over the real
// handlers: a reader reads and does not write, an owner does both, a base not given is as an unknown one,
// and a route naming no base answers the union of the grants.
func TestASessionIsTheMembersLevelOnTheBase(t *testing.T) {
	svc, h, jwt := adminAPI(t)
	add(t, svc, userAlice)
	tok, err := svc.Tokens().Authenticate(t.Context(), jwt)
	require.NoError(t, err)
	for _, slug := range []string{"own", "wri", "rea", "out"} {
		r := get(t, h, from(t, http.MethodPost, "/api/admin/bundles", `{"slug":"`+slug+`"}`, "Authorization", "Bearer "+jwt))
		require.Equal(t, http.StatusCreated, r.status, r.raw)
		_, _, err := svc.PutConcept(t.Context(), tok, slug, "howto/x", "---\ntype: How-to\n---\n"+slug+"\n")
		require.NoError(t, err)
	}
	const peer = "127.0.0.2:4000"
	give := func(login string, grants ...string) string {
		_, err := svc.Console().AddUserAs(t.Context(), "cli", login, alicePassword, service.RoleUser, grants)
		require.NoError(t, err)
		return signIn(t, h, login, peer)
	}
	as := func(cookie, method, path, body string) resp {
		return get(t, h, carrying(from(t, method, path, body), cookie))
	}
	concepts := func(slug string) string { return "/api/admin/bundles/" + slug + "/concepts" }
	writePath := func(slug string) string { return concepts(slug) + "/howto/y" }

	// A reader reads their base. A write route of it is 403 naming the scope; a base they are not given is as
	// an unknown one, on a read and on a write alike.
	reader := give("reader", "rea:read")
	assert.Equal(t, http.StatusOK, as(reader, http.MethodGet, concepts("rea"), "").status)
	refused := as(reader, http.MethodPut, writePath("rea"), bodyOfAHowTo)
	assert.Equal(t, http.StatusForbidden, refused.status, refused.raw)
	assert.Contains(t, refused.obj()["detail"], `"write"`, refused.raw)
	assert.Equal(t, http.StatusNotFound, as(reader, http.MethodPut, writePath("out"), bodyOfAHowTo).status)
	assert.Equal(t, http.StatusNotFound, as(reader, http.MethodGet, concepts("out"), "").status)

	// A level changed is seen at the next request of the same session, and back again.
	require.NoError(t, svc.Console().SetUserBundles(t.Context(), "cli", "reader", []string{"rea:write"}))
	assert.Equal(t, http.StatusCreated, as(reader, http.MethodPut, writePath("rea"), bodyOfAHowTo).status)
	require.NoError(t, svc.Console().SetUserBundles(t.Context(), "cli", "reader", []string{"rea:read"}))
	assert.Equal(t, http.StatusForbidden, as(reader, http.MethodPut, concepts("rea")+"/howto/z", bodyOfAHowTo).status)
	assert.Equal(t, http.StatusOK, as(reader, http.MethodGet, concepts("rea"), "").status)

	// An owner reads and writes their base, the console's own lines among the rest, and deletes it under its slug
	// typed again: without it the route answers 400, naming what it wants (TestAnOwnersLines).
	owner := give("owner", "own:owner")
	assert.Equal(t, http.StatusOK, as(owner, http.MethodGet, concepts("own"), "").status)
	assert.Equal(t, http.StatusCreated, as(owner, http.MethodPut, writePath("own"), bodyOfAHowTo).status)
	assert.Equal(t, http.StatusOK, as(owner, http.MethodGet, "/api/admin/bundles/own/graph", "").status)
	refused = as(owner, http.MethodDelete, "/api/admin/bundles/own", "")
	assert.Equal(t, http.StatusBadRequest, refused.status, refused.raw)

	// A route naming no base gets the union: the bases are listed with their levels, /me answers them with
	// the levels, and the change feed shows the three and no other base.
	member := give("member", "own:owner", "wri:write", "rea:read")
	r := as(member, http.MethodGet, "/api/admin/bundles", "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	levels := map[string]string{}
	for _, one := range r.body.([]any) {
		row := one.(map[string]any)
		levels[row["slug"].(string)], _ = row["level"].(string)
	}
	assert.Equal(t, map[string]string{"own": service.LevelOwner, "wri": service.LevelWrite, "rea": service.LevelRead}, levels, r.raw)
	me := as(member, http.MethodGet, "/api/admin/me", "")
	require.Equal(t, http.StatusOK, me.status, me.raw)
	assert.Equal(t, map[string]any{fieldLogin: "member", fieldRole: service.RoleUser, "bases": []any{
		map[string]any{"slug": "own", "level": service.LevelOwner},
		map[string]any{"slug": "rea", "level": service.LevelRead},
		map[string]any{"slug": "wri", "level": service.LevelWrite},
	}, "plugins": []any{"tasks"}}, me.obj())
	r = as(member, http.MethodGet, "/api/admin/changes?since=0", "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	seen := map[string]bool{}
	for _, one := range r.obj()["changes"].([]any) {
		seen[one.(map[string]any)["bundle"].(string)] = true
	}
	for _, slug := range []string{"own", "wri", "rea"} {
		assert.True(t, seen[slug], "the feed shows %s", slug)
	}
	assert.False(t, seen["out"], "a base the member is not given is in no row of their feed", r.raw)

	// A token holds no level, and an admin's session holds every base: the listing names no level for either,
	// and /me names no base under an admin who holds none.
	admin := signIn(t, h, userAlice, "127.0.0.3:4000")
	for _, req := range []*http.Request{
		carrying(from(t, http.MethodGet, "/api/admin/bundles", ""), admin),
		from(t, http.MethodGet, "/api/admin/bundles", "", "Authorization", "Bearer "+jwt),
	} {
		r = get(t, h, req)
		require.Equal(t, http.StatusOK, r.status, r.raw)
		assert.NotContains(t, r.raw, `"level"`, "no level of a token's or an admin's")
	}
	me = get(t, h, carrying(from(t, http.MethodGet, "/api/admin/me", ""), admin))
	assert.Equal(t, map[string]any{fieldLogin: userAlice, fieldRole: roleAdmin, "plugins": []any{"tasks"}}, me.obj())
}

// A grant's tool groups are answered where its level is: /me and GET /bundles carry them, absent where the
// grant names none. The door holds the session to them on the base the grant names (docs/roles.md).
func TestAMembersGrantsAnswerTheirGroups(t *testing.T) {
	svc, h, _ := adminAPI(t)
	add(t, svc, userAlice)
	for _, slug := range []string{"gate", "plain"} {
		_, err := svc.CreateBundle(t.Context(), "cli:test", slug, "", "")
		require.NoError(t, err)
	}
	_, err := svc.Console().AddUserAs(t.Context(), "cli", "gated", alicePassword, service.RoleUser, []string{"gate:write:lint", "plain:read"})
	require.NoError(t, err)
	cookie := signIn(t, h, "gated", "127.0.0.2:4000")
	as := func(method, path, body string) resp { return get(t, h, carrying(from(t, method, path, body), cookie)) }

	me := as(http.MethodGet, "/api/admin/me", "")
	require.Equal(t, http.StatusOK, me.status, me.raw)
	assert.JSONEq(t, `{"login":"gated","role":"user","bases":[{"slug":"gate","level":"write","groups":["lint"]},{"slug":"plain","level":"read"}],"plugins":["tasks"]}`, me.raw)
	listed := as(http.MethodGet, "/api/admin/bundles", "")
	require.Equal(t, http.StatusOK, listed.status, listed.raw)
	bySlug := map[string]map[string]any{}
	for _, one := range listed.body.([]any) {
		row := one.(map[string]any)
		bySlug[row["slug"].(string)] = row
	}
	assert.Equal(t, []any{"lint"}, bySlug["gate"]["groups"], listed.raw)
	_, named := bySlug["plain"]["groups"]
	assert.False(t, named, "a grant that names every group answers no groups")

	// The door: the grant on gate names lint alone, so a route of tasks is 403 naming the group, and the base is
	// read still.
	refused := as(http.MethodGet, "/api/admin/bundles/gate/tasks", "")
	assert.Equal(t, http.StatusForbidden, refused.status, refused.raw)
	assert.Contains(t, refused.obj()["detail"], `"tasks"`)
	assert.Equal(t, http.StatusOK, as(http.MethodGet, "/api/admin/bundles/gate/concepts", "").status)
	assert.NotEqual(t, http.StatusForbidden, as(http.MethodGet, "/api/admin/bundles/plain/tasks", "").status,
		"a grant that names every group is held by no door")
}
