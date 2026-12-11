package api

import (
	"net/http"
	"time"

	"github.com/svetlovtech/capsa/internal/httpx"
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
}

func tokenViews(tokens []store.Token) []tokenView {
	out := make([]tokenView, len(tokens))
	for i := range tokens {
		t := &tokens[i]
		out[i] = tokenView{
			ID: t.ID, Name: t.DisplayName(), Called: t.Called, Prefix: t.Prefix, Scopes: t.Scopes,
			BundleIDs: t.BundleIDs, AllBundles: t.AllBundles, ToolGroups: t.ToolGroups,
			CreatedAt: t.CreatedAt, LastUsedAt: t.LastUsedAt, RevokedAt: t.RevokedAt,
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
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	plaintext, tok, err := h.svc.CreateTokenWithGroups(r.Context(), adminActor(r), req.Name, req.Scopes, req.Bundles, req.Tools)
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
	httpx.WriteJSON(w, http.StatusCreated, out)
}

func (h *Handler) revokeToken(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	respond(w, map[string]string{"revoked": r.PathValue("id")}, h.svc.RevokeToken(r.Context(), adminActor(r), r.PathValue("id")))
}
