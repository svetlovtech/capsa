package service

// The agent tokens: made with their scopes, their groups and their bundles, authenticated, listed, revoked

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/store"
)

// tokens is the agent tokens. It holds the service alone: the store is read through it at each call, as a test
// sets it after New.
type tokens struct {
	svc *Service
}

// newTokens makes the agent tokens.
func newTokens(svc *Service) *tokens {
	return &tokens{svc: svc}
}

var allScopes = []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}

// removedScopeSkills is the scope of the Skill feature, which left capsa: refused by name, as removed.
// A token of a past build that carries it keeps working — the gate never asks for it.
const removedScopeSkills = "skills"

// ErrInvalidTokenName is a name no token may take.
var ErrInvalidTokenName = errors.New("invalid token name")

// revokedNameForm is the name a revoked token's node takes: the create
// refuses it, so the form stays the revoke's alone.
var revokedNameForm = regexp.MustCompile(regexp.QuoteMeta(store.RevokedMark) + `[0-9a-f]{8}$`)

// CreateToken is a seam the tests read: the installation's token, of every tool group and with no life of its own.
func (t *tokens) CreateToken(ctx context.Context, actor, name string, scopes, bundles []string) (string, *store.Token, error) {
	return t.mintInstalled(ctx, actor, &MintRequest{Name: name, Scopes: scopes, Bundles: bundles})
}

// CreateToken is the tokens's method, reached through the service.
func (s *Service) CreateToken(ctx context.Context, actor, name string, scopes, bundles []string) (string, *store.Token, error) {
	return s.tokens.CreateToken(ctx, actor, name, scopes, bundles)
}

// The two names the server's rule reads in a tool group list: core is within memory, and memory
// cannot be turned off — only narrowed to core.
const (
	groupMemory = "memory"
	groupCore   = "core"
)

// TokenGroups is every name a token's own groups and an account's grant may hold, in the catalog's order:
// the registry's names as the registry stands (plugin.GroupNames) — the three groups on by default, `core`,
// the tools every agent needs, `literal`, which is not on by default (docs/mcp.md §3), and the group of every
// registered plugin. Every door that reads a group list reads it here: a token made with `--tools`, an
// account's grant, the meet of a token's groups with its account's. The MCP package cannot be imported
// here — it imports this one — so a test there holds the lists equal.
func TokenGroups() []string { return plugin.GroupNames() }

// ToolGroups is the installation's tool groups: every group that is on, as the MCP server has them, in the
// order the README documents them — which is not a parsed list's. Config.Tools is what CAPSA_TOOLS left
// there (mcp.ParseGroups) or a list built by hand that nothing normalized, so the server's rule is applied
// here again: an empty list is the three on by default, and a list that names neither core nor memory has
// memory on. A name that is no group's is not added, and Config.Tools itself is never rewritten. The MCP
// package cannot be imported here — a test there holds the two equal. A token's own groups narrow its
// catalog and are never among them.
func (t *tokens) ToolGroups() []string {
	on := toolGroupsOn(t.svc.cfg.Tools)
	if len(on) == 0 {
		on = plugin.DefaultGroups()
	}
	if !slices.Contains(on, groupCore) && !slices.Contains(on, groupMemory) {
		on = append(on, groupMemory) // memory is always on, unless the list narrows it to core
	}
	var out []string
	for _, name := range plugin.GroupNames() {
		if slices.Contains(on, name) {
			out = append(out, name)
		}
	}
	return out
}

// ToolGroups is the tokens's method, reached through the service.
func (s *Service) ToolGroups() []string {
	return s.tokens.ToolGroups()
}

// toolGroupsOn reads a tool group list as the server does: a name is trimmed and an empty one is
// dropped. The copy is the caller's own — Config.Tools is never written.
func toolGroupsOn(list []string) []string {
	var out []string
	for _, name := range list {
		if name = strings.TrimSpace(name); name != "" {
			out = append(out, name)
		}
	}
	return out
}

// ErrInvalidToolGroup is a token's tool group that is no group's name.
var ErrInvalidToolGroup = errors.New("invalid tool group")

