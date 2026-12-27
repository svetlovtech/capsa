package api

import (
	"net/http"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
)

// TaskBoard answers the board of a bundle's tasks in one read: every
// column, its count and its first cards (limit caps them: 0 is the default
// page, at most the largest), in the board's order. A move is not made here
// — it is the move route, one of the transitions.
func (h *Handler) TaskBoard(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	out, err := h.svc.TaskBoard(r.Context(), adminToken(r), slug, httpx.QueryInt(r, "limit", 0))
	respond(w, out, err)
}

// TaskForm is the card's editor as it opens: the task's fields and the
// version they were read at. The body is content, and the route is the admin
// API's.
func (h *Handler) TaskForm(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if path == "" {
		httpx.WriteError(w, http.StatusBadRequest, "the query needs the task's path")
		return
	}
	out, err := h.svc.TaskForm(r.Context(), adminToken(r), r.PathValue("slug"), path)
	respond(w, out, err)
}

// TaskEdit saves the card's editor: the body names the task
// and the fields that change — a field absent stays as it is. The write is
// the one every concept takes, under the lease rule: a card another
// token holds is refused with who holds it, and a version that moved is a
// conflict, never an overwrite.
// TaskEditView is the editor's answer: the task as it stands after the write, and whether the write changed it.
type TaskEditView struct {
	Bundle  string `json:"bundle"`
	Path    string `json:"path"`
	Title   string `json:"title"`
	Status  string `json:"status"`
	Version int    `json:"version"`
	Changed bool   `json:"changed"`
}

func (h *Handler) TaskEdit(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	var req service.TaskEdit
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	if req.Path == "" {
		httpx.WriteError(w, http.StatusBadRequest, "the body needs the task's path")
		return
	}
	if req.Title == nil && req.Description == nil && req.DependsOn == nil && req.Body == nil {
		httpx.WriteError(w, http.StatusBadRequest, "the body names no field: title, description, depends_on or body")
		return
	}
	v, err := h.svc.EditTask(service.WithCaller(r.Context(), entryCaller()), actorToken(r), slug, req)
	if err != nil {
		respond(w, nil, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, TaskEditView{
		Bundle: v.Bundle, Path: v.Path, Title: v.Title, Status: v.Status, Version: v.Version, Changed: v.Changed,
	})
}

// TaskMove is a drag on the board: the body names the task
// and the column it goes to, and the service runs the transition the arrow
// means — a claim by the session's token, complete, fail, release, reopen or
// cancel — under the same lease, version and audit row as an agent's. A
// drag is a wish until the answer comes: a move the service refuses answers
// the reason and the card as it is now, so a card moved while an agent held
// it comes back with who holds it and until when.
// TaskMoveView is a drag's answer: the task as it stands after the transition.
type TaskMoveView struct {
	Bundle  string `json:"bundle"`
	Path    string `json:"path"`
	Status  string `json:"status"`
	Version int    `json:"version"`
}

func (h *Handler) TaskMove(w http.ResponseWriter, r *http.Request) {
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
		httpx.WriteJSON(w, http.StatusOK, TaskMoveView{Bundle: v.Bundle, Path: v.Path, Status: v.Status, Version: v.Version})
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
