package updatecheck

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/httpx"
)

// reply is what an answering server writes.
type reply struct {
	status int
	body   string
}

// answering is a test server that writes its reply to every request, and
// keeps the last request it had; a test changes the reply between checks.
type answering struct {
	server  *httptest.Server
	hits    atomic.Int32
	current atomic.Pointer[reply]
	last    atomic.Pointer[http.Request]
}

func newAnswering(t *testing.T, status int, body string) *answering {
	t.Helper()
	a := &answering{}
	a.answer(status, body)
	a.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.hits.Add(1)
		a.last.Store(r.Clone(r.Context()))
		rp := a.current.Load()
		w.WriteHeader(rp.status)
		_, _ = io.WriteString(w, rp.body)
	}))
	t.Cleanup(a.server.Close)
	return a
}

func (a *answering) answer(status int, body string) {
	a.current.Store(&reply{status: status, body: body})
}

// checker asks this server, of the running version 1.1.0.
func (a *answering) checker(opt ...Option) *Checker {
	return New("1.1.0", true, append([]Option{At(a.server.URL)}, opt...)...)
}

const releaseBody = `{"tag_name":"v1.2.0","html_url":"https://github.com/svetlovtech/capsa/releases/tag/v1.2.0",
	"published_at":"2026-12-01T10:00:00Z","draft":false,"prerelease":false}`

// fixedClock is a clock a test moves by hand.
func fixedClock(t *testing.T, start time.Time) (func() time.Time, *time.Time) {
	t.Helper()
	now := start
	return func() time.Time { return now }, &now
}

// One GET, the headers of the page and nothing else: no token, no body, the version in the User-Agent.
func TestCheckReadsTheLatestRelease(t *testing.T) {
	a := newAnswering(t, http.StatusOK, releaseBody)
	clock, _ := fixedClock(t, time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC))
	c := a.checker(WithClock(clock))
	require.Equal(t, "unchecked", c.State().Name(), "nothing was asked yet")

	require.NoError(t, c.Check(t.Context()))
	req := a.last.Load()
	assert.Equal(t, http.MethodGet, req.Method)
	assert.Equal(t, "application/vnd.github+json", req.Header.Get("Accept"))
	assert.Equal(t, "2026-03-10", req.Header.Get("X-GitHub-Api-Version"))
	assert.Equal(t, "capsa/1.1.0", req.Header.Get("User-Agent"))
	assert.Empty(t, req.Header.Get("Authorization"), "no token is sent")
	assert.Zero(t, req.ContentLength, "no body is sent")

	state := c.State()
	assert.Equal(t, "ok", state.Name())
	assert.True(t, state.On)
	assert.Equal(t, "1.1.0", state.Current)
	assert.Equal(t, &Release{Tag: "v1.2.0", URL: "https://github.com/svetlovtech/capsa/releases/tag/v1.2.0",
		PublishedAt: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}, state.Latest)
	assert.Equal(t, clock(), state.CheckedAt)
	assert.Empty(t, state.Failure)
	assert.True(t, state.Newer(), "1.2.0 is greater than 1.1.0")
	assert.Equal(t, state.Latest, c.Latest())
}

// A failure is silence: no error, the state `failed`, the class of the failure and the moment.
func TestCheckFailsSilently(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   Failure
	}{
		{"the rate limit's 403", http.StatusForbidden, `{"message":"API rate limit exceeded"}`, FailureStatus},
		{"the rate limit's 429", http.StatusTooManyRequests, `{"message":"secondary rate limit"}`, FailureStatus},
		{"no release yet", http.StatusNotFound, `{"message":"Not Found"}`, FailureStatus},
		{"a server's error", http.StatusInternalServerError, `{"message":"Server Error"}`, FailureStatus},
		{"a body that is not JSON", http.StatusOK, `<html>`, FailureShape},
		{"a body with no tag", http.StatusOK, `{"html_url":"https://github.com/x"}`, FailureShape},
		{"an empty body", http.StatusOK, ``, FailureShape},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clock, _ := fixedClock(t, time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC))
			c := newAnswering(t, tt.status, tt.body).checker(WithClock(clock))

			require.NoError(t, c.Check(t.Context()), "a failed check is not an error")

			state := c.State()
			assert.Equal(t, "failed", state.Name())
			assert.Equal(t, tt.want, state.Failure)
			assert.Equal(t, clock(), state.CheckedAt)
			assert.Nil(t, state.Latest, "nothing was read")
			assert.False(t, state.Newer())
		})
	}
}

