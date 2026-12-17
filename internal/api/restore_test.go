package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
)

// noteFile is a stored note of a path.
func noteFile(path string) string {
	return "---\ntype: Note\ntitle: " + path + "\ndescription: A note.\n---\n# " + path + "\n\nText.\n"
}

// The restore route on both doors. A concept the import's prune put in the trash answers 404 to a read, as an
// unknown one, and is brought back — live, readable, its version grown by one — behind the write scope, the
// token's restriction holding as on every write. A path not in the trash is 404; a path that is live is 409.
func TestRestoreRoute(t *testing.T) {
	f := newV1Fix(t)
	newBundle(t, &f, "trash")
	// An import gives the base four notes; a second one, with prune, takes two back: they are in the trash.
	r := importOverHTTP(t, &f, "trash", "", file("notes/a.md", noteFile("a")), file("notes/b.md", noteFile("b")),
		file("notes/c.md", noteFile("c")), file("notes/d.md", noteFile("d")))
	require.Equal(t, http.StatusOK, r.status, string(r.body))
	r = importOverHTTP(t, &f, "trash", "?prune=true&yes=true", file("notes/a.md", noteFile("a")), file("notes/d.md", noteFile("d")))
	require.Equal(t, http.StatusOK, r.status, string(r.body))
	for _, door := range []struct{ name, path, jwt string }{
		{"the admin API", Prefix + "/bundles/trash/concepts/notes/b", f.admin}, {"/api/v1", V1Prefix + "/bundles/trash/concepts/notes/b", f.full},
	} {
		assert.Equal(t, http.StatusNotFound, call(t, f.h, methodGET, door.path, door.jwt, "").status, "%s: a concept in the trash", door.name)
	}
	assert.Len(t, concepts(t, &f, "trash"), 2, "the listing carries the live concepts alone")

	const v1, admin = V1Prefix + "/bundles/trash/restore/", Prefix + "/bundles/trash/restore/"
	// The scope: write.
	assert.Equal(t, http.StatusForbidden, call(t, f.h, methodPOST, v1+"notes/b", f.reader, "").status, "/api/v1 without the scope")
	assert.Equal(t, http.StatusForbidden, call(t, f.h, methodPOST, admin+"notes/c", f.reader, "").status, "the admin API without the scope")
	// /api/v1 brings one back; the admin API another.
	back := call(t, f.h, methodPOST, v1+"notes/b", f.full, "")
	require.Equal(t, http.StatusOK, back.status, back.raw)
	assert.Equal(t, "trash", back.obj()["bundle"])
	assert.Equal(t, "notes/b", back.obj()["path"])
	assert.EqualValues(t, 2, back.obj()["version"], "the version grows by one")
	assert.Contains(t, back.raw, "Text.", "the concept as it was")
	back = call(t, f.h, methodPOST, admin+"notes/c", f.admin, "")
	require.Equal(t, http.StatusOK, back.status, back.raw)
	assert.Equal(t, "notes/c", back.obj()["path"])
	assert.EqualValues(t, 2, back.obj()["version"])
	assert.Len(t, concepts(t, &f, "trash"), 4, "both are live again")
	// The reads answer them again, on both doors.
	for _, door := range []struct{ path, jwt string }{{Prefix + "/bundles/trash/concepts/notes/b", f.admin}, {V1Prefix + "/bundles/trash/concepts/notes/c", f.reader}} {
		assert.Equal(t, http.StatusOK, call(t, f.h, methodGET, door.path, door.jwt, "").status, door.path)
	}

	// Not in the trash: a live path — brought back, or never deleted — is the write's conflict; an unknown path is
	// 404, as an unknown one. None of them is 200.
	for _, door := range []struct{ name, path, jwt string }{{"/api/v1", v1, f.full}, {"the admin API", admin, f.admin}} {
		assert.Equal(t, http.StatusConflict, call(t, f.h, methodPOST, door.path+"notes/b", door.jwt, "").status, "%s: brought back already", door.name)
		assert.Equal(t, http.StatusConflict, call(t, f.h, methodPOST, door.path+"notes/a", door.jwt, "").status, "%s: never deleted", door.name)
		assert.Equal(t, http.StatusNotFound, call(t, f.h, methodPOST, door.path+"notes/never", door.jwt, "").status, "%s: an unknown path", door.name)
		assert.Equal(t, http.StatusNotFound, call(t, f.h, methodPOST, door.path+"tasks/first", door.jwt, "").status, "%s: a live task", door.name)
	}

	// The token's restriction: a base it was not given answers as an unknown one, an unknown one the same way.
	foreign := call(t, f.h, methodPOST, V1Prefix+"/bundles/else/restore/notes/x", f.other, "")
	unknown := call(t, f.h, methodPOST, V1Prefix+"/bundles/ghost/restore/notes/x", f.other, "")
	assert.Equal(t, http.StatusNotFound, foreign.status, foreign.raw)
	assert.Equal(t, http.StatusNotFound, unknown.status, unknown.raw)
	assert.Equal(t, unknown.raw, strings.Replace(foreign.raw, "else", "ghost", 1))
	assert.NotContains(t, foreign.raw, "may not access")
}

// A read-only base refuses the restore with the policy's 403, as every write but the import's.
func TestRestoreOfAReadOnlyBaseIsRefused(t *testing.T) {
	svc, h, admin := adminAPI(t)
	_, err := svc.ImportBundleWith(t.Context(), "import", readOnlyRoot(t), slugOps, service.ImportOptions{})
	require.NoError(t, err)
	r := call(t, h, methodPOST, Prefix+"/bundles/ops/restore/notes/kept", admin, "")
	assert.Equal(t, http.StatusForbidden, r.status, r.raw)
	assert.Contains(t, r.raw, "read-only")
}
