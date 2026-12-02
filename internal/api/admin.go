// Package api holds the admin HTTP handlers under /api/admin: the bundles,
// concepts, tokens, statistics, the query log and the audit log. Every route
// needs a bearer token with the admin scope. A token restricted to some
// bundles sees only those bundles, their concepts and episodes; the routes
// that show the whole installation (statistics, queries, audit, tokens,
// creating bundles) need an unrestricted admin token.
package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// Prefix is where the admin API is mounted.
const Prefix = "/api/admin"

// Handler holds the admin handlers.
type Handler struct {
	svc *service.Service
}

// NewHandler creates the handler.
func NewHandler(svc *service.Service) *Handler { return &Handler{svc: svc} }

// Register mounts the admin routes on the mux, each behind the admin scope.
func (h *Handler) Register(mux *http.ServeMux) {
	route := func(method, pattern string, next http.HandlerFunc) {
		mux.Handle(method+" "+Prefix+pattern, bearer.Wrap(h.svc, store.ScopeAdmin, next))
	}
	route("GET", "/bundles", h.listBundles)
	route("POST", "/bundles", h.createBundle)
	route("DELETE", "/bundles/{slug}", h.deleteBundle)
	route("GET", "/bundles/{slug}/concepts", h.listConcepts)
	route("GET", "/bundles/{slug}/concepts/{path...}", h.getConcept)
	route("GET", "/bundles/{slug}/episodes", h.listEpisodes)
	route("GET", "/tokens", h.listTokens)
	route("POST", "/tokens", h.createToken)
	route("DELETE", "/tokens/{id}", h.revokeToken)
	route("GET", "/stats", h.stats)
	route("GET", "/queries", h.queries)
	route("GET", "/audit", h.audit)
}

func (h *Handler) listBundles(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.ListBundles(r.Context())
	if err != nil {
		respond(w, nil, err)
		return
	}
	if tok := adminToken(r); tok != nil && len(tok.BundleIDs) > 0 {
		visible := out[:0]
		for _, b := range out {
			if tok.AllowsBundle(b.ID) {
				visible = append(visible, b)
			}
		}
		out = visible
	}
	respond(w, out, nil)
}

func (h *Handler) createBundle(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	var req struct {
		Slug        string `json:"slug"`
		Title       string `json:"title"`
		Description string `json:"description"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	out, err := h.svc.CreateBundle(r.Context(), adminActor(r), req.Slug, req.Title, req.Description)
	if err != nil {
		respond(w, nil, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"id": out.ID, "slug": out.Slug, "title": out.Title, "description": out.Description})
}

func (h *Handler) deleteBundle(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.allowed(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	respond(w, map[string]string{"deleted": slug}, h.svc.DeleteBundle(r.Context(), adminActor(r), slug))
}

func (h *Handler) listConcepts(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.ListConcepts(r.Context(), adminToken(r), r.PathValue("slug"), r.URL.Query().Get("prefix"),
		r.URL.Query().Get("include_deprecated") == "true")
	respond(w, map[string]any{"concepts": out}, err)
}

func (h *Handler) getConcept(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.GetConcept(r.Context(), adminToken(r), r.PathValue("slug"), r.PathValue("path"))
	respond(w, out, err)
}

func (h *Handler) listEpisodes(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.ListEpisodes(r.Context(), adminToken(r), r.PathValue("slug"), httpx.QueryInt(r, "limit", 50))
	respond(w, map[string]any{"episodes": out}, err)
}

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
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	plaintext, tok, err := h.svc.CreateToken(r.Context(), adminActor(r), req.Name, req.Scopes, req.Bundles)
	if err != nil {
		respond(w, nil, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{
		"token": plaintext, "note": "shown once; store it now",
		"name": tok.Name, "scopes": tok.Scopes, "bundles": tok.BundleIDs, "id": tok.ID,
	})
}

func (h *Handler) revokeToken(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	respond(w, map[string]string{"revoked": r.PathValue("id")}, h.svc.RevokeToken(r.Context(), adminActor(r), r.PathValue("id")))
}

func (h *Handler) stats(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	out, err := h.svc.Stats(r.Context())
	respond(w, out, err)
}

func (h *Handler) queries(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	out, err := h.svc.RecentQueries(r.Context(), httpx.QueryInt(r, "limit", 100))
	respond(w, map[string]any{"queries": out}, err)
}

func (h *Handler) audit(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	out, err := h.svc.RecentAudit(r.Context(), httpx.QueryInt(r, "limit", 100))
	respond(w, map[string]any{"audit": out}, err)
}

// wholeInstallation writes the refusal for the routes that show every
// bundle's data when the admin token is restricted to some bundles.
func wholeInstallation(w http.ResponseWriter, r *http.Request) bool {
	if tok := adminToken(r); tok != nil && len(tok.BundleIDs) > 0 {
		httpx.WriteError(w, http.StatusForbidden, "this admin token is restricted to specific bundles; statistics, logs, tokens and bundle creation need an unrestricted admin token")
		return false
	}
	return true
}

// allowed checks the token's bundle restriction against a bundle named by
// its slug (ErrNoBundle when there is no such bundle).
func (h *Handler) allowed(r *http.Request, slug string) error {
	tok := adminToken(r)
	if tok == nil || len(tok.BundleIDs) == 0 {
		return nil
	}
	bundles, err := h.svc.ListBundles(r.Context())
	if err != nil {
		return fmt.Errorf("check the bundle restriction: %w", err)
	}
	for _, b := range bundles {
		if b.Slug == slug {
			if tok.AllowsBundle(b.ID) {
				return nil
			}
			return fmt.Errorf("%w: %s", service.ErrForbidden, slug)
		}
	}
	return fmt.Errorf("%w: %s", service.ErrNoBundle, slug)
}

// adminToken is the token the request was authenticated with: it carries the
// admin scope, and its bundle restriction, when it has one, still applies.
func adminToken(r *http.Request) *store.Token {
	return bearer.From(r.Context())
}

// adminActor names the token in the audit log.
func adminActor(r *http.Request) string {
	if tok := bearer.From(r.Context()); tok != nil {
		return "admin:" + tok.Name
	}
	return "admin"
}

// respond writes the value or the error in its HTTP shape.
func respond(w http.ResponseWriter, v any, err error) {
	if err == nil {
		httpx.WriteJSON(w, http.StatusOK, v)
		return
	}
	status := http.StatusInternalServerError
	if code, ok := httpx.StatusCodeOf(err); ok {
		status = code // 413 for an oversized body, 422 for a malformed one
	}
	switch {
	case errors.Is(err, service.ErrNoBundle), errors.Is(err, store.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, service.ErrForbidden):
		status = http.StatusForbidden
	case errors.Is(err, service.ErrInvalidConcept), errors.Is(err, service.ErrInvalidPath),
		errors.Is(err, service.ErrInvalidScope), errors.Is(err, service.ErrInvalidQuery):
		status = http.StatusBadRequest
	case errors.Is(err, service.ErrExists):
		status = http.StatusConflict
	}
	if status == http.StatusInternalServerError && strings.Contains(err.Error(), "unique constraint") {
		status = http.StatusConflict
	}
	httpx.WriteError(w, status, err.Error())
}
