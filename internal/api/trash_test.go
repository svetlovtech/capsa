package api

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The DELETE route on both doors, over the real handlers. Without superseded_by a concept goes to the
// trash: 204 and no body, and from then on it answers 404 to every read, as an unknown one. With
// superseded_by it is deprecated, as before: 200, still readable. Behind the write scope on both doors,
// a session's cookie at write reaching it and a reader's refused; the expected version is judged.
func TestDeleteRoutePutsAConceptInTheTrash(t *testing.T) {
	f := newV1Fix(t)
	const v1, admin = V1Prefix + "/bundles/ops/concepts/", Prefix + "/bundles/ops/concepts/"
	remove := func(door, path, query, who string) resp {
		return call(t, f.h, http.MethodDelete, door+path+query, who, "")
	}

	// The scope: write, on both doors.
	assert.Equal(t, http.StatusForbidden, remove(v1, "howto/x", "", f.reader).status, "/api/v1 without the scope")
	assert.Equal(t, http.StatusForbidden, remove(admin, "howto/x", "", f.reader).status, "the admin API without the scope")
	assert.Equal(t, http.StatusOK, call(t, f.h, methodGET, v1+"howto/x", f.reader, "").status, "live before")

	// /api/v1 puts it in the trash: no body, and no read answers it on either door.
	r := remove(v1, "howto/x", "", f.full)
	assert.Equal(t, http.StatusNoContent, r.status, r.raw)
	assert.Empty(t, r.raw, "the trash answers no body")
	for _, door := range []struct{ name, path, versions, who string }{
		{"/api/v1", v1 + "howto/x", V1Prefix + "/bundles/ops/versions/howto/x", f.reader},
		{"the admin API", admin + "howto/x", Prefix + "/bundles/ops/versions/howto/x", f.admin},
	} {
		assert.Equal(t, http.StatusNotFound, call(t, f.h, methodGET, door.path, door.who, "").status, "%s: a concept in the trash", door.name)
		assert.Equal(t, http.StatusNotFound, call(t, f.h, methodGET, door.versions, door.who, "").status, "%s: its versions", door.name)
	}
	assert.Equal(t, http.StatusNotFound, remove(v1, "howto/x", "", f.full).status, "in the trash already: as an unknown one")
	assert.Equal(t, http.StatusNotFound, remove(admin, "howto/never", "", f.admin).status, "an unknown path")

	// The restore brings it back at the next version; the admin API's delete trashes it again — the expected
	// version is judged: another one is 409, 0 is 400.
	require.Equal(t, http.StatusOK, call(t, f.h, methodPOST, V1Prefix+"/bundles/ops/restore/howto/x", f.full, "").status)
	assert.Equal(t, http.StatusConflict, remove(admin, "howto/x", "?expected_version=1", f.admin).status, "another version than the stored one")
	assert.Equal(t, http.StatusBadRequest, remove(admin, "howto/x", "?expected_version=0", f.admin).status, "0 creates only")
	assert.Equal(t, http.StatusOK, call(t, f.h, methodGET, admin+"howto/x", f.admin, "").status, "a refused delete writes nothing")
	assert.Equal(t, http.StatusNoContent, remove(admin, "howto/x", "?expected_version=2", f.admin).status)
	assert.Equal(t, http.StatusNotFound, call(t, f.h, methodGET, admin+"howto/x", f.admin, "").status)

	// With superseded_by the concept is deprecated and kept readable: with a replacement, and with none when
	// the value is empty.
	require.Equal(t, http.StatusOK, call(t, f.h, methodPOST, V1Prefix+"/bundles/ops/restore/howto/x", f.full, "").status)
	for _, q := range []string{"?superseded_by=howto/y", "?superseded_by="} {
		r := call(t, f.h, http.MethodDelete, v1+"howto/x"+q, f.full, "")
		require.Equal(t, http.StatusOK, r.status, q+": "+r.raw)
		assert.Equal(t, "deprecated", r.obj()["status"], q)
		assert.Equal(t, http.StatusOK, call(t, f.h, methodGET, v1+"howto/x", f.reader, "").status, q+": still readable")
	}

	// A member's session at write trashes a concept through the admin API; a reader's session is refused.
	_, _, err := f.svc.PutConcept(t.Context(), tokOf(t, &f, f.writer), "ops", "notes/a", noteFile("a"))
	require.NoError(t, err)
	_, err = f.svc.Console().AddUserAs(t.Context(), "cli", "writer", alicePassword, service.RoleUser, []string{"ops:write"})
	require.NoError(t, err)
	_, err = f.svc.Console().AddUserAs(t.Context(), "cli", "reader", alicePassword, service.RoleUser, []string{"ops:read"})
	require.NoError(t, err)
	const peer = "127.0.0.2:4000"
	as := func(login, path string) resp {
		return get(t, f.h, carrying(from(t, http.MethodDelete, path, ""), signIn(t, f.h, login, peer)))
	}
	assert.Equal(t, http.StatusForbidden, as("reader", admin+"notes/a").status, "a reader's session")
	assert.Equal(t, http.StatusNoContent, as("writer", admin+"notes/a").status, "a writer's session")
	assert.Equal(t, http.StatusNotFound, call(t, f.h, methodGET, admin+"notes/a", f.admin, "").status)

	// The token's restriction: a base it was not given answers as an unknown one, an unknown one the same way.
	foreign := call(t, f.h, http.MethodDelete, V1Prefix+"/bundles/else/concepts/howto/x", f.other, "")
	unknown := call(t, f.h, http.MethodDelete, V1Prefix+"/bundles/ghost/concepts/howto/x", f.other, "")
	assert.Equal(t, http.StatusNotFound, foreign.status, foreign.raw)
	assert.Equal(t, http.StatusNotFound, unknown.status, unknown.raw)
	assert.NotContains(t, foreign.raw, "may not access")
}

// tokOf authenticates a token's plaintext for the service's own writes in a test.
func tokOf(t *testing.T, f *v1Fix, plaintext string) *store.Token {
	t.Helper()
	tok, err := f.svc.Tokens().Authenticate(t.Context(), plaintext)
	require.NoError(t, err)
	return tok
}

// A read-only base refuses the delete with the policy's 403, as every write but the import's.
func TestDeleteOfAReadOnlyBaseIsRefused(t *testing.T) {
	svc, h, admin := adminAPI(t)
	_, err := svc.ImportBundleWith(t.Context(), "import", readOnlyRoot(t), slugOps, service.ImportOptions{})
	require.NoError(t, err)
	r := call(t, h, http.MethodDelete, Prefix+"/bundles/ops/concepts/notes/kept", admin, "")
	assert.Equal(t, http.StatusForbidden, r.status, r.raw)
	assert.Contains(t, r.raw, "read-only")
}