// CreateTokenWithGroups is a seam the tests read: CreateToken with the token's own tool groups.
func (t *tokens) CreateTokenWithGroups(ctx context.Context, actor, name string, scopes, bundles, tools []string) (string, *store.Token, error) {
	return t.mintInstalled(ctx, actor, &MintRequest{Name: name, Scopes: scopes, Bundles: bundles, Tools: tools})
}

// CreateTokenWithGroups is the tokens's method, reached through the service.
func (s *Service) CreateTokenWithGroups(ctx context.Context, actor, name string, scopes, bundles, tools []string) (string, *store.Token, error) {
	return s.tokens.CreateTokenWithGroups(ctx, actor, name, scopes, bundles, tools)
}

// CreateTokenWithExpiry is a seam the tests read: CreateToken with the token's own tool groups and its life.
func (t *tokens) CreateTokenWithExpiry(ctx context.Context, actor, name string, scopes, bundles, tools []string, expiresAt *time.Time) (string, *store.Token, error) {
	return t.mintInstalled(ctx, actor, &MintRequest{Name: name, Scopes: scopes, Bundles: bundles, Tools: tools, ExpiresAt: expiresAt})
}

// CreateTokenWithExpiry is the tokens's method, reached through the service.
func (s *Service) CreateTokenWithExpiry(ctx context.Context, actor, name string, scopes, bundles, tools []string, expiresAt *time.Time) (string, *store.Token, error) {
	return s.tokens.CreateTokenWithExpiry(ctx, actor, name, scopes, bundles, tools, expiresAt)
}

// mintInstalled reads a token as asked for and makes the installation's token. The row is written in the token's
// request: the value exists once, so a token that could not be recorded is not minted at all.
func (t *tokens) mintInstalled(ctx context.Context, actor string, asked *MintRequest) (string, *store.Token, error) {
	req, err := t.readTokenRequest(ctx, asked)
	if err != nil {
		return "", nil, err
	}
	plaintext, err := mintToken()
	if err != nil {
		return "", nil, err
	}
	prefix := plaintext[:mintPrefixLen]
	tok, err := t.mintUnderName(ctx, req.name, func() (*store.Token, error) {
		return t.svc.repo.CreateTokenWithExpiry(ctx, req.name, hashToken(plaintext), prefix, req.scopes, req.bundles, req.tools, req.expiresAt,
			&store.AuditRow{Actor: actor, Action: store.ActionTokenCreate, Extra: req.auditDetail(prefix)})
	})
	if err != nil {
		return "", nil, mintRefused(req.name, err)
	}
	tok, err = t.attachWebhook(ctx, actor, tok, req.webhook)
	if err != nil {
		return "", nil, err
	}
	return plaintext, tok, nil
}

// tokenRequest is a token as asked for, read as it is stored: the name trimmed, the scopes sorted and without a
// repeat, the tool groups normalized, the moment in UTC and the bases by their ids.
type tokenRequest struct {
	name      string
	scopes    []string
	tools     []string
	expiresAt *time.Time
	bundles   []string
	webhook   string
}

// readTokenRequest reads a token as asked for, in the order a client reads the first refusal: the name, the
// scopes, the tool groups, the moment, the bases, the webhook.
func (t *tokens) readTokenRequest(ctx context.Context, asked *MintRequest) (*tokenRequest, error) {
	name, err := validTokenName(asked.Name)
	if err != nil {
		return nil, err
	}
	scopes, err := tokenScopes(asked.Scopes)
	if err != nil {
		return nil, err
	}
	tools, err := normalizeToolGroups(asked.Tools)
	if err != nil {
		return nil, err
	}
	expiresAt, err := t.tokenExpiry(asked.ExpiresAt)
	if err != nil {
		return nil, err
	}
	ids, err := t.tokenBundles(ctx, asked.Bundles)
	if err != nil {
		return nil, err
	}
	webhook, err := t.tokenWebhook(ctx, asked.Webhook)
	if err != nil {
		return nil, err
	}
	return &tokenRequest{name: name, scopes: scopes, tools: tools, expiresAt: expiresAt, bundles: ids, webhook: webhook}, nil
}

