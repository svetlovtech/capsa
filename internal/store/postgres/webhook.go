package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// A token's webhook: set and cleared in one request with its audit row, and the delivery's state — the worker's
// pass's alone to write. The view answers the host of the address alone and never the secret; the store decodes
// the columns and no transport reads them.

// The statements of the delivery's state. Each stands on one token by its id and writes no other column.
const (
	setTokenWebhookSQL = `UPDATE tokens
		SET webhook_url = $2, webhook_secret = $3, webhook_cursor = NULL, webhook_attempts = 0,
			webhook_next_attempt_at = NULL, webhook_last_status = NULL, webhook_failing_since = NULL
		WHERE id = $1 AND revoked_at IS NULL
		RETURNING ` + tokenColumns
	//nolint:gosec // G101: a statement's text, not a credential
	clearTokenWebhookSQL = `UPDATE tokens
		SET webhook_url = NULL, webhook_secret = NULL, webhook_cursor = NULL, webhook_attempts = 0,
			webhook_next_attempt_at = NULL, webhook_last_status = NULL, webhook_failing_since = NULL
		WHERE id = $1`
	//nolint:gosec // G101: a statement's text, not a credential
	placeTokenWebhookSQL = `UPDATE tokens SET webhook_cursor = $2 WHERE id = $1 AND webhook_url IS NOT NULL`
	//nolint:gosec // G101: a statement's text, not a credential
	deliverTokenWebhookSQL = `UPDATE tokens
		SET webhook_cursor = $2, webhook_attempts = 0, webhook_next_attempt_at = NULL,
			webhook_last_status = $3, webhook_failing_since = NULL
		WHERE id = $1 AND webhook_url IS NOT NULL
		RETURNING webhook_url`
	// webhookFailedTokenSQL records a post the receiver did not take. The attempts, the status and the next attempt
	// are the service's — it counts the attempts and keeps the clock; `failing_since` is the server's clock where it
	// stood NULL, and the first failure's moment stays. A next attempt NULL is the change given up: the cursor moves
	// past it and the count of the given up grows — once: a repeated call for the same change finds the cursor
	// there already, in the row as it stood, and counts it no more.
	//
	//nolint:gosec // G101: a statement's text, not a credential
	webhookFailedTokenSQL = `UPDATE tokens
		SET webhook_attempts = $3, webhook_next_attempt_at = $5, webhook_last_status = $4,
			webhook_failing_since = COALESCE(webhook_failing_since, clock_timestamp()),
			webhook_cursor = CASE WHEN $5::timestamptz IS NULL THEN $2 ELSE webhook_cursor END,
			webhook_given_up = webhook_given_up + CASE WHEN $5::timestamptz IS NULL AND webhook_cursor IS DISTINCT FROM $2 THEN 1 ELSE 0 END
		WHERE id = $1 AND webhook_url IS NOT NULL
		RETURNING webhook_url`

	// The cursors: the same state on the log of a base in a database of its own, a row of the home's. Each stands on a
	// token that still names a webhook — the set and the clear take the delivery over — and writes no other row. The
	// placement locks the token's row in the statement itself, FOR SHARE: every write that takes the address away or
	// starts the delivery over takes that row exclusively, so a placement that begins under a clear waits for it and
	// reads the address again when it goes on — it writes no cursor for a webhook the clear took away. Two placements
	// of one token, on two logs, meet no lock of each other's. A cursor stands where one is placed already: two
	// servers' passes that saw one log unplaced each read a head, and the second moves the first's cursor nowhere —
	// the changes between the two heads are neither skipped nor posted twice. The set stands the cursors unplaced,
	// and a log unplaced is placed again.
	//
	placeWebhookCursorSQL = `WITH live AS (
		SELECT id FROM tokens WHERE id = $1 AND webhook_url IS NOT NULL FOR SHARE
	)
	INSERT INTO token_webhook_cursors (token_id, database, cursor)
	SELECT $1::text, $2::text, $3::bigint WHERE EXISTS (SELECT 1 FROM live)
	ON CONFLICT (token_id, database) DO UPDATE SET cursor = EXCLUDED.cursor
			WHERE token_webhook_cursors.cursor IS NULL`
	deliverWebhookCursorSQL = `UPDATE token_webhook_cursors c
		SET cursor = $3, attempts = 0, next_attempt_at = NULL, last_status = $4, failing_since = NULL
		WHERE c.token_id = $1 AND c.database = $2
			AND EXISTS (SELECT 1 FROM tokens WHERE id = $1 AND webhook_url IS NOT NULL)
		RETURNING c.token_id`
	failWebhookCursorSQL = `UPDATE token_webhook_cursors c
		SET attempts = $4, next_attempt_at = $6, last_status = $5,
			failing_since = COALESCE(failing_since, clock_timestamp()),
			cursor = CASE WHEN $6::timestamptz IS NULL THEN $3 ELSE cursor END,
			given_up = given_up + CASE WHEN $6::timestamptz IS NULL AND cursor IS DISTINCT FROM $3 THEN 1 ELSE 0 END
		WHERE c.token_id = $1 AND c.database = $2
			AND EXISTS (SELECT 1 FROM tokens WHERE id = $1 AND webhook_url IS NOT NULL)
		RETURNING c.token_id`
	// resetWebhookCursorsSQL starts the delivery over on every base's log, as the set does on the home's: the count of
	// the given up stays, as the token's column does.
	resetWebhookCursorsSQL = `UPDATE token_webhook_cursors
		SET cursor = NULL, attempts = 0, next_attempt_at = NULL, last_status = NULL, failing_since = NULL
		WHERE token_id = $1`
	clearWebhookCursorsSQL = `DELETE FROM token_webhook_cursors WHERE token_id = $1`
)

