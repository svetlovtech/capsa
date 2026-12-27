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

// taskReleaseBody is the body of a release: the task, and the handoff the
// holder leaves with it — optional, and bounded as a note of the journal is.
type taskReleaseBody struct {
	Path    string `json:"path"`
	Handoff string `json:"handoff"`
}

func (h *Handler) ListTasks(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	q := r.URL.Query()
	out, next, err := h.svc.ListTasks(r.Context(), adminToken(r), slug, service.TaskFilter{
		Status: q.Get("status"), Prefix: q.Get("prefix"), Limit: httpx.QueryInt(r, "limit", 0), Cursor: q.Get("cursor"),
	})
	respond(w, taskListView{Tasks: out, NextCursor: next}, err)
}

func (h *Handler) CreateTask(w http.ResponseWriter, r *http.Request) {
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
		Bundle: v.Bundle, Path: v.Path, Title: v.Title, Status: v.Status, Version: v.Version, Assign: v.Assignee,
	})
}

// ClaimNextTask takes the next ready task of the bundle for the admin token;
// task is null when nothing is ready, as the tool answers.
func (h *Handler) ClaimNextTask(w http.ResponseWriter, r *http.Request) {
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

// claimed is a claim's answer as the route shapes it: the admin API answers a claim and a renewal
// bare; /api/v1 answers under "task", as it answers a claim-next — null when nothing is claimed.
func claimed(r *http.Request, task *service.ClaimedTask) any {
	if viaV1(r) {
		return claimView{Task: task}
	}
	return task
}

// claimedNext is a claim-next's answer: under "task" on both APIs.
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

func (h *Handler) ClaimTask(w http.ResponseWriter, r *http.Request) {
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

// ListTaskNotes reads a page of a task's journal, newest first: where the holders before stopped. A
// note is a node behind the task (the store's, task_notes.go). The page is limit rows
// (store.TaskNotePage) after the note before (0: the head); next_before is the id of the page's last
// note when more follow, absent on the last page.
func (h *Handler) ListTaskNotes(w http.ResponseWriter, r *http.Request) {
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

// AddTaskNote appends a note to a task's journal under the admin actor: 201
// with the note's id and the time the server wrote it, and the end of the
// lease when the actor held a live one and the note renewed it. The lease
// rule holds as on every write of a task: the admin token holds no lease
// here unless it claimed the task itself, so a live lease of another token
// refuses the note (409) naming the holder and the end.
func (h *Handler) AddTaskNote(w http.ResponseWriter, r *http.Request) {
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

func (h *Handler) RenewTask(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	req, ok := taskOf(w, r)
	if !ok {
		return
	}
	task, err := h.svc.RenewTask(service.WithCaller(r.Context(), callerOf(r)), actorToken(r), slug, req.Path)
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
	httpx.WriteJSON(w, http.StatusOK, transitionView(v))
}

// transitionView is a transition's answer: the fields every transition names, the addressee and the receipt.
func transitionView(v *service.ConceptView) taskTransitionView {
	return taskTransitionView{Bundle: v.Bundle, Path: v.Path, Status: v.Status, Version: v.Version, Assign: v.Assignee,
		Receipt: v.Receipt, ReceiptReason: v.ReceiptReason}
}

// ReceiptTask is the addressee's answer to an assign: seen, or declined with a reason — the receipt of the
// task_update tool's two acts, in the shape of the other transitions. The addressee's token alone writes it; the
// reason is the file's and reaches no audit row.
func (h *Handler) ReceiptTask(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	var req taskReceiptBody
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	if req.Path == "" {
		httpx.WriteError(w, http.StatusBadRequest, "the body needs the task's path")
		return
	}
	if req.Receipt == "" {
		httpx.WriteError(w, http.StatusBadRequest, "the body needs the receipt: seen, or declined with a reason")
		return
	}
	v, err := h.svc.ReceiptTask(r.Context(), actorToken(r), slug, req.Path, req.Receipt, req.Reason)
	if err != nil {
		respond(w, nil, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, transitionView(v))
}

func (h *Handler) CompleteTask(w http.ResponseWriter, r *http.Request) {
	h.transition(w, r, func(ctx context.Context, tok *store.Token, slug, path string) (*service.ConceptView, error) {
		return h.svc.CompleteTask(ctx, tok, slug, path)
	})
}

func (h *Handler) FailTask(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	req, ok := taskOf(w, r)
	if !ok {
		return
	}
	v, err := h.svc.FailTask(r.Context(), actorToken(r), slug, req.Path, req.Reason)
	if err != nil {
		respond(w, nil, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, transitionView(v))
}

// ReleaseTask gives a claimed task back; the body may carry a handoff — where the holder stopped and
// what is next. It is written to the task's journal in the same request as the release, so the next
// claim reads it and a refused release leaves no version, no note and no row. Without one the release
// is the plain one, and the answer names no note.
func (h *Handler) ReleaseTask(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	var req taskReleaseBody
	if r.ContentLength != 0 {
		if err := httpx.ReadJSON(r, &req); err != nil {
			respond(w, nil, err)
			return
		}
	}
	if req.Path == "" {
		httpx.WriteError(w, http.StatusBadRequest, "the body needs the task's path")
		return
	}
	out, err := h.svc.ReleaseTaskWithHandoff(r.Context(), actorToken(r), slug, req.Path, req.Handoff)
	if err != nil {
		respond(w, nil, err)
		return
	}
	view := taskReleaseView{Bundle: out.Bundle, Path: out.Path, Status: out.Status, Version: out.Version, Assign: out.Assignee}
	if out.Note != nil {
		view.Note = &taskReleaseNote{ID: out.Note.ID, At: out.Note.At}
	}
	httpx.WriteJSON(w, http.StatusOK, view)
}

// CancelTask and ReopenTask are the board's two transitions:
// an open task is cancelled and a closed one reopened by any admin token; a
// claimed one is cancelled by the token that holds it.
func (h *Handler) CancelTask(w http.ResponseWriter, r *http.Request) {
	h.transition(w, r, func(ctx context.Context, tok *store.Token, slug, path string) (*service.ConceptView, error) {
		return h.svc.CancelTask(ctx, tok, slug, path)
	})
}

func (h *Handler) ReopenTask(w http.ResponseWriter, r *http.Request) {
	h.transition(w, r, func(ctx context.Context, tok *store.Token, slug, path string) (*service.ConceptView, error) {
		return h.svc.ReopenTask(ctx, tok, slug, path)
	})
}

// ReorderTask moves a task in the board's order: the body names the
// task's path and the rank it takes, or the path and the task it goes
// before. The admin API alone arranges the queue: agents honour it. Answers
// the rank and how many tasks of the column were renumbered to make room.
// TaskReorderBody is the body of a card moved in the board's order: the task, and the rank given or the task it
// stands before.
type TaskReorderBody struct {
	Path   string  `json:"path"`
	Rank   *int64  `json:"rank"`
	Before *string `json:"before"`
}

func (h *Handler) ReorderTask(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	var req TaskReorderBody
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
