package api

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// tokenView is a token as the listing answers it: the same keys as a stored
// token, with the name to show under `name` — a revoked token is listed
// under the name it was called, as it was before its name was freed.
type tokenView struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Called     string     `json:"called,omitempty"`
	Prefix     string     `json:"prefix"`
	Scopes     []string   `json:"scopes"`
	BundleIDs  []string   `json:"bundle_ids,omitempty"`
	AllBundles bool       `json:"all_bundles"`
	ToolGroups []string   `json:"tool_groups,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
	// ExpiresAt is when the token's life ends: absent when it has none.
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	// UserID and UserLogin name the account a token is made for, as the row stands: absent on the installation's
	// token. The rights above are the token's own as it was made; what its account leaves them is read at each
	// request and answered by memory_whoami.
	UserID    string `json:"user_id,omitempty"`
	UserLogin string `json:"user_login,omitempty"`
}

func tokenViews(tokens []store.Token) []tokenView {
	out := make([]tokenView, len(tokens))
	for i := range tokens {
		t := &tokens[i]
		out[i] = tokenView{
			ID: t.ID, Name: t.DisplayName(), Called: t.Called, Prefix: t.Prefix, Scopes: t.Scopes,
			BundleIDs: t.BundleIDs, AllBundles: t.AllBundles, ToolGroups: t.ToolGroups,
			CreatedAt: t.CreatedAt, LastUsedAt: t.LastUsedAt, RevokedAt: t.RevokedAt, ExpiresAt: t.ExpiresAt,
			UserID: t.UserID, UserLogin: t.UserLogin,
		}
	}
	return out
}

// The token routes of the admin API: whole-installation data, refused to
// a bundle-restricted token.

func (h *Handler) listTokens(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	tokens, err := h.svc.ListTokens(r.Context())
	respond(w, map[string]any{"tokens": tokenViews(tokens)}, err)
}

func (h *Handler) createToken(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	var req struct {
		Name    string   `json:"name"`
		Scopes  []string `json:"scopes"`
		Bundles []string `json:"bundles"`
		Tools   []string `json:"tools"` // the token's own tool groups; absent is the installation's
		// ExpiresAt is when the token runs out, RFC 3339; absent is no expiry. It is never edited: revoke and mint again.
		ExpiresAt string `json:"expires_at"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	expiresAt, err := parseExpiry(req.ExpiresAt)
	if err != nil {
		respond(w, nil, err)
		return
	}
	plaintext, tok, err := h.svc.CreateTokenWithExpiry(r.Context(), adminActor(r), req.Name, req.Scopes, req.Bundles, req.Tools, expiresAt)
	if err != nil {
		respond(w, nil, err)
		return
	}
	out := map[string]any{
		"token": plaintext, "note": "shown once; store it now",
		keyName: tok.Name, "scopes": tok.Scopes, "bundles": tok.BundleIDs, "id": tok.ID,
	}
	if tok.ToolGroups != nil {
		out["tools"] = tok.ToolGroups // absent: the token has the installation's groups
	}
	if tok.ExpiresAt != nil {
		out["expires_at"] = tok.ExpiresAt // absent: the token lives until it is revoked
	}
	httpx.WriteJSON(w, http.StatusCreated, out)
}

func (h *Handler) revokeToken(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	respond(w, map[string]string{"revoked": r.PathValue("id")}, h.svc.RevokeToken(r.Context(), adminActor(r), r.PathValue("id")))
}

// parseExpiry reads a token's expires_at: absent or blank is no expiry, and any other form than RFC 3339 is
// ErrInvalidTime. What was sent is not repeated in the error.
func parseExpiry(raw string) (*time.Time, error) {
	if raw = strings.TrimSpace(raw); raw == "" {
		return nil, nil
	}
	at, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil, fmt.Errorf("%w: a token's expires_at is RFC 3339, as 2030-01-01T00:00:00Z", service.ErrInvalidTime)
	}
	return &at, nil
}
