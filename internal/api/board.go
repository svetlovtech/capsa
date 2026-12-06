package api

import (
	"net/http"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
)

// taskBoard answers the board of a bundle's tasks in one read: every
// column, its count and its first cards (limit caps them: 0 is the default
// page, at most the largest), in the board's order. A move is not made here
// — it is the move route, one of the transitions.
func (h *Handler) taskBoard(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	out, err := h.svc.TaskBoard(r.Context(), adminToken(r), slug, httpx.QueryInt(r, "limit", 0))
	respond(w, out, err)
}

// moveTask is a drag on the board (journal 027, 4): the body names the task
// and the column it goes to, and the service runs the transition the arrow
// means — a claim by the session's token, complete, fail, release, reopen or
// cancel — under the same lease, version and audit row as an agent's. A
// drag is a wish until the answer comes: a move the service refuses answers
// the reason and the card as it is now, so a card moved while an agent held
// it comes back with who holds it and until when.
func (h *Handler) taskMove(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	var req service.MoveInput
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	if req.Path == "" {
		httpx.WriteError(w, http.StatusBadRequest, "the body needs the task's path")
		return
	}
	v, err := h.svc.MoveTask(service.WithCaller(r.Context(), entryCaller()), actorToken(r), slug, req)
	if err == nil {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"bundle": v.Bundle, "path": v.Path, "status": v.Status, "version": v.Version})
		return
	}
	// The card as it is now: read after the refusal, so a move that landed
	// in part (a reopen whose claim was refused) answers where the task is.
	// A card that cannot be read is null — never a guess.
	var card any
	if views, _, cerr := h.svc.ListTasks(r.Context(), adminToken(r), slug, service.TaskFilter{
		Status: "all", Prefix: req.Path, Limit: 1,
	}); cerr == nil && len(views) == 1 && views[0].Path == service.NormalizePath(req.Path) {
		card = views[0]
	}
	httpx.WriteJSON(w, errorStatus(err), map[string]any{"detail": err.Error(), "task": card})
}
