package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// tokenProps are a token node's properties, as its rows are read.
var tokenProps = []string{"id", propName, "called", "hash", "prefix", "scopes", "bundle_ids", "tool_groups", propCreatedAt, "last_used_at", "revoked_at"}

// RevokedMark separates a revoked token's node name from what it was named.
const RevokedMark = "#revoked-"

// revokedName is the name a revoked token's node takes: what it was named,
// the mark and the first eight of its id. No create accepts the form, so two
// tokens of one name never meet on the name's unique index.
func revokedName(name, id string) string {
	return name + RevokedMark + id[:min(len(id), 8)]
}

// ErrTokenNameTaken marks a token that was not created: its name is another
// token's already. The name's unique index refused the write — nothing
// committed, no audit row — and the store answers it typed, naming the name.
// Only that refusal is: a hash that is taken (no minted token shares one), a
// conflict that outlived its sends and a server that did not answer each
// stay the error it is.
var ErrTokenNameTaken = errors.New("capsa: the token name is taken")

// tokenOf is the token of a row that carries tokenProps. A token with no
// `bundle_ids` is restricted to nothing: every bundle (BundleIDs nil); one
// with no `tool_groups` has the installation's groups (ToolGroups nil).
func tokenOf(row *Row) (*Token, error) {
	tok := &Token{
		ID:         row.Str("id"),
		Name:       row.Str(propName),
		Called:     row.Str("called"),
		TokenHash:  row.Str("hash"),
		Prefix:     row.Str("prefix"),
		Scopes:     row.Strs("scopes"),
		BundleIDs:  row.Strs("bundle_ids"),
		ToolGroups: row.Strs("tool_groups"),
		CreatedAt:  row.Time(propCreatedAt),
		LastUsedAt: row.TimePtr("last_used_at"),
		RevokedAt:  row.TimePtr("revoked_at"),
	}
	tok.AllBundles = tok.BundleIDs == nil
	return tok, row.Err()
}

// token finds one token by an indexed property.
func (r *Repo) token(ctx context.Context, prop, value, op string) (*Token, error) {
	row, found, err := r.One(ctx, helixdb.LabelToken, prop, value, tokenProps...)
	if err != nil {
		return nil, opErr(op, err)
	}
	if !found {
		return nil, ErrNotFound
	}
	tok, err := tokenOf(row)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	return tok, nil
}

// CreateToken stores a token and, when audit is given, records its row in
// the same request — the row names the token it is about, by its id, with
// the token's name as its path. bundleIDs nil is every bundle: no
// `bundle_ids` is written then (an absent property is "all of them"; an
// empty array would be "none"). Only the SHA-256 and a prefix are stored,
// never the plaintext. A name that is taken is refused by its unique index
// and answered ErrTokenNameTaken; a hash that is taken is refused by its
// index too, and that error names the index.
func (r *Repo) CreateToken(ctx context.Context, name, hash, prefix string, scopes, bundleIDs []string, audit *AuditRow) (*Token, error) {
	return r.CreateTokenWithGroups(ctx, name, hash, prefix, scopes, bundleIDs, nil, audit)
}

// CreateTokenWithGroups is CreateToken with the token's own tool groups
// (Token.ToolGroups). toolGroups nil or empty is the installation's groups:
// no `tool_groups` is written then. The names are validated by the caller
// (the service): the store writes what it is given, in the order given.
func (r *Repo) CreateTokenWithGroups(ctx context.Context, name, hash, prefix string, scopes, bundleIDs, toolGroups []string, audit *AuditRow) (*Token, error) {
	tok := &Token{ID: newUUID(), Name: name, TokenHash: hash, Prefix: prefix, Scopes: scopes, BundleIDs: bundleIDs, AllBundles: len(bundleIDs) == 0, ToolGroups: toolGroups}
	if tok.BundleIDs != nil && len(tok.BundleIDs) == 0 {
		tok.BundleIDs = nil // an empty restriction is no restriction
	}
	if len(toolGroups) == 0 {
		tok.ToolGroups = nil // an empty list is no list of the token's own
	}
	w := newWrite("create_token")
	props := helix.Props{
		helix.Prop("id", w.Str("_id", tok.ID)),
		helix.Prop(propName, w.Str("_name", name)),
		helix.Prop("hash", w.Str("_hash", hash)),
		helix.Prop("prefix", w.Str("_prefix", prefix)),
		helix.Prop("scopes", w.Strs("_scopes", scopes)),
		helix.Prop(propCreatedAt, helix.ExprTimestamp()),
	}
	if len(bundleIDs) > 0 {
		props = append(props, helix.Prop("bundle_ids", w.Strs("_bundles", bundleIDs)))
	}
	if len(toolGroups) > 0 {
		props = append(props, helix.Prop("tool_groups", w.Strs("_tools", toolGroups)))
	}
	w.Bind("_t", helix.G().AddN(helixdb.LabelToken, props))
	// The server's clock set created_at: read it in the same request.
	w.Project("_made", "_t", propCreatedAt)
	if audit != nil {
		a := *audit
		a.TokenID = tok.ID
		w.CounterIf("_t", helixdb.AuditCounter)
		w.AuditIf("_t", a, nil, tok.Name, a.Extra)
	}
	ans, err := r.Send(ctx, w)
	if err != nil {
		return nil, fmt.Errorf("create token: %w", nameTakenFrom(name, err))
	}
	tok.CreatedAt, err = createdAtOf(ans, "_made")
	if err != nil {
		return nil, err
	}
	return tok, nil
}