// webhookDueSQL lists the live tokens whose webhook is due: an address stands, and no next attempt is set or its
// moment has passed — on the home's log, or on the log of any base the cursors keep —, or a base in a database of
// its own stands in the registry that the token may read and no cursor of its log was placed yet: one registered
// while every log stood in a backoff is not left waiting for a backoff to end. The oldest token first, so a
// webhook made before is served before a newer one. Each token comes with the account it is made for as it stands
// at this read — the shape of tokenByHashSQL — so the pass cuts it to what the account holds to-day, as every door
// does: the token's own columns carry the rights it was made with, not the account's. The bases a token may read
// here are its own stored restriction; an account's cut can only narrow the walk, never make a token due.
//
//nolint:gosec // G202: the statement is the package's own text; a value travels as a parameter
var webhookDueSQL = `SELECT ` + qualified("t", tokenColumns) + `, u.login, u.role, u.disabled_at, ` + grantsOfToken + `
	FROM tokens t LEFT JOIN users u ON u.id = t.user_id
	WHERE t.webhook_url IS NOT NULL AND t.revoked_at IS NULL
		AND (t.webhook_next_attempt_at IS NULL OR t.webhook_next_attempt_at <= $1
			OR EXISTS (SELECT 1 FROM token_webhook_cursors c WHERE c.token_id = t.id
				AND (c.next_attempt_at IS NULL OR c.next_attempt_at <= $1))
			OR EXISTS (SELECT 1 FROM bundles b
				WHERE COALESCE(b.database, '') <> ''
					AND (jsonb_typeof(t.data->'bundle_ids') IS DISTINCT FROM 'array'
						OR b.id IN (SELECT jsonb_array_elements_text(t.data->'bundle_ids')))
					AND NOT EXISTS (SELECT 1 FROM token_webhook_cursors c WHERE c.token_id = t.id AND c.database = b.database)))
	ORDER BY t.created_at ASC, t.id ASC`

// webhookCursorsSQL is the cursors of the tokens named, each row with the token it belongs to.
const webhookCursorsSQL = `SELECT token_id, database, cursor, attempts, next_attempt_at, last_status, failing_since, given_up
	FROM token_webhook_cursors WHERE token_id = ANY($1) ORDER BY token_id, database`

