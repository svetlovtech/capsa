package api

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/bearer"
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
	// Webhook is the token's webhook as every answer shows it — the host of its address alone, whether a secret
	// stands and the delivery's state; absent on a token that names none. The secret is never here: the mint's
	// answer and a change's carry it the once (createToken, setTokenWebhook).
	Webhook *store.TokenWebhook `json:"webhook,omitempty"`
}

func tokenViews(tokens []store.Token) []tokenView {
	out := make([]tokenView, len(tokens))
	for i := range tokens {
		t := &tokens[i]
		out[i] = tokenView{
			ID: t.ID, Name: t.DisplayName(), Called: t.Called, Prefix: t.Prefix, Scopes: t.Scopes,
			BundleIDs: t.BundleIDs, AllBundles: t.AllBundles, ToolGroups: t.ToolGroups,
			CreatedAt: t.CreatedAt, LastUsedAt: t.LastUsedAt, RevokedAt: t.RevokedAt, ExpiresAt: t.ExpiresAt,
			UserID: t.UserID, UserLogin: t.UserLogin, Webhook: t.Webhook,
		}
	}
	return out
}

// The token routes of the admin API: a session of every account reaches them, and the service rules who
// makes, sees and revokes what — a token made for an account is never above it (service.MintToken). A
// bearer needs the admin scope and the whole installation: the installation's tokens are an administrator's
// alone.

// sessionOrInstallation lets a token route through: a session's cookie is admitted whatever bases it was
// given, and the handler asks the service; a bearer needs the whole installation, as before.
func sessionOrInstallation(w http.ResponseWriter, r *http.Request) bool {
	if bearer.SessionOf(r.Context()) != nil {
		return true
	}
	return wholeInstallation(w, r)
}

// tokensView is the listing's answer: the tokens the caller may see.
type tokensView struct {
	Tokens []tokenView `json:"tokens"`
}

func (h *Handler) listTokens(w http.ResponseWriter, r *http.Request) {
	if !sessionOrInstallation(w, r) {
		return
	}
	tokens, err := h.svc.Tokens().ListTokensAs(r.Context(), bearer.SessionOf(r.Context()))
	respond(w, tokensView{Tokens: tokenViews(tokens)}, err)
}

// tokenCreateBody is the body that mints a token.
type tokenCreateBody struct {
	Name    string   `json:"name"`
	Scopes  []string `json:"scopes"`
	Bundles []string `json:"bundles"`
	Tools   []string `json:"tools"` // the token's own tool groups; absent is the installation's
	// ExpiresAt is when the token runs out, RFC 3339; absent is no expiry. It is never edited: revoke and mint again.
	ExpiresAt string `json:"expires_at"`
	// For is the login of the account the token is made for. Absent: the session's own account, and the
	// installation's for an administrator's session.
	For string `json:"for"`
	// Webhook is the address a change the token may read is posted to — https, a public host, 443 or no
	// port. Absent: none. Its secret is answered once, beside the value.
	Webhook string `json:"webhook"`
}

// tokenCreatedView is the mint's answer: the value shown the once, and the token as it was made. A field
// the mint answers only where the token has it is a pointer, nil where it has none — written as the map
// it names wrote: an empty tools list stands, and never stands for the installation's groups.
type tokenCreatedView struct {
	Token   string   `json:"token"`
	Note    string   `json:"note"`
	Name    string   `json:"name"`
	Scopes  []string `json:"scopes"`
	Bundles []string `json:"bundles"`
	ID      string   `json:"id"`
	UserID  string   `json:"user_id,omitempty"`
	// UserLogin is written beside UserID, as the two stand together.
	UserLogin     *string             `json:"user_login,omitempty"`
	Tools         *[]string           `json:"tools,omitempty"`
	ExpiresAt     *time.Time          `json:"expires_at,omitempty"`
	Webhook       *store.TokenWebhook `json:"webhook,omitempty"`
	WebhookSecret string              `json:"webhook_secret,omitempty"`
}