// nameTakenFrom answers a failed create: ErrTokenNameTaken, naming the name,
// when the name's unique index refused it — and any other error as it is. A
// violation of another index (the hash's), a conflict that outlived its
// sends and a server that did not answer are never taken for a taken name.
func nameTakenFrom(name string, err error) error {
	taken, ok := errors.AsType[*UniqueViolationError](err)
	if ok && taken.Index == helixdb.IdxTokenName {
		return fmt.Errorf("%w: %s", ErrTokenNameTaken, name)
	}
	return err
}

// createdAtOf reads the creation time a create answers in the same request —
// the server's clock set it — from the node the request projected under
// name: the row and its `created_at`, or an error when the answer did not
// bring it back.
func createdAtOf(ans *Answer, name string) (time.Time, error) {
	made, _, err := ans.Row(name)
	if err != nil {
		return time.Time{}, fmt.Errorf("create token: the token's creation time did not come back: %w", err)
	}
	if made == nil {
		return time.Time{}, errors.New("create token: the token's creation time did not come back")
	}
	if err := made.Err(); err != nil {
		return time.Time{}, fmt.Errorf("create token: %w", err)
	}
	return made.Time(propCreatedAt), nil
}

// GetTokenByHash resolves a plaintext token's hash: the bearer gate's read,
// on every request — one lookup by a unique index.
func (r *Repo) GetTokenByHash(ctx context.Context, hash string) (*Token, error) {
	return r.token(ctx, "hash", hash, "get token by hash")
}

// GetToken returns the token by id.
func (r *Repo) GetToken(ctx context.Context, id string) (*Token, error) {
	return r.token(ctx, "id", id, "get token")
}

// GetTokenByName returns the token by its name.
func (r *Repo) GetTokenByName(ctx context.Context, name string) (*Token, error) {
	return r.token(ctx, propName, name, "get token by name")
}

// ListTokens returns every token, newest first — by the server's clock when
// it was created, and by the node's own id where two were made in one
// millisecond. Revoked tokens are included. It reads the whole label under
// the honest bound (listing.go): listingLimit rows are asked — the engine
// names a read of a whole label an unbounded scan, and is quiet under a
// limit — and more than maxListing is ErrListingBounded, never a cut page.
func (r *Repo) ListTokens(ctx context.Context) ([]Token, error) {
	q := helix.ReadQuery("list_tokens")
	// The limit stands before the order: the engine is quiet under a limit
	// that bounds what it reads (measured 2026-12-07), and an order first
	// reads the whole label to sort it. The first listingLimit nodes of a
	// label within the bound are the whole label, so the order is today's.
	q.VarAs("rows", helix.G().NWithLabel(helixdb.LabelToken).
		Limit(listingLimit).
		OrderByMultiple(
			helix.Ordering{Property: propCreatedAt, Order: helix.OrderDesc},
			helix.Ordering{Property: propID, Order: helix.OrderDesc},
		).
		ValueMap(tokenProps...))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("rows"), &out); err != nil {
		return nil, fmt.Errorf("list tokens: %w", err)
	}
	rows, err := Rows(out["rows"])
	if err != nil {
		return nil, fmt.Errorf("list tokens: %w", err)
	}
	rows, err = bounded("list tokens", helixdb.LabelToken, rows)
	if err != nil {
		return nil, err
	}
	tokens := make([]Token, len(rows))
	for i := range rows {
		tok, err := tokenOf(&rows[i])
		if err != nil {
			return nil, fmt.Errorf("list tokens: %w", err)
		}
		tokens[i] = *tok
	}
	return tokens, nil
}

