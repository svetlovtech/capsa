package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The growth answers the list from the record: before two closed weeks stand it is not ready and names the reason;
// with them, a document read five times or more in the last closed week stands with its reads — and with no ratio
// while the week before that one is not recorded.
func TestAdminPulseGrowth(t *testing.T) {
	svc, h, admin := adminAPI(t)
	// A token of both scopes reads and writes: the fixture's admin holds the admin scope alone, and write is not read.
	both, _, err := svc.CreateToken(t.Context(), nameTest, "growth-both", []string{store.ScopeAdmin, store.ScopeRead}, nil)
	require.NoError(t, err)
	writer := &store.Token{Name: nameTest, Scopes: []string{store.ScopeWrite}}
	path := "notes/growing"
	_, _, err = svc.PutConcept(t.Context(), writer, slugOps, path, "---\ntype: Note\n---\n# "+path+"\n\nThe body of the note.")
	require.NoError(t, err)
	open := func(n int) {
		for range n {
			require.Equal(t, http.StatusOK, call(t, h, http.MethodGet, "/api/admin/bundles/"+slugOps+"/concepts/"+path, both, "").status)
		}
	}
	notReady := func(r resp) {
		require.Equal(t, http.StatusOK, r.status, r.raw)
		var got service.GrowthView
		require.NoError(t, json.Unmarshal([]byte(r.raw), &got))
		assert.False(t, got.Ready)
		assert.Equal(t, "two closed weeks are needed", got.Reason)
		assert.Empty(t, got.Rows)
	}

	// Nothing is recorded: no week stands.
	notReady(call(t, h, http.MethodGet, "/api/admin/pulse/growth", admin, ""))
	open(1)
	// The pass, a week ago: the week before the last closed one is the baseline.
	_, err = svc.ReadsWeeklyPass(t.Context(), time.Now().AddDate(0, 0, -7))
	require.NoError(t, err)
	notReady(call(t, h, http.MethodGet, "/api/admin/pulse/growth", admin, ""))

	open(6)
	_, err = svc.ReadsWeeklyPass(t.Context(), time.Now())
	require.NoError(t, err)
	r := call(t, h, http.MethodGet, "/api/admin/pulse/growth", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	var got service.GrowthView
	require.NoError(t, json.Unmarshal([]byte(r.raw), &got))
	assert.True(t, got.Ready)
	assert.Empty(t, got.Reason)
	require.Len(t, got.Rows, 1)
	row := got.Rows[0]
	assert.Equal(t, slugOps, row.Bundle)
	assert.Equal(t, path, row.Path)
	assert.Equal(t, float64(6), row.ReadsLastWeek, "the openings of the last closed week")
	assert.Nil(t, row.ReadsWeekBefore, "the week before is the baseline: its reads are not measured")
	assert.Nil(t, row.Growth, "and no ratio is dressed against it")
	assert.False(t, row.New)
	now := service.WeekStart(time.Now())
	assert.Equal(t, service.GrowthWeeks{Last: now.AddDate(0, 0, -7).Format("2006-01-02"), Before: now.AddDate(0, 0, -14).Format("2006-01-02")}, row.Weeks)
	assert.NotContains(t, r.raw, "The body of the note", "no body in the answer")
}

// The growth follows the pulse: the console's door alone, a credential of the scope read, and a bundle-restricted
// token answered with its own bundles' documents — never refused, never a base it was not given.
func TestAdminPulseGrowthIsTheConsolesAndAnswersARestrictedToken(t *testing.T) {
	svc, h, admin := adminAPI(t)
	// A token of both scopes reads and writes: the fixture's admin holds the admin scope alone, and write is not read.
	both, _, err := svc.CreateToken(t.Context(), nameTest, "growth-both", []string{store.ScopeAdmin, store.ScopeRead}, nil)
	require.NoError(t, err)
	writer := &store.Token{Name: nameTest, Scopes: []string{store.ScopeWrite}}
	writeOnly, _, err := svc.CreateToken(t.Context(), nameTest, "growth-writer", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	for _, c := range []struct{ slug, path string }{{slugOps, "notes/ops-growing"}, {slugBeta, "notes/beta-growing"}} {
		_, _, err := svc.PutConcept(t.Context(), writer, c.slug, c.path, "---\ntype: Note\n---\n# "+c.path+"\n\nThe body of the note.")
		require.NoError(t, err, c.path)
		for range 7 {
			require.Equal(t, http.StatusOK, call(t, h, http.MethodGet, "/api/admin/bundles/"+c.slug+"/concepts/"+c.path, both, "").status)
		}
	}
	_, err = svc.ReadsWeeklyPass(t.Context(), time.Now().AddDate(0, 0, -7))
	require.NoError(t, err)
	for _, c := range []struct{ slug, path string }{{slugOps, "notes/ops-growing"}, {slugBeta, "notes/beta-growing"}} {
		for range 7 {
			require.Equal(t, http.StatusOK, call(t, h, http.MethodGet, "/api/admin/bundles/"+c.slug+"/concepts/"+c.path, both, "").status)
		}
	}
	_, err = svc.ReadsWeeklyPass(t.Context(), time.Now())
	require.NoError(t, err)

	restricted, _, err := svc.CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	r := call(t, h, http.MethodGet, "/api/admin/pulse/growth", restricted, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	var got service.GrowthView
	require.NoError(t, json.Unmarshal([]byte(r.raw), &got))
	require.True(t, got.Ready)
	require.Len(t, got.Rows, 1, "the base it was given alone")
	assert.Equal(t, "notes/ops-growing", got.Rows[0].Path)
	assert.NotContains(t, r.raw, "beta", "a base it was not given is not named")

	assert.Equal(t, http.StatusNotFound, call(t, h, http.MethodGet, "/api/v1/pulse/growth", admin, "").status, "the console alone")
	assert.Equal(t, http.StatusUnauthorized, call(t, h, http.MethodGet, "/api/admin/pulse/growth", "", "").status)
	assert.Equal(t, http.StatusForbidden, call(t, h, http.MethodGet, "/api/admin/pulse/growth", writeOnly, "").status, "write is not read")
	reader, _, err := svc.CreateToken(t.Context(), nameTest, "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, call(t, h, http.MethodGet, "/api/admin/pulse/growth", reader, "").status, "the scope read is enough")
}
