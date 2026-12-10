// Package helixdb is the client of one HelixDB server: the connection, the
// retry a conflicting write gets, and the graph's indexes. It speaks to the
// server and nothing else: the shape of the graph and every request in it
// live in internal/store. The server is protected by its network: loopback, a
// private network or an authenticating proxy (WithAPIKey) — docs/hardening.md.
package helixdb

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"
)

// Client is one process's connection to the server. It is safe for several
// goroutines and holds no state: every request is a whole transaction.
type Client struct {
	sdk    *helix.Client
	http   *http.Client
	base   *url.URL
	apiKey string
}

// Option configures a Client.
type Option func(*config)

type config struct {
	http   *http.Client
	apiKey string
}

// WithHTTPClient replaces the transport: a seam for the tests' fault
// injections alone; no path of the product takes it. The default client sets
// no timeout: each request's context decides. A client given here follows no
// redirect either, as the one capsa builds does.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *config) {
		if hc != nil {
			c.http = hc
		}
	}
}

// WithAPIKey sends `Authorization: Bearer <key>` on every request: for a
// server behind an authenticating proxy. The server itself ignores it.
func WithAPIKey(key string) Option {
	return func(c *config) { c.apiKey = key }
}

// New makes the client of the server at rawURL (`http://host:port` or
// `https://…`, a trailing slash or none). Nothing is sent: Reach and Ensure come first.
func New(rawURL string, opts ...Option) (*Client, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("%w: %q is not an http or https URL with a host", ErrInvalidURL, rawURL)
	}
	u.Path = strings.TrimSuffix(u.Path, "/")
	u.RawQuery, u.Fragment = "", ""
	cfg := config{http: &http.Client{}}
	for _, opt := range opts {
		opt(&cfg)
	}
	// Whoever built the client, a redirect is not followed: a statement and its values reach the server named and no other.
	cfg.http.CheckRedirect = noRedirect
	sdkOpts := []helix.ClientOption{helix.WithHTTPClient(cfg.http)}
	if cfg.apiKey != "" {
		sdkOpts = append(sdkOpts, helix.WithAPIKey(cfg.apiKey))
	}
	sdk, err := helix.NewClient(u.String(), sdkOpts...)
	if err != nil {
		return nil, fmt.Errorf("helixdb: %s: %w", rawURL, err)
	}
	return &Client{sdk: sdk, http: cfg.http, base: u, apiKey: cfg.apiKey}, nil
}

// URL is the server's address, as it was given and normalised.
func (c *Client) URL() string { return c.base.String() }

// Close releases the client's idle connections, and the embedded database
// when the client is over one. The client is not used after it.
func (c *Client) Close() error {
	if err := c.sdk.Close(); err != nil {
		return fmt.Errorf("helixdb: close: %w", err)
	}
	c.http.CloseIdleConnections()
	return nil
}

// Exec sends an operation-tree request: the searches and the index
// operations, which Cypher has no syntax for. A write batch is one
// transaction: if an entry fails, nothing commits. out is decoded when not nil.
func (c *Client) Exec(ctx context.Context, req helix.Request, out any, opts ...helix.ExecOption) error {
	err := c.sdk.Exec(ctx, req, out, opts...)
	if err != nil {
		slog.Debug("capsa: helix request failed", "code", CodeOf(err))
		return fmt.Errorf("helixdb: %w", notReached(err))
	}
	return nil
}

// Cypher sends one statement with its parameters. Values go in parameters,
// never in the text, where labels, types and names are part of it. A write is one transaction.
func (c *Client) Cypher(ctx context.Context, name, stmt string, params map[string]any) (*helix.CypherResponse, error) {
	res, err := c.sdk.Cypher(ctx, helix.CypherRequest{Query: stmt, Parameters: params, QueryName: name})
	if err != nil {
		slog.Debug("capsa: helix statement failed", "statement", name, "code", CodeOf(err))
		return nil, fmt.Errorf("helixdb: %s: %w", name, notReached(err))
	}
	return res, nil
}

// ErrInvalidURL: the server's address is not an http or https URL.
var ErrInvalidURL = errors.New("helixdb: invalid server URL")

// CodeOf returns the server's error code, or "" when the error is not the
// server's answer: a network failure, a cancelled context, a client bug.
func CodeOf(err error) string {
	if he, ok := errors.AsType[*helix.HelixError](err); ok {
		return string(he.Code)
	}
	return ""
}

