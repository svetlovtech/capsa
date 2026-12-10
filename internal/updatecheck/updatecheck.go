// Package updatecheck says whether a newer release of capsa is out. It is the
// one call capsa makes on its own to a third party: one HTTPS GET to
// https://api.github.com/repos/svetlovtech/capsa/releases/latest — no token,
// no body; the User-Agent names capsa and its version, and nothing of the
// installation leaves the host. `capsa serve` asks a minute after its start
// and then every 24 hours, and the admin API asks on demand, at most once a
// minute; the answer lives in memory, so a restart checks again. A failure is
// silence: the state says `failed` with the class of the failure, and the last
// release read stands.
//
// GitHub's REST page «Get the latest release», read 2026-12-09: the path
// above; `Accept: application/vnd.github+json` and the API's version
// `2026-03-10`; «the latest release is the most recent non-prerelease,
// non-draft release, sorted by the created_at attribute»; the answer carries
// `tag_name`, `html_url` and `published_at`; 200, or 404 when there is none.
// Without a token a call is limited to 60 an hour for one address («Rate
// limits for the REST API», the same day); over it GitHub answers 403 or 429.
package updatecheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/svetlovtech/capsa/internal/httpx"
)

// DefaultAddress is GitHub's latest release of capsa: what a check asks when a test sets no address.
const DefaultAddress = "https://api.github.com/repos/svetlovtech/capsa/releases/latest"

// DefaultTimeout is how long a check waits for GitHub's answer.
const DefaultTimeout = 5 * time.Second

const (
	// firstCheck is how long after the start the first check is made.
	firstCheck = time.Minute
	// checkInterval is how often the schedule asks again.
	checkInterval = 24 * time.Hour
	// askInterval is the least time between two checks, whatever asked.
	askInterval = time.Minute
	// githubAPIVersion is the REST API's version the request names.
	githubAPIVersion = "2026-03-10"
	// answerLimit bounds the body read: a release with its notes is a few KiB.
	answerLimit = 1 << 20
	// versionParts is how many numbers a version has: major, minor and patch.
	versionParts = 3
	// partWidth is the bits one number of a version takes once packed.
	partWidth = 20
)

// Failure is the class of a failed check: never a message, which can echo an address.
type Failure string

const (
	// FailureTimeout: no answer in five seconds.
	FailureTimeout Failure = "timeout"
	// FailureUnreachable: GitHub was not reached at all.
	FailureUnreachable Failure = "unreachable"
	// FailureStatus: an answer that is not 200 — the rate limit's 403 or 429 among them.
	FailureStatus Failure = "status"
	// FailureShape: an answer that does not parse as a release.
	FailureShape Failure = "shape"
)

// Release is what a check reads of GitHub's latest release.
type Release struct {
	Tag         string    `json:"tag"`
	URL         string    `json:"url"`
	PublishedAt time.Time `json:"published_at"`
}

// State is what a checker knows of the latest release.
type State struct {
	// On is false when the check is off: nothing is asked and nothing is known.
	On bool
	// Current is the version this binary says it is.
	Current string
	// Latest is the last release a check read: nil until one did, and it stands after a failed check.
	Latest *Release
	// CheckedAt is when the last check ended, answered or failed; zero when none was made.
	CheckedAt time.Time
	// Failure is the class of the last check's failure; "" when it answered.
	Failure Failure
}

// Name is the state as the admin API answers it: off, unchecked, ok or failed.
func (s State) Name() string {
	switch {
	case !s.On:
		return "off"
	case s.CheckedAt.IsZero():
		return "unchecked"
	case s.Failure != "":
		return "failed"
	default:
		return "ok"
	}
}

// Newer tells whether the latest release read is a greater version than the running one.
func (s State) Newer() bool {
	return s.Latest != nil && Newer(s.Current, s.Latest.Tag)
}

// Newer tells whether tag is a greater version than current: only when both
// parse as major.minor.patch — a leading `v` is allowed — so a build that says
// `dev` is never told it is behind, and a prerelease's tag is never a newer release.
func Newer(current, tag string) bool {
	running, ok := pack(current)
	if !ok {
		return false
	}
	release, ok := pack(tag)
	return ok && release > running
}

// pack reads a version as one number, its parts side by side.
func pack(version string) (uint64, bool) {
	parts := strings.Split(strings.TrimPrefix(version, "v"), ".")
	if len(parts) != versionParts {
		return 0, false
	}
	var packed uint64
	for _, part := range parts {
		digits, ok := digitsOf(part)
		if !ok {
			return 0, false
		}
		packed = packed<<partWidth | digits
	}
	return packed, true
}

