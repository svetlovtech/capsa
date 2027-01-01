package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"syscall"
	"time"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/store"
)

// The delivery — the worker's pass. A write waits for no post: the pass reads the feed behind a cursor the
// token keeps and posts each row as the feed shows it. One receiver that fails holds nobody: the token's next
// attempt is the backoff's, and after the fifth failure the change is given up.

// The delivery's bounds: constants with their reason, never a knob — no setting.
const (
	// WebhookPassChanges is how many changes one token's pass posts at most: a webhook with a long backlog
	// leaves the other tokens their turn on the same ticker.
	webhookPassChanges = 50
	// webhookTimeout is one post's bound on the whole exchange: a receiver that does not answer holds the pass
	// by this alone, and at most webhookPassChanges such waits a token.
	webhookTimeout = 10 * time.Second
	// webhookMaxAttempts is how many times one change is posted before it is given up.
	webhookMaxAttempts = 5
	// webhookDiscard is how much of a receiver's answer is read to close the exchange: a body is never kept.
	webhookDiscard = 4 << 10
)

// webhookBackoff is how long the pass waits before the next attempt of one change, by the failure's count:
// the first failure is tried again in a minute, then in five, fifteen and sixty; the fifth gives it up.
var webhookBackoff = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour}

// nextWebhookAttempt answers when the pass comes again after the nth failure of one change — nil at the fifth:
// the change is given up, the cursor moves past it and the token's count of the given up grows.
func nextWebhookAttempt(attempts int, now time.Time) *time.Time {
	if attempts >= webhookMaxAttempts {
		return nil
	}
	at := now.Add(webhookBackoff[attempts-1])
	return &at
}

// errWebhookStatus is a receiver's answer outside 2xx. Its status stands beside it; the answer's body is never read.
var errWebhookStatus = errors.New("the webhook answered outside 2xx")

// errWebhookDialRefused is a dial to an address the rule refuses. The dial asks again what the check asked: a
// name can resolve otherwise between the two moments.
var errWebhookDialRefused = errors.New("a webhook is never posted to an address that is not on the public Internet")

// webhookDialControl refuses at the dial what the rule refused at the check. The address a dial connects to is
// the one the resolver gave — an IP, or a name the dialer resolves under the same control. The error names the
// rule and never the address.
func webhookDialControl(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("webhook dial: %w", err)
	}
	if ip, ok := webhookIP(host); ok && httpx.NotPublic(ip) != "" {
		return errWebhookDialRefused
	}
	return nil
}