// webhookCursorsOf reads the cursors of the tokens named, the token's id on each row.
func (s *Store) webhookCursorsOf(ctx context.Context, ids []string) ([]store.WebhookCursor, error) {
	const op = "webhook cursors"
	rows, err := s.db.QueryContext(ctx, webhookCursorsSQL, ids)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	var list []store.WebhookCursor
	for rows.Next() {
		var (
			c     store.WebhookCursor
			cur   sql.NullInt64
			next  sql.NullTime
			last  sql.NullInt64
			since sql.NullTime
		)
		if err := rows.Scan(&c.TokenID, &c.Database, &cur, &c.Attempts, &next, &last, &since, &c.GivenUp); err != nil {
			return nil, fmt.Errorf("%s: %w", op, err)
		}
		if cur.Valid {
			n := cur.Int64
			c.Cursor = &n
		}
		c.NextAttemptAt, c.LastStatus, c.FailingSince = nullableTime(next), nullableStatus(last), nullableTime(since)
		list = append(list, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	return list, nil
}

// nullableStatus is a nullable status as the scan reads it: nil where none stands.
func nullableStatus(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	status := int(v.Int64)
	return &status
}

// overLogs is a token's webhook over every log: the given up is summed and failing since is the earliest moment any
// of its logs began to fail — the home's own columns beside the cursors' rows. The view is answered from the token's
// columns first, as it always was; a token with no cursor row keeps exactly that. Only the cursors of that token are
// given.
func overLogs(wh *store.TokenWebhook, cursors []store.WebhookCursor) {
	if wh == nil {
		return
	}
	for i := range cursors {
		wh.GivenUp += cursors[i].GivenUp
		if since := cursors[i].FailingSince; since != nil && (wh.FailingSince == nil || since.Before(*wh.FailingSince)) {
			wh.FailingSince = since
		}
	}
}

// webhookView is the webhook of a token as every answer shows it, or nil when the token names none. The host is
// the address's alone; a secret stands when one is kept beside the address. The changes waiting are counted by the
// reads that answer a listing (webhookPending), and are zero where none counted.
func webhookView(t *store.Token) *store.TokenWebhook {
	if !t.HasWebhook() {
		return nil
	}
	host := ""
	if u, err := url.Parse(t.WebhookURL); err == nil {
		host = u.Hostname()
	}
	return &store.TokenWebhook{
		Host:         host,
		Secret:       t.WebhookSecret != "",
		LastStatus:   t.WebhookLastStatus,
		FailingSince: t.WebhookFailingSince,
		GivenUp:      t.WebhookGivenUp,
	}
}

// webhookPending counts on a token's view the changes its webhook still has to post: a webhook with a cursor
// alone — one without waits for its first pass, and nothing is pending it until it is placed. One statement per
// such token, so the reads of a listing and of one token make it, and never the gate's read of a request. The
// same reads set the view over every log (overLogs): one statement more a token that names a webhook.
func (s *Store) webhookPending(ctx context.Context, t *store.Token) error {
	if !t.HasWebhook() {
		return nil
	}
	if t.WebhookCursor != nil {
		n, err := s.ChangesPending(ctx, *t.WebhookCursor, t.BundleIDs)
		if err != nil {
			return err
		}
		t.Webhook.Pending = n
	}
	cursors, err := s.webhookCursorsOf(ctx, []string{t.ID})
	if err != nil {
		return err
	}
	overLogs(t.Webhook, cursors)
	return nil
}

// ChangesPending counts the changes of the feed after the cursor, of the given bundles alone — none given, every
// bundle — under the filter of every page of the feed. Bounded by nothing: a count, never a page.
func (s *Store) ChangesPending(ctx context.Context, after int64, bundleIDs []string) (int64, error) {
	const op = "changes pending"
	conds := "seq > $1 AND changed AND action = ANY($2)"
	args := []any{after, store.ChangeKinds()}
	if len(bundleIDs) > 0 {
		args = append(args, bundleIDs)
		conds += fmt.Sprintf(" AND bundle_id = ANY($%d)", len(args))
	}
	var n int64
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM audit_log WHERE `+conds, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	return n, nil
}

// SetTokenWebhook sets a token's webhook and, when audit is given, records its row in the same transaction,
// naming the token by its id. The write stands on a live token; a revoked or an unknown one is ErrNotFound and
// nothing is written. The delivery starts over: no cursor, no attempt, no failure.
func (s *Store) SetTokenWebhook(ctx context.Context, id, whURL, secret string, audit *store.AuditRow) (*store.Token, error) {
	var made *store.Token
	err := s.transact(ctx, func(tx *sql.Tx) error {
		tok, err := scanToken(tx.QueryRowContext(ctx, setTokenWebhookSQL, id, whURL, secret).Scan)
		if errors.Is(err, sql.ErrNoRows) {
			return store.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("set token webhook: %w", mapErr(err))
		}
		// The delivery starts over on every base's log too — before the audit row, which is last in every write that
		// carries one: a reset that fails takes the row back with it, and the counter counts a committed row alone.
		if _, err := tx.ExecContext(ctx, resetWebhookCursorsSQL, id); err != nil {
			return fmt.Errorf("set token webhook: %w", mapErr(err))
		}
		if audit != nil {
			a := *audit
			a.TokenID = id
			if err := auditRow(ctx, tx, a, nil, id, a.Extra); err != nil {
				return fmt.Errorf("set token webhook: %w", err)
			}
		}
		made = tok
		return nil
	})
	if err != nil {
		return nil, err
	}
	if audit != nil {
		s.wakeFeed()
	}
	return made, nil
}

// ClearTokenWebhook takes a token's webhook away and, when audit is given, records its row in the same
// transaction. An unknown id is ErrNotFound; a token with no webhook is left as it is and no second row is written
// — by two clears at once too: the row is read under a lock, so the second reads what the first left and writes
// nothing.
func (s *Store) ClearTokenWebhook(ctx context.Context, id string, audit *store.AuditRow) error {
	var wrote bool
	err := s.transact(ctx, func(tx *sql.Tx) error {
		var live bool
		err := tx.QueryRowContext(ctx, `SELECT webhook_url IS NOT NULL FROM tokens WHERE id = $1 FOR UPDATE`, id).Scan(&live)
		if errors.Is(err, sql.ErrNoRows) {
			return store.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("clear token webhook: %w", mapErr(err))
		}
		if !live {
			return nil // no webhook stands: nothing more to do
		}
		if _, err := tx.ExecContext(ctx, clearTokenWebhookSQL, id); err != nil {
			return fmt.Errorf("clear token webhook: %w", mapErr(err))
		}
		// The state on every base's log goes with the address.
		if _, err := tx.ExecContext(ctx, clearWebhookCursorsSQL, id); err != nil {
			return fmt.Errorf("clear token webhook: %w", mapErr(err))
		}
		wrote = true
		if audit != nil {
			a := *audit
			a.TokenID = id
			if err := auditRow(ctx, tx, a, nil, id, a.Extra); err != nil {
				return fmt.Errorf("clear token webhook: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if wrote && audit != nil {
		s.wakeFeed()
	}
	return nil
}

// WebhookDue lists the live tokens whose webhook is due at now, the oldest first — on the home's log, on any
// base's, or on a base registered since that has no cursor yet. A revoked or an expired-by-its-row token is none of them: revoked_at stands on the row. The currency of a
// life that ran out is the service's. Each token answered carries its cursors, the state on every base's log, and
// the account it is made for as it stands now — cut by nothing here, as GetTokenByHash answers it.
func (s *Store) WebhookDue(ctx context.Context, now time.Time) ([]store.Token, error) {
	const op = "webhook due"
	rows, err := s.db.QueryContext(ctx, webhookDueSQL, now)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	list := make([]store.Token, 0, 4)
	for rows.Next() {
		var (
			login    sql.NullString
			role     sql.NullString
			disabled sql.NullTime
			grants   []byte
		)
		tok, err := scanToken(rows.Scan, &login, &role, &disabled, &grants)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", op, mapErr(err))
		}
		if role.Valid {
			if err := accountOn(tok, op, login, role, disabled, grants); err != nil {
				return nil, err
			}
		}
		list = append(list, *tok)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	if len(list) == 0 {
		return list, nil
	}
	ids := make([]string, len(list))
	at := make(map[string]int, len(list))
	for i := range list {
		ids[i] = list[i].ID
		at[list[i].ID] = i
	}
	cursors, err := s.webhookCursorsOf(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	for _, c := range cursors {
		if i, ok := at[c.TokenID]; ok {
			list[i].WebhookCursors = append(list[i].WebhookCursors, c)
		}
	}
	return list, nil
}

// WebhookCursorPlaced puts a webhook's cursor on the log of a base in a database of its own at the head of that
// base's feed, making the row where none stands. A token with no webhook, or none by that id, writes no row: the
// statement is no error. A cursor placed on that log already is moved nowhere: only a row unplaced — none, or one
// the set stood unplaced — takes the head.
func (s *Store) WebhookCursorPlaced(ctx context.Context, id, database string, cursor int64) error {
	if _, err := s.db.ExecContext(ctx, placeWebhookCursorSQL, id, database, cursor); err != nil {
		return fmt.Errorf("place webhook cursor: %w", mapErr(err))
	}
	return nil
}

// WebhookCursorDelivered records, on the log of a base in a database of its own, a change delivered — as
// WebhookDelivered does on the home's. The write stands on a token that still names a webhook and on a cursor placed
// on that log: one cleared or gone under the post writes nothing and answers ErrNotFound.
func (s *Store) WebhookCursorDelivered(ctx context.Context, id, database string, cursor int64, status int) error {
	var written string
	err := s.db.QueryRowContext(ctx, deliverWebhookCursorSQL, id, database, cursor, status).Scan(&written)
	return cursorWritten(err, "deliver webhook cursor")
}

// WebhookCursorFailed records, on the log of a base in a database of its own, a post the receiver did not take — as
// WebhookFailed does on the home's, the backoff and the given up that log's alone. It stands as WebhookCursorDelivered.
func (s *Store) WebhookCursorFailed(ctx context.Context, id, database string, cursor int64, status, attempts int, nextAttemptAt *time.Time) error {
	var written string
	err := s.db.QueryRowContext(ctx, failWebhookCursorSQL, id, database, cursor, attempts, status, nextAttemptAt).Scan(&written)
	return cursorWritten(err, "fail webhook cursor")
}

// cursorWritten is the answer of a cursor's write: a row written is nil, no row — a token that names no webhook, or
// no cursor placed on that log — is ErrNotFound, and the store's own error otherwise.
func cursorWritten(err error, op string) error {
	if errors.Is(err, sql.ErrNoRows) {
		return store.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("%s: %w", op, mapErr(err))
	}
	return nil
}

// WebhookPlaced puts a webhook's cursor at the head of the feed. A token with no webhook, or none by that id,
// is left as it is: the statement writes no row and is no error.
func (s *Store) WebhookPlaced(ctx context.Context, id string, cursor int64) error {
	if _, err := s.db.ExecContext(ctx, placeTokenWebhookSQL, id, cursor); err != nil {
		return fmt.Errorf("place token webhook: %w", mapErr(err))
	}
	return nil
}

// WebhookDelivered records a change delivered to a token's webhook: the cursor, the attempts, the status and the
// failure. The write stands on a token that still names a webhook — one cleared or gone under the post writes
// nothing and answers ErrNotFound, and the pass of a cleared webhook ends there.
func (s *Store) WebhookDelivered(ctx context.Context, id string, cursor int64, status int) error {
	var whURL sql.NullString
	err := s.db.QueryRowContext(ctx, deliverTokenWebhookSQL, id, cursor, status).Scan(&whURL)
	if errors.Is(err, sql.ErrNoRows) {
		return store.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("deliver token webhook: %w", mapErr(err))
	}
	return nil
}

// WebhookFailed records a post the receiver did not take: attempts is how many were made of the change at the
// cursor, nextAttemptAt when the pass comes again — nil gives the change up, moving the cursor to it and growing
// the count of the given up. The write stands on a token that still names a webhook: one cleared or gone under
// the post writes nothing, and answers ErrNotFound — the pass of a cleared webhook ends there.
func (s *Store) WebhookFailed(ctx context.Context, id string, cursor int64, status, attempts int, nextAttemptAt *time.Time) error {
	var whURL sql.NullString
	err := s.db.QueryRowContext(ctx, webhookFailedTokenSQL, id, cursor, attempts, status, nextAttemptAt).Scan(&whURL)
	if errors.Is(err, sql.ErrNoRows) {
		return store.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("fail token webhook: %w", mapErr(err))
	}
	return nil
}
