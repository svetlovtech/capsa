package store

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// Scopes a token can carry.
const (
	ScopeRead  = "read"  // memory_search, memory_get, memory_list
	ScopeWrite = "write" // memory_put, memory_remember, memory_deprecate
	ScopeAdmin = "admin" // the admin API: tokens, bundles, logs
	// ScopeSkills writes concepts of type Skill — the text an agent runs
	// under. It is a write scope of its own: `write` alone does not change
	// a skill, `skills` alone does not change anything else, and `admin`
	// does not imply it.
	ScopeSkills = "skills"
)

// Token is an agent's bearer token. The plaintext exists only at creation.
type Token struct {
	ID   string `db:"id" json:"id"`
	Name string `db:"name" json:"name"`
	// TokenHash is never serialized: it is what an attacker would need to
	// forge a token, and no API has a reason to show it.
	TokenHash string   `db:"token_hash" json:"-"`
	Prefix    string   `db:"prefix" json:"prefix"`
	Scopes    []string `db:"scopes" json:"scopes"`
	// BundleIDs restricts the token to these bundles; nil means all of them.
	BundleIDs  []string   `db:"bundle_ids" json:"bundle_ids,omitempty"`
	AllBundles bool       `db:"-" json:"all_bundles"`
	CreatedAt  time.Time  `db:"created_at" json:"created_at"`
	LastUsedAt *time.Time `db:"last_used_at" json:"last_used_at,omitempty"`
	RevokedAt  *time.Time `db:"revoked_at" json:"revoked_at,omitempty"`
}

//nolint:gosec // G101: a column list, not a credential
const tokenColumns = `id AS id, name AS name, token_hash AS token_hash, prefix AS prefix, scopes AS scopes,
	bundle_ids AS bundle_ids, created_at AS created_at, last_used_at AS last_used_at, revoked_at AS revoked_at`

// HasScope reports whether the token carries the scope.
func (t *Token) HasScope(scope string) bool { return slices.Contains(t.Scopes, scope) }

// Active reports whether the token may be used.
func (t *Token) Active() bool { return t.RevokedAt == nil }

// AllowsBundle reports whether the token may touch the bundle.
func (t *Token) AllowsBundle(bundleID string) bool {
	return len(t.BundleIDs) == 0 || slices.Contains(t.BundleIDs, bundleID)
}

// CreateToken stores a token and, when audit is given, records its row in
// the same transaction — the row names the token it is about. bundleIDs is
// nil for all bundles.
func (r *Repo) CreateToken(ctx context.Context, name, hash, prefix string, scopes, bundleIDs []string, audit *AuditRow) (*Token, error) {
	if len(bundleIDs) == 0 {
		bundleIDs = nil
	}
	var tok Token
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `INSERT INTO memory_tokens (name, token_hash, prefix, scopes, bundle_ids)
			VALUES ($1, $2, $3, $4, $5::uuid[]) RETURNING `+tokenColumns,
			name, hash, prefix, toArray(scopes), bundleIDs)
		if err != nil {
			return fmt.Errorf("create token: %w", mapErr(err))
		}
		tok, err = pgx.CollectOneRow(rows, pgx.RowToStructByName[Token])
		if err != nil {
			return opErr("create token", err)
		}
		if audit != nil {
			a := *audit
			a.TokenID = tok.ID
			return insertAudit(ctx, tx, a, "", tok.Name, detailOfExtra(a.Extra))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &tok, nil
}

// GetTokenByHash resolves a plaintext token's hash.
func (r *Repo) GetTokenByHash(ctx context.Context, hash string) (*Token, error) {
	rows, err := r.conn().Query(ctx, `SELECT `+tokenColumns+` FROM memory_tokens WHERE token_hash = $1`, hash)
	if err != nil {
		return nil, opErr("get token by hash", err)
	}
	tok, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Token])
	if err != nil {
		return nil, opErr("get token by hash", err)
	}
	return &tok, nil
}

// GetToken returns the token by id.
func (r *Repo) GetToken(ctx context.Context, id string) (*Token, error) {
	rows, err := r.conn().Query(ctx, `SELECT `+tokenColumns+` FROM memory_tokens WHERE id = $1::uuid`, id)
	if err != nil {
		return nil, opErr("get token", err)
	}
	tok, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Token])
	if err != nil {
		return nil, opErr("get token", err)
	}
	return &tok, nil
}

// ListTokens returns every token, newest first.
func (r *Repo) ListTokens(ctx context.Context) ([]Token, error) {
	rows, err := r.conn().Query(ctx, `SELECT `+tokenColumns+` FROM memory_tokens ORDER BY created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list tokens: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[Token])
	return out, opErr("list tokens", err)
}

// RevokeToken revokes a token and, when audit is given, records its row in
// the same transaction; revoking twice is not an error.
func (r *Repo) RevokeToken(ctx context.Context, id string, audit *AuditRow) error {
	return r.withTx(ctx, func(tx pgx.Tx) error {
		ct, err := tx.Exec(ctx, `UPDATE memory_tokens SET revoked_at = now() WHERE id = $1::uuid AND revoked_at IS NULL`, id)
		if err != nil {
			return fmt.Errorf("revoke token: %w", mapErr(err))
		}
		if ct.RowsAffected() == 0 {
			if _, err := r.GetToken(ctx, id); err != nil {
				return err
			}
			return nil // revoked already: nothing changed, nothing to record
		}
		if audit != nil {
			a := *audit
			a.TokenID = id
			return insertAudit(ctx, tx, a, "", id, detailOfExtra(a.Extra)) // the row names the token by its id
		}
		return nil
	})
}

// TouchToken records a use of the token.
func (r *Repo) TouchToken(ctx context.Context, id string) error {
	if _, err := r.conn().Exec(ctx, `UPDATE memory_tokens SET last_used_at = now() WHERE id = $1::uuid`, id); err != nil {
		return fmt.Errorf("touch token: %w", mapErr(err))
	}
	return nil
}

// GetTokenByName returns the token by its name.
func (r *Repo) GetTokenByName(ctx context.Context, name string) (*Token, error) {
	rows, err := r.conn().Query(ctx, `SELECT `+tokenColumns+` FROM memory_tokens WHERE name = $1`, name)
	if err != nil {
		return nil, opErr("get token by name", err)
	}
	tok, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Token])
	if err != nil {
		return nil, opErr("get token by name", err)
	}
	return &tok, nil
}