// newWebhookClient is the one client the posts go through: one post's bound on the exchange, no proxy — a proxy
// is one more place the body passes — and no redirect followed: a 3xx is the receiver's answer and a failure, and
// the signature goes where the address names alone.
func newWebhookClient() *http.Client {
	return &http.Client{
		Timeout: webhookTimeout,
		Transport: &http.Transport{
			DialContext:           (&net.Dialer{Timeout: webhookTimeout, Control: webhookDialControl}).DialContext,
			TLSHandshakeTimeout:   webhookTimeout,
			ResponseHeaderTimeout: webhookTimeout,
			MaxIdleConns:          8,
			IdleConnTimeout:       time.Minute,
			Proxy:                 nil,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// WebhookPassStats is one pass's answer: counts alone.
type webhookPassStats struct {
	Tokens  int `json:"tokens"`
	Posted  int `json:"posted"`
	Failed  int `json:"failed"`
	GivenUp int `json:"given_up"`
}

// WebhookPass is one pass of the delivery, on the worker's ticker — it needs no provider. Every live token whose
// webhook is due, the oldest first, posts the changes after its cursor, in order, at most webhookPassChanges of
// them. A token whose life ran out is skipped, and one whose scopes hold no read — the scope the feed is read
// through at every door, a token stored before the mint asked it among them: nothing is posted for either, as
// nothing is read at a door. One with no cursor takes the head of the feed and posts nothing in that pass: what
// stood before its webhook was set is not its news. A post the receiver does not take ends the token's pass: the
// next attempt is the backoff's and the fifth failure gives the change up. A token cleared or revoked under its
// post writes nothing, and the pass ends there. Two servers on one database may post one change twice: the
// delivery is at least once, and a receiver reads the bundle and the cursor to tell one — a base's log is numbered
// on its own, and one number stands on another change of another log. A pass that finds nothing does nothing. The
// token's account is read with it, as at every door, and the token is cut to what the account holds to-day before
// a log is asked: a base whose grant was revoked is walked no more, and its cursor stays where it was.
func (s *Service) WebhookPass(ctx context.Context) (webhookPassStats, error) {
	var out webhookPassStats
	now := s.now()
	due, err := s.repo.WebhookDue(ctx, now)
	if err != nil {
		return out, fmt.Errorf("webhook pass: %w", err)
	}
	for i := range due {
		if err := ctx.Err(); err != nil {
			return out, fmt.Errorf("webhook pass: %w", err)
		}
		tok := due[i] // a copy: the cut is the pass's own, the row's rights are written nowhere — as at a door
		if tok.ExpiresAt != nil && !tok.ExpiresAt.After(now) {
			continue
		}
		if tok.Account != nil && (tok.Account.Disabled || !cutToAccount(&tok)) {
			continue // a disabled account's token, or one whose account holds no base it reaches: refused as at a door
		}
		if !tok.HasScope(store.ScopeRead) {
			continue // refused the feed at every door by its scopes: nothing is posted for it
		}
		out.Tokens++
		s.deliverWebhook(ctx, &tok, &out)
	}
	return out, nil
}

// deliverWebhook is one token's turn in the pass: the home's log first, as it always was, then — with a base in a
// database of its own — every base the token may read, in the registry's order, each through the store of its
// database as every read does — the bases the token reaches to-day, its account's grants where it is an account's.
// A cursor a log: the home's is the token's column, a base's its row of the cursors; a
// backoff on one log holds no other. The pass's changes are counted in all — the home's log and every base's — and
// the order is each feed's own: the delivery is at least once and ordered within a base, never across. A database
// that cannot be opened is skipped with a line at debug, and its cursor left where it is: one base holds no other.
func (s *Service) deliverWebhook(ctx context.Context, tok *store.Token, out *webhookPassStats) {
	budget := webhookPassChanges
	home := &webhookLog{cursor: tok.WebhookCursor, attempts: tok.WebhookAttempts, next: tok.WebhookNextAttemptAt}
	if !s.deliverWebhookLog(ctx, tok, home, s.repo, out, &budget) {
		return // the webhook is gone under the pass: nothing more is posted with the loaded address
	}
	if s.baseStores == nil {
		return // every base is the home's: its log alone
	}
	dbs, err := s.storesOfEveryBase(ctx, tok)
	if err != nil {
		s.webhookWarn(err, "the registry was not read", tok.Name)
		return
	}
	for i := range dbs.rows {
		row := &dbs.rows[i]
		if row.Database == "" || budget <= 0 || ctx.Err() != nil {
			continue // the home's log, asked above; or the pass's changes are posted
		}
		repo, done, err := s.holdStore(ctx, &row.Bundle)
		if errors.Is(err, ErrBaseDatabase) {
			s.logger.Debug("capsa: the database of a base cannot be opened, the webhook's pass goes on without it",
				"token", tok.Name, "base", row.Bundle.Slug)
			continue
		}
		if err != nil {
			s.webhookWarn(err, "the database of a base was not opened", tok.Name)
			continue
		}
		if !s.deliverWebhookLog(ctx, tok, webhookLogFor(tok, row.Database), repo, out, &budget) {
			done()
			return // cleared or revoked under the pass: the token's turn ends, on every log
		}
		done()
	}
}

// webhookLog is one log of the delivery: the cursor and the per-change state the pass moves. base is the database
// of a base's own log, and "" the home's — whose state is the token's own columns. A log the pass has not walked yet
// has no cursor and no state: its first pass places it.
type webhookLog struct {
	base     string
	cursor   *int64
	attempts int
	next     *time.Time
}

// webhookLogFor is a base's log as the token's cursors hold it: the row of that database where one stands, and a
// log not yet placed where none does.
func webhookLogFor(tok *store.Token, database string) *webhookLog {
	for i := range tok.WebhookCursors {
		if c := &tok.WebhookCursors[i]; c.Database == database {
			return &webhookLog{base: database, cursor: c.Cursor, attempts: c.Attempts, next: c.NextAttemptAt}
		}
	}
	return &webhookLog{base: database}
}

// webhookLogsOf is the order of a token's turn over the bases in a database of their own, as the registry lists
// them: the home's log is not among them — it is asked before, on the token's columns — and a base the registry
// does not give is not walked. A log without a cursor is one the first pass places.
func webhookLogsOf(tok *store.Token, rows []store.BundleDatabase) []*webhookLog {
	var logs []*webhookLog
	for i := range rows {
		if rows[i].Database != "" {
			logs = append(logs, webhookLogFor(tok, rows[i].Database))
		}
	}
	return logs
}

// deliverWebhookLog is one log's turn: the cursor placed where none stands — at the head of that log, and nothing
// posted from it in this pass —, then the changes after it posted one by one, each delivered before the next is
// sent, at most the changes the pass has left (budget). A post the receiver does not take ends the log's turn: the
// next attempt is the backoff's on that log alone, and the fifth failure gives the change up. A log whose backoff
// stands is not asked. The state is written in the home — the token's columns, or the cursors' row of that log. It
// answers whether the token's turn goes on: false when a write answered ErrNotFound — the webhook was cleared, or
// the token revoked or gone, under a post — and no change of another log is posted with the loaded address.
func (s *Service) deliverWebhookLog(ctx context.Context, tok *store.Token, log *webhookLog, repo store.AuditLog, out *webhookPassStats, budget *int) bool {
	if log.next != nil && log.next.After(s.now()) {
		return true
	}
	if log.cursor == nil {
		head, err := repo.AuditHead(ctx)
		if err != nil {
			s.webhookWarn(err, "the feed's head was not read", tok.Name)
			return true
		}
		var werr error
		if log.base == "" {
			werr = s.repo.WebhookPlaced(ctx, tok.ID, head)
		} else {
			werr = s.repo.WebhookCursorPlaced(ctx, tok.ID, log.base, head)
		}
		if werr != nil {
			s.webhookWarn(werr, "the webhook's cursor was not placed", tok.Name)
		}
		return true
	}
	rows, _, err := repo.Changes(ctx, *log.cursor, *budget, tok.BundleIDs)
	if err != nil {
		s.webhookWarn(err, "the feed was not read", tok.Name)
		return true
	}
	// pending is the count the row holds for the change waiting at the cursor: a backoff stands, and the first row of
	// the page is that change, tried again. Every change after it starts at its first attempt — the count is one
	// change's, never a log's: a change delivered or given up leaves none to the one after it.
	pending := 0
	if log.next != nil {
		pending = log.attempts
	}
	for i := range rows {
		ch := &rows[i]
		attempts := pending + 1
		pending = 0
		*budget-- // a post attempted is one of the pass's, taken or not: the bound is on the receiver's waits
		status, err := s.postWebhook(ctx, tok, ch)
		if err != nil {
			next := nextWebhookAttempt(attempts, s.now())
			var werr error
			if log.base == "" {
				werr = s.repo.WebhookFailed(ctx, tok.ID, ch.Cursor, status, attempts, next)
			} else {
				werr = s.repo.WebhookCursorFailed(ctx, tok.ID, log.base, ch.Cursor, status, attempts, next)
			}
			if werr != nil && !errors.Is(werr, store.ErrNotFound) {
				s.webhookWarn(werr, "the webhook's failure was not recorded", tok.Name)
			}
			if werr != nil {
				return !errors.Is(werr, store.ErrNotFound) // cleared or revoked: the token's turn ends; not written: the log's ends
			}
			out.Failed++
			if next == nil {
				out.GivenUp++
				s.logger.Warn("capsa: a webhook change given up", "token", tok.Name, "status", status, "attempts", attempts)
			} else {
				s.logger.Warn("capsa: a webhook post failed", "token", tok.Name, "status", status, "attempts", attempts)
			}
			return true
		}
		if log.base == "" {
			err = s.repo.WebhookDelivered(ctx, tok.ID, ch.Cursor, status)
		} else {
			err = s.repo.WebhookCursorDelivered(ctx, tok.ID, log.base, ch.Cursor, status)
		}
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				s.webhookWarn(err, "the webhook's delivery was not recorded", tok.Name)
			}
			return !errors.Is(err, store.ErrNotFound)
		}
		out.Posted++
	}
	return true
}

// postWebhook sends one change: the feed's row as the body — webhookEvent, identifiers alone — signed over
// `<timestamp>.<body>`. The answer is the status the receiver gave (0 when none answered) and whether the post
// was taken. A failure's error may carry the address (a client's does): it is never logged, and the pass logs
// the status and the token's name.
func (s *Service) postWebhook(ctx context.Context, tok *store.Token, ch *store.Change) (int, error) {
	body, err := json.Marshal(webhookEvent{
		Cursor: ch.Cursor, At: ch.At, Kind: ch.Kind, Actor: ch.Actor, Bundle: ch.Bundle, Path: ch.Path, Version: ch.Version,
	})
	if err != nil {
		return 0, fmt.Errorf("webhook body: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tok.WebhookURL, bytes.NewReader(body))
	if err != nil {
		return 0, fmt.Errorf("webhook request: %w", err)
	}
	ts := s.now().Unix()
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(headerWebhookEvent, ch.Kind)
	req.Header.Set(headerWebhookTimestamp, strconv.FormatInt(ts, 10))
	req.Header.Set(headerWebhookSignature, signWebhook(tok.WebhookSecret, ts, body))
	res, err := s.webhookClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("webhook post: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, webhookDiscard))
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return res.StatusCode, errWebhookStatus
	}
	return res.StatusCode, nil
}

// webhookWarn is one line of a failure around the delivery — a store's, not a post's: the message names the step
// and the token, and the error is the store's own (never an address, never a body).
func (s *Service) webhookWarn(err error, step, tokenName string) {
	if errors.Is(err, context.Canceled) {
		return
	}
	s.logger.Warn("capsa: "+step, "token", tokenName, "error", err)
}
