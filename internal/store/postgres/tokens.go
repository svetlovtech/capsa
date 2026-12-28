package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// A token is one row. Its two unique indexes are named apart, because a refused create answers the index by its
// name and the store tells a taken name from a taken hash by it.

const (
	idxTokenName = "token.name"

	// tokenColumns is what every read of a token selects, in scanToken's order. Every name is bare — the
	// column's alone — so the insert's RETURNING names the target row, and a read beside the token's account
	// qualifies the list (qualified). The webhook's columns follow: a token made before them has them NULL or at
	// their default, and the scan reads no webhook there.
	tokenColumns = `id, name, hash, data, created_at, last_used_at, revoked_at, user_id, webhook_url, webhook_secret, webhook_cursor,` +
		` webhook_attempts, webhook_next_attempt_at, webhook_last_status, webhook_failing_since, webhook_given_up`
)

// grantsOfToken is the grants of a token's account as the one read of a request selects them: the shape the
// session's statement answers — the base's id and slug, the level and the tool groups — keyed on the account the
// row names. An account that holds no base answers an empty list.
//
//nolint:gosec // G101: a statement's text, not a credential
const grantsOfToken = `(SELECT COALESCE(json_agg(json_build_object('id', b.id, 'slug', b.slug, 'level', ub.level, 'groups', ub.tool_groups) ORDER BY b.id), '[]'::json)
	FROM user_bundles ub JOIN bundles b ON b.id = ub.bundle_id WHERE ub.user_id = t.user_id)`

// tokenByHashSQL is the one read of every request with a bearer token: the token by the hash of what the caller
// sent — the unique index — and, in the same statement, the account it is made for as it stands at this read: the
// login, the role, whether it is disabled and the grants. The account is a LEFT JOIN, so the installation's token,
// bound to none, reads NULLs there and is cut by nothing. No second round trip is ever made for the account.
// After tokenColumns come, in GetTokenByHash's order: the login, the role, disabled_at and the grants.
var tokenByHashSQL = `SELECT ` + qualified("t", tokenColumns) + `, u.login, u.role, u.disabled_at, ` + grantsOfToken + `
	FROM tokens t LEFT JOIN users u ON u.id = t.user_id WHERE t.hash = $1`

// listTokensSQL is the listing, each token with the login of its account — NULL on the installation's.
//
//nolint:gosec // G202: the statement is the package's own text; a value travels as a parameter
var listTokensSQL = `SELECT ` + qualified("t", tokenColumns) + `, u.login FROM tokens t LEFT JOIN users u ON u.id = t.user_id
	ORDER BY t.created_at DESC, t.id DESC LIMIT $1`

// qualified is a list of bare column names as a read beside a join selects them: each under the table's name.
func qualified(table, columns string) string {
	names := strings.Split(columns, ", ")
	for i := range names {
		names[i] = table + "." + names[i]
	}
	return strings.Join(names, ", ")
}

