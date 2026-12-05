package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// Task tools over service/tasks.go. A task is a concept of type Task whose
// status is its lifecycle; the claim is a lease, and the answer of a claim
// carries when it runs out — the one thing a worker must know.

var (
	taskCreateTool = &gomcp.Tool{
		Name: "task_create",
		Description: "Leave work for later or for another agent: a title and the work as body; depends_on are tasks to finish first. " +
			"derived_from cites the episodes it comes from. Does not claim it: task_claim does.",
		Annotations: &additive,
		InputSchema: json.RawMessage(taskCreateSchema),
	}
	taskListTool = &gomcp.Tool{
		Name: "task_list",
		Description: "See a bundle's open tasks in path order: ready ones task_claim takes, blocked ones with blocked_by; " +
			"other statuses with status (all for every one). Tasks are work, not knowledge: memory_search never shows them. Follow next_cursor.",
		Annotations: &readOnly,
		InputSchema: json.RawMessage(taskListSchema),
	}
	taskClaimTool = &gomcp.Tool{
		Name: "task_claim",
		Description: "Take a task to work on and read it: next:true takes the next ready task under prefix (task:null when nothing is ready), " +
			"path that task — renewed:true when this token already holds it; atomically, under a lease. Call again before lease_expires_at; close with task_update.",
		Annotations: &additive,
		InputSchema: json.RawMessage(taskClaimSchema),
	}
	taskUpdateTool = &gomcp.Tool{
		Name:        "task_update",
		Description: "Close a task you hold — complete, or fail with a reason — or release it back to open. Only the token that claimed it can.",
		Annotations: &additive,
		InputSchema: json.RawMessage(taskUpdateSchema),
	}
)

