package api

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/svetlovtech/capsa/internal/service"
)

// A query over its bound is refused on both HTTP routes with 400 and a
// detail, and one at the bound is searched with.
func TestSearchQueryOverItsBoundIsRefusedOnBothRoutes(t *testing.T) {
	_, h, admin := adminAPI(t)
	at := strings.Repeat("a", service.MaxQueryRunes)
	for _, route := range []string{"/api/v1/search?q=", "/api/admin/search?q="} {
		r := call(t, h, methodGET, route+at+"a", admin, "")
		assert.Equal(t, http.StatusBadRequest, r.status, route)
		assert.Equal(t, service.ErrQueryTooLong.Error()+", not "+strconv.Itoa(service.MaxQueryRunes+1), r.obj()["detail"], route)
		assert.Equal(t, http.StatusOK, call(t, h, methodGET, route+at, admin, "").status, "at the bound: "+route)
	}
}