// IsConflict reports whether the request committed nothing because another
// request wrote what it had read. Sent again unchanged, it may succeed.
func IsConflict(err error) bool { return CodeOf(err) == "transaction_conflict" }

// IsUniqueViolation reports whether a unique index refused a value. Sent
// again unchanged, it fails again.
func IsUniqueViolation(err error) bool { return CodeOf(err) == "unique_constraint_violation" }

// RetryPolicy is how a conflicting write is sent again: how many times at
// most, for how long, and how the sends wait for each other.
type RetryPolicy struct {
	// Attempts is the most sends in all, the first included: 1 sends once.
	// Zero or less bounds the sends by Budget alone.
	Attempts int
	// Base is the pause after the first conflict; it doubles with each further one, to Max.
	Base time.Duration
	// Max is the longest pause.
	Max time.Duration
	// Budget is how long the sends may go on, from the first to the last
	// answer. Zero: the count alone bounds them.
	Budget time.Duration
	// Seed derives the jitter of the pauses (Pause): a number, never a random
	// one — two writers with two seeds do not meet again at one instant, and a
	// test sees the same waits each time.
	Seed uint64
}

// DefaultRetry: about 160 ms in all, beside the 100 ms a durable write takes.
var DefaultRetry = RetryPolicy{Attempts: 8, Base: 2 * time.Millisecond, Max: 50 * time.Millisecond}

// Retry sends fn again while the server answers a transaction conflict, which
// committed nothing, and returns the first other answer. Nothing else is sent
// again: a network failure or an outcome the server calls uncertain may have
// committed, and only the caller knows whether a repeat is safe. fn is one whole
// request, sent again unchanged.
//
// The sends stop at Attempts and at Budget. A pause never waits past the
// budget's end, and none starts after it has run out; a send in flight keeps
// its answer. After the last conflict the bounds allow, that conflict is returned.
func (c *Client) Retry(ctx context.Context, p RetryPolicy, fn func() error) error {
	if p.Attempts < 1 && p.Budget <= 0 {
		p.Attempts = 1
	}
	start := time.Now() // the budget is counted from the first send
	var err error
	for attempt := 1; ; attempt++ {
		if err = fn(); err == nil {
			return nil
		}
		if !IsConflict(err) {
			return err
		}
		if retryOver(p, attempt, start) {
			return err
		}
		if stop := betweenSends(ctx, p, start, attempt, err); stop != nil {
			return stop
		}
	}
}

// retryOver says whether the bounds end the sends after the attempt-th
// conflict: the count of sends, or the budget run out since the first.
func retryOver(p RetryPolicy, attempt int, start time.Time) bool {
	return (p.Attempts > 0 && attempt >= p.Attempts) || (p.Budget > 0 && time.Since(start) >= p.Budget)
}

// betweenSends is the wait before the next send: the pause of the attempt, no
// longer than the budget has left, under the context. The budget is read again
// once it is over, so a conflict answered just before its end starts no request
// after it. It answers nil when the next send may start, else the error to return.
func betweenSends(ctx context.Context, p RetryPolicy, start time.Time, attempt int, conflict error) error {
	pause := Pause(p, p.Seed, attempt)
	if p.Budget > 0 && pause > p.Budget-time.Since(start) {
		// The pause waits no longer than the budget has left.
		if pause = p.Budget - time.Since(start); pause <= 0 {
			return conflict
		}
	}
	if err := sleep(ctx, pause); err != nil {
		return err
	}
	if p.Budget > 0 && time.Since(start) >= p.Budget {
		return conflict
	}
	return nil
}

// Pause is the wait after the attempt-th conflict: Base doubling to Max, and
// a jitter of at most its quarter derived from seed and attempt by a hash — the
// same each time, different between two seeds. A zero seed is one seed like any other.
func Pause(p RetryPolicy, seed uint64, attempt int) time.Duration {
	pause := p.Base
	for i := 1; i < attempt && pause < p.Max; i++ {
		pause = min(2*pause, p.Max)
	}
	if pause <= 0 {
		return 0
	}
	h := fnv.New64a()
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], seed)
	_, _ = h.Write(b[:])
	// Three conversions that cannot overflow — the attempt counts from one, the
	// pause is above zero, a remainder is below its divisor — which gosec cannot see.
	binary.LittleEndian.PutUint64(b[:], uint64(attempt)) // #nosec G115 -- the attempt counts from one
	_, _ = h.Write(b[:])
	span := uint64(pause/4 + 1)                  // #nosec G115 -- the pause is above zero
	return pause + time.Duration(h.Sum64()%span) // #nosec G115 -- a remainder: below a quarter of the pause
}

