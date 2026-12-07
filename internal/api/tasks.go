package api

import (
	"context"
	"net/http"
	"strconv"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The task routes of the admin API and of /api/v1: the same transitions
// the task tools call, over the same service — the rules the lint routes
// name hold here too.

// taskRef is the body of a transition: the task, and what the transition
// takes with it — the holder of a claim, the reason of a failure.
type taskRef struct {
	Path   string `json:"path"`
	Holder string `json:"holder"`
	Reason string `json:"reason"`
	// Text is the note the journal's route appends: where a worker stopped.
	Text string `json:"text"`
}

func (h *Handler) listTasks(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	q := r.URL.Query()
	out, next, err := h.svc.ListTasks(r.Context(), adminToken(r), slug, service.TaskFilter{
		Status: q.Get("status"), Prefix: q.Get("prefix"), Limit: httpx.QueryInt(r, "limit", 0), Cursor: q.Get("cursor"),
	})
	respond(w, taskListView{Tasks: out, NextCursor: next}, err)
}

func (h *Handler) createTask(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	// The service's TaskInput has no JSON names of its own; the body is the
	// task_create tool's arguments.
	var req taskCreateBody
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	req.TaskInput.DependsOn = req.DependsOn
	v, err := h.svc.TaskCreate(r.Context(), actorToken(r), slug, req.TaskInput)
	if err != nil {
		respond(w, nil, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, taskCreatedView{
		Bundle: v.Bundle, Path: v.Path, Title: v.Title, Status: v.Status, Version: v.Version,
	})
}

// claimNextTask takes the next ready task of the bundle for the admin token;
// task is null when nothing is ready, as the tool answers.
func (h *Handler) claimNextTask(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	var req claimNextBody
	if r.ContentLength != 0 {
		if err := httpx.ReadJSON(r, &req); err != nil {
			respond(w, nil, err)
			return
		}
	}
	task, err := h.svc.ClaimNextTask(service.WithCaller(r.Context(), callerOf(r)), actorToken(r), slug, req.Prefix, req.Holder)
	respond(w, claimedNext(r, task), err)
}

// claimed is a claim's answer as the door shapes it: the admin API answers
// a claim and a renewal bare; /api/v1 answers under "task", as it answers
// a claim-next — null when nothing is claimed.
func claimed(r *http.Request, task *service.ClaimedTask) any {
	if viaV1(r) {
		return claimView{Task: task}
	}
	return task
}

// claimedNext is a claim-next's answer: under "task" on both doors.
func claimedNext(r *http.Request, task *service.ClaimedTask) any {
	if viaV1(r) {
		return claimView{Task: task}
	}
	return map[string]any{"task": task}
}

// taskOf reads the body of a transition; the task's path is required.
func taskOf(w http.ResponseWriter, r *http.Request) (taskRef, bool) {
	var req taskRef
	if r.ContentLength != 0 {
		if err := httpx.ReadJSON(r, &req); err != nil {
			respond(w, nil, err)
			return req, false
		}
	}
	if req.Path == "" {
		httpx.WriteError(w, http.StatusBadRequest, "the body needs the task's path")
		return req, false
	}
	return req, true
}

func (h *Handler) claimTask(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	req, ok := taskOf(w, r)
	if !ok {
		return
	}
	task, err := h.svc.ClaimTask(service.WithCaller(r.Context(), callerOf(r)), actorToken(r), slug, req.Path, req.Holder)
	respond(w, claimed(r, task), err)
}

// listTaskNotes reads a page of a task's journal, newest first: where the
// workers before stopped. A note is a node behind the task — the owner's
// choice was open, and that is the default taken (the store's,
// task_notes.go). The page is limit rows (store.TaskNotePage) after the
// note before (0: the head); next_before is the id of the page's last note
// when more follow, absent on the last page.
func (h *Handler) listTaskNotes(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	path := q.Get("path")
	if path == "" {
		httpx.WriteError(w, http.StatusBadRequest, "the query needs the task's path")
		return
	}
	var before int64
	if v := q.Get("before"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			httpx.WriteError(w, http.StatusBadRequest, "before is the id of a note: a whole number")
			return
		}
		before = n
	}
	notes, next, err := h.svc.TaskNotesPage(r.Context(), adminToken(r), r.PathValue("slug"), path,
		service.TaskNotesInput{Before: before, Limit: httpx.QueryInt(r, "limit", 0)})
	if err != nil {
		respond(w, nil, err)
		return
	}
	if notes == nil {
		notes = []store.TaskNote{} // an empty journal is a list, not null
	}
	if next > 0 {
		respond(w, taskNotesView{Notes: notes, NextBefore: next}, nil)
		return
	}
	respond(w, taskNotesView{Notes: notes}, nil)
}

// addTaskNote appends a note to a task's journal under the admin actor: 201
// with the note's id and the time the server wrote it. The lease rule holds
// as on every write of a task (journal 021): the admin token holds no lease
// here unless it claimed the task itself, so a live lease of another token
// refuses the note (409) naming the holder and the end.
func (h *Handler) addTaskNote(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	req, ok := taskOf(w, r)
	if !ok {
		return
	}
	note, err := h.svc.NoteTask(r.Context(), actorToken(r), slug, req.Path, req.Text)
	if err != nil {
		respond(w, nil, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, taskNoteView{Bundle: slug, Path: req.Path, Note: note})
}

func (h *Handler) renewTask(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	req, ok := taskOf(w, r)
	if !ok {
		return
	}
	task, err := h.svc.RenewTask(service.WithCaller(r.Context(), callerOf(r)), actorToken(r), slug, req.Path, req.Holder)
	respond(w, claimed(r, task), err)
}

// transition runs one of the three closers: complete, fail (with its
// reason) and release. It answers what changed: the status and the version.
func (h *Handler) transition(w http.ResponseWriter, r *http.Request, run func(context.Context, *store.Token, string, string) (*service.ConceptView, error)) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	req, ok := taskOf(w, r)
	if !ok {
		return
	}
	v, err := run(r.Context(), actorToken(r), slug, req.Path)
	if err != nil {
		respond(w, nil, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, taskTransitionView{Bundle: v.Bundle, Path: v.Path, Status: v.Status, Version: v.Version})
}

func (h *Handler) completeTask(w http.ResponseWriter, r *http.Request) {
	h.transition(w, r, func(ctx context.Context, tok *store.Token, slug, path string) (*service.ConceptView, error) {
		return h.svc.CompleteTask(ctx, tok, slug, path, "")
	})
}

func (h *Handler) failTask(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	req, ok := taskOf(w, r)
	if !ok {
		return
	}
	v, err := h.svc.FailTask(r.Context(), actorToken(r), slug, req.Path, "", req.Reason)
	if err != nil {
		respond(w, nil, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, taskTransitionView{Bundle: v.Bundle, Path: v.Path, Status: v.Status, Version: v.Version})
}

func (h *Handler) releaseTask(w http.ResponseWriter, r *http.Request) {
	h.transition(w, r, func(ctx context.Context, tok *store.Token, slug, path string) (*service.ConceptView, error) {
		return h.svc.ReleaseTask(ctx, tok, slug, path, "")
	})
}

// cancelTask and reopenTask are the board's two transitions (journal 027):
// an open task is cancelled and a closed one reopened by any admin token; a
// claimed one is cancelled by the token that holds it.
func (h *Handler) cancelTask(w http.ResponseWriter, r *http.Request) {
	h.transition(w, r, func(ctx context.Context, tok *store.Token, slug, path string) (*service.ConceptView, error) {
		return h.svc.CancelTask(ctx, tok, slug, path, "")
	})
}

func (h *Handler) reopenTask(w http.ResponseWriter, r *http.Request) {
	h.transition(w, r, func(ctx context.Context, tok *store.Token, slug, path string) (*service.ConceptView, error) {
		return h.svc.ReopenTask(ctx, tok, slug, path, "")
	})
}

// reorderTask moves a task in the board's order (P3g): the body names the
// task's path and the rank it takes, or the path and the task it goes
// before. The admin API alone arranges the queue: agents honour it. Answers
// the rank and how many tasks of the column were renumbered to make room.
func (h *Handler) reorderTask(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	var req struct {
		Path   string  `json:"path"`
		Rank   *int64  `json:"rank"`
		Before *string `json:"before"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	if req.Path == "" {
		httpx.WriteError(w, http.StatusBadRequest, "the body needs the task's path")
		return
	}
	out, err := h.svc.ReorderTask(r.Context(), actorToken(r), slug, req.Path, service.ReorderInput{Rank: req.Rank, Before: req.Before})
	respond(w, out, err)
}
