package api

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/source"
	"github.com/svetlovtech/capsa/internal/source/gdrive"
	"github.com/svetlovtech/capsa/internal/source/gdrive/gdrivetest"
	"github.com/svetlovtech/capsa/internal/store"
)

// driveSecret is the credential of the fake's account: the three fields the provider's page asks for.
const driveSecret = `{"client_id":"id-1.apps","client_secret":"s-1","refresh_token":"rt-1"}`

// A connection's five routes over the server of the pinned image: the admin API's alone, a restricted token's
// foreign bundle as an unknown one, the secret and the cursor's value in no answer, a change in part, and
// «sync now» answering its counts from the fake of the provider. A with-the-server test: the doors write.
func TestConnectionRoutes(t *testing.T) {
	svc, h, admin := adminAPI(t)
	reg := &source.Registry{}
	reg.Register(gdrive.Name, gdrive.Build)
	svc.SetSources(reg)
	fake := gdrivetest.New("start-1")
	t.Cleanup(fake.Close)
	svc.SetSourceClient(gdrivetest.Client(fake))
	theFile := gdrivetest.File{ID: "f1", Name: "notes.txt", MimeType: "text/plain", Size: "12", MD5: "aa", Parents: []string{"root-folder"}}
	fake.SetList(map[string]gdrivetest.ListPage{"": {Files: []gdrivetest.File{theFile}}})
	fake.SetFiles(map[string]gdrivetest.File{"f1": theFile}, map[string][]byte{"f1": []byte("hello, drive")})
	svc.SetFileDir(t.TempDir())
	for _, slug := range []string{slugOps, slugBeta} {
		require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"`+slug+`","title":"T"}`).status)
	}
	for _, scope := range []string{store.ScopeRead, store.ScopeWrite} {
		tok, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, scope, []string{scope}, nil)
		require.NoError(t, err)
		assert.Equal(t, http.StatusForbidden, call(t, h, methodGET, "/api/admin/bundles/ops/connections", tok, "").status, "a token of "+scope+" alone is refused by the gate")
	}

	// The make: the secret due, and taken by the provider's build before anything is written.
	assert.Equal(t, http.StatusBadRequest, call(t, h, methodPOST, "/api/admin/bundles/ops/connections", admin,
		`{"provider":"gdrive","title":"t","root":"r","max_mb":1}`).status, "no secret")
	assert.Equal(t, http.StatusForbidden, call(t, h, methodPOST, "/api/admin/bundles/ops/connections", admin,
		`{"provider":"no-such","title":"t","root":"r","max_mb":1,"secret":{}}`).status, "a provider nothing stands under")
	body := `{"provider":"gdrive","title":"the folder","root":"root-folder","max_mb":5,"secret":` + driveSecret + `}`
	r := call(t, h, methodPOST, "/api/admin/bundles/ops/connections", admin, body)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	assert.Equal(t, http.StatusConflict, call(t, h, methodPOST, "/api/admin/bundles/ops/connections", admin, body).status, "the title is the bundle's once")
	for _, held := range []string{"s-1", "rt-1", "refresh_token", "cursor\":", "client_secret"} {
		assert.NotContains(t, r.raw, held)
	}
	id := int64(r.obj()["id"].(float64))
	assert.Equal(t, "active", r.obj()["state"])
	assert.Equal(t, "gdrive", r.obj()["provider"])

	// The listing answers the row alone.
	r = call(t, h, methodGET, "/api/admin/bundles/ops/connections", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	for _, held := range []string{"s-1", "rt-1", "refresh_token", "cursor\":", "client_secret", "start-1"} {
		assert.NotContains(t, r.raw, held)
	}
	list, _ := r.obj()["connections"].([]any)
	require.Len(t, list, 1)
	assert.Equal(t, "the folder", list[0].(map[string]any)["title"])

	// A change in part: the title alone, the rest as it stands.
	r = call(t, h, "PATCH", "/api/admin/bundles/ops/connections/"+itoa(id), admin, `{"title":"renamed"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, "renamed", r.obj()["title"])
	assert.Equal(t, "root-folder", r.obj()["root"])
	assert.EqualValues(t, 5, r.obj()["max_mb"])
	assert.NotContains(t, r.raw, "s-1")
	r = call(t, h, "PATCH", "/api/admin/bundles/ops/connections/"+itoa(id), admin, `{"title":"x","state":"paused"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, "paused", r.obj()["state"])
	assert.Equal(t, http.StatusForbidden, call(t, h, "POST", "/api/admin/bundles/ops/connections/"+itoa(id)+"/sync", admin, "").status, "a paused connection is not synced")
	r = call(t, h, "PATCH", "/api/admin/bundles/ops/connections/"+itoa(id), admin, `{"state":"active"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)

	// «Sync now»: the first pass lists the folder, and its counts are the answer.
	r = call(t, h, "POST", "/api/admin/bundles/ops/connections/"+itoa(id)+"/sync", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.EqualValues(t, 1, r.obj()["created"], r.raw)
	assert.EqualValues(t, 1, r.obj()["changes"], r.raw)
	assert.Equal(t, http.StatusNotFound, call(t, h, "POST", "/api/admin/bundles/ops/connections/999/sync", admin, "").status)

	// The fetch on demand through the read door: the first ask fetches the file from the source and stores it;
	// the second opens the store and asks the source nothing.
	const bytes = "/api/admin/bundles/ops/assets/notes?content=1"
	r = call(t, h, methodGET, bytes, admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, "hello, drive", r.raw)
	assert.Equal(t, 1, mediaAsks(fake))
	r = call(t, h, methodGET, bytes, admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, "hello, drive", r.raw)
	assert.Equal(t, 1, mediaAsks(fake), "the second ask opened the store")
	r = call(t, h, methodGET, "/api/admin/bundles/ops/assets/notes", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, "read", r.obj()["state"], "the row says the bytes are in the store")
	assert.Len(t, r.obj()["sha256"], 64)
	assert.Equal(t, http.StatusNotFound, call(t, h, "PATCH", "/api/admin/bundles/ops/connections/no", admin, `{}`).status)

	// The token's restriction: a foreign bundle is as an unknown one, on every line; its own is open.
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	r = call(t, h, methodPOST, "/api/admin/bundles/"+slugBeta+"/connections", admin, `{"provider":"gdrive","title":"the folder","root":"root-2","max_mb":5,"secret":`+driveSecret+`}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	foreign := int64(r.obj()["id"].(float64))
	assert.Greater(t, foreign, id)
	const door = "/api/admin/bundles/"
	for _, line := range [][2]string{
		{methodGET, door + slugBeta + "/connections"}, {methodPOST, door + slugBeta + "/connections"},
		{"PATCH", door + slugBeta + "/connections/" + itoa(foreign)}, {"DELETE", door + slugBeta + "/connections/" + itoa(foreign)},
		{methodPOST, door + slugBeta + "/connections/" + itoa(foreign) + "/sync"},
		{"PATCH", door + slugOps + "/connections/" + itoa(foreign)}, {methodPOST, door + slugOps + "/connections/" + itoa(foreign) + "/sync"},
		{methodGET, door + "ghost/connections"}, {methodPOST, door + "ghost/connections"},
	} {
		assert.Equal(t, http.StatusNotFound, call(t, h, line[0], line[1], restricted, `{}`).status, line[0]+" "+line[1])
	}
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, door+slugOps+"/connections", restricted, "").status, "its own bundle it reads")

	// The drop: the connection goes, and the listing says so.
	r = call(t, h, "DELETE", door+slugOps+"/connections/"+itoa(id), admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.EqualValues(t, id, r.obj()["deleted"])
	assert.Equal(t, http.StatusNotFound, call(t, h, "DELETE", door+slugOps+"/connections/"+itoa(id), admin, "").status)
	r = call(t, h, methodGET, door+slugOps+"/connections", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	none, _ := r.obj()["connections"].([]any)
	assert.Empty(t, none)
}

func itoa(n int64) string {
	return strconv.FormatInt(n, 10)
}

// mediaAsks counts how often the provider was asked for a file's bytes.
func mediaAsks(f *gdrivetest.Fake) int {
	n := 0
	for _, line := range f.Calls() {
		if strings.Contains(line, "alt=media") {
			n++
		}
	}
	return n
}
