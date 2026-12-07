package api

import (
	"net/http"

	"github.com/svetlovtech/capsa/internal/httpx"
)

// The token routes of the admin API: whole-installation data, refused to
// a bundle-restricted token.

func (h *Handler) listTokens(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	out, err := h.svc.ListTokens(r.Context())
	respond(w, map[string]any{"tokens": out}, err)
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
