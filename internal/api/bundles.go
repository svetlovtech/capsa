package api

import (
	"net/http"

	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
)

// The bundle routes of the admin API: the listing answers a restricted token
// its bundles alone, and making one is whole-installation data.

// bundleRow is a base as the listing answers it to a session's cookie: the base, and the caller's level on it
// — the level of their grant, and absent under an admin's session, who holds every base. A bearer never sees
// the field: a token holds no level, and its answer is the base alone.
type bundleRow struct {
	service.BundleInfo
	Level string `json:"level,omitempty"`
}

func (h *Handler) listBundles(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.ListBundles(r.Context())
	if err != nil {
		respond(w, nil, err)
		return
	}
	if tok := adminToken(r); tok != nil && len(tok.BundleIDs) > 0 {
		visible := out[:0]
		for i := range out {
			if tok.AllowsBundle(out[i].ID) {
				visible = append(visible, out[i])
			}
		}
		out = visible
	}
	if sess := bearer.SessionOf(r.Context()); sess != nil {
		rows := make([]bundleRow, 0, len(out))
		for i := range out {
			level := ""
			for _, g := range sess.Grants {
				if g.ID == out[i].ID {
					level = g.Level
					break
				}
			}
			rows = append(rows, bundleRow{BundleInfo: out[i], Level: level})
		}
		respond(w, rows, nil)
		return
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
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"id": out.ID, "slug": out.Slug, keyTitle: out.Title, keyDescription: out.Description})
}

func (h *Handler) deleteBundle(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.allowed(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	respond(w, map[string]string{"deleted": slug}, h.svc.DeleteBundle(r.Context(), adminActor(r), slug))
}
