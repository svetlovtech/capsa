package api

import (
	"net/http"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
)

// The two rows of the matrix on tokens (docs/roles.md) — «a token for oneself» and «a token for another» —
// each cell asked through the route with the session of the account, and not with the stub of
// TestTheMatrixOfRights. A refusal writes nothing. The end pins the ruling of the step: a member removed
// from a base is refused it through the token on the very next request.
func TestTheTokensRowsOfTheMatrix(t *testing.T) {
	svc, h, jwt := adminAPI(t)
	const actor, peer = "cli:test", "127.0.0.1:4000"
	for _, slug := range []string{"own", "wri", "rea"} {
		_, err := svc.CreateBundle(t.Context(), actor, slug, "", "")
		require.NoError(t, err)
	}
	member := func(login string, grants ...string) string {
		_, err := svc.Console().AddUserAs(t.Context(), actor, login, alicePassword, service.RoleUser, grants)
		require.NoError(t, err)
		return signIn(t, h, login, peer)
	}
	// The owner of `own`, an equal beside them — a second owner of it —, a writer and a reader in `own`, and
	// one who holds no grant on it.
	sessions := map[string]string{
		"owner":   member("owner", "own:owner", "wri:read"),
		"equal":   member("equal", "own:owner"),
		"writer":  member("writer", "own:write", "wri:write"),
		"reader":  member("reader", "own:read", "rea:read"),
		"outside": member("outside", "wri:write"),
	}
	add(t, svc, userAlice)
	add(t, svc, "boss") // a second administrator
	sessions["admin"] = signIn(t, h, userAlice, peer)
	sessions["boss"] = signIn(t, h, "boss", peer)
	as := func(cookie, method, path, body string) resp {
		return get(t, h, carrying(from(t, method, path, body), cookie))
	}

	// A cell: who asks by the session of their account, the token's name and the rest of what is asked for,
	// the account the answer names (empty: the installation's token) and the refusal in place of an answer.
	type cell struct {
		who, name, rest, login string
		refused                int
	}
	cells := []cell{
		// Tokens: for oneself — an administrator's is the installation's; any other is within their own rights.
		{"admin", "self-admin", "", "", 0},
		{"boss", "self-boss", `,"for":"boss","scopes":["read","write"]`, "boss", 0},
		{"owner", "self-owner", `,"scopes":["read","write"],"bundles":["own"]`, "owner", 0},
		{"owner", "no-owner-admin", `,"scopes":["admin"],"bundles":["own"]`, "", http.StatusForbidden},
		{"owner", "no-owner-write-below", `,"scopes":["write"],"bundles":["own","wri"]`, "", http.StatusForbidden},
		{"writer", "self-writer", `,"scopes":["read","write"],"bundles":["own"]`, "writer", 0},
		{"writer", "self-writer-all", "", "writer", 0},
		{"writer", "no-writer-other", `,"bundles":["rea"]`, "", http.StatusForbidden},
		{"reader", "self-reader", `,"scopes":["read"],"bundles":["own"]`, "reader", 0},
		{"reader", "no-reader-write", `,"scopes":["read","write"],"bundles":["own"]`, "", http.StatusForbidden},
		{"reader", "no-reader-admin", `,"scopes":["admin"]`, "", http.StatusForbidden},
		// Tokens: for another — an administrator for any account but an administrator, and the installation's.
		{"admin", "for-reader", `,"for":"reader","scopes":["read"]`, "reader", 0},
		{"admin", "no-for-admin", `,"for":"boss"`, "", http.StatusForbidden},
		{"boss", "no-for-admin-too", `,"for":"alice"`, "", http.StatusForbidden},
		// An owner for a member of their base at read or at write: the token is restricted to that base.
		{"owner", "owner-for-reader", `,"for":"reader","bundles":["own"]`, "reader", 0},
		{"owner", "owner-for-writer", `,"for":"writer","scopes":["read","write"],"bundles":["own"]`, "writer", 0},
		{"owner", "no-owner-for-writer-admin", `,"for":"writer","scopes":["admin"],"bundles":["own"]`, "", http.StatusForbidden},
		{"owner", "no-owner-for-equal", `,"for":"equal","bundles":["own"]`, "", http.StatusForbidden},
		{"owner", "no-owner-for-outsider", `,"for":"outside","bundles":["own"]`, "", http.StatusForbidden},
		{"owner", "no-owner-unnamed", `,"for":"reader"`, "", http.StatusForbidden},
		{"owner", "no-owner-below-owner", `,"for":"outside","bundles":["wri"]`, "", http.StatusForbidden},
		{"writer", "no-writer-for-another", `,"for":"reader","bundles":["own"]`, "", http.StatusForbidden},
		{"reader", "no-reader-for-another", `,"for":"writer","bundles":["own"]`, "", http.StatusForbidden},
	}
	ids := map[string]string{} // a token's id by its name
	for _, c := range cells {
		r := as(sessions[c.who], http.MethodPost, "/api/admin/tokens", `{"name":"`+c.name+`"`+c.rest+`}`)
		want := http.StatusCreated
		if c.refused != 0 {
			want = c.refused
		}
		assert.Equal(t, want, r.status, "%s asks for %s: %s", c.who, c.name, r.raw)
		if c.refused != 0 {
			continue
		}
		if c.login == "" {
			assert.NotContains(t, r.obj(), "user_id", "the installation's token names no account")
		} else {
			assert.Equal(t, c.login, r.obj()["user_login"], c.name)
		}
		ids[c.name], _ = r.obj()["id"].(string)
	}

	// The listing: an account's own tokens alone, an administrator's every one — and none that was refused.
	listed := func(cookie string) map[string]string {
		r := as(cookie, http.MethodGet, "/api/admin/tokens", "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		rows, _ := r.obj()["tokens"].([]any)
		out := map[string]string{}
		for _, row := range rows {
			m, _ := row.(map[string]any)
			login, _ := m["user_login"].(string)
			out[m["name"].(string)] = login
		}
		return out
	}
	mine := listed(sessions["reader"])
	assert.Equal(t, []string{"for-reader", "owner-for-reader", "self-reader"}, names(mine), "the reader's listing is the reader's own, whoever made a token of it")
	for _, c := range cells {
		if c.refused == 0 && c.login == "reader" {
			assert.Contains(t, mine, c.name)
		}
	}
	mine = listed(sessions["owner"])
	for name := range mine {
		assert.Equal(t, "owner", mine[name], "an owner's listing is the owner's own: %s", name)
	}
	assert.NotContains(t, mine, "owner-for-writer", "a token made for a member is not the maker's to see")
	all := listed(sessions["admin"])
	for _, c := range cells {
		if c.refused != 0 {
			assert.NotContains(t, all, c.name, "a refused mint wrote nothing")
		} else {
			assert.Contains(t, all, c.name, "an administrator's listing names every token")
		}
	}

	// The revoke: an account revokes its own tokens; nobody revokes another's but an administrator, and the
	// installation's are the administrator's alone.
	revoke := func(who, name string) int {
		return as(sessions[who], http.MethodDelete, "/api/admin/tokens/"+ids[name], "").status
	}
	assert.Equal(t, http.StatusOK, revoke("writer", "self-writer"))
	assert.Equal(t, http.StatusOK, revoke("writer", "owner-for-writer"), "a token made for a member is the member's own to revoke")
	assert.Equal(t, http.StatusForbidden, revoke("owner", "owner-for-writer"), "and not the maker's")
	assert.Equal(t, http.StatusForbidden, revoke("writer", "self-owner"))
	assert.Equal(t, http.StatusForbidden, revoke("writer", "self-admin"), "the installation's tokens are an administrator's alone")
	assert.Equal(t, http.StatusOK, revoke("admin", "owner-for-reader"))

	// A bearer needs the admin scope and the whole installation: a token made for an account reaches no
	// token route. The admin token of the fixture does.
	narrow, _ := minted(t, as, sessions["writer"], `{"name":"narrow","scopes":["read"],"bundles":["own"]}`)
	assert.Equal(t, http.StatusForbidden, call(t, h, methodGET, "/api/admin/tokens", narrow, "").status)
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/admin/tokens", jwt, "").status)

	// The ruling: the reader holds a token restricted to `own` and another on `own` and `rea`. Both read
	// `own` now, and `only` answers another base as an unknown one. The member is taken from the base, and
	// the very next request of each token sees it: the one on `own` alone is refused as a token with no
	// base, and the other answers `own` as an unknown base and still reads `rea`.
	only, _ := minted(t, as, sessions["owner"], `{"name":"only","for":"reader","bundles":["own"]}`)
	both, _ := minted(t, as, sessions["reader"], `{"name":"both","scopes":["read"],"bundles":["own","rea"]}`)
	concepts := func(slug string) string { return "/api/v1/bundles/" + slug + "/concepts" }
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, concepts("own"), only, "").status)
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, concepts("rea"), only, "").status, "restricted to the base named")
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, concepts("own"), both, "").status)

	require.NoError(t, svc.Console().SetUserBundles(t.Context(), actor, "reader", []string{"rea:read"}))

	assert.Equal(t, http.StatusForbidden, call(t, h, methodGET, concepts("own"), only, "").status, "the very next request: no base is left in view")
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, concepts("own"), both, "").status, "the base the account lost is as an unknown one")
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, concepts("rea"), both, "").status, "the base the account still holds is read")
}

// names is the sorted names of a listing, to be compared whole.
func names(listing map[string]string) []string {
	out := make([]string, 0, len(listing))
	for name := range listing {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// minted asks a token through as and answers its plaintext and the id of the account it is made for.
func minted(t *testing.T, as func(cookie, method, path, body string) resp, cookie, body string) (plaintext, userID string) {
	t.Helper()
	r := as(cookie, http.MethodPost, "/api/admin/tokens", body)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	plaintext, _ = r.obj()["token"].(string)
	userID, _ = r.obj()["user_id"].(string)
	require.NotEmpty(t, plaintext)
	require.NotEmpty(t, userID)
	return plaintext, userID
}