// tokenData is what a token's data holds: no bundle_ids is every bundle, no tool_groups the installation's groups,
// no expires_at a token that lives until it is revoked.
type tokenData struct {
	Prefix     string     `json:"prefix"`
	Scopes     []string   `json:"scopes"`
	BundleIDs  []string   `json:"bundle_ids,omitempty"`
	ToolGroups []string   `json:"tool_groups,omitempty"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	Called     string     `json:"called,omitempty"`
}

// The two statements that free a token's name: `called` keeps what it was named and `name` takes the form no create
// accepts. Each stands on the row as it was read: the revoke's on a live token under its name, the release's on a
// revoked one that still holds its plain name.
const (
	//nolint:gosec // G101: a statement's text, not a credential
	revokeTokenSQL = `UPDATE tokens
		SET name = $3, data = jsonb_set(data, '{called}', to_jsonb($2::text)), revoked_at = clock_timestamp()
		WHERE id = $1 AND name = $2 AND revoked_at IS NULL`
	//nolint:gosec // G101: a statement's text, not a credential
	releaseTokenNameSQL = `UPDATE tokens
		SET name = $3, data = jsonb_set(data, '{called}', to_jsonb($2::text))
		WHERE id = $1 AND name = $2 AND revoked_at IS NOT NULL AND data->>'called' IS NULL`
)

// revokedName is the name a revoked token's row takes: what it was named, the mark and the first eight of its id.
func revokedName(name, id string) string {
	return name + store.RevokedMark + id[:min(len(id), 8)]
}

// scanToken decodes one row of tokenColumns: the token as it is stored, its times the server's, in UTC. The
// account is nullable — the installation's token names none — and after is whatever the statement selects past
// the columns, scanned in the caller's own variables.
func scanToken(scan func(dest ...any) error, after ...any) (*store.Token, error) {
	var (
		t       store.Token
		raw     []byte
		user    sql.NullString
		whURL   sql.NullString
		whSec   sql.NullString
		whCur   sql.NullInt64
		whNext  sql.NullTime
		whLast  sql.NullInt64
		whSince sql.NullTime
		whGave  int64
	)
	dest := make([]any, 0, 16+len(after))
	dest = append(dest, &t.ID, &t.Name, &t.TokenHash, &raw, &t.CreatedAt, &t.LastUsedAt, &t.RevokedAt, &user,
		&whURL, &whSec, &whCur, &t.WebhookAttempts, &whNext, &whLast, &whSince, &whGave)
	if err := scan(append(dest, after...)...); err != nil {
		return nil, err
	}
	t.UserID = user.String
	t.WebhookURL, t.WebhookSecret = whURL.String, whSec.String
	if whCur.Valid {
		cursor := whCur.Int64
		t.WebhookCursor = &cursor
	}
	if whNext.Valid {
		at := utc(whNext.Time)
		t.WebhookNextAttemptAt = &at
	}
	if whLast.Valid {
		status := int(whLast.Int64)
		t.WebhookLastStatus = &status
	}
	if whSince.Valid {
		at := utc(whSince.Time)
		t.WebhookFailingSince = &at
	}
	t.WebhookGivenUp = whGave
	t.Webhook = webhookView(&t)
	var d tokenData
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, fmt.Errorf("a token's data: %w", err)
	}
	t.Prefix, t.Scopes, t.Called = d.Prefix, d.Scopes, d.Called
	t.BundleIDs, t.ToolGroups = d.BundleIDs, d.ToolGroups
	if len(t.BundleIDs) == 0 {
		t.BundleIDs = nil // an empty restriction is no restriction: every bundle
	}
	if len(t.ToolGroups) == 0 {
		t.ToolGroups = nil // an empty list is no list of the token's own
	}
	t.AllBundles = t.BundleIDs == nil
	t.CreatedAt = utc(t.CreatedAt)
	if t.LastUsedAt != nil {
		last := utc(*t.LastUsedAt)
		t.LastUsedAt = &last
	}
	if t.RevokedAt != nil {
		at := utc(*t.RevokedAt)
		t.RevokedAt = &at
	}
	if d.ExpiresAt != nil {
		at := utc(*d.ExpiresAt)
		t.ExpiresAt = &at
	}
	return &t, nil
}

// oneToken reads one token by an indexed column. No row is ErrNotFound.
func oneToken(row *sql.Row, op string) (*store.Token, error) {
	tok, err := scanToken(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	return tok, nil
}

// nameTaken answers a failed create: ErrTokenNameTaken, naming the name, when the name's unique index refused it —
// and any other error as it is. A taken hash is never read as a taken name: it stays the violation that names its
// index, and its text carries neither the value nor the server's message.
func nameTaken(name string, err error) error {
	taken, ok := errors.AsType[*store.UniqueViolationError](err)
	if ok && taken.Index == idxTokenName {
		return fmt.Errorf("create token: %w: %s", store.ErrTokenNameTaken, name)
	}
	if err != nil {
		return fmt.Errorf("create token: %w", err)
	}
	return nil
}

// CreateToken stores a token and, when audit is given, records its row in the same transaction. See
// CreateTokenWithGroups.
func (s *Store) CreateToken(ctx context.Context, name, hash, prefix string, scopes, bundleIDs []string, audit *store.AuditRow) (*store.Token, error) {
	return s.CreateTokenWithGroups(ctx, name, hash, prefix, scopes, bundleIDs, nil, audit)
}

// CreateTokenWithGroups stores a token — the hash and a prefix alone, never the plaintext — and, when audit is
// given, records its row in the same transaction, naming the token by its id with its name as the path. A bundle
// restriction that is nil or empty is every bundle, and tool groups that are nil or empty are the installation's:
// neither is written. The id is the server's own uuid and created_at its clock, read back in the transaction. A
// name that is taken is refused by its unique index and answered ErrTokenNameTaken; a hash that is taken is
// refused by its index, and that error names it. A refused create writes neither the token nor its row.
func (s *Store) CreateTokenWithGroups(ctx context.Context, name, hash, prefix string, scopes, bundleIDs, toolGroups []string, audit *store.AuditRow) (*store.Token, error) {
	return s.CreateTokenWithExpiry(ctx, name, hash, prefix, scopes, bundleIDs, toolGroups, nil, audit)
}

// CreateTokenWithExpiry is CreateTokenWithGroups with the token's life: expiresAt is written in the token's data
// as RFC 3339 in UTC, at the milliseconds a read keeps (utc), so the row and every read answer the same moment;
// nil is no expiry, and nothing is written for it.
func (s *Store) CreateTokenWithExpiry(ctx context.Context, name, hash, prefix string, scopes, bundleIDs, toolGroups []string, expiresAt *time.Time, audit *store.AuditRow) (*store.Token, error) {
	return s.CreateTokenFor(ctx, "", name, hash, prefix, scopes, bundleIDs, toolGroups, expiresAt, audit)
}

// CreateTokenFor is CreateTokenWithExpiry made for an account: userID is written in the row and names the
// account by id; empty is NULL, the installation's token. The account is not read here — a token's rights are
// cut by it where the token is read (GetTokenByHash), never at its making: the service refuses a right the
// account does not hold before anything comes here. A userID that names no account is refused by the row's
// reference to users, and nothing is written.
func (s *Store) CreateTokenFor(ctx context.Context, userID, name, hash, prefix string, scopes, bundleIDs, toolGroups []string, expiresAt *time.Time, audit *store.AuditRow) (*store.Token, error) {
	if len(bundleIDs) == 0 {
		bundleIDs = nil // an empty restriction is no restriction
	}
	if len(toolGroups) == 0 {
		toolGroups = nil // an empty list is no list of the token's own
	}
	if scopes == nil {
		scopes = []string{}
	}
	if expiresAt != nil {
		at := utc(*expiresAt)
		expiresAt = &at
	}
	raw, err := json.Marshal(tokenData{Prefix: prefix, Scopes: scopes, BundleIDs: bundleIDs, ToolGroups: toolGroups, ExpiresAt: expiresAt})
	if err != nil {
		return nil, fmt.Errorf("create token: a token's data: %w", err)
	}
	var made *store.Token
	err = s.transact(ctx, func(tx *sql.Tx) error {
		tok, err := scanToken(tx.QueryRowContext(ctx, `INSERT INTO tokens (id, name, hash, data, created_at, user_id)
			VALUES (gen_random_uuid(), $1, $2, $3::jsonb, clock_timestamp(), NULLIF($4, '')) RETURNING `+tokenColumns, name, hash, raw, userID).Scan)
		if err != nil {
			return nameTaken(name, mapErr(err))
		}
		if audit != nil {
			a := *audit
			a.TokenID = tok.ID
			if err := auditRow(ctx, tx, a, nil, tok.Name, a.Extra); err != nil {
				return fmt.Errorf("create token: %w", mapErr(err))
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

// GetTokenByHash is the one read of a request with a bearer token: the token by the hash of what the caller sent
// — one lookup by a unique index — and, in the same statement, the account it is made for as it stands at this
// read (Token.UserLogin and Token.Account): its role, whether it is disabled, and its grants. The token's own
// rights are answered as they are stored; the cut is the service's. The installation's token answers no account:
// Account is nil. No row is ErrNotFound. A revoked and an expired token are answered as they are — the caller
// judges them.
func (s *Store) GetTokenByHash(ctx context.Context, hash string) (*store.Token, error) {
	const op = "get token by hash"
	var (
		login    sql.NullString
		role     sql.NullString
		disabled sql.NullTime
		grants   []byte
	)
	tok, err := scanToken(func(dest ...any) error {
		return s.db.QueryRowContext(ctx, tokenByHashSQL, hash).Scan(dest...)
	}, &login, &role, &disabled, &grants)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	if !role.Valid {
		return tok, nil // the installation's token: bound to no account
	}
	return tok, accountOn(tok, op, login, role, disabled, grants)
}

// accountOn is the account a read of a token selects beside it — GetTokenByHash's and WebhookDue's — set on the
// token: the login, the role, whether it is disabled and the grants, as the row stands at that read. A role that
// stands is an account; an account that holds no base has no grants.
func accountOn(tok *store.Token, op string, login, role sql.NullString, disabled sql.NullTime, grants []byte) error {
	tok.UserLogin = login.String
	tok.Account = &store.TokenAccount{Role: role.String, Disabled: disabled.Valid}
	if len(grants) == 0 {
		return nil
	}
	var given []store.Grant
	if err := json.Unmarshal(grants, &given); err != nil {
		return fmt.Errorf("%s: the grants of a token's account: %w", op, err)
	}
	if len(given) > 0 {
		tok.Account.Grants = given // none is nil, never an empty list
	}
	noEmptyGroups(tok.Account.Grants)
	return nil
}

// GetToken returns the token by id.
func (s *Store) GetToken(ctx context.Context, id string) (*store.Token, error) {
	tok, err := oneToken(s.db.QueryRowContext(ctx, `SELECT `+tokenColumns+` FROM tokens WHERE id = $1`, id), "get token")
	if err != nil {
		return nil, err
	}
	return tok, s.webhookPending(ctx, tok)
}

// GetTokenByName returns the token by its name.
func (s *Store) GetTokenByName(ctx context.Context, name string) (*store.Token, error) {
	tok, err := oneToken(s.db.QueryRowContext(ctx, `SELECT `+tokenColumns+` FROM tokens WHERE name = $1`, name), "get token by name")
	if err != nil {
		return nil, err
	}
	return tok, s.webhookPending(ctx, tok)
}

// ListTokens returns every token, newest first — by the clock at its creation and by its id where two share an
// instant — each naming its account: by id on the row and by its login. Revoked tokens are included. More than
// maxListing tokens is ErrListingBounded, never a cut listing.
func (s *Store) ListTokens(ctx context.Context) ([]store.Token, error) {
	const op = "list tokens"
	rows, err := s.db.QueryContext(ctx, listTokensSQL, listingLimit)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	list := make([]store.Token, 0, 8)
	for rows.Next() {
		var login sql.NullString
		tok, err := scanToken(rows.Scan, &login)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", op, mapErr(err))
		}
		tok.UserLogin = login.String
		list = append(list, *tok)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	// The rows are closed before a count is asked: their connection is the pool's again. A count open inside the
	// loop would hold one connection while it waits for another, and as many listings at once as the pool holds
	// connections would wait for each other until their contexts ran out.
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	if len(list) >= listingLimit {
		return nil, fmt.Errorf("%s: more than %d tokens, and a listing is bounded at %d: %w", op, maxListing, maxListing, store.ErrListingBounded)
	}
	for i := range list {
		if err := s.webhookPending(ctx, &list[i]); err != nil {
			return nil, fmt.Errorf("%s: %w", op, mapErr(err))
		}
	}
	return list, nil
}

// RevokeToken revokes a token and, when audit is given, records its row in the same transaction, naming the token
// by its id. The row is read under a lock and the write stands on the row the read saw: live and under its name.
// Its name becomes a form no create accepts and `called` keeps what it was named, so the name is free again.
// Revoking twice is not an error and writes no second row; an unknown id is ErrNotFound.
func (s *Store) RevokeToken(ctx context.Context, id string, audit *store.AuditRow) error {
	var wrote bool
	err := s.transact(ctx, func(tx *sql.Tx) error {
		var name string
		var revoked bool
		err := tx.QueryRowContext(ctx, `SELECT name, revoked_at IS NOT NULL FROM tokens WHERE id = $1 FOR UPDATE`, id).Scan(&name, &revoked)
		if errors.Is(err, sql.ErrNoRows) {
			return store.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("revoke token: %w", mapErr(err))
		}
		if revoked {
			return nil // revoked already: nothing more to do
		}
		freed, err := freeTokenName(ctx, tx, revokeTokenSQL, id, name)
		if err != nil {
			return fmt.Errorf("revoke token: %w", err)
		}
		wrote = freed
		if audit != nil {
			a := *audit
			a.TokenID = id
			if err := auditRow(ctx, tx, a, nil, id, a.Extra); err != nil {
				return fmt.Errorf("revoke token: %w", err)
			}
		}
		wrote = true
		return nil
	})
	if err != nil {
		return err
	}
	if wrote {
		s.wakeFeed()
	}
	return nil
}

// freeTokenName runs one of the two statements that free a token's name on the row named by id and still called
// name. It answers whether the statement wrote: false when the row was not as the caller read it.
func freeTokenName(ctx context.Context, tx *sql.Tx, statement, id, name string) (bool, error) {
	res, err := tx.ExecContext(ctx, statement, id, name, revokedName(name, id))
	if err != nil {
		return false, mapErr(err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("a token's name: %w", mapErr(err))
	}
	return n == 1, nil
}

// ReleaseTokenName frees the name of a token revoked before `called` was kept: its row still holds the name, and
// no create under that name can stand while it does. One guarded write. It answers false, writing nothing, when
// the row is not as expected — live, renamed already or gone. No audit row: the revoke's row named the token.
func (s *Store) ReleaseTokenName(ctx context.Context, id string) (bool, error) {
	tok, err := s.GetToken(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if tok.Active() || tok.Called != "" {
		return false, nil
	}
	var done bool
	err = s.transact(ctx, func(tx *sql.Tx) error {
		var err error
		done, err = freeTokenName(ctx, tx, releaseTokenNameSQL, tok.ID, tok.Name)
		return err
	})
	if err != nil {
		return false, fmt.Errorf("release token name: %w", err)
	}
	return done, nil
}

// TouchToken records a use of the token: last_used_at is the server's clock. A missing id is not an error. The
// send options change nothing: a statement is always awaited.
func (s *Store) TouchToken(ctx context.Context, id string) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE tokens SET last_used_at = clock_timestamp() WHERE id = $1`, id); err != nil {
		return fmt.Errorf("touch token: %w", mapErr(err))
	}
	return nil
}