// digitsOf reads a part of a version: whole numbers alone, small enough to sit in their width.
func digitsOf(part string) (uint64, bool) {
	if part == "" || len(part) > 6 {
		return 0, false
	}
	for _, r := range part {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseUint(part, 10, partWidth)
	return n, err == nil
}

// ErrTooSoon is the refusal of a check asked inside a minute of the last one: nothing was asked.
var ErrTooSoon = errors.New("a release check was made less than a minute ago")

// Checker asks GitHub about the latest release and keeps what it read. A nil
// checker is off: nothing is asked, and its state says so.
type Checker struct {
	current   string
	on        bool
	address   string
	client    *http.Client
	clock     func() time.Time
	after     func(time.Duration) <-chan time.Time
	first     time.Duration
	every     time.Duration
	mu        sync.Mutex
	latest    *Release
	checkedAt time.Time
	failure   Failure
	// lastAsk is when the last check started: the throttle counts from it.
	lastAsk time.Time
}

// Option replaces a part of a checker that a test sets.
type Option func(*Checker)

// At is the address asked for the latest release: a test server's.
func At(address string) Option {
	return func(c *Checker) { c.address = address }
}

// WithClient is the client a check is made with.
func WithClient(client *http.Client) Option {
	return func(c *Checker) { c.client = client }
}

// WithClock is the clock a check is stamped with and the throttle counts by.
func WithClock(clock func() time.Time) Option {
	return func(c *Checker) { c.clock = clock }
}

// New builds the checker of the running version. A check that is off asks
// nothing, however it is called, and its state says so.
func New(current string, on bool, opt ...Option) *Checker {
	c := &Checker{
		current: current,
		on:      on,
		address: DefaultAddress,
		client:  &http.Client{Timeout: DefaultTimeout, CheckRedirect: noRedirect},
		clock:   time.Now,
		after:   time.After,
		first:   firstCheck,
		every:   checkInterval,
	}
	for _, o := range opt {
		o(c)
	}
	// Whoever built the client, a redirect is not followed: the check reaches GitHub and no other.
	c.client.CheckRedirect = noRedirect
	return c
}

// noRedirect makes a 3xx an answer like any other: the Location is never followed.
func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// State is what the checker knows now.
func (c *Checker) State() State {
	if c == nil {
		return State{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return State{On: c.on, Current: c.current, Latest: c.latest, CheckedAt: c.checkedAt, Failure: c.failure}
}

// Latest is the last release a check read: nil until one did, and for a check that is off.
func (c *Checker) Latest() *Release {
	return c.State().Latest
}

// Check asks GitHub now and keeps what it answered — the release read, or
// the class of the failure, which is never an error. At most one check leaves
// a minute, whatever asked: inside the minute it answers ErrTooSoon — 429 on
// the route — and asks nothing. A nil checker or an off one is no error and asks nothing.
func (c *Checker) Check(ctx context.Context) error {
	if c == nil || !c.on {
		return nil
	}
	if err := c.reserve(); err != nil {
		return err
	}
	release, failure, err := c.ask(ctx)
	if err != nil {
		return err // the caller's context ended, or the address is no URL: nothing is recorded
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if release != nil {
		c.latest = release
	}
	c.failure, c.checkedAt = failure, c.clock()
	return nil
}

// reserve takes the minute's check, or answers that it is taken.
func (c *Checker) reserve() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.clock()
	if !c.lastAsk.IsZero() && now.Sub(c.lastAsk) < askInterval {
		return newTooSoon(askInterval - now.Sub(c.lastAsk))
	}
	c.lastAsk = now
	return nil
}

// Run is the schedule of `capsa serve`: the first check a minute after the
// start, then one every 24 hours, until ctx is done. A check that is off returns at once.
func (c *Checker) Run(ctx context.Context) {
	if c == nil || !c.on {
		return
	}
	for wait := c.first; ; wait = c.every {
		select {
		case <-ctx.Done():
			return
		case <-c.after(wait):
		}
		if err := c.Check(ctx); err != nil && ctx.Err() != nil {
			return
		}
	}
}

// ask makes the one request: the release read, or the class of the failure. An
// error is the caller's: its context ended, or the address is no URL.
func (c *Checker) ask(ctx context.Context) (*Release, Failure, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.address, http.NoBody)
	if err != nil {
		return nil, "", fmt.Errorf("the address of the release check: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", githubAPIVersion)
	req.Header.Set("User-Agent", "capsa/"+c.current)
	resp, err := c.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", fmt.Errorf("the release check's context ended: %w", ctx.Err())
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, FailureTimeout, nil
		}
		return nil, FailureUnreachable, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, FailureStatus, nil
	}
	release, failure := releaseOf(resp.Body)
	return release, failure, nil
}

// releaseOf reads a 200's body: a release with its tag, or the shape of a failure.
func releaseOf(body io.Reader) (*Release, Failure) {
	var answer struct {
		TagName     string `json:"tag_name"`
		HTMLURL     string `json:"html_url"`
		PublishedAt string `json:"published_at"`
	}
	err := json.NewDecoder(io.LimitReader(body, answerLimit)).Decode(&answer)
	tag := strings.TrimSpace(answer.TagName)
	if err != nil || tag == "" {
		return nil, FailureShape
	}
	published, _ := time.Parse(time.RFC3339, answer.PublishedAt)
	return &Release{Tag: tag, URL: answer.HTMLURL, PublishedAt: published}, ""
}

// tooSoon is the throttle's refusal: a 429 on the route, carrying the time to wait.
type tooSoonError struct {
	after time.Duration
}

func newTooSoon(after time.Duration) error {
	return &tooSoonError{after: after}
}

func (e *tooSoonError) Error() string { return ErrTooSoon.Error() }

// Unwrap is the refusal's two faces: a 429 on HTTP, and ErrTooSoon.
func (e *tooSoonError) Unwrap() []error {
	return []error{&httpx.StatusError{Code: http.StatusTooManyRequests, Message: ErrTooSoon.Error()}, ErrTooSoon}
}

// RetryAfter answers how long another check must wait — the seconds of the
// route's Retry-After; zero for any other error.
func RetryAfter(err error) time.Duration {
	if e, ok := errors.AsType[*tooSoonError](err); ok {
		return e.after
	}
	return 0
}
