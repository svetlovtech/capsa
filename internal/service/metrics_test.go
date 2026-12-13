package service

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/metrics"
	"github.com/svetlovtech/capsa/internal/store"
)

// seriesOf reads a body of the text format: each series' value by its whole name, labels included.
func seriesOf(t *testing.T) map[string]float64 {
	t.Helper()
	out := map[string]float64{}
	for line := range strings.SplitSeq(strings.TrimSuffix(string(metrics.Default().Body()), "\n"), "\n") {
		if strings.HasPrefix(line, "#") {
			continue
		}
		name, value, found := strings.Cut(line, " ")
		require.True(t, found, "a value on the line %q", line)
		v, err := strconv.ParseFloat(value, 64)
		require.NoError(t, err, "the value on the line %q", line)
		out[name] = v
	}
	return out
}

// deadProvider is a provider that answers nothing: every call fails with a message of its own.
type deadProvider struct{ *embedtest.Fake }

func (deadProvider) Embed(context.Context, []string, embed.Kind) ([][]float32, error) {
	return nil, errors.New("a provider's message nobody scrapes")
}

// A search is counted by its door and by the mode that answered; a fallback by the class of its reason. The door is
// the transport's name and never a request's; the answer's texts — the query, the provider's message — stand in no
// series.
func TestSearchesAreCountedByDoorAndMode(t *testing.T) {
	f := newServiceFixture(t)
	quiet := f.svc.logger
	none := f.svc
	cached := New(f.repo, embedtest.NewFake(store.VectorDim), quiet, Config{})
	dead := New(f.repo, deadProvider{embedtest.NewFake(store.VectorDim)}, quiet, Config{})
	tok := token(t, none, store.ScopeRead)
	const query, message = "a query nobody scrapes", "a provider's message nobody scrapes"
	run := func(svc *Service, door, mode string) {
		t.Helper()
		_, err := svc.Search(t.Context(), tok, &Query{Text: query, Door: door, Mode: mode})
		require.NoError(t, err)
	}

	before := seriesOf(t)
	run(none, DoorMCP, ModeHybrid)
	run(none, DoorAdmin, ModeWord)
	run(cached, DoorAPI, ModeHybrid)
	run(dead, DoorMCP, ModeVector)
	run(dead, DoorAPI, ModeHybrid)
	run(cached, "", ModeWord)
	after := seriesOf(t)

	for name, want := range map[string]float64{
		`capsa_search_requests_total{door="mcp",mode="fts"}`:                                      2, // no provider, then the provider's failure
		`capsa_search_requests_total{door="admin",mode="fts"}`:                                    1, // the words asked for
		`capsa_search_requests_total{door="api",mode="hybrid"}`:                                   1,
		`capsa_search_requests_total{door="api",mode="fts"}`:                                      1,
		`capsa_search_requests_total{door="other",mode="fts"}`:                                    1,
		`capsa_search_requests_fallback_total{door="mcp",mode="fts",reason="no_provider"}`:        1,
		`capsa_search_requests_fallback_total{door="mcp",mode="fts",reason="provider_failed"}`:    1,
		`capsa_search_requests_fallback_total{door="api",mode="fts",reason="provider_failed"}`:    1,
		`capsa_search_requests_fallback_total{door="admin",mode="fts",reason="no_provider"}`:      0, // the words were asked for
		`capsa_search_requests_fallback_total{door="api",mode="hybrid",reason="provider_failed"}`: 0,
	} {
		assert.InDelta(t, want, after[name]-before[name], 0, name)
	}
	body := string(metrics.Default().Body())
	assert.NotContains(t, body, query)
	assert.NotContains(t, body, message)
}

// A lease is counted by what released it: the holder's release, a completion, a failure and the janitor's pass.
func TestLeaseReleasesAreCountedByTheirReason(t *testing.T) {
	f := newServiceFixtureIn(t, "kb", Config{TaskLease: 10 * time.Minute})
	svc := f.svc
	worker := token(t, svc, store.ScopeWrite)
	const expired = "tasks/expired"
	for _, p := range []string{taskPathA, taskPathB, taskPathC, expired} {
		_, err := svc.TaskCreate(t.Context(), worker, "kb", TaskInput{Path: p, Title: p})
		require.NoError(t, err)
	}
	claim := func(path string) {
		t.Helper()
		_, err := svc.ClaimTask(t.Context(), worker, "kb", path, "")
		require.NoError(t, err)
	}

	before := seriesOf(t)
	claim(taskPathA)
	_, err := svc.ReleaseTask(t.Context(), worker, "kb", taskPathA, "")
	require.NoError(t, err)
	claim(taskPathB)
	_, err = svc.CompleteTask(t.Context(), worker, "kb", taskPathB, "")
	require.NoError(t, err)
	claim(taskPathC)
	_, err = svc.FailTask(t.Context(), worker, "kb", taskPathC, "", "a reason nobody scrapes")
	require.NoError(t, err)
	claim(expired)
	f.expire(t, expired)
	n, err := svc.ReleaseExpiredTasks(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	after := seriesOf(t)

	for reason, want := range map[string]float64{releaseReleased: 1, releaseCompleted: 1, releaseFailed: 1, releaseExpired: 1} {
		assert.InDelta(t, want, after[`capsa_lease_releases_total{reason="`+reason+`"}`]-before[`capsa_lease_releases_total{reason="`+reason+`"}`], 0, reason)
	}
	// The claims hold no count, and the reason of the failure is content: it stands in no series.
	for line := range after {
		assert.NotContains(t, line, "a reason nobody scrapes")
	}
}

// The two counts a scrape reads are the store's, for the configured identity alone.
func TestTheStoreIsCountedForAScrape(t *testing.T) {
	f := newServiceFixture(t)
	pending, err := f.svc.PendingChunks(t.Context())
	require.NoError(t, err)
	stale, err := f.svc.StaleEmbeddings(t.Context())
	require.NoError(t, err)
	assert.Zero(t, pending, "an empty store waits for nothing")
	assert.Zero(t, stale)
}
