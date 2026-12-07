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

// NoteTask appends a note to the journal of a task: where a worker stopped,
// for the next holder. A note is a node behind the task — the owner's choice
// was open, and "a node behind the task" is the default taken (the store's,
// task_notes.go) — never a part of the body, so an export writes none of it.
// The lane is journal 021's lease rule of a put: the holder notes freely,
// and while a lease of ANOTHER token sits on the task — ran out or not — the
// note is refused with store.ErrLeaseHeld, naming the holder and the end. A
// token that holds no lease notes an open task; one whose own lease ran out
// notes still: the note is the record of where it stopped. The text is 1 to
// store.MaxTaskNoteText characters after trimming; the audit row is
// store.ActionTaskNote, with identifiers only — never the text.
func (s *Service) NoteTask(ctx context.Context, tok *store.Token, slug, conceptPath, text string) (store.TaskNote, error) {
	text = strings.TrimSpace(text)
	if text == "" || utf8.RuneCountInString(text) > store.MaxTaskNoteText {
		return store.TaskNote{}, fmt.Errorf("%w: a note is 1 to %d characters, after trimming", ErrInvalidTask, store.MaxTaskNoteText)
	}
	b, err := s.bundleForTaskWrite(ctx, tok, slug)
	if err != nil {
		return store.TaskNote{}, err
	}
	c, err := s.task(ctx, b, conceptPath)
	if err != nil {
		return store.TaskNote{}, err
	}
	note, err := s.repo.AddTaskNote(ctx, c.ID, tok.ID, text, store.AuditRow{TokenID: tok.ID, Actor: tok.Name}, b, c.Path)
	if err != nil {
		if held, ok := errors.AsType[*store.LeaseHeldError](err); ok {
			return store.TaskNote{}, fmt.Errorf("%w: %s is held by %s until %s; the holder notes freely, and the task is free to claim once the lease runs out",
				store.ErrLeaseHeld, c.Path, held.Holder, held.Until.UTC().Format(time.RFC3339))
		}
		return store.TaskNote{}, wrap("add task note", err)
	}
	return note, nil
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
// holders before stopped. One native read with one bound, through the
// traversal from the task; the next page starts at the last note's id
// (Before). The token's bundle restriction holds, as on every read.
func (s *Service) ListTaskNotes(ctx context.Context, tok *store.Token, slug, conceptPath string, in TaskNotesInput) ([]store.TaskNote, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	c, err := s.task(ctx, b, conceptPath)
	if err != nil {
		return nil, err
	}
	notes, err := s.repo.ListTaskNotes(ctx, c.ID, in.Before, in.Limit)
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
// to its first note. The page asks the store for one row more than its
// bound to know which it is: an extra row is dropped, and its presence names
// the cursor.
func (s *Service) TaskNotesPage(ctx context.Context, tok *store.Token, slug, conceptPath string, in TaskNotesInput) ([]store.TaskNote, int64, error) {
	limit := in.Limit
	if limit <= 0 {
		limit = store.TaskNotePage
	}
	limit = min(limit, maxTaskNotePage)
	notes, err := s.ListTaskNotes(ctx, tok, slug, conceptPath, TaskNotesInput{Before: in.Before, Limit: limit + 1})
	if err != nil {
		return nil, 0, err
	}
	if len(notes) > limit {
		return notes[:limit], notes[limit-1].ID, nil
	}
	return notes, 0, nil
}