// auditDetail is the row's detail of a mint: identifiers and a moment, never the value — the prefix alone,
// like the scopes.
func (r *tokenRequest) auditDetail(prefix string) map[string]any {
	extra := map[string]any{auditKeyScopes: r.scopes, auditKeyBundles: r.bundles, auditKeyPrefix: prefix}
	if len(r.tools) > 0 {
		extra["tools"] = r.tools // the audit detail carries identifiers, never a secret
	}
	if r.expiresAt != nil {
		extra["expires_at"] = r.expiresAt.Format(time.RFC3339) // a moment, never a value of the token
	}
	return extra
}

// tokenExpiry reads a token's life: nil is none; a moment that has passed is ErrInvalidTime.
func (t *tokens) tokenExpiry(expiresAt *time.Time) (*time.Time, error) {
	if expiresAt == nil {
		return nil, nil
	}
	if expiresAt.Before(t.svc.now()) {
		return nil, fmt.Errorf("%w: a token's expires_at must be a moment still to come", ErrInvalidTime)
	}
	at := expiresAt.UTC()
	return &at, nil
}

// validTokenName is a token's name as stored: trimmed, 1..100 characters,
// and not the form a revoked token's node takes.
func validTokenName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 100 {
		return "", fmt.Errorf("%w: token name must be 1..100 characters, got %q", ErrInvalidTokenName, name)
	}
	if revokedNameForm.MatchString(name) {
		return "", fmt.Errorf("%w: %q ends in %q and eight characters of an id, the form of a revoked token", ErrInvalidTokenName, name, store.RevokedMark)
	}
	return name, nil
}

// mintUnderName stores a minted token through mint — the installation's or an account's — under the rule of a
// name that is taken: the name's unique index refuses a name that is taken; when its holder is a token
// revoked before the revoke freed names — its node still has the plain name — the holder is renamed and the
// create is sent once more. A live holder keeps the name: ErrTokenNameTaken stands. A create refused twice
// is an error, never a loop.
func (t *tokens) mintUnderName(ctx context.Context, name string, mint func() (*store.Token, error)) (*store.Token, error) {
	tok, refused := mint()
	if !errors.Is(refused, store.ErrTokenNameTaken) {
		return tok, refused
	}
	holder, err := t.svc.repo.GetTokenByName(ctx, name)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, wrap("create token", err)
	}
	if holder != nil && holder.Active() {
		return nil, refused // a live token: the refusal stands
	}
	if holder != nil {
		freed, err := t.svc.repo.ReleaseTokenName(ctx, holder.ID)
		if err != nil {
			return nil, wrap("create token", err)
		}
		if !freed {
			return nil, refused
		}
	}
	tok, err = mint()
	if err != nil {
		return nil, fmt.Errorf("create token: refused again under a freed name: %w", err)
	}
	return tok, nil
}

// mintRefused words a mint that was refused. A name that a live token has is ErrExists — the conflict the
// admin API answers 409 — with the name in the reason; nothing is minted. Any other refusal passes as it
// was, under the operation: the validation before the write never comes here.
func mintRefused(name string, err error) error {
	if errors.Is(err, store.ErrTokenNameTaken) {
		return fmt.Errorf("%w: token name %q is taken by a live token: revoke it or choose another name", ErrExists, name)
	}
	return wrap("create token", err)
}

// tokenScopes is a token's scopes as stored: the read scope alone when none was asked for, sorted and
// without a repeat. A name that is no scope's is ErrInvalidScope — the removed one (`skills`) by name.
func tokenScopes(scopes []string) ([]string, error) {
	if len(scopes) == 0 {
		scopes = []string{store.ScopeRead}
	}
	slices.Sort(scopes)
	scopes = slices.Compact(scopes)
	for _, sc := range scopes {
		if sc == removedScopeSkills {
			return nil, fmt.Errorf("%w: %q (the skills scope was removed: Skills left capsa)", ErrInvalidScope, sc)
		}
		if !slices.Contains(allScopes, sc) {
			return nil, fmt.Errorf("%w: %q", ErrInvalidScope, sc)
		}
	}
	return scopes, nil
}