// RevokeToken revokes a token and, when audit is given, records its row in
// the same request — the row names the token by its id. Its node's name
// becomes revokedName and `called` keeps what it was named: the name is
// free for the next token. The token is read first and the write stands on
// the node the read saw, live and under that name. Revoking twice is not an
// error and writes no second row; an unknown id is ErrNotFound.
func (r *Repo) RevokeToken(ctx context.Context, id string, audit *AuditRow) error {
	tok, err := r.token(ctx, "id", id, "revoke token")
	if err != nil {
		return err
	}
	if !tok.Active() {
		return nil // revoked already: nothing more to do
	}
	if _, err := r.releaseTokenName(ctx, tok, audit); err != nil {
		return fmt.Errorf("revoke token: %w", err)
	}
	return nil
}

// ReleaseTokenName frees the name of a token revoked before `called` was
// kept: its node still holds the name, and no create under that name can
// stand while it does. It is the create's second chance under the name, and
// one guarded write. It answers false, writing nothing, when the node is not
// as expected — live, renamed already or gone. No audit row: the revoke's
// row named the token already.
func (r *Repo) ReleaseTokenName(ctx context.Context, id string) (bool, error) {
	tok, err := r.token(ctx, "id", id, "release token name")
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	if tok.Active() || tok.Called != "" {
		return false, nil
	}
	done, err := r.releaseTokenName(ctx, tok, nil)
	if err != nil {
		return false, fmt.Errorf("release token name: %w", err)
	}
	return done, nil
}

// releaseTokenName is the one guarded write that frees a token's name: on
// the node the caller read — live under the name when audit is given, the
// revoke, and revoked under its plain name when it is not. `called` becomes
// the name and `name` the form no create accepts. The lane is refused, and
// nothing is written, where the node is not as the read saw it.
func (r *Repo) releaseTokenName(ctx context.Context, tok *Token, audit *AuditRow) (bool, error) {
	w := newWrite("release_token_name")
	name := w.Str("_name", tok.Name)
	w.Lookup("_t", helixdb.LabelToken, "id", w.Str("_id", tok.ID))
	guard := []helix.Predicate{helix.PredEq(propName, name)}
	props := helix.Props{
		helix.Prop(propName, w.Str("_freed", revokedName(tok.Name, tok.ID))),
		helix.Prop("called", name),
	}
	if audit != nil {
		// The lane: the token, while it is still active.
		guard = append(guard, helix.PredIsNull("revoked_at"))
		props = append(props, helix.Prop("revoked_at", helix.ExprTimestamp()))
	} else {
		guard = append(guard, helix.PredIsNotNull("revoked_at"), helix.PredIsNull("called"))
	}
	w.When("u", "_t", Of("_t", guard...))
	w.Set("s", "u", "u", props)
	if audit != nil {
		a := *audit
		a.TokenID = tok.ID
		w.CounterIf("u", helixdb.AuditCounter)
		w.AuditIf("u", a, nil, tok.ID, a.Extra)
	}
	ans, err := r.Send(ctx, w)
	if err != nil {
		return false, err
	}
	return ans.Has("s"), nil // s wrote: the name is free
}

// TouchToken records a use of the token: `last_used_at` is the server's
// clock. A missing id is not an error. It records use, not knowledge, so it
// is never awaited (doc.go, "A sequence of requests" — the exception): the
// search and the inbox call that end with it answer without waiting for a
// flush of the write-ahead log, and a server killed inside the interval
// loses the timestamp and nothing else.
func (r *Repo) TouchToken(ctx context.Context, id string) error {
	w := newWrite("touch_token")
	w.Lookup("_t", helixdb.LabelToken, "id", w.Str("_id", id))
	w.Set("s", "_t", "_t", helix.Props{helix.Prop("last_used_at", helix.ExprTimestamp())})
	if _, err := r.Send(ctx, w, Unawaited()); err != nil {
		return fmt.Errorf("touch token: %w", err)
	}
	return nil
}
