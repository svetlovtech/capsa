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

// tuesday is the clock of the growth's tests: the service's one, which a read names its week by, the pass runs at
// and the route asks — so no test depends on the day it runs. The last closed week is the Monday eight days
// before it, 2026-12-07; the week before it 2026-11-30.
var tuesday = time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)

// clockOf sets the service's clock at at: the reads, the pass and the route stand under it.
func clockOf(svc *service.Service, at time.Time) {
	svc.Clock(func() time.Time { return at })
}

// The growth answers the list from the record, each read written in the week of the clock. Its readiness is the
// coverage of the record: where no row stands it is not ready and names the reason; a record that began in the week
// before covers both weeks asked, so the last closed week with no read answers ready and no row; and a document read
// five times or more in the last closed week stands with its reads against the week before's and their ratio.
func TestAdminPulseGrowth(t *testing.T) {
	svc, h, admin := adminAPI(t)
	// A token of both scopes reads and writes: the fixture's admin holds the admin scope alone, and write is not read.
	both, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "growth-both", []string{store.ScopeAdmin, store.ScopeRead}, nil)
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
	clockOf(svc, tuesday)
	notReady(call(t, h, http.MethodGet, "/api/admin/pulse/growth", admin, ""))

	// The week before, the Tuesday of it: one read, written in that week by the clock.
	clockOf(svc, tuesday.AddDate(0, 0, -14))
	open(1)
	// The pass under the same clock: nothing older than eight weeks stands, and no row is written by it.
	pass, err := svc.ReadsWeeklyPass(t.Context(), tuesday.AddDate(0, 0, -14))
	require.NoError(t, err)
	assert.Empty(t, pass.Databases, "nothing to prune")
	// To-day's clock: the record began in the week before, so both closed weeks are measured — the last closed one
	// has no row, and the answer is ready and empty, never the reason.
	clockOf(svc, tuesday)
	r := call(t, h, http.MethodGet, "/api/admin/pulse/growth", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	var empty service.GrowthView
	require.NoError(t, json.Unmarshal([]byte(r.raw), &empty))
	assert.True(t, empty.Ready, "ready by the coverage of the record")
	assert.Empty(t, empty.Reason)
	assert.Empty(t, empty.Rows)

	// The last closed week, a Tuesday: six more.
	clockOf(svc, tuesday.AddDate(0, 0, -7))
	open(6)
	clockOf(svc, tuesday)
	r = call(t, h, http.MethodGet, "/api/admin/pulse/growth", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	var got service.GrowthView
	require.NoError(t, json.Unmarshal([]byte(r.raw), &got))
	assert.True(t, got.Ready)
	assert.Empty(t, got.Reason)
	require.Len(t, got.Rows, 1)
	row := got.Rows[0]
	assert.Equal(t, slugOps, row.Bundle)
	assert.Equal(t, path, row.Path)
	assert.Equal(t, float64(6), row.ReadsLastWeek, "the openings of the last closed week: its own row")
	assert.Equal(t, new(1.0), row.ReadsWeekBefore, "the week before's own row")
	assert.Equal(t, new(6.0), row.Growth)
	assert.False(t, row.New)
	assert.Equal(t, service.GrowthWeeks{Last: "2026-12-07", Before: "2026-11-30"}, row.Weeks, "the weeks of the clock, never of the day the test runs")
	assert.NotContains(t, r.raw, "The body of the note", "no body in the answer")
}

// A record that began in the last closed week does not cover the two weeks asked: the route is not ready and names
// the reason, whatever was read in that week.
func TestAdminPulseGrowthIsNotReadyWhereTheRecordBeganInTheLastClosedWeek(t *testing.T) {
	svc, h, admin := adminAPI(t)
	both, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "growth-both", []string{store.ScopeAdmin, store.ScopeRead}, nil)
	require.NoError(t, err)
	writer := &store.Token{Name: nameTest, Scopes: []string{store.ScopeWrite}}
	path := "notes/late"
	_, _, err = svc.PutConcept(t.Context(), writer, slugOps, path, "---\ntype: Note\n---\n# "+path+"\n\nThe body of the note.")
	require.NoError(t, err)
	// Six reads in the last closed week alone, and none before them.
	clockOf(svc, tuesday.AddDate(0, 0, -7))
	for range 6 {
		require.Equal(t, http.StatusOK, call(t, h, http.MethodGet, "/api/admin/bundles/"+slugOps+"/concepts/"+path, both, "").status)
	}
	clockOf(svc, tuesday)
	r := call(t, h, http.MethodGet, "/api/admin/pulse/growth", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	var got service.GrowthView
	require.NoError(t, json.Unmarshal([]byte(r.raw), &got))
	assert.False(t, got.Ready)
	assert.Equal(t, "two closed weeks are needed", got.Reason)
	assert.Empty(t, got.Rows)
}

// The growth follows the pulse: the console's door alone, a credential of the scope read, and a bundle-restricted
// token answered with its own bundles' documents — never refused, never a base it was not given.
func TestAdminPulseGrowthIsTheConsolesAndAnswersARestrictedToken(t *testing.T) {
	svc, h, admin := adminAPI(t)
	// A token of both scopes reads and writes: the fixture's admin holds the admin scope alone, and write is not read.
	both, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "growth-both", []string{store.ScopeAdmin, store.ScopeRead}, nil)
	require.NoError(t, err)
	writer := &store.Token{Name: nameTest, Scopes: []string{store.ScopeWrite}}
	writeOnly, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "growth-writer", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	notes := []struct{ slug, path string }{{slugOps, "notes/ops-growing"}, {slugBeta, "notes/beta-growing"}}
	for _, c := range notes {
		_, _, err = svc.PutConcept(t.Context(), writer, c.slug, c.path, "---\ntype: Note\n---\n# "+c.path+"\n\nThe body of the note.")
		require.NoError(t, err, c.path)
	}
	// Seven reads in the week before the last closed one and ten in the last closed one: the block lists documents
	// read more, so a document read the same in both weeks would be in no row.
	for _, days := range []int{-14, -7} {
		clockOf(svc, tuesday.AddDate(0, 0, days))
		reads := 7
		if days == -7 {
			reads = 10
		}
		for _, c := range notes {
			for range reads {
				require.Equal(t, http.StatusOK, call(t, h, http.MethodGet, "/api/admin/bundles/"+c.slug+"/concepts/"+c.path, both, "").status)
			}
		}
	}
	clockOf(svc, tuesday)

	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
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
	reader, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, call(t, h, http.MethodGet, "/api/admin/pulse/growth", reader, "").status, "the scope read is enough")
}
