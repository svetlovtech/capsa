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
	"slices"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
)

var allScopes = []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}

// removedScopeSkills is the scope of the Skill feature, which left capsa
// (CHANGELOG, «Removed»): refused by name, as removed. A token of a past
// build that carries it keeps working — the gate never asks for it.
const removedScopeSkills = "skills"

// CreateToken issues a bearer token and returns its plaintext once: a token
// of the installation's tool groups. A name another token has is ErrExists,
// and nothing is minted.
func (s *Service) CreateToken(ctx context.Context, actor, name string, scopes, bundles []string) (string, *store.Token, error) {
	return s.CreateTokenWithGroups(ctx, actor, name, scopes, bundles, nil)
}

// TokenGroups is every name a token's own tool groups may hold: the groups
// of CAPSA_TOOLS — the four that are on by default and `literal`, which is
// not — and `core`, the tools every agent needs (docs/mcp.md §3). The MCP
// package cannot be imported here — it imports this one — so a test there
// holds the two lists equal.
var TokenGroups = []string{"memory", "consolidate", "tasks", "lint", "core", "literal"}

// ErrInvalidToolGroup is a token's tool group that is no group's name.
var ErrInvalidToolGroup = errors.New("invalid tool group")

// CreateTokenWithGroups is CreateToken with the token's own tool groups
// (Token.ToolGroups, `token create --tools`): the catalog the token is
// shown is the installation's groups met with these. nil or empty is the
// installation's. The names are trimmed, sorted, deduplicated and each must
// be one of TokenGroups.
func (s *Service) CreateTokenWithGroups(ctx context.Context, actor, name string, scopes, bundles, tools []string) (string, *store.Token, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 100 {
		return "", nil, fmt.Errorf("token name must be 1..100 characters, got %q", name)
	}
	scopes, err := tokenScopes(scopes)
	if err != nil {
		return "", nil, err
	}
	tools, err = normalizeToolGroups(tools)
	if err != nil {
		return "", nil, err
	}
	ids, err := s.tokenBundles(ctx, bundles)
	if err != nil {
		return "", nil, err
	}
	plaintext, err := mintToken()
	if err != nil {
		return "", nil, err
	}
	// The row is written in the token's transaction; the plaintext exists
	// once, so a token that could not be recorded is not minted at all.
	extra := map[string]any{"scopes": scopes, "bundles": ids}
	if len(tools) > 0 {
		extra["tools"] = tools // the audit detail carries identifiers, never a secret
	}
	tok, err := s.repo.CreateTokenWithGroups(ctx, name, hashToken(plaintext), plaintext[:12], scopes, ids, tools,
		&store.AuditRow{Actor: actor, Action: "token.create", Extra: extra})
	if err != nil {
		return "", nil, mintRefused(name, err)
	}
	return plaintext, tok, nil
}

// mintRefused words a mint that was refused. A name that is taken is
// ErrExists — the conflict the admin API answers 409 — with the name in the
// reason; nothing is minted and no plaintext exists to show. Any other
// refusal passes as it was, under the operation: the validation before the
// write never comes here.
func mintRefused(name string, err error) error {
	if errors.Is(err, store.ErrTokenNameTaken) {
		return fmt.Errorf("%w: the token name %q is taken", ErrExists, name)
	}
	return wrap("create token", err)
}

// tokenScopes is a token's scopes as stored: the read scope alone when none
// was asked for, sorted and without a repeat. A name that is no scope's is
// ErrInvalidScope — the removed one (`skills`) by name, saying so.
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
func (s *Service) tokenBundles(ctx context.Context, bundles []string) ([]string, error) {
	ids := make([]string, 0, len(bundles))
	for _, slug := range bundles {
		b, err := s.bundle(ctx, slug)
		if err != nil {
			return nil, err
		}
		ids = append(ids, b.ID)
	}
	return ids, nil
}

// mintToken is a token's plaintext: `mem_` and 24 bytes of the system's
// randomness, URL-safe — shown once, and stored as a hash.
func mintToken() (string, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("token randomness: %w", err)
	}
	return "mem_" + base64.RawURLEncoding.EncodeToString(raw), nil
}

// normalizeToolGroups reads a token's tool groups as given: trimmed, the
// empty names dropped, sorted and deduplicated; an empty list is none (nil).
// A name that is no group's is ErrInvalidToolGroup.
func normalizeToolGroups(tools []string) ([]string, error) {
	var out []string
	for _, name := range tools {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		out = append(out, name)
	}
	slices.Sort(out)
	out = slices.Compact(out)
	for _, name := range out {
		if !slices.Contains(TokenGroups, name) {
			return nil, fmt.Errorf("%w: %q (%s)", ErrInvalidToolGroup, name, strings.Join(TokenGroups, ", "))
		}
	}
	return out, nil
}

// Authenticate resolves a bearer token; an unknown token is store.ErrNotFound
// and a revoked one ErrForbidden.
func (s *Service) Authenticate(ctx context.Context, plaintext string) (*store.Token, error) {
	plaintext = strings.TrimSpace(plaintext)
	if plaintext == "" {
		return nil, store.ErrNotFound
	}
	tok, err := s.repo.GetTokenByHash(ctx, hashToken(plaintext))
	if err != nil {
		return nil, wrap("authenticate", err)
	}
	if !tok.Active() {
		return nil, fmt.Errorf("%w: token %s is revoked", ErrForbidden, tok.Name)
	}
	return tok, nil
}

// ListTokens returns every token.
func (s *Service) ListTokens(ctx context.Context) ([]store.Token, error) {
	tokens, err := s.repo.ListTokens(ctx)
	return tokens, wrap("list tokens", err)
}

// RevokeToken revokes a token.
func (s *Service) RevokeToken(ctx context.Context, actor, id string) error {
	return wrap("revoke token", s.repo.RevokeToken(ctx, id, &store.AuditRow{Actor: actor, Action: "token.revoke"}))
}

// RevokeTokenByName revokes the token with that name.
func (s *Service) RevokeTokenByName(ctx context.Context, actor, name string) error {
	tok, err := s.repo.GetTokenByName(ctx, name)
	if err != nil {
		return wrap("revoke token", err)
	}
	return s.RevokeToken(ctx, actor, tok.ID)
}

func hashToken(plaintext string) string {
	h := sha256.Sum256([]byte(plaintext))
	return hex.EncodeToString(h[:])
}
