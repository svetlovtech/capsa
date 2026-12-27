package api

import (
	"net/http"

	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
)

// The bundle routes of the admin API: the listing answers a restricted token
// its bundles alone, and making one is whole-installation data.

// bundleRow is a base as the listing answers it to a session's cookie: the base, the caller's level on it —
// the level of their grant, absent under an admin's session, who holds every base — and the groups their grant
// names, absent where it names none, which is every group. A bearer never sees either: a token holds neither a
// level nor a grant, and its answer is the base alone.
type bundleRow struct {
	service.BundleInfo
	Level  string   `json:"level,omitempty"`
	Groups []string `json:"groups,omitempty"`
}

// listBundles answers the bases: a restricted token's own alone — the service leaves the others out — each
// with the caller's level and tool groups under a session's cookie, and the base alone under a bearer: a
// token holds neither a level nor a grant.
func (h *Handler) listBundles(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.ListBundlesFor(r.Context(), adminToken(r))
	if err != nil {
		respond(w, nil, err)
		return
	}
	if sess := bearer.SessionOf(r.Context()); sess != nil {
		rows := make([]bundleRow, 0, len(out))
		for i := range out {
			var row bundleRow
			for _, g := range sess.Grants {
				if g.ID == out[i].ID {
					row.Level, row.Groups = g.Level, g.Groups
					break
				}
			}
			row.BundleInfo = out[i]
			rows = append(rows, row)
		}
		respond(w, rows, nil)
		return
	}
	respond(w, out, nil)
}

// bundleCreateBody is the body that makes a base: its slug, its title and its description.
type bundleCreateBody struct {
	Slug        string `json:"slug"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

// bundleCreatedView is the answer of a base made: its id, its slug, its title and its description.
type bundleCreatedView struct {
	ID          string `json:"id"`
	Slug        string `json:"slug"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

func (h *Handler) createBundle(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	var req bundleCreateBody
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	out, err := h.svc.CreateBundle(r.Context(), adminActor(r), req.Slug, req.Title, req.Description)
	if err != nil {
		respond(w, nil, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, bundleCreatedView{ID: out.ID, Slug: out.Slug, Title: out.Title, Description: out.Description})
}

// deleteBundle deletes a base with everything in it. An owner's hand deletes under confirm, the base's slug
// typed again (service.ErrConfirmSlug answers 400, naming what the route wants); an administrator deletes as
// before, confirm or not. Who the caller is on the base, and that the base stands, the door owning has asked.
func (h *Handler) deleteBundle(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	confirm := r.URL.Query().Get("confirm")
	respond(w, map[string]string{"deleted": slug}, h.svc.DeleteBundleAs(r.Context(), adminActor(r), slug, confirm, standingOf(r)))
}
