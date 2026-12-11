package api

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// A query over the bound is cut to it on both HTTP routes: 200 with hits and
// `query_runes`, the length the query had; one at the bound answers without
// the field. A query of nothing but space is refused with 400 as before. The
// public route takes a read token: the admin scope does not imply it.
func TestSearchQueryOverItsBoundIsCutOnBothRoutes(t *testing.T) {
	svc, h, admin := adminAPI(t)
	reader, _, err := svc.CreateToken(t.Context(), nameTest, "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	// The bound counts characters, as the tool's schema counted them: a Cyrillic letter
	// is two bytes, and 8,192 of them are at the bound.
	for _, letter := range []string{"a", "ы"} {
		at := url.QueryEscape(strings.Repeat(letter, service.MaxQueryRunes))
		over := url.QueryEscape(strings.Repeat(letter, service.MaxQueryRunes+1))
		for _, route := range []struct{ path, token string }{
			{"/api/v1/search?q=", reader},
			{"/api/admin/search?q=", admin},
		} {
			r := call(t, h, methodGET, route.path+over, route.token, "")
			assert.Equal(t, http.StatusOK, r.status, route.path+": "+letter)
			assert.EqualValues(t, service.MaxQueryRunes+1, r.obj()["query_runes"], route.path+": "+letter)
			r = call(t, h, methodGET, route.path+at, route.token, "")
			assert.Equal(t, http.StatusOK, r.status, "at the bound: "+route.path+": "+letter)
			_, cut := r.obj()["query_runes"]
			assert.False(t, cut, "a query at the bound names no cut: "+route.path+": "+letter)
		}
	}
	// A query of nothing but space is refused, over the bound as under it.
	for _, q := range []string{"", url.QueryEscape("   "), url.QueryEscape(strings.Repeat(" ", service.MaxQueryRunes+1))} {
		r := call(t, h, methodGET, "/api/v1/search?q="+q, reader, "")
		assert.Equal(t, http.StatusBadRequest, r.status)
		assert.Equal(t, service.ErrInvalidQuery.Error(), r.obj()["detail"])
	}
}

// The document's line for q says the service's bound: the number is read from
// the service, never copied into the description by hand.
func TestSearchQueryDocNamesTheServicesBound(t *testing.T) {
	want := "what to find; over " + withComma(service.MaxQueryRunes) + " characters it is searched as its first " + withComma(service.MaxQueryRunes)
	assert.Equal(t, want, queryDescription())
}