type taskCreateInput struct {
	Bundle      string   `json:"bundle"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Path        string   `json:"path"`
	DependsOn   []string `json:"depends_on"`
	Body        string   `json:"body"`
	DerivedFrom []int64  `json:"derived_from"`
}

type taskCreateOutput struct {
	Bundle  string `json:"bundle"`
	Path    string `json:"path"`
	Title   string `json:"title"`
	Status  string `json:"status"`
	Version int    `json:"version"`
}

type taskListInput struct {
	Bundle string `json:"bundle"`
	Status string `json:"status"`
	Prefix string `json:"prefix"`
	Limit  int    `json:"limit"`
	Cursor string `json:"cursor"`
}

type taskListOutput struct {
	Tasks      []service.TaskView `json:"tasks"`
	NextCursor string             `json:"next_cursor,omitempty"`
}

type taskClaimInput struct {
	Bundle string `json:"bundle"`
	Path   string `json:"path"`
	Next   bool   `json:"next"`
	Prefix string `json:"prefix"`
	Holder string `json:"holder"`
}

// claimedTask is a claimed task: the work (content, in a window of the byte
// budget), where it is, its status and version, and the lease. It is what a
// worker needs and nothing else — the concept's neighbours and metadata are
// a memory_get away.
type claimedTask struct {
	Bundle         string    `json:"bundle"`
	Path           string    `json:"path"`
	Title          string    `json:"title"`
	Status         string    `json:"status"`
	Version        int       `json:"version"`
	Content        string    `json:"content"`
	Truncated      bool      `json:"truncated"`
	NextOffset     int       `json:"next_offset,omitempty"`
	ContentBytes   int       `json:"content_bytes,omitempty"`
	Holder         string    `json:"holder"`
	LeaseExpiresAt time.Time `json:"lease_expires_at"`
}

// taskClaimOutput is one shape for every claim: the task, or null when the
// queue had nothing ready.
type taskClaimOutput struct {
	Task *claimedTask `json:"task"`
	// Renewed says the token already held this task and the lease was
	// extended; no version was written.
	Renewed bool `json:"renewed,omitempty"`
}

type taskUpdateInput struct {
	Bundle string `json:"bundle"`
	Path   string `json:"path"`
	Action string `json:"action"`
	Reason string `json:"reason"`
}

type taskUpdateOutput struct {
	Bundle  string `json:"bundle"`
	Path    string `json:"path"`
	Status  string `json:"status"`
	Version int    `json:"version"`
}

func (s *Server) taskCreate(ctx context.Context, _ *gomcp.CallToolRequest, in taskCreateInput) (*gomcp.CallToolResult, taskCreateOutput, error) { //nolint:gocritic // the SDK's handler takes the input by value
	var out taskCreateOutput
	tok, res := s.require(ctx, store.ScopeWrite)
	if res != nil {
		return res, out, nil
	}
	var opts []service.WriteOption
	if len(in.DerivedFrom) > 0 {
		opts = append(opts, service.DerivedFrom(in.DerivedFrom))
	}
	v, err := s.svc.TaskCreate(ctx, tok, in.Bundle, service.TaskInput{
		Path: in.Path, Title: in.Title, Description: in.Description, DependsOn: in.DependsOn, Body: in.Body,
	}, opts...)
	if err != nil {
		return fail("task_create", err), out, nil
	}
	out = taskCreateOutput{Bundle: v.Bundle, Path: v.Path, Title: v.Title, Status: v.Status, Version: v.Version}
	return nil, out, nil
}

func (s *Server) taskList(ctx context.Context, _ *gomcp.CallToolRequest, in taskListInput) (*gomcp.CallToolResult, taskListOutput, error) {
	var out taskListOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	after := ""
	if in.Cursor != "" {
		c, err := decodeCursor(in.Cursor)
		same := err == nil && c.Bundle == in.Bundle && c.Prefix == in.Prefix && c.Status == in.Status
		if !same {
			return invalid("task_list", "the cursor belongs to another listing (another bundle, status or prefix); start again without it"), out, nil
		}
		after = c.After
	}
	rows, next, err := s.svc.ListTasks(ctx, tok, in.Bundle, service.TaskFilter{
		Status: in.Status, Prefix: in.Prefix, Limit: in.Limit, Cursor: after,
	})
	if err != nil {
		return fail("task_list", err), out, nil
	}
	// The service pages by the limit; the byte budget may cut the page
	// shorter, and the cursor follows the last row kept.
	pageOf := func(rows []service.TaskView) *taskListOutput {
		o := taskListOutput{Tasks: rows}
		if len(rows) > 0 {
			o.NextCursor = encodeCursor(&cursor{Bundle: in.Bundle, Prefix: in.Prefix, Status: in.Status, After: rows[len(rows)-1].Path})
		}
		return &o
	}
	kept := fitRows(s, rows, func(rows []service.TaskView) any { return pageOf(rows) })
	out = *pageOf(kept)
	if out.Tasks == nil {
		out.Tasks = []service.TaskView{}
	}
	if len(kept) == len(rows) && next == "" {
		out.NextCursor = ""
	}
	return nil, out, nil
}

func (s *Server) taskClaim(ctx context.Context, _ *gomcp.CallToolRequest, in taskClaimInput) (*gomcp.CallToolResult, taskClaimOutput, error) {
	var out taskClaimOutput
	tok, res := s.require(ctx, store.ScopeWrite)
	if res != nil {
		return res, out, nil
	}
	var (
		task    *service.ClaimedTask
		renewed bool
		err     error
	)
	switch {
	case in.Path != "":
		task, err = s.svc.ClaimTask(ctx, tok, in.Bundle, in.Path, in.Holder)
		if errors.Is(err, service.ErrTaskClaimed) {
			// A live lease stands on the task. This token's own is renewed
			// (no version is written); another token's leaves the claim's
			// error standing, which names the holder and when the lease ends.
			if again, rerr := s.svc.RenewTask(ctx, tok, in.Bundle, in.Path, ""); rerr == nil {
				task, err, renewed = again, nil, true
			}
		}
	case in.Next:
		task, err = s.svc.ClaimNextTask(ctx, tok, in.Bundle, in.Prefix, in.Holder)
	default:
		return invalid("task_claim", "give path (this task) or next:true (the next ready task)"), out, nil
	}
	if err != nil {
		return fail("task_claim", err), out, nil
	}
	if task == nil {
		return nil, out, nil // nothing ready: task:null
	}
	out.Renewed = renewed
	out.Task = s.claimed(task)
	return nil, out, nil
}

// claimed is the answer's view of a claimed task, its content in a window.
func (s *Server) claimed(task *service.ClaimedTask) *claimedTask {
	out := &claimedTask{Bundle: task.Bundle, Path: task.Path, Title: task.Title, Status: task.Status, Version: task.Version,
		Holder: task.Holder, LeaseExpiresAt: task.LeaseExpiresAt}
	overhead := jsonBytes(claimedTask{Bundle: task.Bundle, Path: task.Path, Title: task.Title, Status: task.Status, Version: task.Version,
		Truncated: true, NextOffset: 1 << 30, ContentBytes: 1 << 31, Holder: task.Holder, LeaseExpiresAt: task.LeaseExpiresAt})
	w := s.cut(task.Content, 0, 0, s.opts.MaxResultBytes-overhead)
	out.Content, out.Truncated = w.part, w.more
	if w.more {
		out.NextOffset, out.ContentBytes = w.next, w.size
	}
	return out
}

func (s *Server) taskUpdate(ctx context.Context, _ *gomcp.CallToolRequest, in taskUpdateInput) (*gomcp.CallToolResult, taskUpdateOutput, error) {
	var out taskUpdateOutput
	tok, res := s.require(ctx, store.ScopeWrite)
	if res != nil {
		return res, out, nil
	}
	var (
		v   *service.ConceptView
		err error
	)
	switch in.Action {
	case "complete":
		v, err = s.svc.CompleteTask(ctx, tok, in.Bundle, in.Path, "")
	case "fail":
		v, err = s.svc.FailTask(ctx, tok, in.Bundle, in.Path, "", in.Reason)
	case "release":
		v, err = s.svc.ReleaseTask(ctx, tok, in.Bundle, in.Path, "")
	default:
		return invalid("task_update", "unknown action %q", in.Action), out, nil
	}
	if err != nil {
		switch {
		case errors.Is(err, service.ErrTaskNotClaimed):
			// No lease of this token is on the task — never claimed, or
			// released: the way in is the claim.
			return fail("task_update", fmt.Errorf("%s/%s is not claimed by this token; task_claim it first", in.Bundle, in.Path)), out, nil
		case errors.Is(err, store.ErrNotFound):
			return notFound("task_update", in.Bundle, in.Path, "task_list shows the tasks of "+in.Bundle, err), out, nil
		}
		return fail("task_update", err), out, nil
	}
	out = taskUpdateOutput{Bundle: v.Bundle, Path: v.Path, Status: v.Status, Version: v.Version}
	return nil, out, nil
}
