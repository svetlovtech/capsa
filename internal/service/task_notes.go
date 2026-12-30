package service

// The notes of a task: one written under a claim, and their pages

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/svetlovtech/capsa/internal/store"
)

// Noted is a note as its write answers it: the note, and the lease when the note renewed it.
type Noted struct {
	store.TaskNote
	// Renewed says the writer held a live lease of the task and the note renewed it, as a second claim does:
	// a worker that notes is alive. LeaseUntil is the end the lease was renewed to.
	Renewed    bool       `json:"renewed,omitempty"`
	LeaseUntil *time.Time `json:"lease_expires_at,omitempty"`
}

// NoteTask appends a note to the journal of a task: where a worker stopped,
// for the next holder. A note is a node behind the task, never a part of the
// body, so an export writes none of it. The lease rule of a put holds: the
// holder notes freely, and while a lease of ANOTHER token sits on the task
// the note is refused with store.ErrLeaseHeld, naming the holder and the
// end. A token that holds no lease notes an open task; one whose own lease
// ran out notes still. The note of the holder of a live lease renews it, in
// the note's own request and to the lease's full length, and says so; no
// other note moves a lease. The text is 1 to store.MaxTaskNoteText
// characters after trimming; the audit row carries identifiers only — never
// the text.
func (s *Service) NoteTask(ctx context.Context, tok *store.Token, slug, conceptPath, text string) (Noted, error) {
	text = strings.TrimSpace(text)
	if text == "" || utf8.RuneCountInString(text) > store.MaxTaskNoteText {
		return Noted{}, fmt.Errorf("%w: a note is 1 to %d characters, after trimming", ErrInvalidTask, store.MaxTaskNoteText)
	}
	b, repo, err := s.bundleForTaskWrite(ctx, tok, slug)
	if err != nil {
		return Noted{}, err
	}
	c, err := s.task(ctx, repo, b, conceptPath)
	if err != nil {
		return Noted{}, err
	}
	note, lease, renewed, err := s.addTaskNote(ctx, tok, repo, b, c, text)
	if err != nil {
		return Noted{}, err
	}
	out := Noted{TaskNote: note, Renewed: renewed}
	if renewed {
		until := lease.LeaseUntil
		out.LeaseUntil = &until
	}
	return out, nil
}

// addTaskNote writes one note to the journal of the task c, as every note is written: in the note's own
// request and transaction, under the lease rule of a put, with its row — and the lease of the holder of a live
// one renewed. It is the one step task_note and a transition's closing note share.
func (s *Service) addTaskNote(ctx context.Context, tok *store.Token, repo store.Store, b *store.Bundle, c *store.Concept, text string) (store.TaskNote, store.TaskLease, bool, error) {
	note, lease, renewed, err := repo.AddTaskNote(ctx, c.ID, tok.ID, text, s.lease(), store.AuditRow{TokenID: tok.ID, Actor: tok.Name}, b, c.Path)
	if err != nil {
		if held, ok := errors.AsType[*store.LeaseHeldError](err); ok {
			return note, lease, false, fmt.Errorf("%w: %s is held by %s until %s; the holder notes freely, and the task is free to claim once the lease runs out",
				store.ErrLeaseHeld, c.Path, held.Holder, held.Until.UTC().Format(time.RFC3339))
		}
		return note, lease, false, wrap("add task note", err)
	}
	return note, lease, renewed, nil
}

// TaskNotesInput asks for a page of a task's journal.
type TaskNotesInput struct {
	// Before is the id of the last note the previous page ended at; 0 (or
	// absent) is the head of the journal.
	Before int64 `json:"before"`
	// Limit is the page size (0: store.TaskNotePage).
	Limit int `json:"limit"`
}

// ListTaskNotes reads a page of the task's journal, newest first: where the
// holders before stopped. The next page starts at the last note's id
// (Before). The token's bundle restriction holds, as on every read.
func (s *Service) listTaskNotes(ctx context.Context, tok *store.Token, slug, conceptPath string, in TaskNotesInput) ([]store.TaskNote, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, err
	}
	c, err := s.task(ctx, repo, b, conceptPath)
	if err != nil {
		return nil, err
	}
	notes, err := repo.ListTaskNotes(ctx, c.ID, in.Before, in.Limit)
	if err != nil {
		return nil, wrap("list task notes", err)
	}
	return notes, nil
}

// maxTaskNotePage is the largest page of a journal a caller may ask for.
const maxTaskNotePage = 200

// TaskNotesPage reads a page of the task's journal the way a listing
// answers it: the notes newest first, and the cursor of the page that
// follows — the id of this page's last note — or 0 when the journal is read
// to its first note.
func (s *Service) TaskNotesPage(ctx context.Context, tok *store.Token, slug, conceptPath string, in TaskNotesInput) ([]store.TaskNote, int64, error) {
	limit := in.Limit
	if limit <= 0 {
		limit = store.TaskNotePage
	}
	limit = min(limit, maxTaskNotePage)
	notes, err := s.listTaskNotes(ctx, tok, slug, conceptPath, TaskNotesInput{Before: in.Before, Limit: limit + 1})
	if err != nil {
		return nil, 0, err
	}
	if len(notes) > limit {
		return notes[:limit], notes[limit-1].ID, nil
	}
	return notes, 0, nil
}