// sleep waits a little longer than d, less for a context that ends first.
func sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("wait between sends: %w", err)
	}
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return fmt.Errorf("wait between sends: %w", ctx.Err())
	case <-timer.C:
		return nil
	}
}

// Health is what the server's `/healthz` answers.
type Health struct {
	// Ready is true once the server holds its storage and may take requests.
	Ready bool `json:"ready"`
	// Mode is "writer", or a reader's mode: writes need the writer.
	Mode string `json:"mode"`
	// Storage is "open" once the store is mounted.
	Storage string `json:"storage"`
	// IndexRuntime is "ready" once the search indexes may be queried.
	IndexRuntime string `json:"index_runtime"`
	// BlockedIndexEntityCount counts entities that wait on a blocked index.
	BlockedIndexEntityCount int `json:"blocked_index_entity_count"`
}

// Reach answers the server's health, or the error that kept it from
// answering. No graph is touched.
func (c *Client) Reach(ctx context.Context) (*Health, error) {
	res, err := c.get(ctx, "/healthz")
	if err != nil {
		return nil, err
	}
	var h Health
	if err := json.Unmarshal(res, &h); err != nil {
		return nil, fmt.Errorf("helixdb: /healthz: %w", err)
	}
	return &h, nil
}

// Check is one line of the server's `/v2/diagnostics`: a read-only look at
// its storage, memory, indexes and recent queries.
type Check struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	Status   string `json:"status"` // pass, warn or fail
	Summary  string `json:"summary"`
	Detail   string `json:"detail"`
	Fix      string `json:"fix"`
}

// Diagnostics returns the server's own checks, newest state. The audit of
// stored data is not asked for: it reads every row once.
func (c *Client) Diagnostics(ctx context.Context) ([]Check, error) {
	res, err := c.get(ctx, "/v2/diagnostics")
	if err != nil {
		return nil, err
	}
	var d struct {
		UptimeSeconds float64 `json:"uptime_secs"`
		Check         []Check `json:"checks"`
	}
	if err := json.Unmarshal(res, &d); err != nil {
		return nil, fmt.Errorf("helixdb: /v2/diagnostics: %w", err)
	}
	return d.Check, nil
}

func (c *Client) get(ctx context.Context, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base.String()+path, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("helixdb: GET %s: %w", path, err)
	}
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("helixdb: GET %s: %w", path, &transportError{err: err, timeout: timedOut(err)})
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("helixdb: GET %s: %w", path, &transportError{err: err, timeout: timedOut(err)})
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: GET %s answered %d", ErrUnreachable, path, res.StatusCode)
	}
	return body, nil
}

// ErrUnreachable: the server did not answer a request as a healthy server does.
var ErrUnreachable = errors.New("helixdb: server unreachable")

// noRedirect makes a 3xx an answer like any other: the server's Location is never followed.
func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// transportError is an exchange that did not complete. Its text is a class, since Go's own error carries the address
// whole, a key in its user info included; Unwrap keeps the cause for errors.Is.
type transportError struct {
	err     error
	timeout bool
}

func (e *transportError) Error() string {
	if e.timeout {
		return "timeout"
	}
	return "transport error"
}

func (e *transportError) Unwrap() error { return e.err }

// notReached is an exchange that did not complete as the class alone, and any other error as it came: the server's
// own answer is read by its code.
func notReached(err error) error {
	if he, ok := errors.AsType[*helix.HelixError](err); ok && he.Kind == helix.ErrorNetwork {
		return &transportError{err: err, timeout: timedOut(err)}
	}
	return err
}

// timedOut says whether an exchange ran out of its time: a deadline in the chain or a network timeout.
func timedOut(err error) bool {
	if ne, ok := errors.AsType[net.Error](err); ok && ne.Timeout() {
		return true
	}
	return errors.Is(err, context.DeadlineExceeded)
}
