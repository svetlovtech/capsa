package api

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The funnel's route answers a bundle's queue counted — the waiting episodes
// by age, the marks' episodes by outcome and by day — as identifiers and
// counters: no episode's text. A bundle outside the token's list answers 404,
// like an unknown one; the window is a day at least and a year at most.
func TestAdminFunnel(t *testing.T) {
	svc, h, admin := adminAPI(t)
	writer := &store.Token{Name: nameTest, Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	_, _, err := svc.PutConcept(t.Context(), writer, slugOps, "notes/a", "---\ntype: Note\n---\n# Title\n\nThe body of the note.\n")
	require.NoError(t, err)
	ids := map[string][]int64{}
	for _, slug := range []string{slugOps, slugBeta} {
		for _, text := range []string{"zzzfunnel one", "zzzfunnel two"} {
			id, err := svc.Remember(t.Context(), writer, slug, text)
			require.NoError(t, err, slug)
			ids[slug] = append(ids[slug], id)
		}
	}
	_, err = svc.Consolidate(t.Context(), writer, slugOps, ids[slugOps][:1], service.OutcomeApplied, []string{"notes/a"}, "")
	require.NoError(t, err)
	_, err = svc.Consolidate(t.Context(), writer, slugBeta, ids[slugBeta], service.OutcomeNoop, nil, "")
	require.NoError(t, err)

	r := call(t, h, methodGET, "/api/admin/bundles/ops/episodes/funnel", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	fun := r.obj()
	assert.Equal(t, slugOps, fun["bundle"])
	assert.InDelta(t, float64(1), fun["waiting"], 0, "one of the two still waits")
	assert.InDelta(t, float64(1), fun["marks"], 0)
	assert.Equal(t, map[string]any{"applied": float64(1)}, fun["outcomes"], "the other bundle's noop is in no count")
	assert.Equal(t, false, fun["cut"])
	ages := fun["ages"].([]any)
	require.Len(t, ages, 4, "under a day, a day to a week, a week to a month, over a month")
	assert.Equal(t, "under_a_day", ages[0].(map[string]any)["age"])
	assert.InDelta(t, float64(1), ages[0].(map[string]any)["count"], 0)
	assert.Equal(t, "over_a_month", ages[3].(map[string]any)["age"])
	days := fun["days"].([]any)
	assert.Len(t, days, service.DefaultFunnelDays, "the empty days are among them")
	assert.NotEmpty(t, fun["oldest_at"], "the age of the oldest is named")
	held := 0
	for _, d := range days {
		day := d.(map[string]any)
		held += int(day["total"].(float64))
	}
	assert.Equal(t, 1, held, "the episode that came out is on one day of the window")
	assert.NotContains(t, r.raw, "zzzfunnel", "no episode's text in the counts")
	assert.NotContains(t, r.raw, "The body of the note", "no body in the counts")

	for _, c := range []struct {
		query string
		days  int
	}{{"?days=7", 7}, {"?days=-5", 1}, {"?days=999999", service.MaxFunnelDays}} {
		r = call(t, h, methodGET, "/api/admin/bundles/ops/episodes/funnel"+c.query, admin, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		assert.Len(t, r.obj()["days"].([]any), c.days, c.query)
	}

	// A bundle outside the token's list is in no count: it answers like an
	// unknown one.
	restricted, _, err := svc.CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	r = call(t, h, methodGET, "/api/admin/bundles/ops/episodes/funnel", restricted, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.InDelta(t, float64(1), r.obj()["waiting"], 0)
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/bundles/beta/episodes/funnel", restricted, "").status)
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/bundles/missing/episodes/funnel", admin, "").status)

	reader, _, err := svc.CreateToken(t.Context(), nameTest, "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, call(t, h, methodGET, "/api/admin/bundles/ops/episodes/funnel", reader, "").status, "the admin scope")
	assert.Equal(t, http.StatusUnauthorized, call(t, h, methodGET, "/api/admin/bundles/ops/episodes/funnel", "", "").status)
}