// A server that never answers, and a client that waits less than the default:
// the check ends in the class `timeout`. The test needs the timeout to fire,
// not a length of time.
func TestCheckTimesOut(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done() // until the client gives up
	}))
	t.Cleanup(server.Close)
	c := New("1.1.0", true, At(server.URL), withClient(&http.Client{Timeout: 100 * time.Millisecond}))

	require.NoError(t, c.Check(t.Context()))
	assert.Equal(t, FailureTimeout, c.State().Failure)
	assert.Nil(t, c.Latest())
}

// A host that cannot be reached is a class of its own: neither a timeout nor an answer.
func TestCheckWhenGitHubIsUnreachable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	server.Close() // nobody listens on the address now
	c := New("1.1.0", true, At(server.URL))

	require.NoError(t, c.Check(t.Context()))
	assert.Equal(t, FailureUnreachable, c.State().Failure)
	assert.Equal(t, "failed", c.State().Name())
}

// The versions are compared as versions: a `dev` build and a tag that is no version are never behind.
func TestNewer(t *testing.T) {
	for _, tt := range []struct{ current, tag string }{
		{"0.3.8", "v0.3.9"}, {"v0.3.8", "0.3.9"}, {"0.3.8", "0.4.0"}, {"0.3.8", "1.0.0"},
	} {
		assert.True(t, Newer(tt.current, tt.tag), "%s < %s", tt.current, tt.tag)
	}
	for _, tt := range []struct{ current, tag string }{
		{"0.3.8", "v0.3.8"}, {"0.3.8", "v0.3.7"}, {"dev", "v1.0.0"}, {"0.3.8", "nightly"}, {"0.3.8", "v0.4.0-rc1"},
		{"0.3", "0.4"}, {"0.3.8", "0.3.8.1"}, {"0.3.8", "x.4.0"}, {"", ""}, {"0.3.8", ""}, {"0.3.8", "1.2.9999999"},
	} {
		assert.False(t, Newer(tt.current, tt.tag), "%s is not behind %s", tt.current, tt.tag)
	}
}

// The last release read stands after a failure, with the class and the moment of it.
func TestTheLastReleaseStandsAfterAFailure(t *testing.T) {
	a := newAnswering(t, http.StatusOK, releaseBody)
	clock, now := fixedClock(t, time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC))
	c := a.checker(WithClock(clock))
	require.NoError(t, c.Check(t.Context()))
	read := c.Latest()

	*now = now.Add(time.Minute)
	a.answer(http.StatusForbidden, `{"message":"API rate limit exceeded"}`)
	require.NoError(t, c.Check(t.Context()))

	state := c.State()
	assert.Equal(t, "failed", state.Name())
	assert.Equal(t, FailureStatus, state.Failure)
	assert.Equal(t, read, state.Latest)
	assert.True(t, state.Newer())

	*now = now.Add(time.Minute)
	a.answer(http.StatusOK, `{"tag_name":"v1.1.0","html_url":"https://github.com/svetlovtech/capsa/releases/tag/v1.1.0"}`)
	require.NoError(t, c.Check(t.Context()))
	state = c.State()
	assert.Equal(t, "ok", state.Name(), "an answered check clears the failure")
	assert.Empty(t, state.Failure)
	assert.False(t, state.Newer(), "1.1.0 is the running version")
	assert.Zero(t, state.Latest.PublishedAt, "a missing published_at is no failure")
}

