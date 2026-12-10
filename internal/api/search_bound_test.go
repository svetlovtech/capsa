package api

import (
	"net/http"
	"net/url"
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
	// The bound counts characters, as the tool's schema does: a Cyrillic letter
	// is two bytes, and 8,192 of them are at the bound.
	for _, letter := range []string{"a", "ы"} {
		at := url.QueryEscape(strings.Repeat(letter, service.MaxQueryRunes))
		over := url.QueryEscape(strings.Repeat(letter, service.MaxQueryRunes+1))
		for _, route := range []struct{ path, token string }{
			{"/api/v1/search?q=", reader},
			{"/api/admin/search?q=", admin},
		} {
			r := call(t, h, methodGET, route.path+over, route.token, "")
			assert.Equal(t, http.StatusBadRequest, r.status, route.path+": "+letter)
			assert.Equal(t, service.ErrQueryTooLong.Error()+", not "+strconv.Itoa(service.MaxQueryRunes+1), r.obj()["detail"], route.path+": "+letter)
			assert.Equal(t, http.StatusOK, call(t, h, methodGET, route.path+at, route.token, "").status, "at the bound: "+route.path+": "+letter)
		}
	}
}

// The document's line for q says the service's bound: the number is read from
// the service, never copied into the description by hand.
func TestSearchQueryDocNamesTheServicesBound(t *testing.T) {
	assert.Equal(t, "what to find: 1 to "+withComma(service.MaxQueryRunes)+" characters", queryDescription())
}