func (h *Handler) createToken(w http.ResponseWriter, r *http.Request) {
	if !sessionOrInstallation(w, r) {
		return
	}
	var req tokenCreateBody
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	expiresAt, err := parseExpiry(req.ExpiresAt)
	if err != nil {
		respond(w, nil, err)
		return
	}
	plaintext, tok, err := h.svc.Tokens().MintToken(r.Context(), bearer.SessionOf(r.Context()), adminActor(r), &service.MintRequest{
		For: req.For, Name: req.Name, Scopes: req.Scopes, Bundles: req.Bundles, Tools: req.Tools, ExpiresAt: expiresAt,
		Webhook: req.Webhook,
	})
	if err != nil {
		respond(w, nil, err)
		return
	}
	out := tokenCreatedView{
		Token: plaintext, Note: "shown once; store it now",
		Name: tok.Name, Scopes: tok.Scopes, Bundles: tok.BundleIDs, ID: tok.ID,
	}
	if tok.UserID != "" {
		out.UserID, out.UserLogin = tok.UserID, &tok.UserLogin // absent: the installation's token
	}
	if tok.ToolGroups != nil {
		out.Tools = &tok.ToolGroups // absent: the token has the installation's groups
	}
	if tok.ExpiresAt != nil {
		out.ExpiresAt = tok.ExpiresAt // absent: the token lives until it is revoked
	}
	if tok.WebhookSecret != "" {
		out.Webhook, out.WebhookSecret = tok.Webhook, tok.WebhookSecret // the secret beside the value, the once
	}
	httpx.WriteJSON(w, http.StatusCreated, out)
}

// tokenWebhookAnswer is PUT /tokens/{id}/webhook's answer: the token as the listing shows it, and the new
// secret the once.
type tokenWebhookAnswer struct {
	tokenView
	WebhookSecret string `json:"webhook_secret"`
	Note          string `json:"note"`
}

// tokenWebhookBody is the body that sets or changes a token's webhook: the address — absent or empty clears it.
type tokenWebhookBody struct {
	URL string `json:"url"`
}

// tokenWebhookClearedView is the answer of a webhook cleared.
type tokenWebhookClearedView struct {
	Cleared bool `json:"cleared"`
}

// setTokenWebhook sets or changes a token's webhook — an administrator's alone. The token named is any
// token's, so the route is the whole installation's: a bearer restricted to some bases is refused at the
// door, before the body is read, and the service then rules the session's role. The body is {"url": …}; an
// absent or empty url clears the webhook. The secret is answered here the once.
func (h *Handler) setTokenWebhook(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	var req tokenWebhookBody
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	id := r.PathValue("id")
	if strings.TrimSpace(req.URL) == "" {
		respond(w, tokenWebhookClearedView{Cleared: true},
			h.svc.Tokens().ClearTokenWebhookAs(r.Context(), bearer.SessionOf(r.Context()), adminActor(r), id))
		return
	}
	tok, err := h.svc.Tokens().SetTokenWebhookAs(r.Context(), bearer.SessionOf(r.Context()), adminActor(r), id, req.URL)
	if err != nil {
		respond(w, nil, err)
		return
	}
	view := tokenViews([]store.Token{*tok})[0]
	httpx.WriteJSON(w, http.StatusOK, tokenWebhookAnswer{tokenView: view, WebhookSecret: tok.WebhookSecret, Note: "shown once; store it now"})
}

// tokenRevokedView is the revoke's answer: the id of the token revoked.
type tokenRevokedView struct {
	Revoked string `json:"revoked"`
}

func (h *Handler) revokeToken(w http.ResponseWriter, r *http.Request) {
	if !sessionOrInstallation(w, r) {
		return
	}
	respond(w, tokenRevokedView{Revoked: r.PathValue("id")},
		h.svc.Tokens().RevokeTokenAs(r.Context(), bearer.SessionOf(r.Context()), adminActor(r), r.PathValue("id")))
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