// At most one check leaves a minute, whatever asked: inside it the refusal
// carries the time to wait and is a 429; nothing is asked.
func TestCheckIsAskedAtMostOnceAMinute(t *testing.T) {
	a := newAnswering(t, http.StatusOK, releaseBody)
	clock, now := fixedClock(t, time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC))
	c := a.checker(WithClock(clock))

	require.NoError(t, c.Check(t.Context()))
	assert.EqualValues(t, 1, a.hits.Load())

	*now = now.Add(30 * time.Second)
	err := c.Check(t.Context())
	require.ErrorIs(t, err, ErrTooSoon)
	assert.Equal(t, 30*time.Second, RetryAfter(err))
	code, ok := httpx.StatusCodeOf(err)
	require.True(t, ok, "the refusal carries its HTTP status")
	assert.Equal(t, http.StatusTooManyRequests, code)
	assert.Zero(t, RetryAfter(errors.New("another error")))
	assert.EqualValues(t, 1, a.hits.Load(), "nothing was asked")

	*now = now.Add(31 * time.Second)
	require.NoError(t, c.Check(t.Context()))
	assert.EqualValues(t, 2, a.hits.Load())
	assert.Equal(t, "ok", c.State().Name())
}

// The schedule asks a minute after the start, then every 24 hours, and stops with its context.
func TestRunAsksAMinuteAfterTheStartThenEveryDay(t *testing.T) {
	a := newAnswering(t, http.StatusOK, releaseBody)
	clock, now := fixedClock(t, time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC))
	c := a.checker(WithClock(clock))
	ticks := make(chan time.Time)
	waits := make(chan time.Duration, 4)
	c.after = func(d time.Duration) <-chan time.Time {
		*now = now.Add(d) // the wait passes on the set clock too, as it would on the real one
		waits <- d
		return ticks
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Run(ctx)
	}()

	for i, want := range []time.Duration{time.Minute, 24 * time.Hour, 24 * time.Hour} {
		require.Equal(t, want, <-waits, "wait %d", i+1)
		ticks <- time.Time{}
		require.Eventually(t, func() bool { return a.hits.Load() == int32(i+1) }, 5*time.Second, time.Millisecond)
	}
	assert.Equal(t, "ok", c.State().Name())

	cancel()
	<-done
}

// A check that is off asks nothing, however it is called; a nil checker is off too.
func TestACheckThatIsOffAsksNothing(t *testing.T) {
	a := newAnswering(t, http.StatusOK, releaseBody)
	off := New("1.1.0", false, At(a.server.URL))

	off.Run(t.Context())
	require.NoError(t, off.Check(t.Context()))
	assert.EqualValues(t, 0, a.hits.Load())
	assert.Equal(t, "off", off.State().Name())
	assert.Equal(t, "1.1.0", off.State().Current)
	assert.Nil(t, off.Latest())

	var nobody *Checker
	nobody.Run(t.Context())
	require.NoError(t, nobody.Check(t.Context()))
	assert.Equal(t, State{}, nobody.State())
	assert.Nil(t, nobody.Latest())
}

// What a test sets nothing: GitHub's address, five seconds, a minute, then a day.
func TestDefaults(t *testing.T) {
	c := New("1.1.0", true)
	assert.Equal(t, "https://api.github.com/repos/svetlovtech/capsa/releases/latest", c.address)
	assert.Equal(t, DefaultAddress, c.address)
	assert.Equal(t, 5*time.Second, c.client.Timeout)
	assert.Equal(t, DefaultTimeout, c.client.Timeout)
	assert.Equal(t, time.Minute, c.first)
	assert.Equal(t, 24*time.Hour, c.every)
}

// A cancelled context is the caller's end: the check is not recorded as a failure.
func TestACancelledCheckIsNotAFailure(t *testing.T) {
	var started atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		started.Add(1)
		<-r.Context().Done() // until the caller gives up
	}))
	t.Cleanup(server.Close)
	c := New("1.1.0", true, At(server.URL))

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error)
	go func() { done <- c.Check(ctx) }()
	require.Eventually(t, func() bool { return started.Load() == 1 }, 5*time.Second, time.Millisecond)
	cancel()
	require.ErrorIs(t, <-done, context.Canceled)

	state := c.State()
	assert.Equal(t, "unchecked", state.Name())
	assert.Empty(t, state.Failure)
}

// withClient is the client a check is made with: the tests' door to the checker's client. Production builds the
// checker with its own.
func withClient(client *http.Client) Option {
	return func(c *Checker) { c.client = client }
}
