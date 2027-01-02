package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// countingStore counts the store's two reads of the bundles: the listing of every one, and the row of one by
// its slug. Every other request goes to the store itself.
type countingStore struct {
	store.Store
	lists atomic.Int64
	gets  atomic.Int64
}

func (c *countingStore) ListBundles(ctx context.Context, model string) ([]store.BundleWithCount, error) {
	c.lists.Add(1)
	return c.Store.ListBundles(ctx, model)
}

func (c *countingStore) GetBundle(ctx context.Context, slug string) (*store.Bundle, error) {
	c.gets.Add(1)
	return c.Store.GetBundle(ctx, slug)
}

// A base a route names is asked of the service as one row: the door's read is one statement of the store by
// the slug — never the listing — for an unrestricted token, for a restricted one on its own base, on an
// unknown slug and on a base outside its list; and no route of the door lists the bases to learn whether one
// stands: a write, a read of a concept, a read of a file, an export, the board and an owner's line.
func TestABaseNamedByARouteIsOneRowOfTheStore(t *testing.T) {
	st := &countingStore{Store: teststore.Store(t)}
	svc, h, admin := adminOver(t, st)
	for _, slug := range []string{slugOps, slugBeta} {
		r := call(t, h, methodPOST, "/api/admin/bundles", admin, fmt.Sprintf(`{"slug":%q,"title":%q}`, slug, slug))
		require.Equal(t, http.StatusCreated, r.status, r.raw)
	}
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)

	// The door's read alone: the helper behind the gate, and nothing after it that could read again.
	gate := NewHandler(svc)
	door := http.NewServeMux()
	door.Handle("GET /door/{slug}", bearer.Wrap(svc.Tokens(), "", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := gate.existingBundle(r, r.PathValue("slug")); err != nil {
			respond(w, nil, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}), nil))
	for _, tc := range []struct {
		name, tok, slug string
		want            int
	}{
		{"an unrestricted token on a base", admin, slugOps, http.StatusNoContent},
		{"an unrestricted token on an unknown slug", admin, "ghost", http.StatusNotFound},
		{"a restricted token on its base", restricted, slugOps, http.StatusNoContent},
		{"a restricted token on a base outside its list", restricted, slugBeta, http.StatusNotFound},
		{"a restricted token on an unknown slug", restricted, "ghost", http.StatusNotFound},
	} {
		st.lists.Store(0)
		st.gets.Store(0)
		r := call(t, door, methodGET, "/door/"+tc.slug, tc.tok, "")
		assert.Equal(t, tc.want, r.status, "%s: %s", tc.name, r.raw)
		assert.Zero(t, st.lists.Load(), "%s: the door lists no base", tc.name)
		assert.EqualValues(t, 1, st.gets.Load(), "%s: one row by the slug", tc.name)
	}

	// A route of each kind that names a base: the store is asked for no listing. A write reads the row again
	// under its own conditions, so the door's read is counted from one upwards here.
	for _, tc := range []struct {
		name, method, path, tok, body string
		want                          int
	}{
		{"a write", methodPOST, "/api/admin/bundles/" + slugOps + "/tasks", restricted, `{"path":"tasks/x","title":"t","body":"b"}`, http.StatusCreated},
		{"a write on a base outside the list", methodPOST, "/api/admin/bundles/" + slugBeta + "/tasks", restricted, `{"path":"tasks/x","title":"t","body":"b"}`, http.StatusNotFound},
		{"a concept listing", methodGET, "/api/admin/bundles/" + slugOps + "/concepts", restricted, "", http.StatusOK},
		{"a file's read", methodGET, "/api/admin/bundles/" + slugOps + "/files/" + strings.Repeat("0", 64), restricted, "", http.StatusNotFound},
		{"a file's read on a base outside the list", methodGET, "/api/admin/bundles/" + slugBeta + "/files/" + strings.Repeat("0", 64), restricted, "", http.StatusNotFound},
		{"an export", methodGET, "/api/admin/bundles/" + slugOps + "/export", restricted, "", http.StatusOK},
		{"the board", methodGET, "/api/admin/bundles/" + slugOps + "/tasks/board", restricted, "", http.StatusOK},
		{"an owner's line", "DELETE", "/api/admin/bundles/" + slugBeta, admin, "", http.StatusOK},
	} {
		st.lists.Store(0)
		st.gets.Store(0)
		r := call(t, h, tc.method, tc.path, tc.tok, tc.body)
		assert.Equal(t, tc.want, r.status, "%s: %s", tc.name, r.raw)
		assert.Zero(t, st.lists.Load(), "%s: the route lists no base", tc.name)
		assert.GreaterOrEqual(t, st.gets.Load(), int64(1), "%s: the base is read by its slug", tc.name)
	}
}