// tokenBundles is the ids of the bundles a token is restricted to, each
// looked up by its slug: an unknown one answers as any unknown bundle does.
func (t *tokens) tokenBundles(ctx context.Context, bundles []string) ([]string, error) {
	ids := make([]string, 0, len(bundles))
	for _, slug := range bundles {
		b, err := t.svc.bundle(ctx, slug)
		if err != nil {
			return nil, err
		}
		ids = append(ids, b.ID)
		if slices.Contains(ids[:len(ids)-1], b.ID) {
			ids = ids[:len(ids)-1] // a base named twice is named once
		}
	}
	return ids, nil
}

// mintPrefix is what every token minted begins with: a capsa token tells itself by its shape.
// A token minted before — the older `mem_` shape — authenticates as before: the lookup is by the
// hash of the whole value, and no door refuses a value by its prefix.
const mintPrefix = "sk-capsa-"

// mintPrefixLen is how much of the value a token row keeps: the prefix and seven characters of
// the random tail, so two tokens stay apart in a listing.
const mintPrefixLen = len(mintPrefix) + 7 // 16

// mintToken is a token's value: `sk-capsa-` and 24 bytes of the system's randomness, URL-safe —
// 41 characters, shown once, and stored as a hash.
func mintToken() (string, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("token randomness: %w", err)
	}
	return mintPrefix + base64.RawURLEncoding.EncodeToString(raw), nil
}

// normalizeToolGroups reads a token's tool groups as given: trimmed, the empty names dropped, sorted
// and deduplicated; an empty list is none (nil). A name that is no group's is ErrInvalidToolGroup.
func normalizeToolGroups(tools []string) ([]string, error) {
	out := toolGroupsOn(tools)
	slices.Sort(out)
	out = slices.Compact(out)
	names := plugin.GroupNames() // the registry's: a registered plugin's group is a token's too
	for _, name := range out {
		if !slices.Contains(names, name) {
			return nil, fmt.Errorf("%w: %q (%s)", ErrInvalidToolGroup, name, strings.Join(names, ", "))
		}
	}
	return out, nil
}

// Authenticate resolves a bearer token; an unknown token is store.ErrNotFound,
// a revoked one ErrForbidden and a token whose life has passed the same, on
// this process's clock. A token made for an account comes with it from the
// store's one statement and is never above it (cutToAccount): a disabled
// account's is refused as a revoked one is, and one whose cut leaves it no
// base is refused the same way — never a window into a base the account lost.
func (t *tokens) Authenticate(ctx context.Context, plaintext string) (*store.Token, error) {
	plaintext = strings.TrimSpace(plaintext)
	if plaintext == "" {
		return nil, store.ErrNotFound
	}
	tok, err := t.svc.repo.GetTokenByHash(ctx, hashToken(plaintext))
	if err != nil {
		return nil, wrap("authenticate", err)
	}
	if !tok.Active() {
		return nil, fmt.Errorf("%w: token %s is revoked", ErrForbidden, tok.DisplayName())
	}
	if tok.Expired(t.svc.now()) {
		return nil, fmt.Errorf("%w: token %s has run out", ErrForbidden, tok.DisplayName())
	}
	if tok.Account != nil {
		if tok.Account.Disabled {
			return nil, fmt.Errorf("%w: token %s belongs to a disabled account", ErrForbidden, tok.DisplayName())
		}
		if !cutToAccount(tok) {
			return nil, fmt.Errorf("%w: token %s: its account holds no base it reaches", ErrForbidden, tok.DisplayName())
		}
	}
	return tok, nil
}

// Authenticate is the tokens's method, reached through the service.
func (s *Service) Authenticate(ctx context.Context, plaintext string) (*store.Token, error) {
	return s.tokens.Authenticate(ctx, plaintext)
}

// ListTokens returns every token. A revoked one is under the name it was
// called: Token.DisplayName.
func (t *tokens) ListTokens(ctx context.Context) ([]store.Token, error) {
	tokens, err := t.svc.repo.ListTokens(ctx)
	return tokens, wrap("list tokens", err)
}

// ListTokens is the tokens's method, reached through the service.
func (s *Service) ListTokens(ctx context.Context) ([]store.Token, error) {
	return s.tokens.ListTokens(ctx)
}

