package service

// A token's webhook at its making and at its change: the mint sets the webhook beside the token, and an
// administrator sets, changes or clears one afterwards. The secret is answered at these two places alone.

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
)

// tokenWebhook reads a webhook's address as asked for: empty is none, and any other stands under the rule
// (validWebhook) — read before anything is written. The answer is the address trimmed, as it stands on the row.
func (t *tokens) tokenWebhook(ctx context.Context, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if _, err := t.svc.validWebhook(ctx, raw); err != nil {
		return "", err
	}
	return raw, nil
}

// attachWebhook sets the webhook a mint asked for, in the request after the token's own: a sequence — the
// store's create writes the token and its row, and this writes the address, a secret minted here and the
// row of the webhook. The token answered carries that secret on its column (never serialized), so a door
// shows it the once. A set that fails takes the token back — a revoke, its own row — so no live token stands
// whose value nobody was shown; when that fails too, the error says the token stands.
func (t *tokens) attachWebhook(ctx context.Context, actor string, tok *store.Token, raw string) (*store.Token, error) {
	if raw == "" {
		return tok, nil
	}
	secret, err := mintWebhookSecret()
	if err != nil {
		return nil, err
	}
	set, err := t.svc.repo.SetTokenWebhook(ctx, tok.ID, raw, secret, &store.AuditRow{
		Actor: actor, Action: store.ActionTokenWebhook, Extra: map[string]any{auditKeyHost: webhookHost(raw)},
	})
	if err == nil {
		set.UserLogin = tok.UserLogin
		return set, nil
	}
	err = fmt.Errorf("the token was made and its webhook was not set: %w", err)
	if rerr := t.svc.repo.RevokeToken(ctx, tok.ID, &store.AuditRow{Actor: actor, Action: store.ActionTokenRevoke,
		Extra: map[string]any{"why": "webhook_not_set"}}); rerr != nil && !errors.Is(rerr, store.ErrNotFound) {
		return nil, fmt.Errorf("%w; it was not taken back and stands live: revoke it by its name", err)
	}
	return nil, fmt.Errorf("%w; it was taken back", err)
}

// auditKeyHost is the one thing of a webhook's address an audit row names.
const auditKeyHost = "host"

// SetTokenWebhookAs sets or changes a token's webhook — an administrator's alone: a session's of that role,
// and no session at all, the command line's. The address stands under the rule, read before the token is; a
// new secret is minted at every change and answered here once — no other answer carries it. The row is
// token.webhook with the host alone. An unknown id, and a revoked token's, is ErrNotFound.
func (t *tokens) SetTokenWebhookAs(ctx context.Context, minter *store.Session, actor, id, raw string) (*store.Token, error) {
	if err := adminNamesWebhook(minter); err != nil {
		return nil, err
	}
	address, err := t.tokenWebhook(ctx, raw)
	if err != nil {
		return nil, err
	}
	if address == "" {
		return nil, fmt.Errorf("%w: the address must be a URL", ErrInvalidWebhook)
	}
	secret, err := mintWebhookSecret()
	if err != nil {
		return nil, err
	}
	tok, err := t.svc.repo.SetTokenWebhook(ctx, id, address, secret, &store.AuditRow{
		Actor: actor, Action: store.ActionTokenWebhook, Extra: map[string]any{auditKeyHost: webhookHost(address)},
	})
	if err != nil {
		return nil, wrap("set token webhook", err)
	}
	return tok, nil
}

// SetTokenWebhookAs is the tokens's method, reached through the service.
func (s *Service) SetTokenWebhookAs(ctx context.Context, minter *store.Session, actor, id, raw string) (*store.Token, error) {
	return s.tokens.SetTokenWebhookAs(ctx, minter, actor, id, raw)
}

// ClearTokenWebhookAs takes a token's webhook away — an administrator's alone. A token with none is left as
// it is and writes no row; an unknown id is ErrNotFound. The row is token.webhook with the host it had.
func (t *tokens) ClearTokenWebhookAs(ctx context.Context, minter *store.Session, actor, id string) error {
	if err := adminNamesWebhook(minter); err != nil {
		return err
	}
	tok, err := t.svc.repo.GetToken(ctx, id)
	if err != nil {
		return wrap("clear token webhook", err)
	}
	if !tok.HasWebhook() {
		return nil
	}
	extra := map[string]any{"cleared": true}
	if host := webhookHost(tok.WebhookURL); host != "" {
		extra[auditKeyHost] = host
	}
	return wrap("clear token webhook", t.svc.repo.ClearTokenWebhook(ctx, id,
		&store.AuditRow{Actor: actor, Action: store.ActionTokenWebhook, Extra: extra}))
}

// ClearTokenWebhookAs is the tokens's method, reached through the service.
func (s *Service) ClearTokenWebhookAs(ctx context.Context, minter *store.Session, actor, id string) error {
	return s.tokens.ClearTokenWebhookAs(ctx, minter, actor, id)
}

// adminNamesWebhook says whether the session the request came with may name a token's webhook.
func adminNamesWebhook(minter *store.Session) error {
	if minter != nil && minter.Role != store.RoleAdmin {
		return fmt.Errorf("%w: a token's webhook is an administrator's alone to set", ErrForbidden)
	}
	return nil
}
