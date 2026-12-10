package api

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// A query over its bound is refused on both HTTP routes with 400 and a
// detail, and one at the bound is searched with. The public route takes a
// read token: the admin scope does not imply it.
func TestSearchQueryOverItsBoundIsRefusedOnBothRoutes(t *testing.T) {
	svc, h, admin := adminAPI(t)
	reader, _, err := svc.CreateToken(t.Context(), nameTest, "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	at := strings.Repeat("a", service.MaxQueryRunes)
	for _, route := range []struct{ path, token string }{
		{"/api/v1/search?q=", reader},
		{"/api/admin/search?q=", admin},
	} {
		r := call(t, h, methodGET, route.path+at+"a", route.token, "")
		assert.Equal(t, http.StatusBadRequest, r.status, route.path)
		assert.Equal(t, service.ErrQueryTooLong.Error()+", not "+strconv.Itoa(service.MaxQueryRunes+1), r.obj()["detail"], route.path)
		assert.Equal(t, http.StatusOK, call(t, h, methodGET, route.path+at, route.token, "").status, "at the bound: "+route.path)
	}
}