// ListTokensAs is the listing as the session the request came with: an administrator's session — and no
// session at all, the command line's and a bearer's — sees every token; any other account its own alone. A
// token an owner made for a member is the member's: not the owner's to see, as it is not the owner's to
// revoke.
func (t *tokens) ListTokensAs(ctx context.Context, sess *store.Session) ([]store.Token, error) {
	tokens, err := t.ListTokens(ctx)
	if err != nil || sess == nil || sess.Role == store.RoleAdmin {
		return tokens, err
	}
	return slices.DeleteFunc(tokens, func(t store.Token) bool { return t.UserID != sess.UserID }), nil
}

// ListTokensAs is the tokens's method, reached through the service.
func (s *Service) ListTokensAs(ctx context.Context, sess *store.Session) ([]store.Token, error) {
	return s.tokens.ListTokensAs(ctx, sess)
}

// RevokeToken is a seam the tests read: RevokeTokenAs with no session, an administrator's.
func (t *tokens) RevokeToken(ctx context.Context, actor, id string) error {
	return t.RevokeTokenAs(ctx, nil, actor, id)
}

// RevokeToken is the tokens's method, reached through the service.
func (s *Service) RevokeToken(ctx context.Context, actor, id string) error {
	return s.tokens.RevokeToken(ctx, actor, id)
}

// RevokeTokenAs revokes a token as the session the request came with: an account revokes its own tokens, and
// nobody revokes another's but an administrator — minter nil is one. The installation's tokens are an
// administrator's alone to revoke. The audit row carries the account's id, never a value.
func (t *tokens) RevokeTokenAs(ctx context.Context, minter *store.Session, actor, id string) error {
	tok, err := t.svc.repo.GetToken(ctx, id)
	if err != nil {
		return wrap("revoke token", err)
	}
	if minter != nil && minter.Role != store.RoleAdmin && tok.UserID != minter.UserID {
		return fmt.Errorf("%w: the token is another account's, and an administrator's alone to revoke", ErrForbidden)
	}
	var extra map[string]any
	if tok.UserID != "" {
		extra = map[string]any{"user_id": tok.UserID}
	}
	return wrap("revoke token", t.svc.repo.RevokeToken(ctx, id, &store.AuditRow{Actor: actor, Action: store.ActionTokenRevoke, Extra: extra}))
}

// RevokeTokenAs is the tokens's method, reached through the service.
func (s *Service) RevokeTokenAs(ctx context.Context, minter *store.Session, actor, id string) error {
	return s.tokens.RevokeTokenAs(ctx, minter, actor, id)
}

// RevokeTokenByName revokes the live token with that name. A name a token was revoked under is a
// success that writes nothing, so a script that runs twice stays right; an unknown name is ErrNotFound.
func (t *tokens) RevokeTokenByName(ctx context.Context, actor, name string) error {
	tok, err := t.svc.repo.GetTokenByName(ctx, name)
	switch {
	case err == nil:
		if !tok.Active() {
			return nil // revoked before the revoke freed names: nothing to write
		}
		return t.RevokeTokenAs(ctx, nil, actor, tok.ID)
	case !errors.Is(err, store.ErrNotFound):
		return wrap("revoke token", err)
	}
	revoked, err := t.revokedUnderName(ctx, name)
	if err != nil {
		return wrap("revoke token", err)
	}
	if !revoked {
		return wrap("revoke token", store.ErrNotFound)
	}
	return nil
}

// RevokeTokenByName is the tokens's method, reached through the service.
func (s *Service) RevokeTokenByName(ctx context.Context, actor, name string) error {
	return s.tokens.RevokeTokenByName(ctx, actor, name)
}

// revokedUnderName says whether a token was revoked under that name: the
// revoke keeps it in `called`, which has no index — the listing is the read.
func (t *tokens) revokedUnderName(ctx context.Context, name string) (bool, error) {
	tokens, err := t.svc.repo.ListTokens(ctx)
	if err != nil {
		return false, wrap("list tokens", err)
	}
	return name != "" && slices.ContainsFunc(tokens, func(t store.Token) bool { return t.Called == name }), nil
}

func hashToken(plaintext string) string {
	h := sha256.Sum256([]byte(plaintext))
	return hex.EncodeToString(h[:])
}
